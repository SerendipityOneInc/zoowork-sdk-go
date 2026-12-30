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

The SDK also covers Agent Build, sharing and installation, revision inspection, Session model settings, Skills, system prompts, approvals, custom tools, artifacts, conversation attachments, schedules, sandbox files and execution, database views, usage, balance, run output, webhooks and Vault. Use `go doc github.com/SerendipityOneInc/zoowork-sdk-go.Client` to inspect the installed client.

## Tenant MCP registration

Use `CreateMCPServer` with a Project API key to register a public HTTPS MCP endpoint as a
draft. Pass its `revision` to `EnableMCPServer`, then poll `GetMCPServer` until the
registration is active or reports `last_error`. The registry is scoped to the key's project
and is available to every Platform project. Raw tool names use 1–44 ASCII letters, digits,
underscores, or hyphens.

Use the active registration's `server_id` in the Agent's `resource.mcp`:

```go
agent, err := client.CreateAgent(ctx, zoowork.Object{
    "resource": zoowork.Object{
        "name": "Orders",
        "mcp": []zoowork.RegisteredMCPReference{{ServerID: serverID}},
    },
}, "")
```

`GetMCPUsage` reports calls, errors and latency for the project's registered servers. Its query
accepts `start_date`, `end_date`, `server_id`, `agent_id` and `group_by` (`day` by default,
`server`, `tool` or `agent`). Dates are UTC and inclusive, up to 90 days; the default is the last
30. Use it for monitoring, not for billing or reconciliation.

For page reads, pass the returned `next_cursor` back unchanged. A null cursor marks the
last page. The registry methods return `zoowork.Object` values with the fields described
in the [project MCP registration API](https://zoowork.ai/docs/en/api/agents#registered-mcp).

## Upload a file into the sandbox

`UploadFile` copies an `io.Reader` into the Agent's sandbox and verifies the SHA-256 there before
the file appears at its path. A relative path resolves against `/workspace`. It needs an
agent-scope sandbox.

Inside `/workspace`, the content is read into memory and can be up to 256 MiB. Paths containing
`..` and targets that are symlinks or directories are rejected. Overwriting a file keeps its
permissions, and a file that already has the same content is not rewritten. The bytes go to file
storage through a signed URL, without your API key, so your network must allow HTTPS to the storage
host as well as to the API. The SDK then tries to delete that temporary copy. A failed delete does
not change the upload's outcome, and the copy may stay in your project. If the connection is lost
during the last step, the file may already be in place: check it before uploading again.

An absolute path outside `/workspace`, such as `/tmp/report.pdf`, is sent through `Exec` about
72 KB per call instead, so it suits files up to a few megabytes.

## Files the Agent delivered to a Session

The Agent delivers files with `deliver_files` (`artifact_publish` for the Artifact library on
legacy deployments). Start with `GetRunOutput`. Use `conversation_attachment_id` for Session-only
files and files forwarded from another Agent. If it is absent and `artifact_id` contains an
`art_…` ID, call `DownloadArtifact` and fetch the returned URL without the API key. Skip entries
with neither ID.

If you start from events, use an `attachment.created` event ID followed by `:0` only for an
event-derived attachment visible to the receiving Session. The event list can include
`deliveryIntent: "session_result"` or `"none"` entries that the conversation attachment routes
cannot read. For ordinary shared files that were not forwarded, the timeline normally carries an
`art_…` ID. Read those files through the Artifact library.

`ReadConversationAttachment` reads the bytes and `StreamConversationAttachment` returns an
`io.ReadCloser` that the caller must close. Both try the download URL first and fetch it without
the API key. If the server responds with `409 attachment_stream_required`, they read the bytes
through the API. `GetConversationAttachmentURL` returns download metadata with a bearer URL.
Anyone holding the valid URL can read the file. The method returns a `*zoowork.Error` with that
status and type when the attachment requires streaming.

## Verify or release

See [the cross-language contract suite](internal/parity/README.md) for the capability checklist and local comparison steps. See [candidate verification and staging E2E](e2e/README.md) for the release process.
