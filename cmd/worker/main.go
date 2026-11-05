package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/ccharri26/Distributed-Load-Tester/internal/loadgen"
	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
)

func main() {
	workerAssignment, err := readAssignment()
	if err != nil {
		log.Fatalf("Load testing worker assignment not: %v", err)
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	generator := loadgen.NewGenerator(workerAssignment, client)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	res, err := generator.RunTest(ctx)
	if err != nil {
		log.Fatalf("Error while running load test: %v", err)
	}

	res.WorkerID = workerAssignment.WorkerID

	if err := json.NewEncoder(os.Stdout).Encode(res); err != nil {
		log.Printf("encoding worker results: %v", err)
		os.Exit(1)
	}
}

func readAssignment() (testplan.WorkerAssignment, error) {
	var assignment testplan.WorkerAssignment

	rawAssignment, exists := os.LookupEnv("LOAD_TEST_ASSIGNMENT")
	if !exists || rawAssignment == "" {
		return assignment, fmt.Errorf("LOAD_TEST_ASSIGNMENT is required")
	}

	if err := json.Unmarshal([]byte(rawAssignment), &assignment); err != nil {
		return assignment, fmt.Errorf("failed to unmarshal assignment: %w", err)
	}

	if assignment.WorkerID == "" {
		return assignment, fmt.Errorf("worker_id is required")
	}

	if assignment.TargetUrl == "" {
		return assignment, fmt.Errorf("Target url is required")
	}

	if assignment.WorkerRPS <= 0 {
		return assignment, fmt.Errorf("Worker RPS must be positive")
	}

	if assignment.Duration <= 0 {
		return assignment, fmt.Errorf("Duration must be positive")
	}

	return assignment, nil
}
