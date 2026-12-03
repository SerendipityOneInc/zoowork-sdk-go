package zoowork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ChannelWaitOptions controls a guided setup wait. Timeout defaults to 10 minutes.
// OnPoll, if set, receives every poll result, including the terminal result.
type ChannelWaitOptions struct {
	Timeout time.Duration
	OnPoll  func(Object)
}

// ListChannels returns the Agent's visible chat platform bindings.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) ListChannels(ctx context.Context, agentID string) ([]Object, error) {
	return c.getObjects(ctx, agentPath(agentID)+"/channels", nil, "channels")
}

// AddChannel binds a chat platform using supplied configuration.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) AddChannel(ctx context.Context, agentID string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/channels", nil, objectOrEmpty(input))
}

// UpdateChannel changes the mutable fields of a chat platform binding.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) UpdateChannel(ctx context.Context, agentID, platform string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, channelPath(agentID, platform)+"/update", nil, objectOrEmpty(input))
}

// RemoveChannel unbinds a chat platform account. Nil uses the default account.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) RemoveChannel(ctx context.Context, agentID, platform string, account *string) error {
	selected := "default"
	if account != nil {
		selected = *account
	}
	return c.json(ctx, http.MethodPost, channelPath(agentID, platform)+"/remove", nil, Object{"account": selected}, nil, nil)
}

// StartChannelSetup starts guided registration for Feishu/Lark, WeCom or WeChat.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) StartChannelSetup(ctx context.Context, agentID, platform string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, channelPath(agentID, platform)+"/setup", nil, objectOrEmpty(input))
}

// PollChannelSetup reads one setup result.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) PollChannelSetup(ctx context.Context, agentID, platform, sessionID string) (Object, error) {
	return c.object(ctx, http.MethodGet, channelPath(agentID, platform)+"/poll", url.Values{"session_id": {sessionID}}, nil)
}

// CancelChannelSetup abandons the registration session.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) CancelChannelSetup(ctx context.Context, agentID, platform, sessionID string) error {
	return c.json(ctx, http.MethodPost, channelPath(agentID, platform)+"/setup/cancel",
		url.Values{"session_id": {sessionID}}, nil, nil, nil)
}

// WaitForChannelSetup polls until a terminal result. The server controls pacing when it supplies a poll interval.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) WaitForChannelSetup(ctx context.Context, agentID, platform, sessionID string, options ChannelWaitOptions) (Object, error) {
	timeout := options.Timeout
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errPollTimeout)
	defer cancel()
	for {
		if err := pollContextError(ctx, "Channel setup"); err != nil {
			return nil, err
		}
		result, err := c.PollChannelSetup(ctx, agentID, platform, sessionID)
		if ctx.Err() != nil {
			return nil, pollContextError(ctx, "Channel setup")
		}
		if err != nil {
			return nil, err
		}
		if options.OnPoll != nil {
			options.OnPoll(result)
		}
		status, _ := result["status"].(string)
		switch status {
		case "success", "expired", "denied", "error":
			return result, nil
		}
		waitPoll(ctx, channelPollInterval(result["poll_interval"], timeout))
	}
}

func channelPollInterval(raw any, timeout time.Duration) time.Duration {
	seconds := 5.0
	switch interval := raw.(type) {
	case json.Number:
		if value, err := interval.Float64(); err == nil {
			seconds = value
		}
	case float64:
		seconds = interval
	}
	if seconds >= timeout.Seconds() {
		return timeout
	}
	if seconds <= 0.25 {
		return 250 * time.Millisecond
	}
	return time.Duration(seconds * float64(time.Second))
}

func channelPath(agentID, platform string) string {
	return agentPath(agentID) + "/channels/" + pathSegment(platform)
}

// StartFeishuSetup is the Feishu-specific form of StartChannelSetup.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) StartFeishuSetup(ctx context.Context, agentID string, input Object) (Object, error) {
	return c.StartChannelSetup(ctx, agentID, "feishu", input)
}

// PollFeishuSetup is the Feishu-specific form of PollChannelSetup.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) PollFeishuSetup(ctx context.Context, agentID, sessionID string) (Object, error) {
	return c.PollChannelSetup(ctx, agentID, "feishu", sessionID)
}

// CancelFeishuSetup is the Feishu-specific form of CancelChannelSetup.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) CancelFeishuSetup(ctx context.Context, agentID, sessionID string) error {
	return c.CancelChannelSetup(ctx, agentID, "feishu", sessionID)
}

// WaitForFeishuSetup is the Feishu-specific form of WaitForChannelSetup.
//
// Deprecated: Messages on hosted chat channels do not pass through your backend.
// Connect the chat platform from your backend and create Sessions with
// CreateSession instead. See https://zoowork.ai/docs/en/build/sessions#chat-platforms.
func (c *Client) WaitForFeishuSetup(ctx context.Context, agentID, sessionID string, options ChannelWaitOptions) (Object, error) {
	return c.WaitForChannelSetup(ctx, agentID, "feishu", sessionID, options)
}

