package zoowork

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

const mcpServersPath = "/mcp/servers"

// RegisteredMCPReference references a project MCP registration in an Agent's
// resource.mcp array. It encodes with type "registered". Exposure is "direct"
// or "deferred", and Permission is "always_ask" or "always_allow".
type RegisteredMCPReference struct {
	ServerID   string                               `json:"server_id"`
	Exposure   string                               `json:"exposure,omitempty"`
	Permission string                               `json:"permission,omitempty"`
	Tools      map[string]MCPToolPermissionOverride `json:"tools,omitzero"`
}

// MCPToolPermissionOverride sets permission and optional confirmation for one
// tool by exact upstream name. Permission is "always_ask" or "always_allow".
// The registration's confirmation takes precedence.
type MCPToolPermissionOverride struct {
	Permission          string `json:"permission"`
	RequireConfirmation *bool  `json:"requireConfirmation,omitempty"`
}

// MarshalJSON adds the registered MCP discriminator.
func (r RegisteredMCPReference) MarshalJSON() ([]byte, error) {
	type reference RegisteredMCPReference
	return json.Marshal(struct {
		Type string `json:"type"`
		reference
	}{Type: "registered", reference: reference(r)})
}

// MCPRegistrationUpstream identifies the public HTTPS MCP endpoint.
type MCPRegistrationUpstream struct {
	URL string `json:"url"`
}

// MCPRegistrationToolInput declares access as "read" or "write".
// Write tools require an explicit Confirmation value. Read tools default to false.
type MCPRegistrationToolInput struct {
	Name         string `json:"name"`
	Access       string `json:"access"`
	Confirmation *bool  `json:"confirmation,omitempty"`
}

// MCPRegistrationCreate describes a draft project MCP server.
type MCPRegistrationCreate struct {
	DisplayName string                     `json:"display_name"`
	Description *string                    `json:"description,omitempty"`
	Upstream    MCPRegistrationUpstream    `json:"upstream"`
	Tools       []MCPRegistrationToolInput `json:"tools"`
	Reason      *string                    `json:"reason,omitempty"`
}

// MCPRegistrationUpdate changes at least one supplied mutable field at Revision.
// A nil field is omitted. An empty description or tool slice is sent as supplied.
type MCPRegistrationUpdate struct {
	Revision    int                        `json:"revision"`
	Reason      *string                    `json:"reason,omitempty"`
	DisplayName *string                    `json:"display_name,omitempty"`
	Description *string                    `json:"description,omitempty"`
	Upstream    *MCPRegistrationUpstream   `json:"upstream,omitempty"`
	Tools       []MCPRegistrationToolInput `json:"tools,omitzero"`
}

// MCPRegistrationAction selects the current revision and an optional audit reason.
type MCPRegistrationAction struct {
	Revision int     `json:"revision"`
	Reason   *string `json:"reason,omitempty"`
}

// MCPRegistrationListOptions filters by status ("draft", "active", "disabled"
// or "retired") and pages through results.
// Reuse the same filters when passing a cursor from the previous page.
type MCPRegistrationListOptions struct {
	Cursor *string
	Limit  *int
	Status *string
}

// MCPRegistrationPageOptions pages through a registration's audit events.
type MCPRegistrationPageOptions struct {
	Cursor *string
	Limit  *int
}

// CreateMCPServer creates a draft registration in the key's project.
// Pass an empty idempotency key to omit the header. This applies to all MCP writes.
func (c *Client) CreateMCPServer(ctx context.Context, input MCPRegistrationCreate, idempotencyKey string) (Object, error) {
	return c.writeMCPRegistration(ctx, http.MethodPost, mcpServersPath, nil, input, idempotencyKey)
}

// ListMCPServers returns a registration page with items and a nullable next_cursor.
func (c *Client) ListMCPServers(ctx context.Context, options MCPRegistrationListOptions) (Object, error) {
	query := make(url.Values)
	setString(query, "cursor", options.Cursor)
	setInt(query, "limit", options.Limit)
	setString(query, "status", options.Status)
	return c.object(ctx, http.MethodGet, mcpServersPath, query, nil)
}

