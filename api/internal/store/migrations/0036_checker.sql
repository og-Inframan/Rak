-- RAK's checker (docs/plans/haiku-checker.md): on a plan with a checker, once
-- a step's release is live and the app answers, a checker agent tries the
-- live app and reports (rak_report_check) that it passes, or the issues it
-- found, which go back to the builder as a fix, two rounds at most. A check
-- is of a subject: a step of a spec ("spec:<id>:step:2") or of a change's
-- plan ("change:<id>:step:1"), each checked once after it goes live and once
-- after each fix of its issues.
--
-- (Numbered 0036: 0030 to 0035 are other tracks'.)
CREATE TABLE checks (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    build_id     uuid NOT NULL REFERENCES builds (id) ON DELETE CASCADE,
    -- The build's task the check is of (Build.ReportSeq).
    seq          integer NOT NULL CHECK (seq >= 1),
    subject      text NOT NULL CHECK (subject <> ''),
    round        integer NOT NULL CHECK (round >= 1),
    run_id       text NOT NULL DEFAULT '',
    status       text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'passed', 'issues', 'no_verdict')),
    -- What the checker reported: written by RAK's MCP server alone.
    verdict      text NOT NULL DEFAULT '' CHECK (verdict IN ('', 'pass', 'issues')),
    issues       jsonb NOT NULL DEFAULT '[]',
    summary      text NOT NULL DEFAULT '',
    cost_micros  bigint NOT NULL DEFAULT 0 CHECK (cost_micros >= 0),
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    reported_at  timestamptz,
    finished_at  timestamptz,
    UNIQUE (project_id, subject, round)
);
CREATE UNIQUE INDEX checks_run ON checks (run_id) WHERE run_id <> '';
CREATE INDEX checks_build ON checks (build_id);

-- An investigation of a reported bug (mode 2 of the same agent): RAK runs
-- the checker with what is reported broken; it reproduces the bug against
-- the app's engine in its run, finds its cause and reports it
-- (rak_report_investigation), changing nothing. A customer's report a change
-- fixes (changes.bug_report) is investigated before the change's builder
-- runs; an operator's (RAK's admin console, or its API) only reports, and is
-- RAK's to pay for.
CREATE TABLE investigations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    change_id     uuid REFERENCES changes (id) ON DELETE CASCADE,
    trigger       text NOT NULL CHECK (trigger IN ('report', 'operator')),
    requested_by  text NOT NULL DEFAULT '',
    complaint     text NOT NULL CHECK (complaint <> ''),
    status        text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'reported', 'no_report', 'failed')),
    run_id        text NOT NULL DEFAULT '',
    reproduced    boolean,
    cause         text NOT NULL DEFAULT '',
    evidence      jsonb NOT NULL DEFAULT '[]',
    fix_task      text NOT NULL DEFAULT '',
    summary       text NOT NULL DEFAULT '',
    error         text NOT NULL DEFAULT '',
    cost_micros   bigint NOT NULL DEFAULT 0 CHECK (cost_micros >= 0),
    credits_milli bigint NOT NULL DEFAULT 0 CHECK (credits_milli >= 0),
    claimed_by    text NOT NULL DEFAULT '',
    lease_until   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at    timestamptz,
    reported_at   timestamptz,
    finished_at   timestamptz
);
CREATE UNIQUE INDEX investigations_change ON investigations (change_id) WHERE change_id IS NOT NULL;
CREATE UNIQUE INDEX investigations_run ON investigations (run_id) WHERE run_id <> '';
CREATE INDEX investigations_project ON investigations (project_id, created_at DESC);
CREATE INDEX investigations_open ON investigations (created_at) WHERE status IN ('queued', 'running');

-- What the customer reported broken, where a change fixes it.
ALTER TABLE changes ADD COLUMN bug_report text NOT NULL DEFAULT '';
