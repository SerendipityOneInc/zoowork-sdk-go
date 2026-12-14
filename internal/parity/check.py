#!/usr/bin/env python3
"""Run all SDKs against exactly the same synthetic public API cases over loopback."""

import argparse
from collections import deque
import json
import os
from pathlib import Path
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

from build_cases import BUILD_CASES
from cases import CASES, MISSING, url_values
from helper_cases import HELPER_CASES
from mcp_server_cases import MCP_SERVER_CASES
from session_model_cases import SESSION_MODEL_CASES
from sharing_cases import SHARING_CASES

HERE = Path(__file__).resolve().parent
GO_ROOT = HERE.parents[1]
LIFECYCLE_METHODS = {"go": {"CloseIdleConnections"}, "ts": set(), "py": {"aclose"}}
CONTRACT_CASES = CASES + BUILD_CASES + SHARING_CASES + SESSION_MODEL_CASES + MCP_SERVER_CASES + HELPER_CASES


def normalize(value, kind):
    def field(row, *names):
        return next((row[name] for name in names if name in row), None)

    if kind == "agent_page":
        return {"data": field(value, "Data", "data"), "page": field(value, "Page", "page"),
                "page_size": field(value, "PageSize", "page_size"), "total": field(value, "Total", "total"),
                "next_page": field(value, "NextPage", "next_page")}
    if kind == "agent_pages":
        return [normalize(page, "agent_page") for page in value]
    if kind == "session_page":
        return {key: item for key, item in value.items() if key != "includes_deleted" or item}
    if kind == "receipts":
        return value["events"]
    if kind == "upload":
        return {"path": field(value, "Path", "path"), "size": field(value, "Size", "size"),
                "sha256": field(value, "SHA256", "sha256")}
    if kind == "events":
        rows = []
        for row in value:
            item = {"seq": field(row, "Seq", "seq"), "type": field(row, "EventType", "eventType", "event_type"),
                    "id": field(row, "ID", "id"), "payload": field(row, "Payload", "payload")}
            if cursor := field(row, "Cursor", "cursor"):
                item["cursor"] = cursor
            rows.append(item)
        return rows
    if kind == "events_page":
        if isinstance(value, list):
            events, more, cursor = value
            return {"events": normalize(events, "events"), "more": more, "next": cursor}
        return {"events": normalize(field(value, "Events", "events"), "events"),
                "more": field(value, "HasMore", "hasMore", "has_more"),
                "next": field(value, "NextCursor", "nextCursor", "next_cursor")}
    if kind == "full_event":
        return {
            "seq": field(value, "Seq", "seq"),
            "type": field(value, "EventType", "eventType", "event_type"),
            "payload": field(value, "Payload", "payload"),
            "id": field(value, "ID", "id") or None,
            "run_id": field(value, "RunID", "runId", "run_id") or None,
            "turn": field(value, "Turn", "turn"),
            "created_at": field(value, "CreatedAt", "createdAt", "created_at") or None,
            "processed_at": field(value, "ProcessedAt", "processedAt", "processed_at"),
            "cursor": field(value, "Cursor", "cursor") or None,
        }
    if kind == "sse":
        return [
            {"event": field(row, "Event", "event"), "id": field(row, "ID", "id"),
             "data": field(row, "Data", "data")} for row in value
        ]
    if kind in {"tool", "custom_tool"}:
        names = [("phase", "Phase", "phase"), ("tool_call_id", "ToolCallID", "toolCallId"),
                 ("is_error", "IsError", "isError")]
        if kind == "tool":
            names.extend([("tool_name", "ToolName", "toolName"), ("args", "Args", "args"),
                          ("result_preview", "ResultPreview", "resultPreview")])
        else:
            names.extend([
                ("call_id", "CallID", "callId"), ("name", "Name", "name"), ("input", "Input", "input"),
                ("timeout_at", "TimeoutAt", "timeoutAt"), ("outcome", "Outcome", "outcome"),
                ("end_turn", "EndTurn", "endTurn"),
                ("resolved_by", "ResolvedBy", "resolvedBy"),
                ("resolution_channel", "ResolutionChannel", "resolutionChannel"),
            ])
        return {key: field(value, key, native, camel) for key, native, camel in names}
    if kind == "optional_text":
        return value or None
    if kind == "headers":
        return {key.lower(): headers[0] for key, headers in value.items()}
    if kind == "verified_webhook":
        if isinstance(value, list):
            return {"id": value[0], "timestamp": value[1]}
        return {"id": field(value, "EventID", "eventId"), "timestamp": field(value, "Timestamp", "timestamp")}
    if kind == "webhook_event":
        extra = value.get("extra", {})
        return {**{key: item for key, item in value.items() if key != "extra"}, **extra}
    return value


