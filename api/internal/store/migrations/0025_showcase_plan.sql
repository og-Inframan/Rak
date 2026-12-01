-- Showcase (docs/plans/plans-and-credits.md): RAK's own plan for the apps it
-- builds to show what it builds, given from the admin. An account's plan and
-- a credit period's are checked against the plans RAK knows, which 0006 named
-- as free, go_live and pro: giving Showcase failed on them.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_plan_check;
ALTER TABLE users ADD CONSTRAINT users_plan_check
    CHECK (plan IN ('free', 'go_live', 'pro', 'showcase'));
ALTER TABLE credit_periods DROP CONSTRAINT IF EXISTS credit_periods_plan_check;
ALTER TABLE credit_periods ADD CONSTRAINT credit_periods_plan_check
    CHECK (plan IN ('free', 'go_live', 'pro', 'showcase'));
