//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/ccharri26/Distributed-Load-Tester/internal/provisioner"
	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
	"github.com/moby/moby/client"
)

const (
	workerImage         = "load-tester-worker:test"
	nginxImage          = "nginx:alpine"
	targetContainerName = "load-test-e2e-target"
	targetHealthURL     = "http://127.0.0.1:8080/"
)

var (
	repoRoot        string
	orchestratorBin string
)

func TestMain(m *testing.M) {
	var err error
	repoRoot, err = findRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "locate repo root: %v\n", err)
		os.Exit(1)
	}

	if err := checkDocker(); err != nil {
		fmt.Fprintf(os.Stderr, "e2e tests unavailable: %v\n", err)
		os.Exit(1)
	}

	if os.Getenv("E2E_SKIP_BUILD") != "1" {
		if err := buildWorkerImage(repoRoot); err != nil {
			fmt.Fprintf(os.Stderr, "build worker image: %v\n", err)
			os.Exit(1)
		}
	}

	tmpDir, err := os.MkdirTemp("", "load-tester-e2e-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	orchestratorBin, err = buildOrchestrator(repoRoot, tmpDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "build orchestrator binary: %v\n", err)
		os.Exit(1)
	}

	// Ensure container cleanup even if the test process receives an interrupt signal.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		_ = removeContainer(targetContainerName)
		os.Exit(1)
	}()

	code := m.Run()
	_ = removeContainer(targetContainerName)
	os.Exit(code)
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found")
		}
		dir = parent
	}
}

func checkDocker() error {
	dockerClient, err := client.New(client.FromEnv)
	if err != nil {
		return fmt.Errorf("create Docker client: %w", err)
	}
	defer func() { _ = dockerClient.Close() }()

	if _, err := dockerClient.Ping(context.Background(), client.PingOptions{}); err != nil {
		return fmt.Errorf("Docker daemon is unavailable: %w", err)
	}
	return nil
}

func buildWorkerImage(root string) error {
	cmd := exec.Command("docker", "build", "-f", "dockerfile", "-t", workerImage, ".")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w\n%s", err, string(out))
	}
	return nil
}

func buildOrchestrator(root, outDir string) (string, error) {
	binName := "orchestrator"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(outDir, binName)
	cmd := exec.Command("go", "build", "-o", binPath, ".")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w\n%s", err, string(out))
	}
	return binPath, nil
}

func removeContainer(name string) error {
	cmd := exec.Command("docker", "rm", "-f", name)
	_, err := cmd.CombinedOutput()
	return err
}

func startNginxTarget(t *testing.T) {
	t.Helper()

	_ = removeContainer(targetContainerName)
	t.Cleanup(func() {
		_ = removeContainer(targetContainerName)
	})

	cmd := exec.Command("docker", "run", "-d", "--rm", "--name", targetContainerName, "-p", "8080:80", nginxImage)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("start nginx target container: %v\n%s", err, string(out))
	}

	httpClient := &http.Client{Timeout: 1 * time.Second}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := httpClient.Get(targetHealthURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("nginx target at %s did not become ready in time", targetHealthURL)
}

func countWorkerContainers(t *testing.T) int {
	t.Helper()
	dockerClient, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatalf("create Docker client: %v", err)
	}
	defer func() { _ = dockerClient.Close() }()

	containers, err := dockerClient.ContainerList(context.Background(), client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", provisioner.WorkerContainerLabel),
	})
	if err != nil {
		t.Fatalf("list worker containers: %v", err)
	}
	return len(containers.Items)
}

func assertWorkerContainersCleaned(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if got := countWorkerContainers(t); got <= before {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("worker containers were not cleaned up: %d remain; want at most %d", countWorkerContainers(t), before)
}

func runOrchestratorCLI(t *testing.T, specPath string) ([]testplan.WorkerResult, string, error) {
	t.Helper()
	cmd := exec.Command(orchestratorBin, "-spec", specPath, "-json")
	cmd.Dir = repoRoot

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		return nil, stderr.String(), err
	}

	var results []testplan.WorkerResult
	if decodeErr := json.Unmarshal(stdout.Bytes(), &results); decodeErr != nil {
		t.Fatalf("decode orchestrator JSON output: %v\nstdout:\n%s\nstderr:\n%s", decodeErr, stdout.String(), stderr.String())
	}
	return results, stderr.String(), nil
}

