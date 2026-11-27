#!/usr/bin/env python3
"""Install a local SDK snapshot from a temporary Go module proxy, then call a mock."""

from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, HTTPServer
from io import BytesIO
import json
import os
from pathlib import Path, PurePosixPath
import subprocess
import tarfile
import tempfile
import threading
import zipfile

ROOT = Path(__file__).resolve().parents[1]
VERSION = "v0.0.0-sdk-candidate"
CONSUMER = '''package main

import (
    "context"
    "log"

    zoowork "MODULE_PATH"
)

func main() {
    client, err := zoowork.NewClient(zoowork.Config{})
    if err != nil { log.Fatal(err) }
    defer client.CloseIdleConnections()
    models, err := client.ListModels(context.Background())
    if err != nil { log.Fatal(err) }
    if len(models) != 1 || models[0]["model"] != "synthetic-model" {
        log.Fatal("unexpected model catalog")
    }
}
'''


def working_files():
    names = subprocess.check_output(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"], cwd=ROOT)
    for name in sorted(set(os.fsdecode(names).split("\0")) - {""}):
        item = ROOT / name
        if item.is_file() and not item.is_symlink():
            yield name, item.read_bytes()


def committed_files(ref):
    archive = subprocess.check_output(["git", "archive", "--format=tar", ref], cwd=ROOT)
    with tarfile.open(fileobj=BytesIO(archive), mode="r:") as source:
        for item in source:
            if item.isfile():
                yield item.name, source.extractfile(item).read()


def write_proxy(directory, files, module):
    escaped = "".join("!" + letter.lower() if letter.isupper() else letter for letter in module)
    versions = directory / escaped / "@v"
    versions.mkdir(parents=True)
    (versions / "list").write_text(VERSION + "\n")
    (versions / f"{VERSION}.info").write_text(json.dumps({"Version": VERSION, "Time": "2000-01-01T00:00:00Z"}))
    (versions / f"{VERSION}.mod").write_bytes(files["go.mod"])
    with zipfile.ZipFile(versions / f"{VERSION}.zip", "w", compression=zipfile.ZIP_DEFLATED) as candidate:
        for name, data in files.items():
            relative = PurePosixPath(name)
            if relative.is_absolute() or ".." in relative.parts or any(part.startswith(".git") for part in relative.parts):
                continue
            candidate.writestr(f"{module}@{VERSION}/{relative}", data)


class ModelCatalog(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/service/v1/models" or self.headers.get("Authorization") != "Bearer offline-fixture":
            self.send_error(400)
            return
        result = b'{"models":[{"model":"synthetic-model"}]}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(result)))
        self.end_headers()
        self.wfile.write(result)

    def log_message(self, *_args):
        pass


@contextmanager
def mock_catalog():
    with HTTPServer(("127.0.0.1", 0), ModelCatalog) as server:
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}/service/v1"
        finally:
            server.shutdown()
            worker.join()


def main():
    import argparse

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ref", help="package a committed Git ref instead of the working tree")
    parser.add_argument("--staging", action="store_true", help="also run the authorized staging test from the installed candidate")
    args = parser.parse_args()
    if args.staging and not args.ref:
        parser.error("--staging requires the committed candidate --ref")
    files = dict(committed_files(args.ref) if args.ref else working_files())
    module = files["go.mod"].decode().splitlines()[0].removeprefix("module ")
    minimum = next(line for line in files["go.mod"].decode().splitlines() if line.startswith("go "))
    go_root = subprocess.check_output(["go", "env", "GOROOT"], text=True, cwd=ROOT).strip()
    go_binary = str(Path(go_root) / "bin" / ("go.exe" if os.name == "nt" else "go"))
    with tempfile.TemporaryDirectory(prefix="zoowork-go-candidate-") as temp, mock_catalog() as base:
        root = Path(temp).resolve()
        proxy = root / "proxy"
        write_proxy(proxy, files, module)
        app = root / "consumer"
        app.mkdir()
        environment = {
            **os.environ, "GOPROXY": proxy.as_uri(), "GOSUMDB": "off", "GOPRIVATE": "",
            "GONOPROXY": "none", "GONOSUMDB": "none", "GOTOOLCHAIN": "local",
            "GOFLAGS": "", "GOWORK": "off", "GOMODCACHE": str(root / "modules"),
            "ZOOWORK_API_KEY": "offline-fixture", "ZOOWORK_BASE_URL": base,
            "ZOOWORK_RUN_STAGING_E2E": "0",
        }
        (app / "go.mod").write_text(f"module sdk-candidate-consumer\n\n{minimum}\n")
        (app / "main.go").write_text(CONSUMER.replace("MODULE_PATH", module))
        subprocess.run([go_binary, "get", f"{module}@{VERSION}"], check=True, cwd=app, env=environment)
        subprocess.run([go_binary, "run", "."], check=True, cwd=app, env=environment)
        print("Standalone Go project installed the module archive and passed the mock API smoke test.")
        if args.staging:
            environment["ZOOWORK_RUN_STAGING_E2E"] = "1"
        subprocess.run(
            [go_binary, "test", "-count=1", f"{module}/e2e", "-run", "^TestStagingProject$"],
            check=True, cwd=app, env=environment,
        )


if __name__ == "__main__":
    main()
