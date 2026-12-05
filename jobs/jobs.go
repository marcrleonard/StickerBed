// Package jobs is a small background job queue stored in Postgres. Workers
// run inside the main binary and claim jobs with FOR UPDATE SKIP LOCKED, so
// several machines can share one queue.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database/dbq"
)

// Enqueue adds a job to run as soon as a worker is free. db can be a pool,
// a connection or a transaction, so a job can be enqueued in the same
// transaction as the row it works on.
func Enqueue(ctx context.Context, db dbq.DBTX, kind string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode %s payload: %w", kind, err)
	}
	err = dbq.New(db).EnqueueJob(ctx, dbq.EnqueueJobParams{Kind: kind, Payload: b})
	if err != nil {
		return fmt.Errorf("enqueue %s: %w", kind, err)
	}
	return nil
}

// Handler runs one job. Returning a Permanent error fails the job without
// retrying; any other error retries with backoff until max_attempts.
type Handler func(ctx context.Context, payload json.RawMessage) error

type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// Permanent marks an error as one that retrying cannot fix.
func Permanent(err error) error { return permanentError{err} }

type lastAttemptKey struct{}

// IsLastAttempt reports whether a failure now will fail the job for good,
// so a handler can record the failure where users will see it.
func IsLastAttempt(ctx context.Context) bool {
	last, _ := ctx.Value(lastAttemptKey{}).(bool)
	return last
}

// Runner polls the queue and runs jobs with the registered handlers.
type Runner struct {
	db           *pgxpool.Pool
	q            *dbq.Queries
	handlers     map[string]Handler
	workers      int
	pollInterval time.Duration
	jobTimeout   time.Duration
	// A running job whose lock is older than this is assumed lost (its
	// machine crashed) and is queued again.
	staleAfter time.Duration
	periodic   []periodicTask
}

type periodicTask struct {
	name     string
	interval time.Duration
	fn       func(context.Context) error
}

// Every runs fn at start-up and then every interval. A Postgres advisory
// lock keeps it to one machine at a time; others skip that tick.
func (r *Runner) Every(name string, interval time.Duration, fn func(context.Context) error) {
	r.periodic = append(r.periodic, periodicTask{name, interval, fn})
}

func NewRunner(db *pgxpool.Pool, workers int) *Runner {
	return &Runner{
		db:           db,
		q:            dbq.New(db),
		handlers:     map[string]Handler{},
		workers:      workers,
		pollInterval: time.Second,
		jobTimeout:   5 * time.Minute,
		staleAfter:   15 * time.Minute,
	}
}

func (r *Runner) Handle(kind string, h Handler) { r.handlers[kind] = h }

// Drain runs this runner's jobs until none of its kinds are queued or
// running anywhere, including on other runners sharing the database. Tests
// use it to wait for background work to finish.
func (r *Runner) Drain(ctx context.Context, timeout time.Duration) error {
	kinds := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		kinds = append(kinds, k)
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ran, err := r.RunOne(ctx)
		if err != nil {
			return err
		}
		if ran {
			continue
		}
		busy, err := r.q.CountUnfinishedJobs(ctx, kinds)
		if err != nil {
			return err
		}
		if busy == 0 {
			return nil
		}
		time.Sleep(50 * time.Millisecond) // another runner has it, or it's waiting to retry
	}
	return fmt.Errorf("jobs still unfinished after %v", timeout)
}

// Run blocks until ctx is canceled, then waits for in-flight jobs.
func (r *Runner) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range r.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.work(ctx)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.maintain(ctx)
	}()
	for _, p := range r.periodic {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.runPeriodic(ctx, p)
		}()
	}
	wg.Wait()
}

func (r *Runner) work(ctx context.Context) {
	for {
		ran, err := r.RunOne(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("job queue", "err", err)
		}
		if ran {
			continue // more work may be waiting
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.pollInterval):
		}
	}
}

// RunOne claims and runs a single due job. It reports whether one ran.
func (r *Runner) RunOne(ctx context.Context) (bool, error) {
	kinds := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		kinds = append(kinds, k)
	}
	// Only claim kinds this binary can run, so a job added by a newer
	// release waits for a machine that knows it.
	job, err := r.q.ClaimJob(ctx, kinds)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim job: %w", err)
	}
	id, kind, payload := job.ID, job.Kind, json.RawMessage(job.Payload)
	attempts, maxTries := int(job.Attempts), int(job.MaxAttempts)

	start := time.Now()
	jobErr := r.run(context.WithValue(ctx, lastAttemptKey{}, attempts >= maxTries), kind, payload)
	log := slog.With("job", id, "kind", kind, "attempt", attempts, "duration", time.Since(start).Round(time.Millisecond))
	// Record the outcome even if ctx was canceled during shutdown.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	var pe permanentError
	switch {
	case jobErr == nil:
		err = r.q.MarkJobDone(saveCtx, id)
		log.Info("job done")
	case errors.As(jobErr, &pe) || attempts >= maxTries:
		err = r.q.MarkJobFailed(saveCtx, dbq.MarkJobFailedParams{ID: id, LastError: jobErr.Error()})
		log.Warn("job failed", "err", jobErr)
	default:
		err = r.q.RetryJob(saveCtx, dbq.RetryJobParams{ID: id, LastError: jobErr.Error(), DelaySeconds: Backoff(attempts).Seconds()})
		log.Warn("job will retry", "err", jobErr)
	}
	return true, err
}

func (r *Runner) run(ctx context.Context, kind string, payload json.RawMessage) (err error) {
	h, ok := r.handlers[kind]
	if !ok {
		return Permanent(fmt.Errorf("no handler for job kind %q", kind))
	}
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v", v)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, r.jobTimeout)
	defer cancel()
	return h(ctx, payload)
}

// Backoff is the wait before retry number attempts+1: 10s, 40s, 90s, ...
// capped at one hour.
func Backoff(attempts int) time.Duration {
	d := time.Duration(attempts*attempts) * 10 * time.Second
	return min(d, time.Hour)
}

func (r *Runner) runPeriodic(ctx context.Context, p periodicTask) {
	tick := time.NewTicker(p.interval)
	defer tick.Stop()
	for {
		if err := r.RunPeriodicOnce(ctx, p.name, p.fn); err != nil && ctx.Err() == nil {
			slog.Error("periodic task", "task", p.name, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// RunPeriodicOnce runs fn if no other machine is running the task named
// name. It reports nothing when the lock is taken.
func (r *Runner) RunPeriodicOnce(ctx context.Context, name string, fn func(context.Context) error) error {
	conn, err := r.db.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	// Advisory locks belong to a connection, so lock and unlock on this one.
	q := dbq.New(conn)
	lock := "periodic:" + name
	locked, err := q.TryAdvisoryLock(ctx, lock)
	if err != nil || !locked {
		return err
	}
	defer q.AdvisoryUnlock(context.WithoutCancel(ctx), lock)
	return fn(ctx)
}

// maintain requeues jobs lost to crashed machines and deletes old finished
// jobs, once a minute.
func (r *Runner) maintain(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if err := r.q.RequeueStaleJobs(ctx, r.staleAfter.Seconds()); err != nil && ctx.Err() == nil {
			slog.Error("requeue stale jobs", "err", err)
		}
		if err := r.q.DeleteOldJobs(ctx); err != nil && ctx.Err() == nil {
			slog.Error("delete old jobs", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
