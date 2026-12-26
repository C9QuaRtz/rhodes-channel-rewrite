import json
from pathlib import Path


HERE = Path(__file__).resolve().parent
TEMPLATE = HERE / "template.html"
APP_JS = HERE / "app.js"
EMOJI_JSON = HERE / "emojis.json"
OUTPUT = HERE / "post-builder.html"


def main():
    template = TEMPLATE.read_text(encoding="utf-8")
    app_js = APP_JS.read_text(encoding="utf-8")
    emoji_data = json.loads(EMOJI_JSON.read_text(encoding="utf-8"))
    emoji_json = json.dumps(emoji_data, ensure_ascii=False, separators=(",", ":")).replace("</", "<\\/")
    if "__EMOJI_DATA_JSON__" not in template or "/*__APP_JS__*/" not in template:
        raise RuntimeError("template placeholders missing")
    if "</script" in app_js.lower():
        raise RuntimeError("app.js contains a closing script tag")
    html = (
        template.replace("__EMOJI_DATA_JSON__", emoji_json)
        .replace("/*__APP_JS__*/", app_js)
    )
    OUTPUT.write_text(html, encoding="utf-8")
    print(f"wrote {OUTPUT} ({OUTPUT.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
