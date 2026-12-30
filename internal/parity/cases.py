"""Synthetic requests and expected behavior shared by Go, TypeScript and Python."""

import base64
import hashlib
import json
import re
from dataclasses import dataclass, field

MISSING = object()
MARKER = {"extra_server_field": "preserved"}
ROW = {"id": "row", **MARKER}
KEY = {"Idempotency-Key": "parity-key"}
REVISION = {**KEY, "If-Match": "2"}
AGENT = "agt:one"
A = "/agents/agt%3Aone"
SESSION = "ses_one"
S = A + "/sessions/" + SESSION
OWN = {"owner_uid": "user_test", "org_id": "org_test"}
V = "/vaults/vlt_one"
C = V + "/credentials/vcr_one"
W = A + "/webhooks/wh_one"


@dataclass
class Request:
    method: str
    path: str
    query: dict = field(default_factory=dict)
    body: object = MISSING
    headers: dict = field(default_factory=dict)
    response: object = field(default_factory=lambda: ROW)
    status: int = 200
    # A signed storage URL: the path is absolute, and the API key must not be sent.
    external: bool = False


@dataclass
class Case:
    title: str
    go: dict
    ts: dict
    py: dict
    requests: list
    result: object
    normalize: dict = field(default_factory=dict)
    error: bool | str = False


def snake(name):
    return re.sub(r"(?<=[a-z0-9])([A-Z])", r"_\1", name).lower()


def call(method, args, **fields):
    return {"method": method, "args": args, **fields}


def url_values(query):
    return {key: [str(value).lower() if isinstance(value, bool) else str(value)] for key, value in query.items()}


def get(path, **fields):
    return Request("GET", path, **fields)


def post(path, body=MISSING, **fields):
    return Request("POST", path, body=body, **fields)


def delete(path, **fields):
    return Request("DELETE", path, status=204, **fields)


def put(path, body, **fields):
    return Request("PUT", path, body=body, **fields)


def rows(path, key, **fields):
    return get(path, response={key: [ROW]}, **fields)


CASES = []


def add(method, args, request, *, go=None, ts=None, py=None, kwargs=None, result=ROW,
        title=None, normalize=None, error=False, iterate=False, py_method=None, ts_method=None):
    CASES.append(Case(
        title or method, call(method, args if go is None else go),
        call(ts_method or (method[0].lower() + method[1:]), args if ts is None else ts, iterate=iterate),
        call(py_method or snake(method), args if py is None else py, kwargs=kwargs or {}),
        request if isinstance(request, list) else [request], result, normalize or {}, error,
    ))


def opts(method, args, request, query, *, ts=None, result=ROW, **fields):
    add(method, args, request, go=[*args, url_values(query)], ts=[*args, ts or query],
        kwargs=query, result=result, **fields)


# Models, ownership, Agent lifecycle, pagination and attached skills.
add("ListModels", [], rows("/models", "models"), result=[ROW])
add("ListModels", [], get("/models", response=[ROW]), result=[ROW], title="ListModels bare array")
resource = {"name": "local-parity", "model": {"primary": "model_test", "thinking": "low"},
            "include_global_skills": False, "warm": True, "onboarding": True}
wire_resource = {**resource, "onboarding": False}
del wire_resource["warm"]
add("CreateAgent", [], post("/agents", {"resource": wire_resource}, headers=KEY),
    go=[{"resource": resource}, "parity-key"], ts=[{"resource": resource}, "parity-key"],
    py=[resource], kwargs={"idempotency_key": "parity-key"})
page1 = {"agents": [ROW], "page": 1, "page_size": 1, "total": 2}
page2 = {"agents": [{"id": "later"}], "page": 2, "page_size": 1, "total": 2}
add("ListAgents", [], get("/agents", query={"label.project": "R & D"}, response=page1),
    go=[{"Labels": {"project": "R & D"}}], ts=[{"labels": {"project": "R & D"}}],
    kwargs={"labels": {"project": "R & D"}},
    result={"data": [ROW], "page": 1, "page_size": 1, "total": 2, "next_page": 2},
    normalize={"go": "agent_page", "py": "agent_page"})
add("IterAgents", [], [get("/agents", query={"label.project": "R & D"}, response=page1),
                     get("/agents", query={"label.project": "R & D", "page": 2}, response=page2)],
    go=[{"Labels": {"project": "R & D"}}], ts=[{"labels": {"project": "R & D"}}], ts_method="listAgents",
    kwargs={"labels": {"project": "R & D"}}, iterate=True, result=[ROW, {"id": "later"}])
