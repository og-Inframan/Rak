-- What's new (api/internal/whatsnew): each customer-facing change RAK ships
-- is a line of its "what's new", and the release that brings lines nobody was
-- told yet tells every customer, once, by email and on WhatsApp.
--
-- (0033: the custom domains, versions and payments tracks, merged before
-- this one, take 0030 to 0032 between them. Renumber this one at merge if
-- another takes 0033: two migrations of one number stop the api at boot.)

-- One release's news: the lines of the entries it was the first to bring, as
-- they read then, in the order its message lists them. The message is made
-- from these alone, so it is the same whichever replica sends it, and after
-- a later release edits or removes an entry.
CREATE TABLE whats_new_batches (
    id          bigserial PRIMARY KEY,
    entries     text[] NOT NULL CHECK (cardinality(entries) > 0),
    lines       text[] NOT NULL CHECK (cardinality(lines) = cardinality(entries)),
    -- Inframan's revision of the release that brought it, where its webhook
    -- said.
    revision    integer,
    started_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- Each entry told, and the batch that told it: an entry is told once, by the
-- first release that has it.
CREATE TABLE whats_new_entries (
    id        text PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{1,62}$'),
    batch_id  bigint NOT NULL REFERENCES whats_new_batches (id) ON DELETE CASCADE,
    told_at   timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- What a batch came to for each account and channel: claimed (sending)
-- before it is sent, so it goes once whichever replica sends it and however
-- often the webhook comes; sent, skipped (and why) or failed (tried again,
-- a few times). No message text and no address is kept.
CREATE TABLE whats_new_sends (
    batch_id    bigint NOT NULL REFERENCES whats_new_batches (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    channel     text NOT NULL CHECK (channel IN ('email', 'whatsapp')),
    state       text NOT NULL CHECK (state IN ('sending', 'sent', 'skipped', 'failed')),
    attempts    integer NOT NULL DEFAULT 0,
    note        text NOT NULL DEFAULT '' CHECK (length(note) <= 300),
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    sent_at     timestamptz,
    PRIMARY KEY (batch_id, user_id, channel)
);
CREATE INDEX whats_new_sends_failed ON whats_new_sends (batch_id, channel, updated_at) WHERE state = 'failed';
CREATE INDEX whats_new_sends_emails ON whats_new_sends (updated_at) WHERE channel = 'email' AND state IN ('sending', 'sent');
