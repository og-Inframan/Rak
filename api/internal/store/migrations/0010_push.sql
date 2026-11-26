-- Notifications (rak/docs/plans/live-build/R4.md): a customer told of their
-- build's moments where they are not looking, by a push to their phone or
-- browser (Web Push) and by email.
--
-- (0007 to 0009 are other tracks'.)

-- A browser's push subscription, its customer's. The endpoint names the
-- browser to its push service: one row a browser, which moves to whoever
-- subscribed it last.
CREATE TABLE push_subscriptions (
    id            uuid PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    endpoint      text NOT NULL UNIQUE CHECK (length(endpoint) BETWEEN 1 AND 2048),
    p256dh        text NOT NULL CHECK (length(p256dh) BETWEEN 1 AND 200),
    auth          text NOT NULL CHECK (length(auth) BETWEEN 1 AND 100),
    user_agent    text NOT NULL DEFAULT '' CHECK (length(user_agent) <= 300),
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    last_sent_at  timestamptz
);
CREATE INDEX push_subscriptions_user ON push_subscriptions (user_id, updated_at DESC);

-- Emails of a customer's moments: on unless they turn them off (on the
-- account page, or by an email's unsubscribe link).
ALTER TABLE users ADD COLUMN email_notices boolean NOT NULL DEFAULT true;

-- Whether a customer has a project's page in front of them: its page beats
-- while it is visible, and says when it is hidden. A moment they are
-- looking at is told on the page alone.
CREATE TABLE project_presence (
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    visible_at  timestamptz,
    hidden_at   timestamptz,
    PRIMARY KEY (user_id, project_id)
);

-- When notifications began: no moment from before is told.
CREATE TABLE notify_state (
    one         boolean PRIMARY KEY DEFAULT true CHECK (one),
    started_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO notify_state DEFAULT VALUES;

-- Each moment, claimed once by the replica that tells it, and what it came
-- to: its push, and its email (sent a little after the moment, unless the
-- customer saw it meanwhile, at most a few an hour a project).
CREATE TABLE notify_moments (
    message_id         bigint PRIMARY KEY REFERENCES messages (id) ON DELETE CASCADE,
    project_id         uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id            uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind               text NOT NULL CHECK (kind IN
                           ('live', 'all_live', 'change_live', 'failed', 'credits', 'waits', 'none')),
    at                 timestamptz NOT NULL,
    words              jsonb,
    pushed             integer NOT NULL DEFAULT 0 CHECK (pushed >= 0),
    push_note          text NOT NULL DEFAULT '',
    email_state        text NOT NULL DEFAULT 'none' CHECK (email_state IN
                           ('none', 'due', 'sending', 'sent', 'skipped', 'failed')),
    email_due_at       timestamptz,
    email_lease_until  timestamptz,
    email_attempts     integer NOT NULL DEFAULT 0,
    email_sent_at      timestamptz,
    email_note         text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX notify_moments_email ON notify_moments (email_due_at) WHERE email_state IN ('due', 'sending');
CREATE INDEX notify_moments_project_sent ON notify_moments (project_id, email_sent_at) WHERE email_state = 'sent';
CREATE INDEX notify_moments_project_pushed ON notify_moments (project_id, created_at) WHERE pushed > 0;

-- The assistant's messages by time, for the moments read from them.
CREATE INDEX messages_moment_sources ON messages (created_at) WHERE role = 'assistant' AND kind IN ('notice', 'text');
