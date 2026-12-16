package loadgen

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
)

type Generator struct {
	assignment testplan.WorkerAssignment
	client     *http.Client
}

type RequestResult struct {
	Success    bool
	StatusCode int
	Duration   time.Duration
	Err        error
}

func NewGenerator(workerAssignment testplan.WorkerAssignment, testClient *http.Client) *Generator {
	if testClient == nil {
		panic("Invalid client passed into generator")
	}

	return &Generator{
		assignment: workerAssignment,
		client:     testClient,
	}
}

func (g *Generator) RunTest(ctx context.Context) (testplan.WorkerResult, error) {
	if g.assignment.WorkerRPS <= 0 {
		return testplan.WorkerResult{}, errors.New("RPS is invalid")
	}

	if g.assignment.Duration <= 0 {
		return testplan.WorkerResult{}, errors.New("duration is invalid")
	}

	if g.assignment.Concurrency <= 0 {
		return testplan.WorkerResult{}, errors.New("concurrency is invalid")
	}

	collector := Collector{}

	interval := (1 * time.Second) / time.Duration(g.assignment.WorkerRPS)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	deadlineAt := time.Now().Add(g.assignment.Duration)
	deadline := time.NewTimer(g.assignment.Duration)

	var wg sync.WaitGroup

	maxJobs := int(g.assignment.Duration/interval) + 1
	jobs := make(chan struct{}, maxJobs)

	results := make(chan RequestResult)
	collectorDone := make(chan struct{})

	// drain the results channel so workers are not blocked
	go func() {
		defer close(collectorDone)
		for result := range results {
			if time.Now().Before(deadlineAt) {
				collector.RecordResult(result)
			} else {
				collector.RecordLateResult(result)
			}
		}
	}()

	for i := 0; i < g.assignment.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()

			for {
				select {
				case <-ctx.Done():
					return

				case _, ok := <-jobs:
					if !ok {
						return
					}

					if ctx.Err() != nil {
						return
					}

					if !time.Now().Before(deadlineAt) {
						return
					}

					collector.RecordStart()
					result := g.SendRequest(ctx)
					results <- result
				}
			}
		}()
	}

	// Feed jobs at the specified rate
	runErr := error(nil)

scheduleLoop:
	for {
		select {
		case <-ctx.Done():
			runErr = ctx.Err()
			break scheduleLoop

		case <-deadline.C:
			break scheduleLoop

		case <-ticker.C:
			if !time.Now().Before(deadlineAt) {
				break scheduleLoop
			}

			select {
			case <-ctx.Done():
				runErr = ctx.Err()
				break scheduleLoop

			case <-deadline.C:
				break scheduleLoop

			case jobs <- struct{}{}:
			}
		}
	}

	close(jobs)
	wg.Wait()
	close(results)
	<-collectorDone

	collector.CompileResults()
	return collector.testResult, runErr
}

func (g *Generator) SendRequest(ctx context.Context) RequestResult {
	req, err := http.NewRequestWithContext(ctx, g.assignment.Method, g.assignment.TargetUrl, strings.NewReader(g.assignment.Body))
	if err != nil {
		return RequestResult{
			Success:  false,
			Err:      err,
			Duration: -1 * time.Second,
		}
	}

	for key, value := range g.assignment.Headers {
		req.Header.Set(key, value)
	}

	start := time.Now()
	response, err := g.client.Do(req)
	if err != nil {
		return RequestResult{
			Success:  false,
			Err:      err,
			Duration: time.Since(start),
		}
	}

	defer func() { _ = response.Body.Close() }()

	_, err = io.Copy(io.Discard, response.Body)
	if err != nil {
		return RequestResult{
			Success:    false,
			StatusCode: response.StatusCode,
			Duration:   time.Since(start),
			Err:        err,
		}
	}
	end := time.Now()

	success := response.StatusCode >= 200 && response.StatusCode < 300

	return RequestResult{
		Success:    success,
		StatusCode: response.StatusCode,
		Duration:   end.Sub(start),
		Err:        nil,
	}
}