CASES.append(Case(
    "IterAgentPages",
    call("IterAgentPages", [{}]),
    call("listAgents", [], after="iterPages", iterate=True),
    call("list_agents", [], after="iter_pages"),
    [get("/agents", response=page1), get("/agents", query={"page": 2}, response=page2)],
    [
        {"data": [ROW], "page": 1, "page_size": 1, "total": 2, "next_page": 2},
        {"data": [{"id": "later"}], "page": 2, "page_size": 1, "total": 2, "next_page": None},
    ],
    dict.fromkeys(("go", "ts", "py"), "agent_pages"),
))
add("GetAgent", [AGENT], get(A))
add("UpdateAgent", [AGENT, {"model": {"thinking": None}}], put(A, {"model": {"thinking": None}}))
add("DeleteAgent", [AGENT], delete(A), result=None)
for method, action in (("StartAgent", "start"), ("StopAgent", "stop")):
    add(method, [AGENT], post(A + "/" + action, response={}), result={"warnings": []})
running = {**ROW, "status": {"desired_state": "running", "actual_state": "unknown"}}
add("WaitUntilRunning", [AGENT], get(A, response=running), go=[AGENT, {}], result=running)
add("ListAgentSkills", [AGENT], rows(A + "/skills", "skills", query={"verbose": "true"}),
    go=[AGENT, True], ts=[AGENT, {"verbose": True}], kwargs={"verbose": True}, result=[ROW])
add("PutAgentSkill", [AGENT, "skill_one"], put(A + "/skills/skill_one", {"enabled": True, "version_pin": None}),
    go=[AGENT, "skill_one", {}])
add("DeleteAgentSkill", [AGENT, "skill_one"], delete(A + "/skills/skill_one"), result=None)

# Channels, guided setup and retained Feishu names.
add("ListChannels", [AGENT], rows(A + "/channels", "channels"), result=[ROW])
channel = {"platform": "feishu", "account": "demo"}
add("AddChannel", [AGENT, channel], post(A + "/channels", channel))
add("UpdateChannel", [AGENT, "feishu"], post(A + "/channels/feishu/update", {}),
    go=[AGENT, "feishu", None])
add("RemoveChannel", [AGENT, "feishu"], post(A + "/channels/feishu/remove", {"account": "default"}, status=204), go=[AGENT, "feishu", None], result=None)
for alias, platform in ((False, "wecom"), (True, "feishu")):
    prefix = "Feishu" if alias else "Channel"
    IDs = [AGENT] if alias else [AGENT, platform]
    path = A + "/channels/" + platform
    query = {"session_id": "setup_id"}
    success = {**ROW, "status": "success"}
    add("Start" + prefix + "Setup", IDs, post(path + "/setup", {}), go=[*IDs, None])
    add("Poll" + prefix + "Setup", [*IDs, "setup_id"], get(path + "/poll", query=query))
    add("Cancel" + prefix + "Setup", [*IDs, "setup_id"],
        post(path + "/setup/cancel", query=query, status=204), result=None)
    add("WaitFor" + prefix + "Setup", [*IDs, "setup_id"], get(path + "/poll", query=query, response=success),
        go=[*IDs, "setup_id", {}], result=success)

add("GetSystemPrompt", [AGENT], get(A + "/system-prompt"))
prompt = {"template": "{{sections}}"}
add("PreviewSystemPrompt", [AGENT, prompt], post(A + "/system-prompt:preview", prompt))
upgrade = {"expected_config_version": 3, "template_version": 2}
add("UpgradeSystemPrompt", [AGENT, upgrade], post(A + ":upgrade-system-prompt", upgrade))

# Skills registry, including multipart details.
def multipart(fields):
    def check(headers, raw):
        from email import policy
        from email.parser import BytesParser

        mime = ("Content-Type: " + headers["Content-Type"] + "\r\n\r\n").encode() + raw
        parts = BytesParser(policy=policy.default).parsebytes(mime)
        actual = {}
        for part in parts.iter_parts():
            name = part.get_param("name", header="content-disposition")
            if part.get_filename() is not None:
                actual[name] = (part.get_filename(), part.get_content_type(), part.get_payload(decode=True))
            else:
                actual[name] = part.get_content()
        assert actual == fields, (fields, actual)
    return check


add("UploadSkill", ["zip-bytes"],
    post("/skills", multipart({"files[]": ("skill.zip", "application/zip", b"zip-bytes"),
                              "scope": "project", "description": "A skill"}), headers=KEY),
    go=["zip-bytes", {"Scope": "project", "Description": "A skill", "IdempotencyKey": "parity-key"}],
    ts=["zip-bytes", {"scope": "project", "description": "A skill", "idempotencyKey": "parity-key"}],
    kwargs={"scope": "project", "description": "A skill", "idempotency_key": "parity-key"})
