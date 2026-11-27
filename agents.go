package zoowork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// AgentListOptions filters the visible Agents by exact label values. Page is 1-based.
type AgentListOptions struct {
	Page   *int
	Labels map[string]string
}

// AgentPage is one server page. NextPage is nil when the last page has been read.
type AgentPage struct {
	Data     []Object
	Page     int
	PageSize int
	Total    int
	NextPage *int
	next     func(context.Context) (AgentPage, error)
}

// HasNextPage reports whether the server supplied enough metadata to continue.
func (p AgentPage) HasNextPage() bool {
	return p.next != nil
}

// GetNextPage continues with the same filters.
func (p AgentPage) GetNextPage(ctx context.Context) (AgentPage, error) {
	if !p.HasNextPage() {
		return AgentPage{}, errors.New("zoowork: no next Agent page")
	}
	return p.next(ctx)
}

// IterPages visits this page and its successors, stopping on the first error.
func (p AgentPage) IterPages(ctx context.Context) iter.Seq2[AgentPage, error] {
	return func(yield func(AgentPage, error) bool) {
		page := p
		for {
			if !yield(page, nil) || !page.HasNextPage() {
				return
			}
			next, err := page.GetNextPage(ctx)
			if err != nil {
				yield(AgentPage{}, err)
				return
			}
			page = next
		}
	}
}

// IterAgents visits the Agent rows from this page and its successors.
func (p AgentPage) IterAgents(ctx context.Context) iter.Seq2[Object, error] {
	return agentRows(p.IterPages(ctx))
}

// WaitOptions controls the readiness timeout and poll interval. Zero uses 30 s and 500 ms.
type WaitOptions struct {
	Timeout  time.Duration
	Interval time.Duration
}

// AgentSkillOptions controls an attached Skill. Nil Enabled means true. Nil VersionPin follows the latest version.
type AgentSkillOptions struct {
	Enabled    *bool
	VersionPin *int
}

// ListModels returns model catalog rows, preserving fields added by the service.
func (c *Client) ListModels(ctx context.Context) ([]Object, error) {
	var raw json.RawMessage
	if err := c.json(ctx, http.MethodGet, "/models", nil, nil, nil, &raw); err != nil {
		return nil, err
	}
	if len(raw) > 0 && raw[0] == '[' {
		return decodeObjectList(raw)
	}
	var envelope map[string]json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, err
		}
	}
	return decodeObjectList(envelope["models"])
}

// CreateAgent creates an Agent. Input contains resource and, for trusted callers, optional ownership.
// The client strips warm and sets onboarding to false.
func (c *Client) CreateAgent(ctx context.Context, input Object, idempotencyKey string) (Object, error) {
	raw := input["resource"]
	resource, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var clean map[string]json.RawMessage
	if err := json.Unmarshal(resource, &clean); err != nil {
		return nil, fmt.Errorf("zoowork: invalid Agent resource: %w", err)
	}
	if clean == nil {
		clean = make(map[string]json.RawMessage)
	}
	delete(clean, "warm")
	clean["onboarding"] = json.RawMessage("false")
	body := Object{"resource": clean}
	if ownership, exists := input["ownership"]; exists && ownership != nil {
		body["ownership"] = ownership
	}
	return c.writeObject(ctx, http.MethodPost, "/agents", body, idempotencyKey)
}

