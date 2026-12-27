"""Start the Windows trusted-CA local rewrite proxy and temporarily route WinINET through it.

Press Ctrl+C to stop the proxy and restore the previous Windows proxy settings.
"""

from __future__ import annotations

import argparse
import ctypes
import hashlib
import json
import os
import shutil
import socket
import ssl
import subprocess
import sys
import time
import winreg
from pathlib import Path


HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
EXE = HERE / "windows-proxy.exe"
DEFAULT_CERT_DIR = Path(os.environ.get("LOCALAPPDATA", str(Path.home()))) / "rhodes-webview" / "certs"
STATE_DIR = HERE / ".state"
STATE_PATH = STATE_DIR / "proxy-backup.json"
DEFAULT_LISTEN = "127.0.0.1:8464"

INET_KEY = r"Software\Microsoft\Windows\CurrentVersion\Internet Settings"
INET_VALUE_NAMES = ("AutoConfigURL",)


class LauncherError(RuntimeError):
    pass


def parse_endpoint(value: str) -> tuple[str, int]:
    text = value.strip()
    if text.startswith("["):
        end = text.find("]")
        if end < 0 or end + 1 >= len(text) or text[end + 1] != ":":
            raise LauncherError(f"--listen 格式无效: {value!r}")
        host = text[1:end]
        port_text = text[end + 2 :]
    else:
        if ":" not in text:
            raise LauncherError(f"--listen 需要 host:port: {value!r}")
        host, port_text = text.rsplit(":", 1)
    host = host.strip() or "127.0.0.1"
    try:
        port = int(port_text)
    except ValueError as exc:
        raise LauncherError(f"--listen 端口无效: {value!r}") from exc
    if port <= 0 or port > 65535:
        raise LauncherError(f"--listen 端口超出范围: {port}")
    return host, port


def cert_thumbprint(path: Path) -> str:
    pem = path.read_text(encoding="ascii")
    der = ssl.PEM_cert_to_DER_cert(pem)
    return hashlib.sha1(der).hexdigest().upper()


