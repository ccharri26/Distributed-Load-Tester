package loadgen

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
)

// testServer wraps an httptest.Server with the handler and what the handler
// observed. Tests assert against observed to verify the generator built the
// request the spec described.
type testServer struct {
	*httptest.Server
	observed *observedRequest
}

type observedRequest struct {
	method string
	header http.Header
	body   string
}

func newTestServer(t *testing.T, status int) *testServer {
	t.Helper()

	obs := &observedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		obs.method = r.Method
		obs.header = r.Header.Clone()

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("server: read body: %v", err)
		}
		obs.body = string(body)

		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)

	return &testServer{Server: srv, observed: obs}
}

// newGenerator wires a Generator pointed at the test server using a spec
// that has the given method and optional headers/body. Only fields the test
// cares about are set; everything else uses the spec's zero values.
func newGenerator(t *testing.T, srv *testServer, method string, headers map[string]string, body string) *Generator {
	t.Helper()

	return NewGenerator(testplan.WorkerAssignment{
		TargetUrl: srv.URL,
		Method:    method,
		Headers:   headers,
		Body:      body,
	}, srv.Client())
}

func testGeneratorSendRequestSuccess(t *testing.T, method string) {
	t.Helper()

	const wantBody = "hello"
	headers := map[string]string{"X-Test-Header": "test-value"}
	srv := newTestServer(t, http.StatusCreated)

	g := newGenerator(t, srv, method, headers, wantBody)
	result := g.SendRequest(context.Background())

	assertNoError(t, result)
	assertSuccess(t, result, true)
	assertStatus(t, result, http.StatusCreated)
	assertDurationNonNegative(t, result)

	if got := srv.observed.method; got != method {
		t.Errorf("server saw method %q, want %q", got, method)
	}
	if got := srv.observed.header.Get("X-Test-Header"); got != "test-value" {
		t.Errorf("server saw X-Test-Header = %q, want %q", got, "test-value")
	}
	if got := srv.observed.body; got != wantBody {
		t.Errorf("server saw body = %q, want %q", got, wantBody)
	}
}

func TestGeneratorSendRequestSuccess_GET(t *testing.T) {
	testGeneratorSendRequestSuccess(t, http.MethodGet)
}

func TestGeneratorSendRequestSuccess_POST(t *testing.T) {
	testGeneratorSendRequestSuccess(t, http.MethodPost)
}

func TestGeneratorSendRequestSuccess_PUT(t *testing.T) {
	testGeneratorSendRequestSuccess(t, http.MethodPut)
}

func TestGeneratorSendRequestSuccess_PATCH(t *testing.T) {
	testGeneratorSendRequestSuccess(t, http.MethodPatch)
}

func TestGeneratorSendRequestSuccess_DELETE(t *testing.T) {
	testGeneratorSendRequestSuccess(t, http.MethodDelete)
}

func TestGeneratorSendRequestSuccess_HEAD(t *testing.T) {
	testGeneratorSendRequestSuccess(t, http.MethodHead)
}

func TestGeneratorSendRequestSuccess_OPTIONS(t *testing.T) {
	testGeneratorSendRequestSuccess(t, http.MethodOptions)
}

func TestGeneratorSendRequest_NonSuccessStatus(t *testing.T) {
	// Any 2xx is success and any other code is failure; cover both
	// ends plus a typical 4xx to lock the contract.
	cases := []struct {
		name       string
		statusCode int
		wantOK     bool
	}{
		{name: "200 OK", statusCode: http.StatusOK, wantOK: true},
		{name: "201 Created", statusCode: http.StatusCreated, wantOK: true},
		{name: "299 boundary", statusCode: 299, wantOK: true},
		{name: "300 redirect", statusCode: http.StatusMultipleChoices, wantOK: false},
		{name: "404 not found", statusCode: http.StatusNotFound, wantOK: false},
		{name: "500 server error", statusCode: http.StatusInternalServerError, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, tc.statusCode)
			g := newGenerator(t, srv, http.MethodGet, nil, "")

			result := g.SendRequest(context.Background())

			assertNoError(t, result)
			assertSuccess(t, result, tc.wantOK)
			assertStatus(t, result, tc.statusCode)
		})
	}
}

