package zoowork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
)

var uploadSteps = []string{
	"POST /service/v1/files",
	"PUT /storage/f1",
	"POST /service/v1/files/file_1%3Acomplete",
	"POST /service/v1/agents/a/files%3Aimport",
	"POST /service/v1/files/file_1/delete",
}

type uploadCall struct {
	step   string
	header http.Header
	length int64
	coding []string
	body   []byte
}

// uploadServer stubs the Files API and its storage. override answers a step when it returns true.
func uploadServer(t *testing.T, override func(step string, w http.ResponseWriter) bool) (*Client, func() []uploadCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []uploadCall
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		step := r.Method + " " + r.URL.EscapedPath()
		mu.Lock()
		calls = append(calls, uploadCall{step, r.Header, r.ContentLength, r.TransferEncoding, body})
		mu.Unlock()
		if override != nil && override(step, w) {
			return
		}
		switch step {
		case uploadSteps[0]:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(Object{"file_id": "file_1", "upload": Object{
				"url": server.URL + "/storage/f1?X-Amz-Signature=sekret", "method": "PUT",
				"headers": Object{"x-amz-checksum-sha256": "c2lnbmVk"},
			}})
		case uploadSteps[3]:
			// The server's resolved path, not the requested one, is the result.
			_, _ = io.WriteString(w, `{"file_id":"file_1","path":"/workspace/resolved","size":7,"sha256":"abc"}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL + "/service/v1", APIKey: "fixture-key"})
	if err != nil {
		t.Fatal(err)
	}
	return client, func() []uploadCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]uploadCall(nil), calls...)
	}
}

func stepsOf(calls []uploadCall) []string {
	steps := []string{}
	for _, call := range calls {
		steps = append(steps, call.step)
	}
	return steps
}

func TestUploadFileInWorkspaceUsesFilesAPI(t *testing.T) {
	for name, content := range map[string][]byte{"content": bytes.Repeat([]byte("0123456789"), 20_000), "empty": {}} {
		t.Run(name, func(t *testing.T) {
			client, calls := uploadServer(t, nil)
			// The reader is not seekable, like a pipe.
			result, err := client.UploadFile(t.Context(), "a", "input/a.bin", io.MultiReader(bytes.NewReader(content)))
			if err != nil || result != (UploadFileResult{Path: "/workspace/resolved", Size: 7, SHA256: "abc"}) {
				t.Fatalf("upload = %+v, %v", result, err)
			}
			got := calls()
			if !reflect.DeepEqual(stepsOf(got), uploadSteps) {
				t.Fatalf("steps = %v", stepsOf(got))
			}
			want := fmt.Sprintf(`{"filename":"upload.bin","sha256":"%x","size":%d}`, sha256.Sum256(content), len(content))
			if string(got[0].body) != want {
				t.Errorf("create = %s, want %s", got[0].body, want)
			}
			put := got[1]
			if !bytes.Equal(put.body, content) || put.length != int64(len(content)) || put.coding != nil ||
				put.header.Get("X-Amz-Checksum-Sha256") != "c2lnbmVk" {
				t.Errorf("storage got %d bytes, length %d, coding %v, headers %v", len(put.body), put.length, put.coding, put.header)
			}
			if string(got[3].body) != `{"file_id":"file_1","path":"/workspace/input/a.bin"}` {
				t.Errorf("import = %s", got[3].body)
			}
			for index, call := range got {
				want := "Bearer fixture-key"
				if index == 1 {
					want = ""
				}
				if call.header.Get("Authorization") != want {
					t.Errorf("%s authorization = %q", call.step, call.header.Get("Authorization"))
				}
			}
		})
	}
}

func TestUploadFileRoutesByPathPrefix(t *testing.T) {
	for given, sent := range map[string]string{
		"a/../b": "/workspace/a/../b", "-a": "/workspace/-a", "/workspace/d/": "/workspace/d/",
		"/tmp/a": "", "/workspace2/a": "",
	} {
		client, calls := uploadServer(t, func(step string, w http.ResponseWriter) bool {
			if strings.HasSuffix(step, "/exec") {
				_, _ = io.WriteString(w, `{"exit_code":0}`)
				return true
			}
			return false
		})
		if _, err := client.UploadFile(t.Context(), "a", given, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
		got := calls()
		if sent == "" {
			for _, call := range got {
				if call.step != "POST /service/v1/agents/a/exec" {
					t.Errorf("%s: %s", given, call.step)
				}
			}
			continue
		}
		var body struct{ Path string }
		if err := json.Unmarshal(got[3].body, &body); err != nil || body.Path != sent {
			t.Errorf("%s: import path = %q, %v", given, body.Path, err)
		}
	}
}

func TestUploadFileFailureStopsAndDeletesTheStoredFile(t *testing.T) {
	for index, failing := range uploadSteps[:4] {
		client, calls := uploadServer(t, func(step string, w http.ResponseWriter) bool {
			if step != failing {
				return false
			}
			w.WriteHeader(http.StatusNotFound)
			if index == 1 {
				_, _ = io.WriteString(w, `<Error><Code>refused</Code><Resource>?X-Amz-Signature=sekret</Resource></Error>`)
			} else {
				_, _ = io.WriteString(w, `{"error":{"type":"refused","message":"no"}}`)
			}
			return true
		})
		_, err := client.UploadFile(t.Context(), "a", "a.txt", strings.NewReader("x"))
		var apiError *Error
		if !errors.As(err, &apiError) || apiError.Status != 404 || apiError.Type != "refused" {
			t.Errorf("%s: error = %v", failing, err)
		}
		if strings.Contains(fmt.Sprintf("%+v %v", apiError, *apiError), "sekret") {
			t.Errorf("%s: error carries the signed URL", failing)
		}
		want := append([]string{}, uploadSteps[:index+1]...)
		if index > 0 { // Nothing to delete when the create itself was refused.
			want = append(want, uploadSteps[4])
		}
		if got := stepsOf(calls()); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: steps = %v", failing, got)
		}
	}
}

func TestUploadFileKeepsTheResultWhenDeleteFails(t *testing.T) {
	client, _ := uploadServer(t, func(step string, w http.ResponseWriter) bool {
		if step == uploadSteps[4] {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		return false
	})
	if _, err := client.UploadFile(t.Context(), "a", "a.txt", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
}

func TestUploadFileCancellationStillDeletesTheStoredFile(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	client, calls := uploadServer(t, func(step string, _ http.ResponseWriter) bool {
		if step == uploadSteps[2] {
			cancel()
		}
		return false
	})
	_, err := client.UploadFile(ctx, "a", "a.txt", strings.NewReader("x"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	if got := stepsOf(calls()); !reflect.DeepEqual(got, append(append([]string{}, uploadSteps[:3]...), uploadSteps[4])) {
		t.Fatalf("steps = %v", got)
	}
}

func TestUploadFileRejectsUnreadableOrOversizedContent(t *testing.T) {
	client, calls := uploadServer(t, nil)
	broken := errors.New("broken input")
	if _, err := client.UploadFile(t.Context(), "a", "a.txt", iotest.ErrReader(broken)); !errors.Is(err, broken) {
		t.Errorf("read error = %v", err)
	}
	if _, err := client.UploadFile(t.Context(), "a", "a.txt", endless{}); err == nil || !strings.Contains(err.Error(), "256 MiB") {
		t.Errorf("oversized error = %v", err)
	}
	if got := calls(); len(got) != 0 {
		t.Errorf("steps = %v", stepsOf(got))
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) { return len(p), nil }

// storageTransport answers only the storage request.
type storageTransport func(*http.Request) (*http.Response, error)

func (f storageTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPut {
		return f(r)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestUploadFileStorageErrorsNeverCarryTheSignedURL(t *testing.T) {
	reset := errors.New("connection reset")
	brokenBody := func(status int) storageTransport {
		return func(r *http.Request) (*http.Response, error) {
			body := io.MultiReader(strings.NewReader("<Error>"), iotest.ErrReader(fmt.Errorf("reading %s", r.URL)))
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(body), Request: r}, nil
		}
	}
	for name, test := range map[string]struct {
		transport storageTransport
		want      string
		cause     error
	}{
		"send fails": {func(*http.Request) (*http.Response, error) { return nil, reset },
			"zoowork: could not send the file to storage: connection reset", reset},
		"transport quotes the URL": {func(r *http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("PUT %s giving up after 5 attempts", r.URL)
		}, "zoowork: could not send the file to storage", nil},
		"transport quotes the signed query": {func(*http.Request) (*http.Response, error) {
			return nil, errors.New("PUT /path?X-Amz-Signature=sekret failed")
		}, "zoowork: could not send the file to storage", nil},
		"timeout that quotes the signed query": {func(*http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("PUT /path?X-Amz-Signature=sekret: %w", context.DeadlineExceeded)
		}, "zoowork: could not send the file to storage: context deadline exceeded", context.DeadlineExceeded},
		"error reply breaks off":   {brokenBody(403), "zoowork: upload storage answered HTTP 403", nil},
		"success reply breaks off": {brokenBody(200), "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			client, calls := uploadServer(t, nil)
			client.storageClient.Transport = test.transport
			_, err := client.UploadFile(t.Context(), "a", "a.txt", strings.NewReader("x"))
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || err.Error() != test.want {
				t.Fatalf("error = %v", err)
			}
			if test.cause != nil && !errors.Is(err, test.cause) {
				t.Errorf("error lost its cause: %v", err)
			}
			for unwrapped := err; unwrapped != nil; unwrapped = errors.Unwrap(unwrapped) {
				if strings.Contains(fmt.Sprintf("%+v %#v", unwrapped, unwrapped), "sekret") {
					t.Errorf("error carries the signed URL: %#v", unwrapped)
				}
			}
			deletes := 0
			for _, step := range stepsOf(calls()) {
				if step == uploadSteps[4] {
					deletes++
				}
			}
			if deletes != 1 {
				t.Errorf("deletes = %d", deletes)
			}
		})
	}
}
