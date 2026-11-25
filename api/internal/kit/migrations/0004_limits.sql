-- The tries the kit's rate limits count (one-time codes: a phone's and an
-- app's visitor's sends), kept in Postgres so every replica of the kit counts
-- them together. A row a try a limit's key; rows older than the longest
-- window (an hour) are swept. Idempotent, so it may be applied again.
CREATE TABLE IF NOT EXISTS kit_rate_hits (
    id  bigserial   PRIMARY KEY,
    key text        NOT NULL,
    at  timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS kit_rate_hits_key_at ON kit_rate_hits (key, at);
CREATE INDEX IF NOT EXISTS kit_rate_hits_at ON kit_rate_hits (at);
