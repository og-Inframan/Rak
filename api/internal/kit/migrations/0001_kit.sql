-- RAK Kit's first tables (docs/plans/kit.md): what each app used a day, and
-- the Google sign-ins under way. The kit keeps its tables in RAK's database,
-- each named kit_*, with no key into RAK's own: an app is its project's slug.
-- Every statement may run again.

-- What an app used of a kind (kit.KindOTP, KindSignIn, KindUpload) a UTC day:
-- what the quotas are held to, and what billing reads.
CREATE TABLE IF NOT EXISTS kit_usage (
    slug        text NOT NULL,
    kind        text NOT NULL,
    day         date NOT NULL,
    n           bigint NOT NULL CHECK (n >= 0),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (slug, kind, day)
);

-- A sign-in with Google started and not back from Google yet, known by the
-- sha256 of the kit's own state: the app's return address, state and PKCE
-- challenge, and the kit's own nonce and PKCE verifier with Google. Taken
-- (deleted) by the callback that carries its state.
CREATE TABLE IF NOT EXISTS kit_signins (
    state_hash      bytea PRIMARY KEY,
    slug            text NOT NULL,
    return_to       text NOT NULL,
    app_state       text NOT NULL,
    code_challenge  text NOT NULL,
    nonce           text NOT NULL,
    verifier        text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS kit_signins_expires ON kit_signins (expires_at);

-- The one-time code a sign-in hands the app, known by its sha256 alone, bound
-- to the app and its PKCE challenge, with who signed in. Taken (deleted) by
-- the first exchange that presents it.
CREATE TABLE IF NOT EXISTS kit_signin_codes (
    code_hash       bytea PRIMARY KEY,
    slug            text NOT NULL,
    code_challenge  text NOT NULL,
    provider        text NOT NULL,
    sub             text NOT NULL,
    email           text NOT NULL,
    email_verified  boolean NOT NULL,
    name            text NOT NULL,
    picture         text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS kit_signin_codes_expires ON kit_signin_codes (expires_at);
