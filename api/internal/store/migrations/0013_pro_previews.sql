-- Pro previews (docs/plans/design-flow.md, Pro previews): once a Free
-- project's first version is live, two designs of its home screen by the Pro
-- planner, in the palette and spec it was built with, shown to its customer
-- locked. One a project; a row is a project that got them (or is getting
-- them), which RAK's cap on how many projects get them counts.
--
-- (Numbered 0013 after the spec kind's 0012; 0008 and 0009 are other
-- tracks'.)

CREATE TABLE pro_previews (
    id              bigserial PRIMARY KEY,
    project_id      uuid NOT NULL UNIQUE REFERENCES projects (id) ON DELETE CASCADE,
    spec_id         uuid REFERENCES specs (id) ON DELETE SET NULL,
    palette         jsonb NOT NULL,
    -- The Pro planner's conversation that makes the designs now: the MCP
    -- server knows its calls by it.
    conversation_id text UNIQUE,
    status          text NOT NULL DEFAULT 'making' CHECK (status IN ('making', 'ready', 'failed')),
    wanted          int NOT NULL CHECK (wanted BETWEEN 1 AND 3),
    -- Its designs, DesignCards (their HTML in them), in the order kept.
    designs         jsonb NOT NULL DEFAULT '[]'::jsonb,
    attempts        int NOT NULL DEFAULT 1,
    -- What its conversations cost RAK, in dollar micros.
    cost_micros     bigint NOT NULL DEFAULT 0,
    error           text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    ended_at        timestamptz
);
