-- Admins: who they are, the passkeys that confirm them, a log of what they
-- do, and the session state for the admin pages and for viewing the site as
-- someone else. Also when each person was last seen, for the admin pages.

-- +goose Up
-- People who can open /admin. Granted only from the command line
-- (`stickerbed admin grant`), never through the site.
CREATE TABLE admins (
    user_id          bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    -- The WebAuthn user handle for this admin's passkeys: random bytes, so
    -- authenticators never see the account's ID.
    passkey_user_id  bytea NOT NULL UNIQUE CHECK (length(passkey_user_id) BETWEEN 16 AND 64),
    created_at       timestamptz NOT NULL DEFAULT now(),
    -- SHA-256 of the one-time code that lets this admin add a passkey.
    -- `stickerbed admin grant` prints the code; using it clears these.
    setup_code_hash  bytea,
    setup_expires_at timestamptz,
    setup_attempts   int NOT NULL DEFAULT 0
);

-- Passkeys an admin confirms themselves with before the admin pages open.
CREATE TABLE admin_passkeys (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id       bigint NOT NULL REFERENCES admins (user_id) ON DELETE CASCADE,
    credential_id bytea NOT NULL UNIQUE,
    -- The go-webauthn Credential as JSON: public key, sign count and flags.
    credential    jsonb NOT NULL,
    name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_used_at  timestamptz
);

CREATE INDEX admin_passkeys_user_idx ON admin_passkeys (user_id);

-- What admins did, and grants made from the command line. Append-only.
CREATE TABLE admin_events (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- NULL for the command line, or once the admin's account is deleted.
    admin_id       bigint REFERENCES users (id) ON DELETE SET NULL,
    action         text NOT NULL,
    -- The person the action was about, if any.
    target_user_id bigint REFERENCES users (id) ON DELETE SET NULL,
    detail         text NOT NULL DEFAULT '',
    ip             text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX admin_events_created_idx ON admin_events (created_at DESC);
CREATE INDEX admin_events_target_idx ON admin_events (target_user_id, created_at DESC);

-- admin_confirmed_at: when this session's admin last confirmed with a
-- passkey. admin_ceremony: the WebAuthn challenge of a passkey check or a
-- passkey being added, kept here between its two steps. view_as_user_id:
-- whose account the admin is viewing the site as, since view_as_started_at.
ALTER TABLE sessions
    ADD COLUMN admin_confirmed_at timestamptz,
    ADD COLUMN admin_ceremony     jsonb,
    ADD COLUMN view_as_user_id    bigint REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN view_as_started_at timestamptz;

-- Updated at most once an hour per person, by the session check.
ALTER TABLE users ADD COLUMN last_seen_at timestamptz;

CREATE INDEX users_created_at_idx ON users (created_at DESC);

-- +goose Down
DROP INDEX users_created_at_idx;
ALTER TABLE users DROP COLUMN last_seen_at;
ALTER TABLE sessions
    DROP COLUMN view_as_started_at,
    DROP COLUMN view_as_user_id,
    DROP COLUMN admin_ceremony,
    DROP COLUMN admin_confirmed_at;
DROP TABLE admin_events;
DROP TABLE admin_passkeys;
DROP TABLE admins;
