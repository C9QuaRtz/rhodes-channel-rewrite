"""Stop a leftover windows-proxy.exe and restore the saved Windows proxy settings."""

from __future__ import annotations

import json
import subprocess
import sys

import start as launcher


def stop_leftover_proxy(state: object) -> None:
    if not isinstance(state, dict):
        return
    pid = state.get("proxy_pid")
    if not isinstance(pid, int) or pid <= 0:
        return
    try:
        output = subprocess.check_output(
            ["tasklist", "/FI", f"PID eq {pid}", "/FO", "CSV", "/NH"],
            stderr=subprocess.DEVNULL,
        )
        text = output.decode("mbcs", errors="ignore").lower()
        if "windows-proxy.exe" in text:
            subprocess.run(
                ["taskkill", "/PID", str(pid), "/F"],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            print(f"已结束残留代理进程 PID {pid}")
    except Exception as exc:  # noqa: BLE001 - best effort cleanup
        print(f"警告: 结束残留代理进程失败: {exc}")


def main() -> int:
    if not launcher.STATE_PATH.exists():
        print("没有待恢复的 Windows 系统代理状态。")
        return 0
    try:
        state = json.loads(launcher.STATE_PATH.read_text(encoding="utf-8"))
    except Exception as exc:  # noqa: BLE001
        print(f"警告: 无法读取状态文件 {launcher.STATE_PATH}: {exc}")
        state = None
    stop_leftover_proxy(state)
    restored = launcher.restore_state()
    if restored:
        print("已恢复原 Windows 系统代理设置并清理状态。")
    else:
        print("状态文件缺少原始代理设置；已清理状态文件，请手动检查系统代理设置。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
