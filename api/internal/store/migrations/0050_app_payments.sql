-- Online payments of a project's app through its owner's own Razorpay
-- account (rak/web/app_payments.go): that one is connected, its mode (the keys'
-- test or live) and when. Never the keys: Inframan keeps them, as the
-- infrastructure's secrets the app's web service names. One a project,
-- deleted with it.
CREATE TABLE app_payments (
    project_id    uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    provider      text NOT NULL DEFAULT 'razorpay' CHECK (provider IN ('razorpay')),
    mode          text NOT NULL CHECK (mode IN ('test', 'live')),
    connected_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at    timestamptz NOT NULL DEFAULT clock_timestamp()
);
