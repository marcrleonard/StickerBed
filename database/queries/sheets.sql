-- name: CreateSheet :one
INSERT INTO sheets (owner_id, name, cut_offset_mm) VALUES ($1, $2, $3) RETURNING id;

-- name: GetSheet :one
SELECT sqlc.embed(s), u.handle AS owner_handle
FROM sheets s JOIN users u ON u.id = s.owner_id
WHERE s.id = $1;

-- name: ListSheetsByOwner :many
SELECT sqlc.embed(s), u.handle AS owner_handle
FROM sheets s JOIN users u ON u.id = s.owner_id
WHERE s.owner_id = @owner_id AND (@include_private::bool OR s.visibility = 'public')
ORDER BY s.updated_at DESC, s.id DESC;

-- Public sheets with something on them, for browsing: newest first, or
-- the ones with the most stickers first. name_pattern is an ILIKE pattern.
-- A sheet saved with no stickers stores null for its items, which has no
-- length, so the count goes through a CASE.
-- name: ListPublicSheets :many
SELECT sqlc.embed(s), u.handle AS owner_handle
FROM sheets s JOIN users u ON u.id = s.owner_id,
    LATERAL (SELECT CASE WHEN jsonb_typeof(s.layout -> 'items') = 'array'
        THEN jsonb_array_length(s.layout -> 'items') ELSE 0 END AS stickers) n
WHERE s.visibility = 'public' AND n.stickers > 0
    AND s.name ILIKE sqlc.arg(name_pattern)::text
ORDER BY CASE WHEN sqlc.arg(by_size)::bool THEN n.stickers END DESC NULLS LAST,
    s.updated_at DESC, s.id DESC
LIMIT sqlc.arg(max_rows)::int OFFSET sqlc.arg(skip_rows)::int;

-- name: SaveSheet :execrows
UPDATE sheets SET name = $3, visibility = $4, cut_offset_mm = $5,
    layout = $6, updated_at = now()
WHERE id = $1 AND owner_id = $2;

-- name: LockSheetLayout :one
SELECT layout FROM sheets WHERE id = $1 AND owner_id = $2 FOR UPDATE;

-- name: SetSheetLayout :exec
UPDATE sheets SET layout = $2, updated_at = now() WHERE id = $1;

-- name: DeleteSheet :execrows
DELETE FROM sheets WHERE id = $1 AND owner_id = $2;
