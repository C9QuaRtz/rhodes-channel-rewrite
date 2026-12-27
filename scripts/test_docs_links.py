import re
import subprocess
import unittest
from pathlib import Path
from urllib.parse import unquote


ROOT = Path(__file__).resolve().parent.parent
FENCE_RE = re.compile(r"^\s*(```|~~~)")
INLINE_CODE_RE = re.compile(r"``[^`]*``|`[^`]*`")
LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)\s]+)(?:\s+\"[^\"]*\")?\)")
SCHEME_RE = re.compile(r"^[A-Za-z][A-Za-z0-9+.-]*:")


def public_markdown_files() -> list[Path]:
    result = subprocess.run(
        ["git", "ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", "*.md"],
        cwd=ROOT,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=True,
    )
    return [
        ROOT / item.decode("utf-8")
        for item in result.stdout.split(b"\0")
        if item
    ]


def iter_relative_links(text: str):
    in_fence = False
    for line_number, line in enumerate(text.splitlines(), start=1):
        if FENCE_RE.match(line):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        plain = INLINE_CODE_RE.sub("", line)
        for match in LINK_RE.finditer(plain):
            target = match.group(1).strip("<>")
            if not target or target.startswith("#") or SCHEME_RE.match(target):
                continue
            target = target.split("#", 1)[0].split("?", 1)[0]
            if target:
                yield line_number, unquote(target)


class DocumentationLinkTests(unittest.TestCase):
    def test_relative_markdown_links_resolve(self):
        files = public_markdown_files()
        self.assertTrue(files)
        broken: list[str] = []
        for markdown_file in files:
            text = markdown_file.read_text(encoding="utf-8")
            for line_number, target in iter_relative_links(text):
                if target.startswith("/"):
                    candidate = ROOT / target.lstrip("/")
                else:
                    candidate = markdown_file.parent / target
                if not candidate.exists():
                    relative_file = markdown_file.relative_to(ROOT).as_posix()
                    broken.append(f"{relative_file}:{line_number} -> {target}")
        self.assertEqual(broken, [], "broken Markdown links:\n" + "\n".join(broken))


if __name__ == "__main__":
    unittest.main()
