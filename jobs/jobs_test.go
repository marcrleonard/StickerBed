package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database"
)

func TestBackoff(t *testing.T) {
	tests := []struct {
		attempts int
		want     time.Duration
	}{
		{1, 10 * time.Second},
		{2, 40 * time.Second},
		{3, 90 * time.Second},
		{100, time.Hour},
	}
	for _, tt := range tests {
		if got := Backoff(tt.attempts); got != tt.want {
			t.Errorf("Backoff(%d) = %v, want %v", tt.attempts, got, tt.want)
		}
	}
}

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	m, err := database.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	// Each test uses its own job kind, and runners only claim kinds they
	// handle, so tests never pick up each other's jobs.
	return pool
}

func jobState(t *testing.T, db *pgxpool.Pool, kind string) (status string, attempts int, lastErr string) {
	t.Helper()
	err := db.QueryRow(context.Background(),
		`SELECT status, attempts, last_error FROM jobs WHERE kind = $1`, kind).Scan(&status, &attempts, &lastErr)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func uniqueKind(name string) string { return fmt.Sprintf("test.%s.%d", name, time.Now().UnixNano()) }

func drain(t *testing.T, db *pgxpool.Pool, kind string) {
	t.Cleanup(func() { db.Exec(context.Background(), `DELETE FROM jobs WHERE kind = $1`, kind) })
}

// runUntilIdle runs jobs until none of the runner's kinds are due.
func runUntilIdle(t *testing.T, r *Runner) {
	t.Helper()
	for i := 0; i < 50; i++ {
		ran, err := r.RunOne(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !ran {
			return
		}
	}
}

func TestRunOneSuccess(t *testing.T) {
	db := testDB(t)
	kind := uniqueKind("ok")
	drain(t, db, kind)

	var got struct{ N int }
	r := NewRunner(db, 1)
	r.Handle(kind, func(ctx context.Context, p json.RawMessage) error { return json.Unmarshal(p, &got) })
	if err := Enqueue(context.Background(), db, kind, map[string]int{"N": 7}); err != nil {
		t.Fatal(err)
	}
	runUntilIdle(t, r)

	if got.N != 7 {
		t.Errorf("payload N = %d, want 7", got.N)
	}
	if status, attempts, _ := jobState(t, db, kind); status != "done" || attempts != 1 {
		t.Errorf("status=%s attempts=%d, want done/1", status, attempts)
	}
}

func TestRunOneRetryThenPermanent(t *testing.T) {
	db := testDB(t)
	tests := []struct {
		name         string
		err          error
		wantStatus   string
		wantAttempts int
	}{
		{"transient error is retried later", errors.New("flaky"), "queued", 1},
		{"permanent error fails at once", Permanent(errors.New("bad image")), "failed", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := uniqueKind("err")
			drain(t, db, kind)
			r := NewRunner(db, 1)
			r.Handle(kind, func(context.Context, json.RawMessage) error { return tt.err })
			if err := Enqueue(context.Background(), db, kind, nil); err != nil {
				t.Fatal(err)
			}
			runUntilIdle(t, r)
			status, attempts, lastErr := jobState(t, db, kind)
			if status != tt.wantStatus || attempts != tt.wantAttempts || lastErr == "" {
				t.Errorf("status=%s attempts=%d err=%q", status, attempts, lastErr)
			}
		})
	}
}

func TestRunOneGivesUpAfterMaxAttempts(t *testing.T) {
	db := testDB(t)
	kind := uniqueKind("max")
	drain(t, db, kind)
	r := NewRunner(db, 1)
	r.Handle(kind, func(context.Context, json.RawMessage) error { return errors.New("still broken") })
	if err := Enqueue(context.Background(), db, kind, nil); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		// Make the retry due now instead of waiting out the backoff.
		db.Exec(context.Background(), `UPDATE jobs SET run_at = now() WHERE kind = $1`, kind)
		runUntilIdle(t, r)
	}
	if status, attempts, _ := jobState(t, db, kind); status != "failed" || attempts != 5 {
		t.Errorf("status=%s attempts=%d, want failed/5", status, attempts)
	}
}

func TestPanicIsAnError(t *testing.T) {
	db := testDB(t)
	kind := uniqueKind("panic")
	drain(t, db, kind)
	r := NewRunner(db, 1)
	r.Handle(kind, func(context.Context, json.RawMessage) error { panic("boom") })
	if err := Enqueue(context.Background(), db, kind, nil); err != nil {
		t.Fatal(err)
	}
	runUntilIdle(t, r)
	if status, _, lastErr := jobState(t, db, kind); status != "queued" || lastErr != "panic: boom" {
		t.Errorf("status=%s err=%q", status, lastErr)
	}
}

func TestRunPeriodicOnceIsExclusive(t *testing.T) {
	db := testDB(t)
	r := NewRunner(db, 1)
	name := uniqueKind("periodic")
	inner := 0
	outer := 0
	err := r.RunPeriodicOnce(context.Background(), name, func(ctx context.Context) error {
		outer++
		// While the lock is held, a second run of the same task is skipped.
		return r.RunPeriodicOnce(ctx, name, func(context.Context) error { inner++; return nil })
	})
	if err != nil {
		t.Fatal(err)
	}
	if outer != 1 || inner != 0 {
		t.Errorf("outer=%d inner=%d, want 1 and 0", outer, inner)
	}
	// Once released, it runs again.
	if err := r.RunPeriodicOnce(context.Background(), name, func(context.Context) error { inner++; return nil }); err != nil || inner != 1 {
		t.Errorf("after release: inner=%d err=%v", inner, err)
	}
}
