#!/usr/bin/env python3
"""Package prebuilt Windows and iOS proxies with their launchers and helpers."""

from __future__ import annotations

import argparse
import os
import sys
import zipfile
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
DEFAULT_OUTPUT_DIR = ROOT / "dist"

SHARED_FILES = (
    (Path("post-builder/post-builder.html"), "post-builder.html"),
    (Path("docs/posts-config.md"), "docs/posts-config.md"),
    (Path("LICENSE"), "LICENSE"),
    (Path("THIRD_PARTY_NOTICES.md"), "THIRD_PARTY_NOTICES.md"),
)
WINDOWS_SUPPORT_FILES = (
    "start.py",
    "stop.py",
    "install-ca.ps1",
    "install-ca.cmd",
    "uninstall-ca.ps1",
    "uninstall-ca.cmd",
    "README.md",
)
IOS_SUPPORT_FILES = (
    "start.py",
    "run.ps1",
    "stop.ps1",
    "allow-firewall.ps1",
    "README.md",
)


def _add_verified(entries: list[tuple[Path, str]], source: Path, arcname: str) -> None:
    if not source.is_file():
        raise FileNotFoundError(f"缺少打包文件: {source}")
    entries.append((source, arcname))


def _write_zip(output_path: Path, entries: list[tuple[Path, str]]) -> Path:
    output_path.parent.mkdir(parents=True, exist_ok=True)
    temporary = output_path.with_name(output_path.name + ".tmp")
    temporary.unlink(missing_ok=True)
    try:
        with zipfile.ZipFile(temporary, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
            for source, arcname in entries:
                archive.write(source, arcname)
        os.replace(temporary, output_path)
    finally:
        temporary.unlink(missing_ok=True)
    return output_path


def _shared_entries(root: Path) -> list[tuple[Path, str]]:
    entries: list[tuple[Path, str]] = []
    for relative, arcname in SHARED_FILES:
        _add_verified(entries, root / relative, arcname)
    return entries


def build_windows_bundle(root: Path, windows_exe: Path, output_path: Path) -> Path:
    entries: list[tuple[Path, str]] = []
    _add_verified(entries, windows_exe, "windows-proxy/windows-proxy.exe")
    for name in WINDOWS_SUPPORT_FILES:
        _add_verified(entries, root / "windows-proxy" / name, f"windows-proxy/{name}")
    entries.extend(_shared_entries(root))
    return _write_zip(output_path, entries)


def build_ios_bundle(root: Path, ios_exe: Path, output_path: Path) -> Path:
    entries: list[tuple[Path, str]] = []
    _add_verified(entries, ios_exe, "ios-cve-proxy/rhodes-ios-proxy.exe")
    for name in IOS_SUPPORT_FILES:
        _add_verified(entries, root / "ios-cve-proxy" / name, f"ios-cve-proxy/{name}")
    entries.extend(_shared_entries(root))
    return _write_zip(output_path, entries)


def package_release(
    root: Path,
    windows_exe: Path,
    ios_exe: Path,
    output_dir: Path,
) -> tuple[Path, Path]:
    windows_bundle = build_windows_bundle(root, windows_exe, output_dir / "windows-proxy.zip")
    ios_bundle = build_ios_bundle(root, ios_exe, output_dir / "ios-cve-proxy.zip")
    return windows_bundle, ios_bundle


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="打包 Windows 与 iOS 预编译 Release 压缩包")
    parser.add_argument(
        "--windows-exe",
        default=str(DEFAULT_OUTPUT_DIR / "windows-proxy.exe"),
        help="已构建的 windows-proxy.exe 路径",
    )
    parser.add_argument(
        "--ios-exe",
        default=str(DEFAULT_OUTPUT_DIR / "rhodes-ios-proxy.exe"),
        help="已构建的 rhodes-ios-proxy.exe 路径",
    )
    parser.add_argument(
        "--output-dir",
        default=str(DEFAULT_OUTPUT_DIR),
        help="压缩包输出目录（默认 dist）",
    )
    args = parser.parse_args(argv)

    try:
        bundles = package_release(
            ROOT,
            Path(args.windows_exe).expanduser().resolve(),
            Path(args.ios_exe).expanduser().resolve(),
            Path(args.output_dir).expanduser().resolve(),
        )
    except OSError as exc:
        print(f"打包失败: {exc}", file=sys.stderr)
        return 1

    for bundle in bundles:
        print(bundle)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
