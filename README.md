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
