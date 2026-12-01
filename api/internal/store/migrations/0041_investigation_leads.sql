-- An investigation is part of the project's history: the planner reads the
-- project's recent ones (rak_get_project's investigations) and names the one
-- of the same problem a change fixes (changes.investigation_id); a change's
-- bug report is investigated from the earlier finding (the one named, else
-- the newest unused one of the last three days) as its lead, and where the
-- one named reproduced the bug on the app's main commit as it is still, its
-- finding is reused and nothing is investigated again (status reused). Every
-- investigation keeps the main commit it ran on.
--
-- (Numbered 0041: the numbers below it that main has not are other tracks'.)
ALTER TABLE investigations ADD COLUMN commit_sha text NOT NULL DEFAULT '';
ALTER TABLE investigations ADD COLUMN lead_id uuid REFERENCES investigations (id) ON DELETE SET NULL;
ALTER TABLE investigations DROP CONSTRAINT investigations_status_check;
ALTER TABLE investigations ADD CONSTRAINT investigations_status_check
    CHECK (status IN ('queued', 'running', 'reported', 'no_report', 'failed', 'reused'));
CREATE INDEX investigations_lead ON investigations (lead_id) WHERE lead_id IS NOT NULL;

-- The earlier investigation the planner named for a change's bug report.
ALTER TABLE changes ADD COLUMN investigation_id uuid REFERENCES investigations (id) ON DELETE SET NULL;
