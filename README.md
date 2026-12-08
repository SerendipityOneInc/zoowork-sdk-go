# ZooWork Go SDK

Go client for the [ZooWork Managed Agents API](https://zoowork.ai/docs/). Requires Go 1.26 or later and uses the Go standard library.

## Install

Run this from your Go module:

```bash
go get github.com/SerendipityOneInc/zoowork-sdk-go
```

Create a Project API key in [ZooWork Platform](https://platform.zoowork.ai) and set `ZOOWORK_API_KEY` on your backend. Configure organization billing and bind owner credentials. The SDK uses the public `/service/v1` endpoint. Set `ZOOWORK_BASE_URL` or `Config.BaseURL` to select another deployment.

```go
import zoowork "github.com/SerendipityOneInc/zoowork-sdk-go"

client, err := zoowork.NewClient(zoowork.Config{})
if err != nil {
    return err
}
defer client.CloseIdleConnections()
models, err := client.ListModels(ctx)
```

Run [the quickstart](examples/quickstart) with `go run ./examples/quickstart`. It creates a temporary Agent, starts it, sends one message, reads the event stream through `run.finished`, verifies durable event history, and cleans up the Session and Agent. This uses your Project's balance.

## API conventions

- Pass a `context.Context` to each operation. Deadline and cancellation cover both requests and streams.
- `zoowork.Object` carries open JSON objects with their original field names. Unknown response fields and explicit request nulls survive. Use `json.Number` for numeric fields in an `Object`. Methods with pagination or streaming controls take options structs or `url.Values` using the public query key names.
- Use `ListAgents` for a single numeric page, `IterAgentPages` for lazy pages, or `IterAgents` for lazy rows. Session lists and event history also accept opaque cursors.
- On a successful `PostEvents`, check each receipt's `accepted` flag. Save a streamed event's cursor only after you process it. Use that cursor to resume, and stop at the desired `run.finished` event. `ListAllEvents` walks durable history.
- Inspect `*zoowork.Error` with `errors.As`. `Type` and `Code` retain the server's exact error labels. `Retryable` describes the HTTP failure class. Writes require your own retry decision and a stable idempotency key where the API supports it.
- Vault management requires a Platform key and Vault availability on the account. Root Environment administration exposes the legacy Work-key API. Deprecated workspace file endpoints remain available where the deployment supports them.
- Channel methods (`ListChannels`, `AddChannel`, guided setup and the Feishu helpers) are deprecated. Messages on hosted chat channels do not pass through your backend. Connect the chat platform from your backend and create ordinary Sessions instead. See [Sessions from a chat platform](https://zoowork.ai/docs/en/build/sessions#chat-platforms).

- Read a file the Agent delivered to a Session with `ReadConversationAttachment`, passing the `attachment.created` event ID followed by `:0`, or a run output artifact's `conversation_attachment_id`. It works for every attachment: it downloads through a short-lived URL without sending your API key to the storage host, and where there is no URL (a Session created with isolation `session`, or a file delivered only to its Session), it reads the file through the API. `StreamConversationAttachment` returns the body as an `io.ReadCloser` for large files; close it. `GetConversationAttachmentURL` returns only the URL, for example to hand to a browser. The URL is a bearer credential. Where there is no URL, it returns a 409 `*zoowork.Error` whose `Type` is `attachment_stream_required`.

The SDK also covers Agent Build, sharing and installation, revision inspection, Session model settings, Skills, system prompts, approvals, custom tools, artifacts, conversation attachments, schedules, sandbox files and execution, database views, usage, balance, run output, webhooks and Vault. Use `go doc github.com/SerendipityOneInc/zoowork-sdk-go.Client` to inspect the installed client.

## Verify or release

See [the cross-language contract suite](internal/parity/README.md) for the capability checklist and local comparison steps. See [candidate verification and staging E2E](e2e/README.md) for the release process.
