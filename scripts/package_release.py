#!/usr/bin/env python3
"""Package prebuilt Windows, iOS, Linux and Android release bundles."""

from __future__ import annotations

import argparse
import os
import re
import sys
import zipfile
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
DEFAULT_OUTPUT_DIR = ROOT / "dist"
BUNDLE_NAMES = ("windows", "ios", "linux", "android")
RUNTIME_DIR = "runtime"
BUNDLE_SPECS = {
    "windows": ("windows-proxy", "amd64"),
    "ios": ("ios-proxy-on-windows", "amd64"),
    "linux": ("ios-proxy-on-linux", "amd64"),
    "android": ("android-proxy-app", "arm64"),
}
RELEASE_VERSION_RE = re.compile(r"^v\d+(?:\.\d+)*(?:[-+][0-9A-Za-z.-]+)?$")

SHARED_FILES = (
    (Path("post-builder/post-builder.html"), "post-builder.html"),
    (Path("docs/posts-config.md"), "docs/posts-config.md"),
    (Path("docs/troubleshooting.md"), "docs/troubleshooting.md"),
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
LINUX_SUPPORT_FILES = (
    "start.sh",
    "README.md",
)
ANDROID_SUPPORT_FILES = (
    "README.md",
)


def validate_release_version(value: str) -> str:
    version = value.strip()
    if not RELEASE_VERSION_RE.fullmatch(version):
        raise ValueError("发布版本号必须以小写 v 开头，例如 v1.1.2")
    return version


def bundle_filename(bundle: str, release_version: str) -> str:
    version = validate_release_version(release_version)
    basename, architecture = BUNDLE_SPECS[bundle]
    return f"{basename}-{architecture}-{version}.zip"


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
    _add_verified(entries, windows_exe, f"{RUNTIME_DIR}/windows-proxy.exe")
    for name in WINDOWS_SUPPORT_FILES:
        _add_verified(entries, root / "windows-proxy" / name, f"{RUNTIME_DIR}/{name}")
    entries.extend(_shared_entries(root))
    return _write_zip(output_path, entries)


def build_ios_bundle(root: Path, ios_exe: Path, output_path: Path) -> Path:
    entries: list[tuple[Path, str]] = []
    _add_verified(entries, ios_exe, f"{RUNTIME_DIR}/rhodes-ios-proxy.exe")
    for name in IOS_SUPPORT_FILES:
        _add_verified(entries, root / "ios-proxy-on-windows" / name, f"{RUNTIME_DIR}/{name}")
    entries.extend(_shared_entries(root))
    return _write_zip(output_path, entries)


def build_linux_bundle(root: Path, linux_exe: Path, output_path: Path) -> Path:
    entries: list[tuple[Path, str]] = []
    _add_verified(entries, linux_exe, f"{RUNTIME_DIR}/rhodes-ios-proxy")
    for name in LINUX_SUPPORT_FILES:
        _add_verified(entries, root / "ios-proxy-on-linux" / name, f"{RUNTIME_DIR}/{name}")
    entries.extend(_shared_entries(root))
    return _write_zip(output_path, entries)


def build_android_bundle(root: Path, android_apk: Path, output_path: Path) -> Path:
    entries: list[tuple[Path, str]] = []
    _add_verified(entries, android_apk, f"{RUNTIME_DIR}/RhodesProxy.apk")
    for name in ANDROID_SUPPORT_FILES:
        _add_verified(entries, root / "android-proxy-app" / name, f"{RUNTIME_DIR}/{name}")
    entries.extend(_shared_entries(root))
    return _write_zip(output_path, entries)


def package_release(
    root: Path,
    windows_exe: Path,
    ios_exe: Path,
    linux_exe: Path,
    android_apk: Path,
    output_dir: Path,
    release_version: str,
) -> tuple[Path, Path, Path, Path]:
    version = validate_release_version(release_version)
    windows_bundle = build_windows_bundle(
        root, windows_exe, output_dir / bundle_filename("windows", version)
    )
    ios_bundle = build_ios_bundle(
        root, ios_exe, output_dir / bundle_filename("ios", version)
    )
    linux_bundle = build_linux_bundle(
        root, linux_exe, output_dir / bundle_filename("linux", version)
    )
    android_bundle = build_android_bundle(
        root, android_apk, output_dir / bundle_filename("android", version)
    )
    return windows_bundle, ios_bundle, linux_bundle, android_bundle


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="打包 Windows、iOS、Linux 与 Android 预编译 Release 压缩包")
    parser.add_argument(
        "--bundle",
        action="append",
        choices=BUNDLE_NAMES,
        dest="bundles",
        help="只打包指定组件，可重复指定；默认打包全部",
    )
    parser.add_argument(
        "--release-version",
        required=True,
        help="带小写 v 前缀的发布版本号，例如 v1.1.2",
    )
    parser.add_argument(
        "--print-asset-names",
        action="store_true",
        help="只输出选中的 Release 压缩包文件名后退出",
    )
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
        "--linux-exe",
        default=str(DEFAULT_OUTPUT_DIR / "rhodes-ios-proxy-linux"),
        help="已构建的 Linux amd64 透明代理二进制路径",
    )
    parser.add_argument(
        "--android-apk",
        default=str(DEFAULT_OUTPUT_DIR / "RhodesProxy.apk"),
        help="已构建的 RhodesProxy.apk 路径",
    )
    parser.add_argument(
        "--output-dir",
        default=str(DEFAULT_OUTPUT_DIR),
        help="压缩包输出目录（默认 dist）",
    )
    args = parser.parse_args(argv)
    try:
        release_version = validate_release_version(args.release_version)
    except ValueError as exc:
        print(f"打包失败: {exc}", file=sys.stderr)
        return 2
    selected = list(dict.fromkeys(args.bundles or BUNDLE_NAMES))
    if args.print_asset_names:
        for bundle in selected:
            print(bundle_filename(bundle, release_version))
        return 0
    output_dir = Path(args.output_dir).expanduser().resolve()

    bundles: list[Path] = []
    try:
        if "windows" in selected:
            bundles.append(
                build_windows_bundle(
                    ROOT,
                    Path(args.windows_exe).expanduser().resolve(),
                    output_dir / bundle_filename("windows", release_version),
                )
            )
        if "ios" in selected:
            bundles.append(
                build_ios_bundle(
                    ROOT,
                    Path(args.ios_exe).expanduser().resolve(),
                    output_dir / bundle_filename("ios", release_version),
                )
            )
        if "linux" in selected:
            bundles.append(
                build_linux_bundle(
                    ROOT,
                    Path(args.linux_exe).expanduser().resolve(),
                    output_dir / bundle_filename("linux", release_version),
                )
            )
        if "android" in selected:
            bundles.append(
                build_android_bundle(
                    ROOT,
                    Path(args.android_apk).expanduser().resolve(),
                    output_dir / bundle_filename("android", release_version),
                )
            )
    except OSError as exc:
        print(f"打包失败: {exc}", file=sys.stderr)
        return 1

    for bundle in bundles:
        print(bundle)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