add("UploadSkillVersion", ["skill_one", "zip-bytes"],
    post("/skills/skill_one/versions", multipart({"files[]": ("skill.zip", "application/zip", b"zip-bytes")})),
    go=["skill_one", "zip-bytes", {}])
add("ListSkills", [], rows("/skills", "skills", query={"scope": "project", "q": "build", "page": 2}),
    go=[{"Scope": "project", "Q": "build", "Page": 2}], ts=[{"scope": "project", "q": "build", "page": 2}],
    kwargs={"scope": "project", "q": "build", "page": 2}, result=[ROW])
add("DeleteSkill", ["skill_one"], delete("/skills/skill_one"), result=None)

# Sessions, opaque event cursor and legacy sequence, SSE replay filtering.
session = {"initial_events": [{"type": "user.message", "content": "hello"}]}
add("CreateSession", [AGENT, session], post(A + "/sessions", session, headers=KEY),
    go=[AGENT, session, "parity-key"], ts=[AGENT, session, "parity-key"], kwargs={"idempotency_key": "parity-key"})
bound = {"isolation": "session", "vault_ids": ["vlt_one"], "vault_binding_options": {"expires_at": None}}
add("CreateSession", [AGENT, bound], post(A + "/sessions", bound, headers=KEY),
    go=[AGENT, bound, "parity-key"], ts=[AGENT, bound, "parity-key"], kwargs={"idempotency_key": "parity-key"},
    title="CreateSession with Vault binding")
add("GetSession", [AGENT, SESSION], get(S, query={"history": "true", "limit": 8}),
    go=[AGENT, SESSION, {"History": True, "Limit": 8}], ts=[AGENT, SESSION, {"history": True, "limit": 8}],
    kwargs={"history": True, "limit": 8})
add("ListSessions", [AGENT], rows(A + "/sessions", "sessions", query={"page": 2}),
    go=[AGENT, 2], ts=[AGENT, {"page": 2}], kwargs={"page": 2}, result=[ROW])
sessions = {"sessions": [ROW], "next_cursor": "sls_v++ 2", "includes_deleted": True}
add("ListSessionPage", [AGENT],
    get(A + "/sessions", query={"cursor": "sls1:0", "exclude_channels": "", "include_surfaces": "api,web",
                               "include_archived": "false", "include_deleted": "false"}, response=sessions),
    go=[AGENT, {"ExcludeChannels": [""], "IncludeSurfaces": ["api", "web"], "IncludeArchived": False, "IncludeDeleted": False}],
    ts=[AGENT, {"excludeChannels": [""], "includeSurfaces": ["api", "web"], "includeArchived": False, "includeDeleted": False}],
    kwargs={"exclude_channels": [""], "include_surfaces": ["api", "web"], "include_archived": False, "include_deleted": False},
    result=sessions)
add("ListSessionPage", [AGENT], get(A + "/sessions", query={"cursor": "sls1:0"}, response={"sessions": []}),
    go=[AGENT, {}], result={"sessions": [], "next_cursor": None},
    normalize={"py": "session_page", "go": "session_page"}, title="ListSessionPage defaults")
add("ArchiveSession", [AGENT, SESSION], post(S + "/archive", response=ROW), result={**ROW, "archived": False})
add("DeleteSession", [AGENT, SESSION], delete(S), result=None)
events = [{"type": "user.message", "content": "hi", "idempotency_key": "message-one"}]
receipts = [{"id": "evt_out", "accepted": True, "type": "user.message"}]
add("PostEvents", [AGENT, SESSION, events], post(S + "/events", {"events": events}, response={"events": receipts}),
    result=receipts, normalize={"ts": "receipts"})
evt1 = {"seq": 1, "event_type": "run.started", "id": "evt_a", "payload": {"status": "started"}}
evt2 = {"seq": 2, "event_type": "run.finished", "id": "evt_b", "payload": {"status": "succeeded"}}
expect1 = {"seq": 1, "type": "run.started", "id": "evt_a", "payload": {"status": "started"}}
expect2 = {"seq": 2, "type": "run.finished", "id": "evt_b", "payload": {"status": "succeeded"}}
for method, output, normalizer in (
    ("ListEvents", [expect1], "events"),
    ("ListEventsPage", {"events": [expect1], "more": True, "next": "opaque+/next"}, "events_page"),
):
    add(method, [AGENT, SESSION],
        get(S + "/events", query={"cursor": "opaque/+", "types": "run.started,run.finished", "limit": 3},
            response={"events": [evt1], "has_more": True, "next_cursor": "opaque+/next"}),
        go=[AGENT, SESSION, {"Cursor": "opaque/+", "Types": ["run.started", "run.finished"], "Limit": 3}],
        ts=[AGENT, SESSION, {"cursor": "opaque/+", "types": ["run.started", "run.finished"], "limit": 3}],
        kwargs={"cursor": "opaque/+", "types": ["run.started", "run.finished"], "limit": 3},
        result=output, normalize=dict.fromkeys(("ts", "go", "py"), normalizer))
