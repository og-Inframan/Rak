-- Moving RAK's live apps onto rak-engine (rak/docs/plans/engine-switch.md,
-- part M; store/engine_migrations.go): an admin asks for an app's move, the
-- moves run one at a time, each a build of its own (move_to_engine), and an
-- app moved is told so (a notice, the moment 'moved').
--
-- (0021 is part T's: projects.backend, set to 'go' on every project whose app
-- has a server. The column is added here only where it is not there, so this
-- part's tests run without 0021; where 0021 has run first, as it does in
-- version order, this changes nothing of it.)

ALTER TABLE projects ADD COLUMN IF NOT EXISTS backend text NOT NULL DEFAULT '';

ALTER TABLE builds DROP CONSTRAINT builds_kind_check;
ALTER TABLE builds ADD CONSTRAINT builds_kind_check
    CHECK (kind IN ('initial', 'step', 'change', 'fix', 'steps', 'move_to_engine'));

ALTER TABLE notify_moments DROP CONSTRAINT notify_moments_kind_check;
ALTER TABLE notify_moments ADD CONSTRAINT notify_moments_kind_check
    CHECK (kind IN ('live', 'all_live', 'change_live', 'failed', 'credits', 'waits', 'moved', 'none'));

-- One row a move: the project, its build once started, where it is, why the
-- admin asked and who, the old tables its import must copy, what came of it
-- (the builder's report and RAK's checks), and when. seq is the order moves
-- were asked in, which they run in.
CREATE TABLE engine_migrations (
    id              uuid PRIMARY KEY,
    seq             bigserial NOT NULL,
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    build_id        uuid REFERENCES builds (id) ON DELETE SET NULL,
    state           text NOT NULL DEFAULT 'queued'
                        CHECK (state IN ('queued', 'running', 'live', 'failed', 'stopped')),
    reason          text NOT NULL DEFAULT '' CHECK (length(reason) <= 500),
    asked_by        uuid,
    asked_by_email  text NOT NULL DEFAULT '',
    old_tables      text[] NOT NULL DEFAULT '{}',
    report          text NOT NULL DEFAULT '' CHECK (length(report) <= 20000),
    error           text NOT NULL DEFAULT '',
    waiting         text NOT NULL DEFAULT '',
    cost_micros     bigint NOT NULL DEFAULT 0 CHECK (cost_micros >= 0),
    created_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at      timestamptz,
    finished_at     timestamptz
);

-- A project has one move queued or running at most.
CREATE UNIQUE INDEX engine_migrations_one_open ON engine_migrations (project_id)
    WHERE state IN ('queued', 'running');
-- One move runs at a time, across RAK.
CREATE UNIQUE INDEX engine_migrations_one_running ON engine_migrations ((true)) WHERE state = 'running';
-- The queue, in the order asked; the list, newest first; a build's move.
CREATE INDEX engine_migrations_queue ON engine_migrations (seq) WHERE state = 'queued';
CREATE INDEX engine_migrations_created ON engine_migrations (created_at DESC, seq DESC);
CREATE INDEX engine_migrations_project ON engine_migrations (project_id, seq DESC);
CREATE INDEX engine_migrations_build ON engine_migrations (build_id) WHERE build_id IS NOT NULL;
