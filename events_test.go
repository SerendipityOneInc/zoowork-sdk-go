package zoowork

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestEventHelpers(t *testing.T) {
	event := NormalizeEvent(Object{
		"event_type": "agent.assistant", "run_id": "run_x", "processed_at": nil,
		"payload": Object{"message": Object{"content": []any{
			Object{"type": "text", "text": "Hello "}, Object{"type": "toolCall"}, Object{"type": "text", "text": "world"},
		}}},
	}, "pse1:19")
	if event.Seq != 19 || event.Cursor != "pse1:19" || event.RunID != "run_x" || !event.HasProcessedAt || event.ProcessedAt != nil || AssistantText(event) != "Hello world" {
		t.Fatalf("normalized assistant event = %#v", event)
	}
	event = NormalizeEvent(Object{"eventType": "run.finished", "payload": Object{"status": "succeeded"}}, "20")
	if event.Seq != 20 || event.Cursor != "" || !IsRunFinished(event) || RunOutcome(event) != "succeeded" {
		t.Fatalf("normalized legacy event = %#v", event)
	}
	event = NormalizeEvent(Object{"eventType": "agent.tool", "payload": Object{"phase": "blocked", "toolCallId": "call_1", "isError": false}}, "opaque+cursor")
	call := ExtractToolCall(event)
	if event.Seq != -1 || event.Cursor != "opaque+cursor" || call == nil || call.ToolCallID != "call_1" || call.Phase != "blocked" || call.IsError == nil || *call.IsError {
		t.Fatalf("normalized tool event = %#v, tool call = %#v", event, call)
	}
	event = NormalizeEvent(Object{"event_type": "agent.custom_tool_use", "payload": Object{"phase": "resolved", "callId": "call_1", "outcome": "timeout"}})
	tool := ExtractCustomToolUse(event)
	if tool == nil || tool.CallID != "call_1" || tool.Outcome != "timeout" || tool.Phase != "resolved" {
		t.Fatalf("custom tool use = %#v", tool)
	}
}

func TestParseSSEPreservesMultilineAndFinalEvent(t *testing.T) {
	raw := "\ufeffid: pse1:7\r\nid: bad\x00id\revent: event\r\n: ping\rdata: {\rdata: \"hello\": true}\r\n\r\ndata: plain text"
	var frames []SSEMessage
	for frame, err := range ParseSSE(strings.NewReader(raw)) {
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, frame)
	}
	if len(frames) != 2 || frames[0].ID == nil || *frames[0].ID != "pse1:7" ||
		eventObject(frames[0].Data)["hello"] != true || frames[1].Data != "plain text" || frames[1].ID != nil {
		t.Fatalf("frames = %#v", frames)
	}
}

func TestEventMethodsUseCursorSemantics(t *testing.T) {
	cursors := make(chan string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-key" {
			t.Errorf("missing bearer on %s", r.URL)
		}
		switch r.Method + " " + r.URL.EscapedPath() {
		case "POST /service/v1/agents/agt/sessions/api%3Asess/events":
			var payload struct {
				Events []Object `json:"events"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Events) != 1 || payload.Events[0]["type"] != "user.message" {
				t.Errorf("post events: %#v, %v", payload, err)
			}
			fmt.Fprint(w, `{"events":[{"id":"user_event","accepted":false}]}`)
		case "GET /service/v1/agents/agt/sessions/api%3Asess/events":
			query := r.URL.Query()
			cursor := query.Get("cursor")
			cursors <- cursor
			if query.Get("types") != "user.message,run.finished" || query.Get("limit") != "500" || query.Has("after") {
				t.Errorf("list events query: %s", r.URL.RawQuery)
			}
			if cursor == "" {
				fmt.Fprint(w, `{"events":[{"seq":11,"event_type":"user.message"}],"has_more":true,"next_cursor":"next:+/?"}`)
			} else {
				fmt.Fprint(w, `{"events":[{"seq":14,"event_type":"run.finished"}],"has_more":false,"next_cursor":null}`)
			}
		case "GET /service/v1/agents/agt/sessions/api%3Asess/events/stream":
			if r.Header.Get("Accept") != "text/event-stream" || r.URL.Query().Get("cursor") != "next:+/?" {
				t.Errorf("stream options: %s", r.URL)
			}
			fmt.Fprint(w, "id: pse1:14\ndata: {\"event_type\":\"user.message\"}\n\n"+
				"event: event_delta\ndata: {\"seq\":15}\n\n"+
				"id: pse1:14\ndata: {\"event_type\":\"run.finished\"}\n\n"+
				"id: future:cursor\ndata: {\"seq\":16,\"eventType\":\"run.finished\"}\n\n")
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL + "/service/v1", APIKey: "synthetic-key"})
	if err != nil {
		t.Fatal(err)
	}
	receipts, err := client.PostEvents(t.Context(), "agt", "api:sess", []Object{{"type": "user.message"}})
	if err != nil || len(receipts) != 1 || receipts[0]["accepted"] != false {
		t.Fatalf("PostEvents = %#v, %v", receipts, err)
	}
	size := 900
	listed, err := client.ListAllEvents(t.Context(), "agt", "api:sess", ListAllEventsOptions{
		PageSize: &size, Types: []string{"user.message", "run.finished"},
	})
	if err != nil || len(listed) != 2 || listed[0].Seq != 11 || listed[1].Seq != 14 || listed[1].Cursor != "" {
		t.Fatalf("ListAllEvents = %#v, %v", listed, err)
	}
	if first, next := <-cursors, <-cursors; first != "" || next != "next:+/?" {
		t.Fatalf("history cursors = %q, %q", first, next)
	}
	cursor := "next:+/?"
	var streamed []string
	for event, err := range client.StreamEvents(t.Context(), "agt", "api:sess", StreamEventsOptions{Cursor: &cursor}) {
		if err != nil {
			t.Fatal(err)
		}
		streamed = append(streamed, event.Cursor)
	}
	if !reflect.DeepEqual(streamed, []string{"pse1:14", "future:cursor"}) {
		t.Fatalf("streamed cursors = %#v", streamed)
	}
}