add("ListAllEvents", [AGENT, SESSION],
    [get(S + "/events", query={"limit": 1}, response={"events": [evt1], "has_more": True, "next_cursor": "next/+"}),
     get(S + "/events", query={"cursor": "next/+", "limit": 1}, response={"events": [evt2], "has_more": False})],
    go=[AGENT, SESSION, {"PageSize": 1}], ts=[AGENT, SESSION, {"pageSize": 1}],
    kwargs={"page_size": 1}, result=[expect1, expect2], normalize=dict.fromkeys(("ts", "go", "py"), "events"))
add("ListEvents", [AGENT, SESSION],
    get(S + "/events", response={"events": [evt1]}),
    go=[AGENT, SESSION, {"Types": []}], ts=[AGENT, SESSION, {"types": []}], kwargs={"types": []},
    title="ListEvents omits an empty type filter", result=[expect1],
    normalize=dict.fromkeys(("ts", "go", "py"), "events"))
add("ListAllEvents", [AGENT, SESSION],
    get(S + "/events", query={"limit": 500}, response={"events": [evt1], "has_more": False}),
    go=[AGENT, SESSION, {}], title="ListAllEvents first page is terminal without a cursor",
    result=[expect1], normalize=dict.fromkeys(("ts", "go", "py"), "events"))
add("ListAllEvents", [AGENT, SESSION],
    [get(S + "/events", query={"cursor": "previous", "limit": 1}, response={"events": [evt1], "has_more": True, "next_cursor": "next"}),
     get(S + "/events", query={"cursor": "next", "limit": 1}, response={"events": [evt1], "has_more": True, "next_cursor": "previous"})],
    go=[AGENT, SESSION, {"Cursor": "previous", "PageSize": 1}],
    ts=[AGENT, SESSION, {"cursor": "previous", "pageSize": 1}],
    kwargs={"cursor": "previous", "page_size": 1}, title="ListAllEvents stops on a cursor cycle",
    result=[expect1], normalize=dict.fromkeys(("ts", "go", "py"), "events"))
add("ListAllEvents", [AGENT, SESSION],
    [get(S + "/events", query={"after": 0, "limit": 1}, response={"events": [evt1]}),
     get(S + "/events", query={"after": 1, "limit": 1}, response={"events": [evt1]})],
    go=[AGENT, SESSION, {"PageSize": 1, "After": 0}], ts=[AGENT, SESSION, {"pageSize": 1, "after": 0}],
    kwargs={"page_size": 1, "after": 0}, title="ListAllEvents legacy repeated boundary",
    result=[expect1], normalize=dict.fromkeys(("ts", "go", "py"), "events"))
stream = b': comment\n\nevent: event_delta\ndata: {"seq":99}\n\nid: opaque-a\nevent: event\ndata: {"seq":1,"event_type":"run.started","id":"evt_a","payload":{"status":"started"}}\n\nid: replay\ndata: {"seq":1}\n\nid: opaque-b\ndata: {"seq":2,"event_type":"run.finished","id":"evt_b","payload":{"status":"succeeded"}}\n\n'
add("StreamEvents", [AGENT, SESSION],
    get(S + "/events/stream", query={"cursor": "resume/+"}, headers={"Accept": "text/event-stream"}, response=stream),
    go=[AGENT, SESSION, {"Cursor": "resume/+"}], ts=[AGENT, SESSION, {"cursor": "resume/+"}],
    kwargs={"cursor": "resume/+"}, iterate=True, result=[{**expect1, "cursor": "opaque-a"}, {**expect2, "cursor": "opaque-b"}],
    normalize=dict.fromkeys(("ts", "go", "py"), "events"))

# Artifacts and deprecated workspace files derive and reuse ownership by Agent.
add("ListArtifacts", [AGENT], [get(A, response={"ownership": OWN}),
    get(A + "/artifacts", query={**OWN, "session_id": SESSION, "source_path": "dir/a b"}, response={"artifacts": [ROW], **MARKER})],
    go=[AGENT, {"SessionID": SESSION, "SourcePath": "dir/a b"}],
    ts=[AGENT, {"sessionId": SESSION, "sourcePath": "dir/a b"}],
    kwargs={"session_id": SESSION, "source_path": "dir/a b"}, result={"artifacts": [ROW], **MARKER})
