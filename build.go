package zoowork

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// BuildAgentInput controls creation of a Build Agent. Nil fields are omitted.
type BuildAgentInput struct {
	Name   *string `json:"name,omitempty"`
	Intent *string `json:"intent,omitempty"`
	Model  *string `json:"model,omitempty"`
}

// BuildApplyOptions controls confirmation of an Environment rebuild.
// A confirmed rebuild requires the expected working revision and config version.
type BuildApplyOptions struct {
	ConfirmRebuild        bool    `json:"confirm_rebuild"`
	ExpectedRevisionID    *string `json:"expected_revision_id,omitempty"`
	ExpectedConfigVersion *int    `json:"expected_config_version,omitempty"`
}

// PublishBuildInput selects the revision to share and checks the current sharing pointer.
// A nil ExpectedSharedRevisionID sends null, meaning no revision is currently shared.
type PublishBuildInput struct {
	RevisionID               string  `json:"revision_id"`
	ExpectedSharedRevisionID *string `json:"expected_shared_revision_id"`
}

// CreateBuildAgent creates a Build Agent and its initial Build session.
// Reuse the idempotency key to retry the same creation.
func (c *Client) CreateBuildAgent(ctx context.Context, input BuildAgentInput, idempotencyKey string) (Object, error) {
	body := struct {
		Mode string `json:"mode"`
		BuildAgentInput
	}{Mode: "build", BuildAgentInput: input}
	return c.buildWrite(ctx, "/agents", body, idempotencyKey, nil)
}

// GetBuild reads the working and effective revisions and their apply status.
func (c *Client) GetBuild(ctx context.Context, agentID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/build", nil, nil)
}

// OpenBuildSession opens or returns the Agent's single Build session.
func (c *Client) OpenBuildSession(ctx context.Context, agentID string) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/build-session", nil, nil)
}

// GetBuildRun reads a Build turn's result using the run ID from the session events.
func (c *Client) GetBuildRun(ctx context.Context, agentID, runID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/build-session/runs/"+pathSegment(runID), nil, nil)
}

// RetryBuildApply retries applying the working revision with the caller's idempotency key.
// Zero-valued options send no confirmation body.
func (c *Client) RetryBuildApply(ctx context.Context, agentID, idempotencyKey string, options BuildApplyOptions) (Object, error) {
	var body any
	if options.ConfirmRebuild {
		body = options
	}
	return c.buildWrite(ctx, agentPath(agentID)+"/build/apply", body, idempotencyKey, nil)
}

// PublishBuild publishes the active revision using the expected sharing pointer as a precondition.
func (c *Client) PublishBuild(ctx context.Context, agentID string, input PublishBuildInput) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/build/publish", nil, input)
}

func (c *Client) buildWrite(ctx context.Context, path string, body any, idempotencyKey string, headers http.Header) (Object, error) {
	key := strings.TrimSpace(idempotencyKey)
	if key == "" {
		return nil, errors.New("zoowork: idempotency key is required and must be a non-empty string")
	}
	headers = headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Set("Idempotency-Key", key)
	result := Object{}
	if err := c.json(ctx, http.MethodPost, path, nil, body, headers, &result); err != nil {
		return nil, err
	}
	return result, nil
}
