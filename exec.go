package zoowork

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// UploadFileResult identifies the completed file and its SHA-256 checksum.
type UploadFileResult struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Exec runs an argument vector in the Agent sandbox. A non-zero process exit is returned in exit_code.
func (c *Client) Exec(ctx context.Context, agentID string, args []string) (Object, error) {
	if args == nil {
		args = []string{}
	}
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/exec", nil, Object{"args": args})
}

// UploadFile copies content into the Agent sandbox so the Agent can read it at path. The path is
// absolute, or relative to /workspace; parent directories are created.
//
// Inside /workspace the content is read into memory, up to 256 MiB, and sent to file storage
// through a signed URL without the API key. The sandbox downloads it and checks its SHA-256 before
// it replaces an existing file. A path with a ".." segment, and a target that is a symlink or a
// directory, are rejected. An existing file keeps its permissions and is left untouched when the
// content is already the same. The SDK then tries to delete the temporary stored copy. A failed
// delete does not change the result, and the copy may stay in the project.
//
// An absolute path outside /workspace is written through Exec instead, about 72 KB per call, which
// suits files up to a few megabytes.
//
// Both need an agent-scope sandbox and a rendered config, as Exec does. If the connection is lost
// during the import, the file may already be in place: check the target before uploading again.
func (c *Client) UploadFile(ctx context.Context, agentID, path string, content io.Reader) (UploadFileResult, error) {
	if path == "" {
		return UploadFileResult{}, errors.New("zoowork: upload path is required")
	}
	if content == nil {
		return UploadFileResult{}, errors.New("zoowork: upload content reader is required")
	}
	// No other path clean-up here: the server decides what "..", "." and symlinks mean.
	if !strings.HasPrefix(path, "/") {
		path = "/workspace/" + path
	}
	if strings.HasPrefix(path, "/workspace/") {
		return c.uploadThroughFiles(ctx, agentID, path, content)
	}
	return c.uploadThroughExec(ctx, agentID, path, content)
}

const maxUploadBytes = 256 << 20

type storageUpload struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

func (c *Client) uploadThroughFiles(ctx context.Context, agentID, path string, content io.Reader) (UploadFileResult, error) {
	// The size and checksum are declared before the bytes are sent. One byte over the limit is
	// enough to reject a larger file instead of truncating it.
	data, err := io.ReadAll(io.LimitReader(content, maxUploadBytes+1))
	if err != nil {
		return UploadFileResult{}, fmt.Errorf("zoowork: read upload content: %w", err)
	}
	if len(data) > maxUploadBytes {
		return UploadFileResult{}, errors.New("zoowork: upload content is larger than 256 MiB")
	}
	digest := sha256.Sum256(data)
	var file struct {
		ID     string        `json:"file_id"`
		Upload storageUpload `json:"upload"`
	}
	if err := c.json(ctx, http.MethodPost, "/files", nil,
		Object{"filename": "upload.bin", "size": len(data), "sha256": hex.EncodeToString(digest[:])}, nil, &file); err != nil {
		return UploadFileResult{}, err
	}
	filePath := "/files/" + pathSegment(file.ID)
	defer func() {
		// Best effort: the caller needs the upload's own outcome, not the cleanup's.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = c.json(cleanup, http.MethodPost, filePath+"/delete", nil, nil, nil, nil)
	}()
	if err := c.putToStorage(ctx, file.Upload, data); err != nil {
		return UploadFileResult{}, err
	}
	if err := c.json(ctx, http.MethodPost, filePath+"%3Acomplete", nil, nil, nil, nil); err != nil {
		return UploadFileResult{}, err
	}
	var written UploadFileResult
	if err := c.json(ctx, http.MethodPost, agentPath(agentID)+"/files%3Aimport", nil,
		Object{"file_id": file.ID, "path": path}, nil, &written); err != nil {
		return UploadFileResult{}, err
	}
	return written, nil
}

var storageErrorCode = regexp.MustCompile(`<Code>([^<]+)</Code>`)

