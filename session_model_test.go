package zoowork

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestGetSessionModelPreservesResponseShape(t *testing.T) {
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/service/v1/agents/agent%2F1/sessions/session%201/model" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if data, err := io.ReadAll(r.Body); err != nil || len(data) != 0 {
			t.Errorf("GET sent a request body: %q, %v", data, err)
		}
		_, _ = io.WriteString(w, `{"mode":"agent_default","thinking":null,"selection_version":0,"extension":{"new_key":true}}`)
	})

	result, err := client.GetSessionModel(t.Context(), "agent/1", "session 1")
	want := Object{
		"mode": "agent_default", "thinking": nil, "selection_version": json.Number("0"),
		"extension": map[string]any{"new_key": true},
	}
	if err != nil || !reflect.DeepEqual(result, want) {
		t.Fatalf("GetSessionModel = %v, %v; want %v", result, err, want)
	}
}

func TestUpdateSessionModelDistinguishesOmissionFromNull(t *testing.T) {
	for _, tt := range []struct {
		name   string
		update Object
		wire   Object
	}{
		{
			name:   "select a model",
			update: Object{"expected_selection_version": 0, "expected_config_version": 7, "model_id": "example"},
			wire:   Object{"expected_selection_version": json.Number("0"), "expected_config_version": json.Number("7"), "model_id": "example"},
		},
		{
			name:   "clear thinking",
			update: Object{"expected_selection_version": 0, "expected_config_version": 7, "thinking": nil},
			wire:   Object{"expected_selection_version": json.Number("0"), "expected_config_version": json.Number("7"), "thinking": nil},
		},
		{
			name:   "reset model and thinking",
			update: Object{"expected_selection_version": 0, "expected_config_version": 7, "model_id": nil, "thinking": nil},
			wire:   Object{"expected_selection_version": json.Number("0"), "expected_config_version": json.Number("7"), "model_id": nil, "thinking": nil},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.EscapedPath() != "/service/v1/agents/agent%2F1/sessions/session%201/model" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Idempotency-Key") != "" {
					t.Error("incorrect content type or unexpected idempotency key")
				}
				var body Object
				decoder := json.NewDecoder(r.Body)
				decoder.UseNumber()
				if err := decoder.Decode(&body); err != nil || !reflect.DeepEqual(body, tt.wire) {
					t.Errorf("body = %v, %v; want %v", body, err, tt.wire)
				}
				_, _ = io.WriteString(w, `{"selection_version":1,"extension":{"future":null}}`)
			})

			result, err := client.UpdateSessionModel(t.Context(), "agent/1", "session 1", tt.update)
			want := Object{"selection_version": json.Number("1"), "extension": map[string]any{"future": nil}}
			if err != nil || !reflect.DeepEqual(result, want) {
				t.Fatalf("UpdateSessionModel = %v, %v; want %v", result, err, want)
			}
		})
	}
}

func TestUpdateSessionModelReturnsFailuresWithoutRetrying(t *testing.T) {
	for _, tt := range []struct {
		name      string
		status    int
		response  string
		errorType string
		code      string
		retryable bool
	}{
		{"selection conflict", http.StatusConflict, `{"error":{"type":"task_model_changed"}}`, "task_model_changed", "", false},
		{"vault profile restriction", http.StatusForbidden, `{"code":"vault.profile_restricted","error":{"type":"vault_profile_restricted"}}`, "vault_profile_restricted", "vault.profile_restricted", false},
		{"gateway failure", http.StatusBadGateway, `{"code":"agent.runtime_error"}`, "agent.runtime_error", "agent.runtime_error", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.response)
			})

			update := Object{"expected_selection_version": 0, "expected_config_version": 7, "thinking": "high"}
			_, err := client.UpdateSessionModel(t.Context(), "agent", "session", update)
			var apiErr *Error
			if !errors.As(err, &apiErr) || apiErr.Status != tt.status || apiErr.Type != tt.errorType ||
				apiErr.Code != tt.code || apiErr.Retryable != tt.retryable || requests.Load() != 1 {
				t.Fatalf("UpdateSessionModel error = %#v; requests = %d", apiErr, requests.Load())
			}
		})
	}
}
