package zoowork

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// SessionEventTypes contains the durable output event types recognized by this SDK.
var SessionEventTypes = []string{
	"run.started", "run.finished", "chat.delta", "chat.final", "chat.aborted", "chat.error",
	"agent.lifecycle", "agent.assistant", "agent.thinking", "agent.tool", "agent.item", "agent.plan",
	"agent.approval", "agent.custom_tool_use", "agent.command_output", "agent.patch", "agent.compaction",
	"agent.error", "attachment.created", "message.outbound",
}

// PublicInputEventTypes contains the input event types echoed back in the unified event history.
var PublicInputEventTypes = []string{
	"user.message", "user.interrupt", "user.tool_confirmation", "user.custom_tool_result", "system.message",
}

// SessionEvent is a durable event normalized across the list and stream wire shapes.
// Use Cursor, when present, to resume a stream. Seq orders events within the session.
type SessionEvent struct {
	Seq            int64
	EventType      string
	Payload        Object
	ID             string
	RunID          string
	Turn           *int64
	CreatedAt      string
	ProcessedAt    *string
	HasProcessedAt bool
	Cursor         string
}

// NormalizeEvent accepts the unified snake_case and legacy camelCase envelopes.
// An optional SSE ID supplies the cursor and, when available, a fallback sequence.
func NormalizeEvent(raw any, sseID ...string) SessionEvent {
	row := eventObject(raw)
	result := SessionEvent{
		Seq:       -1,
		EventType: eventString(row, "eventType", "event_type"),
		ID:        eventString(row, "id"),
		RunID:     eventString(row, "runId", "run_id"),
		CreatedAt: eventString(row, "createdAt", "created_at"),
		Payload:   eventObject(row["payload"]),
	}
	if result.Payload == nil {
		result.Payload = Object{}
	}
	if seq, ok := eventInt(row["seq"]); ok {
		result.Seq = seq
	}
	if turn, ok := eventInt(row["turn"]); ok {
		result.Turn = &turn
	}
	if processed, ok := row["processed_at"]; ok {
		result.HasProcessedAt = true
		result.ProcessedAt = eventStringPointer(processed)
	}
	if len(sseID) != 0 {
		id := sseID[0]
		sequence, err := strconv.ParseInt(id, 10, 64)
		if err != nil || strconv.FormatInt(sequence, 10) != id {
			result.Cursor = id
			sequence = -1
			if tail, ok := strings.CutPrefix(id, "pse1:"); ok {
				if value, err := strconv.ParseInt(tail, 10, 64); err == nil {
					sequence = value
				}
			}
		}
		if result.Seq < 0 && sequence >= 0 {
			result.Seq = sequence
		}
	}
	return result
}

func eventObject(value any) Object {
	switch row := value.(type) {
	case Object:
		return row
	case map[string]any:
		return Object(row)
	default:
		return nil
	}
}

