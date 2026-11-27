package zoowork

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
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

// UploadFile copies content to the Agent sandbox and exposes it at path after checksum verification.
// The path can be absolute or relative to the Agent workspace.
func (c *Client) UploadFile(ctx context.Context, agentID, path string, content io.Reader) (UploadFileResult, error) {
	if path == "" {
		return UploadFileResult{}, errors.New("zoowork: upload path is required")
	}
	if content == nil {
		return UploadFileResult{}, errors.New("zoowork: upload content reader is required")
	}
	// A relative path beginning with "-" must be a path even when passed to a shell utility.
	if strings.HasPrefix(path, "-") {
		path = "./" + path
	}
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
