-- name: CreateExport :one
INSERT INTO sheet_exports (sheet_id, user_id) VALUES ($1, $2) RETURNING id;

-- name: GetExport :one
SELECT * FROM sheet_exports WHERE id = $1;

-- name: MarkExportReady :exec
UPDATE sheet_exports SET status = 'ready', png_key = $2, svg_key = $3, stickers = $4, finished_at = now()
WHERE id = $1;

-- name: MarkExportFailed :exec
UPDATE sheet_exports SET status = 'failed', status_message = $2, finished_at = now() WHERE id = $1;

-- One person's newest export of a sheet.
-- name: LatestExport :one
SELECT * FROM sheet_exports WHERE sheet_id = $1 AND user_id = $2 ORDER BY id DESC LIMIT 1;

-- One person's earlier exports of a sheet.
-- name: OlderExports :many
SELECT * FROM sheet_exports WHERE sheet_id = @sheet_id AND user_id = @user_id AND id < @before_id;

-- name: SheetExports :many
SELECT * FROM sheet_exports WHERE sheet_id = $1;

-- name: DeleteExport :exec
DELETE FROM sheet_exports WHERE id = $1;

-- Every export the user asked for, of any sheet.
-- name: ExportsByUser :many
SELECT * FROM sheet_exports WHERE user_id = $1;
