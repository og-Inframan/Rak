-- Change plans (rak/docs/plans/change-plans.md): a change to a live app is a
-- plan of one to six steps, each built through the first build's loop, one
-- after another, as far as the account's credits pay; and a spec is built in
-- every one of its steps on every plan.
--
-- A change kept before has no steps, and is read as one step: its title ""
-- and its description the change's. A change build made before is of step 0,
-- read as step 1.

ALTER TABLE changes
    ADD COLUMN title text NOT NULL DEFAULT '' CHECK (length(title) <= 80),
    ADD COLUMN steps jsonb NOT NULL DEFAULT '[]'
        CHECK (jsonb_typeof(steps) = 'array' AND jsonb_array_length(steps) <= 6),
    -- The plan whose steps not started yet this change replaces, once
    -- accepted: an amendment of it.
    ADD COLUMN amends uuid REFERENCES changes (id) ON DELETE SET NULL,
    -- Where an amendment last replaced the plan's steps: from that step on,
    -- only the builds made since are its.
    ADD COLUMN replaced_from integer NOT NULL DEFAULT 0 CHECK (replaced_from >= 0 AND replaced_from <= 7),
    ADD COLUMN replaced_at timestamptz,
    -- When the customer accepted it; NULL before.
    ADD COLUMN accepted_at timestamptz;

-- A change accepted before: accepted as its first build was made, or, with
-- none, when it was proposed.
UPDATE changes c SET accepted_at = COALESCE(
    (SELECT min(b.created_at) FROM builds b WHERE b.change_id = c.id OR b.task_change_id = c.id), c.created_at)
WHERE c.status IN ('accepted', 'done');

-- failed: a step of the plan failed past its fix; the plan waits for a
-- resume, or an amendment of the steps left.
ALTER TABLE changes DROP CONSTRAINT changes_status_check;
ALTER TABLE changes ADD CONSTRAINT changes_status_check
    CHECK (status IN ('proposed', 'accepted', 'done', 'superseded', 'failed'));

-- The plan's step a change build (and its fix) builds, from 1; 0 for every
-- other build, and for a change build made before plans.
ALTER TABLE builds ADD COLUMN change_step integer NOT NULL DEFAULT 0
    CHECK (change_step >= 0 AND change_step <= 6);

-- A change accepted and built before is done where a build of it went live,
-- and failed where its builds ended with none live: before, such a change
-- stayed accepted for good, and nothing built it again. One a build still
-- works on stays accepted, and ends as plans do.
UPDATE changes c SET status = 'done'
WHERE c.status = 'accepted'
  AND EXISTS (SELECT 1 FROM builds b WHERE b.change_id = c.id AND b.status = 'succeeded');
UPDATE changes c SET status = 'failed'
WHERE c.status = 'accepted'
  AND (EXISTS (SELECT 1 FROM builds b WHERE b.change_id = c.id)
       OR EXISTS (SELECT 1 FROM builds b WHERE b.task_change_id = c.id AND b.status = 'failed'))
  AND NOT EXISTS (SELECT 1 FROM builds b
                  WHERE (b.change_id = c.id OR b.task_change_id = c.id) AND b.status IN ('queued', 'running'));

-- How many of a spec's steps are built: 0 for every one of them. A spec
-- accepted from here is built in all its steps, as far as credits pay. One
-- accepted before keeps building what it did then: on Free and Go Live its
-- first step, its later steps waiting (none starts by itself); on Pro every
-- one.
ALTER TABLE specs ADD COLUMN built_steps_cap integer NOT NULL DEFAULT 0
    CHECK (built_steps_cap >= 0 AND built_steps_cap <= 6);
UPDATE specs s SET built_steps_cap = 1
FROM projects p JOIN users u ON u.id = p.user_id
WHERE s.project_id = p.id AND s.status = 'accepted'
  AND NOT (u.plan = 'pro' AND u.plan_until IS NOT NULL AND u.plan_until > clock_timestamp());
