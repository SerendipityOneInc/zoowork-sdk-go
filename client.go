// Package zoowork implements the ZooWork Managed Agents API.
package zoowork

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
)

// DefaultBaseURL is the production ZooWork API, including its version prefix.
const DefaultBaseURL = "https://clawapi.ecap.gsmo.ai/service/v1"

// Object preserves public JSON keys, including extra fields returned by the deployment.
// JSON numbers in responses use encoding/json.Number.
type Object map[string]any

// Auth selects a credential explicitly. Supply either APIKey or ServiceToken.
type Auth struct {
	APIKey       string
	ServiceToken string
}

// Config configures a client. Explicit options take precedence over environment variables.
type Config struct {
	APIKey     string
	BaseURL    string
	Auth       *Auth
	HTTPClient *http.Client
}

// Client is safe for concurrent use. Set a deadline on the context for bounded calls.
type Client struct {
	baseURL    string
	bearer     string
	httpClient *http.Client
	// storageClient fetches download URLs and clears Referer on redirects.
	storageClient *http.Client

	ownershipMu      sync.Mutex
	ownershipByAgent map[string]url.Values
}

// NewClient builds a client. A zero Config reads ZOOWORK_API_KEY and ZOOWORK_BASE_URL.
func NewClient(cfg Config) (*Client, error) {
	key := cfg.APIKey
	if cfg.Auth != nil {
		if (cfg.Auth.APIKey == "") == (cfg.Auth.ServiceToken == "") {
			return nil, errors.New("zoowork: supply exactly one explicit credential")
		}
		key = cfg.Auth.APIKey
		if cfg.Auth.ServiceToken != "" {
			key = cfg.Auth.ServiceToken
		}
	} else if key == "" {
		key = os.Getenv("ZOOWORK_API_KEY")
	}
	if strings.TrimSpace(key) == "" {
		return nil, errors.New("zoowork: supply a Project API key through Config.APIKey or ZOOWORK_API_KEY")
	}
	base := cfg.BaseURL
	if base == "" {
		base = os.Getenv("ZOOWORK_BASE_URL")
	}
	if base == "" {
		base = DefaultBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(base, "#") {
		return nil, errors.New("zoowork: BaseURL must be an absolute HTTP or HTTPS URL with no credentials, query or fragment")
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	storageClient := *httpClient
	checkRedirect := httpClient.CheckRedirect
	storageClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		// net/http creates Referer from the previous URL before calling CheckRedirect.
		req.Header.Del("Referer")
		if checkRedirect != nil {
			defer req.Header.Del("Referer")
			return checkRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	if httpClient.CheckRedirect == nil {
		configured := *httpClient
		configured.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		httpClient = &configured
	}
	return &Client{
		baseURL: strings.TrimRight(base, "/"), bearer: key,
		httpClient: httpClient, storageClient: &storageClient, ownershipByAgent: make(map[string]url.Values),
	}, nil
}

// CloseIdleConnections closes idle connections on the underlying HTTP client.
func (c *Client) CloseIdleConnections() {
	c.httpClient.CloseIdleConnections()
}

var pathEscapes = strings.NewReplacer("+", "%2B", "&", "%26", "$", "%24", "=", "%3D", ":", "%3A", "@", "%40")

func pathSegment(value string) string {
	// Match encodeURIComponent for the non-delimiter characters Go leaves raw.
	return pathEscapes.Replace(url.PathEscape(value))
}

func agentPath(id string) string { return "/agents/" + pathSegment(id) }

func sessionPath(agentID, sessionID string) string {
	return agentPath(agentID) + "/sessions/" + pathSegment(sessionID)
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, body io.Reader, headers http.Header) (*http.Response, error) {
	target := c.baseURL + path
	if len(query) != 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	if method != http.MethodGet && method != http.MethodHead {
		// An explicit idempotency key does not opt in to transport-level write replay.
		req.GetBody = nil
		if req.Body == nil && req.Header.Get("Idempotency-Key") != "" {
			req.Body = io.NopCloser(strings.NewReader(""))
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return nil, responseError(resp, raw)
}

func (c *Client) json(ctx context.Context, method, path string, query url.Values, body any, headers http.Header, result any) error {
	var source io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("zoowork: encode request: %w", err)
		}
		source = bytes.NewReader(data)
		headers = headers.Clone()
		if headers == nil {
			headers = make(http.Header)
		}
		if headers.Get("Content-Type") == "" {
			headers.Set("Content-Type", "application/json")
		}
	}
	resp, err := c.request(ctx, method, path, query, source, headers)
	if err != nil {
		return err
	}
	return decodeResponse(resp, result)
}

func decodeResponse(resp *http.Response, result any) error {
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	if result == nil {
		result = new(any)
	}
	if err := decodeJSON(raw, result); err != nil {
		reply := responseError(resp, raw)
		// Use the escaped path without echoing query values.
		if resp.Request != nil {
			reply.Message = "non-JSON or invalid response: " + resp.Request.URL.EscapedPath()
		} else {
			reply.Message = "non-JSON or invalid response"
		}
		return reply
	}
	return nil
}

func decodeJSON(raw []byte, result any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

func (c *Client) object(ctx context.Context, method, path string, query url.Values, body any) (Object, error) {
	result := Object{}
	err := c.json(ctx, method, path, query, body, nil, &result)
	if err == nil && result == nil {
		result = Object{}
	}
	return result, err
}

// Error carries the server's two error-code fields and diagnostics from the response.
type Error struct {
	Status      int
	Message     string
	Type        string
	Code        string
	RequestID   string
	ContentType string
	BodySnippet string
	CFRay       string
	Retryable   bool
}

func (e *Error) Error() string { return e.Message }

func responseError(resp *http.Response, raw []byte) *Error {
	reply := &Error{
		Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), CFRay: resp.Header.Get("CF-Ray"),
	}
	switch reply.Status {
	case 408, 429, 502, 503, 504:
		reply.Retryable = true
	}
	// Slice at a rune boundary for reliable error reporting.
	snippet := []rune(string(raw))
	if len(snippet) > 600 {
		snippet = snippet[:600]
	}
	reply.BodySnippet = string(snippet)
	var envelope Object
	if decodeJSON(raw, &envelope) == nil {
		nested, _ := envelope["error"].(map[string]any)
		reply.Code, _ = envelope["code"].(string)
		reply.Type = firstNonempty(codeString(nested["type"]), codeString(envelope["code"]))
		reply.Message = firstNonempty(textValue(nested["message"]), textValue(envelope["message"]), textValue(envelope["detail"]))
		reply.RequestID = firstNonempty(textValue(nested["request_id"]), textValue(envelope["request_id"]))
	}
	if reply.Message == "" {
		reply.Message = fmt.Sprintf("HTTP %d", reply.Status)
		if reply.ContentType != "" {
			reply.Message += " (" + reply.ContentType + ")"
		}
		if reply.CFRay != "" {
			reply.Message += " [cf-ray " + reply.CFRay + "]"
		}
	}
	return reply
}

func codeString(value any) string {
	switch value := value.(type) {
	case json.Number:
		return value.String()
	case bool:
		if value {
			return "true"
		}
		return "false"
	default:
		return textValue(value)
	}
}

func textValue(value any) string { text, _ := value.(string); return text }

func firstNonempty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
