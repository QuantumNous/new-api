#!/usr/bin/env python3
"""Receive one SIWC OAuth callback on the browser's machine."""
import argparse
import http.server
import time
from urllib.parse import parse_qs, urlsplit


class Callback(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        parsed = urlsplit(self.path)
        query = parse_qs(parsed.query)
        if (
            self.headers.get("Host") != f"127.0.0.1:{self.server.server_port}"
            or parsed.path != "/auth/callback"
            or not query.get("state")
            or not (query.get("code") or query.get("error"))
        ):
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Referrer-Policy", "no-referrer")
        self.end_headers()
        self.wfile.write(b"Copy the full URL from your address bar into New API, then close this page.")
        self.server.received = True

    def log_message(self, *_args):
        # The request URL contains the one-time authorization code.
        pass


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=1455)
    args = parser.parse_args()
    with http.server.HTTPServer(("127.0.0.1", args.port), Callback) as server:
        server.timeout = 1
        server.received = False
        print(f"Listening at http://127.0.0.1:{server.server_port}/auth/callback", flush=True)
        deadline = time.monotonic() + 600
        while not server.received and time.monotonic() < deadline:
            server.handle_request()


if __name__ == "__main__":
    main()
