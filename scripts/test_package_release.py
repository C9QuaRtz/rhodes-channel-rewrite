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
        self.windows_exe.write_bytes(b"MZ-windows")
        self.ios_exe.write_bytes(b"MZ-ios")
        self.linux_exe.write_bytes(b"\x7fELF-linux")
        self.android_apk.write_bytes(b"PK-android")

    def test_package_release_writes_all_bundles(self):
        windows_zip, ios_zip, linux_zip, android_zip = package_release.package_release(
            package_release.ROOT,
            self.windows_exe,
            self.ios_exe,
            self.linux_exe,
            self.android_apk,
            self.output_dir,
        )
        self.assertEqual(windows_zip, self.output_dir / "windows-proxy.zip")
        self.assertEqual(ios_zip, self.output_dir / "ios-proxy-on-windows.zip")
        self.assertEqual(linux_zip, self.output_dir / "ios-proxy-on-linux.zip")
        self.assertEqual(android_zip, self.output_dir / "android-proxy.zip")
        self.assertTrue(windows_zip.is_file())
        self.assertTrue(ios_zip.is_file())
        self.assertTrue(linux_zip.is_file())
        self.assertTrue(android_zip.is_file())
        self.assertFalse((self.output_dir / "ios-cve-proxy.zip").exists())

    def test_windows_bundle_contains_runtime_files(self):
        bundle = package_release.build_windows_bundle(
            package_release.ROOT,
            self.windows_exe,
            self.output_dir / "windows-proxy.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "windows-proxy/windows-proxy.exe",
                    "windows-proxy/start.py",
                    "windows-proxy/stop.py",
                    "windows-proxy/install-ca.ps1",
                    "windows-proxy/install-ca.cmd",
                    "windows-proxy/uninstall-ca.ps1",
                    "windows-proxy/uninstall-ca.cmd",
                    "windows-proxy/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("windows-proxy/windows-proxy.exe"), b"MZ-windows")

    def test_ios_bundle_contains_runtime_files(self):
        bundle = package_release.build_ios_bundle(
            package_release.ROOT,
            self.ios_exe,
            self.output_dir / "ios-proxy-on-windows.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "ios-proxy-on-windows/rhodes-ios-proxy.exe",
                    "ios-proxy-on-windows/start.py",
                    "ios-proxy-on-windows/run.ps1",
                    "ios-proxy-on-windows/stop.ps1",
                    "ios-proxy-on-windows/allow-firewall.ps1",
                    "ios-proxy-on-windows/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("ios-proxy-on-windows/rhodes-ios-proxy.exe"), b"MZ-ios")

    def test_linux_bundle_contains_runtime_files_and_builder(self):
        bundle = package_release.build_linux_bundle(
            package_release.ROOT,
            self.linux_exe,
            self.output_dir / "ios-proxy-on-linux.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "ios-proxy-on-linux/rhodes-ios-proxy",
                    "ios-proxy-on-linux/start.sh",
                    "ios-proxy-on-linux/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("ios-proxy-on-linux/rhodes-ios-proxy"), b"\x7fELF-linux")
            start_mode = archive.getinfo("ios-proxy-on-linux/start.sh").external_attr >> 16
            self.assertTrue(start_mode & 0o111, oct(start_mode))
            self.assertIn(b"ExampleUser", archive.read("post-builder.html"))

    def test_android_bundle_contains_runtime_files(self):
        bundle = package_release.build_android_bundle(
            package_release.ROOT,
            self.android_apk,
            self.output_dir / "android-proxy.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "android-proxy-app/RhodesProxy.apk",
                    "android-proxy-app/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("android-proxy-app/RhodesProxy.apk"), b"PK-android")

    def test_cli_builds_only_selected_bundle(self):
        result = package_release.main(
            [
                "--bundle",
                "android",
                "--android-apk",
                str(self.android_apk),
                "--output-dir",
                str(self.output_dir),
            ]
        )
        self.assertEqual(result, 0)
        self.assertTrue((self.output_dir / "android-proxy.zip").is_file())
        self.assertFalse((self.output_dir / "windows-proxy.zip").exists())
        self.assertFalse((self.output_dir / "ios-proxy-on-windows.zip").exists())
        self.assertFalse((self.output_dir / "ios-proxy-on-linux.zip").exists())

    def test_cli_builds_linux_bundle(self):
        result = package_release.main(
            [
                "--bundle",
                "linux",
                "--linux-exe",
                str(self.linux_exe),
                "--output-dir",
                str(self.output_dir),
            ]
        )
        self.assertEqual(result, 0)
        self.assertTrue((self.output_dir / "ios-proxy-on-linux.zip").is_file())
        self.assertFalse((self.output_dir / "windows-proxy.zip").exists())
        self.assertFalse((self.output_dir / "android-proxy.zip").exists())

    def test_missing_binary_is_rejected(self):
        with self.assertRaises(FileNotFoundError):
            package_release.build_windows_bundle(
                package_release.ROOT,
                self.output_dir / "missing.exe",
                self.output_dir / "windows-proxy.zip",
            )
        with self.assertRaises(FileNotFoundError):
            package_release.build_linux_bundle(
                package_release.ROOT,
                self.output_dir / "missing-linux",
                self.output_dir / "ios-proxy-on-linux.zip",
            )
        with self.assertRaises(FileNotFoundError):
            package_release.build_android_bundle(
                package_release.ROOT,
                self.output_dir / "missing.apk",
                self.output_dir / "android-proxy.zip",
            )


if __name__ == "__main__":
    unittest.main()
