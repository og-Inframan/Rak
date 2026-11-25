-- Plans and credits (rak/docs/plans/plans-and-credits.md). Every account
-- that exists is on Free from here: the column's default. Its first period,
-- and so its first 8 credits, is made the first time it is read.

ALTER TABLE users
    ADD COLUMN plan       text NOT NULL DEFAULT 'free' CHECK (plan IN ('free', 'go_live', 'pro')),
    ADD COLUMN plan_until timestamptz;

-- The agents and hosting the project's repository was last written with
-- ("lite/scale_to_zero"); '' for one made before plans, which the plan sync
-- rewrites.
ALTER TABLE projects ADD COLUMN applied_shape text NOT NULL DEFAULT '';

-- Which planner a conversation is with; one from before plans is the full
-- one's.
ALTER TABLE conversations
    ADD COLUMN planner text NOT NULL DEFAULT 'full' CHECK (planner IN ('full', 'lite'));

-- A month of an account's credits.
CREATE TABLE credit_periods (
    id            uuid PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    plan          text NOT NULL CHECK (plan IN ('free', 'go_live', 'pro')),
    starts_at     timestamptz NOT NULL,
    ends_at       timestamptz NOT NULL CHECK (ends_at > starts_at),
    granted_milli bigint NOT NULL CHECK (granted_milli >= 0),
    UNIQUE (user_id, starts_at)
);
CREATE INDEX credit_periods_user ON credit_periods (user_id, starts_at DESC);

-- What each piece of work was charged: once per ref.
CREATE TABLE credit_entries (
    id          bigserial PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    period_id   uuid NOT NULL REFERENCES credit_periods (id) ON DELETE CASCADE,
    project_id  uuid REFERENCES projects (id) ON DELETE SET NULL,
    milli       bigint NOT NULL,
    ref         text NOT NULL CHECK (ref IN ('planner_turn', 'build_run', 'sms', 'admin')),
    ref_id      text NOT NULL,
    note        text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (ref, ref_id)
);
CREATE INDEX credit_entries_user ON credit_entries (user_id, id DESC);
CREATE INDEX credit_entries_period ON credit_entries (period_id);
CREATE INDEX credit_entries_created ON credit_entries (created_at);

-- Purchases through the payment gateway.
CREATE TABLE payments (
    id            uuid PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    product       text NOT NULL CHECK (product IN ('go_live_month', 'go_live_year', 'pro_month', 'done_for_you')),
    amount_paise  bigint NOT NULL CHECK (amount_paise > 0),
    gst_paise     bigint NOT NULL CHECK (gst_paise >= 0),
    status        text NOT NULL DEFAULT 'created' CHECK (status IN ('created', 'paid', 'failed')),
    order_id      text NOT NULL UNIQUE,
    payment_id    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    paid_at       timestamptz
);
CREATE INDEX payments_user ON payments (user_id, created_at DESC);

-- Each app's test phone numbers, with their fixed codes hashed.
CREATE TABLE project_test_numbers (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    phone       text NOT NULL CHECK (phone ~ '^[0-9]{8,15}$'),
    code_hash   bytea NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id, phone)
);
