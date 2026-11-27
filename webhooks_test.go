package zoowork

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWebhookSharedVectors(t *testing.T) {
	fixture, err := os.ReadFile("testdata/webhook-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Vectors []struct {
			Name      string            `json:"name"`
			Secrets   []string          `json:"secrets"`
			EventID   string            `json:"event_id"`
			Timestamp int64             `json:"timestamp"`
			Body      string            `json:"body"`
			Expected  map[string]string `json:"expected"`
			Verify    []struct {
				Now    int64  `json:"now"`
				Result string `json:"result"`
			} `json:"verify"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(fixture, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			body := []byte(vector.Body)
			headers, err := SignWebhook(SignWebhookInput{
				EventID: vector.EventID, Timestamp: vector.Timestamp, Body: body, Secrets: vector.Secrets,
			})
			if err != nil || headers.Get(WebhookSignatureHeader) != vector.Expected[WebhookSignatureHeader] {
				t.Fatalf("sign vector did not match: %v", err)
			}
			for _, secret := range vector.Secrets {
				input := VerifyWebhookInput{
					Headers: headers, RawBody: body, Secrets: []string{secret}, Now: time.Unix(vector.Timestamp, 0),
				}
				if verified, err := VerifyWebhookSignature(input); err != nil || verified.EventID != vector.EventID || verified.Timestamp != vector.Timestamp {
					t.Fatalf("verified = %#v, %v", verified, err)
				}
				input.Secrets = []string{strings.TrimRight(secret, "=")}
				if _, err := VerifyWebhookSignature(input); err != nil {
					t.Fatalf("verify with unpadded key: %v", err)
				}
				for _, check := range vector.Verify {
					input.Now = time.Unix(check.Now, 0)
					_, err := VerifyWebhookSignature(input)
					if check.Result == "ok" {
						if err != nil {
							t.Fatal(err)
						}
					} else {
						var receive *WebhookError
						if !errors.As(err, &receive) || receive.Code != check.Result {
							t.Fatalf("expected %s, got %v", check.Result, err)
						}
					}
				}
			}
		})
	}
}

func TestUnwrapWebhookAuthenticatesBeforeParsing(t *testing.T) {
	t.Setenv(WebhookSecretEnv, "whsec_AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=")
	body := []byte(`{"object":"event","id":"whe_test","type":"future.unknown","schema_version":1.0,"created_at":"2026-01-02T00:00:00Z","future_envelope_field":"kept","data":{"agent_id":"agt_test","session_id":"api:session","run_id":"run_1","schedule_id":"heartbeat","unknown_future_field":true}}`)
	headers, err := SignWebhook(SignWebhookInput{EventID: "whe_test", Timestamp: 1000, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	input := VerifyWebhookInput{Headers: headers, Now: time.Unix(1000, 0), RawBody: body}
	event, err := UnwrapWebhook(input)
	if err != nil || IsKnownWebhookEventType(event.Type) || event.SchemaVersion != 1 ||
		event.AgentID() != "agt_test" || event.SessionID() != "api:session" ||
		event.RunID() != "run_1" || event.ScheduleID() != "heartbeat" || event.Data["unknown_future_field"] != true ||
		event.Extra["future_envelope_field"] != "kept" || len(event.Extra) != 1 {
		t.Fatalf("UnwrapWebhook = %#v, %v", event, err)
	}
	event.Extra["id"] = "ignored"
	encoded, err := json.Marshal(event)
	var rebuilt Object
	if err != nil || decodeJSON(encoded, &rebuilt) != nil ||
		rebuilt["future_envelope_field"] != "kept" || rebuilt["id"] != "whe_test" {
		t.Fatalf("marshaled envelope = %s, %v", encoded, err)
	}
	input.RawBody = []byte("invalid JSON")
	var expected *WebhookError
	if _, err := UnwrapWebhook(input); !errors.As(err, &expected) || expected.Code != WebhookSignatureMismatch {
		t.Fatalf("wrong error for unsigned and invalid payload: %v", err)
	}
	headers.Add(WebhookTimestampHeader, "1000")
	if _, err := UnwrapWebhook(input); !errors.As(err, &expected) || expected.Code != WebhookInvalidHeader {
		t.Fatalf("wrong error for duplicate headers: %v", err)
	}
}
