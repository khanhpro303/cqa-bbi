package engine

import (
	"context"
	"sync"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// JobRunner runs one job type that lives outside the engine package (it
// would import engine otherwise), such as the daily operations report.
type JobRunner func(ctx context.Context, job models.Job) (*models.JobRun, error)

var (
	jobRunnersMu sync.RWMutex
	jobRunners   = map[string]JobRunner{}
)

// RegisterJobRunner makes the analyzer hand jobs of jobType to run. Called
// once at startup from main.
func RegisterJobRunner(jobType string, run JobRunner) {
	jobRunnersMu.Lock()
	defer jobRunnersMu.Unlock()
	jobRunners[jobType] = run
}

func jobRunner(jobType string) (JobRunner, bool) {
	jobRunnersMu.RLock()
	defer jobRunnersMu.RUnlock()
	run, ok := jobRunners[jobType]
	return run, ok
}
