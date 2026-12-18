//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ccharri26/Distributed-Load-Tester/internal/orchestrator"
	"github.com/ccharri26/Distributed-Load-Tester/internal/provisioner"
	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
	"github.com/moby/moby/client"
)

const workerImage = "load-tester-worker:test"

func TestMain(m *testing.M) {
	if err := checkDockerAndWorkerImage(); err != nil {
		fmt.Fprintf(os.Stderr, "integration tests unavailable: %v\n", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

type requestCapture struct {
	mu     sync.Mutex
	count  int
	method string
	header string
	body   string
}

func (c *requestCapture) handler(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	c.mu.Lock()
	c.count++
	c.method = r.Method
	c.header = r.Header.Get("X-Integration-Test")
	c.body = string(body)
	c.mu.Unlock()

	w.WriteHeader(http.StatusCreated)
}

func (c *requestCapture) snapshot() (int, string, string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count, c.method, c.header, c.body
}

func checkDockerAndWorkerImage() error {
	dockerClient, err := client.New(client.FromEnv)
	if err != nil {
		return fmt.Errorf("create Docker client: %w", err)
	}
	defer func() { _ = dockerClient.Close() }()

	if _, err := dockerClient.Ping(context.Background(), client.PingOptions{}); err != nil {
		return fmt.Errorf("Docker daemon is unavailable: %w", err)
	}
	if _, err := dockerClient.ImageInspect(context.Background(), workerImage); err != nil {
		return fmt.Errorf("worker image %q is unavailable; build it with docker build -f dockerfile -t %s .: %w", workerImage, workerImage, err)
	}
	return nil
}

func newHostTestServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()

	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen on 0.0.0.0:0: %v", err)
	}

	server := httptest.NewUnstartedServer(handler)
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func hostDockerURL(server *httptest.Server) string {
	port := server.Listener.Addr().(*net.TCPAddr).Port
	return fmt.Sprintf("http://host.docker.internal:%d", port)
}

func newProvisioner(t *testing.T) *provisioner.DockerProvisioner {
	t.Helper()
	p, err := provisioner.NewDocker(workerImage)
	if err != nil {
		t.Fatalf("create Docker provisioner: %v", err)
	}
	return p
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

func TestDockerProvisionerRunWorker_ReachesHostServer(t *testing.T) {
	capture := &requestCapture{}
	server := newHostTestServer(t, http.HandlerFunc(capture.handler))
	before := countWorkerContainers(t)
	t.Cleanup(func() { assertWorkerContainersCleaned(t, before) })

	assignment := testplan.WorkerAssignment{
		WorkerID:    "integration-worker-1",
		WorkerRPS:   2,
		TargetUrl:   hostDockerURL(server),
		Method:      http.MethodPost,
		Headers:     map[string]string{"X-Integration-Test": "present"},
		Body:        "integration-body",
		Duration:    2 * time.Second,
		Concurrency: 1,
	}

	result, err := newProvisioner(t).RunWorker(context.Background(), assignment)
	if err != nil {
		t.Fatalf("run worker: %v", err)
	}
	if result.WorkerID != assignment.WorkerID {
		t.Errorf("WorkerID = %q, want %q", result.WorkerID, assignment.WorkerID)
	}
	if result.StartedRequests == 0 || result.SuccessfulRequests == 0 {
		t.Fatalf("worker recorded no successful requests: %+v", result)
	}

	_, receivedMethod, receivedHeader, receivedBody := capture.snapshot()
	if receivedMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", receivedMethod)
	}
	if receivedHeader != "present" {
		t.Errorf("header = %q, want present", receivedHeader)
	}
	if receivedBody != "integration-body" {
		t.Errorf("body = %q, want integration-body", receivedBody)
	}
}

func TestOrchestratorRun_ExecutesMultipleRealWorkers(t *testing.T) {
	capture := &requestCapture{}
	server := newHostTestServer(t, http.HandlerFunc(capture.handler))
	before := countWorkerContainers(t)
	t.Cleanup(func() { assertWorkerContainersCleaned(t, before) })

	specPath := filepath.Join(t.TempDir(), "integration-spec.json")
	spec := fmt.Sprintf(`{"id":"integration","target_url":%q,"duration":"1s","rps":4,"concurrency":2,"workers":2}`, hostDockerURL(server))
	if err := os.WriteFile(specPath, []byte(spec), 0o600); err != nil {
		t.Fatalf("write integration spec: %v", err)
	}

	results, err := orchestrator.New(newProvisioner(t)).Run(context.Background(), specPath)
	if err != nil {
		t.Fatalf("run orchestrator: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d worker results, want 2", len(results))
	}
	for i, result := range results {
		if result.WorkerID != fmt.Sprintf("worker-%d", i+1) {
			t.Errorf("result %d WorkerID = %q", i, result.WorkerID)
		}
		if result.StartedRequests == 0 || result.SuccessfulRequests == 0 {
			t.Errorf("result %d has no successful requests: %+v", i, result)
		}
	}
	count, _, _, _ := capture.snapshot()
	if count == 0 {
		t.Fatal("target received no requests")
	}
}

func TestDockerProvisionerRunWorker_ReportsFailedResponses(t *testing.T) {
	count := 0
	var mu sync.Mutex
	server := newHostTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		count++
		mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	before := countWorkerContainers(t)
	t.Cleanup(func() { assertWorkerContainersCleaned(t, before) })

	result, err := newProvisioner(t).RunWorker(context.Background(), testplan.WorkerAssignment{
		WorkerID:    "integration-failed-response",
		WorkerRPS:   2,
		TargetUrl:   hostDockerURL(server),
		Method:      http.MethodGet,
		Duration:    2 * time.Second,
		Concurrency: 1,
	})
	if err != nil {
		t.Fatalf("run worker: %v", err)
	}
	mu.Lock()
	if count == 0 {
		t.Fatalf("requests failed to reach server")
	}
	mu.Unlock()
	if result.FailedRequests == 0 {
		t.Fatalf("FailedRequests = 0, want failed HTTP responses: %+v", result)
	}
	if result.SuccessfulRequests != 0 {
		t.Errorf("SuccessfulRequests = %d, want 0", result.SuccessfulRequests)
	}
}

func TestDockerProvisionerRunWorker_InvalidAssignmentCleansUpContainer(t *testing.T) {
	before := countWorkerContainers(t)
	_, err := newProvisioner(t).RunWorker(context.Background(), testplan.WorkerAssignment{
		WorkerID:  "integration-invalid-worker",
		WorkerRPS: 0,
		Duration:  time.Second,
	})
	if err == nil {
		t.Fatal("RunWorker() error = nil, want worker failure")
	}
	if !strings.Contains(err.Error(), "worker") {
		t.Errorf("error = %q, want worker context", err)
	}
	assertWorkerContainersCleaned(t, before)
}
