-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: SetSheetDefaults :exec
UPDATE users SET default_cut_offset_mm = $2, updated_at = now() WHERE id = $1;

-- name: UpsertDevUser :one
INSERT INTO users (handle, display_name) VALUES ($1, $1)
ON CONFLICT (handle) DO UPDATE SET updated_at = now()
RETURNING *;
