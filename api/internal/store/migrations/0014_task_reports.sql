-- A builder's run that finds nothing to change, and a pull request that
-- covers several steps (docs/plans/builder-loop.md).
--
-- published_none is the builder's word that its task (published_seq) needed
-- no change, and why (rak_next_task's {"published": {"none": "…"}}): written
-- by the MCP server alone, as published_pr is. A task reported so is done,
-- no pull request of it.
--
-- pr_through is the last step the build's pull request says it built
-- ("Steps 3-5: …"), 0 where it names none past the build's own step: each
-- of the steps it covers goes live with it.

ALTER TABLE builds
    ADD COLUMN published_none text NOT NULL DEFAULT '',
    ADD COLUMN pr_through     integer NOT NULL DEFAULT 0 CHECK (pr_through >= 0);
