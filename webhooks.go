package zoowork

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	WebhookIDHeader            = "webhook-id"
	WebhookTimestampHeader     = "webhook-timestamp"
	WebhookSignatureHeader     = "webhook-signature"
	WebhookSignatureVersion    = "v1"
	WebhookSecretEnv           = "ZOOWORK_WEBHOOK_SECRET"
	WebhookSecretPrefix        = "whsec_"
	WebhookSecretBytes         = 32
	WebhookToleranceSeconds    = 300
	WebhookDefaultMaxBodyBytes = 16 * 1024
	maxWebhookTimestamp        = 1<<53 - 1
)

const (
	WebhookInvalidSecret        = "invalid_secret"
	WebhookBodyTooLarge         = "body_too_large"
	WebhookMissingHeader        = "missing_header"
	WebhookInvalidHeader        = "invalid_header"
	WebhookTimestampOutOfWindow = "timestamp_out_of_window"
	WebhookSignatureMismatch    = "signature_mismatch"
	WebhookInvalidPayload       = "invalid_payload"
)

var webhookEventTypes = []string{
	"run.started", "run.finished", "run.yielded",
	"approval.requested", "approval.resolved", "custom_tool.requested", "custom_tool.resolved",
	"outcome.evaluated", "session.created", "session.archived", "session.deleted",
	"schedule.dispatched", "schedule.dispatch_failed", "schedule.skipped", "schedule.finished", "webhook.test",
	"schedule.created", "schedule.updated", "schedule.paused", "schedule.resumed", "schedule.deleted",
}

// WebhookEventTypes contains the known event types. New types can arrive within a schema version.
var WebhookEventTypes = slices.Clone(webhookEventTypes)

// WebhookScheduleConfigEventTypes contains events about a schedule's configuration changes.
var WebhookScheduleConfigEventTypes = []string{"schedule.created", "schedule.updated", "schedule.paused", "schedule.resumed", "schedule.deleted"}

var (
	webhookBase64    = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
	webhookTimestamp = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)
)

// WebhookError describes an invalid delivery. Code is stable across SDKs.
type WebhookError struct {
	Code    string
	Message string
}

func (e *WebhookError) Error() string { return e.Message }

// VerifyWebhookInput supplies the bytes exactly as received. When Secrets is nil,
// ZOOWORK_WEBHOOK_SECRET supplies comma- or whitespace-separated secrets.
type VerifyWebhookInput struct {
	Headers          http.Header
	RawBody          []byte
	Secrets          []string
	Now              time.Time
	ToleranceSeconds *int64
	MaxBodyBytes     *int
}

// VerifiedWebhook is the signed delivery ID and timestamp in Unix seconds.
type VerifiedWebhook struct {
	EventID   string
	Timestamp int64
}

// WebhookEvent is the signed event envelope. Extra holds unknown top-level fields.
//
// Data is passed through unchanged. Two of its fields are worth handling by value. On
// run.finished, terminal_outcome is one of succeeded, failed, timed_out, cancelled_by_user,
// cancelled_by_system, approval_rejected, policy_denied or billing_rejected. A run refused
// because the account has no credits left or no active subscription keeps status "failed" and
// reports billing_rejected; runs from before that value was introduced report policy_denied for
// the same case, so accept both. On schedule.paused, the optional pause_reason is the
// machine-readable reason the platform paused the schedule, for example
// billing_insufficient_credits or billing_no_active_subscription after a scheduled run was
// refused for billing, or a vault_* reason; it is absent when the schedule was disabled through
// the API. Set enabled to true to resume; missed fires are not replayed. Both are plain strings,
// so a new value needs no SDK release.
type WebhookEvent struct {
	Object        string `json:"object"`
	ID            string `json:"id"`
	Type          string `json:"type"`
	SchemaVersion int64  `json:"schema_version"`
	CreatedAt     string `json:"created_at"`
	Data          Object `json:"data"`
	Extra         Object `json:"-"`
}

// MarshalJSON includes the original top-level fields saved in Extra.
func (event WebhookEvent) MarshalJSON() ([]byte, error) {
	row := Object{
		"object": event.Object, "id": event.ID, "type": event.Type,
		"schema_version": event.SchemaVersion, "created_at": event.CreatedAt, "data": event.Data,
	}
	for field, value := range event.Extra {
		if _, known := row[field]; !known {
			row[field] = value
		}
	}
	return json.Marshal(row)
}

// AgentID returns the event's public Agent ID when present.
func (event WebhookEvent) AgentID() string { return eventString(event.Data, "agent_id") }

// SessionID returns the event's Session ID when present.
func (event WebhookEvent) SessionID() string { return eventString(event.Data, "session_id") }

