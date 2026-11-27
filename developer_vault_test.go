package zoowork

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func developerTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL + "/service/v1", APIKey: "synthetic", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestWorkspaceFilesUseCachedOwnershipAndPreserveBinary(t *testing.T) {
	var ownerReads atomic.Int32
	raw := []byte{0xff, 0xa1, 0x00, 'a'}
	client := developerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.EscapedPath(); got == "/service/v1/agents/opaque%2Fid" {
			ownerReads.Add(1)
			io.WriteString(w, `{"ownership":{"owner_uid":"owner","org_id":"org"}}`)
			return
		}
		values := r.URL.Query()
		if values.Get("owner_uid") != "owner" || values.Get("org_id") != "org" || values.Get("path") != "a + b.bin" {
			t.Errorf("file request query = %v", values)
		}
		switch r.URL.EscapedPath() {
		case "/service/v1/agents/opaque%2Fid/files":
			if values.Get("showHidden") != "false" {
				t.Errorf("showHidden = %q, want explicit false", values.Get("showHidden"))
			}
			io.WriteString(w, `{"entries":[],"extension":"retained"}`)
		case "/service/v1/agents/opaque%2Fid/files/content":
			if values.Get("download") != "false" {
				t.Errorf("download = %q, want explicit false", values.Get("download"))
			}
			w.Write(raw)
		default:
			t.Errorf("unexpected path %s", r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
		}
	})

	flag := false
	file, err := client.GetWorkspaceFile(t.Context(), "opaque/id", "a + b.bin", &flag)
	if err != nil || file["extension"] != "retained" {
		t.Fatalf("GetWorkspaceFile = %v, %v", file, err)
	}
	content, err := client.GetWorkspaceFileContent(t.Context(), "opaque/id", "a + b.bin", &flag)
	if err != nil || !bytes.Equal(content, raw) || ownerReads.Load() != 1 {
		t.Fatalf("GetWorkspaceFileContent = %v, %v; ownership lookups = %d", content, err, ownerReads.Load())
	}
}

func TestActionsKeepLegacyAndCursorForms(t *testing.T) {
	client := developerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch r.URL.EscapedPath() {
		case "/service/v1/agents/a/approvals":
			if query.Get("status") != "pending" || query.Has("limit") {
				t.Errorf("legacy action query = %v", query)
			}
			io.WriteString(w, `{"approvals":[{"approval_id":"approval","opaque":{"x":true}}]}`)
		case "/service/v1/agents/a/custom_tool_calls":
			if query.Get("cursor") != "next: +/" || query.Get("limit") != "50" {
				t.Errorf("paged action query = %v", query)
			}
			io.WriteString(w, `{"custom_tool_calls":[],"has_more":false,"next_cursor":null}`)
		default:
			t.Errorf("unexpected path %s", r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
		}
	})
	legacy, err := client.ListApprovals(t.Context(), "a", url.Values{"status": {"pending"}})
	if err != nil || len(legacy) != 1 || legacy[0]["approval_id"] != "approval" || legacy[0]["opaque"] == nil {
		t.Fatalf("ListApprovals = %v, %v", legacy, err)
	}
	query := url.Values{"cursor": {"next: +/"}}
	page, err := client.ListCustomToolCallPage(t.Context(), "a", query)
	if err != nil || page["has_more"] != false || page["next_cursor"] != nil || query.Has("limit") {
		t.Fatalf("ListCustomToolCallPage = %v, %v; original query = %v", page, err, query)
	}
}

func TestWebhookWriteRetainsReplayReceiptAndSendsOneRequest(t *testing.T) {
	var requests atomic.Int32
	client := developerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/service/v1/agents/a/webhooks/endpoint%2F1/rotate-secret" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Idempotency-Key") != "same-key" {
			t.Error("incorrect bearer or idempotency header")
		}
		var body Object
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil || !reflect.DeepEqual(body, Object{"revoke_previous_after": json.Number("0")}) {
			t.Errorf("body = %v, error = %v", body, err)
		}
		io.WriteString(w, `{"signing_secret":null,"signing_secret_available":false,"extension":"new"}`)
	})
	receipt, err := client.RotateAgentWebhookSecret(t.Context(), "a", "endpoint/1", Object{"revoke_previous_after": 0}, "same-key")
	value, present := receipt["signing_secret"]
	if err != nil || !present || value != nil || receipt["extension"] != "new" || requests.Load() != 1 {
		t.Fatalf("RotateAgentWebhookSecret = %v, %v; requests = %d", receipt, err, requests.Load())
	}
}

