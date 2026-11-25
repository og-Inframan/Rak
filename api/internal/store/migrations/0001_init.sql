-- RAK's first schema: customers and their sessions, projects, the planner's
-- conversations and messages, specs, change requests, and builds with their
-- events. Timestamps a transaction writes more than once use clock_timestamp(),
-- so rows made in one transaction still read in the order they were made.

CREATE TABLE users (
    id          uuid PRIMARY KEY,
    email       text NOT NULL,
    name        text NOT NULL DEFAULT '',
    google_sub  text NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- A session is known by the sha256 of its secret alone: the cookie holds the
-- secret, and a copy of this table signs no one in.
CREATE TABLE sessions (
    secret_hash bytea PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at  timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE projects (
    id                  uuid PRIMARY KEY,
    user_id             uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name                text NOT NULL,
    -- The repository's, the application's and the namespace's name.
    slug                text NOT NULL UNIQUE CHECK (slug ~ '^[a-z][a-z0-9-]*[a-z0-9]$'),
    status              text NOT NULL DEFAULT 'chatting' CHECK (status IN
                            ('chatting', 'spec_proposed', 'building', 'live', 'changing', 'failed')),
    repo_full_name      text NOT NULL DEFAULT '',
    app_id              text NOT NULL DEFAULT '',
    builder_service_id  text NOT NULL DEFAULT '',
    live_url            text NOT NULL DEFAULT '',
    error               text NOT NULL DEFAULT '',
    created_at          timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at          timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX projects_user ON projects (user_id, created_at);

-- A conversation's ID is the planner's own (the agent runtime's).
CREATE TABLE conversations (
    id          text PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    ended_at    timestamptz
);
CREATE INDEX conversations_project ON conversations (project_id, created_at DESC);

CREATE TABLE messages (
    id          bigserial PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- Denormalized from the project, for the per-customer message limit.
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role        text NOT NULL CHECK (role IN ('user', 'assistant', 'tool', 'system')),
    text        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX messages_project ON messages (project_id, id);
CREATE INDEX messages_user_role ON messages (user_id, created_at) WHERE role = 'user';

CREATE TABLE specs (
    id          uuid PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    version     integer NOT NULL CHECK (version > 0),
    title       text NOT NULL,
    summary     text NOT NULL,
    markdown    text NOT NULL,
    status      text NOT NULL CHECK (status IN ('proposed', 'accepted', 'superseded')),
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (project_id, version)
);
-- At most one spec of a project waits for the customer's Build it.
CREATE UNIQUE INDEX specs_one_proposed ON specs (project_id) WHERE status = 'proposed';

CREATE TABLE changes (
    id           uuid PRIMARY KEY,
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    seq          integer NOT NULL CHECK (seq > 0),
    description  text NOT NULL,
    status       text NOT NULL CHECK (status IN ('proposed', 'accepted', 'done', 'superseded')),
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (project_id, seq)
);
CREATE UNIQUE INDEX changes_one_proposed ON changes (project_id) WHERE status = 'proposed';

CREATE TABLE builds (
    id           uuid PRIMARY KEY,
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('initial', 'change', 'fix')),
    spec_id      uuid REFERENCES specs (id) ON DELETE SET NULL,
    change_id    uuid REFERENCES changes (id) ON DELETE SET NULL,
    attempt      integer NOT NULL DEFAULT 1 CHECK (attempt > 0),
    status       text NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
    stage        text NOT NULL CHECK (stage IN
                     ('repo', 'app', 'builder', 'run', 'pull_request', 'merge', 'release', 'smoke', 'done')),
    run_id       text NOT NULL DEFAULT '',
    pr_number    integer NOT NULL DEFAULT 0,
    pr_url       text NOT NULL DEFAULT '',
    merged_sha   text NOT NULL DEFAULT '',
    revision     integer NOT NULL DEFAULT 0,
    cost_micros  bigint NOT NULL DEFAULT 0,
    error        text NOT NULL DEFAULT '',
    started_at   timestamptz,
    finished_at  timestamptz,
    -- The lease: who holds a running build, until when, and for how long a
    -- claim or an update renews it.
    lease_owner  text NOT NULL DEFAULT '',
    lease_until  timestamptz,
    lease_for    interval NOT NULL DEFAULT interval '2 minutes',
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at   timestamptz NOT NULL DEFAULT clock_timestamp()
);
-- One build of a project queued or running at a time, whoever writes it.
CREATE UNIQUE INDEX builds_one_active ON builds (project_id) WHERE status IN ('queued', 'running');
CREATE INDEX builds_project ON builds (project_id, created_at DESC);
CREATE INDEX builds_claimable ON builds (created_at, id) WHERE status IN ('queued', 'running');

CREATE TABLE build_events (
    id        bigserial PRIMARY KEY,
    build_id  uuid NOT NULL REFERENCES builds (id) ON DELETE CASCADE,
    at        timestamptz NOT NULL DEFAULT clock_timestamp(),
    stage     text NOT NULL,
    message   text NOT NULL
);
CREATE INDEX build_events_build ON build_events (build_id, id);
