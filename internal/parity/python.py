"""Drive the Python SDK for the offline three-language contract suite."""

import asyncio
import base64
import dataclasses
import inspect
import json
import re
import sys
from collections.abc import AsyncIterator
from types import SimpleNamespace

import zoowork


async def sse_lines(raw):
    for line in re.split(r"\r\n|\r|\n", raw):
        yield line


def helper_args(method, args):
    if method == "parse_sse":
        return [sse_lines(args[0])]
    if method in {"assistant_text", "thinking_text", "tool_call", "custom_tool_use",
                  "is_run_finished", "run_outcome"}:
        return [zoowork.normalize_event(args[0])]
    if method in {"agent_id", "run_id", "schedule_id", "session_id", "known_webhook_event"}:
        return [zoowork.WebhookEvent(**args[0])]
    if method == "vault_session_error_code":
        return [SimpleNamespace(**args[0])]
    if method == "is_vault_beta_unavailable":
        error = dict(args[0])
        error["error_type"] = error.pop("type", None)
        return [zoowork.ZooworkError(**error)]
    return args


def encode_value(value):
    if isinstance(value, bytes):
        return base64.b64encode(value).decode()
    if dataclasses.is_dataclass(value):
        return {
            field.name: getattr(value, field.name)
            for field in dataclasses.fields(value)
            if not field.name.startswith("_")
        }
    raise TypeError(type(value).__name__)


async def main():
    async with zoowork.ZooworkClient() as client:
        registry_methods = {
            f"mcp_servers.{name}": getattr(client.mcp_servers, name)
            for name in dir(client.mcp_servers)
            if not name.startswith("_") and callable(getattr(client.mcp_servers, name))
        }
        for line in sys.stdin:
            try:
                call = json.loads(line)
                method, args = call["method"], call["args"]
                if method == "__capabilities__":
                    methods = [name for name in dir(client)
                               if not name.startswith("_") and callable(getattr(client, name))]
                    print(json.dumps({"result": [*methods, *registry_methods]}), flush=True)
                    continue
                if method == "upload_skill":
                    args[0] = args[0].encode()
                if method == "upload_skill_version":
                    args[1] = args[1].encode()
                target = zoowork if call.get("helper") else client
                if call.get("helper"):
                    args = helper_args(method, args)
                operation = registry_methods[method] if method.startswith("mcp_servers.") else getattr(target, method)
                result = operation(*args, **call.get("kwargs", {}))
                if inspect.isawaitable(result):
                    result = await result
                if after := call.get("after"):
                    result = getattr(result, after)()
                if isinstance(result, AsyncIterator):
                    result = [item async for item in result]
                    if result and all(isinstance(item, bytes) for item in result):
                        result = b"".join(result)
                reply = {"result": result}
            except zoowork.WebhookSignatureError as error:
                reply = {"error": str(error), "webhook_error": error.code}
            except zoowork.ZooworkError as error:
                reply = {"error": str(error), "api_error": {
                    "status": error.status, "type": error.type or "", "code": error.code or "",
                    "retryable": error.retryable, "request_id": error.request_id or "",
                }}
            except Exception as error:
                reply = {"error": f"{type(error).__name__}: {error}"}
            print(json.dumps(reply, default=encode_value), flush=True)


asyncio.run(main())
