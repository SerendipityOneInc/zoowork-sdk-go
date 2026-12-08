package zoowork

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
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
	for _, reply := range []attachmentReply{
		{status: http.StatusNotFound, json: `{"error":{"type":"attachment_not_found","message":"synthetic"}}`},
		{status: http.StatusConflict, json: `{"error":{"type":"artifact_not_ready","message":"synthetic"}}`},
	} {
		client, calls := attachmentServer(t, map[string]attachmentReply{attachmentRoute + "/download": reply})
		_, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
		var apiError *Error
		if !errors.As(err, &apiError) || apiError.Status != reply.status {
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

func TestConversationAttachmentStorageRedirectCarriesNoKey(t *testing.T) {
	var secondHop string
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHop = r.Header.Get("Authorization") + "|"
		_, _ = w.Write(attachmentFile)
	}))
	t.Cleanup(final.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("storage request carried Authorization")
		}
		http.Redirect(w, r, final.URL+"/object", http.StatusFound)
	}))
	t.Cleanup(redirect.Close)
	client, _ := attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": {json: `{"url":"` + redirect.URL + `/signed?signature=secret"}`},
	})
	data, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	if err != nil || !bytes.Equal(data, attachmentFile) {
		t.Fatalf("read = %d bytes, %v", len(data), err)
	}
	if secondHop != "|" {
		t.Fatalf("redirected request carried Authorization %q", secondHop)
	}
}

func TestConversationAttachmentStorageErrorOmitsSignature(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	client, _ := attachmentServer(t, map[string]attachmentReply{
		attachmentRoute + "/download": {json: `{"url":"` + closed.URL + `/signed?signature=secret"}`},
	})
	_, err := client.ReadConversationAttachment(t.Context(), "agent-1", "session-1", "event-1:0")
	if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "/signed") {
		t.Fatalf("error = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	client, _ = attachmentServer(t, map[string]attachmentReply{})
	if _, err := client.storageBody(ctx, closed.URL+"/signed?signature=secret"); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("canceled error = %v", err)
	}
}