func TestVaultHeadersAndBetaFailures(t *testing.T) {
	var requests atomic.Int32
	client := developerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.EscapedPath() {
		case "/service/v1/vaults/v%2Fa/credentials/c%2Fb/update":
			if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != "stable" || r.Header.Get("If-Match") != "3" {
				t.Error("Vault mutation did not send the requested revision and idempotency key")
			}
			io.WriteString(w, `{"id":"c/b","health":{"state":"ok"}}`)
		case "/service/v1/vaults/v%2Fa/credentials/c%2Fb/validate":
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || len(body) != 0 || r.Header.Get("Idempotency-Key") != "" || r.Header.Get("If-Match") != "" {
				t.Error("Vault validation must be a bodyless write probe without write headers")
			}
			io.WriteString(w, `{"valid":true}`)
		case "/service/v1/vaults", "/service/v1/agents/a/sessions/s/vault-binding/revoke":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("CF-Ray", "ray")
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"type":"not_found","message":"missing","request_id":"req"},"code":"service_api.not_found"}`)
		default:
			t.Errorf("unexpected path %s", r.URL.EscapedPath())
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	if _, err := client.CreateVault(t.Context(), Object{}, ""); err == nil || requests.Load() != 0 {
		t.Fatalf("empty Vault key went to transport: err = %v, requests = %d", err, requests.Load())
	}
	opts := VaultRevisionOptions{IdempotencyKey: "stable", Revision: 3}
	credential, err := client.UpdateVaultCredential(t.Context(), "v/a", "c/b", Object{"name": "renamed"}, opts)
	if err != nil || VaultCredentialHealthState(credential) != "ok" {
		t.Fatalf("UpdateVaultCredential = %v, %v", credential, err)
	}
	if _, err := client.ValidateVaultCredential(t.Context(), "v/a", "c/b"); err != nil {
		t.Fatal(err)
	}
	_, err = client.ListVaults(t.Context(), nil)
	var unavailable *VaultBetaUnavailableError
	var api *Error
	if !errors.As(err, &unavailable) || !errors.As(err, &api) || api.Code != "service_api.not_found" || api.Type != "not_found" ||
		api.Status != 404 || api.CFRay != "ray" || api.RequestID != "req" {
		t.Fatalf("expected beta error with original transport evidence, got %v", err)
	}
	_, err = client.RevokeSessionVaultBinding(t.Context(), "a", "s", opts)
	if IsVaultBetaUnavailable(err) || !errors.As(err, &api) || !strings.Contains(api.Message, "Agent or Session") ||
		api.Code != "service_api.not_found" || api.RequestID != "req" {
		t.Fatalf("expected ambiguous revoke error with transport evidence, got %v", err)
	}
}

func TestVaultHelperSemantics(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&Error{Code: VaultBindingExpired, Type: "vault_binding_revoked"}, VaultBindingExpired},
		{&Error{Code: "vault.some_new_code", Type: "vault_binding_revoked"}, VaultBindingRevoked},
		{&Error{BodySnippet: `{"code":"vault.profile_restricted"}`}, VaultProfileRestricted},
		{errors.New("unrelated"), ""},
	}
	for _, tt := range cases {
		if got := VaultSessionErrorCode(tt.err); got != tt.want {
			t.Errorf("VaultSessionErrorCode(%+v) = %q, want %q", tt.err, got, tt.want)
		}
	}
	err := vaultSessionFailure(&Error{Status: 400, Code: vaultSessionFieldsUnavailable, Type: "mapped", Message: "unsupported"})
	if !IsVaultBetaUnavailable(err) || !strings.Contains(err.Error(), "Platform API key") {
		t.Fatalf("session beta classification = %v", err)
	}
	if VaultCredentialHealthState(Object{}) != "" ||
		VaultCredentialHealthState(Object{"health": Object{"state": "future"}}) != "unknown" {
		t.Fatal("incorrect health fallback")
	}
}
