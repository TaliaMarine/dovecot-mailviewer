package jobs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/store"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("FRK_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FRK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func roles(rs ...string) func(string) bool {
	return func(r string) bool {
		for _, x := range rs {
			if x == r {
				return true
			}
		}
		return false
	}
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestWorkerRunsAnEnqueuedJob(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	c, err := NewClient(pool, Options{Log: quiet, Roles: roles("worker")})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background()) })

	res, err := c.Insert(ctx, HeartbeatArgs{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		j, err := c.JobGet(ctx, res.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == rivertype.JobStateCompleted {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job still %s after 10s", j.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestAPIOnlyInstanceEnqueuesButNeverRuns(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	api, err := NewClient(pool, Options{Log: quiet, Roles: roles("api")})
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Start(ctx); err == nil {
		_ = api.Stop(context.Background())
		t.Fatal("an API-only client has no queues and must refuse to start")
	}
	res, err := api.Insert(ctx, HeartbeatArgs{}, nil)
	if err != nil {
		t.Fatalf("an API-only instance must still be able to enqueue: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	j, _ := api.JobGet(ctx, res.Job.ID)
	if j.State != rivertype.JobStateAvailable {
		t.Fatalf("job is %s, but nothing should have run it yet", j.State)
	}
	// A worker instance then picks it up.
	w, _ := NewClient(pool, Options{Log: quiet, Roles: roles("worker")})
	if err := w.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Stop(context.Background()) })
	for i := 0; i < 200; i++ {
		if j, _ = w.JobGet(ctx, res.Job.ID); j.State == rivertype.JobStateCompleted {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("worker never completed the job: %s", j.State)
}

func TestSchedulerEnqueuesPeriodicHeartbeats(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	c, err := NewClient(pool, Options{Log: quiet, Roles: roles("worker", "scheduler"), HeartbeatEvery: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var before int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE kind='heartbeat'").Scan(&before)
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background()) })
	for i := 0; i < 100; i++ {
		var n int
		_ = pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE kind='heartbeat'").Scan(&n)
		if n >= before+2 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the scheduler role did not enqueue periodic heartbeats")
}

// River inserts periodic jobs only on its elected leader, and any started client may win the election. The web pod's client is
// started (it works the export queue), so it must carry the schedule too: when it won the election after a rollout, the poll never
// ran and nothing was synced, with no error anywhere.
func TestEveryStartedClientCarriesTheSchedule(t *testing.T) {
	poll := river.NewPeriodicJob(river.PeriodicInterval(time.Minute), func() (river.JobArgs, *river.InsertOpts) { return HeartbeatArgs{}, nil }, nil)
	for _, rs := range [][]string{{"worker", "scheduler"}, {"api", "export"}, {"worker"}} {
		cfg := riverConfig(Options{Log: quiet, Roles: roles(rs...), Periodic: []*river.PeriodicJob{poll}, ExportWorkers: func(*river.Workers) {},
			ExportQueues: map[string]river.QueueConfig{"export": {MaxWorkers: 1}}})
		if cfg.Workers == nil || len(cfg.PeriodicJobs) != 2 {
			t.Errorf("roles %v: a started client must carry the schedule, has %d periodic jobs", rs, len(cfg.PeriodicJobs))
		}
	}
	if cfg := riverConfig(Options{Log: quiet, Roles: roles("api"), Periodic: []*river.PeriodicJob{poll}}); cfg.Workers != nil || len(cfg.PeriodicJobs) != 0 {
		t.Errorf("an api-only instance starts no client and has no schedule: %d", len(cfg.PeriodicJobs))
	}
}

type blockArgs struct{}

func (blockArgs) Kind() string { return "test_block_until_cancelled" }

type blockWorker struct {
	river.WorkerDefaults[blockArgs]
	started chan struct{}
}

func (w *blockWorker) Work(ctx context.Context, _ *river.Job[blockArgs]) error {
	close(w.started)
	<-ctx.Done()
	return ctx.Err()
}

// A job still running when the process stops (a rollout) goes back to the queue, rather than staying "running" and, being unique,
// blocking the next pass over its folder until River gives it up (13 hours). Stop cancels what is still running after its soft deadline and waits for
// River to record it; River's own Stop returns at its deadline without waiting, so a process that exits then can leave it running.
func TestAJobStillRunningAtShutdownIsRunAgain(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	w := &blockWorker{started: make(chan struct{})}
	c, err := NewClient(pool, Options{Log: quiet, Roles: roles("worker"), Workers: func(ws *river.Workers) { river.AddWorker(ws, w) }})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := c.Insert(ctx, blockArgs{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the job never started")
	}
	Stop(c, quiet, 200*time.Millisecond, 5*time.Second)
	var state string
	if err := pool.QueryRow(ctx, "select state from river_job where id = $1", res.Job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != string(rivertype.JobStateRetryable) && state != string(rivertype.JobStateAvailable) {
		t.Fatalf("a job cut off at shutdown must be retried, not left %q", state)
	}
}
