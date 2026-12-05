-- The schema as it was when production data started being kept. Don't edit
-- this file: add numbered migrations after it.

-- +goose Up
CREATE TABLE users (
    id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- Lowercase letters, digits and underscores. Shown as @handle.
    handle                text NOT NULL UNIQUE CHECK (handle ~ '^[a-z0-9][a-z0-9_]{2,29}$'),
    display_name          text NOT NULL DEFAULT '',
    avatar_url            text NOT NULL DEFAULT '',
    -- Everyone is on 'free' in v1. Kept so paid tiers need no schema change.
    plan                  text NOT NULL DEFAULT 'free',
    -- Optional sheet builder default.
    default_cut_offset_mm numeric(2,1) CHECK (
        default_cut_offset_mm BETWEEN 0 AND 5
        AND mod(default_cut_offset_mm * 2, 1) = 0
    ),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    -- What a maker says about themselves on their profile, and links to their
    -- shop and social accounts (https URLs, checked by the app).
    bio                   text NOT NULL DEFAULT '' CHECK (length(bio) <= 200),
    links                 text[] NOT NULL DEFAULT '{}' CHECK (cardinality(links) <= 4)
);

CREATE TABLE identities (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id          bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider         text NOT NULL CHECK (provider IN ('google', 'apple', 'github')),
    provider_user_id text NOT NULL,
    email            text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider, provider_user_id)
);

CREATE INDEX identities_user_id_idx ON identities (user_id);

CREATE TABLE sessions (
    -- SHA-256 of the cookie token. The raw token is never stored.
    token_hash bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

CREATE TABLE categories (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug     text NOT NULL UNIQUE,
    name     text NOT NULL,
    position int  NOT NULL DEFAULT 0
);

INSERT INTO categories (slug, name, position) VALUES
    ('animals',  'Animals',  1),
    ('plants',   'Plants',   2),
    ('food',     'Food',     3),
    ('quotes',   'Quotes',   4),
    ('space',    'Space',    5),
    ('retro',    'Retro',    6),
    ('kawaii',   'Kawaii',   7),
    ('holidays', 'Holidays', 8),
    ('planner',  'Planner',  9);

CREATE TABLE designs (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id          bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title             text NOT NULL CHECK (length(title) BETWEEN 1 AND 80),
    description       text NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
    visibility        text NOT NULL DEFAULT 'public' CHECK (visibility IN ('public', 'private')),
    -- Manual takedown flag. Hidden designs are shown only to their owner.
    is_hidden         boolean NOT NULL DEFAULT false,
    -- Always 0 in v1. Kept so paid designs need no schema change.
    price_cents       int NOT NULL DEFAULT 0 CHECK (price_cents >= 0),
    -- processing: waiting for the thumbnail job. ready: listed. failed: see status_message.
    status            text NOT NULL DEFAULT 'processing' CHECK (status IN ('processing', 'ready', 'failed')),
    status_message    text NOT NULL DEFAULT '',
    format            text NOT NULL CONSTRAINT designs_format_check CHECK (format IN ('png', 'svg', 'jpg')),
    original_file_key text NOT NULL DEFAULT '',
    width_px          int NOT NULL DEFAULT 0,
    height_px         int NOT NULL DEFAULT 0,
    default_width_mm  numeric(6,1) NOT NULL DEFAULT 50 CHECK (default_width_mm > 0),
    thumbnail_key     text NOT NULL DEFAULT '',
    -- The artwork mask PNG, used to recompute cut lines at other sizes.
    silhouette_key    text NOT NULL DEFAULT '',
    star_count        int NOT NULL DEFAULT 0,
    download_count    int NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    -- Recomputed periodically from recent stars and downloads.
    trending_score    int NOT NULL DEFAULT 0,
    -- A print-resolution PNG of an SVG design, made on first PNG download.
    print_png_key     text NOT NULL DEFAULT '',
    -- contour: the cut follows the artwork's transparent edge.
    -- rectangle: the image has no transparency, so the cut follows its border
    -- (with rounded corners).
    cut_shape         text NOT NULL DEFAULT 'contour' CHECK (cut_shape IN ('contour', 'rectangle')),
    -- JSON with the design's cut line at every offset, in mm at default size.
    cutlines_key      text NOT NULL DEFAULT '',
    -- The cut line offset the maker chose for this design. NULL means they
    -- haven't chosen one, so the site default is used.
    cut_offset_mm     numeric(2,1) CHECK (
        cut_offset_mm BETWEEN 0 AND 5 AND mod(cut_offset_mm * 2, 1) = 0
    ),
    -- The cut shape the maker chose in place of a cut line that follows the
    -- artwork; NULL means follow it.
    cut_preset        text CHECK (cut_preset IN ('circle', 'square', 'rectangle')),
    -- How far the artwork reaches from the center of its canvas, as a share
    -- of the canvas width, so a circle cut can fit the artwork; NULL until it
    -- is measured.
    art_radius        real CHECK (art_radius > 0)
);

CREATE INDEX designs_owner_idx ON designs (owner_id, created_at DESC);
-- Public browse listing, newest first.
CREATE INDEX designs_listed_idx ON designs (created_at DESC, id DESC)
    WHERE visibility = 'public' AND NOT is_hidden AND status = 'ready';
CREATE INDEX designs_trending_idx ON designs (trending_score DESC, star_count DESC, created_at DESC)
    WHERE visibility = 'public' AND NOT is_hidden AND status = 'ready';
CREATE INDEX designs_downloads_idx ON designs (download_count DESC, created_at DESC)
    WHERE visibility = 'public' AND NOT is_hidden AND status = 'ready';

CREATE TABLE design_categories (
    design_id   bigint NOT NULL REFERENCES designs (id) ON DELETE CASCADE,
    category_id bigint NOT NULL REFERENCES categories (id) ON DELETE CASCADE,
    PRIMARY KEY (design_id, category_id)
);

CREATE INDEX design_categories_category_idx ON design_categories (category_id);

CREATE TABLE tags (
    id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(name) <= 30)
);

