-- A builder's report that it changed nothing (docs/plans/builder-loop.md,
-- A run that changes nothing): rak_next_task's {"published": {"none":
-- "<why>"}}, kept for the task it reported on, as published_pr is. A run
-- whose task was done already (a step a pull request of several steps put
-- live) opens no pull request, and RAK counts its report as the task done.
--
-- published_seq is the task the report is of: a steps build's task_seq, and
-- any other build's attempt, its run's.

ALTER TABLE builds
    ADD COLUMN published_none text NOT NULL DEFAULT '';
