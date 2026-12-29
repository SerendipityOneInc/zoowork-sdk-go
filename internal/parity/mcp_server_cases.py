"""Synthetic tenant MCP registration and Agent declaration contracts."""

from cases import A, AGENT, KEY, MARKER, Case, Request, call, get, post, put

MCP_SERVER_CASES = []
BASE = "/mcp/servers"
SERVER_ID = "t-12345678"
UNREGISTERED_SERVER_ID = "t-deadbeef"
PATH = f"{BASE}/{SERVER_ID}"
KEY_ARG = KEY["Idempotency-Key"]


def registry_case(go, ts, py, args, request, *, ts_args=None, py_args=None,
                  kwargs=None, title=None, error=False, result=None):
    MCP_SERVER_CASES.append(Case(
        title or go,
        call(go, args),
        call(f"mcpServers.{ts}", args if ts_args is None else ts_args),
        call(f"mcp_servers.{py}", args if py_args is None else py_args, kwargs=kwargs or {}),
        [request],
        request.response if result is None else result,
        error=error,
    ))


upstream = {"url": "https://erp.example/mcp"}
tools = [{"name": "list_orders", "access": "read"},
         {"name": "update_order", "access": "write", "confirmation": False}]
create = {"display_name": "ERP", "upstream": upstream, "tools": tools, "reason": "fixture"}
scope = {"domain": "platform", "organization_id": "org_fixture", "project_id": "default"}
actor = {"type": "project_api_key", "id": "key_fixture"}
timestamp = "2026-12-11T00:00:00Z"
draft = {
    "server_id": SERVER_ID, "scope": scope, "display_name": "ERP", "description": "",
    "upstream": upstream, "tools": [dict(tool, confirmation=False) for tool in tools],
    "status": "draft", "revision": 1, "enable_pending": False, "last_error": None,
    "created_by": actor, "created_at": timestamp, "updated_at": timestamp, **MARKER,
}
registry_case(
    "CreateMCPServer", "create", "create", [create, KEY_ARG],
    post(BASE, create, headers=KEY, status=201, response=draft),
    py_args=[create], kwargs={"idempotency_key": KEY_ARG},
)

active = {**draft, "status": "active", "revision": 3}
filters = {"cursor": "opaque+/=", "limit": 20, "status": "active"}
registry_case(
    "ListMCPServers", "list", "list", [filters],
    get(BASE, query=filters, response={"items": [active], "next_cursor": "another/+="}),
    py_args=[], kwargs=filters,
)
registry_case(
    "GetMCPServer", "get", "get", ["id:/? +"],
    get(f"{BASE}/id%3A%2F%3F%20%2B", response=active),
    title="GetMCPServer path encoding with a synthetic ID",
)

update = {"revision": 3, "description": ""}
edited = {**active, "revision": 4}
registry_case(
    "UpdateMCPServer", "update", "update", [SERVER_ID, update, ""],
    Request("PATCH", PATH, body=update, response=edited),
    ts_args=[SERVER_ID, update], py_args=[SERVER_ID, update],
    title="UpdateMCPServer forwards an empty description without an idempotency key",
)
update = {"revision": 4, "tools": []}
registry_case(
    "UpdateMCPServer", "update", "update", [SERVER_ID, update, KEY_ARG],
    Request("PATCH", PATH, body=update, headers=KEY, status=400,
            response={"code": "invalid_request", "detail": "Invalid tenant MCP request"}),
    py_args=[SERVER_ID, update], kwargs={"idempotency_key": KEY_ARG},
    title="UpdateMCPServer forwards an empty tool list and preserves invalid_request",
    error=True,
    result={"status": 400, "type": "invalid_request", "code": "invalid_request",
            "retryable": False, "request_id": ""},
)

