"""Session model transport and update semantics shared by the three SDKs."""

from cases import Case, call, get, put


_AGENT = "agent/1"
_SESSION = "session 1"
_MODEL_PATH = "/agents/agent%2F1/sessions/session%201/model"
_OPTIONS = {"default": "medium", "levels": ["off", "low", "medium", "high"]}
_VERSIONS = {"expected_selection_version": 0, "expected_config_version": 7}
_STATE = {
    "session_id": _SESSION,
    "mode": "agent_default",
    "selected_model_id": None,
    "default_model_id": "litellm/example",
    "default_mode": "fixed",
    "next_turn_model_id": "litellm/example",
    "current_model_name": "Example",
    "default_model_name": "Example",
    "current_model_thinking": _OPTIONS,
    "available_models": [{"id": "example", "display_name": "Example", "thinking": _OPTIONS}],
    "thinking": None,
    "default_thinking": "low",
    "selection_version": 0,
    "config_version": 7,
    "applies_from": "next_turn",
    "available": True,
    "writable": True,
    "unavailable_reason": None,
    "future_field": {"preserved": True},
}


def _read(title, request, result, *, error=False):
    args = [_AGENT, _SESSION]
    return Case(
        title, call("GetSessionModel", args), call("getSessionModel", args),
        call("get_session_model", args), [request], result, error=error,
    )


def _update(title, fields, response, *, status=200, error=None):
    body = {**_VERSIONS, **fields}
    args = [_AGENT, _SESSION, body]
    return Case(
        title, call("UpdateSessionModel", args), call("updateSessionModel", args),
        call("update_session_model", args),
        [put(_MODEL_PATH, body, status=status, response=response)],
        response if error is None else error, error=error is not None,
    )


def _error(status, kind, *, code="", retryable=False):
    return {"status": status, "type": kind, "code": code, "retryable": retryable, "request_id": ""}


_READ_ONLY = {
    **_STATE, "available": False, "writable": False,
    "available_models": [], "unavailable_reason": "task_model_read_only",
}
_OVERRIDE = {
    **_STATE, "mode": "override", "selected_model_id": "litellm/example",
    "default_thinking": None, "thinking_supported": True, "selection_version": 1,
}

SESSION_MODEL_CASES = [
    _read("GetSessionModel escapes IDs and preserves unknown fields",
          get(_MODEL_PATH, response=_STATE), _STATE),
    _read("GetSessionModel returns a read-only Session",
          get(_MODEL_PATH, response=_READ_ONLY), _READ_ONLY),
    _read("GetSessionModel preserves the unavailable error",
          get(_MODEL_PATH, status=409, response={"error": {"type": "task_model_unavailable"}}),
          _error(409, "task_model_unavailable"), error=True),
    _update("UpdateSessionModel selects a model and level",
            {"model_id": "example", "thinking": "high"}, {**_OVERRIDE, "thinking": "high"}),
    _update("UpdateSessionModel selects a model with an omitted level",
            {"model_id": "litellm/example"}, _OVERRIDE),
    _update("UpdateSessionModel selects a model with a null level",
            {"model_id": "example", "thinking": None}, _OVERRIDE),
    _update("UpdateSessionModel sets thinking without a model ID",
            {"thinking": "off"}, {**_OVERRIDE, "thinking": "off"}),
    _update("UpdateSessionModel explicitly clears thinking", {"thinking": None}, _OVERRIDE),
    _update("UpdateSessionModel resets to the Agent model", {"model_id": None}, _STATE),
    _update("UpdateSessionModel rejects an invalid reset",
            {"model_id": None, "thinking": "high"}, {"error": {"type": "invalid_request"}},
            status=400, error=_error(400, "invalid_request")),
    _update("UpdateSessionModel preserves version conflicts without retrying",
            {"thinking": "high"}, {"error": {"type": "task_model_changed"}},
            status=409, error=_error(409, "task_model_changed")),
    _update("UpdateSessionModel preserves both Vault error codes",
            {"thinking": "high"},
            {"code": "vault.profile_restricted", "error": {"type": "vault_profile_restricted"}},
            status=403, error=_error(403, "vault_profile_restricted", code="vault.profile_restricted")),
    _update("UpdateSessionModel surfaces gateway failure without retrying",
            {"thinking": "low"}, {"code": "agent.runtime_error"},
            status=502, error=_error(502, "agent.runtime_error", code="agent.runtime_error", retryable=True)),
]