// ListAgents reads one validated page. Page navigation retains an independent copy of the label filters.
func (c *Client) ListAgents(ctx context.Context, options AgentListOptions) (AgentPage, error) {
	labels := maps.Clone(options.Labels)
	var fetch func(context.Context, *int) (AgentPage, error)
	fetch = func(ctx context.Context, number *int) (AgentPage, error) {
		expectedPage := 1
		if number != nil {
			expectedPage = *number
			if expectedPage < 1 {
				return AgentPage{}, errors.New("zoowork: Agent list page must be a positive integer")
			}
		}
		query := make(url.Values, len(labels)+1)
		setInt(query, "page", number)
		for key, value := range labels {
			query.Set("label."+key, value)
		}
		var result struct {
			Agents   []Object `json:"agents"`
			Page     int      `json:"page"`
			PageSize int      `json:"page_size"`
			Total    *int     `json:"total"`
		}
		if err := c.json(ctx, http.MethodGet, "/agents", query, nil, nil, &result); err != nil {
			return AgentPage{}, err
		}
		if result.Agents == nil || result.Page != expectedPage || result.PageSize < 1 || result.Total == nil || *result.Total < 0 {
			return AgentPage{}, errors.New("zoowork: invalid Agent list pagination for the requested page")
		}
		page := AgentPage{Data: result.Agents, Page: result.Page, PageSize: result.PageSize, Total: *result.Total}
		// Compute the final page without precision loss or overflowing total + page size.
		pages := page.Total / page.PageSize
		if page.Total%page.PageSize != 0 {
			pages++
		}
		if page.Page < pages {
			next := page.Page + 1
			page.NextPage = new(next)
			page.next = func(ctx context.Context) (AgentPage, error) { return fetch(ctx, &next) }
		}
		return page, nil
	}
	return fetch(ctx, options.Page)
}

// IterAgentPages lazily reads Agent pages and stops when its consumer stops.
func (c *Client) IterAgentPages(ctx context.Context, options AgentListOptions) iter.Seq2[AgentPage, error] {
	options.Labels = maps.Clone(options.Labels)
	if options.Page != nil {
		page := *options.Page
		options.Page = &page
	}
	return func(yield func(AgentPage, error) bool) {
		first, err := c.ListAgents(ctx, options)
		if err != nil {
			yield(AgentPage{}, err)
			return
		}
		first.IterPages(ctx)(yield)
	}
}

// IterAgents lazily visits visible Agents across all pages.
func (c *Client) IterAgents(ctx context.Context, options AgentListOptions) iter.Seq2[Object, error] {
	return agentRows(c.IterAgentPages(ctx, options))
}

func agentRows(pages iter.Seq2[AgentPage, error]) iter.Seq2[Object, error] {
	return func(yield func(Object, error) bool) {
		for page, err := range pages {
			if err != nil {
				yield(nil, err)
				return
			}
			for _, agent := range page.Data {
				if !yield(agent, nil) {
					return
				}
			}
		}
	}
}

// GetAgent returns the Agent's current projection.
func (c *Client) GetAgent(ctx context.Context, agentID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID), nil, nil)
}

// UpdateAgent updates declared sections. Use expected_config_version for an atomic precondition.
func (c *Client) UpdateAgent(ctx context.Context, agentID string, sections Object) (Object, error) {
	return c.object(ctx, http.MethodPut, agentPath(agentID), nil, objectOrEmpty(sections))
}

// DeleteAgent deletes an Agent. The service returns 404 when it no longer resolves.
func (c *Client) DeleteAgent(ctx context.Context, agentID string) error {
	return c.json(ctx, http.MethodDelete, agentPath(agentID), nil, nil, nil, nil)
}

// StartAgent changes the Agent's desired state to running.
func (c *Client) StartAgent(ctx context.Context, agentID string) (Object, error) {
	return c.agentStateAction(ctx, agentID, "/start")
}

// StopAgent changes the Agent's desired state to stopped.
func (c *Client) StopAgent(ctx context.Context, agentID string) (Object, error) {
	return c.agentStateAction(ctx, agentID, "/stop")
}

func (c *Client) agentStateAction(ctx context.Context, agentID, action string) (Object, error) {
	result, err := c.object(ctx, http.MethodPost, agentPath(agentID)+action, nil, nil)
	if err == nil && result["warnings"] == nil {
		result["warnings"] = []string{}
	}
	return result, err
}

