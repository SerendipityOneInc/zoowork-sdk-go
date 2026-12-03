package zoowork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newResourceTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL + "/service/v1", APIKey: "fixture-key"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestAgentPageStopsBeforeAnotherRequest(t *testing.T) {
	var calls atomic.Int32
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.URL.EscapedPath() != "/service/v1/agents" || r.URL.Query().Get("label.integration") != "contract" {
			t.Errorf("incorrect request: %s", r.URL)
		}
		page := r.URL.Query().Get("page")
		switch n {
		case 1, 2:
			if page != "" {
				t.Errorf("initial page was sent explicitly: %s", r.URL)
			}
			_, _ = io.WriteString(w, `{"agents":[{"id":"fixture-one","new_field":42}],"page":1,"page_size":1,"total":2}`)
		case 3:
			if page != "2" {
				t.Errorf("second page omitted: %s", r.URL)
			}
			// This server replayed the first page rather than honoring page 2.
			_, _ = io.WriteString(w, `{"agents":[{"id":"fixture-one"}],"page":1,"page_size":1,"total":2}`)
		default:
			t.Error("unexpected fourth request")
		}
	})
	labels := map[string]string{"integration": "contract"}
	iterator := client.IterAgents(t.Context(), AgentListOptions{Labels: labels})
	labels["integration"] = "changed after creating iterator"
	for agent, err := range iterator {
		if err != nil || agent["id"] != "fixture-one" || agent["new_field"] != json.Number("42") {
			t.Fatalf("first row = %v, %v", agent, err)
		}
		break
	}
	if calls.Load() != 1 {
		t.Fatalf("early stop fetched %d pages", calls.Load())
	}
	labels["integration"] = "contract"
	page, err := client.ListAgents(t.Context(), AgentListOptions{Labels: labels})
	if err != nil || !page.HasNextPage() || page.NextPage == nil || *page.NextPage != 2 {
		t.Fatalf("page = %+v, %v", page, err)
	}
	*page.NextPage = 999 // Changing the informational cursor cannot alter the captured next request.
	if _, err := page.GetNextPage(t.Context()); err == nil || !strings.Contains(err.Error(), "pagination") {
		t.Fatalf("expected invalid replay page, got %v", err)
	}
}

func TestWaitUntilRunningBoundsInFlightRequest(t *testing.T) {
	client := newResourceTestClient(t, func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	_, err := client.WaitUntilRunning(t.Context(), "fixture-agent", WaitOptions{Timeout: 100 * time.Millisecond})
	var api *Error
	if !errors.As(err, &api) || api.Status != 408 || api.Type != "timeout" || api.Retryable {
		t.Fatalf("timeout error = %#v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = client.WaitUntilRunning(ctx, "fixture-agent", WaitOptions{})
	if !errors.As(err, &api) || api.Status != 0 || api.Type != "aborted" {
		t.Fatalf("cancellation error = %#v", err)
	}
}

func TestVaultSessionValidationAndCursorBooleans(t *testing.T) {
	var calls atomic.Int32
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.EscapedPath() != "/service/v1/agents/a%2Fb/sessions" {
			t.Errorf("escaped path = %s", r.URL.EscapedPath())
		}
		switch r.Method {
		case http.MethodPost:
			if r.Header.Get("Idempotency-Key") != "contract-key" {
				t.Error("Vault session idempotency lost")
			}
			var input Object
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode body: %v", err)
			}
			if value, ok := input["vault_ids"]; value != nil || !ok {
				t.Errorf("explicit null vault ids lost: %v", input)
			}
			_, _ = io.WriteString(w, `{"id":"session","vault_binding":{"revision":1}}`)
		case http.MethodGet:
			q := r.URL.Query()
			if q.Get("cursor") != "sls1:0" || q.Get("include_archived") != "false" ||
				q.Get("include_deleted") != "false" || q.Has("exclude_channels") || q.Get("include_surfaces") != "api,chat" ||
				q.Has("runtime_modes") {
				t.Errorf("cursor query = %v", q)
			}
			_, _ = io.WriteString(w, `{"next_cursor":"future:token","unknown_field":true}`)
		default:
			t.Errorf("method = %s", r.Method)
		}
	})
	input := Object{"vault_ids": nil}
	if _, err := client.CreateSession(t.Context(), "a/b", input, "contract-key"); err == nil {
		t.Fatal("accepted Vault binding without isolation")
	}
	input["isolation"] = "shared"
	if _, err := client.CreateSession(t.Context(), "a/b", input, " "); err == nil {
		t.Fatal("accepted Vault binding without key")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid Vault request reached the server")
	}
	if result, err := client.CreateSession(t.Context(), "a/b", input, "contract-key"); err != nil || result["id"] != "session" {
		t.Fatalf("create Session = %v, %v", result, err)
	}
	page, err := client.ListSessionPage(t.Context(), "a/b", SessionListOptions{
		IncludeArchived: new(false), IncludeDeleted: new(false),
		ExcludeChannels: []string{}, IncludeSurfaces: []string{"api", "chat"},
	})
	if err != nil || page["next_cursor"] != "future:token" || page["unknown_field"] != true || page["sessions"] == nil {
		t.Fatalf("Session page = %+v, %v", page, err)
	}
}

