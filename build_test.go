package zoowork

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestBuildWritesRequireAnIdempotencyKey(t *testing.T) {
	client := developerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid key reached the server")
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, key := range []string{"", " \t\n "} {
		if _, err := client.CreateBuildAgent(t.Context(), BuildAgentInput{}, key); err == nil {
			t.Error("CreateBuildAgent accepted a blank key")
		}
		if _, err := client.RetryBuildApply(t.Context(), "agent", key, BuildApplyOptions{}); err == nil {
			t.Error("RetryBuildApply accepted a blank key")
		}
	}
}

func TestBuildActionsPreserveBodyAndErrorSemantics(t *testing.T) {
	const comparePath = "/service/v1/agents/opaque%2Fagent/build/"
	client := developerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		switch r.URL.EscapedPath() {
		case comparePath + "apply":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read retry body: %v", err)
			}
			if len(body) != 0 || r.Header.Get("Content-Type") != "" {
				t.Errorf("unconfirmed retry sent content type %q and body %q", r.Header.Get("Content-Type"), body)
			}
			if key := r.Header.Get("Idempotency-Key"); key != "retry-key" {
				t.Errorf("idempotency key = %q, want retry-key", key)
			}
			w.WriteHeader(http.StatusConflict)
			io.WriteString(w, `{"code":"agent.build_not_enabled","detail":"synthetic gateway error"}`)
		case comparePath + "publish":
			var input Object
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode publish body: %v", err)
			}
			want := Object{"revision_id": "opaque/revision", "expected_shared_revision_id": nil}
			if !reflect.DeepEqual(input, want) {
				t.Errorf("publish body = %#v, want %#v", input, want)
			}
			if key := r.Header.Get("Idempotency-Key"); key != "" {
				t.Errorf("unexpected publish idempotency key %q", key)
			}
			io.WriteString(w, `{"shared_revision_id":"opaque/revision","future_field":true}`)
		default:
			t.Errorf("unexpected request path %q", r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
		}
	})

	_, err := client.RetryBuildApply(t.Context(), "opaque/agent", "\t retry-key \t", BuildApplyOptions{
		ExpectedRevisionID: new("unused"),
	})
	var apiError *Error
	if !errors.As(err, &apiError) || apiError.Status != http.StatusConflict || apiError.Code != "agent.build_not_enabled" {
		t.Fatalf("retry error = %#v, want the gateway code and HTTP status", err)
	}
	result, err := client.PublishBuild(t.Context(), "opaque/agent", PublishBuildInput{RevisionID: "opaque/revision"})
	if err != nil {
		t.Fatal(err)
	}
	if result["shared_revision_id"] != "opaque/revision" || result["future_field"] != true {
		t.Fatalf("publish result = %#v, want revision and unchanged extra field", result)
	}
}

func TestBuildForwardsOversizeIdempotencyKeyToGateway(t *testing.T) {
	key := strings.Repeat("k", 201)
	client := developerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if actual := r.Header.Get("Idempotency-Key"); actual != key {
			t.Errorf("idempotency key length = %d, want %d", len(actual), len(key))
		}
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":"agent.invalid_idempotency_key","detail":"synthetic gateway error"}`)
	})
	_, err := client.RetryBuildApply(t.Context(), "agent", key, BuildApplyOptions{})
	var apiError *Error
	if !errors.As(err, &apiError) || apiError.Status != http.StatusBadRequest || apiError.Code != "agent.invalid_idempotency_key" {
		t.Fatalf("retry error = %#v, want the gateway code and HTTP status", err)
	}
}
