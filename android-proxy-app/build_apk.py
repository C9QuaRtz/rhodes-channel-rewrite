"""Build the Rhodes Proxy APK with locally installed Go, JDK and Android SDK tools.

Required tools:
  - Go 1.24+ (GO environment variable or ``go`` on PATH)
  - JDK 17+ (JAVA_HOME or javac/java/keytool on PATH)
  - Android SDK build-tools and a platform android.jar
    (ANDROID_HOME / ANDROID_SDK_ROOT, or explicit ANDROID_BUILD_TOOLS and
    ANDROID_PLATFORM_JAR overrides)

Optional release signing:
  ANDROID_KEYSTORE, ANDROID_KEYSTORE_PASSWORD, ANDROID_KEY_ALIAS,
  ANDROID_KEY_PASSWORD. Without them, a local debug keystore is generated under
  android-proxy-app/build/ and ignored by Git.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import secrets
import shutil
import subprocess
import sys
import zipfile
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
APP = ROOT / "android-proxy-app"
BUILD = APP / "build"
DEFAULT_OUTPUT = BUILD / "RhodesProxy.apk"


def log_command(args: list[str]) -> None:
    print("+", " ".join(str(arg) for arg in args), flush=True)


def run(
    args: list[str],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    quiet: bool = False,
) -> None:
    if not quiet:
        log_command(args)
    subprocess.run(args, cwd=str(cwd) if cwd else None, env=env, check=True)


def find_go() -> str:
    candidate = os.environ.get("GO") or shutil.which("go")
    if not candidate:
        raise SystemExit("找不到 Go 1.24+；请设置 GO 或将 go 加入 PATH")
    return candidate


def find_jdk() -> dict[str, str]:
    java_home = os.environ.get("JAVA_HOME")
    if java_home:
        bin_dir = Path(java_home).expanduser() / "bin"
        tools = {}
        for name in ("java", "javac", "jar", "keytool"):
            found = find_file(bin_dir, name, executable=True)
            if found is None:
                raise SystemExit(f"JAVA_HOME 中缺少 {name}: {bin_dir}")
            tools[name] = str(found)
        return tools
    tools = {}
    for name in ("java", "javac", "jar", "keytool"):
        found = shutil.which(name)
        if not found:
            raise SystemExit(f"找不到 {name}；请设置 JAVA_HOME 或安装 JDK 17+")
        tools[name] = found
    return tools


def find_file(directory: Path, name: str, *, executable: bool = False) -> Path | None:
    suffixes = ("", ".exe", ".bat", ".cmd") if executable else ("",)
    for suffix in suffixes:
        candidate = directory / (name + suffix)
        if candidate.is_file():
            return candidate
    return None


def version_key(path: Path) -> tuple[int, ...]:
    return tuple(int(part) for part in re.findall(r"\d+", path.name))


def highest_directory(parent: Path, pattern: str) -> Path | None:
    if not parent.is_dir():
        return None
    matches = [path for path in parent.glob(pattern) if path.is_dir()]
    if not matches:
        return None
    return max(matches, key=version_key)


def find_android_tools() -> tuple[Path, Path, Path, Path, Path, Path]:
    build_tools_env = os.environ.get("ANDROID_BUILD_TOOLS")
    platform_jar_env = os.environ.get("ANDROID_PLATFORM_JAR")
    sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT")

    if build_tools_env:
        build_tools = Path(build_tools_env).expanduser().resolve()
    elif sdk:
        build_tools = highest_directory(Path(sdk).expanduser() / "build-tools", "*")
        if build_tools is None:
            raise SystemExit(f"Android SDK 中没有 build-tools: {sdk}")
    else:
        raise SystemExit("需要 ANDROID_HOME / ANDROID_SDK_ROOT，或设置 ANDROID_BUILD_TOOLS")

    aapt2 = find_file(build_tools, "aapt2", executable=True)
    zipalign = find_file(build_tools, "zipalign", executable=True)
    d8_jar = build_tools / "lib" / "d8.jar"
    apksigner_jar = build_tools / "lib" / "apksigner.jar"
    for label, path in (("aapt2", aapt2), ("zipalign", zipalign)):
        if path is None:
            raise SystemExit(f"build-tools 中缺少 {label}: {build_tools}")
    for label, path in (("d8.jar", d8_jar), ("apksigner.jar", apksigner_jar)):
        if not path.is_file():
            raise SystemExit(f"build-tools 中缺少 {label}: {path}")

    platform_jar: Path | None = None
    if platform_jar_env:
        platform_jar = Path(platform_jar_env).expanduser().resolve()
    elif sdk:
        platforms = Path(sdk).expanduser() / "platforms"
        if platforms.is_dir():
            for platform in sorted(platforms.iterdir(), key=version_key, reverse=True):
                candidate = platform / "android.jar"
                if candidate.is_file():
                    platform_jar = candidate
                    break
    if platform_jar is None or not platform_jar.is_file():
        raise SystemExit("找不到 Android platform android.jar；请设置 ANDROID_HOME 或 ANDROID_PLATFORM_JAR")

    return build_tools, aapt2, zipalign, d8_jar, apksigner_jar, platform_jar


def build_assets(go_binary: str) -> Path:
    assets = BUILD / "assets"
    if assets.exists():
        shutil.rmtree(assets)
    assets.mkdir(parents=True, exist_ok=True)

    env = os.environ.copy()
    env.update({"GOOS": "android", "GOARCH": "arm64", "CGO_ENABLED": "0"})
    run(
        [
            go_binary,
            "build",
            "-trimpath",
            "-ldflags",
            "-s -w",
            "-o",
            str(assets / "rhodes-proxy"),
            ".",
        ],
        cwd=ROOT / "android-proxy",
        env=env,
    )

    default_config = {
        "version": 1,
        "kind": "rhodes-posts",
        "placement": {"officialIndex": 0},
        "posts": [],
    }
    (assets / "posts.default.json").write_text(
        json.dumps(default_config, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    for script in sorted((APP / "scripts").glob("*.sh")):
        shutil.copyfile(script, assets / script.name)
    return assets


def compile_java(jdk: dict[str, str], d8_jar: Path) -> Path:
    compile_dir = BUILD / "compile"
    if compile_dir.exists():
        shutil.rmtree(compile_dir)
    stubs_classes = compile_dir / "stubs-classes"
    app_classes = compile_dir / "classes"
    stubs_classes.mkdir(parents=True)
    app_classes.mkdir(parents=True)

    stub_files = sorted(str(path) for path in (APP / "stubs").rglob("*.java"))
    run(
        [
            jdk["javac"],
            "--release",
            "8",
            "-Xlint:-options",
            "-d",
            str(stubs_classes),
            *stub_files,
        ]
    )
    stubs_jar = compile_dir / "stubs.jar"
    run([jdk["jar"], "cf", str(stubs_jar), "-C", str(stubs_classes), "."])

    app_source = APP / "src" / "com" / "rhodes" / "proxy" / "MainActivity.java"
    run(
        [
            jdk["javac"],
            "--release",
            "8",
            "-Xlint:-options",
            "-classpath",
            str(stubs_jar),
            "-d",
            str(app_classes),
            str(app_source),
        ]
    )

    dex_dir = compile_dir / "dex"
    dex_dir.mkdir(parents=True)
    class_files = sorted(str(path) for path in app_classes.rglob("*.class"))
    run(
        [
            jdk["java"],
            "-cp",
            str(d8_jar),
            "com.android.tools.r8.D8",
            "--release",
            "--min-api",
            "26",
            "--lib",
            str(stubs_jar),
            "--output",
            str(dex_dir),
            *class_files,
        ]
    )
    return dex_dir


def local_debug_keystore(jdk: dict[str, str]) -> tuple[Path, str, str, str]:
    keystore = BUILD / "local-debug.keystore"
    password_file = BUILD / "local-debug.pass"
    alias = "rhodes-debug"
    if keystore.exists() and password_file.exists():
        password = password_file.read_text(encoding="utf-8").strip()
        if password:
            return keystore, password, alias, password
    password = secrets.token_hex(20)
    if keystore.exists():
        keystore.unlink()
    run(
        [
            jdk["keytool"],
            "-genkeypair",
            "-keystore",
            str(keystore),
            "-storepass",
            password,
            "-alias",
            alias,
            "-keypass",
            password,
            "-keyalg",
            "RSA",
            "-keysize",
            "2048",
            "-validity",
            "10000",
            "-dname",
            "CN=Rhodes Proxy Local Debug",
        ],
        quiet=True,
    )
    password_file.write_text(password + "\n", encoding="utf-8")
    try:
        password_file.chmod(0o600)
    except OSError:
        pass
    return keystore, password, alias, password


def signing_material(jdk: dict[str, str]) -> tuple[Path, str, str, str]:
    names = (
        "ANDROID_KEYSTORE",
        "ANDROID_KEYSTORE_PASSWORD",
        "ANDROID_KEY_ALIAS",
        "ANDROID_KEY_PASSWORD",
    )
    values = {name: os.environ.get(name, "") for name in names}
    if not any(values.values()):
        return local_debug_keystore(jdk)
    missing = [name for name, value in values.items() if not value]
    if missing:
        raise SystemExit("Android 签名环境变量不完整，缺少: " + ", ".join(missing))
    keystore = Path(values["ANDROID_KEYSTORE"]).expanduser().resolve()
    if not keystore.is_file():
        raise SystemExit(f"找不到 Android 签名库: {keystore}")
    return (
        keystore,
        values["ANDROID_KEYSTORE_PASSWORD"],
        values["ANDROID_KEY_ALIAS"],
        values["ANDROID_KEY_PASSWORD"],
    )


def package_apk(
    assets: Path,
    dex_dir: Path,
    android_tools: tuple[Path, Path, Path, Path, Path, Path],
    jdk: dict[str, str],
    output: Path,
) -> Path:
    _, aapt2, zipalign, _, apksigner_jar, platform_jar = android_tools
    BUILD.mkdir(parents=True, exist_ok=True)
    base_apk = BUILD / "base.apk"
    run(
        [
            str(aapt2),
            "link",
            "--manifest",
            str(APP / "AndroidManifest.xml"),
            "-I",
            str(platform_jar),
            "-A",
            str(assets),
            "--min-sdk-version",
            "26",
            "--target-sdk-version",
            "35",
            "-o",
            str(base_apk),
        ]
    )

    unsigned_apk = BUILD / "unsigned.apk"
    shutil.copyfile(base_apk, unsigned_apk)
    with zipfile.ZipFile(unsigned_apk, "a", zipfile.ZIP_DEFLATED) as archive:
        archive.write(dex_dir / "classes.dex", "classes.dex")

    aligned_apk = BUILD / "aligned.apk"
    run([str(zipalign), "-f", "4", str(unsigned_apk), str(aligned_apk)])

    keystore, store_password, alias, key_password = signing_material(jdk)
    output.parent.mkdir(parents=True, exist_ok=True)
    run(
        [
            jdk["java"],
            "-jar",
            str(apksigner_jar),
            "sign",
            "--ks",
            str(keystore),
            "--ks-pass",
            f"pass:{store_password}",
            "--ks-key-alias",
            alias,
            "--key-pass",
            f"pass:{key_password}",
            "--out",
            str(output),
            str(aligned_apk),
        ],
        quiet=True,
    )
    run([jdk["java"], "-jar", str(apksigner_jar), "verify", "--verbose", "--print-certs", str(output)])
    return output


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="构建 Rhodes Proxy Android APK")
    parser.add_argument("--output", default=str(DEFAULT_OUTPUT), help="输出 APK 路径")
    args = parser.parse_args(argv)

    go_binary = find_go()
    jdk = find_jdk()
    android_tools = find_android_tools()
    BUILD.mkdir(parents=True, exist_ok=True)
    assets = build_assets(go_binary)
    dex_dir = compile_java(jdk, android_tools[3])
    output = Path(args.output).expanduser().resolve()
    apk = package_apk(assets, dex_dir, android_tools, jdk, output)
    print(f"\nAPK: {apk} ({apk.stat().st_size} bytes)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