add("GetArtifact", [AGENT, "art_one"], get(A + "/artifacts/art_one", query=OWN))
add("DownloadArtifact", [AGENT, "art_one"], post(A + "/artifacts/art_one:download", query=OWN))
add("DeleteArtifact", [AGENT, "art_one"], Request("DELETE", A + "/artifacts/art_one", query=OWN))
add("GetWorkspaceFile", [AGENT, "dir/a b"], get(A + "/files", query={**OWN, "path": "dir/a b", "showHidden": False}),
    go=[AGENT, "dir/a b", False], ts=[AGENT, "dir/a b", {"showHidden": False}], kwargs={"show_hidden": False})
add("WriteWorkspaceFile", [AGENT, "dir/a b", "hello"], post(A + "/files", {"path": "dir/a b", "content": "hello"}))
add("GetWorkspaceFileContent", [AGENT, "dir/a b"],
    get(A + "/files/content", query={**OWN, "path": "dir/a b", "download": True}, response=b"\r\n\x00"),
    go=[AGENT, "dir/a b", True], ts=[AGENT, "dir/a b", {"download": True}],
    kwargs={"download": True}, result=base64.b64encode(b"\r\n\x00").decode())

# Schedules, wake/exec and file upload, Work-key environment methods.
schedule = {"schedule_spec": {"kind": "cron", "expression": "0 9 * * *"}, "payload": {"kind": "agentTurn", "thinking": "low"}}
schedule_update = {"payload": {"kind": "agentTurn", "thinking": None}}
add("ListSchedules", [AGENT], rows(A + "/schedules", "schedules"), result=[ROW])
add("CreateSchedule", [AGENT, schedule], post(A + "/schedules", schedule, headers=KEY),
    go=[AGENT, schedule, "parity-key"], ts=[AGENT, schedule, "parity-key"], kwargs={"idempotency_key": "parity-key"})
add("GetSchedule", [AGENT, "schedule_one"], get(A + "/schedules/schedule_one"))
add("UpdateSchedule", [AGENT, "schedule_one", {**schedule_update, "scheduleSpec": {}, "execution": {}}],
    put(A + "/schedules/schedule_one", schedule_update))
add("DeleteSchedule", [AGENT, "schedule_one"], delete(A + "/schedules/schedule_one"), result=None)
add("TriggerSchedule", [AGENT, "schedule_one"], post(A + "/schedules/schedule_one/trigger", response=ROW),
    result={**ROW, "triggered": False})
add("ListScheduleRuns", [AGENT, "schedule_one"], rows(A + "/schedules/schedule_one/runs", "runs", query={"limit": 2}),
    go=[AGENT, "schedule_one", 2], ts=[AGENT, "schedule_one", {"limit": 2}], kwargs={"limit": 2}, result=[ROW])
wake = {"mode": "now", "text": "wake", "deliverToUser": False}
add("Wake", [AGENT, wake], post(A + "/wake", wake))
add("Exec", [AGENT, ["printf", "%s", "a b"]], post(A + "/exec", {"args": ["printf", "%s", "a b"]}))

upload_text = "hello 世界"
upload_digest = hashlib.sha256(upload_text.encode()).hexdigest()
upload_path = "folder/file.txt"
upload_target = "/workspace/" + upload_path
upload_result = {"size": len(upload_text.encode()), "sha256": upload_digest}
exec_path = "/tmp/folder/file.txt"


def stored_body(headers, raw):
    assert raw == upload_text.encode(), raw
    assert headers.get("Content-Length") == str(len(raw)) and not headers.get("Transfer-Encoding"), headers


def upload_body(phase):
    def check(_headers, raw):
        args = json.loads(raw)["args"]
        assert args[0:2] == ["bash", "-c"], args
        assert args[4].startswith(exec_path + ".upload-"), args
        if phase == "create":
            assert "mkdir" in args[2] and len(args) == 5, args
        if phase == "write":
            assert "base64" in args[2] and base64.b64decode(args[5]) == upload_text.encode(), args
        if phase == "move":
            assert "sha256sum" in args[2] and args[5:7] == [exec_path, upload_digest], args
    return check


# Inside /workspace: the Files API, with the bytes sent to storage without the API key.
add("UploadFile", [AGENT, upload_path, upload_text], [
    post("/files", {"filename": "upload.bin", **upload_result}, status=201, response={
        "file_id": "file:one", "upload": {"method": "PUT", "url": "__GATEWAY__/storage/file-one?signature=synthetic",
                                          "headers": {"x-amz-checksum-sha256": "synthetic-checksum"}}}),
    Request("PUT", "/storage/file-one", query={"signature": "synthetic"}, body=stored_body, response=b"",
            headers={"x-amz-checksum-sha256": "synthetic-checksum"}, external=True),
    post("/files/file%3Aone%3Acomplete"),
    post(A + "/files%3Aimport", {"file_id": "file:one", "path": upload_target},
         response={"file_id": "file:one", "path": upload_target, **upload_result}),
    post("/files/file%3Aone/delete"),
], result={"path": upload_target, **upload_result}, normalize={"go": "upload"})
# Outside /workspace: base64 chunks through exec.
add("UploadFile", [AGENT, exec_path, upload_text],
    [post(A + "/exec", upload_body(phase), response={"exit_code": 0, "stdout": exec_path, "stderr": ""})
     for phase in ("create", "write", "move")],
    result={"path": exec_path, **upload_result}, normalize={"go": "upload"})