func TestGeneratorSendRequest_InvalidURL(t *testing.T) {
	// No server: the spec is built directly so http.NewRequestWithContext
	// fails before any network call.
	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl: "://not-a-url",
		Method:    http.MethodGet,
	}, http.DefaultClient)

	result := g.SendRequest(context.Background())

	if result.Err == nil {
		t.Fatal("SendRequest() error = nil, want an error for an invalid URL")
	}
	assertSuccess(t, result, false)
}

func TestGeneratorSendRequest_ContextCanceled(t *testing.T) {
	srv := newTestServer(t, http.StatusOK)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	g := newGenerator(t, srv, http.MethodGet, nil, "")
	result := g.SendRequest(ctx)

	if result.Err == nil {
		t.Fatal("SendRequest() error = nil, want context cancellation error")
	}
	if result.Success {
		t.Error("Success = true, want false for a canceled context")
	}
}

func TestGeneratorSendRequest_TransportError(t *testing.T) {
	wantErr := errors.New("connection failed")
	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl: "http://example.test",
		Method:    http.MethodGet,
	}, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, wantErr
	})})

	result := g.SendRequest(context.Background())

	if !errors.Is(result.Err, wantErr) {
		t.Errorf("error = %v, want %v", result.Err, wantErr)
	}
	assertSuccess(t, result, false)
	if result.StatusCode != 0 {
		t.Errorf("StatusCode = %d, want 0 when no response was received", result.StatusCode)
	}
	if result.Duration < 0 {
		t.Errorf("Duration = %v, want a non-negative duration", result.Duration)
	}
}

func TestGeneratorSendRequest_ResponseBodyReadError(t *testing.T) {
	wantErr := errors.New("body read failed")
	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl: "http://example.test",
		Method:    http.MethodGet,
	}, &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       errorReadCloser{err: wantErr},
			Request:    req,
		}, nil
	})})

	result := g.SendRequest(context.Background())

	if !errors.Is(result.Err, wantErr) {
		t.Errorf("error = %v, want %v", result.Err, wantErr)
	}
	assertSuccess(t, result, false)
	assertStatus(t, result, http.StatusOK)
	if result.Duration < 0 {
		t.Errorf("Duration = %v, want a non-negative duration", result.Duration)
	}
}

func TestGeneratorSendRequest_ContextTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl: server.URL,
		Method:    http.MethodGet,
	}, server.Client())
	result := g.SendRequest(ctx)

	if result.Err == nil {
		t.Fatal("SendRequest() error = nil, want a context timeout error")
	}
	if !errors.Is(result.Err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context deadline exceeded", result.Err)
	}
	assertSuccess(t, result, false)
}

func TestNewGenerator_NilClientPanics(t *testing.T) {
	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatal("NewGenerator() did not panic for a nil client")
		} else if recovered != "Invalid client passed into generator" {
			t.Errorf("NewGenerator() panic = %v, want %q", recovered, "Invalid client passed into generator")
		}
	}()

	NewGenerator(testplan.WorkerAssignment{}, nil)
}

func TestGeneratorRunTest_InvalidSpec(t *testing.T) {
	tests := []struct {
		name     string
		testSpec testplan.WorkerAssignment
		wantErr  string
	}{
		{
			name:     "zero RPS",
			testSpec: testplan.WorkerAssignment{WorkerRPS: 0, Duration: time.Second},
			wantErr:  "RPS is invalid",
		},
		{
			name:     "negative RPS",
			testSpec: testplan.WorkerAssignment{WorkerRPS: -1, Duration: time.Second},
			wantErr:  "RPS is invalid",
		},
		{
			name:     "zero duration",
			testSpec: testplan.WorkerAssignment{WorkerRPS: 1, Duration: testplan.Duration{}.Duration},
			wantErr:  "duration is invalid",
		},
		{
			name:     "negative duration",
			testSpec: testplan.WorkerAssignment{WorkerRPS: 1, Duration: testplan.Duration{Duration: -time.Second}.Duration},
			wantErr:  "duration is invalid",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewGenerator(tc.testSpec, http.DefaultClient)

			res, err := g.RunTest(context.Background())

			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("RunTest() error = %v, want %q", err, tc.wantErr)
			}
			if res != (testplan.WorkerResult{}) {
				t.Errorf("RunTest() result = %+v, want zero result", res)
			}
		})
	}
}