func TestSkillUploadUsesMultipartDefaults(t *testing.T) {
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/service/v1/skills" ||
			r.Header.Get("Idempotency-Key") != "contract-key" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		multipart, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		fields := map[string]string{}
		for {
			part, err := multipart.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Error(err)
				return
			}
			if part.FormName() == "files[]" && (part.FileName() != "skill.zip" || part.Header.Get("Content-Type") != "application/zip") {
				t.Errorf("bad file part metadata: %v", part.Header)
			}
			raw, err := io.ReadAll(part)
			if err != nil {
				t.Error(err)
				return
			}
			fields[part.FormName()] = string(raw)
		}
		want := map[string]string{"files[]": "synthetic zip bytes", "scope": "project", "description": ""}
		if !reflect.DeepEqual(fields, want) {
			t.Errorf("multipart fields = %#v", fields)
		}
		_, _ = io.WriteString(w, `{"id":"fixture-skill","latest_version":"1"}`)
	})
	result, err := client.UploadSkill(t.Context(), strings.NewReader("synthetic zip bytes"),
		SkillUploadOptions{Scope: "project", Description: new(""), IdempotencyKey: "contract-key"})
	if err != nil || result["latest_version"] != "1" {
		t.Fatalf("upload = %+v, %v", result, err)
	}
}

func TestUploadFileChunkDigestAndCleanup(t *testing.T) {
	const destination = `folder/original file's name`
	content := bytes.Repeat([]byte("0123456789"), 7_200)
	content = append(content, []byte("suffix")...)
	wantDigest := fmt.Sprintf("%x", sha256.Sum256(content))
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed=%v", fail), func(t *testing.T) {
			var calls atomic.Int32
			var temporary string
			var reconstructed bytes.Buffer
			client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				var command struct{ Args []string }
				if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
					t.Error(err)
					return
				}
				switch calls.Add(1) {
				case 1:
					if len(command.Args) != 5 || !strings.HasPrefix(command.Args[4], destination+".upload-") {
						t.Errorf("initial command = %#v", command)
						return
					}
					temporary = command.Args[4]
				case 2, 3:
					if len(command.Args) != 6 || command.Args[4] != temporary {
						t.Errorf("chunk destination = %#v", command)
						return
					}
					chunk, err := base64.StdEncoding.DecodeString(command.Args[5])
					if err != nil {
						t.Error(err)
					}
					_, _ = reconstructed.Write(chunk)
				case 4:
					if len(command.Args) != 7 || !reflect.DeepEqual(command.Args[4:], []string{temporary, destination, wantDigest}) {
						t.Errorf("final command = %#v", command)
					}
					if fail {
						_, _ = io.WriteString(w, `{"exit_code":3,"stderr":"checksum mismatch"}`)
					} else {
						_ = json.NewEncoder(w).Encode(Object{"exit_code": 0, "stdout": "/workspace/" + destination + "\n"})
					}
					return
				case 5:
					if !fail || !reflect.DeepEqual(command.Args, []string{"rm", "-f", temporary}) {
						t.Errorf("cleanup command = %#v", command)
					}
				default:
					t.Error("unexpected command")
				}
				_, _ = io.WriteString(w, `{"exit_code":0}`)
			})
			result, err := client.UploadFile(t.Context(), "fixture-agent", destination, bytes.NewReader(content))
			if !bytes.Equal(reconstructed.Bytes(), content) {
				t.Fatal("chunks did not reproduce input")
			}
			if fail {
				if err == nil || !strings.Contains(err.Error(), "checksum mismatch") || calls.Load() != 5 {
					t.Fatalf("checksum failure = %v, calls = %d", err, calls.Load())
				}
			} else if err != nil || result.SHA256 != wantDigest || result.Size != int64(len(content)) ||
				result.Path != "/workspace/"+destination || calls.Load() != 4 {
				t.Fatalf("success = %+v, %v, calls = %d", result, err, calls.Load())
			}
		})
	}
}

func TestSessionPageOmitsEmptyFilterLists(t *testing.T) {
	var queries []url.Values
	client := newResourceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		_, _ = io.WriteString(w, `{}`)
	})
	calls := []SessionListOptions{
		{},
		{
			IncludeArchived: new(false), IncludeDeleted: new(false),
			ExcludeChannels: []string{}, IncludeSurfaces: []string{}, RuntimeModes: []string{},
		},
		{ExcludeChannels: []string{""}},
	}
	for _, options := range calls {
		if _, err := client.ListSessionPage(t.Context(), "agt_1", options); err != nil {
			t.Fatal(err)
		}
	}
	want := []url.Values{
		{"cursor": {"sls1:0"}},
		{"cursor": {"sls1:0"}, "include_archived": {"false"}, "include_deleted": {"false"}},
		{"cursor": {"sls1:0"}, "exclude_channels": {""}},
	}
	if !reflect.DeepEqual(queries, want) {
		t.Fatalf("queries = %v, want %v", queries, want)
	}
}
