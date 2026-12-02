-- Each builder run's pull requests as Inframan last listed them to the
-- orchestrator: RAK's MCP server checks a pull request a builder reports
-- (rak_next_task's published.pr) against them before it keeps the report
-- (docs/plans/builder-loop.md).
--
-- (Numbered 0053: main is at 0052. Renumber this one at merge if another
-- takes 0053: two migrations of one number stop the api at boot.)

-- prs: [{number, branch, state, unfinished}], every one of the run's.
CREATE TABLE run_pull_requests (
    run_id  text PRIMARY KEY CHECK (length(run_id) BETWEEN 1 AND 200),
    prs     jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(prs) = 'array'),
    seen_at timestamptz NOT NULL DEFAULT now()
);
