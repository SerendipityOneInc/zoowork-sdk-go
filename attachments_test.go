package zoowork

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const attachmentRoute = "/service/v1/agents/agent-1/conversations/session-1/attachments/event-1%3A0"

var attachmentFile = bytes.Repeat([]byte("%PDF\x00\xff"), 4096)

type attachmentReply struct {
	status int
	json   string
	file   []byte
}

type attachmentCall struct{ path, authorization string }

// attachmentServer answers by escaped path; "{storage}" in a JSON reply is the server's own
// storage URL, which the client must fetch without the API key.
func attachmentServer(t *testing.T, replies map[string]attachmentReply) (*Client, func() []attachmentCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []attachmentCall
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, attachmentCall{r.URL.EscapedPath(), r.Header.Get("Authorization")})
		mu.Unlock()
		reply, ok := replies[r.URL.EscapedPath()]
		if !ok {
			w.WriteHeader(599)
			return
		}
		if reply.status == 0 {
			reply.status = http.StatusOK
		}
		if reply.file != nil {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(reply.status)
			_, _ = w.Write(reply.file)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		_, _ = io.WriteString(w, string(bytes.ReplaceAll([]byte(reply.json), []byte("{storage}"), []byte(server.URL+"/storage/report.pdf"))))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL + "/service/v1", APIKey: "fixture-key"})
	if err != nil {
		t.Fatal(err)
	}
	return client, func() []attachmentCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]attachmentCall(nil), calls...)
	}
}

var streamRequired = attachmentReply{status: http.StatusConflict, json: `{"error":{"type":"attachment_stream_required","message":"Attachments of a Session in isolation mode are not handed out as URLs"}}`}

func TestReadConversationAttachmentDownloadsWithoutSendingTheKeyToStorage(t *testing.T) {
	client, calls := attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": {json: `{"url":"{storage}"}`},
		"/storage/report.pdf":         {file: attachmentFile},
	})
	data, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	if err != nil || !bytes.Equal(data, attachmentFile) {
		t.Fatalf("read = %d bytes, %v", len(data), err)
	}
	want := []attachmentCall{{attachmentRoute + "/download", "Bearer fixture-key"}, {"/storage/report.pdf", ""}}
	if got := calls(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("calls = %+v", got)
	}
}

func TestReadConversationAttachmentUsesContentForIsolatedSession(t *testing.T) {
	client, calls := attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": streamRequired,
		attachmentRoute + "/content":  {file: attachmentFile},
	})
	data, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	if err != nil || !bytes.Equal(data, attachmentFile) {
		t.Fatalf("read = %d bytes, %v", len(data), err)
	}
	want := []attachmentCall{{attachmentRoute + "/download", "Bearer fixture-key"}, {attachmentRoute + "/content", "Bearer fixture-key"}}
	if got := calls(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("calls = %+v", got)
	}
}

func TestStreamConversationAttachmentReturnsBodyInBothModes(t *testing.T) {
	for name, replies := range map[string]map[string]attachmentReply{
		"url":      {attachmentRoute + "/download": {json: `{"url":"{storage}"}`}, "/storage/report.pdf": {file: attachmentFile}},
		"isolated": {attachmentRoute + "/download": streamRequired, attachmentRoute + "/content": {file: attachmentFile}},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := attachmentServer(t, replies)
			body, err := client.StreamConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			data, err := io.ReadAll(body)
			if err != nil || !bytes.Equal(data, attachmentFile) {
				t.Fatalf("stream = %d bytes, %v", len(data), err)
			}
		})
	}
}

func TestConversationAttachmentOtherErrorsDoNotFallBack(t *testing.T) {
	for kind, reply := range map[string]attachmentReply{
		"attachment_not_found": {status: http.StatusNotFound, json: `{"error":{"type":"attachment_not_found","message":"synthetic"}}`},
		"artifact_not_ready":   {status: http.StatusConflict, json: `{"error":{"type":"artifact_not_ready","message":"synthetic"}}`},
	} {
		client, calls := attachmentServer(t, map[string]attachmentReply{attachmentRoute + "/download": reply})
		_, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
		var apiError *Error
		if !errors.As(err, &apiError) || apiError.Status != reply.status || apiError.Type != kind || apiError.Message != "synthetic" {
			t.Fatalf("error = %v", err)
		}
		if got := calls(); len(got) != 1 {
			t.Fatalf("calls = %+v", got)
		}
	}
}

