package loadgen

import (
	"slices"
	"sync"
	"time"

	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
)

type Collector struct {
	mutex      sync.Mutex
	testResult testplan.WorkerResult
	durations  []time.Duration
}

func (c *Collector) RecordStart() {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	c.testResult.StartedRequests++
	c.testResult.ScheduledRequests++
}

func (c *Collector) RecordResult(result RequestResult) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if c.testResult.StartedRequests == 0 {
		return
	}

	c.testResult.CompletedRequests++

	if result.Success {
		c.testResult.SuccessfulRequests++
	} else {
		c.testResult.FailedRequests++
	}

	if result.Duration >= 0 {
		c.durations = append(c.durations, result.Duration)
	}
}

// Consider handling late successful and failed requests differently from on time requests
func (c *Collector) RecordLateResult(result RequestResult) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if c.testResult.StartedRequests == 0 {
		return
	}

	c.testResult.LateCompletedRequests++

	if result.Success {
		c.testResult.SuccessfulRequests++
	} else {
		c.testResult.FailedRequests++
	}
}

// Results that arrive after the duration of the test is completed will not be counted in latency metrics.
func (c *Collector) CompileResults() {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if len(c.durations) == 0 {
		return
	}

	slices.Sort(c.durations)
	c.testResult.MinRequestDuration = c.durations[0]
	c.testResult.MaxRequestDuration = c.durations[len(c.durations)-1]

	average := c.durations[0]
	for i := 1; i < len(c.durations); i++ {
		count := time.Duration(i + 1)
		average += (c.durations[i] - average) / count
	}
	c.testResult.AverageRequestDuration = average

	c.testResult.P50 = Percentile(c.durations, 50)
	c.testResult.P95 = Percentile(c.durations, 95)
	c.testResult.P99 = Percentile(c.durations, 99)
}

func Percentile(durations []time.Duration, p float64) float64 {
	index := int(float64(len(durations)) * (p / 100.00))
	if index >= len(durations) {
		index = len(durations) - 1
	}

	if index < 0 {
		index = 0
	}

	return float64(durations[index])
}
