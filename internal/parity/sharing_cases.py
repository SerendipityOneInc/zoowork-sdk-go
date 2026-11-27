"""Synthetic Go, TypeScript and Python contracts for Agent sharing and revisions."""

from cases import A, AGENT, KEY, MARKER, Case, call, get, post, snake

SHARING_CASES = []


def sharing_case(method, args, request, result, *, ts=None, py=None, kwargs=None,
                 title=None, error=False):
    SHARING_CASES.append(Case(
        title or method,
        call(method, args),
        call(method[0].lower() + method[1:], args if ts is None else ts),
        call(snake(method), args if py is None else py, kwargs=kwargs or {}),
        [request],
        result,
        error=error,
    ))


share_link = {"share_id": "share_one", "created_at": "2026-01-01T00:00:00Z", **MARKER}
install_token = "fixture-install-token"
token_header = {"X-Agent-Install-Token": install_token}
create_key = " parity-key\t"

created_link = {**share_link, "token": install_token}
sharing_case(
    "CreateShareLink", [AGENT, create_key],
    post(A + "/share-links", headers=KEY, status=201, response=created_link), created_link,
    py=[AGENT], kwargs={"idempotency_key": create_key},
)
sharing_case(
    "CreateShareLink", [AGENT, "parity-key"],
    post(A + "/share-links", headers=KEY, response=share_link), share_link,
    title="CreateShareLink preserves a replay without a token",
    py=[AGENT], kwargs={"idempotency_key": "parity-key"},
)
links = [{**share_link, "revoked_at": None}]
sharing_case("ListShareLinks", [AGENT], get(A + "/share-links", response=links), links)
sharing_case(
    "RevokeShareLink", [AGENT, "share? +"],
    post(A + "/share-links/share%3F%20%2B/revoke", status=204), None,
)

revision = "revision: source+1"
preview = {
    "name": "Shared Agent",
    "description": "Synthetic shared revision",
    "avatar_url": None,
    "quick_commands": [{"name": "Summarize", "prompt": "Summarize this."}],
    "source_revision_id": revision,
    "already_installed": False,
    **MARKER,
}
sharing_case(
    "PreviewInstall", [install_token],
    get("/agent-installs/preview", headers=token_header, response=preview), preview,
)
installation = {"agent_id": AGENT, "source_revision_id": revision, **MARKER}
install_body = {"expected_source_revision_id": revision}
sharing_case(
    "InstallSharedAgent", [install_token, revision, "parity-key"],
    post("/agent-installs", install_body, headers={**KEY, **token_header},
         status=201, response=installation), installation,
    py=[install_token], kwargs={**install_body, "idempotency_key": "parity-key"},
)

installed_page = {"installs": [], "next_cursor": None, **MARKER}
sharing_case(
    "ListInstalledAgents", [{}], get("/agent-installs", response=installed_page), installed_page,
    ts=[], py=[],
)
installed_page = {"installs": [{**installation, "shared_revision_id": None, "update_available": False}],
                  "next_cursor": "next: +/", **MARKER}
installed_filter = {"update_available": False, "cursor": "opaque: +/", "limit": 5}
sharing_case(
    "ListInstalledAgents",
    [{"UpdateAvailable": False, "Cursor": installed_filter["cursor"], "Limit": installed_filter["limit"]}],
    get("/agent-installs", query=installed_filter, response=installed_page), installed_page,
    title="ListInstalledAgents forwards an explicit false and opaque cursor",
    ts=[installed_filter], py=[], kwargs=installed_filter,
)

update_core = {"target_source_revision_id": revision, "expected_local_revision_id": "local?rev"}
update_core_go = {"TargetSourceRevisionID": revision, "ExpectedLocalRevisionID": "local?rev"}
applied = {"state": "succeeded", "source_revision_id": revision, "active_revision_id": "new_local",
           "apply": {"state": "applied", "config_version": 7, "phase": None, "blockers": []}, **MARKER}
sharing_case(
    "UpdateInstalledAgent", [AGENT, {**update_core_go, "ConfirmRebuild": False, "ExpectedConfigVersion": 6}, "parity-key"],
    post(A + "/build/update", update_core, headers=KEY, response=applied), applied,
    title="UpdateInstalledAgent omits rebuild fields for ordinary apply",
    ts=[AGENT, {**update_core, "confirm_rebuild": False, "expected_config_version": 6}, "parity-key"],
    py=[AGENT],
    kwargs={**update_core, "confirm_rebuild": False, "expected_config_version": 6, "idempotency_key": "parity-key"},
)
confirm_update = {**update_core, "confirm_rebuild": True, "expected_config_version": 7}
updating = {"state": "updating", "source_revision_id": "previous", "active_revision_id": None,
            "apply": {"state": "in_progress", "config_version": 8, "phase": "preparing", "blockers": []}, **MARKER}
sharing_case(
    "UpdateInstalledAgent", [AGENT, {**update_core_go, "ConfirmRebuild": True, "ExpectedConfigVersion": 7}, "parity-key"],
    post(A + "/build/update", confirm_update, headers=KEY, response=updating), updating,
    title="UpdateInstalledAgent confirms rebuild against the observed config version",
    ts=[AGENT, confirm_update, "parity-key"], py=[AGENT],
    kwargs={**confirm_update, "idempotency_key": "parity-key"},
)
sharing_case(
    "GetUpdateStatus", [AGENT],
    get(A + "/build/update-status", response=updating), updating,
)

revision_record = {"revision_id": "r?2 +", "parent_revision_id": None, "commit_message": "Initial",
                   "created_at": "2026-01-01T00:00:00Z", "validation_passed": True, **MARKER}
revisions = {"revisions": [revision_record], **MARKER}
sharing_case("ListRevisions", [AGENT], get(A + "/revisions", response=revisions), revisions)
diff = {"revision_id": revision_record["revision_id"], "parent_revision_id": None,
        "unified_diff": "@@ -0,0 +1 @@\n+Hello\n", **MARKER}
sharing_case(
    "GetRevisionDiff", [AGENT, revision_record["revision_id"]],
    get(A + "/revisions/r%3F2%20%2B/diff", response=diff), diff,
)

code = "fixture.revision_conflict"
sharing_case(
    "InstallSharedAgent", [install_token, revision, "parity-key"],
    post("/agent-installs", install_body, headers={**KEY, **token_header}, status=409,
         response={"code": code, "detail": "Synthetic revision conflict"}),
    {"status": 409, "type": code, "code": code, "retryable": False, "request_id": ""},
    title="InstallSharedAgent preserves the server error code",
    py=[install_token], kwargs={**install_body, "idempotency_key": "parity-key"}, error=True,
)
