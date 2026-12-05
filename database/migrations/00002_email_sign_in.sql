-- Email sign-in: an 'email' identity provider and one-time codes.

-- +goose Up
ALTER TABLE identities DROP CONSTRAINT identities_provider_check;
ALTER TABLE identities ADD CONSTRAINT identities_provider_check
    CHECK (provider IN ('google', 'apple', 'github', 'email'));

-- One-time codes for email sign-in and for linking an email address to an
-- account. The browser that asked for the code holds a random token in a
-- cookie; only hashes of the token and the code are stored.
CREATE TABLE email_codes (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    token_hash   bytea NOT NULL UNIQUE,
    -- SHA-256 of the token followed by the code, so a leaked row can't be
    -- checked against all million codes without the token.
    code_hash    bytea NOT NULL,
    -- Lowercased and trimmed.
    email        text NOT NULL,
    -- Set when a signed-in person is linking this address to their account.
    link_user_id bigint REFERENCES users (id) ON DELETE CASCADE,
    next         text NOT NULL DEFAULT '/',
    attempts     int NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz
);

-- Counting recent codes per address, to limit how often one is sent.
CREATE INDEX email_codes_email_created_at_idx ON email_codes (email, created_at);
CREATE INDEX email_codes_created_at_idx ON email_codes (created_at);

-- +goose Down
DROP TABLE email_codes;
DELETE FROM identities WHERE provider = 'email';
ALTER TABLE identities DROP CONSTRAINT identities_provider_check;
ALTER TABLE identities ADD CONSTRAINT identities_provider_check
    CHECK (provider IN ('google', 'apple', 'github'));
