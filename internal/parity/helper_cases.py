"""Transport-free cases for the package-level helpers shared across SDKs."""

import base64
import hashlib
import hmac
import json
from datetime import datetime, timezone
from pathlib import Path

from cases import Case, call, snake

HELPER_CASES = []


def helper(method, args, result, *, go=None, ts=None, py=None, kwargs=None,
           ts_method=None, py_method=None, normalize=None, title=None, iterate=False,
           webhook_error=False):
    HELPER_CASES.append(Case(
        title or method,
        call(method, args if go is None else go, helper=True),
        call(ts_method or method[0].lower() + method[1:],
             args if ts is None else ts, helper=True, iterate=iterate),
        call(py_method or snake(method), args if py is None else py, helper=True,
             kwargs=kwargs or {}),
        [], result, normalize or {}, "webhook_error" if webhook_error else False,
    ))


def same_normalizer(name):
    return dict.fromkeys(("go", "ts", "py"), name)


# SSE accepts every line ending and only valid IDs, handles fragmented UTF-8,
# preserves the opaque cursor, and emits a final unterminated frame.
stream = (
    "\ufeff: heartbeat\r\n"
    "event: stored\r"
    "id: cursor/+\r\n"
    "id: ignore\x00me\r\n"
    'data: {"message":\r\ndata: "世界"}\r\n\r\n'
    "data: raw one\rdata: raw two"
)
helper("ParseSSE", [stream], [
    {"event": "stored", "id": "cursor/+", "data": {"message": "世界"}},
    {"event": "message", "id": None, "data": "raw one\nraw two"},
], ts_method="parseSSE", py_method="parse_sse", iterate=True, normalize=same_normalizer("sse"))

text_blocks = {"content": [{"type": "text", "text": "one "}, {"type": "toolCall", "name": "ignored"},
                           {"type": "text", "text": "世界"}, {"type": "text", "text": 42}]}
helper("MessageText", [text_blocks], "one 世界")
helper("MessageText", [{"content": "raw text"}], "raw text", title="MessageText plain string")
assistant_event = {"event_type": "agent.assistant", "payload": {"message": text_blocks}}
thinking_event = {"eventType": "agent.thinking", "payload": {"text": "reasoning"}}
helper("AssistantText", [assistant_event], "one 世界")
helper("AssistantText", [thinking_event], "", title="AssistantText ignores reasoning")
helper("ThinkingText", [thinking_event], "reasoning")
helper("ThinkingText", [assistant_event], "", title="ThinkingText ignores assistant text")
finished = {"event_type": "run.finished", "payload": {"status": "succeeded"}}
started = {"event_type": "run.started", "payload": {"status": "succeeded"}}
helper("IsRunFinished", [finished], True)
helper("IsRunFinished", [started], False, title="IsRunFinished ignores other events")
helper("RunOutcome", [finished], "succeeded")
helper("RunOutcome", [started], None, title="RunOutcome ignores other events",
       normalize={"go": "optional_text"})

processed = {
    "seq": 9, "event_type": "user.message", "payload": {"future": True}, "id": "fixture-event",
    "run_id": "fixture-run", "turn": 2, "created_at": "stamp", "processed_at": "processed",
}
helper("NormalizeEvent", [processed, "opaque/future"], {
    "seq": 9, "type": "user.message", "payload": {"future": True}, "id": "fixture-event",
    "run_id": "fixture-run", "turn": 2, "created_at": "stamp", "processed_at": "processed",
    "cursor": "opaque/future",
}, normalize=same_normalizer("full_event"))
helper("NormalizeEvent", [{"eventType": "future.event"}, "pse1:7"], {
    "seq": 7, "type": "future.event", "payload": {}, "id": None, "run_id": None,
    "turn": None, "created_at": None, "processed_at": None, "cursor": "pse1:7",
}, title="NormalizeEvent opaque sequence fallback", normalize=same_normalizer("full_event"))
helper("NormalizeEvent", [{"eventType": "future.event"}, "7"], {
    "seq": 7, "type": "future.event", "payload": {}, "id": None, "run_id": None,
    "turn": None, "created_at": None, "processed_at": None, "cursor": None,
}, title="NormalizeEvent legacy SSE ID", normalize=same_normalizer("full_event"))

