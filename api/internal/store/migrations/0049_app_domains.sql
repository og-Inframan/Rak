-- A customer's own domains: each of a
-- project's apps may be served at domains its owner has, beside its
-- automatic address. RAK adds a domain to Inframan once its owner's DNS
-- points at Prod's ingress, Inframan issues its certificate, and RAK writes
-- it into the app's web service in the repository's inframan.yaml, whose
-- release serves it.
CREATE TABLE app_domains (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL,
    -- The project's app it serves: "" for the main app, else an app's name.
    app          text NOT NULL DEFAULT '',
    -- The domain, as RAK keeps it: lower case, no scheme, no trailing dot.
    domain       text NOT NULL CHECK (domain = lower(domain) AND length(domain) BETWEEN 3 AND 253),
    -- dns: waiting for its owner's DNS record; issuing: Inframan issues its
    -- certificate; connecting: RAK writes it into the app and its release
    -- serves it; live: served; failed: Inframan could not issue its
    -- certificate (error says why); removing: its owner took it away, and RAK
    -- takes it out of the app and off Inframan; detached: out of the app,
    -- still on Inframan, which RAK's staff remove it from.
    state        text NOT NULL DEFAULT 'dns'
        CHECK (state IN ('dns', 'issuing', 'connecting', 'live', 'failed', 'removing', 'detached')),
    -- Inframan's ID of the domain, once added there.
    inframan_id  text NOT NULL DEFAULT '',
    -- What went wrong last, in words for its owner; "" for nothing.
    error        text NOT NULL DEFAULT '' CHECK (length(error) <= 1000),
    -- The commit that wrote it into the app's inframan.yaml, and when.
    commit_sha   text NOT NULL DEFAULT '',
    committed_at timestamptz,
    -- When RAK last looked at it (a claim of the look, so one replica looks).
    checked_at   timestamptz,
    live_at      timestamptz,
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (project_id, app) REFERENCES apps (project_id, name) ON DELETE CASCADE
);

-- A domain is one app's: Inframan serves it for one service.
CREATE UNIQUE INDEX app_domains_domain ON app_domains (domain);
CREATE INDEX app_domains_project ON app_domains (project_id, created_at);
CREATE INDEX app_domains_due ON app_domains (state, checked_at);
