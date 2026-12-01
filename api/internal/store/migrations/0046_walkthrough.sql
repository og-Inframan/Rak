-- An app's walkthrough (store/walkthrough.go): every screen of the app, how
-- to reach it and what it does, with a picture of it, kept in the app's own
-- repository (.rak/walkthrough.json and .rak/walkthrough/<screen>.png) and
-- brought up to date by the builder in the same pull request as each task.
-- RAK reads it at each go-live's merged commit and keeps it here, a version
-- each time it changed, so the customer can always open it, and a live note
-- can show the way to what changed, screen by screen.
--
-- (Numbered 0046: the next after 0045, 0039 to 0044 being other tracks'.)

-- What the builder said of a task's change (rak_next_task's published.where
-- and published.screens): where to find it, in a line, and the walkthrough's
-- screens on the way to it, in order. Kept for the task it reported on, as
-- published_pr is, and cleared by each new report.
ALTER TABLE builds
    ADD COLUMN published_where text NOT NULL DEFAULT '' CHECK (length(published_where) <= 300),
    ADD COLUMN published_screens text[] NOT NULL DEFAULT '{}' CHECK (cardinality(published_screens) <= 6);

-- An admin's run of the builder that shoots the whole walkthrough of a live
-- app (store.BuildWalkthrough): RAK's own, never the customer's to pay for.
ALTER TABLE builds DROP CONSTRAINT builds_kind_check;
ALTER TABLE builds ADD CONSTRAINT builds_kind_check
    CHECK (kind IN ('initial', 'step', 'change', 'fix', 'steps', 'move_to_engine', 'walkthrough'));

-- A walkthrough as RAK read it, a version each time it changed: the commit
-- it was read at, the build that put it there (NULL for none, or one gone),
-- and its manifest (store.WalkthroughManifest), each screen naming its
-- picture in walkthrough_images.
CREATE TABLE walkthroughs (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    version     integer NOT NULL CHECK (version >= 1),
    commit_sha  text NOT NULL CHECK (commit_sha <> ''),
    build_id    uuid REFERENCES builds (id) ON DELETE SET NULL,
    manifest    jsonb NOT NULL CHECK (jsonb_typeof(manifest) = 'object'),
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (project_id, version)
);

-- A screen's picture, once per project and file: blob_sha is git's id of
-- the PNG as the repository holds it, so a screen the builder did not shoot
-- again is the same picture in every version, and read from GitHub once.
-- Kept as the api wrote it again (internal/kit's ReadPicture: nothing of the
-- file but its pixels), with a thumbnail.
CREATE TABLE walkthrough_images (
    id            bigserial PRIMARY KEY,
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    blob_sha      text NOT NULL CHECK (blob_sha ~ '^[0-9a-f]{40}$'),
    content_type  text NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png')),
    width         integer NOT NULL CHECK (width > 0),
    height        integer NOT NULL CHECK (height > 0),
    data          bytea NOT NULL,
    thumb         bytea NOT NULL,
    thumb_type    text NOT NULL CHECK (thumb_type IN ('image/jpeg', 'image/png')),
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (project_id, blob_sha)
);
