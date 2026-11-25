-- RAK Kit's image uploads (track K3, docs/plans/kit.md): each upload as the
-- kit kept it, and the tickets used. Idempotent, and it stands alone: it reads
-- no table of the kit's other migrations.

-- An upload, written again by the kit: its object in the media bucket
-- (apps/<slug>/<file>), and its type, size and dimensions as written.
CREATE TABLE IF NOT EXISTS kit_media (
    object       text PRIMARY KEY CHECK (object LIKE 'apps/%'),
    app_slug     text NOT NULL,
    content_type text NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png')),
    width        integer NOT NULL CHECK (width > 0),
    height       integer NOT NULL CHECK (height > 0),
    bytes        bigint NOT NULL CHECK (bytes > 0),
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS kit_media_app ON kit_media (app_slug, created_at);

-- A ticket is good for one upload: its nonce is kept here once it is used,
-- until an hour past its expiry (a ticket that old is refused by its own).
CREATE TABLE IF NOT EXISTS kit_media_tickets (
    nonce       text PRIMARY KEY,
    app_slug    text NOT NULL,
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS kit_media_tickets_expiry ON kit_media_tickets (expires_at);
