"""Serve a closed collection fixture for page loading and source previews."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from io import BytesIO
from pathlib import Path
from urllib.parse import urlsplit
import wave

ROOT = Path(__file__).resolve().parent.parent
CARDS = [
    ("windows", "Windows", "View several practice pages together.", "workspace-windows.jpg"),
    ("voice", "Voice", "Choose your language and microphone.", "workspace-voice.jpg"),
    ("plans", "Plans", "Check the steps before sending a command.", "voice-plan.jpg"),
]


def resources():
    cards = "".join(
        f'<article><img src="/images/{slug}" alt="{title}" width="320" height="208">'
        f'<h2>{title}</h2><p>{description}</p></article>'
        for slug, title, description, _ in CARDS
    )
    html = f"""<!doctype html><html lang="en"><meta charset="utf-8">
<title>Reading room</title><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="icon" href="data:,">
<link rel="stylesheet" href="/layout.css">
<h1>Reading room</h1><p id="edition">Waiting for the site script</p>
<main>{cards}</main>
<aside class="promo">Optional announcement</aside>
<p>A two-second silent audio sample exercises media loading.</p>
<audio controls preload="auto" src="/sample.wav"></audio>
<script src="/edition.js"></script><script src="/promo.js"></script></html>"""
    style = """html{font:16px/1.5 system-ui,sans-serif;color-scheme:light dark}
body{max-width:1060px;margin:0 auto;padding:24px}
main{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(260px,100%),1fr));gap:18px}
article,aside{border:1px solid GrayText;border-radius:12px;overflow:hidden}
article :is(h2,p){margin:8px 14px 16px}
img{object-fit:contain;width:100%;height:auto;aspect-ratio:320/208}
aside{margin:20px 0;padding:12px}audio{max-width:100%}"""
    sample = BytesIO()
    with wave.open(sample, "wb") as stream:
        stream.setparams((2, 2, 44100, 0, "NONE", "not compressed"))
        stream.writeframes(bytes(2 * 2 * 44100 * 2))
    data = {
        "/": ("text/html; charset=utf-8", html.encode()),
        "/layout.css": ("text/css", style.encode()),
        "/edition.js": ("text/javascript; charset=utf-8",
                        b'document.getElementById("edition").textContent = "Original edition";'),
        "/promo.js": ("text/javascript; charset=utf-8",
                      b'document.querySelector(".promo").textContent = "Optional script loaded";'),
        "/sample.wav": ("audio/wav", sample.getvalue()),
    }
    for slug, _, _, filename in CARDS:
        data["/images/" + slug] = ("image/jpeg", (ROOT / "docs" / "assets" / filename).read_bytes())
    return data


class Demo(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        path = urlsplit(self.path).path
        if self.headers.get("Host") != f"127.0.0.1:{self.server.server_port}" or path not in self.server.assets:
            self.send_error(404)
            return
        kind, body = self.server.assets[path]
        self.send_response(200)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Security-Policy",
                         "default-src 'none'; script-src 'self'; img-src 'self'; "
                         "style-src 'self'; media-src 'self'; frame-ancestors 'none'")
        if path in {"/", "/edition.js"}:
            self.send_header("X-Aperture-Overrides", "allow")
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    with ThreadingHTTPServer(("127.0.0.1", 0), Demo) as server:
        server.assets = resources()
        print(f"http://127.0.0.1:{server.server_port}", flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
