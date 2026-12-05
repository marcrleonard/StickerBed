-- Lets an admin stop an account from signing in.

-- +goose Up
-- Set from the admin pages. A disabled account can't start a session and
-- its sessions stop working; what it made stays on the site.
ALTER TABLE users ADD COLUMN is_disabled boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE users DROP COLUMN is_disabled;
