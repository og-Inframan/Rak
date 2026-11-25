-- Notices (rak/docs/plans/design-flow.md): RAK's own word to the customer in
-- the conversation as their build moves on, written by the orchestrator. A
-- notice is a message of kind 'notice'; its key says which moment it tells
-- of ("end:<build>"), so a stage the orchestrator tries again keeps it once.
-- The messages from before have no key.
--
-- (0003 is the builder's own application's.)

ALTER TABLE messages DROP CONSTRAINT messages_kind_check;
ALTER TABLE messages ADD CONSTRAINT messages_kind_check
    CHECK (kind IN ('text', 'questions', 'palettes', 'design', 'answers', 'choice', 'notice'));

ALTER TABLE messages ADD COLUMN notice_key text
    CHECK (notice_key IS NULL OR (kind = 'notice' AND notice_key <> ''));

CREATE UNIQUE INDEX messages_notice_key ON messages (project_id, notice_key) WHERE notice_key IS NOT NULL;
