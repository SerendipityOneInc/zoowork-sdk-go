# ZooWork Go SDK

This module implements the public ZooWork Managed Agents API. Keep its public capabilities and behavior aligned with the TypeScript and Python SDKs and use the public gateway contract to resolve differences. Preserve opaque identifiers, exact server error codes, explicit nulls in write bodies, and unknown response fields.

Use the Go standard library. Keep the minimum Go version in go.mod, CI and the README aligned. Run go test -race ./..., go vet ./... and go build ./... before committing. The cross-language contract suite and regular CI use synthetic offline responses.

Keep API keys, staging credentials, private payloads and recorded customer data out of the repository. Live staging tests under e2e/ and releases require separate authorization. Never publish a tag, bump a release version, or deploy as part of ordinary SDK development.