// putToStorage sends the bytes to the signed URL. The URL is its own authorization, so the API key
// stays off this request and the URL stays out of every error.
func (c *Client) putToStorage(ctx context.Context, upload storageUpload, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, upload.URL, bytes.NewReader(data))
	if err != nil {
		return storageSendError(ctx, err)
	}
	for key, value := range upload.Headers {
		req.Header.Set(key, value)
	}
	resp, err := c.storageClient.Do(req)
	if err != nil {
		return storageSendError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	// The reply can echo parts of the URL, so only its error code is kept. A reply that breaks
	// off still has its status, and its code if that part had arrived.
	raw, _ := io.ReadAll(resp.Body)
	reply := responseError(resp, nil)
	reply.Message = fmt.Sprintf("zoowork: upload storage answered HTTP %d", resp.StatusCode)
	if match := storageErrorCode.FindSubmatch(raw); match != nil {
		reply.Type = string(match[1])
		reply.Message += " " + reply.Type
	}
	return reply
}

func storageSendError(ctx context.Context, err error) error {
	const message = "zoowork: could not send the file to storage"
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", message, ctx.Err())
	}
	cause := redactAttachmentDownloadCause(err)
	var urlErr *url.Error
	if errors.As(cause, &urlErr) {
		cause = urlErr.Err
	}
	// A custom transport, such as a retrying one, can put the URL, or just its path and signed query,
	// in its own error text. Only the kind of failure is safe to keep then.
	if text := cause.Error(); strings.Contains(text, "://") || strings.Contains(text, "?") {
		for _, kind := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(cause, kind) {
				return fmt.Errorf("%s: %w", message, kind)
			}
		}
		return errors.New(message)
	}
	return fmt.Errorf("%s: %w", message, cause)
}

// uploadThroughExec writes absolute paths outside /workspace, which the Files import does not accept.
func (c *Client) uploadThroughExec(ctx context.Context, agentID, path string, content io.Reader) (UploadFileResult, error) {
	var nonce [16]byte
	rand.Read(nonce[:])
	nonce[6] = nonce[6]&0x0f | 0x40
	nonce[8] = nonce[8]&0x3f | 0x80
	partial := path + fmt.Sprintf(".upload-%x-%x-%x-%x-%x", nonce[:4], nonce[4:6], nonce[6:8], nonce[8:10], nonce[10:])
	complete := false
	defer func() {
		if complete {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = c.Exec(cleanup, agentID, []string{"rm", "-f", partial})
	}()

	// Paths and payloads are shell arguments. Only these constant command strings are evaluated.
	run := func(script string, args ...string) (Object, error) {
		result, err := c.Exec(ctx, agentID, append([]string{"bash", "-c", script, "upload"}, args...))
		if err != nil {
			return nil, err
		}
		code, ok := getInt(result["exit_code"])
		if !ok {
			return nil, errors.New("zoowork: upload sandbox result is missing exit_code")
		}
		if code != 0 {
			stderr := []rune(strings.TrimSpace(textValue(result["stderr"])))
			if len(stderr) > 500 {
				stderr = stderr[:500]
			}
			return nil, fmt.Errorf("zoowork: upload sandbox command exited %d: %s", code, string(stderr))
		}
		return result, nil
	}
	if _, err := run(`mkdir -p "$(dirname "$1")" && : > "$1"`, partial); err != nil {
		return UploadFileResult{}, err
	}
	// 72,000 bytes become 96,000 base64 characters, below Linux's single-argument ceiling.
	buffer := make([]byte, 72_000)
	digest := sha256.New()
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return UploadFileResult{}, err
		}
		count, err := io.ReadFull(content, buffer)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return UploadFileResult{}, fmt.Errorf("zoowork: read upload content: %w", err)
		}
		if count > 0 {
			chunk := buffer[:count]
			_, _ = digest.Write(chunk)
			size += int64(count)
			if _, callErr := run(`printf %s "$2" | base64 -d >> "$1"`, partial, base64.StdEncoding.EncodeToString(chunk)); callErr != nil {
				return UploadFileResult{}, callErr
			}
		}
		if err != nil {
			break
		}
	}
	checksum := hex.EncodeToString(digest.Sum(nil))
	moved, err := run(
		`actual=$(sha256sum "$1" | cut -d" " -f1); `+
			`if [ "$actual" != "$3" ]; then echo "checksum mismatch: got $actual" >&2; exit 3; fi; `+
			`mv -f "$1" "$2" && realpath "$2"`,
		partial, path, checksum,
	)
	if err != nil {
		return UploadFileResult{}, err
	}
	complete = true
	return UploadFileResult{Path: strings.TrimSpace(textValue(moved["stdout"])), Size: size, SHA256: checksum}, nil
}