func assertPassingResults(t *testing.T, results []testplan.WorkerResult, wantWorkers int) {
	t.Helper()
	if len(results) != wantWorkers {
		t.Fatalf("got %d worker results, want %d", len(results), wantWorkers)
	}
	for i, res := range results {
		wantID := fmt.Sprintf("worker-%d", i+1)
		if res.WorkerID != wantID {
			t.Errorf("result[%d].WorkerID = %q, want %q", i, res.WorkerID, wantID)
		}
		if res.StartedRequests <= 0 {
			t.Errorf("result[%d].StartedRequests = %d, want > 0", i, res.StartedRequests)
		}
		if res.SuccessfulRequests <= 0 {
			t.Errorf("result[%d].SuccessfulRequests = %d, want > 0", i, res.SuccessfulRequests)
		}
		if res.FailedRequests != 0 {
			t.Errorf("result[%d].FailedRequests = %d, want 0", i, res.FailedRequests)
		}
		if res.MinRequestDuration <= 0 {
			t.Errorf("result[%d].MinRequestDuration = %v, want > 0", i, res.MinRequestDuration)
		}
		if res.MaxRequestDuration < res.AverageRequestDuration || res.AverageRequestDuration < res.MinRequestDuration {
			t.Errorf("result[%d] latency ordering invalid: min=%v avg=%v max=%v", i, res.MinRequestDuration, res.AverageRequestDuration, res.MaxRequestDuration)
		}
		if res.P99 < res.P95 || res.P95 < res.P50 {
			t.Errorf("result[%d] percentile ordering invalid: p50=%v p95=%v p99=%v", i, res.P50, res.P95, res.P99)
		}
	}
}

func TestE2E_StandardRun(t *testing.T) {
	before := countWorkerContainers(t)
	t.Cleanup(func() { assertWorkerContainersCleaned(t, before) })
	startNginxTarget(t)

	results, stderr, err := runOrchestratorCLI(t, filepath.Join("test-specs", "standard_run.json"))
	if err != nil {
		t.Fatalf("orchestrator failed: %v\nstderr:\n%s", err, stderr)
	}
	assertPassingResults(t, results, 3)
}

func TestE2E_UnevenSplit(t *testing.T) {
	before := countWorkerContainers(t)
	t.Cleanup(func() { assertWorkerContainersCleaned(t, before) })
	startNginxTarget(t)

	results, stderr, err := runOrchestratorCLI(t, filepath.Join("test-specs", "uneven_split.json"))
	if err != nil {
		t.Fatalf("orchestrator failed: %v\nstderr:\n%s", err, stderr)
	}
	assertPassingResults(t, results, 3)

	totalStarted := 0
	for _, res := range results {
		totalStarted += res.StartedRequests
	}
	if totalStarted < 10 {
		t.Errorf("total StartedRequests = %d, want >= 10 for 10 RPS over 3s", totalStarted)
	}
}

func TestE2E_ExpectedFail(t *testing.T) {
	before := countWorkerContainers(t)
	t.Cleanup(func() { assertWorkerContainersCleaned(t, before) })
	startNginxTarget(t)

	results, stderr, err := runOrchestratorCLI(t, filepath.Join("test-specs", "expected_fail.json"))
	if err != nil {
		t.Fatalf("orchestrator failed: %v\nstderr:\n%s", err, stderr)
	}
	if len(results) != 2 {
		t.Fatalf("got %d worker results, want 2", len(results))
	}
	for i, res := range results {
		if res.StartedRequests <= 0 {
			t.Errorf("result[%d].StartedRequests = %d, want > 0", i, res.StartedRequests)
		}
		if res.FailedRequests <= 0 {
			t.Errorf("result[%d].FailedRequests = %d, want > 0 (expected nginx 405 on POST)", i, res.FailedRequests)
		}
		if res.SuccessfulRequests != 0 {
			t.Errorf("result[%d].SuccessfulRequests = %d, want 0", i, res.SuccessfulRequests)
		}
	}
}

func TestE2E_InvalidSpecCleansUpContainers(t *testing.T) {
	before := countWorkerContainers(t)
	t.Cleanup(func() { assertWorkerContainersCleaned(t, before) })
	startNginxTarget(t)

	invalidSpec := filepath.Join(t.TempDir(), "invalid.json")
	if err := os.WriteFile(invalidSpec, []byte(`{"id":"invalid","target_url":"http://host.docker.internal:8080/","duration":"2s","rps":1,"workers":3}`), 0o600); err != nil {
		t.Fatalf("write invalid spec: %v", err)
	}

	_, _, err := runOrchestratorCLI(t, invalidSpec)
	if err == nil {
		t.Fatal("expected orchestrator to fail for rps < workers, but it succeeded")
	}
}
