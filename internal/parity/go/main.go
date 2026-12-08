// Command go drives the Go SDK for the offline three-language contract suite.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"time"

	zoowork "github.com/SerendipityOneInc/zoowork-sdk-go"
)

type call struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args"`
	Helper bool              `json:"helper"`
}

var readerType = reflect.TypeFor[io.Reader]()
var readCloserType = reflect.TypeFor[io.ReadCloser]()
var errorType = reflect.TypeFor[error]()
var sessionEventType = reflect.TypeFor[zoowork.SessionEvent]()

var helpers = map[string]any{
	"NormalizeEvent": zoowork.NormalizeEvent, "IsRunFinished": zoowork.IsRunFinished,
	"RunOutcome": zoowork.RunOutcome, "MessageText": zoowork.MessageText,
	"AssistantText": zoowork.AssistantText, "ThinkingText": zoowork.ThinkingText,
	"ExtractToolCall": zoowork.ExtractToolCall, "ExtractCustomToolUse": zoowork.ExtractCustomToolUse,
	"ParseSSE": zoowork.ParseSSE, "VaultCredentialHealthState": zoowork.VaultCredentialHealthState,
	"VaultSessionErrorCode": zoowork.VaultSessionErrorCode, "IsVaultBetaUnavailable": zoowork.IsVaultBetaUnavailable,
	"DecodeWebhookSecret": zoowork.DecodeWebhookSecret, "SignWebhook": zoowork.SignWebhook,
	"VerifyWebhookSignature": zoowork.VerifyWebhookSignature, "UnwrapWebhook": zoowork.UnwrapWebhook,
	"IsKnownWebhookEventType": zoowork.IsKnownWebhookEventType, "KnownWebhookEvent": narrowWebhook,
	"WebhookAgentID": zoowork.WebhookEvent.AgentID, "WebhookSessionID": zoowork.WebhookEvent.SessionID,
	"WebhookRunID": zoowork.WebhookEvent.RunID, "WebhookScheduleID": zoowork.WebhookEvent.ScheduleID,
}

func narrowWebhook(event zoowork.WebhookEvent) *zoowork.WebhookEvent {
	known, ok := zoowork.KnownWebhookEvent(event)
	if !ok {
		return nil
	}
	return &known
}

func main() {
	client, err := zoowork.NewClient(zoowork.Config{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer client.CloseIdleConnections()
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	writer := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var input call
		if err := json.Unmarshal(scanner.Bytes(), &input); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		result, err := invoke(ctx, client, input)
		cancel()
		output := map[string]any{"result": result}
		if err != nil {
			output = map[string]any{"error": err.Error()}
			var apiError *zoowork.Error
			if errors.As(err, &apiError) {
				output["api_error"] = map[string]any{
					"status": apiError.Status, "type": apiError.Type, "code": apiError.Code,
					"retryable": apiError.Retryable, "request_id": apiError.RequestID,
				}
			}
			var webhookError *zoowork.WebhookError
			if errors.As(err, &webhookError) {
				output["webhook_error"] = webhookError.Code
			}
		}
		if err := writer.Encode(output); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func invoke(ctx context.Context, client *zoowork.Client, input call) (any, error) {
	method := reflect.ValueOf(client).MethodByName(input.Method)
	args := []reflect.Value{reflect.ValueOf(ctx)}
	if input.Method == "__capabilities__" {
		clientType := reflect.TypeOf(client)
		methods := []string{}
		for i := range clientType.NumMethod() {
			methods = append(methods, clientType.Method(i).Name)
		}
		return methods, nil
	}
	if input.Helper {
		method = reflect.ValueOf(helpers[input.Method])
		args = nil
	}
	if !method.IsValid() {
		return nil, fmt.Errorf("unknown Go SDK method %s", input.Method)
	}
	signature := method.Type()
	want := signature.NumIn() - len(args)
	if (!signature.IsVariadic() && want != len(input.Args)) || (signature.IsVariadic() && len(input.Args) < want-1) {
		return nil, fmt.Errorf("%s: want %d arguments, got %d", input.Method, want, len(input.Args))
	}
	offset := len(args)
	for index, raw := range input.Args {
		argIndex := index + offset
		t := signature.In(min(argIndex, signature.NumIn()-1))
		if signature.IsVariadic() && argIndex >= signature.NumIn()-1 {
			t = t.Elem()
		}
		if t == readerType {
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, err
			}
			args = append(args, reflect.ValueOf(strings.NewReader(value)))
			continue
		}
		if t == errorType {
			var value zoowork.Error
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, err
			}
			args = append(args, reflect.ValueOf(&value))
			continue
		}
		if t == sessionEventType {
			var value zoowork.Object
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, err
			}
			args = append(args, reflect.ValueOf(zoowork.NormalizeEvent(value)))
			continue
		}
		value := reflect.New(t)
		if err := json.Unmarshal(raw, value.Interface()); err != nil {
			return nil, fmt.Errorf("%s argument %d: %w", input.Method, index+1, err)
		}
		args = append(args, value.Elem())
	}
	out := method.Call(args)
	var result any
	for _, value := range out {
		switch {
		case value.Type() == errorType:
			if !value.IsNil() {
				return nil, value.Interface().(error)
			}
		case value.Kind() == reflect.Func:
			// SDK iterators use iter.Seq2[Value, error].
			items := []any{}
			var iterationError error
			yield := reflect.MakeFunc(value.Type().In(0), func(values []reflect.Value) []reflect.Value {
				if !values[1].IsNil() {
					iterationError = values[1].Interface().(error)
				} else {
					items = append(items, values[0].Interface())
				}
				return []reflect.Value{reflect.ValueOf(iterationError == nil)}
			})
			value.Call([]reflect.Value{yield})
			if iterationError != nil {
				return nil, iterationError
			}
			result = items
		case value.Type().Implements(readCloserType) && !value.IsNil():
			body := value.Interface().(io.ReadCloser)
			data, err := io.ReadAll(body)
			body.Close()
			if err != nil {
				return nil, err
			}
			result = data
		default:
			result = value.Interface()
		}
	}
	return result, nil
}