tool = {"phase": "blocked", "toolName": "tool", "toolCallId": "tool_1", "args": {"q": "synthetic"},
        "isError": False, "resultPreview": "blocked"}
helper("ExtractToolCall", [{"event_type": "agent.tool", "payload": tool}], {
    "phase": "blocked", "tool_name": "tool", "tool_call_id": "tool_1",
    "args": {"q": "synthetic"}, "is_error": False, "result_preview": "blocked",
}, ts_method="toolCall", py_method="tool_call", normalize=same_normalizer("tool"))
helper("ExtractToolCall", [assistant_event], None, ts_method="toolCall",
       py_method="tool_call", title="ExtractToolCall ignores non-tool events")
custom = {"phase": "resolved", "callId": "tool_2", "toolCallId": "tool_req", "name": "tool",
          "input": {"q": "synthetic"}, "timeoutAt": "stamp", "outcome": "completed",
          "isError": False, "resolvedBy": "operator", "resolutionChannel": "api"}
for end_turn, name in ((None, "omitted"), (False, "false"), (True, "true")):
    payload = custom if end_turn is None else {**custom, "endTurn": end_turn}
    helper("ExtractCustomToolUse", [{"event_type": "agent.custom_tool_use", "payload": payload}], {
        "phase": "resolved", "call_id": "tool_2", "tool_call_id": "tool_req", "name": "tool",
        "input": {"q": "synthetic"}, "timeout_at": "stamp", "outcome": "completed", "is_error": False,
        "end_turn": end_turn, "resolved_by": "operator", "resolution_channel": "api",
    }, ts_method="customToolUse", py_method="custom_tool_use", normalize=same_normalizer("custom_tool"),
           title=f"ExtractCustomToolUse end-turn flag {name}")

for value, state in ((None, None), ({"state": "ok"}, "ok"), ({"state": "new_state"}, "unknown")):
    helper("VaultCredentialHealthState", [{"health": value}], state, normalize={"go": "optional_text"},
           title=f"VaultCredentialHealthState {state}")
for error, code in (
    ({"code": "vault.binding_revoked", "type": "vault_binding_expired"}, "vault.binding_revoked"),
    ({"code": "future", "type": "vault_binding_expired"}, "vault.binding_expired"),
    ({"body_snippet": '{"code":"vault.profile_restricted"}'}, "vault.profile_restricted"),
    ({"type": "other"}, None),
):
    ts_error = {("bodySnippet" if name == "body_snippet" else name): value for name, value in error.items()}
    go_error = {("BodySnippet" if name == "body_snippet" else name): value for name, value in error.items()}
    helper("VaultSessionErrorCode", [error], code, go=[go_error], ts=[ts_error],
           title=f"VaultSessionErrorCode {code}", normalize={"go": "optional_text"})
vault_unavailable = {"status": 400, "message": "fixture", "type": "other",
                     "code": "vault.session_fields_unavailable"}
helper("IsVaultBetaUnavailable", [vault_unavailable], True)
helper("IsVaultBetaUnavailable", [dict(vault_unavailable, code="vault.not_found")], False,
       title="IsVaultBetaUnavailable unrelated code")

# Use the same fixed Standard Webhooks vectors already checked into all SDKs.
vectors = json.loads((Path(__file__).resolve().parents[2] / "testdata" / "webhook-vectors.json").read_text())["vectors"]


def b64(text):
    return base64.b64encode(text.encode()).decode()


def sign_input(event_id, timestamp, raw, secrets):
    return {
        "go": [{"EventID": event_id, "Timestamp": timestamp, "Body": b64(raw), "Secrets": secrets}],
        "ts": [{"eventId": event_id, "timestamp": timestamp, "body": raw, "secret": secrets}],
        "kwargs": {"event_id": event_id, "timestamp": timestamp, "body": raw, "secret": secrets},
    }


def verification_input(headers, raw, secrets, now):
    return {
        "go": [{"Headers": {key.title(): [value] if isinstance(value, str) else value
                            for key, value in headers.items()}, "RawBody": b64(raw), "Secrets": secrets,
                "Now": datetime.fromtimestamp(now, timezone.utc).isoformat()}],
        "ts": [{"headers": headers, "rawBody": raw, "secret": secrets, "now": now * 1000}],
        "kwargs": {"headers": headers, "raw_body": raw, "secret": secrets, "now": now},
    }


