-- RAK on WhatsApp (rak/docs/plans/whatsapp.md): a person makes an app by
-- chatting with RAK's WhatsApp number, approves its plan there, and hears of
-- its build there.
--
-- (0019: another track's migration, 0018_gallery_featured.sql on
-- claude/rak-run-fixes, takes 0018. Renumber this one at merge if the order
-- comes out otherwise: two migrations of one number stop the api at boot.)

-- A WhatsApp number and the account it is: one number an account, one
-- account a number. A number RAK did not know is an account of its own on
-- Free (users.google_sub 'whatsapp:<number>', no email); a web account links
-- its number with a one-time code it sends from WhatsApp. The number is
-- digits alone, its country's code first, as WhatsApp gives it
-- (919876543210).
CREATE TABLE whatsapp_numbers (
    phone              text PRIMARY KEY CHECK (phone ~ '^[1-9][0-9]{7,14}$'),
    user_id            uuid NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    -- The project its messages go to now; the newest where it is gone.
    project_id         uuid REFERENCES projects (id) ON DELETE SET NULL,
    -- "stop": no updates are sent to it; its own messages are still answered.
    opted_out          boolean NOT NULL DEFAULT false,
    -- Its newest message: WhatsApp's customer-service window, in which
    -- anything may be sent, is the 24 hours after it.
    last_inbound_at    timestamptz,
    -- When it was last told its credits were low (once a day at most).
    credits_warned_at  timestamptz,
    linked_at          timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- A web account's one-time code, sent from WhatsApp to link the number it
-- comes from. Kept by its hash; one an account at a time.
CREATE TABLE whatsapp_link_codes (
    code_hash   bytea PRIMARY KEY,
    user_id     uuid NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    expires_at  timestamptz NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- A one-time sign-in link, sent on WhatsApp to open the web as the number's
-- account: short-lived, used once, kept by its hash.
CREATE TABLE whatsapp_signins (
    token_hash  bytea PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    next        text NOT NULL DEFAULT '/projects' CHECK (next ~ '^/[^/\\]' AND length(next) <= 300),
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX whatsapp_signins_expires ON whatsapp_signins (expires_at);

-- Each message received, by WhatsApp's own ID, so one delivered twice is
-- handled once; queued for the bot, whichever replica takes it. Its text is
-- kept until it is handled, then forgotten.
CREATE TABLE whatsapp_inbox (
    id           text PRIMARY KEY CHECK (length(id) BETWEEN 1 AND 300),
    phone        text NOT NULL CHECK (phone ~ '^[1-9][0-9]{7,14}$'),
    -- The name the person's WhatsApp profile gives, for a new account.
    name         text NOT NULL DEFAULT '' CHECK (length(name) <= 200),
    kind         text NOT NULL CHECK (kind IN ('text', 'reply', 'other')),
    text         text NOT NULL DEFAULT '' CHECK (length(text) <= 8000),
    reply_id     text NOT NULL DEFAULT '' CHECK (length(reply_id) <= 300),
    sent_at      timestamptz,
    received_at  timestamptz NOT NULL,
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN
                     ('pending', 'working', 'done', 'dropped', 'failed')),
    attempts     integer NOT NULL DEFAULT 0,
    lease_until  timestamptz,
    done_at      timestamptz,
    note         text NOT NULL DEFAULT ''
);
CREATE INDEX whatsapp_inbox_open ON whatsapp_inbox (received_at) WHERE state IN ('pending', 'working');
CREATE INDEX whatsapp_inbox_phone ON whatsapp_inbox (phone, received_at);

-- Each message RAK sent, by WhatsApp's ID for it, and what became of it as
-- the webhook's statuses say: no text is kept.
CREATE TABLE whatsapp_sent (
    id          text PRIMARY KEY CHECK (length(id) BETWEEN 1 AND 300),
    phone       text NOT NULL,
    kind        text NOT NULL,
    -- What it was for: "moment:<message id>", "answer", "signin" and so on.
    ref         text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'accepted',
    error       text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX whatsapp_sent_phone ON whatsapp_sent (phone, created_at);

-- A moment told on WhatsApp too (notify), and why not where it was not.
ALTER TABLE notify_moments ADD COLUMN whatsapp_sent boolean NOT NULL DEFAULT false;
ALTER TABLE notify_moments ADD COLUMN whatsapp_note text NOT NULL DEFAULT '';