// RunID returns the event's logical run ID when present.
func (event WebhookEvent) RunID() string { return eventString(event.Data, "run_id") }

// ScheduleID returns the event's public Schedule ID when present.
func (event WebhookEvent) ScheduleID() string { return eventString(event.Data, "schedule_id") }

// IsKnownWebhookEventType reports whether the SDK recognizes the type.
func IsKnownWebhookEventType(eventType string) bool {
	return slices.Contains(webhookEventTypes, eventType)
}

// KnownWebhookEvent returns the envelope and whether its type is recognized.
func KnownWebhookEvent(event WebhookEvent) (WebhookEvent, bool) {
	return event, IsKnownWebhookEventType(event.Type)
}

// DecodeWebhookSecret decodes a whsec_ signing secret to the underlying 32-byte key.
func DecodeWebhookSecret(secret string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(secret, WebhookSecretPrefix)
	if !ok {
		return nil, &WebhookError{WebhookInvalidSecret, "webhook secret must start with " + WebhookSecretPrefix}
	}
	key := decodeWebhookBase64(encoded, WebhookSecretBytes)
	if key == nil {
		return nil, &WebhookError{WebhookInvalidSecret, "webhook secret must decode to 32 bytes"}
	}
	return key, nil
}

func decodeWebhookBase64(value string, size int) []byte {
	if !webhookBase64.MatchString(value) {
		return nil
	}
	encoding := base64.StdEncoding
	if !strings.HasSuffix(value, "=") {
		encoding = base64.RawStdEncoding
	}
	decoded, err := encoding.DecodeString(value)
	if err != nil || len(decoded) != size {
		return nil
	}
	return decoded
}

