-- Sharing pictures to the site from a phone: share keys for the iPhone
-- shortcut, and pictures waiting to be uploaded.

-- +goose Up
-- A share key lets a shortcut send pictures to its owner's account. It
-- can do nothing else. Only the SHA-256 hash of the key is kept.
CREATE TABLE share_keys (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         text NOT NULL,
    token_hash   bytea NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX share_keys_user_id_idx ON share_keys (user_id);

-- A picture shared to the site, kept until it's uploaded or for a day.
-- The upload page loads it into the form; nothing is listed until the
-- person uploads it there. The id is random and goes in the page's URL.
CREATE TABLE shared_pictures (
    id           text PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    file_key     text NOT NULL,
    content_type text NOT NULL,
    filename     text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX shared_pictures_user_id_idx ON shared_pictures (user_id);
CREATE INDEX shared_pictures_created_at_idx ON shared_pictures (created_at);

-- +goose Down
DROP TABLE shared_pictures;
DROP TABLE share_keys;
