package orchestrator

import (
	"context"

	"github.com/ccharri26/Distributed-Load-Tester/internal/testplan"
)

type WorkerProvisioner interface {
	RunWorker(context.Context, testplan.WorkerAssignment) (testplan.WorkerResult, error)
}