func webhookKeys(secrets []string) ([][]byte, error) {
	if secrets == nil {
		secrets = strings.FieldsFunc(os.Getenv(WebhookSecretEnv), func(char rune) bool {
			return char == ',' || unicode.IsSpace(char)
		})
		if len(secrets) == 0 {
			return nil, &WebhookError{WebhookInvalidSecret, "pass a webhook secret or set " + WebhookSecretEnv}
		}
	}
	if len(secrets) == 0 {
		return nil, &WebhookError{WebhookInvalidSecret, "at least one webhook secret is required"}
	}
	keys := make([][]byte, 0, len(secrets))
	for _, secret := range secrets {
		key, err := DecodeWebhookSecret(secret)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func readWebhookHeader(headers http.Header, name string) (string, error) {
	var values []string
	found := false
	for key, headerValues := range headers {
		if strings.EqualFold(key, name) {
			found = true
			values = append(values, headerValues...)
		}
	}
	if !found {
		return "", &WebhookError{WebhookMissingHeader, name + " header is missing"}
	}
	if len(values) != 1 || values[0] == "" {
		return "", &WebhookError{WebhookInvalidHeader, name + " header must be a single non-empty value"}
	}
	return values[0], nil
}

func parseWebhookSignatures(header string) ([][]byte, error) {
	var signatures [][]byte
	for entry := range strings.SplitSeq(header, " ") {
		if entry == "" {
			continue
		}
		version, value, found := strings.Cut(entry, ",")
		if !found || version == "" || value == "" {
			return nil, &WebhookError{WebhookInvalidHeader, WebhookSignatureHeader + " entry must be <version>,<base64>"}
		}
		if version != WebhookSignatureVersion {
			continue
		}
		signature := decodeWebhookBase64(value, sha256.Size)
		if signature == nil {
			return nil, &WebhookError{WebhookInvalidHeader, WebhookSignatureHeader + " v1 entry must decode to 32 bytes"}
		}
		signatures = append(signatures, signature)
	}
	return signatures, nil
}

func webhookMAC(eventID, timestamp string, body, key []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(eventID + "." + timestamp + "."))
	mac.Write(body)
	return mac.Sum(nil)
}

// VerifyWebhookSignature verifies the exact delivered bytes with HMAC-SHA256, accepting
// any configured secret for key rotation. Signatures and body bytes are absent from errors.
func VerifyWebhookSignature(input VerifyWebhookInput) (VerifiedWebhook, error) {
	keys, err := webhookKeys(input.Secrets)
	if err != nil {
		return VerifiedWebhook{}, err
	}
	maxBody := WebhookDefaultMaxBodyBytes
	if input.MaxBodyBytes != nil {
		maxBody = *input.MaxBodyBytes
	}
	if len(input.RawBody) > maxBody {
		return VerifiedWebhook{}, &WebhookError{WebhookBodyTooLarge, fmt.Sprintf("webhook body exceeds %d bytes", maxBody)}
	}
	eventID, err := readWebhookHeader(input.Headers, WebhookIDHeader)
	if err != nil {
		return VerifiedWebhook{}, err
	}
	rawTimestamp, err := readWebhookHeader(input.Headers, WebhookTimestampHeader)
	if err != nil {
		return VerifiedWebhook{}, err
	}
	signatureHeader, err := readWebhookHeader(input.Headers, WebhookSignatureHeader)
	if err != nil {
		return VerifiedWebhook{}, err
	}
	timestamp, err := strconv.ParseInt(rawTimestamp, 10, 64)
	if err != nil || timestamp > maxWebhookTimestamp || !webhookTimestamp.MatchString(rawTimestamp) {
		return VerifiedWebhook{}, &WebhookError{WebhookInvalidHeader, WebhookTimestampHeader + " must be a non-negative integer"}
	}
	signatures, err := parseWebhookSignatures(signatureHeader)
	if err != nil {
		return VerifiedWebhook{}, err
	}
	tolerance := int64(WebhookToleranceSeconds)
	if input.ToleranceSeconds != nil {
		tolerance = *input.ToleranceSeconds
	}
	if tolerance < 0 {
		return VerifiedWebhook{}, errors.New("zoowork: webhook tolerance must be a non-negative number of seconds")
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}
	current := now.Unix()
	difference := uint64(max(current, timestamp)) - uint64(min(current, timestamp))
	if difference > uint64(tolerance) {
		return VerifiedWebhook{}, &WebhookError{WebhookTimestampOutOfWindow, fmt.Sprintf("%s is outside the %ds tolerance", WebhookTimestampHeader, tolerance)}
	}
	for _, key := range keys {
		expected := webhookMAC(eventID, rawTimestamp, input.RawBody, key)
		for _, signature := range signatures {
			if hmac.Equal(expected, signature) {
				return VerifiedWebhook{EventID: eventID, Timestamp: timestamp}, nil
			}
		}
	}
	return VerifiedWebhook{}, &WebhookError{WebhookSignatureMismatch, "no webhook signature matched the configured secrets"}
}

// UnwrapWebhook checks the signature before parsing the event envelope.
func UnwrapWebhook(input VerifyWebhookInput) (WebhookEvent, error) {
	if _, err := VerifyWebhookSignature(input); err != nil {
		return WebhookEvent{}, err
	}
	var row Object
	if !utf8.Valid(input.RawBody) || decodeJSON(input.RawBody, &row) != nil {
		return WebhookEvent{}, &WebhookError{WebhookInvalidPayload, "webhook body is not a valid JSON object"}
	}
	object, _ := row["object"].(string)
	id, validID := row["id"].(string)
	eventType, validEventType := row["type"].(string)
	createdAt, validCreatedAt := row["created_at"].(string)
	version, validVersion := eventInt(row["schema_version"])
	data := eventObject(row["data"])
	if object != "event" || !validID || !validEventType || !validCreatedAt || !validVersion || data == nil {
		return WebhookEvent{}, &WebhookError{WebhookInvalidPayload, "webhook body is not a webhook event envelope"}
	}
	for _, field := range []string{"object", "id", "type", "created_at", "schema_version", "data"} {
		delete(row, field)
	}
	return WebhookEvent{Object: object, ID: id, Type: eventType, CreatedAt: createdAt, SchemaVersion: version, Data: data, Extra: row}, nil
}

// SignWebhookInput supplies an event ID, timestamp in Unix seconds, and the bytes to sign.
// Secrets uses the same resolution rules as VerifyWebhookInput.
type SignWebhookInput struct {
	EventID   string
	Timestamp int64
	Body      []byte
	Secrets   []string
}

// SignWebhook creates Standard Webhooks signature headers for a body.
func SignWebhook(input SignWebhookInput) (http.Header, error) {
	if input.Timestamp < 0 || input.Timestamp > maxWebhookTimestamp {
		return nil, errors.New("zoowork: webhook timestamp must be a non-negative integer of unix seconds")
	}
	keys, err := webhookKeys(input.Secrets)
	if err != nil {
		return nil, err
	}
	timestamp := strconv.FormatInt(input.Timestamp, 10)
	entries := make([]string, 0, len(keys))
	for _, key := range keys {
		signature := webhookMAC(input.EventID, timestamp, input.Body, key)
		entries = append(entries, WebhookSignatureVersion+","+base64.StdEncoding.EncodeToString(signature))
	}
	headers := make(http.Header)
	headers.Set(WebhookIDHeader, input.EventID)
	headers.Set(WebhookTimestampHeader, timestamp)
	headers.Set(WebhookSignatureHeader, strings.Join(entries, " "))
	return headers, nil
}
