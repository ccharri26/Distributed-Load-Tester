# Distributed-Load-Tester

## Testing

Run unit tests with:

```powershell
go test ./...
```

Docker integration tests require a running Docker daemon. On Windows, use a
stable test executable so Windows Firewall does not prompt for every temporary
`go test` binary:

```powershell
docker build -f dockerfile -t load-tester-worker:test .

go test -tags=integration -c `
  -o .test-bin\integration.test.exe `
  ./internal/integration

& ".\.test-bin\integration.test.exe" "-test.v"
```

Rebuild the Docker image when the Dockerfile, worker entrypoint, or its
dependencies (such as `internal/loadgen` or `internal/testplan`) change. Rebuild
the test executable when the integration-test code or any of its compiled
dependencies (such as `internal/provisioner`, `internal/orchestrator`, or
`internal/testplan`) change. Otherwise, rerun the final command only.

The integration tests use a host HTTP server bound to IPv4 `0.0.0.0:0` and
reach it from workers through `host.docker.internal`. IPv6 is intentionally
not covered yet.

### End-to-End (E2E) Tests

The E2E suite (`e2e/e2e_test.go`) requires a running Docker daemon. From a clean
workspace it builds the `load-tester-worker:test` image, compiles the
orchestrator binary, starts an `nginx:alpine` target container on port `8080`,
executes the specs in `test-specs/`, asserts the `WorkerResult` JSON output,
and cleans up all containers.

Run on Linux/macOS:

```bash
go test -tags=e2e -count=1 -v ./e2e/...
```

On Windows, compile a stable test binary in `.test-bin\` to avoid repeated
Windows Firewall prompts:

```powershell
go test -tags=e2e -c `
  -o .test-bin\e2e.test.exe `
  ./e2e

& ".\.test-bin\e2e.test.exe" "-test.v"
```

Set `E2E_SKIP_BUILD=1` to skip rebuilding `load-tester-worker:test` when the
worker image is already up to date.

You can also run the orchestrator CLI directly against any spec:

```powershell
go run . -spec test-specs/standard_run.json -json
```
