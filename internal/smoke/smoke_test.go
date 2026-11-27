package smoke

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	zoowork "github.com/SerendipityOneInc/zoowork-sdk-go"
)

func TestSmokeVerifiesTurnAndCleansUp(t *testing.T) {
	const agent = "/service/v1/agents/agt_fixture"
	const session = agent + "/sessions/ses_fixture"
	const events = session + "/events"
	stream := []map[string]any{
		{"seq": 1, "event_type": "agent.assistant", "payload": map[string]any{
			"message": map[string]any{"content": []map[string]any{{"type": "text", "text": "42"}}},
		}},
		{"seq": 2, "event_type": "run.finished", "payload": map[string]any{"status": "succeeded"}},
	}
	for _, test := range []struct {
		name             string
		createUncertain  bool
		wantErr          bool
		expectedRequests []string
	}{
		{"successful", false, false, []string{
			"GET /service/v1/models", "POST /service/v1/agents",
			"POST " + agent + "/start", "GET " + agent, "POST " + agent + "/sessions",
			"POST " + events, "GET " + events + "/stream", "GET " + events,
			"DELETE " + session, "POST " + agent + "/stop", "DELETE " + agent, "GET " + agent,
		}},
		{"uncertain Agent creation", true, true, []string{
			"GET /service/v1/models", "POST /service/v1/agents", "GET /service/v1/agents",
			"POST " + agent + "/stop", "DELETE " + agent, "GET " + agent,
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests []string
			var declared map[string]any
			var runID string
			deleted := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				request := r.Method + " " + r.URL.Path
				requests = append(requests, request)
				w.Header().Set("Content-Type", "application/json")
				var reply any
				switch request {
				case "GET /service/v1/models":
					reply = []map[string]any{{"model": "first"}, {"model": "default", "default_for": []string{"model"}}}
				case "POST /service/v1/agents":
					var body struct{ Resource map[string]any }
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
						return
					}
					declared = body.Resource
					runID = r.Header.Get("Idempotency-Key")
					if runID == "" || declared["labels"].(map[string]any)["sdk_e2e_run"] != runID ||
						declared["model"].(map[string]any)["primary"] != "default" {
						t.Error("invalid smoke registration")
					}
					if test.createUncertain {
						w.WriteHeader(503)
					} else {
						reply = map[string]any{"agent_id": "agt_fixture"}
					}
				case "GET /service/v1/agents":
					if r.URL.Query().Get("label.sdk_e2e_run") != runID {
						t.Error("recovery is not scoped to the test run")
					}
					reply = map[string]any{"page": 1, "page_size": 100, "total": 1, "agents": []map[string]any{
						{"agent_id": "agt_fixture", "declared": declared},
					}}
				case "POST " + agent + "/start", "POST " + agent + "/stop":
					reply = map[string]any{}
				case "GET " + agent:
					if deleted {
						w.WriteHeader(404)
					} else {
						reply = map[string]any{"status": map[string]any{"desired_state": "running"}}
					}
				case "POST " + agent + "/sessions":
					if r.Header.Get("Idempotency-Key") != runID+"-session" {
						t.Error("missing Session idempotency key")
					}
					reply = map[string]any{"session_id": "ses_fixture"}
				case "POST " + events:
					reply = map[string]any{"events": []map[string]any{{"accepted": true}}}
				case "GET " + events + "/stream":
					w.Header().Set("Content-Type", "text/event-stream")
					for _, row := range stream {
						encoded, _ := json.Marshal(row)
						io.WriteString(w, "data: "+string(encoded)+"\n\n")
					}
				case "GET " + events:
					reply = map[string]any{"events": stream, "has_more": false}
				case "DELETE " + session:
					w.WriteHeader(204)
				case "DELETE " + agent:
					deleted = true
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected request %s", request)
					w.WriteHeader(500)
				}
				if reply != nil {
					if err := json.NewEncoder(w).Encode(reply); err != nil {
						t.Error(err)
					}
				}
			}))
			defer server.Close()
			client, err := zoowork.NewClient(zoowork.Config{APIKey: "offline-smoke", BaseURL: server.URL + "/service/v1", HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseIdleConnections()
			var output bytes.Buffer
			err = Run(t.Context(), client, &output)
			server.Close()
			if (err != nil) != test.wantErr {
				t.Fatal(err)
			}
			if !test.wantErr && output.String() != "42\n" {
				t.Fatalf("got %q", output.String())
			}
			if !reflect.DeepEqual(requests, test.expectedRequests) {
				t.Fatalf("requests = %q", requests)
			}
		})
	}
}
