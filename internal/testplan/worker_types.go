package testplan

import (
	"time"
)

// WorkerAssignment is the configuration supplied to a worker.
type WorkerAssignment struct {
	WorkerID    string            `json:"worker_id"`
	WorkerRPS   int               `json:"WORKER_RPS"`
	TargetUrl   string            `json:"TARGET_URL"`
	Method      string            `json:"METHOD"`
	Headers     map[string]string `json:"HEADERS"`
	Body        string            `json:"BODY"`
	Duration    time.Duration     `json:"DURATION"`
	Concurrency int               `json:"CONCURRENCY"`
}

// WorkerResult contains the outcome reported by one worker after a test run.
type WorkerResult struct {
	WorkerID               string        `json:"worker_id"`
	ScheduledRequests      int           `json:"scheduled_requests"`
	StartedRequests        int           `json:"started_requests"`
	CompletedRequests      int           `json:"completed_requests"`
	LateCompletedRequests  int           `json:"late_completed_requests"`
	SuccessfulRequests     int           `json:"successful_requests"`
	FailedRequests         int           `json:"failed_requests"`
	MinRequestDuration     time.Duration `json:"min_request_duration"`
	MaxRequestDuration     time.Duration `json:"max_request_duration"`
	AverageRequestDuration time.Duration `json:"avg_request_duration"`
	P99                    float64       `json:"P99"`
	P95                    float64       `json:"P95"`
	P50                    float64       `json:"P50"`
	Error                  error         `json:"-"`
}
