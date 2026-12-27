import sys
import unittest
from pathlib import Path


SCRIPTS = Path(__file__).resolve().parent
if str(SCRIPTS) not in sys.path:
    sys.path.insert(0, str(SCRIPTS))

import check_public_tree  # noqa: E402


class PublicTreeRulesTests(unittest.TestCase):
    def test_allowed_core_paths(self):
        self.assertEqual(check_public_tree.validate_path("shared/go/postsrewrite/rewrite.go"), [])
        self.assertEqual(check_public_tree.validate_path("android-proxy-app/src/com/rhodes/proxy/MainActivity.java"), [])
        self.assertEqual(check_public_tree.validate_path("ios-proxy-on-linux/arp_linux.go"), [])
        self.assertEqual(check_public_tree.validate_path("ios-proxy-on-windows/main.go"), [])
        self.assertEqual(check_public_tree.validate_path("README.md"), [])
        self.assertEqual(check_public_tree.validate_path("CHANGELOG.md"), [])
        self.assertEqual(check_public_tree.validate_path("CONTRIBUTING.md"), [])
        self.assertEqual(check_public_tree.validate_path(".github/ISSUE_TEMPLATE/bug_report.yml"), [])
        self.assertEqual(check_public_tree.validate_path("docs/troubleshooting.md"), [])

    def test_rejects_private_and_local_paths(self):
        for path in (
            "rhodes-posts.json",
            "archive/anything.txt",
            "post-builder/emoji.png",
            "windows-proxy/certs/ca.key",
            "android-proxy-app/build/RhodesProxy.apk",
            "ios-proxy-on-windows/rhodes-ios-proxy.exe",
            "shared/generated.log",
        ):
            self.assertTrue(check_public_tree.validate_path(path), path)

    def test_content_rules_reject_sensitive_values(self):
        private_ip = ".".join(("192", "168", "1", "20"))
        key_marker = "-----BEGIN " + "PRIVATE KEY-----"
        cdn_host = "web." + "hycdn.cn"
        sample = "\n".join(
            (
                private_ip,
                key_marker,
                cdn_host,
                "adb -s " + "abcdef123456",
            )
        )
        errors = check_public_tree.scan_content("docs/example.md", sample)
        labels = " ".join(errors)
        for expected in ("private network IP", "private key PEM", "official CDN host", "hard-coded adb serial"):
            self.assertIn(expected, labels)

    def test_clean_text_passes(self):
        self.assertEqual(
            check_public_tree.scan_content("docs/example.md", "Use <device-serial> and 127.0.0.1."),
            [],
        )


if __name__ == "__main__":
    unittest.main()