action = {"revision": 5, "reason": "change + audit"}
registry_case(
    "RefreshMCPServerTools", "refreshTools", "refresh_tools", [SERVER_ID, action, KEY_ARG],
    post(PATH + ":refresh_tools", action, headers=KEY,
         response={"revision": 5, "added": ["order_detail"], "removed": []}),
    py_args=[SERVER_ID, action], kwargs={"idempotency_key": KEY_ARG},
)
registry_case(
    "EnableMCPServer", "enable", "enable", [SERVER_ID, action, KEY_ARG],
    post(PATH + ":enable", action, headers=KEY, status=202,
         response={**draft, "revision": 6, "enable_pending": True}),
    py_args=[SERVER_ID, action], kwargs={"idempotency_key": KEY_ARG},
)
registry_case(
    "DisableMCPServer", "disable", "disable", [SERVER_ID, {"revision": 6}, KEY_ARG],
    post(PATH + ":disable", {"revision": 6}, headers=KEY,
         response={**draft, "status": "disabled", "revision": 7}),
    py_args=[SERVER_ID, {"revision": 6}], kwargs={"idempotency_key": KEY_ARG},
)
retire = {"revision": 7, "reason": "keep audit + history"}
registry_case(
    "RetireMCPServer", "retire", "retire", [SERVER_ID, retire, KEY_ARG],
    Request("DELETE", PATH, query=retire, headers=KEY,
            response={**draft, "status": "retired", "revision": 8}),
    py_args=[SERVER_ID, retire], kwargs={"idempotency_key": KEY_ARG},
)
audit_filter = {"cursor": "after+/=", "limit": 1}
audit_event = {
    "event_id": "event_fixture", "at": timestamp, "correlation_id": "request_fixture",
    "actor": {"type": "system", "id": "enable_worker"}, "requested_by": actor,
    "scope": scope, "server_id": SERVER_ID, "ticket_id": None, "action": "enable_result",
    "reason": "", "changed_fields": ["enable_pending", "status"], "before": None,
    "after": {"revision": 3, "status": "active", "enable_pending": False, "record_digest": "digest"},
    "outcome": "succeeded", "error_code": None, **MARKER,
}
registry_case(
    "ListMCPServerAuditEvents", "auditEvents", "audit_events", [SERVER_ID, audit_filter],
    get(PATH + "/audit_events", query=audit_filter, response={"items": [audit_event], "next_cursor": None}),
    py_args=[SERVER_ID], kwargs=audit_filter,
)

usage_query = {"start_date": "2026-12-01", "end_date": "2026-12-29", "server_id": SERVER_ID,
               "agent_id": "agt_fixture", "group_by": "tool"}
usage_metrics = {"calls": 3, "errors": 1, "avg_duration_ms": 12.5, "p95_duration_ms": None}
registry_case(
    "GetMCPUsage", "usage", "usage", [{key: [value] for key, value in usage_query.items()}],
    get("/mcp/usage", query=usage_query, response={
        "start_date": "2026-12-01", "end_date": "2026-12-29", "group_by": "tool", "total": usage_metrics,
        "items": [{"server_id": SERVER_ID, "tool": "list_orders", "display_name": None, **usage_metrics}],
        "truncated": False, **MARKER,
    }),
    ts_args=[{"startDate": "2026-12-01", "endDate": "2026-12-29", "serverId": SERVER_ID,
              "agentId": "agt_fixture", "groupBy": "tool"}],
    py_args=[], kwargs=usage_query,
)

for method, ts, py, args, py_args, kwargs, request, code in (
    ("GetMCPServer", "get", "get", [UNREGISTERED_SERVER_ID], [UNREGISTERED_SERVER_ID], {},
     get(f"{BASE}/{UNREGISTERED_SERVER_ID}", status=404,
         response={"code": "server_not_found", "detail": "Tenant MCP server not found"}),
     "server_not_found"),
    ("EnableMCPServer", "enable", "enable", [SERVER_ID, action, KEY_ARG], [SERVER_ID, action],
     {"idempotency_key": KEY_ARG},
     post(PATH + ":enable", action, headers=KEY, status=409,
          response={"code": "revision_conflict", "detail": "Stale revision", "request_id": "req_fixture"}),
     "revision_conflict"),
):
    registry_case(
        method, ts, py, args, request, py_args=py_args, kwargs=kwargs,
        title=f"{method} preserves {code}", error=True,
        result={"status": request.status, "type": code, "code": code, "retryable": False,
                "request_id": request.response.get("request_id", "")},
    )

reference = {
    "type": "registered", "server_id": SERVER_ID, "exposure": "direct", "permission": "always_ask",
    "tools": {"list_orders": {"permission": "always_allow", "requireConfirmation": False}},
}
resource = {"name": "MCP parity", "mcp": [{"name": "legacy", "url": "https://legacy.example/mcp"}, reference]}
MCP_SERVER_CASES.extend([
    Case(
        "CreateAgent preserves registered and direct MCP entries",
        call("CreateAgent", [{"resource": resource}, ""]),
        call("createAgent", [{"resource": resource}]),
        call("create_agent", [resource]),
        [post("/agents", {"resource": {**resource, "onboarding": False}}, status=201)],
        {"id": "row", **MARKER},
    ),
    Case(
        "UpdateAgent preserves registered MCP overrides",
        call("UpdateAgent", [AGENT, {"mcp": [reference]}]),
        call("updateAgent", [AGENT, {"mcp": [reference]}]),
        call("update_agent", [AGENT, {"mcp": [reference]}]),
        [put(A, {"mcp": [reference]})],
        {"id": "row", **MARKER},
    ),
    Case(
        "GetAgent preserves registered MCP status",
        call("GetAgent", [AGENT]),
        call("getAgent", [AGENT]),
        call("get_agent", [AGENT]),
        [get(A, response={"agent_id": AGENT, "declared": {"mcp": [reference]},
                          "registered_mcp_status": {SERVER_ID: "inactive"}})],
        {"agent_id": AGENT, "declared": {"mcp": [reference]}, "registered_mcp_status": {SERVER_ID: "inactive"}},
    ),
])
