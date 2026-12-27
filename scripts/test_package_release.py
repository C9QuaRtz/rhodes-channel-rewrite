import contextlib
import io
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path


SCRIPTS = Path(__file__).resolve().parent
if str(SCRIPTS) not in sys.path:
    sys.path.insert(0, str(SCRIPTS))

import package_release  # noqa: E402


class PackageReleaseTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.output_dir = Path(self.temporary.name)
        self.windows_exe = self.output_dir / "windows-proxy.exe"
        self.ios_exe = self.output_dir / "rhodes-ios-proxy.exe"
        self.linux_exe = self.output_dir / "rhodes-ios-proxy-linux"
        self.android_apk = self.output_dir / "RhodesProxy.apk"
        self.release_version = "v1.1.1"
        self.windows_exe.write_bytes(b"MZ-windows")
        self.ios_exe.write_bytes(b"MZ-ios")
        self.linux_exe.write_bytes(b"\x7fELF-linux")
        self.android_apk.write_bytes(b"PK-android")

    def test_bundle_filenames_include_arch_and_v_version(self):
        self.assertEqual(
            package_release.bundle_filename("windows", self.release_version),
            "windows-proxy-amd64-v1.1.1.zip",
        )
        self.assertEqual(
            package_release.bundle_filename("ios", self.release_version),
            "ios-proxy-on-windows-amd64-v1.1.1.zip",
        )
        self.assertEqual(
            package_release.bundle_filename("linux", self.release_version),
            "ios-proxy-on-linux-amd64-v1.1.1.zip",
        )
        self.assertEqual(
            package_release.bundle_filename("android", self.release_version),
            "android-proxy-app-arm64-v1.1.1.zip",
        )
        with self.assertRaises(ValueError):
            package_release.bundle_filename("windows", "1.1.1")

    def test_package_release_writes_all_bundles(self):
        windows_zip, ios_zip, linux_zip, android_zip = package_release.package_release(
            package_release.ROOT,
            self.windows_exe,
            self.ios_exe,
            self.linux_exe,
            self.android_apk,
            self.output_dir,
            release_version=self.release_version,
        )
        self.assertEqual(windows_zip, self.output_dir / "windows-proxy-amd64-v1.1.1.zip")
        self.assertEqual(ios_zip, self.output_dir / "ios-proxy-on-windows-amd64-v1.1.1.zip")
        self.assertEqual(linux_zip, self.output_dir / "ios-proxy-on-linux-amd64-v1.1.1.zip")
        self.assertEqual(android_zip, self.output_dir / "android-proxy-app-arm64-v1.1.1.zip")
        self.assertTrue(windows_zip.is_file())
        self.assertTrue(ios_zip.is_file())
        self.assertTrue(linux_zip.is_file())
        self.assertTrue(android_zip.is_file())
        self.assertFalse((self.output_dir / "windows-proxy.zip").exists())
        self.assertFalse((self.output_dir / "android-proxy.zip").exists())
        self.assertFalse((self.output_dir / "ios-cve-proxy.zip").exists())

    def test_windows_bundle_contains_runtime_files(self):
        bundle = package_release.build_windows_bundle(
            package_release.ROOT,
            self.windows_exe,
            self.output_dir / "windows-proxy-amd64-v1.1.1.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "runtime/windows-proxy.exe",
                    "runtime/start.py",
                    "runtime/stop.py",
                    "runtime/install-ca.ps1",
                    "runtime/install-ca.cmd",
                    "runtime/uninstall-ca.ps1",
                    "runtime/uninstall-ca.cmd",
                    "runtime/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "docs/troubleshooting.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("runtime/windows-proxy.exe"), b"MZ-windows")

    def test_ios_bundle_contains_runtime_files(self):
        bundle = package_release.build_ios_bundle(
            package_release.ROOT,
            self.ios_exe,
            self.output_dir / "ios-proxy-on-windows-amd64-v1.1.1.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "runtime/rhodes-ios-proxy.exe",
                    "runtime/start.py",
                    "runtime/run.ps1",
                    "runtime/stop.ps1",
                    "runtime/allow-firewall.ps1",
                    "runtime/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "docs/troubleshooting.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("runtime/rhodes-ios-proxy.exe"), b"MZ-ios")

    def test_linux_bundle_contains_runtime_files_and_builder(self):
        bundle = package_release.build_linux_bundle(
            package_release.ROOT,
            self.linux_exe,
            self.output_dir / "ios-proxy-on-linux-amd64-v1.1.1.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "runtime/rhodes-ios-proxy",
                    "runtime/start.sh",
                    "runtime/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "docs/troubleshooting.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("runtime/rhodes-ios-proxy"), b"\x7fELF-linux")
            start_mode = archive.getinfo("runtime/start.sh").external_attr >> 16
            self.assertTrue(start_mode & 0o111, oct(start_mode))
            self.assertIn(b"ExampleUser", archive.read("post-builder.html"))

    def test_android_bundle_contains_runtime_files(self):
        bundle = package_release.build_android_bundle(
            package_release.ROOT,
            self.android_apk,
            self.output_dir / "android-proxy-app-arm64-v1.1.1.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "runtime/RhodesProxy.apk",
                    "runtime/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "docs/troubleshooting.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("runtime/RhodesProxy.apk"), b"PK-android")

    def test_cli_builds_only_selected_bundle(self):
        result = package_release.main(
            [
                "--bundle",
                "android",
                "--release-version",
                self.release_version,
                "--android-apk",
                str(self.android_apk),
                "--output-dir",
                str(self.output_dir),
            ]
        )
        self.assertEqual(result, 0)
        self.assertTrue((self.output_dir / "android-proxy-app-arm64-v1.1.1.zip").is_file())
        self.assertFalse((self.output_dir / "windows-proxy.zip").exists())
        self.assertFalse((self.output_dir / "ios-proxy-on-windows.zip").exists())
        self.assertFalse((self.output_dir / "ios-proxy-on-linux.zip").exists())
        self.assertFalse((self.output_dir / "android-proxy.zip").exists())

    def test_cli_builds_linux_bundle(self):
        result = package_release.main(
            [
                "--bundle",
                "linux",
                "--release-version",
                self.release_version,
                "--linux-exe",
                str(self.linux_exe),
                "--output-dir",
                str(self.output_dir),
            ]
        )
        self.assertEqual(result, 0)
        self.assertTrue((self.output_dir / "ios-proxy-on-linux-amd64-v1.1.1.zip").is_file())
        self.assertFalse((self.output_dir / "windows-proxy.zip").exists())
        self.assertFalse((self.output_dir / "android-proxy.zip").exists())

    def test_cli_prints_versioned_asset_names(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            result = package_release.main(
                ["--release-version", self.release_version, "--print-asset-names"]
            )
        self.assertEqual(result, 0)
        self.assertEqual(
            output.getvalue().splitlines(),
            [
                "windows-proxy-amd64-v1.1.1.zip",
                "ios-proxy-on-windows-amd64-v1.1.1.zip",
                "ios-proxy-on-linux-amd64-v1.1.1.zip",
                "android-proxy-app-arm64-v1.1.1.zip",
            ],
        )

    def test_cli_rejects_version_without_v_prefix(self):
        result = package_release.main(
            [
                "--bundle",
                "android",
                "--release-version",
                "1.1.1",
                "--android-apk",
                str(self.android_apk),
                "--output-dir",
                str(self.output_dir),
            ]
        )
        self.assertEqual(result, 2)
        self.assertFalse((self.output_dir / "android-proxy-app-arm64-1.1.1.zip").exists())

    def test_missing_binary_is_rejected(self):
        with self.assertRaises(FileNotFoundError):
            package_release.build_windows_bundle(
                package_release.ROOT,
                self.output_dir / "missing.exe",
                self.output_dir / "windows-proxy-amd64-v1.1.1.zip",
            )
        with self.assertRaises(FileNotFoundError):
            package_release.build_linux_bundle(
                package_release.ROOT,
                self.output_dir / "missing-linux",
                self.output_dir / "ios-proxy-on-linux-amd64-v1.1.1.zip",
            )
        with self.assertRaises(FileNotFoundError):
            package_release.build_android_bundle(
                package_release.ROOT,
                self.output_dir / "missing.apk",
                self.output_dir / "android-proxy-app-arm64-v1.1.1.zip",
            )


if __name__ == "__main__":
    unittest.main()
