-- Opus for UI design alone (docs/plans/opus-for-designs.md): the Pro planner
-- and every Pro builder run on Sonnet, and a design turn (the customer's
-- palette choice) is answered by the designer, the planner's instructions on
-- Opus, in a conversation of its own recorded as 'design'.
--
-- (Numbered 0015 after 0014; 0008 and 0009 are other tracks'.)

ALTER TABLE conversations DROP CONSTRAINT conversations_planner_check;
ALTER TABLE conversations ADD CONSTRAINT conversations_planner_check
    CHECK (planner IN ('full', 'lite', 'design'));

-- The plan sync knows a project's shape by its name ("full/always_on"),
-- which does not say its builders' models. The full shape's first builder
-- is Sonnet now, so every project last written in the full shape is taken
-- as a shape not written yet (as a project made before plans is), and its
-- inframan.yaml written again at the plan sync's next look: its step-1
-- builder goes onto Sonnet, and nothing else of the file changes.
UPDATE projects SET applied_shape = '' WHERE applied_shape LIKE 'full/%';
