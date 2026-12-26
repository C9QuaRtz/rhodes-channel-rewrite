import json
import subprocess
import sys
import unittest
from pathlib import Path


HERE = Path(__file__).resolve().parent


class BuilderTests(unittest.TestCase):
    def test_emoji_metadata_has_no_artwork(self):
        emojis = json.loads((HERE / "emojis.json").read_text(encoding="utf-8"))
        self.assertEqual(len(emojis), 25)
        for item in emojis:
            self.assertEqual(set(item), {"code", "unicode"})
            self.assertRegex(item["code"], r"^[A-Za-z0-9_-]{2,32}$")
            self.assertIsInstance(item["unicode"], list)

    def test_generated_builder_is_clean_and_self_contained(self):
        subprocess.run([sys.executable, str(HERE / "build.py")], check=True)
        html = (HERE / "post-builder.html").read_text(encoding="utf-8")
        self.assertNotIn("__EMOJI_DATA_JSON__", html)
        self.assertNotIn("/*__APP_JS__*/", html)
        self.assertNotIn("item.dataUrl", html)
        cdn_host = "web." + "hycdn" + ".cn"
        embedded_image = "data:" + "image/png;base64,"
        self.assertNotIn(cdn_host, html.lower())
        self.assertNotIn(embedded_image, html.lower())
        self.assertIn("ExampleUser", html)
        for code in ("q9Oz", "GsO3", "TS2s"):
            self.assertIn(f'"{code}"', html)


if __name__ == "__main__":
    unittest.main()