add("ListEnvironments", [], rows("/environments", "environments", query={"page": 2}),
    go=[2], ts=[{"page": 2}], kwargs={"page": 2}, result=[ROW])
add("GetEnvironment", ["env_one"], get("/environments/env_one"))
env = {"name": "local-test"}
add("CreateEnvironment", [], post("/environments", {"resource": env, "ownership": OWN}, headers=KEY),
    go=[{"resource": env, "ownership": OWN}, "parity-key"],
    ts=[{"resource": env, "ownership": OWN}, "parity-key"], py=[env, OWN], kwargs={"idempotency_key": "parity-key"})
add("ArchiveEnvironment", ["env_one"], post("/environments/env_one%3Aarchive"))
config = {"image": "synthetic-image"}
add("CreateEnvironmentVersion", ["env_one", config],
    post("/environments/env_one/versions", {"resource": {"config": config}}, headers=KEY),
    go=["env_one", config, "parity-key"], ts=["env_one", config, "parity-key"], kwargs={"idempotency_key": "parity-key"})
add("GetEnvironmentVersion", ["env_one", 2], get("/environments/env_one/versions/2", query={"resource_class": "pro"}),
    go=["env_one", 2, "pro"], ts=["env_one", 2, {"resourceClass": "pro"}], kwargs={"resource_class": "pro"})

# Developer resources, approvals, custom tool calls and callback administration.
add("GetAgentDatabase", [AGENT], get(A + "/database"))
opts("GetAgentDatabaseRows", [AGENT, "job queue"], get(A + "/database/tables/job%20queue/rows", query={"limit": 2, "offset": 0}),
     {"limit": 2, "offset": 0})
usage = {"range": "7d", "group_by": "session", "per_page": 10, "cursor": "plus/+"}
opts("GetUsage", [], get("/usage", query=usage), usage,
     ts={"range": "7d", "groupBy": "session", "perPage": 10, "cursor": "plus/+"})
add("GetBalance", [], get("/balance"))
opts("GetRunOutput", [AGENT, SESSION, "run_one"], get(S + "/runs/run_one/output", query={"cursor": "opaque/+", "limit": 1}),
     {"cursor": "opaque/+", "limit": 1})
run_output_file = {"name": "report.pdf", "content_type": "application/pdf", "size": 4}
run_output = {
    "run": {"run_id": "run_one"},
    "items": [{"seq": 1, "kind": "attachment", "source": "tool", "artifacts": [
        dict(run_output_file, artifact_id=None, conversation_attachment_id="evt_one:0", **MARKER),
        dict(run_output_file, artifact_id="art_legacy"),
    ]}],
    "has_more": False,
    "next_cursor": None,
    "output_complete": True,
}
opts("GetRunOutput", [AGENT, SESSION, "run_one"],
     get(S + "/runs/run_one/output", response=run_output), {},
     title="GetRunOutput attachment identities", result=run_output)
# Conversation attachments: a signed URL fetched without the key, or the content route for an
# isolated Session. "__GATEWAY__" in a response is the loopback server's own origin.
attachment = A + "/conversations/" + SESSION + "/attachments/evt_one%3A0"
attachment_args = [AGENT, SESSION, "evt_one:0"]
attachment_file = b"\r\n\x00\xff"
stream_required = {"error": {"type": "attachment_stream_required", "message": "stream it"}}
attachment_modes = {
    "URL": [get(attachment + "/download", response={"url": "__GATEWAY__/storage/evt_one"}),
            Request("GET", "/storage/evt_one", response=attachment_file, external=True)],
    "isolated": [get(attachment + "/download", status=409, response=stream_required),
                 get(attachment + "/content", response=attachment_file)],
}
for method in ("ReadConversationAttachment", "StreamConversationAttachment"):
    for mode, requests in attachment_modes.items():
        add(method, attachment_args, requests, title=f"{method} {mode}",
            result=base64.b64encode(attachment_file).decode())
    # The body is fetched only for the documented isolation error.
    add(method, attachment_args,
        get(attachment + "/download", status=409,
            response={"error": {"type": "artifact_not_ready", "message": "still preparing"}}),
        title=f"{method} artifact not ready", error=True,
        result={"status": 409, "type": "artifact_not_ready", "code": "", "retryable": False, "request_id": ""})
