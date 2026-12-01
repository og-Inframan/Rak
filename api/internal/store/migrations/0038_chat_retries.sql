-- Retry (store/retries.go): the customer, or RAK's staff on their behalf,
-- asks the planner again for its answer to the project's last message. The
-- answer it replaces is kept, its messages marked replaced by the retry, so
-- the admin console can show it; every other read of the transcript leaves
-- it out. One retry of a project runs at a time. A customer's message keeps
-- whether it was sent on WhatsApp, where a retry's answer to it is told too.
--
-- (Numbered 0038: 0030 to 0036 are other tracks'.)

CREATE TABLE chat_retries (
    id                bigserial PRIMARY KEY,
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- Denormalized from the project, for the customer's hourly limit, which
    -- counts their own retries as messages.
    user_id           uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- The customer's message asked again: never a new message of theirs.
    message_id        bigint NOT NULL REFERENCES messages (id) ON DELETE CASCADE,
    -- Who asked: the customer, or an admin of RAK's, kept as the audit log
    -- keeps one. An admin's retry is RAK's to pay for.
    by_admin          boolean NOT NULL DEFAULT false,
    admin_id          uuid REFERENCES users (id) ON DELETE SET NULL,
    admin_email       text NOT NULL DEFAULT '',
    -- The newest message of the transcript as it began: the replaced
    -- answer is at or before it, the retry's own after it.
    after_message_id  bigint NOT NULL,
    status            text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'answered', 'failed')),
    -- The planner's answer it got (role assistant, kind text).
    reply_id          bigint REFERENCES messages (id) ON DELETE SET NULL,
    -- What the planner's answer cost, whoever paid for it.
    cost_micros       bigint NOT NULL DEFAULT 0 CHECK (cost_micros >= 0),
    started_at        timestamptz NOT NULL DEFAULT clock_timestamp(),
    finished_at       timestamptz,
    CHECK ((status = 'running') = (finished_at IS NULL)),
    CHECK (by_admin OR (admin_id IS NULL AND admin_email = ''))
);
-- The guard: one retry of a project runs at a time.
CREATE UNIQUE INDEX chat_retries_one_running ON chat_retries (project_id) WHERE finished_at IS NULL;
CREATE INDEX chat_retries_project ON chat_retries (project_id, id);
CREATE INDEX chat_retries_customer ON chat_retries (user_id, started_at) WHERE NOT by_admin;

ALTER TABLE messages
    ADD COLUMN replaced_at timestamptz,
    ADD COLUMN replaced_by bigint REFERENCES chat_retries (id),
    ADD CONSTRAINT messages_replaced CHECK ((replaced_at IS NULL) = (replaced_by IS NULL)),
    -- A customer's message sent on WhatsApp: a retry's answer to it is told
    -- there too, where its answers go. Every message from before reads as
    -- sent on the web.
    ADD COLUMN via_whatsapp boolean NOT NULL DEFAULT false;