func TestConversationAttachmentStorageAndContentFailures(t *testing.T) {
	client, _ := attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": {json: `{"url":"{storage}"}`},
		"/storage/report.pdf":         {status: http.StatusForbidden, json: `{"message":"expired"}`},
	})
	_, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	var apiError *Error
	if !errors.As(err, &apiError) || apiError.Status != http.StatusForbidden {
		t.Fatalf("storage error = %v", err)
	}
	client, _ = attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": streamRequired,
		attachmentRoute + "/content":  {status: http.StatusNotFound, json: `{"error":{"type":"attachment_missing","message":"Attachment is unavailable"}}`},
	})
	_, err = client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	if !errors.As(err, &apiError) || apiError.Status != http.StatusNotFound || apiError.Type != "attachment_missing" {
		t.Fatalf("content error = %v", err)
	}
}

func TestGetConversationAttachmentURL(t *testing.T) {
	client, _ := attachmentServer(t, map[string]attachmentReply{attachmentRoute + "/download": {json: `{"url":"https://storage.test/x","future_field":true}`}})
	result, err := client.GetConversationAttachmentURL(t.Context(), "agent-1", "session-1", "event-1:0")
	if err != nil || result["url"] != "https://storage.test/x" || result["future_field"] != true {
		t.Fatalf("result = %v, %v", result, err)
	}
	client, calls := attachmentServer(t, map[string]attachmentReply{attachmentRoute + "/download": streamRequired})
	_, err = client.GetConversationAttachmentURL(t.Context(), "agent-1", "session-1", "event-1:0")
	var apiError *Error
	if !errors.As(err, &apiError) || apiError.Status != http.StatusConflict || apiError.Type != "attachment_stream_required" || len(calls()) != 1 {
		t.Fatalf("isolated error = %v", err)
	}
	client, _ = attachmentServer(t, map[string]attachmentReply{attachmentRoute + "/download": {json: `{}`}})
	_, err = client.GetConversationAttachmentURL(t.Context(), "agent-1", "session-1", "event-1:0")
	if !errors.As(err, &apiError) || apiError.Type != "attachment_url_missing" {
		t.Fatalf("missing url error = %v", err)
	}
}

func TestConversationAttachmentStorageRedirectOmitsCredentials(t *testing.T) {
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, header := range []string{"Authorization", "Referer"} {
			if r.Header.Get(header) != "" {
				t.Errorf("redirected storage request carried %s", header)
			}
		}
		_, _ = w.Write(attachmentFile)
	}))
	t.Cleanup(final.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("storage request carried Authorization")
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, final.URL+"/object", http.StatusFound)
	}))
	t.Cleanup(redirect.Close)
	client, _ := attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": {json: `{"url":"` + redirect.URL + `/resolver/path-token?signature=query-token"}`},
	})
	data, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	if err != nil || !bytes.Equal(data, attachmentFile) {
		t.Fatalf("read = %d bytes, %v", len(data), err)
	}

	callerPolicy := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.Header.Get("Referer") != "" || len(via) != 1 {
				t.Error("redirect policy did not receive the credential-free redirect")
			}
			req.Header.Set("Referer", via[0].URL.String())
			return nil
		},
	}
	client, err = NewClient(Config{APIKey: "fixture-key", HTTPClient: callerPolicy})
	if err != nil {
		t.Fatal(err)
	}
	body, err := client.storageBody(t.Context(), redirect.URL+"/resolver/path-token?signature=query-token")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err = io.ReadAll(body)
	if err != nil || !bytes.Equal(data, attachmentFile) {
		t.Fatalf("read with caller redirect policy = %d bytes, %v", len(data), err)
	}
}

func TestConversationAttachmentStoragePreservesRedirectPolicy(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) > 10 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, r.URL.String(), http.StatusFound)
	}))
	t.Cleanup(server.Close)
	signedURL := server.URL + "/resolver/path-token?signature=query-token"
	load := func(httpClient *http.Client) error {
		t.Helper()
		client, err := NewClient(Config{APIKey: "fixture-key", HTTPClient: httpClient})
		if err != nil {
			t.Fatal(err)
		}
		body, err := client.storageBody(t.Context(), signedURL)
		if body != nil {
			body.Close()
		}
		return err
	}
	if err := load(nil); err == nil || requests.Load() != 10 {
		t.Fatalf("default redirect limit gave %d requests and error %v", requests.Load(), err)
	}

	requests.Store(0)
	blocked := errors.New("caller refused redirect")
	err := load(&http.Client{
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			return fmt.Errorf("caller rejected redirect to %s: %w", req.URL, &url.Error{
				Op: "redirect", URL: req.URL.String(), Err: blocked,
			})
		},
	})
	if !errors.Is(err, blocked) || requests.Load() != 1 {
		t.Fatalf("caller policy gave %d requests and error %v", requests.Load(), err)
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if urlErr, ok := cause.(*url.Error); ok && urlErr.URL != "" {
			t.Fatal("redirect policy error retained a credential-bearing URL")
		}
		if strings.Contains(cause.Error(), "path-token") || strings.Contains(cause.Error(), "query-token") {
			t.Fatal("redirect policy error chain included the credential-bearing path or query")
		}
	}
}