add("GetConversationAttachmentURL", attachment_args,
    get(attachment + "/download", response={"url": "https://storage.test/evt_one", **MARKER}),
    ts_method="getConversationAttachmentUrl", result={"url": "https://storage.test/evt_one", **MARKER})
add("GetConversationAttachmentURL", attachment_args,
    get(attachment + "/download", status=409, response=stream_required),
    ts_method="getConversationAttachmentUrl", title="GetConversationAttachmentURL isolated", error=True,
    result={"status": 409, "type": "attachment_stream_required", "code": "", "retryable": False, "request_id": ""})
for name, plural, path, item in (
    ("Approval", "Approvals", "/approvals", "approval_one"),
    ("CustomToolCall", "CustomToolCalls", "/custom_tool_calls", "call_one"),
):
    query = {"status": "pending", "session_id": SESSION}
    opts("List" + plural, [AGENT], rows(A + path, path.strip("/"), query=query), query,
         ts={"status": "pending", "sessionId": SESSION}, result=[ROW])
    opts("List" + name + "Page", [AGENT], get(A + path, query={**query, "limit": 50}), query,
         ts={"status": "pending", "sessionId": SESSION})
    add("Get" + name, [AGENT, item], get(A + path + "/" + item))
resolution = {"decision": "allow-once", "resolvedBy": "local_user"}
add("ResolveApproval", [AGENT, "approval_one", resolution], post(A + "/approvals/approval_one/resolve", resolution),
    py=[AGENT, "approval_one"], kwargs={"decision": "allow-once", "resolved_by": "local_user"})
content = [{"type": "text", "text": "tool result"}]
tool_resolution = {"content": content, "is_error": False, "resolved_by": "local_user"}
add("ResolveCustomToolCall", [AGENT, "call_one", tool_resolution], post(A + "/custom_tool_calls/call_one/result", tool_resolution),
    py=[AGENT, "call_one"], kwargs=tool_resolution,
    ts=[AGENT, "call_one", {"content": content, "isError": False, "resolvedBy": "local_user"}])


def check_tool_turn_result(expected):
    def check(headers, raw):
        assert headers.get_content_type() == "application/json"
        actual = json.loads(raw)
        # The gateway accepts both spellings. Preserve omission and explicit false.
        if "endTurn" in actual:
            assert "end_turn" not in actual
            actual["end_turn"] = actual.pop("endTurn")
        assert actual == expected, (expected, actual)
    return check


for end_turn in (False, True):
    body = {**tool_resolution, "end_turn": end_turn}
    add("ResolveCustomToolCall", [AGENT, "call_one", body],
        post(A + "/custom_tool_calls/call_one/result", check_tool_turn_result(body),
             status=202, response={**ROW, "end_turn": end_turn, "signaled": True}),
        py=[AGENT, "call_one"], kwargs=body,
        ts=[AGENT, "call_one", {"content": content, "isError": False, "resolvedBy": "local_user", "endTurn": end_turn}],
        title=f"ResolveCustomToolCall preserves end_turn={end_turn}",
        result={**ROW, "end_turn": end_turn, "signaled": True})

opts("ListAgentWebhooks", [AGENT], get(A + "/webhooks", query={"limit": 2}), {"limit": 2})
webhook = {"url": "https://example.test/webhook", "events": ["run.finished"]}
add("CreateAgentWebhook", [AGENT, webhook], post(A + "/webhooks", webhook, headers=KEY),
    go=[AGENT, webhook, "parity-key"], ts=[AGENT, webhook, "parity-key"], kwargs={"idempotency_key": "parity-key"})
add("GetAgentWebhook", [AGENT, "wh_one"], get(W))
add("UpdateAgentWebhook", [AGENT, "wh_one", {"enabled": False}], post(W + "/update", {"enabled": False}))
add("DeleteAgentWebhook", [AGENT, "wh_one"], post(W + "/delete", {}, status=204), result=None)
rotate = {"previous_secret_expires_in_seconds": 60}
add("RotateAgentWebhookSecret", [AGENT, "wh_one", rotate], post(W + "/rotate-secret", rotate, headers=KEY),
    go=[AGENT, "wh_one", rotate, "parity-key"], ts=[AGENT, "wh_one", rotate, "parity-key"], kwargs={"idempotency_key": "parity-key"})
add("TestAgentWebhook", [AGENT, "wh_one"], post(W + "/test", {}, headers=KEY, status=202),
    go=[AGENT, "wh_one", "parity-key"], ts=[AGENT, "wh_one", "parity-key"], kwargs={"idempotency_key": "parity-key"})
