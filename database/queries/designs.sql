-- name: ListCategories :many
SELECT * FROM categories ORDER BY position, name;

-- name: GetDesign :one
SELECT sqlc.embed(d), sqlc.embed(u)
FROM designs d JOIN users u ON u.id = d.owner_id
WHERE d.id = $1;

-- name: DesignsByIDs :many
SELECT sqlc.embed(d), sqlc.embed(u)
FROM designs d JOIN users u ON u.id = d.owner_id
WHERE d.id = ANY(@ids::bigint[]);

-- name: DesignCategories :many
SELECT c.* FROM categories c
JOIN design_categories dc ON dc.category_id = c.id
WHERE dc.design_id = $1
ORDER BY c.position;

-- name: DesignTags :many
SELECT t.name FROM tags t
JOIN design_tags dt ON dt.tag_id = t.id
WHERE dt.design_id = $1
ORDER BY t.name;

-- name: CountDesignsByOwner :one
SELECT count(*) FROM designs WHERE owner_id = $1;

-- name: CountListedDesignsByOwner :one
SELECT count(*) FROM designs
WHERE owner_id = $1 AND visibility = 'public' AND NOT is_hidden AND status = 'ready';

-- name: CreateDesign :one
INSERT INTO designs (owner_id, title, description, visibility, format)
VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: SetOriginalKey :exec
UPDATE designs SET original_file_key = $2 WHERE id = $1;

-- name: AddDesignCategories :exec
INSERT INTO design_categories (design_id, category_id)
SELECT @design_id::bigint, id FROM categories WHERE slug = ANY(@slugs::text[]);

-- name: CreateTags :exec
INSERT INTO tags (name) SELECT unnest(@names::text[]) ON CONFLICT (name) DO NOTHING;

-- name: AddDesignTags :exec
INSERT INTO design_tags (design_id, tag_id)
SELECT @design_id::bigint, id FROM tags WHERE name = ANY(@names::text[]);

-- name: MarkDesignReady :exec
UPDATE designs SET status = 'ready', status_message = '', width_px = $2, height_px = $3,
    default_width_mm = $4, thumbnail_key = $5, cut_shape = $6, silhouette_key = $7,
    cutlines_key = $8, art_radius = $9, updated_at = now()
WHERE id = $1;

-- name: SetDesignCutLines :exec
UPDATE designs SET cut_shape = $2, silhouette_key = $3, cutlines_key = $4, art_radius = $5, updated_at = now()
WHERE id = $1;

-- name: SetDesignArtRadius :exec
UPDATE designs SET art_radius = $2 WHERE id = $1;

-- name: SetDesignCutPreset :execrows
UPDATE designs SET cut_preset = $3, updated_at = now() WHERE id = $1 AND owner_id = $2;

-- name: MarkDesignFailed :exec
UPDATE designs SET status = 'failed', status_message = $2, updated_at = now() WHERE id = $1;

-- name: SetDesignVisibility :execrows
UPDATE designs SET visibility = $3, updated_at = now() WHERE id = $1 AND owner_id = $2;

-- name: UpdateDesignDetails :execrows
UPDATE designs SET title = $3, description = $4, visibility = $5, updated_at = now()
WHERE id = $1 AND owner_id = $2;

-- name: ClearDesignCategories :exec
DELETE FROM design_categories WHERE design_id = $1;

-- name: ClearDesignTags :exec
DELETE FROM design_tags WHERE design_id = $1;

-- name: SetDesignCutOffset :execrows
UPDATE designs SET cut_offset_mm = $3, updated_at = now() WHERE id = $1 AND owner_id = $2;

-- name: DeleteDesign :exec
DELETE FROM designs WHERE id = $1;

-- name: SetPrintPNGKey :exec
UPDATE designs SET print_png_key = $2 WHERE id = $1;

-- Every design the user owns, whatever its state.
-- name: DesignIDsByOwner :many
SELECT id FROM designs WHERE owner_id = $1 ORDER BY id;
