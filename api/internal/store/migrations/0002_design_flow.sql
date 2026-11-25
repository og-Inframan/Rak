-- The design flow (docs/plans/design-flow.md): messages that carry the
-- planner's cards and the customer's replies to them, specs built in steps
-- with the palette and the design the customer chose, and builds of a step
-- that can wait before they are claimed again. Every column has a default,
-- so the rows from before read as text messages, specs with no steps, and
-- builds of step 1 (an initial build, or a fix of one) or 0 (a change).

ALTER TABLE messages
    ADD COLUMN kind text NOT NULL DEFAULT 'text'
        CHECK (kind IN ('text', 'questions', 'palettes', 'design', 'answers', 'choice')),
    -- The card's JSON, by kind; NULL for words. A design's is its HTML too,
    -- which every read but the design's own leaves out.
    ADD COLUMN data jsonb
        CHECK (data IS NULL OR jsonb_typeof(data) = 'object');

ALTER TABLE specs
    ADD COLUMN steps jsonb NOT NULL DEFAULT '[]'
        CHECK (jsonb_typeof(steps) = 'array'),
    -- The palette the customer chose, and the design they built with.
    ADD COLUMN palette jsonb
        CHECK (palette IS NULL OR jsonb_typeof(palette) = 'object'),
    ADD COLUMN design jsonb
        CHECK (design IS NULL OR jsonb_typeof(design) = 'object');

ALTER TABLE builds
    ADD COLUMN step integer NOT NULL DEFAULT 0 CHECK (step >= 0),
    -- A queued build is not claimed before it: a build that waits is handed
    -- back with it.
    ADD COLUMN not_before timestamptz;

-- The builds from before built everything in one step: an initial build, and
-- a fix of one (a fix with a spec and no change), built step 1; a change
-- build, and a fix of one, step 0.
UPDATE builds SET step = 1
WHERE kind = 'initial' OR (kind = 'fix' AND change_id IS NULL AND spec_id IS NOT NULL);

ALTER TABLE builds DROP CONSTRAINT builds_kind_check;
ALTER TABLE builds ADD CONSTRAINT builds_kind_check
    CHECK (kind IN ('initial', 'step', 'change', 'fix'));

ALTER TABLE builds DROP CONSTRAINT builds_status_check;
ALTER TABLE builds ADD CONSTRAINT builds_status_check
    CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled'));

ALTER TABLE builds DROP CONSTRAINT builds_stage_check;
ALTER TABLE builds ADD CONSTRAINT builds_stage_check
    CHECK (stage IN ('repo', 'app', 'builder', 'go', 'run', 'pull_request', 'merge', 'release', 'smoke', 'done'));

-- What NextAcceptedChange asks: whether a change has a build made for it.
CREATE INDEX builds_change ON builds (change_id) WHERE change_id IS NOT NULL;