func TestGeneratorRunTest_CompletesAndAggregatesRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl:   server.URL,
		Method:      http.MethodGet,
		WorkerRPS:   20,
		Duration:    testplan.Duration{Duration: 260 * time.Millisecond}.Duration,
		Concurrency: 20,
	}, server.Client())

	testResult, err := g.RunTest(context.Background())

	if err != nil {
		t.Fatalf("RunTest() error = %v, want nil", err)
	}
	if testResult.ScheduledRequests == 0 {
		t.Fatal("ScheduledRequests = 0, want at least one scheduled request")
	}
	if testResult.StartedRequests != testResult.ScheduledRequests {
		t.Errorf("StartedRequests = %d, want it to match ScheduledRequests = %d",
			testResult.StartedRequests, testResult.ScheduledRequests)
	}
	if testResult.CompletedRequests != testResult.StartedRequests {
		t.Errorf("CompletedRequests = %d, want it to match StartedRequests = %d",
			testResult.CompletedRequests, testResult.StartedRequests)
	}
	if testResult.LateCompletedRequests != 0 {
		t.Errorf("LateCompletedRequests = %d, want 0 for prompt responses", testResult.LateCompletedRequests)
	}
	if testResult.SuccessfulRequests != testResult.CompletedRequests {
		t.Errorf("SuccessfulRequests = %d, want it to match CompletedRequests = %d",
			testResult.SuccessfulRequests, testResult.CompletedRequests)
	}
	if testResult.FailedRequests != 0 {
		t.Errorf("FailedRequests = %d, want 0", testResult.FailedRequests)
	}
	if testResult.MinRequestDuration < 0 ||
		testResult.AverageRequestDuration <= 0 ||
		testResult.MaxRequestDuration <= 0 ||
		testResult.MinRequestDuration > testResult.AverageRequestDuration ||
		testResult.AverageRequestDuration > testResult.MaxRequestDuration {
		t.Errorf("request duration testResult is empty or inconsistent: min=%v average=%v max=%v",
			testResult.MinRequestDuration, testResult.AverageRequestDuration, testResult.MaxRequestDuration)
	}
	if testResult.P50 < 0 || testResult.P95 < testResult.P50 || testResult.P99 < testResult.P95 {
		t.Errorf("latency percentiles are inconsistent: P50=%v P95=%v P99=%v",
			testResult.P50, testResult.P95, testResult.P99)
	}
}

func TestGeneratorRunTest_CountsHTTPFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl:   server.URL,
		Method:      http.MethodGet,
		WorkerRPS:   20,
		Duration:    testplan.Duration{Duration: 220 * time.Millisecond}.Duration,
		Concurrency: 20,
	}, server.Client())

	testResult, err := g.RunTest(context.Background())

	if err != nil {
		t.Fatalf("RunTest() error = %v, want nil", err)
	}
	if testResult.CompletedRequests == 0 {
		t.Fatal("CompletedRequests = 0, want at least one response")
	}
	if testResult.SuccessfulRequests != 0 {
		t.Errorf("SuccessfulRequests = %d, want 0 for HTTP %d responses",
			testResult.SuccessfulRequests, http.StatusServiceUnavailable)
	}
	if testResult.FailedRequests != testResult.CompletedRequests {
		t.Errorf("FailedRequests = %d, want it to match CompletedRequests = %d",
			testResult.FailedRequests, testResult.CompletedRequests)
	}
}