def ca_installed(thumbprint: str) -> bool:
    command = (
        "if ((Test-Path -Path 'Cert:\\LocalMachine\\Root\\"
        + thumbprint
        + "') -or (Test-Path -Path 'Cert:\\CurrentUser\\Root\\"
        + thumbprint
        + "')) { exit 0 } else { exit 1 }"
    )
    result = subprocess.run(
        ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    return result.returncode == 0


def ensure_ca(skip_check: bool, ca_path: Path) -> None:
    if not ca_path.exists():
        raise LauncherError(f"找不到根证书: {ca_path}")
    thumbprint = cert_thumbprint(ca_path)
    if ca_installed(thumbprint):
        print(f"根证书已受信任: {thumbprint}", flush=True)
        return
    if skip_check:
        print("警告: --skip-ca-check 已跳过根证书检查，系统可能不信任本地代理证书。", flush=True)
        return

    print(
        "尚未在系统受信任根存储中找到 Windows 本地代理根 CA，"
        "即将调用 install-ca.ps1（会弹出 UAC 提权）...",
        flush=True,
    )
    install_script = HERE / "install-ca.ps1"
    result = subprocess.run(
        [
            "powershell.exe",
            "-NoProfile",
            "-ExecutionPolicy",
            "Bypass",
            "-File",
            str(install_script),
            "-CertPath",
            str(ca_path),
        ]
    )
    if result.returncode != 0 or not ca_installed(thumbprint):
        raise LauncherError(
            f"根证书安装未完成。请双击 {HERE.name}\\install-ca.cmd，"
            "或右键以管理员身份运行 install-ca.ps1 后重试。"
        )
    print(f"根证书安装成功: {thumbprint}", flush=True)


def ensure_binary(build: bool, no_build: bool) -> Path:
    if build and no_build:
        raise LauncherError("--build 与 --no-build 不能同时使用。")
    if not build:
        if not EXE.is_file():
            raise LauncherError(
                f"找不到 {EXE}。请使用包含 windows-proxy.exe 的 Release 压缩包，"
                "或仅在从源码运行时使用 --build 构建。"
            )
        return EXE
    go = os.environ.get("GO") or shutil.which("go")
    if not go:
        raise LauncherError("--build 需要 Go 1.22+；请安装 Go 或设置 GO 环境变量。")
    print("正在构建 windows-proxy.exe ...", flush=True)
    env = os.environ.copy()
    env["CGO_ENABLED"] = "0"
    result = subprocess.run(
        [go, "build", "-trimpath", "-o", str(EXE), "."],
        cwd=str(HERE),
        env=env,
    )
    if result.returncode != 0 or not EXE.exists():
        raise LauncherError("windows-proxy.exe 构建失败。")
    return EXE


def validate_config(exe: Path, config_path: Path) -> None:
    result = subprocess.run(
        [str(exe), "-validate-config", str(config_path)],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    if result.returncode != 0:
        detail = (result.stderr or result.stdout or "配置校验失败").strip()
        raise LauncherError(detail)
    if result.stdout.strip():
        print(result.stdout.strip(), flush=True)


def ensure_certificates(exe: Path, cert_dir: Path) -> Path:
    result = subprocess.run(
        [str(exe), "-init-certs", "-cert-dir", str(cert_dir)],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    if result.returncode != 0:
        detail = (result.stdout + "\n" + result.stderr).strip()
        raise LauncherError(f"生成本地证书失败: {detail}")
    ca_path = cert_dir / "ca.crt"
    if not ca_path.exists():
        raise LauncherError(f"证书初始化后找不到根证书: {ca_path}")
    return ca_path


def read_inet_settings() -> dict[str, dict[str, object]]:
    values: dict[str, dict[str, object]] = {}
    with winreg.OpenKey(winreg.HKEY_CURRENT_USER, INET_KEY) as key:
        for name in INET_VALUE_NAMES:
            try:
                value, value_type = winreg.QueryValueEx(key, name)
                values[name] = {
                    "exists": True,
                    "value": value,
                    "type": int(value_type),
                }
            except FileNotFoundError:
                values[name] = {"exists": False}
    return values


def write_inet_settings(originals: dict[str, dict[str, object]]) -> None:
    with winreg.OpenKey(winreg.HKEY_CURRENT_USER, INET_KEY, 0, winreg.KEY_SET_VALUE) as key:
        for name in INET_VALUE_NAMES:
            info = originals.get(name)
            if not isinstance(info, dict):
                continue
            if info.get("exists"):
                value = info.get("value")
                value_type = int(info.get("type", winreg.REG_SZ))
                if name == "ProxyEnable":
                    value = int(value)
                    value_type = winreg.REG_DWORD
                elif not isinstance(value, str):
                    value = str(value)
                winreg.SetValueEx(key, name, 0, value_type, value)
            else:
                try:
                    winreg.DeleteValue(key, name)
                except FileNotFoundError:
                    pass


def refresh_wininet() -> None:
    try:
        wininet = ctypes.WinDLL("wininet", use_last_error=True)
        set_option = wininet.InternetSetOptionW
        set_option.argtypes = [
            ctypes.c_void_p,
            ctypes.c_uint32,
            ctypes.c_void_p,
            ctypes.c_uint32,
        ]
        set_option.restype = ctypes.c_int
        settings_changed = 39
        refresh = 37
        set_option(None, settings_changed, None, 0)
        set_option(None, refresh, None, 0)
    except Exception as exc:  # noqa: BLE001 - best effort notification
        print(f"警告: 通知 WinINET 刷新代理设置失败: {exc}", flush=True)


def apply_inet_proxy(pac_url: str) -> None:
    with winreg.OpenKey(
        winreg.HKEY_CURRENT_USER, INET_KEY, 0, winreg.KEY_SET_VALUE
    ) as key:
        winreg.SetValueEx(key, "AutoConfigURL", 0, winreg.REG_SZ, pac_url)
    refresh_wininet()


def load_or_init_state(listen: str) -> dict[str, object]:
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    if STATE_PATH.exists():
        try:
            state = json.loads(STATE_PATH.read_text(encoding="utf-8"))
            if isinstance(state, dict) and isinstance(state.get("originals"), dict):
                state["listen"] = listen
                state["proxy_pid"] = None
                STATE_PATH.write_text(
                    json.dumps(state, ensure_ascii=False, indent=2),
                    encoding="utf-8",
                )
                print(
                    "检测到上次未恢复的系统代理备份，将沿用其原始设置以便退出时恢复。",
                    flush=True,
                )
                return state
        except Exception:
            pass

    state = {
        "listen": listen,
        "proxy_pid": None,
        "originals": read_inet_settings(),
    }
    STATE_PATH.write_text(
        json.dumps(state, ensure_ascii=False, indent=2),
        encoding="utf-8",
    )
    return state


def update_state_pid(pid: int) -> None:
    if not STATE_PATH.exists():
        return
    try:
        state = json.loads(STATE_PATH.read_text(encoding="utf-8"))
        if isinstance(state, dict):
            state["proxy_pid"] = int(pid)
            STATE_PATH.write_text(
                json.dumps(state, ensure_ascii=False, indent=2),
                encoding="utf-8",
            )
    except Exception:
        pass


def restore_state() -> bool | None:
    if not STATE_PATH.exists():
        return None
    originals = None
    try:
        state = json.loads(STATE_PATH.read_text(encoding="utf-8"))
        if isinstance(state, dict) and isinstance(state.get("originals"), dict):
            originals = state["originals"]
    except Exception:
        originals = None
    if isinstance(originals, dict):
        write_inet_settings(originals)
        refresh_wininet()
    try:
        STATE_PATH.unlink()
    except OSError:
        pass
    return isinstance(originals, dict)


def wait_for_proxy(listen: str, proc: subprocess.Popen[bytes]) -> None:
    host, port = parse_endpoint(listen)
    connect_host = "127.0.0.1" if host in ("0.0.0.0", "::", "") else host
    deadline = time.time() + 10.0
    while time.time() < deadline:
        if proc.poll() is not None:
            raise LauncherError(f"代理进程提前退出（code={proc.returncode}）")
        try:
            with socket.create_connection((connect_host, port), timeout=0.3):
                return
        except OSError:
            time.sleep(0.1)
    raise LauncherError(f"等待代理监听 {listen} 超时")


def terminate_process(proc: subprocess.Popen[bytes]) -> None:
    if proc.poll() is not None:
        return
    proc.terminate()
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            pass


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Windows 本地根 CA 重写代理：仅解密 ak-webview.hypergryph.com，其余流量原样隧道"
    )
    parser.add_argument("--listen", default=DEFAULT_LISTEN, help=f"本地代理监听地址（默认 {DEFAULT_LISTEN}）")
    parser.add_argument(
        "--config",
        default=str(ROOT / "rhodes-posts.json"),
        help="生效配置路径（默认项目根目录 rhodes-posts.json）",
    )
    parser.add_argument(
        "--cert-dir",
        default=str(DEFAULT_CERT_DIR),
        help=f"本地 CA/叶证书目录（默认 {DEFAULT_CERT_DIR}）",
    )
    parser.add_argument(
        "--build",
        action="store_true",
        help="从源码重新构建 windows-proxy.exe（需要 Go 1.22+）",
    )
    parser.add_argument(
        "--no-build",
        action="store_true",
        help="兼容旧参数；当前默认直接使用已有可执行文件",
    )
    parser.add_argument(
        "--no-set-proxy",
        action="store_true",
        help="不修改 Windows 系统代理（用于手动 -x 测试）",
    )
    parser.add_argument(
        "--skip-ca-check",
        action="store_true",
        help="跳过根证书安装检查（仅用于测试）",
    )
    args = parser.parse_args(argv)

    listen_host, listen_port = parse_endpoint(args.listen)
    listen = f"{args.listen.strip()}"
    connect_host = "127.0.0.1" if listen_host in ("0.0.0.0", "::", "") else listen_host
    if ":" in connect_host:
        connect_host = f"[{connect_host}]"
    pac_url = f"http://{connect_host}:{listen_port}/proxy.pac"
    config_path = Path(args.config).expanduser()
    if not config_path.is_absolute():
        config_path = (ROOT / config_path).resolve()
    if not config_path.exists():
        print(f"错误: 找不到生效配置 {config_path}", file=sys.stderr)
        return 1
    cert_dir = Path(args.cert_dir).expanduser()
    if not cert_dir.is_absolute():
        cert_dir = (ROOT / cert_dir).resolve()

    proxy_proc: subprocess.Popen[bytes] | None = None
    proxy_state_active = False
    try:
        exe = ensure_binary(args.build, args.no_build)
        validate_config(exe, config_path)
        ca_path = ensure_certificates(exe, cert_dir)
        ensure_ca(args.skip_ca_check, ca_path)

        if not args.no_set_proxy:
            state = load_or_init_state(listen)
            if not isinstance(state, dict):
                raise LauncherError("无法初始化代理备份状态")
            proxy_state_active = True
            apply_inet_proxy(pac_url)
        else:
            print("已指定 --no-set-proxy：不会修改 Windows 系统代理。", flush=True)

        command = [
            str(exe),
            "-listen",
            listen,
            "-config",
            str(config_path),
            "-cert-dir",
            str(cert_dir),
        ]

        proxy_proc = subprocess.Popen(command, cwd=str(ROOT))
        update_state_pid(proxy_proc.pid)
        wait_for_proxy(listen, proxy_proc)

        print("=" * 68, flush=True)
        print(" Windows 本地重写代理已启动", flush=True)
        print(f"  本地代理   : {listen}", flush=True)
        print("  解密范围   : ak-webview.hypergryph.com（其余 HTTPS 原样隧道）", flush=True)
        print(f"  生效配置   : {config_path}（修改后按 mtime 热加载）", flush=True)
        if not args.no_set_proxy:
            print(f"  自动代理   : {pac_url}（仅目标域名走本代理，其余 DIRECT）", flush=True)
            print("  系统代理   : 原 PAC 设置已备份，退出/停止时自动恢复；手动代理保持不变", flush=True)
        print("  下一步     : 请完全退出并重新启动 Windows 版《明日方舟》", flush=True)
        print("  按 Ctrl+C 结束代理并恢复 Windows 系统代理", flush=True)
        print("=" * 68, flush=True)

        try:
            code = proxy_proc.wait()
            print(f"代理进程已退出（code={code}）", flush=True)
        except KeyboardInterrupt:
            print("\n正在停止代理并恢复系统代理...", flush=True)
            terminate_process(proxy_proc)
            proxy_state_active = False if args.no_set_proxy else True
        return 0
    except KeyboardInterrupt:
        print("\n已取消启动。", flush=True)
        return 130
    except LauncherError as exc:
        print(f"错误: {exc}", file=sys.stderr)
        return 1
    finally:
        if proxy_proc is not None:
            terminate_process(proxy_proc)
        if proxy_state_active and not args.no_set_proxy:
            restored = restore_state()
            if restored is True:
                print("已恢复原 Windows 系统代理设置。", flush=True)
            elif restored is False:
                print(
                    f"警告: 未能恢复 Windows 系统代理，请运行 python {HERE.name}\\stop.py",
                    flush=True,
                )


if __name__ == "__main__":
    sys.exit(main())
