-- What a project's app has for a server (docs/plans/engine-switch.md):
-- '' none yet (the frontend alone), 'go' a Go backend the builder wrote in
-- backend/, 'engine' rak-engine running backend/app.yaml. A new project's
-- app is given the engine where a step first needs the server; one with a Go
-- backend keeps it until it moves over (part M, 0022).
--
-- (Numbered 0021: 0022 is the move to the engine, which reads this.)
ALTER TABLE projects ADD COLUMN backend text NOT NULL DEFAULT ''
    CHECK (backend IN ('', 'go', 'engine'));

-- Every app with a server today has a Go backend. RAK kept no record of it,
-- so it is read from what RAK did:
--   - a project whose repository was made before frontend first (#23, merged
--     2026-11-26 07:17 UTC) was given an api from its first build (a project
--     of a single application, from before 0003, among them);
--   - since, RAK gave the app its server where a step first needed it, and
--     said so in that build's events (orchestrator/server.go).
-- A project this misses (one whose first build ran between the merge and its
-- release) is set to go the next time a step needs its server and RAK finds
-- it has one (orchestrator.declareServer).
UPDATE projects p SET backend = 'go'
WHERE p.repo_full_name <> '' AND (
    EXISTS (SELECT 1 FROM builds b WHERE b.project_id = p.id
        AND b.created_at < TIMESTAMPTZ '2026-11-26 07:17:52+00')
    OR EXISTS (SELECT 1 FROM builds b JOIN build_events e ON e.build_id = b.id
        WHERE b.project_id = p.id AND e.message LIKE 'Gave the app its server%')
);
