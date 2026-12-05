-- name: ListCutSettings :many
SELECT * FROM cut_settings WHERE user_id = $1 ORDER BY lower(material), cut;

-- Saving a material's kiss or through cut again replaces the old numbers,
-- and takes the new spelling of its name.
-- name: SaveCutSetting :one
INSERT INTO cut_settings (user_id, material, cut, force, speed, depth, passes)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, lower(material), cut) DO UPDATE
SET material = EXCLUDED.material, force = EXCLUDED.force, speed = EXCLUDED.speed,
    depth = EXCLUDED.depth, passes = EXCLUDED.passes, updated_at = now()
RETURNING *;

-- name: DeleteCutSetting :execrows
DELETE FROM cut_settings WHERE id = $1 AND user_id = $2;

-- name: CountCutSettings :one
SELECT count(*) FROM cut_settings WHERE user_id = $1;

-- Gives every cut of a material the name it was last saved under.
-- name: RenameMaterial :exec
UPDATE cut_settings SET material = @material
WHERE user_id = @user_id AND lower(material) = lower(@material) AND material <> @material;