func TestGeneratorRunTest_PreCanceledContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("server received a request for a pre-canceled test")
	}))
	defer server.Close()

	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl:   server.URL,
		Method:      http.MethodGet,
		WorkerRPS:   100,
		Duration:    testplan.Duration{Duration: time.Second}.Duration,
		Concurrency: 20,
	}, server.Client())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	testResult, err := g.RunTest(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunTest() error = %v, want context.Canceled", err)
	}
	if testResult != (testplan.WorkerResult{}) {
		t.Errorf("RunTest() testResult = %+v, want zero testResult", testResult)
	}
}

func TestGeneratorRunTest_CancellationCompletesInFlightRequests(t *testing.T) {
	requestStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requestStarted <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl:   server.URL,
		Method:      http.MethodGet,
		WorkerRPS:   100,
		Duration:    testplan.Duration{Duration: 2 * time.Second}.Duration,
		Concurrency: 20,
	}, server.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resultCh := make(chan struct {
		testResult testplan.WorkerResult
		err        error
	}, 1)

	go func() {
		testResult, err := g.RunTest(ctx)
		resultCh <- struct {
			testResult testplan.WorkerResult
			err        error
		}{testResult: testResult, err: err}
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("timed out waiting for RunTest() to start a request")
	}
	cancel()

	var result struct {
		testResult testplan.WorkerResult
		err        error
	}
	select {
	case result = <-resultCh:
	case <-time.After(time.Second):
		t.Fatal("RunTest() did not return after its context was canceled")
	}

	if !errors.Is(result.err, context.Canceled) {
		t.Errorf("RunTest() error = %v, want context.Canceled", result.err)
	}
	if result.testResult.StartedRequests == 0 {
		t.Fatal("StartedRequests = 0, want an in-flight request")
	}
	if result.testResult.CompletedRequests != result.testResult.StartedRequests {
		t.Errorf("CompletedRequests = %d, want all %d started requests to complete",
			result.testResult.CompletedRequests, result.testResult.StartedRequests)
	}
	if result.testResult.FailedRequests != result.testResult.CompletedRequests {
		t.Errorf("FailedRequests = %d, want all canceled requests (%d) to fail",
			result.testResult.FailedRequests, result.testResult.CompletedRequests)
	}
	if result.testResult.SuccessfulRequests != 0 || result.testResult.LateCompletedRequests != 0 {
		t.Errorf("canceled test has unexpected success/late counts: %+v", result.testResult)
	}
}

func TestGeneratorRunTest_RecordsResponsesCompletedAfterDeadlineAsLate(t *testing.T) {
	releaseRequests := make(chan struct{})
	requestStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requestStarted <- struct{}{}:
		default:
		}
		<-releaseRequests
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl:   server.URL,
		Method:      http.MethodGet,
		WorkerRPS:   50,
		Duration:    testplan.Duration{Duration: 80 * time.Millisecond}.Duration,
		Concurrency: 20,
	}, server.Client())
	resultCh := make(chan struct {
		testResult testplan.WorkerResult
		err        error
	}, 1)

	go func() {
		testResult, err := g.RunTest(context.Background())
		resultCh <- struct {
			testResult testplan.WorkerResult
			err        error
		}{testResult: testResult, err: err}
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		close(releaseRequests)
		t.Fatal("timed out waiting for RunTest() to start a request")
	}
	time.Sleep(120 * time.Millisecond)
	close(releaseRequests)

	var result struct {
		testResult testplan.WorkerResult
		err        error
	}
	select {
	case result = <-resultCh:
	case <-time.After(time.Second):
		t.Fatal("RunTest() did not return after delayed requests were released")
	}

	if result.err != nil {
		t.Fatalf("RunTest() error = %v, want nil", result.err)
	}
	if result.testResult.ScheduledRequests == 0 {
		t.Fatal("ScheduledRequests = 0, want at least one scheduled request")
	}
	if result.testResult.LateCompletedRequests == 0 {
		t.Fatalf("LateCompletedRequests = 0, want delayed responses to be counted as late: %+v",
			result.testResult)
	}
	if result.testResult.CompletedRequests != 0 {
		t.Errorf("CompletedRequests = %d, want 0 because every response arrived after the deadline",
			result.testResult.CompletedRequests)
	}
	if result.testResult.SuccessfulRequests != result.testResult.LateCompletedRequests {
		t.Errorf("SuccessfulRequests = %d, want all late 200 responses (%d) to count as successful",
			result.testResult.SuccessfulRequests, result.testResult.LateCompletedRequests)
	}
	if result.testResult.MinRequestDuration != 0 ||
		result.testResult.MaxRequestDuration != 0 ||
		result.testResult.AverageRequestDuration != 0 ||
		result.testResult.P50 != 0 || result.testResult.P95 != 0 || result.testResult.P99 != 0 {
		t.Errorf("late responses should not contribute to latency metrics: %+v", result.testResult)
	}
}

