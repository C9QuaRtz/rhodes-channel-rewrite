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
        self.windows_exe.write_bytes(b"MZ-windows")
        self.ios_exe.write_bytes(b"MZ-ios")

    def test_package_release_writes_both_bundles(self):
        windows_zip, ios_zip = package_release.package_release(
            package_release.ROOT,
            self.windows_exe,
            self.ios_exe,
            self.output_dir,
        )
        self.assertEqual(windows_zip, self.output_dir / "windows-proxy.zip")
        self.assertEqual(ios_zip, self.output_dir / "ios-cve-proxy.zip")
        self.assertTrue(windows_zip.is_file())
        self.assertTrue(ios_zip.is_file())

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
            self.output_dir / "ios-cve-proxy.zip",
        )
        with zipfile.ZipFile(bundle) as archive:
            self.assertIsNone(archive.testzip())
            self.assertEqual(
                set(archive.namelist()),
                {
                    "ios-cve-proxy/rhodes-ios-proxy.exe",
                    "ios-cve-proxy/start.py",
                    "ios-cve-proxy/run.ps1",
                    "ios-cve-proxy/stop.ps1",
                    "ios-cve-proxy/allow-firewall.ps1",
                    "ios-cve-proxy/README.md",
                    "post-builder.html",
                    "docs/posts-config.md",
                    "LICENSE",
                    "THIRD_PARTY_NOTICES.md",
                },
            )
            self.assertEqual(archive.read("ios-cve-proxy/rhodes-ios-proxy.exe"), b"MZ-ios")

    def test_missing_binary_is_rejected(self):
        with self.assertRaises(FileNotFoundError):
            package_release.build_windows_bundle(
                package_release.ROOT,
                self.output_dir / "missing.exe",
                self.output_dir / "windows-proxy.zip",
            )


if __name__ == "__main__":
    unittest.main()
