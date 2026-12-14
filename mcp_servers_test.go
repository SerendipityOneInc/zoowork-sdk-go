package zoowork

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestUpdateMCPServerRequiresMutableField(t *testing.T) {
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, input := range []MCPRegistrationUpdate{
		{Revision: 3},
		{Revision: 3, Reason: new("maintenance")},
	} {
		_, err := client.UpdateMCPServer(t.Context(), "t-12345678", input, "")
		if err == nil || !strings.Contains(err.Error(), "requires at least one mutable field") {
			t.Fatalf("expected a mutable field error, got %v", err)
		}
	}
}

func TestRegisteredMCPReferenceInAgentWrites(t *testing.T) {
	const referenceJSON = `{"type":"registered","server_id":"t-12345678","exposure":"direct","permission":"always_ask","tools":{"list_orders":{"permission":"always_allow","requireConfirmation":false}}}`
	var want map[string]any
	if err := json.Unmarshal([]byte(referenceJSON), &want); err != nil {
		t.Fatal(err)
	}
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			body = nestedObject(body["resource"])
		}
		wantMCP := []any{map[string]any{"name": "legacy", "url": "https://legacy.example/mcp"}, want}
		if !reflect.DeepEqual(body["mcp"], wantMCP) {
			t.Errorf("%s mcp = %#v, want %#v", r.Method, body["mcp"], wantMCP)
		}
		_, _ = io.WriteString(w, `{"agent_id":"agent_fixture"}`)
	})
	ref := RegisteredMCPReference{
		ServerID: "t-12345678", Exposure: "direct", Permission: "always_ask",
		Tools: map[string]MCPToolPermissionOverride{
			"list_orders": {Permission: "always_allow", RequireConfirmation: new(false)},
		},
	}
	mcp := []any{Object{"name": "legacy", "url": "https://legacy.example/mcp"}, ref}
	if _, err := client.CreateAgent(t.Context(), Object{
		"resource": Object{"name": "Registry example", "mcp": mcp},
	}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UpdateAgent(t.Context(), "agent_fixture", Object{"mcp": mcp}); err != nil {
		t.Fatal(err)
	}
}
