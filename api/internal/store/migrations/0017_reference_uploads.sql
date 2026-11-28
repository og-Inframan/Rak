-- Adapt an existing app from an upload (docs/plans/adapt-existing-app.md): a
-- customer who would rather not connect GitHub uploads a .zip of the app's
-- code. RAK reads it in memory into the same digest, and keeps the digest
-- here as it does a repository's; the zip itself is kept nowhere. An
-- upload's repo is the app's name, it has no address or branch, and its
-- commit_sha is the SHA-256 of the zip.

ALTER TABLE reference_repos ADD COLUMN source text NOT NULL DEFAULT 'github'
    CHECK (source IN ('github', 'upload'));
