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
	// Workers registers more kinds of job, on instances that run workers.
	Workers func(*river.Workers)
	// Queues adds queues next to the default one, on instances that run workers.
	Queues map[string]river.QueueConfig
	// Periodic adds jobs that are inserted on a schedule, on instances that run the scheduler.
	Periodic []*river.PeriodicJob
	// ExportWorkers and ExportQueues are the jobs that write exports, on instances that run the export role. They are kept apart
	// from Workers and Queues because the file an export writes is served by the instance that wrote it.
	ExportWorkers func(*river.Workers)
	ExportQueues  map[string]river.QueueConfig
}

// riverConfig is the River configuration for this instance's roles.
//
// River inserts periodic jobs only on its elected leader, and every client that is started (one that works a queue) stands for
// election: the web pod's client does, because it runs the export queue. So the schedule goes on every started client, not only on
// the one with the scheduler role; otherwise, when the web pod wins the election (it often starts first), the poll never runs and
// nothing is synced, with no error anywhere. Only the leader inserts them, so there is still one schedule per database. This
// means the scheduler role no longer decides anything on its own: every instance that works a queue carries the schedule.
func riverConfig(o Options) *river.Config {
	// A job that runs longer than RescueStuckJobsAfter is taken for dead and run again, so it must be longer than the longest
	// job (syncer.LongJob, 12 hours); River's default of one hour would run a long first pass twice at once.
	cfg := &river.Config{Logger: o.Log, RescueStuckJobsAfter: 13 * time.Hour}
	if o.Roles(config.RoleWorker) || o.Roles(config.RoleExport) {
		workers := river.NewWorkers()
		river.AddWorker(workers, &heartbeatWorker{log: o.Log})
		cfg.Queues = map[string]river.QueueConfig{}
		if o.Roles(config.RoleWorker) {
			if o.Workers != nil {
				o.Workers(workers)
			}
			cfg.Queues[river.QueueDefault] = river.QueueConfig{MaxWorkers: 10}
			for name, q := range o.Queues {
				cfg.Queues[name] = q
			}
		}
		if o.Roles(config.RoleExport) && o.ExportWorkers != nil {
			o.ExportWorkers(workers)
			for name, q := range o.ExportQueues {
				cfg.Queues[name] = q
			}
		}
		cfg.Workers = workers
	}
	if cfg.Workers != nil {
		every := o.HeartbeatEvery
		if every == 0 {
			every = time.Minute
		}
		cfg.PeriodicJobs = []*river.PeriodicJob{river.NewPeriodicJob(
			river.PeriodicInterval(every),
			func() (river.JobArgs, *river.InsertOpts) { return HeartbeatArgs{}, nil },
			&river.PeriodicJobOpts{},
		)}
		cfg.PeriodicJobs = append(cfg.PeriodicJobs, o.Periodic...)
	}
	return cfg
}

// NewClient builds a River client for this instance's roles. It does not start it.
func NewClient(pool *pgxpool.Pool, o Options) (*river.Client[pgx.Tx], error) {
	cfg := riverConfig(o)
	c, err := river.NewClient(riverpgxv5.New(pool), cfg)
	if err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	return c, nil
}

// Stop lets running jobs finish for up to soft, then cancels the rest and waits up to hard for River to record them. A job cut off
// only by the process ending stays "running" in the database and, being unique, blocks the next pass over its folder until River
// gives it up (13 hours, RescueStuckJobsAfter). Stop alone returns at its deadline without waiting for that record; after
// StopAndCancel a job ends as retryable or available, and a folder pass starts again from where it had got to.
func Stop(c *river.Client[pgx.Tx], log *slog.Logger, soft, hard time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), soft)
	err := c.Stop(ctx)
	cancel()
	if err == nil {
		return
	}
	log.Warn("jobs still running at shutdown: cancelling them so that they are run again", "error", err)
	ctx, cancel = context.WithTimeout(context.Background(), hard)
	defer cancel()
	if err := c.StopAndCancel(ctx); err != nil {
		log.Warn("jobs did not stop after being cancelled", "error", err)
	}
}
