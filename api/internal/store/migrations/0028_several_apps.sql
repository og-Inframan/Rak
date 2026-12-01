-- Several apps in one project (rak/docs/plans/several-apps.md): a project's
-- apps besides its main one, each an entry point of its own into the same
-- project (its backend, database and sign-in) at an address of its own, and
-- with an Android app of its own.

-- The apps a spec proposes, and those a change adds: [{name, title, for}].
ALTER TABLE specs ADD COLUMN apps jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(apps) = 'array');
ALTER TABLE changes ADD COLUMN apps jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(apps) = 'array');

-- The project's apps as accepted: [{name, title, for, url}], url "" until a
-- release gave the app its address. Written when a spec or a change is
-- accepted, and as a release reads the addresses, never by UpdateProject.
ALTER TABLE projects ADD COLUMN apps jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(apps) = 'array');

-- An Android app of each of a project's apps: app is the app's name, "" for
-- the main app (every row before).
ALTER TABLE android_apps ADD COLUMN app text NOT NULL DEFAULT ''
    CHECK (app = '' OR (app ~ '^[a-z][a-z0-9]*$' AND length(app) BETWEEN 2 AND 12));
ALTER TABLE android_apps DROP CONSTRAINT android_apps_pkey;
ALTER TABLE android_apps ADD PRIMARY KEY (project_id, app);

-- A build is of one of the project's Android apps; one builds at a time in
-- a project, as before.
ALTER TABLE android_builds ADD COLUMN app text NOT NULL DEFAULT '';
DROP INDEX android_builds_newest;
CREATE INDEX android_builds_newest ON android_builds (project_id, app, kind, created_at DESC);
