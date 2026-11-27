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

func TestAgentSharingRejectsBlankMutationKeys(t *testing.T) {
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request with no idempotency key: %s %s", r.Method, r.URL.EscapedPath())
		w.WriteHeader(http.StatusBadRequest)
	})
	ctx := t.Context()
	calls := map[string]func() (Object, error){
		"create share link": func() (Object, error) {
			return client.CreateShareLink(ctx, "agent", " \t")
		},
		"install agent": func() (Object, error) {
			return client.InstallSharedAgent(ctx, "fixture-token", "rev", "\t")
		},
		"update installation": func() (Object, error) {
			input := UpdateInstalledAgentInput{TargetSourceRevisionID: "source", ExpectedLocalRevisionID: "local"}
			return client.UpdateInstalledAgent(ctx, "agent", input, "")
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if _, err := call(); err == nil || !strings.Contains(strings.ToLower(err.Error()), "idempotency") {
				t.Fatalf("expected an idempotency error, got %v", err)
			}
		})
	}
}

func TestUpdateInstalledAgentPreservesConfigGuardAndConflict(t *testing.T) {
	version := 7
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/service/v1/agents/agent%2Fcopy/build/update" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.Header.Get("Authorization") != "Bearer fixture-key" ||
			r.Header.Get("Idempotency-Key") != "stable-key" || r.Header.Get(installTokenHeader) != "" {
			t.Error("unexpected authentication or write headers")
		}
		var body Object
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		want := Object{
			"target_source_revision_id":  "source + rev",
			"expected_local_revision_id": "local?rev",
			"confirm_rebuild":            true,
			"expected_config_version":    json.Number("7"),
		}
		if err := decoder.Decode(&body); err != nil || !reflect.DeepEqual(body, want) {
			t.Errorf("guarded update body = %v, err = %v", body, err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"code":"fixture.stale_revision","detail":"Synthetic conflict","request_id":"fixture-id"}`)
	})
	input := UpdateInstalledAgentInput{
		TargetSourceRevisionID:  "source + rev",
		ExpectedLocalRevisionID: "local?rev",
		ConfirmRebuild:          true,
		ExpectedConfigVersion:   &version,
	}
	_, err := client.UpdateInstalledAgent(t.Context(), "agent/copy", input, " stable-key\t")
	var apiError *Error
	if !errors.As(err, &apiError) || apiError.Status != http.StatusConflict ||
		apiError.Code != "fixture.stale_revision" || apiError.RequestID != "fixture-id" || apiError.Retryable {
		t.Fatalf("expected the original non-retryable server conflict, got %v", err)
	}
}