CREATE TABLE design_tags (
    design_id bigint NOT NULL REFERENCES designs (id) ON DELETE CASCADE,
    tag_id    bigint NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
    PRIMARY KEY (design_id, tag_id)
);

CREATE INDEX design_tags_tag_idx ON design_tags (tag_id);

CREATE TABLE jobs (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind         text NOT NULL,
    payload      jsonb NOT NULL DEFAULT '{}',
    status       text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed')),
    attempts     int NOT NULL DEFAULT 0,
    max_attempts int NOT NULL DEFAULT 5,
    run_at       timestamptz NOT NULL DEFAULT now(),
    locked_at    timestamptz,
    last_error   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- Workers claim the oldest due queued job.
CREATE INDEX jobs_queued_idx ON jobs (run_at, id) WHERE status = 'queued';

-- Who has a design starred now; removing a star deletes the row.
CREATE TABLE stars (
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    design_id  bigint NOT NULL REFERENCES designs (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, design_id)
);

CREATE INDEX stars_design_idx ON stars (design_id, created_at);

-- Append-only. Downloading needs an account. Every download is recorded,
-- but only one per user per design per day counts toward the design's
-- download count and trending.
CREATE TABLE downloads (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    design_id  bigint NOT NULL REFERENCES designs (id) ON DELETE CASCADE,
    -- NULL once the user is deleted (and for the made-up sample downloads).
    user_id    bigint REFERENCES users (id) ON DELETE SET NULL,
    format     text NOT NULL CONSTRAINT downloads_format_check CHECK (format IN ('png', 'svg', 'jpg')),
    created_at timestamptz NOT NULL DEFAULT now(),
    counted    boolean NOT NULL DEFAULT true
);

CREATE INDEX downloads_design_idx ON downloads (design_id, created_at);
CREATE INDEX downloads_recent_user_idx ON downloads (design_id, user_id, created_at) WHERE counted;

-- A history of stars: every star and unstar. Append-only.
CREATE TABLE star_events (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- NULL once the user is deleted.
    user_id    bigint REFERENCES users (id) ON DELETE SET NULL,
    design_id  bigint NOT NULL REFERENCES designs (id) ON DELETE CASCADE,
    starred    boolean NOT NULL, -- false for an unstar
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX star_events_design_idx ON star_events (design_id, created_at);
CREATE INDEX star_events_user_idx ON star_events (user_id, created_at);

CREATE TABLE sheets (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id      bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    visibility    text NOT NULL DEFAULT 'private' CHECK (visibility IN ('public', 'private')),
    cut_offset_mm numeric(2,1) NOT NULL DEFAULT 2 CHECK (
        cut_offset_mm BETWEEN 0 AND 5 AND mod(cut_offset_mm * 2, 1) = 0
    ),
    -- {"items": [{"type": "design"|"text", ...}]}. Each item carries its
    -- size, rotation, position and per-sticker adjustments.
    layout        jsonb NOT NULL DEFAULT '{"items": []}',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX sheets_owner_idx ON sheets (owner_id, updated_at DESC);

CREATE TABLE sheet_exports (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sheet_id       bigint NOT NULL REFERENCES sheets (id) ON DELETE CASCADE,
    -- Who asked for it: the sheet's owner, or a visitor to a public sheet.
    user_id        bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    status         text NOT NULL DEFAULT 'processing' CHECK (status IN ('processing', 'ready', 'failed')),
    status_message text NOT NULL DEFAULT '',
    png_key        text NOT NULL DEFAULT '',
    svg_key        text NOT NULL DEFAULT '',
    stickers       int NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now(),
    finished_at    timestamptz
);

CREATE INDEX sheet_exports_sheet_idx ON sheet_exports (sheet_id, id DESC);

-- Cutter settings a person found for a material, usually with the test cut
-- page: one row per kind of cut. A kiss cut goes through the sticker but
-- leaves the backing whole; a through cut goes through everything. The
-- numbers are Silhouette's own (force 1-33, speed 1-30, AutoBlade depth 0-10).
CREATE TABLE cut_settings (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    material   text NOT NULL CHECK (char_length(material) BETWEEN 1 AND 60),
    cut        text NOT NULL CHECK (cut IN ('kiss', 'through')),
    force      int NOT NULL CHECK (force BETWEEN 1 AND 33),
    speed      int NOT NULL CHECK (speed BETWEEN 1 AND 30),
    depth      int NOT NULL CHECK (depth BETWEEN 0 AND 10),
    passes     int NOT NULL CHECK (passes BETWEEN 1 AND 3),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- "Matte vinyl" and "matte vinyl" are the same material.
CREATE UNIQUE INDEX cut_settings_material_idx ON cut_settings (user_id, lower(material), cut);

-- +goose Down
DROP TABLE cut_settings;
DROP TABLE sheet_exports;
DROP TABLE sheets;
DROP TABLE star_events;
DROP TABLE downloads;
DROP TABLE stars;
DROP TABLE jobs;
DROP TABLE design_tags;
DROP TABLE tags;
DROP TABLE design_categories;
DROP TABLE designs;
DROP TABLE categories;
DROP TABLE sessions;
DROP TABLE identities;
DROP TABLE users;