add("GetAgentWebhookEvent", [AGENT, "evt_one"], get(A + "/webhooks/events/evt_one"))
filters = {"event_type": "run.finished", "status": "dead", "cursor": "opaque:+"}
opts("ListAgentWebhookDeliveries", [AGENT, "wh_one"], get(W + "/deliveries", query=filters), filters,
     ts={"eventType": "run.finished", "status": "dead", "cursor": "opaque:+"})
add("GetAgentWebhookDelivery", [AGENT, "wh_one", "delivery_one"], get(W + "/deliveries/delivery_one"))
add("RedeliverAgentWebhookDelivery", [AGENT, "wh_one", "delivery_one"],
    post(W + "/deliveries/delivery_one/redeliver", {}, headers=KEY),
    go=[AGENT, "wh_one", "delivery_one", "parity-key"], ts=[AGENT, "wh_one", "delivery_one", "parity-key"],
    kwargs={"idempotency_key": "parity-key"})
batch = {"delivery_ids": ["delivery_one"]}
add("RedeliverAgentWebhookDeliveries", [AGENT, "wh_one", batch], post(W + "/deliveries/redeliver", batch, headers=KEY),
    go=[AGENT, "wh_one", batch, "parity-key"], ts=[AGENT, "wh_one", batch, "parity-key"], kwargs={"idempotency_key": "parity-key"})

# Vault request revisions, optional credentials, revoke and offboarding.
def vault_write(method, args, path, body=MISSING, *, versioned=False, void=False):
    go = [*args, {"Revision": 2, "IdempotencyKey": "parity-key"} if versioned else "parity-key"]
    ts = [*args, {"revision": 2, "idempotencyKey": "parity-key"} if versioned else {"idempotencyKey": "parity-key"}]
    kwargs = {"idempotency_key": "parity-key"}
    if versioned:
        kwargs["revision"] = 2
    add(method, args, post(path, body, headers=REVISION if versioned else KEY, status=204 if void else 200),
        go=go, ts=ts, kwargs=kwargs, result=None if void else ROW)


vault_body = {"scope": "org", "name": "Local fixture"}
credential = {"name": "Fixture", "auth": {"type": "static_bearer", "token": "synthetic"}}
offboarding = {"sessions": [{"agent_id": AGENT, "session_id": SESSION}]}
vault_write("CreateVault", [vault_body], "/vaults", vault_body)
opts("ListVaults", [], get("/vaults", query={"cursor": "token/+", "scope": "org", "limit": 2}),
     {"cursor": "token/+", "scope": "org", "limit": 2})
add("GetVault", ["vlt_one"], get(V))
vault_write("UpdateVault", ["vlt_one", {"name": "Changed"}], V + "/update", {"name": "Changed"}, versioned=True)
vault_write("ArchiveVault", ["vlt_one"], V + "/archive", versioned=True)
vault_write("DeleteVault", ["vlt_one"], V + "/delete", versioned=True, void=True)
vault_write("CreateVaultCredential", ["vlt_one", credential], V + "/credentials", credential)
opts("ListVaultCredentials", ["vlt_one"], get(V + "/credentials", query={"limit": 2}), {"limit": 2})
add("GetVaultCredential", ["vlt_one", "vcr_one"], get(C))
vault_write("UpdateVaultCredential", ["vlt_one", "vcr_one", {"name": "Changed"}], C + "/update", {"name": "Changed"}, versioned=True)
vault_write("ArchiveVaultCredential", ["vlt_one", "vcr_one"], C + "/archive", versioned=True)
vault_write("DeleteVaultCredential", ["vlt_one", "vcr_one"], C + "/delete", versioned=True, void=True)
add("ValidateVaultCredential", ["vlt_one", "vcr_one"], post(C + "/validate"))
vault_write("RevokeSessionVaultBinding", [AGENT, SESSION], S + "/vault-binding/revoke", versioned=True)
vault_write("CreateVaultOffboarding", [offboarding], "/vault-offboardings", offboarding)
add("GetVaultOffboarding", ["off_one"], get("/vault-offboardings/off_one"))

# Exact API codes from mixed envelopes and transient classification.
error_response = {"code": "vault.binding_revoked", "error": {"type": "vault_binding_revoked", "message": "revoked",
                  "request_id": "nested"}, "request_id": "top"}
add("GetSession", [AGENT, SESSION], get(S, status=409, response=error_response), go=[AGENT, SESSION, {}],
    title="Mapped error preserves both codes", error=True,
    result={"status": 409, "code": "vault.binding_revoked", "type": "vault_binding_revoked", "retryable": False, "request_id": "nested"})
add("GetBalance", [], get("/balance", status=503, response=b"upstream unavailable"), title="Transient error",
    error=True, result={"status": 503, "code": "", "type": "", "retryable": True, "request_id": ""})
