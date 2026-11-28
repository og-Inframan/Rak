-- RAK's admin console (store/admin.go): the audit log of every admin action
-- and of every time an admin read a customer's conversation, and the indexes
-- its lists across every customer read by.
--
-- (Numbered 0020: 0018 and 0019 are the gallery's featured apps and
-- WhatsApp, on their own tracks. It depends on nothing after 0017, and a
-- version runs whenever it is not yet applied, so the three merge in any
-- order.)

-- One row an action: who did it (their account, and their email as it was),
-- what, about which account and which project, why, and what it changed.
-- The account and the project are not foreign keys: the log outlives what it
-- names.
CREATE TABLE admin_audit (
    id           bigserial PRIMARY KEY,
    at           timestamptz NOT NULL DEFAULT clock_timestamp(),
    admin_id     uuid,
    admin_email  text NOT NULL CHECK (admin_email <> ''),
    action       text NOT NULL CHECK (action ~ '^[a-z][a-z_]*(\.[a-z][a-z_]*)*$'),
    user_id      uuid,
    project_id   uuid,
    reason       text NOT NULL DEFAULT '' CHECK (length(reason) <= 500),
    details      jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(details) = 'object')
);
CREATE INDEX admin_audit_at ON admin_audit (at DESC, id DESC);
CREATE INDEX admin_audit_user ON admin_audit (user_id, at DESC) WHERE user_id IS NOT NULL;
CREATE INDEX admin_audit_project ON admin_audit (project_id, at DESC) WHERE project_id IS NOT NULL;
CREATE INDEX admin_audit_action ON admin_audit (action, at DESC);

-- Accounts, newest first.
CREATE INDEX users_created ON users (created_at DESC, id DESC);

-- A project's last activity reads its newest build by when it was written.
CREATE INDEX builds_project_updated ON builds (project_id, updated_at DESC);

-- Failures, newest first, and what ended in a period.
CREATE INDEX builds_failed ON builds (finished_at DESC) WHERE status = 'failed';
CREATE INDEX builds_finished ON builds (finished_at) WHERE finished_at IS NOT NULL;

-- Payments, newest first, and the paid ones by when they were paid.
CREATE INDEX payments_created ON payments (created_at DESC, id DESC);
CREATE INDEX payments_paid ON payments (paid_at) WHERE status = 'paid';

-- The credits granted in a period, by when each period starts.
CREATE INDEX credit_periods_starts ON credit_periods (starts_at);
