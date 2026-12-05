-- name: CreateSharedPicture :exec
INSERT INTO shared_pictures (id, user_id, file_key, content_type, filename)
VALUES ($1, $2, $3, $4, $5);

-- name: GetSharedPicture :one
SELECT * FROM shared_pictures WHERE id = $1 AND user_id = $2;

-- name: CountSharedPictures :one
SELECT count(*) FROM shared_pictures WHERE user_id = $1;

-- name: DeleteSharedPicture :one
DELETE FROM shared_pictures WHERE id = $1 AND user_id = $2
RETURNING file_key;

-- name: OldSharedPictures :many
SELECT * FROM shared_pictures WHERE created_at < $1 ORDER BY created_at LIMIT 100;

-- name: UserSharedPictures :many
SELECT * FROM shared_pictures WHERE user_id = $1;

-- name: DeleteSharedPictureByID :exec
DELETE FROM shared_pictures WHERE id = $1;
