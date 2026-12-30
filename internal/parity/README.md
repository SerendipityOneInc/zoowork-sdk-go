# Managed Agents capability parity

The suite exercises the same synthetic responses and public contract in Go, TypeScript and Python.
Its runtime inventory fails if an SDK adds a public client method without a case. Runtime-specific
HTTP client cleanup is covered by the respective SDK's own tests.

| Capability | Coverage |
| --- | --- |
| Models, Agents and assignments | Catalog shapes, lifecycle, desired-state readiness, numeric pagination, labels, and attached Skills |
| Tenant MCP registration | Registry lifecycle, revision guards, tool refresh, pagination, audit events, usage, and registered Agent references |
| Agent Build and revisions | Build creation, session and run reads, apply and confirmed rebuild, safe publishing, revision lists and diffs |
| Sharing and installation | Share link creation, listing and revocation, install preview and writes, cursor filters, installed Agent updates |
| Channels and system prompts | Manual configuration, guided setup, Feishu aliases, prompt inspection, preview, upgrade |
| Skills registry and Environments | ZIP form shape, scopes, versions, idempotency, Work-key Environment routes and encoded archive action |
| Sessions and events | History, listing filters, opaque and legacy cursors, receipt acceptance, SSE envelopes, replay and helper extraction |
| Session model settings | Model reads, optimistic version preconditions, model and thinking selection, omission and explicit null |
| Artifacts and sandbox | Ownership-scoped metadata and download URLs, workspace file bytes, schedules, exec and checksum-verified uploads through file storage or exec |
| Conversation attachments | Download URLs, keyless signed-URL reads, the isolated-Session content route, byte streams and the isolation error |
| Developer tools | Database, usage and balance, run output, approvals, custom tools, webhook endpoints and delivery operations |
| Vault | Management, credential revisions, binding revocation and offboarding, beta and health handling |
| Incoming webhooks and wire errors | Shared signature vectors, payload validation, event type and attribution helpers, unknown fields and stable server codes |

[HTTP cases](cases.py) cover methods, paths, keys, query options, request bodies and responses. The
helper cases exercise local parsing and signature handling. Names and result wrappers follow each
SDK's conventions. The runner normalizes those wrappers for comparison.

```bash
# Build the TypeScript checkout with its pinned Node and pnpm first.
# Install the Python checkout's runtime dependency (httpx) in the chosen Python environment.
python3 internal/parity/check.py \
  --typescript ../zoowork-sdk-typescript \
  --python ../zoowork-sdk-python \
  --python-bin ../zoowork-sdk-python/.venv/bin/python

# Print the capability-to-method checklist as tab-separated values.
python3 internal/parity/check.py --list
```

Point the runner at the actual PR checkouts when changes span the three SDKs. TypeScript loads
that checkout's built `dist`; Python reads its `src` using the selected interpreter. Use Node 22+
and Go 1.26+. The runner starts a loopback server with a synthetic key. Run each SDK's own unit
and build checks alongside this suite.
