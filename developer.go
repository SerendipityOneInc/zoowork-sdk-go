package zoowork

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// GetWorkspaceFile reads file metadata or directory entries.
//
// Deprecated: The hosted service does not enable the workspace Files routes.
// Ask the Agent to deliver the file with deliver_files (artifact_publish on legacy deployments).
func (c *Client) GetWorkspaceFile(ctx context.Context, agentID, path string, showHidden *bool) (Object, error) {
	query, err := c.workspaceFileQuery(ctx, agentID, path, "showHidden", showHidden)
	if err != nil {
		return nil, err
	}
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/files", query, nil)
}

// WriteWorkspaceFile writes text through the workspace Files API.
//
// Deprecated: The hosted service does not enable the workspace Files routes.
// Use UploadFile to send a file to the Agent's sandbox.
func (c *Client) WriteWorkspaceFile(ctx context.Context, agentID, path, content string) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/files", nil, Object{"path": path, "content": content})
}

// GetWorkspaceFileContent returns the file's original bytes.
//
// Deprecated: The hosted service does not enable the workspace Files routes.
// Ask the Agent to deliver the file with deliver_files (artifact_publish on legacy deployments).
func (c *Client) GetWorkspaceFileContent(ctx context.Context, agentID, path string, download *bool) ([]byte, error) {
	query, err := c.workspaceFileQuery(ctx, agentID, path, "download", download)
	if err != nil {
		return nil, err
	}
	response, err := c.request(ctx, http.MethodGet, agentPath(agentID)+"/files/content", query, nil, nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}

func (c *Client) workspaceFileQuery(ctx context.Context, agentID, path, selector string, flag *bool) (url.Values, error) {
	query, err := c.ownershipSelectors(ctx, agentID)
	if err != nil {
		return nil, err
	}
	query.Set("path", path)
	if flag != nil {
		query.Set(selector, strconv.FormatBool(*flag))
	}
	return query, nil
}

// GetAgentDatabase reads the Agent database projection without provisioning it.
func (c *Client) GetAgentDatabase(ctx context.Context, agentID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/database", nil, nil)
}

// GetAgentDatabaseRows reads rows in a table. The query accepts limit and offset.
func (c *Client) GetAgentDatabaseRows(ctx context.Context, agentID, table string, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/database/tables/"+pathSegment(table)+"/rows", query, nil)
}

// GetUsage reads usage in the current key scope. Query keys use the API's
// spelling, such as range, group_by, session_id and cursor.
func (c *Client) GetUsage(ctx context.Context, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, "/usage", query, nil)
}

// GetBalance reads the Organization's shared balance with a Platform API key.
// available_amount is a decimal USD string.
func (c *Client) GetBalance(ctx context.Context) (Object, error) {
	return c.object(ctx, http.MethodGet, "/balance", nil, nil)
}

// RunOutputArtifact is the wire shape of an attachment in one run output item.
type RunOutputArtifact struct {
	// ArtifactID is null for Session-only files or files forwarded from another Agent.
	// Use ConversationAttachmentID to read those files.
	ArtifactID *string `json:"artifact_id"`
	// Use ConversationAttachmentID with the Session attachment API when present.
	ConversationAttachmentID *string `json:"conversation_attachment_id,omitempty"`
	Name                     string  `json:"name"`
	ContentType              string  `json:"content_type"`
	Size                     int64   `json:"size"`
}

// GetRunOutput reads durable output for a run. The query accepts cursor and limit.
// Each attachment in items[].artifacts may have a conversation_attachment_id for
// use with the conversation attachment methods. The file-library artifact_id is
// null for Session-only files or files forwarded from another Agent.
// See RunOutputArtifact for the individual attachment fields.
func (c *Client) GetRunOutput(ctx context.Context, agentID, sessionID, runID string, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, sessionPath(agentID, sessionID)+"/runs/"+pathSegment(runID)+"/output", query, nil)
}

// ListApprovals returns approvals from the legacy array view.
// The query accepts status and session_id.
func (c *Client) ListApprovals(ctx context.Context, agentID string, query url.Values) ([]Object, error) {
	return c.getObjects(ctx, agentPath(agentID)+"/approvals", query, "approvals")
}

// GetApproval reads either a pending or terminal approval.
func (c *Client) GetApproval(ctx context.Context, agentID, approvalID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/approvals/"+pathSegment(approvalID), nil, nil)
}

// ResolveApproval sends a decision, with an optional resolvedBy field.
func (c *Client) ResolveApproval(ctx context.Context, agentID, approvalID string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/approvals/"+pathSegment(approvalID)+"/resolve", nil, input)
}

// ListApprovalPage reads one approval page. The query accepts status,
// session_id, cursor, and limit (default 50).
func (c *Client) ListApprovalPage(ctx context.Context, agentID string, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/approvals", actionPageQuery(query), nil)
}

// ListCustomToolCalls returns application-executed calls from the legacy array
// view. The query accepts status (pending) and session_id.
func (c *Client) ListCustomToolCalls(ctx context.Context, agentID string, query url.Values) ([]Object, error) {
	return c.getObjects(ctx, agentPath(agentID)+"/custom_tool_calls", query, "custom_tool_calls")
}

// GetCustomToolCall reads either a pending or terminal application-executed call.
func (c *Client) GetCustomToolCall(ctx context.Context, agentID, callID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/custom_tool_calls/"+pathSegment(callID), nil, nil)
}

