-- A live app's Android builds (rak/docs/plans/android-app.md, Builds): each
-- APK or AAB is packaged on the server, apart from the page that asked for
-- it, and its file kept here a day for the owner to download, so a page
-- refreshed or closed while it builds loses nothing. A project builds one at
-- a time; its newest file of each kind is the one kept.
CREATE TABLE android_builds (
    id            uuid PRIMARY KEY,
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    kind          text NOT NULL CHECK (kind IN ('apk', 'aab')),
    -- building while the api packages it (beating every 20 seconds:
    -- heartbeat_at), then ready with its file, or failed with why.
    status        text NOT NULL CHECK (status IN ('building', 'ready', 'failed')),
    -- The app's version the build was asked for at.
    version_code  integer NOT NULL CHECK (version_code >= 1),
    version_name  text NOT NULL,
    filename      text NOT NULL DEFAULT '',
    content_type  text NOT NULL DEFAULT '',
    size          bigint NOT NULL DEFAULT 0 CHECK (size >= 0),
    -- The file while it is kept: NULL once it expired, or a newer one of
    -- its kind is ready.
    file          bytea,
    -- Why a failed build failed, as its owner reads it.
    error         text NOT NULL DEFAULT '',
    heartbeat_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    finished_at   timestamptz,
    expires_at    timestamptz,
    CHECK ((status = 'building') = (finished_at IS NULL)),
    CHECK (file IS NULL OR status = 'ready')
);

-- One build at a time a project: the Android service packages one app at a
-- time anyway.
CREATE UNIQUE INDEX android_builds_one_building ON android_builds (project_id) WHERE status = 'building';
CREATE INDEX android_builds_newest ON android_builds (project_id, kind, created_at DESC);