func eventString(row Object, keys ...string) string {
	for _, key := range keys {
		if value, ok := row[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

func eventStringPointer(value any) *string {
	if text, ok := value.(string); ok {
		return &text
	}
	return nil
}

func eventBoolPointer(value any) *bool {
	if flag, ok := value.(bool); ok {
		return &flag
	}
	return nil
}

func eventInt(value any) (int64, bool) {
	switch number := value.(type) {
	case int:
		return int64(number), true
	case int64:
		return number, true
	case json.Number:
		integer, err := number.Int64()
		if err == nil {
			return integer, true
		}
		floating, err := number.Float64()
		if err == nil {
			return eventInt(floating)
		}
	case float64:
		const limit = 1 << 63
		if number >= -limit && number < limit && float64(int64(number)) == number {
			return int64(number), true
		}
	}
	return 0, false
}

// IsRunFinished is true when the event ends a run.
func IsRunFinished(event SessionEvent) bool {
	return event.EventType == "run.finished"
}

// RunOutcome returns the terminal status of a run, or an empty string.
func RunOutcome(event SessionEvent) string {
	if IsRunFinished(event) {
		switch status := eventString(event.Payload, "status"); status {
		case "succeeded", "failed", "aborted":
			return status
		}
	}
	return ""
}

// MessageText concatenates only the message's text blocks. It also accepts string content.
func MessageText(message any) string {
	content := eventObject(message)["content"]
	if text, ok := content.(string); ok {
		return text
	}
	var result strings.Builder
	appendBlock := func(value any) {
		block := eventObject(value)
		if eventString(block, "type") == "text" {
			result.WriteString(eventString(block, "text"))
		}
	}
	switch blocks := content.(type) {
	case []any:
		for _, block := range blocks {
			appendBlock(block)
		}
	case []Object:
		for _, block := range blocks {
			appendBlock(block)
		}
	}
	return result.String()
}

// AssistantText returns text from an assistant event, or an empty string.
func AssistantText(event SessionEvent) string {
	if event.EventType == "agent.assistant" {
		return MessageText(event.Payload["message"])
	}
	return ""
}

// ThinkingText returns text from a reasoning event, or an empty string.
func ThinkingText(event SessionEvent) string {
	if event.EventType == "agent.thinking" {
		return eventString(event.Payload, "text")
	}
	return ""
}

// ToolCall represents tool activity. A blocked call ends without an execution or later end event.
type ToolCall struct {
	Phase         string
	ToolName      string
	ToolCallID    string
	Args          Object
	IsError       *bool
	ResultPreview *string
}

// ExtractToolCall returns the activity carried by an agent.tool event.
func ExtractToolCall(event SessionEvent) *ToolCall {
	if event.EventType != "agent.tool" {
		return nil
	}
	p := event.Payload
	phase := eventString(p, "phase")
	if phase != "end" && phase != "blocked" {
		phase = "start"
	}
	return &ToolCall{
		Phase: phase, ToolName: eventString(p, "toolName"), ToolCallID: eventString(p, "toolCallId"),
		Args: eventObject(p["args"]), IsError: eventBoolPointer(p["isError"]),
		ResultPreview: eventStringPointer(p["resultPreview"]),
	}
}

// CustomToolUse represents application-executed tool activity.
type CustomToolUse struct {
	Phase             string
	CallID            string
	ToolCallID        *string
	Name              *string
	Input             Object
	TimeoutAt         *string
	Outcome           string
	IsError           *bool
	EndTurn           *bool
	ResolvedBy        *string
	ResolutionChannel *string
}

// ExtractCustomToolUse returns the activity carried by an agent.custom_tool_use event.
func ExtractCustomToolUse(event SessionEvent) *CustomToolUse {
	if event.EventType != "agent.custom_tool_use" {
		return nil
	}
	p := event.Payload
	phase := "requested"
	if eventString(p, "phase") == "resolved" {
		phase = "resolved"
	}
	outcome := eventString(p, "outcome")
	switch outcome {
	case "completed", "timeout", "cancelled":
	default:
		outcome = ""
	}
	return &CustomToolUse{
		Phase: phase, CallID: eventString(p, "callId"), ToolCallID: eventStringPointer(p["toolCallId"]),
		Name: eventStringPointer(p["name"]), Input: eventObject(p["input"]), TimeoutAt: eventStringPointer(p["timeoutAt"]),
		Outcome: outcome, IsError: eventBoolPointer(p["isError"]), EndTurn: eventBoolPointer(p["endTurn"]),
		ResolvedBy:        eventStringPointer(p["resolvedBy"]),
		ResolutionChannel: eventStringPointer(p["resolutionChannel"]),
	}
}

// ListEventsOptions selects a page of the event history. After selects the deprecated
// engine-only lane. Cursor selects a position in the unified history.
type ListEventsOptions struct {
	Cursor *string
	After  *int64
	Types  []string
	Limit  *int
}

// ListAllEventsOptions selects the starting position, event types, and per-request limit.
type ListAllEventsOptions struct {
	Cursor   *string
	After    *int64
	Types    []string
	PageSize *int
}

// StreamEventsOptions selects a resume position. Prefer a streamed event's Cursor.
type StreamEventsOptions struct {
	Cursor *string
	After  *int64
}

// SessionEventPage is one page of normalized events. Legacy responses can omit pagination fields.
type SessionEventPage struct {
	Events     []SessionEvent
	HasMore    *bool
	NextCursor *string
}

// PostEvents sends a batch of inputs and returns each event's receipt.
// A receipt with accepted=false does not mean the HTTP request failed.
func (c *Client) PostEvents(ctx context.Context, agentID, sessionID string, events []Object) ([]Object, error) {
	if events == nil {
		events = []Object{}
	}
	result := struct {
		Events []Object `json:"events"`
	}{}
	err := c.json(ctx, http.MethodPost, sessionPath(agentID, sessionID)+"/events", nil, Object{"events": events}, nil, &result)
	if result.Events == nil && err == nil {
		result.Events = []Object{}
	}
	return result.Events, err
}

// ListEvents returns one page without the pagination fields.
func (c *Client) ListEvents(ctx context.Context, agentID, sessionID string, options ListEventsOptions) ([]SessionEvent, error) {
	page, err := c.ListEventsPage(ctx, agentID, sessionID, options)
	return page.Events, err
}

// ListEventsPage returns one page. Resume listing from NextCursor.
func (c *Client) ListEventsPage(ctx context.Context, agentID, sessionID string, options ListEventsOptions) (SessionEventPage, error) {
	query := url.Values{}
	if options.Cursor != nil {
		query.Set("cursor", *options.Cursor)
	}
	if options.After != nil {
		query.Set("after", strconv.FormatInt(*options.After, 10))
	}
	if len(options.Types) != 0 {
		query.Set("types", strings.Join(options.Types, ","))
	}
	if options.Limit != nil {
		query.Set("limit", strconv.Itoa(*options.Limit))
	}
	var wire struct {
		Events     []any   `json:"events"`
		HasMore    *bool   `json:"has_more"`
		NextCursor *string `json:"next_cursor"`
	}
	if err := c.json(ctx, http.MethodGet, sessionPath(agentID, sessionID)+"/events", query, nil, nil, &wire); err != nil {
		return SessionEventPage{}, err
	}
	page := SessionEventPage{
		Events: make([]SessionEvent, len(wire.Events)), HasMore: wire.HasMore, NextCursor: wire.NextCursor,
	}
	for i, event := range wire.Events {
		page.Events[i] = NormalizeEvent(event)
	}
	return page, nil
}

// ListAllEvents follows cursor pages. A server without cursor pagination can use
// the legacy after lane when the request did not start from a cursor.
func (c *Client) ListAllEvents(ctx context.Context, agentID, sessionID string, options ListAllEventsOptions) ([]SessionEvent, error) {
	if options.Cursor != nil && options.After != nil {
		return nil, errors.New("zoowork: list all events accepts either cursor or after")
	}
	pageSize := 500
	if options.PageSize != nil {
		pageSize = min(max(*options.PageSize, 1), 500)
	}
	out := []SessionEvent{}
	pageOptions := ListEventsOptions{Cursor: options.Cursor, Types: options.Types, Limit: &pageSize}
	if options.After == nil {
		seen := make(map[string]bool)
		if options.Cursor != nil {
			seen[*options.Cursor] = true
		}
		for {
			page, err := c.ListEventsPage(ctx, agentID, sessionID, pageOptions)
			if err != nil {
				return nil, err
			}
			if page.HasMore != nil && page.NextCursor != nil && seen[*page.NextCursor] {
				return out, nil
			}
			out = append(out, page.Events...)
			if page.HasMore == nil {
				if pageOptions.Cursor != nil || len(page.Events) < pageSize {
					return out, nil
				}
				break
			}
			if !*page.HasMore || page.NextCursor == nil || *page.NextCursor == "" || len(page.Events) == 0 {
				return out, nil
			}
			seen[*page.NextCursor] = true
			pageOptions.Cursor = page.NextCursor
		}
	}
	sequence := int64(0)
	if options.After != nil {
		sequence = *options.After
	} else {
		for _, event := range out {
			sequence = max(sequence, event.Seq)
		}
	}
	pageOptions.Cursor = nil
	pageOptions.After = &sequence
	for {
		page, err := c.ListEventsPage(ctx, agentID, sessionID, pageOptions)
		if err != nil {
			return nil, err
		}
		highest := sequence
		for _, event := range page.Events {
			if sequence <= 0 || event.Seq > sequence {
				out = append(out, event)
				highest = max(highest, event.Seq)
			}
		}
		if len(page.Events) < pageSize || highest <= sequence {
			return out, nil
		}
		sequence = highest
	}
}

// StreamEvents opens a session stream and yields normalized durable events. Breaking
// the iteration closes the HTTP body. Opening and reading failures are yielded once.
func (c *Client) StreamEvents(ctx context.Context, agentID, sessionID string, options StreamEventsOptions) iter.Seq2[SessionEvent, error] {
	return func(yield func(SessionEvent, error) bool) {
		query := url.Values{}
		var lastSeq int64
		if options.After != nil {
			lastSeq = *options.After
		}
		if options.Cursor != nil {
			query.Set("cursor", *options.Cursor)
		} else if lastSeq > 0 {
			query.Set("after", strconv.FormatInt(lastSeq, 10))
		}
		headers := http.Header{"Accept": {"text/event-stream"}}
		response, err := c.request(ctx, http.MethodGet, sessionPath(agentID, sessionID)+"/events/stream", query, nil, headers)
		if err != nil {
			if ctx.Err() == nil {
				yield(SessionEvent{}, err)
			}
			return
		}
		defer response.Body.Close()
		for message, err := range ParseSSE(response.Body) {
			if err != nil {
				if ctx.Err() == nil {
					yield(SessionEvent{}, err)
				}
				return
			}
			if message.Event == "event_delta" || eventObject(message.Data) == nil {
				continue
			}
			var eventID []string
			if message.ID != nil {
				eventID = []string{*message.ID}
			}
			event := NormalizeEvent(message.Data, eventID...)
			if event.Seq >= 0 && event.Seq <= lastSeq {
				continue
			}
			lastSeq = max(lastSeq, event.Seq)
			if !yield(event, nil) {
				return
			}
		}
	}
}
