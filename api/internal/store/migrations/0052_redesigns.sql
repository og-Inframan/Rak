-- A redesign of a live app (docs/plans/design-flow.md, Redesign): the planner
-- starts one when the customer asks for a new look, the customer chooses a
-- palette and one of the designs made in it, and the change the planner then
-- proposes builds it. A project keeps every redesign, the ones dropped too,
-- for its Design section.
--
-- (Numbered 0052: main is at 0051. Renumber this one at merge if another
-- takes 0052: two migrations of one number stop the api at boot.)
CREATE TABLE redesigns (
    id                uuid PRIMARY KEY,
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- The palette the customer chose for it; NULL until they choose one.
    palette           jsonb,
    -- The design card the customer chose; NULL until they choose one.
    design_message_id bigint REFERENCES messages (id) ON DELETE SET NULL,
    -- The change that builds it, once the planner proposed it.
    change_id         uuid REFERENCES changes (id) ON DELETE SET NULL,
    -- Set when a newer redesign took its place before it was built.
    dropped_at        timestamptz,
    created_at        timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at        timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX redesigns_project ON redesigns (project_id, created_at DESC);
CREATE UNIQUE INDEX redesigns_change ON redesigns (change_id) WHERE change_id IS NOT NULL;
