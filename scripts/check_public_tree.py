#!/usr/bin/env python3
"""Fail if tracked files escape the public allowlist or contain sensitive data."""

from __future__ import annotations

import re
import subprocess
import sys
from pathlib import Path, PurePosixPath


ROOT = Path(__file__).resolve().parent.parent
MAX_FILE_BYTES = 2 * 1024 * 1024

ALLOWED_ROOT_FILES = {
    ".gitignore",
    "CHANGELOG.md",
    "CONTRIBUTING.md",
    "LICENSE",
    "README.md",
    "SECURITY.md",
    "THIRD_PARTY_NOTICES.md",
}
ALLOWED_ROOTS = {
    ".github",
    "android-proxy-app",
    "android-proxy",
    "docs",
    "ios-proxy-on-linux",
    "ios-proxy-on-windows",
    "post-builder",
    "scripts",
    "shared",
    "windows-proxy",
}
FORBIDDEN_PARTS = {
    ".git",
    ".state",
    "__pycache__",
    "build",
    "certs",
    "node_modules",
}
FORBIDDEN_SUFFIXES = {
    ".aab",
    ".apk",
    ".bak",
    ".cer",
    ".class",
    ".crt",
    ".dll",
    ".dylib",
    ".exe",
    ".gif",
    ".ico",
    ".idsig",
    ".jar",
    ".jks",
    ".jpeg",
    ".jpg",
    ".key",
    ".keystore",
    ".log",
    ".p12",
    ".pem",
    ".pfx",
    ".pid",
    ".png",
    ".pyc",
    ".so",
    ".svg",
    ".webp",
}

CONTENT_RULES = {
    "private key PEM": re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----"),
    "Windows user path": re.compile(r"(?i)\b[A-Z]:\\Users\\"),
    "Windows absolute path": re.compile(r"(?i)(?<![A-Za-z])[A-Z]:\\"),
    "private network IP": re.compile(
        r"(?<![\d.])(?:10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|"
        r"172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3})(?![\d.])"
    ),
    "hard-coded adb serial": re.compile(r"\badb\s+-s\s+[0-9A-Za-z._-]{6,}\b"),
    "email address": re.compile(r"\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b"),
    "long query token": re.compile(
        r"(?i)\b(?:u8_token|access_token|refresh_token|token|secret|password|passwd)="
        r"[A-Za-z0-9._~-]{12,}"
    ),
    "long bearer token": re.compile(r"\bBearer\s+[A-Za-z0-9._~-]{16,}"),
    "official CDN host": re.compile(r"(?i)web\.hycdn\.cn|hycdn\.cn/arknights"),
    "official asset bundle": re.compile(
        r"(?i)framework-res\.apk|latest-feed\.json|emojis-embedded\.json|emojis-sheet\.png"
    ),
    "embedded image data URL": re.compile(r"data:image/(?:png|jpe?g|webp|gif);base64,", re.I),
}


def validate_path(relative_path: str) -> list[str]:
    path = PurePosixPath(relative_path)
    errors: list[str] = []
    if path.is_absolute() or ".." in path.parts or not path.parts:
        return [f"{relative_path}: invalid relative path"]
    if len(path.parts) == 1:
        if path.name not in ALLOWED_ROOT_FILES:
            errors.append(f"{relative_path}: root file is not in the public allowlist")
    elif path.parts[0] not in ALLOWED_ROOTS:
        errors.append(f"{relative_path}: top-level directory is not in the public allowlist")
    for part in path.parts:
        if part in FORBIDDEN_PARTS:
            errors.append(f"{relative_path}: forbidden directory component {part!r}")
        if part.startswith(".tmp"):
            errors.append(f"{relative_path}: temporary path is forbidden")
    if path.name == "rhodes-posts.json":
        errors.append(f"{relative_path}: personal/generated posts config is forbidden")
    if path.suffix.lower() in FORBIDDEN_SUFFIXES:
        errors.append(f"{relative_path}: forbidden file type {path.suffix!r}")
    return errors


def scan_content(relative_path: str, text: str) -> list[str]:
    errors: list[str] = []
    for label, pattern in CONTENT_RULES.items():
        if pattern.search(text):
            errors.append(f"{relative_path}: matched forbidden content rule: {label}")
    return errors


def tracked_files(root: Path) -> list[str]:
    result = subprocess.run(
        ["git", "ls-files", "-z"],
        cwd=str(root),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=True,
    )
    return [item.decode("utf-8") for item in result.stdout.split(b"\0") if item]


def validate_repository(root: Path) -> tuple[list[str], int]:
    errors: list[str] = []
    files = tracked_files(root)
    for relative in files:
        errors.extend(validate_path(relative))
        path = root / relative
        if not path.is_file():
            errors.append(f"{relative}: tracked file is missing from the working tree")
            continue
        size = path.stat().st_size
        if size > MAX_FILE_BYTES:
            errors.append(f"{relative}: file is too large ({size} bytes)")
            continue
        raw = path.read_bytes()
        try:
            text = raw.decode("utf-8-sig")
        except UnicodeDecodeError:
            errors.append(f"{relative}: tracked file is not UTF-8 text")
            continue
        errors.extend(scan_content(relative, text))
    return errors, len(files)


def main() -> int:
    try:
        errors, count = validate_repository(ROOT)
    except (OSError, subprocess.CalledProcessError) as exc:
        print(f"public-tree check failed to run: {exc}", file=sys.stderr)
        return 2
    if errors:
        print("public-tree check failed:", file=sys.stderr)
        for error in errors:
            print(f"  - {error}", file=sys.stderr)
        return 1
    print(f"public-tree check passed: {count} tracked files")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
