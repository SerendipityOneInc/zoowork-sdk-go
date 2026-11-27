"""Synthetic Build Agent requests shared by all SDKs."""

from cases import A, AGENT, KEY, Case, call, get, post


def build_case(title, go_call, ts_call, py_call, request, result, *, error=False):
    return Case(title, go_call, ts_call, py_call, [request], result, error=error)


def api_error(status, code):
    return {
        "status": status,
        "type": code,
        "code": code,
        "retryable": False,
        "request_id": "",
    }


key = "parity-key"
receipt = {
    "agent_id": AGENT,
    "config_version": 3,
    "mode": "build",
    "build_session_id": "build_session",
    "working_revision_id": "working",
}
create_options = {"name": "Quote agent", "intent": "", "model": "synthetic-model"}
pending = {"state": "pending", "config_version": 3, "phase": None, "blockers": []}
working = {
    "origin": "created",
    "name": "Quote agent",
    "description": "",
    "avatar_url": None,
    "quick_commands": [{"name": "Quote", "prompt": "Draft a quote"}],
    "working_revision_id": "working",
    "effective_revision_id": None,
    "apply": pending,
    "extra_server_field": {"nested": True},
}
opened = {"session_id": "build_session", "working_revision_id": "working"}
run = {
    "run_id": "run?1",
    "change": "committed",
    "revision_id": "older",
    "working_revision_id": "working",
    "effective_revision_id": "working",
    "apply": {**pending, "state": "superseded"},
}
draft = {
    "run_id": "run2",
    "change": "conflict",
    "working_revision_id": "working",
    "effective_revision_id": None,
}
blocked = {
    **pending,
    "state": "blocked",
    "blockers": [{"code": "agent_revision.environment_rebuild_required", "acknowledgeable": True}],
}
confirm = {
    "confirm_rebuild": True,
    "expected_revision_id": "working",
    "expected_config_version": 3,
}
rebuilding = {**pending, "state": "in_progress", "config_version": 4, "phase": "preparing"}
publish = {"revision_id": "working", "expected_shared_revision_id": None}
published = {"shared_revision_id": "working"}
long_key = "k" * 201

BUILD_CASES = [
    build_case(
        "CreateBuildAgent with options and a trimmed idempotency key",
        call("CreateBuildAgent", [create_options, " \tparity-key\t "]),
        call("createBuildAgent", [create_options, " \tparity-key\t "]),
        call("create_build_agent", [], kwargs={**create_options, "idempotency_key": " \tparity-key\t "}),
        post("/agents", {"mode": "build", **create_options}, headers=KEY, response=receipt, status=201),
        receipt,
    ),
    build_case(
        "CreateBuildAgent with defaults",
        call("CreateBuildAgent", [{}, key]),
        call("createBuildAgent", [{}, key]),
        call("create_build_agent", [], kwargs={"idempotency_key": key}),
        post("/agents", {"mode": "build"}, headers=KEY, response=receipt, status=201),
        receipt,
    ),
    build_case(
        "GetBuild preserves nested and unknown fields",
        call("GetBuild", [AGENT]),
        call("getBuild", [AGENT]),
        call("get_build", [AGENT]),
        get(f"{A}/build", response=working),
        working,
    ),
    build_case(
        "OpenBuildSession",
        call("OpenBuildSession", [AGENT]),
        call("openBuildSession", [AGENT]),
        call("open_build_session", [AGENT]),
        post(f"{A}/build-session", response=opened),
        opened,
    ),
    build_case(
        "GetBuildRun committed superseded result",
        call("GetBuildRun", [AGENT, "run?1"]),
        call("getBuildRun", [AGENT, "run?1"]),
        call("get_build_run", [AGENT, "run?1"]),
        get(f"{A}/build-session/runs/run%3F1", response=run),
        run,
    ),
    build_case(
        "GetBuildRun conflicted result",
        call("GetBuildRun", [AGENT, "run2"]),
        call("getBuildRun", [AGENT, "run2"]),
        call("get_build_run", [AGENT, "run2"]),
        get(f"{A}/build-session/runs/run2", response=draft),
        draft,
    ),
    build_case(
        "GetBuildRun preserves a missing-run API error",
        call("GetBuildRun", [AGENT, "missing"]),
        call("getBuildRun", [AGENT, "missing"]),
        call("get_build_run", [AGENT, "missing"]),
        get(f"{A}/build-session/runs/missing", status=404, response={"code": "agent.build_run_not_found"}),
        api_error(404, "agent.build_run_not_found"),
        error=True,
    ),
    build_case(
        "RetryBuildApply without confirmation body",
        call("RetryBuildApply", [AGENT, key, {}]),
        call("retryBuildApply", [AGENT, key]),
        call("retry_build_apply", [AGENT], kwargs={"idempotency_key": key}),
        post(f"{A}/build/apply", headers=KEY, response=blocked),
        blocked,
    ),
    build_case(
        "RetryBuildApply ignores preconditions when confirmation is false",
        call("RetryBuildApply", [AGENT, key, {**confirm, "confirm_rebuild": False}]),
        call("retryBuildApply", [AGENT, key, {**confirm, "confirm_rebuild": False}]),
        call("retry_build_apply", [AGENT], kwargs={**confirm, "confirm_rebuild": False, "idempotency_key": key}),
        post(f"{A}/build/apply", headers=KEY, response=blocked),
        blocked,
    ),
    build_case(
        "RetryBuildApply confirms rebuild with both pins",
        call("RetryBuildApply", [AGENT, key, confirm]),
        call("retryBuildApply", [AGENT, key, confirm]),
        call("retry_build_apply", [AGENT], kwargs={**confirm, "idempotency_key": key}),
        post(f"{A}/build/apply", confirm, headers=KEY, response=rebuilding),
        rebuilding,
    ),
    build_case(
        "RetryBuildApply preserves a gateway idempotency error",
        call("RetryBuildApply", [AGENT, long_key, {}]),
        call("retryBuildApply", [AGENT, long_key]),
        call("retry_build_apply", [AGENT], kwargs={"idempotency_key": long_key}),
        post(f"{A}/build/apply", headers={"Idempotency-Key": long_key}, status=400,
             response={"code": "agent.invalid_idempotency_key"}),
        api_error(400, "agent.invalid_idempotency_key"),
        error=True,
    ),
    build_case(
        "PublishBuild sends an explicit null for first publication",
        call("PublishBuild", [AGENT, publish]),
        call("publishBuild", [AGENT, publish]),
        call("publish_build", [AGENT], kwargs=publish),
        post(f"{A}/build/publish", publish, response=published),
        published,
    ),
    build_case(
        "PublishBuild uses an opaque previous revision on subsequent publication",
        call("PublishBuild", [AGENT, {**publish, "expected_shared_revision_id": "prior?/revision"}]),
        call("publishBuild", [AGENT, {**publish, "expected_shared_revision_id": "prior?/revision"}]),
        call("publish_build", [AGENT], kwargs={**publish, "expected_shared_revision_id": "prior?/revision"}),
        post(f"{A}/build/publish", {**publish, "expected_shared_revision_id": "prior?/revision"}, response=published),
        published,
    ),
]