// ResolveCustomToolCall sends content blocks and optional is_error, end_turn,
// and resolved_by fields for an application-executed call.
func (c *Client) ResolveCustomToolCall(ctx context.Context, agentID, callID string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/custom_tool_calls/"+pathSegment(callID)+"/result", nil, input)
}

// ListCustomToolCallPage reads one call page. The query accepts status,
// session_id, cursor, and limit (default 50).
func (c *Client) ListCustomToolCallPage(ctx context.Context, agentID string, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/custom_tool_calls", actionPageQuery(query), nil)
}

func actionPageQuery(query url.Values) url.Values {
	if query.Has("limit") {
		return query
	}
	withLimit := url.Values{"limit": {"50"}}
	for key, values := range query {
		withLimit[key] = values
	}
	return withLimit
}

func webhooksPath(agentID string) string {
	return agentPath(agentID) + "/webhooks"
}

func webhookPath(agentID, webhookID string) string {
	return webhooksPath(agentID) + "/" + pathSegment(webhookID)
}

func webhookDeliveryPath(agentID, webhookID, deliveryID string) string {
	return webhookPath(agentID, webhookID) + "/deliveries/" + pathSegment(deliveryID)
}

// ListAgentWebhooks reads one endpoint page. The query accepts cursor and limit.
func (c *Client) ListAgentWebhooks(ctx context.Context, agentID string, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, webhooksPath(agentID), query, nil)
}

// CreateAgentWebhook registers an endpoint. The signing secret can be null on
// an idempotent replay. Save it securely when it is present.
func (c *Client) CreateAgentWebhook(ctx context.Context, agentID string, input Object, idempotencyKey string) (Object, error) {
	return c.webhookWrite(ctx, webhooksPath(agentID), input, idempotencyKey)
}

// GetAgentWebhook reads an endpoint.
func (c *Client) GetAgentWebhook(ctx context.Context, agentID, webhookID string) (Object, error) {
	return c.object(ctx, http.MethodGet, webhookPath(agentID, webhookID), nil, nil)
}

// UpdateAgentWebhook changes provided endpoint fields.
func (c *Client) UpdateAgentWebhook(ctx context.Context, agentID, webhookID string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, webhookPath(agentID, webhookID)+"/update", nil, input)
}

// DeleteAgentWebhook removes an endpoint.
func (c *Client) DeleteAgentWebhook(ctx context.Context, agentID, webhookID string) error {
	return c.json(ctx, http.MethodPost, webhookPath(agentID, webhookID)+"/delete", nil, Object{}, nil, nil)
}

// RotateAgentWebhookSecret creates a replacement signing secret. The body
// accepts revoke_previous_after in seconds (0 or 86400).
func (c *Client) RotateAgentWebhookSecret(ctx context.Context, agentID, webhookID string, input Object, idempotencyKey string) (Object, error) {
	return c.webhookWrite(ctx, webhookPath(agentID, webhookID)+"/rotate-secret", input, idempotencyKey)
}

// TestAgentWebhook enqueues a test delivery and returns its receipt.
func (c *Client) TestAgentWebhook(ctx context.Context, agentID, webhookID, idempotencyKey string) (Object, error) {
	return c.webhookWrite(ctx, webhookPath(agentID, webhookID)+"/test", Object{}, idempotencyKey)
}

// GetAgentWebhookEvent reads the persisted event by its public ID.
func (c *Client) GetAgentWebhookEvent(ctx context.Context, agentID, eventID string) (Object, error) {
	return c.object(ctx, http.MethodGet, webhooksPath(agentID)+"/events/"+pathSegment(eventID), nil, nil)
}

// ListAgentWebhookDeliveries reads one delivery page. Reuse the same filters
// with a cursor. Set receipt_id to the receipt returned by TestAgentWebhook.
func (c *Client) ListAgentWebhookDeliveries(ctx context.Context, agentID, webhookID string, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, webhookPath(agentID, webhookID)+"/deliveries", query, nil)
}

// GetAgentWebhookDelivery reads a delivery's outcome.
func (c *Client) GetAgentWebhookDelivery(ctx context.Context, agentID, webhookID, deliveryID string) (Object, error) {
	return c.object(ctx, http.MethodGet, webhookDeliveryPath(agentID, webhookID, deliveryID), nil, nil)
}

// RedeliverAgentWebhookDelivery enqueues one delivery again.
func (c *Client) RedeliverAgentWebhookDelivery(ctx context.Context, agentID, webhookID, deliveryID, idempotencyKey string) (Object, error) {
	return c.webhookWrite(ctx, webhookDeliveryPath(agentID, webhookID, deliveryID)+"/redeliver", Object{}, idempotencyKey)
}

// RedeliverAgentWebhookDeliveries queues a batch of deliveries matching input.
func (c *Client) RedeliverAgentWebhookDeliveries(ctx context.Context, agentID, webhookID string, input Object, idempotencyKey string) (Object, error) {
	return c.webhookWrite(ctx, webhookPath(agentID, webhookID)+"/deliveries/redeliver", input, idempotencyKey)
}

func (c *Client) webhookWrite(ctx context.Context, path string, input Object, idempotencyKey string) (Object, error) {
	headers := http.Header{}
	headers.Set("Idempotency-Key", idempotencyKey)
	result := Object{}
	if err := c.json(ctx, http.MethodPost, path, nil, input, headers, &result); err != nil {
		return nil, err
	}
	return result, nil
}