// WaitUntilRunning polls the Agent's status.desired_state. The timeout bounds in-flight requests.
func (c *Client) WaitUntilRunning(ctx context.Context, agentID string, options WaitOptions) (Object, error) {
	timeout, interval := options.Timeout, options.Interval
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	if interval == 0 {
		interval = 500 * time.Millisecond
	}
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errPollTimeout)
	defer cancel()
	for {
		if err := pollContextError(ctx, "Agent readiness"); err != nil {
			return nil, err
		}
		agent, err := c.GetAgent(ctx, agentID)
		if ctx.Err() != nil {
			return nil, pollContextError(ctx, "Agent readiness")
		}
		if err != nil {
			return nil, err
		}
		state, _ := nestedObject(agent["status"])["desired_state"].(string)
		if state == "running" {
			return agent, nil
		}
		waitPoll(ctx, interval)
	}
}

// ListAgentSkills returns the Agent's resolved Skill bindings.
func (c *Client) ListAgentSkills(ctx context.Context, agentID string, verbose bool) ([]Object, error) {
	query := make(url.Values)
	if verbose {
		query.Set("verbose", "true")
	}
	return c.getObjects(ctx, agentPath(agentID)+"/skills", query, "skills")
}

// PutAgentSkill attaches a Skill or updates a binding's enabled state and version pin.
func (c *Client) PutAgentSkill(ctx context.Context, agentID, skillID string, options AgentSkillOptions) (Object, error) {
	enabled := options.Enabled == nil || *options.Enabled
	return c.object(ctx, http.MethodPut, agentPath(agentID)+"/skills/"+pathSegment(skillID), nil, Object{
		"enabled": enabled, "version_pin": options.VersionPin,
	})
}

// DeleteAgentSkill removes an Agent's Skill binding.
func (c *Client) DeleteAgentSkill(ctx context.Context, agentID, skillID string) error {
	return c.json(ctx, http.MethodDelete, agentPath(agentID)+"/skills/"+pathSegment(skillID), nil, nil, nil, nil)
}

var errPollTimeout = errors.New("zoowork poll budget exhausted")

func pollContextError(ctx context.Context, operation string) error {
	if ctx.Err() == nil {
		return nil
	}
	if errors.Is(context.Cause(ctx), errPollTimeout) {
		return &Error{Status: http.StatusRequestTimeout, Type: "timeout", Message: operation + " timed out"}
	}
	return &Error{Type: "aborted", Message: operation + " aborted"}
}

func waitPoll(ctx context.Context, interval time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func nestedObject(value any) Object {
	switch result := value.(type) {
	case Object:
		return result
	case map[string]any:
		return Object(result)
	default:
		return nil
	}
}

func objectOrEmpty(input Object) Object {
	if input == nil {
		return Object{}
	}
	return input
}

func setInt(values url.Values, name string, value *int) {
	if value != nil {
		values.Set(name, strconv.Itoa(*value))
	}
}

func setString(values url.Values, name string, value *string) {
	if value != nil {
		values.Set(name, *value)
	}
}

func getInt(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, true
	case json.Number:
		integer, err := strconv.Atoi(string(number))
		return integer, err == nil
	case float64:
		integer := int(number)
		return integer, float64(integer) == number
	default:
		return 0, false
	}
}

func (c *Client) getObjects(ctx context.Context, path string, query url.Values, field string) ([]Object, error) {
	var result map[string]json.RawMessage
	if err := c.json(ctx, http.MethodGet, path, query, nil, nil, &result); err != nil {
		return nil, err
	}
	return decodeObjectList(result[field])
}

func decodeObjectList(raw json.RawMessage) ([]Object, error) {
	result := []Object{}
	if len(raw) == 0 {
		return result, nil
	}
	if err := decodeJSON(raw, &result); err != nil {
		return nil, err
	}
	if result == nil {
		return []Object{}, nil
	}
	return result, nil
}

func (c *Client) writeObject(ctx context.Context, method, path string, input Object, key string) (Object, error) {
	headers := make(http.Header)
	if key != "" {
		headers.Set("Idempotency-Key", key)
	}
	result := Object{}
	err := c.json(ctx, method, path, nil, objectOrEmpty(input), headers, &result)
	return result, err
}
