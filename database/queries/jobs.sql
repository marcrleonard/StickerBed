-- name: EnqueueJob :exec
INSERT INTO jobs (kind, payload) VALUES ($1, $2);

-- Claims the oldest due job of the given kinds. Several machines can run
-- this at once: SKIP LOCKED gives each a different job.
-- name: ClaimJob :one
UPDATE jobs SET status = 'running', locked_at = now(), attempts = attempts + 1, updated_at = now()
WHERE id = (
    SELECT j.id FROM jobs j
    WHERE j.status = 'queued' AND j.run_at <= now() AND j.kind = ANY(@kinds::text[])
    ORDER BY j.run_at, j.id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING id, kind, payload, attempts, max_attempts;

-- name: MarkJobDone :exec
UPDATE jobs SET status = 'done', locked_at = NULL, last_error = '', updated_at = now() WHERE id = $1;

-- name: MarkJobFailed :exec
UPDATE jobs SET status = 'failed', locked_at = NULL, last_error = $2, updated_at = now() WHERE id = $1;

-- name: RetryJob :exec
UPDATE jobs SET status = 'queued', locked_at = NULL, last_error = @last_error,
    run_at = now() + make_interval(secs => @delay_seconds::float8), updated_at = now()
WHERE id = @id;

-- Jobs whose machine crashed mid-run go back on the queue.
-- name: RequeueStaleJobs :exec
UPDATE jobs SET status = 'queued', locked_at = NULL, updated_at = now()
WHERE status = 'running' AND locked_at < now() - make_interval(secs => @stale_seconds::float8);

-- name: DeleteOldJobs :exec
DELETE FROM jobs WHERE status = 'done' AND updated_at < now() - interval '7 days';

-- name: TryAdvisoryLock :one
SELECT pg_try_advisory_lock(hashtext(@lock_name::text));

-- name: AdvisoryUnlock :exec
SELECT pg_advisory_unlock(hashtext(@lock_name::text));

-- Jobs not yet done or failed; tests wait for this to reach zero.
-- name: CountUnfinishedJobs :one
SELECT count(*) FROM jobs
WHERE kind = ANY(@kinds::text[]) AND (status = 'running' OR (status = 'queued' AND run_at <= now()));
