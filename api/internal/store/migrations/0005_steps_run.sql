-- The steps after the first in one run (rak/docs/plans/builder-loop.md): a
-- project's builder application holds two agents, builder-<slug> for step 1
-- and steps-<slug> for every later step, change and fix; a steps build runs
-- the steps agent once for steps N to the last, each published as its own
-- pull request, merged and released while the run goes on, and the run asks
-- RAK's MCP server (rak_next_task) what to do next. Every column has a
-- default: the projects and builds from before read as they did.
--
-- (0003 is the builder's own application's, 0004 the notices'.)

ALTER TABLE projects ADD COLUMN steps_service_id text NOT NULL DEFAULT '';

ALTER TABLE builds
    ADD COLUMN first_step     integer NOT NULL DEFAULT 0 CHECK (first_step >= 0),
    ADD COLUMN live_through   integer NOT NULL DEFAULT 0 CHECK (live_through >= 0),
    ADD COLUMN task           text NOT NULL DEFAULT '' CHECK (task IN ('', 'step', 'change', 'fix')),
    ADD COLUMN task_change_id uuid REFERENCES changes (id) ON DELETE SET NULL,
    ADD COLUMN task_error     text NOT NULL DEFAULT '',
    ADD COLUMN task_seq       integer NOT NULL DEFAULT 0 CHECK (task_seq >= 0),
    ADD COLUMN tasks_live     integer NOT NULL DEFAULT 0 CHECK (tasks_live >= 0),
    ADD COLUMN last_pr        integer NOT NULL DEFAULT 0 CHECK (last_pr >= 0),
    ADD COLUMN run_fixes      integer NOT NULL DEFAULT 0 CHECK (run_fixes >= 0),
    -- What the builder said it published (rak_next_task), written by the MCP
    -- server alone: the pull request, and the task it was for.
    ADD COLUMN published_pr   integer NOT NULL DEFAULT 0 CHECK (published_pr >= 0),
    ADD COLUMN published_seq  integer NOT NULL DEFAULT 0 CHECK (published_seq >= 0);

ALTER TABLE builds DROP CONSTRAINT builds_kind_check;
ALTER TABLE builds ADD CONSTRAINT builds_kind_check
    CHECK (kind IN ('initial', 'step', 'change', 'fix', 'steps'));

-- What BuildOfRun asks: whose run a call of rak_next_task is.
CREATE INDEX builds_run ON builds (run_id) WHERE run_id <> '';