// GetSessionOptions controls transcript inclusion in a Session projection.
type GetSessionOptions struct {
	History bool
	Limit   *int
}

// SessionListOptions controls the cursor listing. Optional booleans distinguish false from omission.
type SessionListOptions struct {
	Cursor          *string
	Limit           *int
	ExcludeChannels []string
	IncludeSurfaces []string
	RuntimeModes    []string
	IncludeArchived *bool
	IncludeDeleted  *bool
}

// CreateSession creates a Session. Requests carrying any Vault binding field require explicit isolation and an idempotency key.
func (c *Client) CreateSession(ctx context.Context, agentID string, input Object, idempotencyKey string) (Object, error) {
	for _, name := range []string{"vault_ids", "credential_bindings", "external_user_ref", "vault_binding_options"} {
		if _, exists := input[name]; !exists {
			continue
		}
		isolation, _ := input["isolation"].(string)
		if isolation != "shared" && isolation != "session" {
			return nil, errors.New("zoowork: creating a Session with Vault fields requires isolation shared or session")
		}
		if strings.TrimSpace(idempotencyKey) == "" {
			return nil, errors.New("zoowork: creating a Session with Vault fields requires an idempotency key")
		}
		break
	}
	result, err := c.writeObject(ctx, http.MethodPost, sessionsPath(agentID), input, idempotencyKey)
	if err != nil {
		return nil, vaultSessionFailure(err)
	}
	return result, nil
}

// GetSession reads the Session projection, optionally with bounded history.
func (c *Client) GetSession(ctx context.Context, agentID, sessionID string, options GetSessionOptions) (Object, error) {
	query := make(url.Values)
	if options.History {
		query.Set("history", "true")
	}
	setInt(query, "limit", options.Limit)
	return c.object(ctx, http.MethodGet, sessionPath(agentID, sessionID), query, nil)
}

// ListSessions returns one legacy Session page in newest-first order.
func (c *Client) ListSessions(ctx context.Context, agentID string, page *int) ([]Object, error) {
	query := make(url.Values)
	setInt(query, "page", page)
	return c.getObjects(ctx, sessionsPath(agentID), query, "sessions")
}

// ListSessionPage reads one filtered Session cursor page. Reuse its opaque next_cursor with the same filters.
func (c *Client) ListSessionPage(ctx context.Context, agentID string, options SessionListOptions) (Object, error) {
	query := url.Values{"cursor": {"sls1:0"}}
	setString(query, "cursor", options.Cursor)
	setInt(query, "limit", options.Limit)
	for name, values := range map[string][]string{
		"exclude_channels": options.ExcludeChannels,
		"include_surfaces": options.IncludeSurfaces,
		"runtime_modes":    options.RuntimeModes,
	} {
		// An empty list is omitted. The server rejects empty surface and runtime filters, and an
		// empty channel filter would exclude Sessions without a channel. Pass []string{""} to send
		// an explicit empty channel value.
		if len(values) > 0 {
			query.Set(name, strings.Join(values, ","))
		}
	}
	if options.IncludeArchived != nil {
		query.Set("include_archived", strconv.FormatBool(*options.IncludeArchived))
	}
	if options.IncludeDeleted != nil {
		query.Set("include_deleted", strconv.FormatBool(*options.IncludeDeleted))
	}
	result, err := c.object(ctx, http.MethodGet, sessionsPath(agentID), query, nil)
	if err != nil {
		return nil, err
	}
	if result["sessions"] == nil {
		result["sessions"] = []Object{}
	}
	if _, exists := result["next_cursor"]; !exists {
		result["next_cursor"] = nil
	}
	if cursor := result["next_cursor"]; cursor != nil {
		if _, ok := cursor.(string); !ok {
			return nil, fmt.Errorf("zoowork: invalid Session page cursor type %T", cursor)
		}
	}
	if deleted, exists := result["includes_deleted"]; exists {
		if _, ok := deleted.(bool); !ok {
			return nil, fmt.Errorf("zoowork: invalid Session page includes_deleted type %T", deleted)
		}
	}
	return result, nil
}

// ArchiveSession archives a Session while retaining its history.
func (c *Client) ArchiveSession(ctx context.Context, agentID, sessionID string) (Object, error) {
	result, err := c.object(ctx, http.MethodPost, sessionPath(agentID, sessionID)+"/archive", nil, nil)
	if err == nil && result["archived"] == nil {
		result["archived"] = false
	}
	return result, err
}

// DeleteSession deletes a Session.
func (c *Client) DeleteSession(ctx context.Context, agentID, sessionID string) error {
	return c.json(ctx, http.MethodDelete, sessionPath(agentID, sessionID), nil, nil, nil, nil)
}
