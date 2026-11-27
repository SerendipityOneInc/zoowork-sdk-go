# Go SDK candidate verification

Run offline checks from the Go SDK root. Use the supported Go toolchain selected for the candidate.

```bash
go test -race ./...
go vet ./...
go build ./...
python3 e2e/check_candidate.py --ref HEAD
```

The last command packages the specified commit into a temporary Go module proxy and runs a separate Go project that installs it with `go get` and calls a loopback fixture. Omit `--ref HEAD` to validate the local checkout before committing. The consumer has its own module cache and depends on the candidate by version.

## Authorized staging validation

Obtain authorization before accessing staging. Use a staging Platform Project key and the distinct staging HTTPS `/service/v1` base URL. Provide them as `ZOOWORK_STAGING_API_KEY` and `ZOOWORK_STAGING_BASE_URL` through the operator's secret store. Keep the key out of shell arguments and logs. This test provisions an Agent and Session, runs a model turn, verifies the stream and durable history, and cleans up.

```bash
python3 e2e/check_candidate.py --ref HEAD --staging
```

The separate project executes the staging test from the installed candidate. Record its source commit, module version and staging result together. Repeat verification if the commit changes. Confirm TypeScript and Python release candidates cover the same public capabilities, using the [contract suite](../internal/parity/README.md), before scheduling a coordinated release.

## Publish an approved version

Go clients resolve Git tags as module versions. Once the checked source commit is approved for release, publish its semver tag and matching GitHub Release. Validate the tag from a fresh Go project using `go get github.com/SerendipityOneInc/zoowork-sdk-go@<tag>`. Check the resolved module version and public release notes. Ordinary CI runs with synthetic responses and read-only repository permissions.
