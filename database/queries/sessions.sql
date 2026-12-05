-- Starts a session, unless the account is disabled: then no row is added.
-- name: CreateSession :execrows
INSERT INTO sessions (token_hash, user_id, expires_at)
SELECT sqlc.arg(token_hash)::bytea, u.id, sqlc.arg(expires_at)::timestamptz
FROM users u
WHERE u.id = sqlc.arg(user_id) AND NOT u.is_disabled;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at < now();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: SessionUser :one
SELECT s.user_id FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now() AND NOT u.is_disabled;

-- Who a session cookie stands for and when they were last seen. A
-- disabled account's sessions count as signed out.
-- name: CurrentSession :one
SELECT s.user_id, u.last_seen_at
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now() AND NOT u.is_disabled;

-- name: TouchLastSeen :exec
UPDATE users SET last_seen_at = now() WHERE id = $1;