def headers_for(event_id, timestamp, signature):
    return {"webhook-id": event_id, "webhook-timestamp": str(timestamp), "webhook-signature": signature}


for vector in vectors[:4]:
    secrets = vector["secrets"]
    event_id, timestamp, body = vector["event_id"], vector["timestamp"], vector["body"]
    signature = vector["expected"]["webhook-signature"]
    headers = headers_for(event_id, timestamp, signature)
    helper("SignWebhook", [], headers, **sign_input(event_id, timestamp, body, secrets),
           normalize={"go": "headers"}, title=f"SignWebhook {vector['name']}")
    helper("VerifyWebhookSignature", [], {"id": event_id, "timestamp": timestamp},
           **verification_input(headers, body, secrets, timestamp + 300),
           normalize=same_normalizer("verified_webhook"), title=f"VerifyWebhookSignature {vector['name']}")

secret = vectors[0]["secrets"][0]
event_id, timestamp = vectors[0]["event_id"], vectors[0]["timestamp"]
helper("DecodeWebhookSecret", [secret], secret.removeprefix("whsec_"))
helper("DecodeWebhookSecret", ["malformed-fixture"], "invalid_secret", webhook_error=True,
       title="DecodeWebhookSecret rejects malformed secret")

envelope = {
    "object": "event", "id": event_id, "type": "run.finished", "schema_version": 1,
    "created_at": "fixture stamp",
    "data": {"agent_id": "agent", "session_id": "session", "run_id": "run", "schedule_id": "schedule",
             "future_payload": {"enabled": True}},
}
additive_envelope = {**envelope, "future_envelope": {"enabled": True}}
raw = json.dumps(additive_envelope)
key = base64.b64decode(secret.removeprefix("whsec_"))
def signed_headers(body):
    signature = hmac.new(key, f"{event_id}.{timestamp}.{body}".encode(), hashlib.sha256).digest()
    return headers_for(event_id, timestamp, "v1," + base64.b64encode(signature).decode())

signed = signed_headers(raw)
helper("UnwrapWebhook", [], additive_envelope, **verification_input(signed, raw, [secret], timestamp),
       normalize={"py": "webhook_event"}, title="UnwrapWebhook preserves additive envelope")
helper("VerifyWebhookSignature", [], "signature_mismatch",
       **verification_input(signed, raw + " ", [secret], timestamp), webhook_error=True,
       title="VerifyWebhookSignature rejects modified raw bytes")
helper("VerifyWebhookSignature", [], "timestamp_out_of_window",
       **verification_input(signed, raw, [secret], timestamp + 301), webhook_error=True,
       title="VerifyWebhookSignature rejects an expired timestamp")
repeated = {**signed, "webhook-id": [event_id, "different"]}
helper("VerifyWebhookSignature", [], "invalid_header",
       **verification_input(repeated, raw, [secret], timestamp), webhook_error=True,
       title="VerifyWebhookSignature rejects duplicate ID headers")
schema_error = json.dumps(dict(envelope, schema_version=1.5))
helper("UnwrapWebhook", [], "invalid_payload",
       **verification_input(signed_headers(schema_error), schema_error, [secret], timestamp),
       webhook_error=True, title="UnwrapWebhook rejects a fractional schema version")

helper("IsKnownWebhookEventType", ["schedule.updated"], True)
helper("IsKnownWebhookEventType", ["future.event"], False, title="IsKnownWebhookEventType rejects unknown type")
helper("KnownWebhookEvent", [envelope], envelope, normalize={"py": "webhook_event"})
helper("KnownWebhookEvent", [dict(envelope, type="future.event")], None,
       title="KnownWebhookEvent leaves unknown types forward compatible")
for name, key, result in (
    ("Agent", "agent_id", "agent"), ("Session", "session_id", "session"),
    ("Run", "run_id", "run"), ("Schedule", "schedule_id", "schedule"),
):
    helper(f"Webhook{name}ID", [envelope], result, ts_method=f"webhook{name}Id", py_method=key)
    helper(f"Webhook{name}ID", [dict(envelope, data={key: 17})], None,
           ts_method=f"webhook{name}Id", py_method=key, normalize={"go": "optional_text"},
           title=f"Webhook{name}ID ignores non-string IDs")
