// Package orchestrator coordinates a load-test run
package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
)

type Orchestrator struct {
	provisioner WorkerProvisioner
}

func New(provisioner WorkerProvisioner) Orchestrator {
	return Orchestrator{provisioner: provisioner}
}

// LoadTestSpec reads a JSON file and uses shared test spec package to validate
func (Orchestrator) LoadTestSpec(ctx context.Context, path string) (*testplan.Spec, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read test spec %q: %w", path, err)
	}
	return testplan.Parse(data)
}

// CreateWorkerAssignments - distributes the RPS evenly with remainder given to the earliest created workers
func (Orchestrator) CreateWorkerAssignments(testSpec testplan.Spec) ([]testplan.WorkerAssignment, error) {
	if err := testSpec.Validate(); err != nil {
		return nil, err
	}

	assignments := make([]testplan.WorkerAssignment, testSpec.NumberOfWorkers)
	if testSpec.RPS < testSpec.NumberOfWorkers {
		return nil, fmt.Errorf("RPS must be greater than the number of workers")
	} // log error for now but possibly find a better way to handle this case
	// Possibly if the RPS is less than the number of workers, default to one worker?
	baseRPS := testSpec.RPS / testSpec.NumberOfWorkers
	remainder := testSpec.RPS % testSpec.NumberOfWorkers

	for index := range assignments {
		workerRPS := baseRPS
		if index < remainder {
			workerRPS++
		}

		workerSpec := testSpec
		workerSpec.RPS = workerRPS
		assignments[index] = testplan.WorkerAssignment{
			WorkerID:    fmt.Sprintf("worker-%d", index+1),
			WorkerRPS:   workerSpec.RPS,
			TargetUrl:   workerSpec.TargetURL,
			Method:      workerSpec.Method,
			Headers:     workerSpec.Headers,
			Body:        workerSpec.Body,
			Concurrency: workerSpec.Concurrency,
			Duration:    workerSpec.Duration.Duration,
		}
	}

	return assignments, nil
}

func (o Orchestrator) Run(ctx context.Context, path string) ([]testplan.WorkerResult, error) {

	if o.provisioner == nil {
		return nil, fmt.Errorf("worker provisioner is required")
	}

	spec, err := o.LoadTestSpec(ctx, path)
	if err != nil {
		return nil, err
	}

	assignments, err := o.CreateWorkerAssignments(*spec)
	if err != nil {
		return nil, err
	}

	results := make([]testplan.WorkerResult, len(assignments))
	workerErrors := make(chan error, len(assignments))

	var wg sync.WaitGroup

	for i, assignment := range assignments {
		wg.Add(1)

		go func(i int, assignment testplan.WorkerAssignment) {
			defer wg.Done()

			result, err := o.provisioner.RunWorker(ctx, assignment)
			if err != nil {
				workerErr := fmt.Errorf("worker: %s: %w", assignment.WorkerID, err)
				result.WorkerID = assignment.WorkerID
				result.Error = workerErr
				results[i] = result
				workerErrors <- workerErr
				return
			}

			results[i] = result
		}(i, assignment)
	}

	wg.Wait()
	close(workerErrors)

	var errs []error
	for err := range workerErrors {
		errs = append(errs, err)
	}

	return results, errors.Join(errs...)
}
