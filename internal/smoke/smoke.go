// Package smoke runs a short-lived Managed Agents integration and cleans up its resources.
package smoke

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	zoowork "github.com/SerendipityOneInc/zoowork-sdk-go"
)

func Run(ctx context.Context, client *zoowork.Client, output io.Writer) (err error) {
	model, err := selectModel(ctx, client)
	if err != nil {
		return err
	}
	runID := strings.ToLower(rand.Text())
	name := "go-sdk-quickstart-" + runID
	label := map[string]string{"sdk_e2e_run": runID}
	agent, err := client.CreateAgent(ctx, zoowork.Object{"resource": zoowork.Object{
		"name": name, "labels": label, "model": zoowork.Object{"primary": model, "max_tokens": 2048},
	}}, runID)
	agentID, _ := agent["agent_id"].(string)
	if agentID == "" {
		// A timed-out response may follow a successful write. Recover only the exact
		// Agent created for this run, without issuing a second creation request.
		var recoveryErr error
		agentID, recoveryErr = recoverAgent(ctx, client, name, label)
		err = errors.Join(err, recoveryErr)
		if agentID == "" {
			return fmt.Errorf("cannot confirm Agent creation for run %s: %w", runID, err)
		}
	}
	defer func() {
		if cleanupErr := cleanAgent(ctx, client, agentID); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("cleanup for Agent %s: %w", agentID, cleanupErr))
		}
	}()
	if err != nil {
		return err
	}
	if _, err = client.StartAgent(ctx, agentID); err != nil {
		return err
	}
	if _, err = client.WaitUntilRunning(ctx, agentID, zoowork.WaitOptions{}); err != nil {
		return err
	}
	session, err := client.CreateSession(ctx, agentID, zoowork.Object{
		"metadata": zoowork.Object{"source": "go-sdk-smoke", "run_id": runID},
	}, runID+"-session")
	if err != nil {
		return err
	}
	sessionID, _ := session["session_id"].(string)
	if sessionID == "" {
		return errors.New("create Session response is missing session_id")
	}
	defer func() {
		if deleteErr := clean(ctx, func(cleanup context.Context) error {
			return client.DeleteSession(cleanup, agentID, sessionID)
		}); deleteErr != nil {
			err = errors.Join(err, fmt.Errorf("cleanup for Session %s: %w", sessionID, deleteErr))
		}
	}()
	receipts, err := client.PostEvents(ctx, agentID, sessionID, []zoowork.Object{
		{"type": "user.message", "content": "Reply with the sum of 20 and 22. Do not call tools.", "idempotency_key": runID + "-message"},
	})
	if err != nil {
		return err
	}
	if len(receipts) == 0 || receipts[0]["accepted"] != true {
		return errors.New("ZooWork did not accept the message")
	}
	return verifyTurn(ctx, client, agentID, sessionID, output)
}

func selectModel(ctx context.Context, client *zoowork.Client) (string, error) {
	models, err := client.ListModels(ctx)
	if err != nil {
		return "", err
	}
	var first string
	for _, item := range models {
		name, _ := item["model"].(string)
		if name == "" || item["selectable"] == false {
			continue
		}
		if first == "" {
			first = name
		}
		defaults, _ := item["default_for"].([]any)
		for _, value := range defaults {
			if value == "model" {
				return name, nil
			}
		}
	}
	if first == "" {
		return "", errors.New("no selectable model in the ZooWork model catalog")
	}
	return first, nil
}

func recoverAgent(ctx context.Context, client *zoowork.Client, name string, label map[string]string) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	page, err := client.ListAgents(ctx, zoowork.AgentListOptions{Labels: label})
	if err != nil {
		return "", err
	}
	if page.Total != 1 || len(page.Data) != 1 {
		return "", errors.New("unique Agent for this run was not found")
	}
	row := page.Data[0]
	declared, _ := row["declared"].(map[string]any)
	labels, _ := declared["labels"].(map[string]any)
	id, _ := row["agent_id"].(string)
	if id == "" || declared["name"] != name || labels["sdk_e2e_run"] != label["sdk_e2e_run"] {
		return "", errors.New("Agent ownership for this run could not be confirmed")
	}
	return id, nil
}

func clean(ctx context.Context, action func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	err := action(ctx)
	var apiErr *zoowork.Error
	if errors.As(err, &apiErr) && apiErr.Status == 404 {
		return nil
	}
	return err
}

func cleanAgent(ctx context.Context, client *zoowork.Client, agentID string) error {
	stopErr := clean(ctx, func(cleanup context.Context) error {
		_, err := client.StopAgent(cleanup, agentID)
		return err
	})
	deleteErr := clean(ctx, func(cleanup context.Context) error {
		return client.DeleteAgent(cleanup, agentID)
	})
	confirmErr := clean(ctx, func(cleanup context.Context) error {
		if _, err := client.GetAgent(cleanup, agentID); err != nil {
			return err
		}
		return errors.New("deleted Agent is still available")
	})
	return errors.Join(stopErr, deleteErr, confirmErr)
}

func verifyTurn(ctx context.Context, client *zoowork.Client, agentID, sessionID string, output io.Writer) error {
	var reply strings.Builder
	status := ""
	for event, streamErr := range client.StreamEvents(ctx, agentID, sessionID, zoowork.StreamEventsOptions{}) {
		if streamErr != nil {
			return streamErr
		}
		reply.WriteString(zoowork.AssistantText(event))
		if zoowork.IsRunFinished(event) {
			status = zoowork.RunOutcome(event)
			break
		}
	}
	if status != "succeeded" {
		return fmt.Errorf("ZooWork turn did not succeed (status %q)", status)
	}
	visible := strings.TrimSpace(reply.String())
	if visible == "" {
		return errors.New("the event stream did not contain an assistant reply")
	}
	history, err := client.ListAllEvents(ctx, agentID, sessionID, zoowork.ListAllEventsOptions{})
	if err != nil {
		return err
	}
	var durable strings.Builder
	success := false
	for _, item := range history {
		durable.WriteString(zoowork.AssistantText(item))
		success = success || (zoowork.IsRunFinished(item) && zoowork.RunOutcome(item) == "succeeded")
	}
	if !success || strings.TrimSpace(durable.String()) != visible {
		return errors.New("durable Session history does not match the successful streamed turn")
	}
	_, err = fmt.Fprintln(output, visible)
	return err
}
