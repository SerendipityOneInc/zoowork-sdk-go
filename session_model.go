package zoowork

import (
	"context"
	"net/http"
)

// GetSessionModel reads the Session's current and next-turn model, thinking
// level, available choices, and versions required for an update.
func (c *Client) GetSessionModel(ctx context.Context, agentID, sessionID string) (Object, error) {
	return c.object(ctx, http.MethodGet, sessionPath(agentID, sessionID)+"/model", nil, nil)
}

// UpdateSessionModel changes a Session's model or thinking level for its next turn.
// Supply expected_selection_version and expected_config_version from GetSessionModel.
// Set model_id to select a model or nil to follow the Agent again. Set thinking
// to a level or nil to clear the Session's level. Omit a key to leave its setting
// in place, subject to a model switch clearing the previous level.
//
// The service reports a stale version as task_model_changed. Read the current
// selection before deciding whether to send another update. The client does not
// retry this call or send an idempotency key.
func (c *Client) UpdateSessionModel(ctx context.Context, agentID, sessionID string, update Object) (Object, error) {
	return c.object(ctx, http.MethodPut, sessionPath(agentID, sessionID)+"/model", nil, update)
}