class Gateway(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.lock = threading.Lock()
        self.requests = deque()
        self.errors = []

    @property
    def base_url(self):
        return f"http://127.0.0.1:{self.server_port}/service/v1"

    def expect(self, requests):
        with self.lock:
            self.requests = deque(requests)
            self.errors.clear()

    def take(self):
        with self.lock:
            return self.requests.popleft() if self.requests else None

    def fail(self, message):
        with self.lock:
            self.errors.append(message)

    def result(self):
        with self.lock:
            return [*self.errors, *(f"missing {r.method} {r.path}" for r in self.requests)]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_args):
        pass

    def read_request_body(self):
        if "chunked" not in self.headers.get("Transfer-Encoding", "").lower():
            return self.rfile.read(int(self.headers.get("Content-Length", "0")))
        chunks = []
        while True:
            size = int(self.rfile.readline().split(b";", 1)[0], 16)
            if size == 0:
                while self.rfile.readline() not in (b"\r\n", b""):
                    pass
                return b"".join(chunks)
            chunks.append(self.rfile.read(size))
            assert self.rfile.read(2) == b"\r\n"

    def exchange(self):
        server = self.server
        expected = server.take()
        target = urlsplit(self.path)
        raw = self.read_request_body()
        try:
            assert expected is not None, f"unexpected {self.command} {target.path}"
            assert self.command == expected.method, (expected.method, self.command)
            prefix = "" if expected.external else "/service/v1"
            assert target.path == prefix + expected.path, (expected.path, target.path)
            query = parse_qs(target.query, keep_blank_values=True)
            assert query == url_values(expected.query), (url_values(expected.query), query)
            authorization = None if expected.external else "Bearer parity-offline-key"
            assert self.headers.get("Authorization") == authorization, self.headers.get("Authorization")
            for name in ("Idempotency-Key", "If-Match"):
                assert self.headers.get(name) == expected.headers.get(name), (name, expected.headers, self.headers.get(name))
            for name, value in expected.headers.items():
                assert self.headers.get(name) == value, (name, value, self.headers.get(name))
            if expected.body is MISSING:
                assert not raw, raw
            elif callable(expected.body):
                expected.body(self.headers, raw)
            else:
                assert self.headers.get_content_type() == "application/json"
                assert json.loads(raw) == expected.body, (expected.body, json.loads(raw))
        except (AssertionError, ValueError) as error:
            server.fail(f"{self.command} {self.path}: {error}")
            self.send_data(400, {"code": "synthetic.fixture_mismatch"})
            return
        self.send_data(expected.status, expected.response, expected.headers.get("Accept") == "text/event-stream")

    def send_data(self, status, result, stream=False):
        if status == 204:
            body = b""
        elif isinstance(result, bytes):
            body = result
        else:
            origin = f"http://127.0.0.1:{self.server.server_port}"
            body = json.dumps(result).replace("__GATEWAY__", origin).encode()
        self.send_response(status)
        self.send_header("Content-Type", "text/event-stream" if stream else
                         "application/octet-stream" if isinstance(result, bytes) else "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = exchange


def check_group(gateway, language, command, cwd, cases, python_source):
    environment = {**os.environ, "ZOOWORK_BASE_URL": gateway.base_url, "ZOOWORK_API_KEY": "parity-offline-key"}
    if language == "py":
        environment["PYTHONPATH"] = str(python_source)
    total = 0
    passed = 0
    methods = set()
    client_methods = set()
    failures = []
    with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          text=True, cwd=cwd, env=environment) as worker:
        worker.stdin.write(json.dumps({"method": "__capabilities__", "args": []}) + "\n")
        worker.stdin.flush()
        capabilities = set(json.loads(worker.stdout.readline())["result"])
        for case in cases:
            call = getattr(case, language)
            if call is None:
                continue
            methods.add(call["method"])
            if not call.get("helper"):
                client_methods.add(call["method"])
            total += 1
            gateway.expect(case.requests)
            worker.stdin.write(json.dumps(call) + "\n")
            worker.stdin.flush()
            line = worker.stdout.readline()
            if not line:
                raise RuntimeError(f"{language} runner exited during {case.title}")
            answer = json.loads(line)
            before = len(failures)
            failures.extend(f"{language} {case.title}: {detail}" for detail in gateway.result())
            if case.error == "webhook_error":
                actual = answer.get("webhook_error", answer)
            elif case.error:
                actual = answer.get("api_error", answer)
            else:
                actual = normalize(answer["result"], case.normalize.get(language)) if "result" in answer else answer
            if actual != case.result:
                failures.append(f"{language} {case.title}: expected {case.result!r}, got {actual!r}")
            passed += len(failures) == before
        worker.stdin.close()
        if worker.wait(timeout=10):
            raise RuntimeError(f"{language} runner exited {worker.returncode}")
    uncovered = capabilities - client_methods - LIFECYCLE_METHODS[language]
    if uncovered:
        failures.append(f"{language} missing client contract cases: {', '.join(sorted(uncovered))}")
    print(f"{language}: {passed}/{total} cases, {len(methods)} entry points", flush=True)
    return failures


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--typescript", type=Path, default=GO_ROOT.parent / "zoowork-sdk-typescript")
    parser.add_argument("--python", type=Path, default=GO_ROOT.parent / "zoowork-sdk-python")
    parser.add_argument("--node", default="node")
    parser.add_argument("--python-bin")
    parser.add_argument("--language", choices=("go", "ts", "py"), action="append")
    parser.add_argument("--list", action="store_true", help="list each case and its SDK entry points")
    args = parser.parse_args()
    if args.list:
        print("case\tGo\tTypeScript\tPython")
        for case in CONTRACT_CASES:
            names = [(getattr(case, name) or {}).get("method", "") for name in ("go", "ts", "py")]
            print("\t".join((case.title, *names)))
        return 0
    commands = {
        "go": ["go", "run", "./internal/parity/go"],
        "ts": [args.node, str(HERE / "typescript.mjs"), str(args.typescript.resolve())],
        "py": [args.python_bin or str(args.python.resolve() / ".venv/bin/python"), str(HERE / "python.py")],
    }
    errors = []
    with Gateway() as gateway:
        worker = threading.Thread(target=gateway.serve_forever, daemon=True)
        worker.start()
        try:
            for language in args.language or commands:
                errors.extend(check_group(gateway, language, commands[language], GO_ROOT,
                                          CONTRACT_CASES, args.python.resolve() / "src"))
        finally:
            gateway.shutdown()
            worker.join()
    for error in errors:
        print(error, file=sys.stderr)
    return 1 if errors else 0


if __name__ == "__main__":
    raise SystemExit(main())