func TestGeneratorRunTest_SkipsQueuedJobsAfterDeadline(t *testing.T) {
	releaseRequests := make(chan struct{})
	requestStarted := make(chan struct{}, 1)
	var serverRequests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverRequests.Add(1)
		select {
		case requestStarted <- struct{}{}:
		default:
		}
		<-releaseRequests
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// Concurrency is 1 while WorkerRPS is 100 over 80ms, so the scheduler
	// buffers multiple jobs before the single worker finishes the first request.
	g := NewGenerator(testplan.WorkerAssignment{
		TargetUrl:   server.URL,
		Method:      http.MethodGet,
		WorkerRPS:   100,
		Duration:    80 * time.Millisecond,
		Concurrency: 1,
	}, server.Client())

	resultCh := make(chan struct {
		testResult testplan.WorkerResult
		err        error
	}, 1)

	go func() {
		testResult, err := g.RunTest(context.Background())
		resultCh <- struct {
			testResult testplan.WorkerResult
			err        error
		}{testResult: testResult, err: err}
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		close(releaseRequests)
		t.Fatal("timed out waiting for RunTest() to start a request")
	}

	// Wait past the 80ms test deadline before releasing the in-flight request.
	time.Sleep(120 * time.Millisecond)
	close(releaseRequests)

	var result struct {
		testResult testplan.WorkerResult
		err        error
	}
	select {
	case result = <-resultCh:
	case <-time.After(time.Second):
		t.Fatal("RunTest() did not return after in-flight request was released")
	}

	if result.err != nil {
		t.Fatalf("RunTest() error = %v, want nil", result.err)
	}
	if got := serverRequests.Load(); got != 1 {
		t.Errorf("server received %d requests, want 1 (queued jobs should be skipped after deadline)", got)
	}
	if result.testResult.StartedRequests != 1 {
		t.Errorf("StartedRequests = %d, want 1", result.testResult.StartedRequests)
	}
	if result.testResult.LateCompletedRequests != 1 {
		t.Errorf("LateCompletedRequests = %d, want 1", result.testResult.LateCompletedRequests)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type errorReadCloser struct {
	err error
}

func (r errorReadCloser) Read([]byte) (int, error) {
	return 0, r.err
}

func (r errorReadCloser) Close() error {
	return nil
}

// --- assertion helpers --------------------------------------------------

func assertNoError(t *testing.T, r RequestResult) {
	t.Helper()
	if r.Err != nil {
		t.Fatalf("unexpected error: %v", r.Err)
	}
}

func assertSuccess(t *testing.T, r RequestResult, want bool) {
	t.Helper()
	if r.Success != want {
		t.Errorf("Success = %v, want %v", r.Success, want)
	}
}

func assertStatus(t *testing.T, r RequestResult, want int) {
	t.Helper()
	if r.StatusCode != want {
		t.Errorf("StatusCode = %d, want %d", r.StatusCode, want)
	}
}

func assertDurationNonNegative(t *testing.T, r RequestResult) {
	t.Helper()
	if r.Duration < 0 {
		t.Errorf("Duration = %v, want a non-negative duration", r.Duration)
	}
}
