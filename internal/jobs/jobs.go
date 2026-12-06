// Package jobs wires River, the Postgres-native job queue (01 §3). Jobs are enqueued in the same
// transaction as the data change that causes them, and there is no Redis.
//
// Roles (config FRK_ROLES) decide what an instance does: "worker" processes jobs, "scheduler" also runs
// the periodic ones, and an API-only instance can enqueue but never executes anything.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/config"
)

// HeartbeatArgs is a do-nothing job. It proves the queue works end to end (enqueue, lease, run, complete)
// and gives every deployment a liveness signal for the workers in the logs.
type HeartbeatArgs struct{}

func (HeartbeatArgs) Kind() string { return "heartbeat" }

type heartbeatWorker struct {
	river.WorkerDefaults[HeartbeatArgs]
	log *slog.Logger
}

func (w *heartbeatWorker) Work(ctx context.Context, job *river.Job[HeartbeatArgs]) error {
	w.log.DebugContext(ctx, "worker heartbeat", "job_id", job.ID, "attempt", job.Attempt)
	return nil
}

// Options controls NewClient.
type Options struct {
	Log   *slog.Logger
	Roles func(string) bool // config.Config.HasRole
	// HeartbeatEvery schedules the heartbeat on the scheduler role. Zero means every minute.
	HeartbeatEvery time.Duration
}

// NewClient builds a River client for this instance's roles. It does not start it.
func NewClient(pool *pgxpool.Pool, o Options) (*river.Client[pgx.Tx], error) {
	cfg := &river.Config{Logger: o.Log}
	if o.Roles(config.RoleWorker) {
		workers := river.NewWorkers()
		river.AddWorker(workers, &heartbeatWorker{log: o.Log})
		cfg.Workers = workers
		cfg.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 10}}
		if o.Roles(config.RoleScheduler) {
			every := o.HeartbeatEvery
			if every == 0 {
				every = time.Minute
			}
			cfg.PeriodicJobs = []*river.PeriodicJob{river.NewPeriodicJob(
				river.PeriodicInterval(every),
				func() (river.JobArgs, *river.InsertOpts) { return HeartbeatArgs{}, nil },
				&river.PeriodicJobOpts{},
			)}
		}
	}
	c, err := river.NewClient(riverpgxv5.New(pool), cfg)
	if err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	return c, nil
}
