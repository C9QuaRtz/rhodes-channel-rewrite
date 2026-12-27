#!/usr/bin/env python3
"""Build and run the iOS local HTTPS research proxy."""

from __future__ import annotations

import argparse
import os
import shutil
import subprocess
import sys
from pathlib import Path


HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
EXE = HERE / ("rhodes-ios-proxy.exe" if os.name == "nt" else "rhodes-ios-proxy")
DEFAULT_TARGET = "ak-webview.hypergryph.com"


def resolve_path(value: str) -> Path:
    path = Path(value).expanduser()
    if not path.is_absolute():
        path = ROOT / path
    return path.resolve()


def resolve_binary(build: bool, no_build: bool) -> Path:
    if build and no_build:
        raise RuntimeError("--build 与 --no-build 不能同时使用")
    if not build:
        if not EXE.is_file():
            raise RuntimeError(
                f"找不到 {EXE}；请使用包含 {EXE.name} 的 Release 压缩包，"
                "或仅在从源码运行时使用 --build 构建"
            )
        return EXE
    go_binary = os.environ.get("GO") or shutil.which("go")
    if not go_binary:
        raise RuntimeError("--build 需要 Go 1.22+；请安装 Go 或设置 GO 环境变量")
    print(f"构建 {EXE.name} ...", flush=True)
    env = os.environ.copy()
    env["CGO_ENABLED"] = "0"
    subprocess.run(
        [go_binary, "build", "-trimpath", "-o", str(EXE), "."],
        cwd=str(HERE),
        env=env,
        check=True,
    )
    return EXE


def main() -> int:
    parser = argparse.ArgumentParser(description="iOS 本机 HTTPS 研究代理启动器")
    parser.add_argument("--host", default="0.0.0.0", help="监听地址（默认 0.0.0.0）")
    parser.add_argument("--port", type=int, default=8463, help="监听端口（默认 8463）")
    parser.add_argument("--config", default="rhodes-posts.json", help="有效的 rhodes-posts.json 路径")
    parser.add_argument("--targets", default=DEFAULT_TARGET, help="要拦截的 SNI 目标，逗号分隔")
    parser.add_argument("--build", action="store_true", help="从源码重新构建（需要 Go 1.22+）")
    parser.add_argument(
        "--no-build",
        action="store_true",
        help="兼容旧参数；当前默认直接使用已有可执行文件",
    )
    parser.add_argument("--control", action="store_true", help="发送可解析的测试叶证书（仅本机测试）")
    parser.add_argument("--insecure-upstream", action="store_true", help="跳过代理到上游的证书校验")
    args = parser.parse_args()

    config_path = resolve_path(args.config)
    if not config_path.is_file():
        print(f"错误: 找不到配置 {config_path}", file=sys.stderr)
        return 1
    if not (0 < args.port < 65536):
        print(f"错误: 端口无效 {args.port}", file=sys.stderr)
        return 2

    try:
        binary = resolve_binary(args.build, args.no_build)
    except (OSError, RuntimeError, subprocess.CalledProcessError) as exc:
        print(f"构建失败: {exc}", file=sys.stderr)
        return 1

    host = args.host.strip() or "0.0.0.0"
    if ":" in host and not host.startswith("["):
        host = f"[{host}]"
    command = [
        str(binary),
        "-addr",
        f"{host}:{args.port}",
        "-config",
        str(config_path),
        "-targets",
        args.targets,
    ]
    if args.control:
        command.append("-control")
    if args.insecure_upstream:
        command.append("-insecure-upstream")

    process = subprocess.Popen(command, cwd=str(ROOT))
    try:
        return process.wait()
    except KeyboardInterrupt:
        print("\n正在停止代理…", flush=True)
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)
        return 0


if __name__ == "__main__":
    raise SystemExit(main())