// GetMCPServer returns the current registration, including revision and enablement status.
func (c *Client) GetMCPServer(ctx context.Context, serverID string) (Object, error) {
	return c.object(ctx, http.MethodGet, mcpServerPath(serverID), nil, nil)
}

// UpdateMCPServer edits a registration. Changing an active server's upstream
// or tools returns it to draft.
func (c *Client) UpdateMCPServer(ctx context.Context, serverID string, input MCPRegistrationUpdate, idempotencyKey string) (Object, error) {
	if input.DisplayName == nil && input.Description == nil && input.Upstream == nil && input.Tools == nil {
		return nil, errors.New("zoowork: MCP registration update requires at least one mutable field")
	}
	return c.writeMCPRegistration(ctx, http.MethodPatch, mcpServerPath(serverID), nil, input, idempotencyKey)
}

// RefreshMCPServerTools probes upstream tools and returns revision, added and removed.
func (c *Client) RefreshMCPServerTools(ctx context.Context, serverID string, input MCPRegistrationAction, idempotencyKey string) (Object, error) {
	return c.writeMCPRegistration(ctx, http.MethodPost, mcpServerPath(serverID)+":refresh_tools", nil, input, idempotencyKey)
}

// EnableMCPServer queues enablement and returns the accepted registration.
// Poll GetMCPServer for active status or last_error after enable_pending clears.
func (c *Client) EnableMCPServer(ctx context.Context, serverID string, input MCPRegistrationAction, idempotencyKey string) (Object, error) {
	return c.writeMCPRegistration(ctx, http.MethodPost, mcpServerPath(serverID)+":enable", nil, input, idempotencyKey)
}

// DisableMCPServer disables a registration and returns its updated record.
func (c *Client) DisableMCPServer(ctx context.Context, serverID string, input MCPRegistrationAction, idempotencyKey string) (Object, error) {
	return c.writeMCPRegistration(ctx, http.MethodPost, mcpServerPath(serverID)+":disable", nil, input, idempotencyKey)
}

// RetireMCPServer retires a registration while retaining its ID and audit history.
func (c *Client) RetireMCPServer(ctx context.Context, serverID string, input MCPRegistrationAction, idempotencyKey string) (Object, error) {
	query := url.Values{"revision": {strconv.Itoa(input.Revision)}}
	setString(query, "reason", input.Reason)
	return c.writeMCPRegistration(ctx, http.MethodDelete, mcpServerPath(serverID), query, nil, idempotencyKey)
}

// ListMCPServerAuditEvents returns an audit page with items and a nullable next_cursor.
func (c *Client) ListMCPServerAuditEvents(ctx context.Context, serverID string, options MCPRegistrationPageOptions) (Object, error) {
	query := make(url.Values)
	setString(query, "cursor", options.Cursor)
	setInt(query, "limit", options.Limit)
	return c.object(ctx, http.MethodGet, mcpServerPath(serverID)+"/audit_events", query, nil)
}

// GetMCPUsage reports calls, errors and latency for the project's registered MCP
// servers. Query keys use the API's snake_case names: start_date and end_date
// (UTC, YYYY-MM-DD, inclusive, at most 90 days, by default the last 30),
// server_id, agent_id, and group_by ("day", "server", "tool" or "agent").
// The result is for monitoring, not billing or reconciliation. A deployment
// without usage data returns HTTP 501 usage_not_supported.
func (c *Client) GetMCPUsage(ctx context.Context, query url.Values) (Object, error) {
	return c.object(ctx, http.MethodGet, "/mcp/usage", query, nil)
}

func mcpServerPath(serverID string) string {
	return mcpServersPath + "/" + pathSegment(serverID)
}

func (c *Client) writeMCPRegistration(ctx context.Context, method, path string, query url.Values, body any, key string) (Object, error) {
	headers := make(http.Header)
	if key != "" {
		headers.Set("Idempotency-Key", key)
	}
	result := Object{}
	err := c.json(ctx, method, path, query, body, headers, &result)
	return result, err
}
