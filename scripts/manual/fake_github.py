#!/usr/bin/env python3
"""Fake GitHub Releases API and health endpoint for ShipGo manual tests.

The API serves the same two assets ShipGo expects from a real release. The
health endpoint reports 200 only while the current symlink points at a staged
release, unless that release is listed in the fail-tag file.
"""

import argparse
import json
import os
import signal
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

REPO = "example/demo-api"
ASSET = "demo-api-linux-amd64"


def read_text(path, default=""):
    try:
        with open(path, "r", encoding="utf-8") as f:
            return f.read().strip()
    except FileNotFoundError:
        return default


class APIHandler(BaseHTTPRequestHandler):
    server_version = "FakeGitHub/1.0"

    def log_message(self, fmt, *args):
        sys.stderr.write("api: " + (fmt % args) + "\n")

    def do_GET(self):
        cfg = self.server.cfg
        if cfg.token and self.headers.get("Authorization") != "Bearer " + cfg.token:
            self.send_error(401)
            return

        path = urlparse(self.path).path
        if path == f"/repos/{REPO}/releases/latest":
            tag = read_text(cfg.tag_file)
            if not tag:
                self.send_error(503, "no tag")
                return
            body = json.dumps(
                {
                    "tag_name": tag,
                    "draft": False,
                    "prerelease": False,
                    "assets": [
                        {"id": 1, "name": ASSET},
                        {"id": 2, "name": ASSET + ".sig"},
                    ],
                }
            ).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return

        prefix = f"/repos/{REPO}/releases/assets/"
        if path.startswith(prefix):
            tag = read_text(cfg.tag_file)
            names = {"1": ASSET, "2": ASSET + ".sig"}
            name = names.get(path[len(prefix):])
            if not tag or not name:
                self.send_error(404)
                return
            file_path = os.path.join(cfg.assets, tag, name)
            try:
                with open(file_path, "rb") as f:
                    data = f.read()
            except FileNotFoundError:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return

        self.send_error(404)


class HealthHandler(BaseHTTPRequestHandler):
    server_version = "FakeApp/1.0"

    def log_message(self, fmt, *args):
        sys.stderr.write("health: " + (fmt % args) + "\n")

    def do_GET(self):
        cfg = self.server.cfg
        if urlparse(self.path).path != "/health":
            self.send_error(404)
            return

        tag = ""
        try:
            tag = os.path.basename(os.readlink(cfg.current_link))
        except OSError:
            pass
        fail_tag = read_text(cfg.fail_tag_file)
        code = 200 if tag and tag != fail_tag else 503
        body = f"tag={tag or 'none'} fail={fail_tag or 'none'}\n".encode()
        self.send_response(code)
        self.send_header("Content-Type", "text/plain")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--assets", required=True, help="directory containing TAG/asset files")
    p.add_argument("--tag-file", required=True, help="file containing the latest tag")
    p.add_argument("--api-port", type=int, required=True)
    p.add_argument("--health-port", type=int, required=True)
    p.add_argument("--current-link", required=True, help="ShipGo current symlink")
    p.add_argument("--fail-tag-file", required=True, help="tag whose health check must fail")
    p.add_argument("--token", default="", help="required bearer token; empty disables auth")
    args = p.parse_args()

    api = ThreadingHTTPServer(("127.0.0.1", args.api_port), APIHandler)
    api.cfg = args
    health = ThreadingHTTPServer(("127.0.0.1", args.health_port), HealthHandler)
    health.cfg = args

    for server, name in ((api, "api"), (health, "health")):
        threading.Thread(target=server.serve_forever, daemon=True).start()
        print(f"{name} ready on 127.0.0.1:{server.server_address[1]}", flush=True)

    stop = threading.Event()

    def handle(_signum, _frame):
        stop.set()

    signal.signal(signal.SIGTERM, handle)
    signal.signal(signal.SIGINT, handle)
    stop.wait()

    api.shutdown()
    health.shutdown()


if __name__ == "__main__":
    main()