func TestConversationAttachmentStorageErrorOmitsURLAndPreservesCause(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	signedURL := closed.URL + "/resolver/path-token?signature=query-token"
	client, _ := attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": {json: `{"url":"` + signedURL + `"}`},
	})
	checkRedacted := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected download error")
		}
		var urlErr *url.Error
		if !errors.As(err, &urlErr) {
			t.Fatal("download error lost the URL error type")
		}
		if urlErr.URL != "" {
			t.Error("URL error retained a credential-bearing URL")
		}
		for cause := err; cause != nil; cause = errors.Unwrap(cause) {
			message := cause.Error()
			if strings.Contains(message, "/resolver") || strings.Contains(message, "path-token") ||
				strings.Contains(message, "query-token") {
				t.Error("download error chain included the credential-bearing path or query")
				break
			}
		}
	}
	_, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	checkRedacted(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = client.storageBody(ctx, signedURL)
	checkRedacted(t, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled error = %v", err)
	}

	ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = client.storageBody(ctx, signedURL)
	checkRedacted(t, err)
	var timeout net.Error
	if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("deadline error = %v", err)
	}

	t.Run("malformed download URL", func(t *testing.T) {
		_, err := client.storageBody(t.Context(), closed.URL+"/resolver/path-token%zz?signature=query-token")
		checkRedacted(t, err)
	})

	t.Run("malformed redirect location", func(t *testing.T) {
		redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/resolver/path-token%zz?signature=query-token")
			w.WriteHeader(http.StatusFound)
		}))
		t.Cleanup(redirect.Close)
		_, err := client.storageBody(t.Context(), redirect.URL+"/download")
		checkRedacted(t, err)
	})
}

func TestConversationAttachmentEncodesEachPathSegment(t *testing.T) {
	const route = "/service/v1/agents/agent%20%2B/conversations/session%20%2B/attachments/event%20%2B%3A0"
	client, calls := attachmentServer(t, map[string]attachmentReply{
		route + "/download": streamRequired,
		route + "/content":  {file: attachmentFile},
	})
	data, err := client.ReadConversationAttachment(t.Context(), "agent +", "session +", "event +:0")
	if err != nil || !bytes.Equal(data, attachmentFile) {
		t.Fatalf("read = %d bytes, %v", len(data), err)
	}
	want := []attachmentCall{{route + "/download", "Bearer fixture-key"}, {route + "/content", "Bearer fixture-key"}}
	if got := calls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
}

func TestRunOutputPreservesConversationAttachmentIDs(t *testing.T) {
	const route = "/service/v1/agents/agent-1/sessions/session-1/runs/run-1/output"
	client, _ := attachmentServer(t, map[string]attachmentReply{
		route: {json: `{"run":{"run_id":"run-1"},"items":[{"artifacts":[{"artifact_id":null,"conversation_attachment_id":"event-1:0","future_field":true},{"artifact_id":"art_legacy"}]}]}`},
	})
	output, err := client.GetRunOutput(t.Context(), "agent-1", "session-1", "run-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Object{
		"run": map[string]any{"run_id": "run-1"},
		"items": []any{map[string]any{"artifacts": []any{
			map[string]any{"artifact_id": nil, "conversation_attachment_id": "event-1:0", "future_field": true},
			map[string]any{"artifact_id": "art_legacy"},
		}}},
	}
	if !reflect.DeepEqual(output, want) {
		t.Fatalf("output = %+v, want %+v", output, want)
	}
}

func TestRunOutputArtifactModelsNullAndOmittedIDs(t *testing.T) {
	var files []RunOutputArtifact
	err := json.Unmarshal([]byte(`[{"artifact_id":null,"conversation_attachment_id":"event-1:0"},{"artifact_id":"art_legacy"}]`), &files)
	if err != nil {
		t.Fatal(err)
	}
	if files[0].ArtifactID != nil || files[0].ConversationAttachmentID == nil || *files[0].ConversationAttachmentID != "event-1:0" {
		t.Fatalf("Session attachment = %+v", files[0])
	}
	if files[1].ArtifactID == nil || *files[1].ArtifactID != "art_legacy" || files[1].ConversationAttachmentID != nil {
		t.Fatalf("legacy attachment = %+v", files[1])
	}
}
