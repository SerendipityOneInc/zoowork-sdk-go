package zoowork

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

const installTokenHeader = "X-Agent-Install-Token"

// InstalledAgentQuery filters and pages through installed shared Agents.
// Reuse the same filters when passing a cursor from the previous page.
type InstalledAgentQuery struct {
	UpdateAvailable *bool
	Cursor          *string
	Limit           *int
}

// UpdateInstalledAgentInput identifies the source revision to apply and the
// expected local revision. To confirm a rebuild, pass ConfirmRebuild and the
// config version returned by the previous update attempt.
type UpdateInstalledAgentInput struct {
	TargetSourceRevisionID  string
	ExpectedLocalRevisionID string
	ConfirmRebuild          bool
	ExpectedConfigVersion   *int
}

// CreateShareLink creates an installation link for an Agent's shared revision.
// The response includes the token only on initial creation.
func (c *Client) CreateShareLink(ctx context.Context, agentID, idempotencyKey string) (Object, error) {
	return c.buildWrite(ctx, agentPath(agentID)+"/share-links", nil, idempotencyKey, nil)
}

// ListShareLinks lists an Agent's share links without exposing their tokens.
func (c *Client) ListShareLinks(ctx context.Context, agentID string) ([]Object, error) {
	links := []Object{}
	err := c.json(ctx, http.MethodGet, agentPath(agentID)+"/share-links", nil, nil, nil, &links)
	return links, err
}

// RevokeShareLink revokes an Agent's share link.
func (c *Client) RevokeShareLink(ctx context.Context, agentID, shareID string) error {
	return c.json(ctx, http.MethodPost, agentPath(agentID)+"/share-links/"+pathSegment(shareID)+"/revoke", nil, nil, nil, nil)
}

// PreviewInstall reads an install link without installing the Agent.
func (c *Client) PreviewInstall(ctx context.Context, token string) (Object, error) {
	headers := make(http.Header)
	headers.Set(installTokenHeader, token)
	result := Object{}
	err := c.json(ctx, http.MethodGet, "/agent-installs/preview", nil, nil, headers, &result)
	return result, err
}

// InstallSharedAgent installs a copy of the shared Agent at the source
// revision returned by PreviewInstall.
func (c *Client) InstallSharedAgent(ctx context.Context, token, expectedSourceRevisionID, idempotencyKey string) (Object, error) {
	headers := make(http.Header)
	headers.Set(installTokenHeader, token)
	body := Object{"expected_source_revision_id": expectedSourceRevisionID}
	return c.buildWrite(ctx, "/agent-installs", body, idempotencyKey, headers)
}

// ListInstalledAgents reads one page of installed shared Agents.
func (c *Client) ListInstalledAgents(ctx context.Context, filter InstalledAgentQuery) (Object, error) {
	query := make(url.Values)
	if filter.UpdateAvailable != nil {
		query.Set("update_available", strconv.FormatBool(*filter.UpdateAvailable))
	}
	setString(query, "cursor", filter.Cursor)
	setInt(query, "limit", filter.Limit)
	return c.object(ctx, http.MethodGet, "/agent-installs", query, nil)
}

// UpdateInstalledAgent applies a source revision to the local copy. The
// expected local revision prevents overwriting an intervening change.
func (c *Client) UpdateInstalledAgent(ctx context.Context, agentID string, input UpdateInstalledAgentInput, idempotencyKey string) (Object, error) {
	body := Object{
		"target_source_revision_id":  input.TargetSourceRevisionID,
		"expected_local_revision_id": input.ExpectedLocalRevisionID,
	}
	if input.ConfirmRebuild {
		body["confirm_rebuild"] = true
		if input.ExpectedConfigVersion != nil {
			body["expected_config_version"] = *input.ExpectedConfigVersion
		}
	}
	return c.buildWrite(ctx, agentPath(agentID)+"/build/update", body, idempotencyKey, nil)
}

// GetUpdateStatus reads the state of an installed Agent's update.
func (c *Client) GetUpdateStatus(ctx context.Context, agentID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/build/update-status", nil, nil)
}

// ListRevisions lists a Build Agent's saved revisions.
func (c *Client) ListRevisions(ctx context.Context, agentID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/revisions", nil, nil)
}

// GetRevisionDiff reads the unified diff between a saved revision and its parent.
func (c *Client) GetRevisionDiff(ctx context.Context, agentID, revisionID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/revisions/"+pathSegment(revisionID)+"/diff", nil, nil)
}
