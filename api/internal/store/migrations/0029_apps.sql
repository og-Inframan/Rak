-- Apps are rows of their own (rak/docs/plans/apps-table.md): a project groups
-- its apps, as an Inframan application groups its services, and a plan's
-- limit counts apps, not projects. Every project has its main app (name "",
-- served at web-<slug>, its address the project's live_url), and may have up
-- to four more, each an entry point of its own into the same project at an
-- address of its own (name partner: https://partner-<slug>…).
CREATE TABLE apps (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- "" for the main app; another's word in its address and its code.
    name        text NOT NULL CHECK (name = '' OR (name ~ '^[a-z][a-z0-9]*$' AND length(name) BETWEEN 2 AND 12)),
    -- The app's name as people read it, and who it is for; "" for the main
    -- app, which is the project's.
    title       text NOT NULL DEFAULT '' CHECK (length(title) <= 30),
    for_whom    text NOT NULL DEFAULT '' CHECK (length(for_whom) <= 200),
    -- Where a release served it, "" before; the main app's is live_url.
    url         text NOT NULL DEFAULT '',
    -- The order the project's apps are shown in: the main app first.
    position    integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (project_id, name),
    CHECK ((name = '') = (position = 0))
);

-- Every project's main app, and every project made from now on (a trigger,
-- so a project made by a release from before this one has its main app too).
INSERT INTO apps (project_id, name, created_at)
    SELECT id, '', created_at FROM projects;

CREATE FUNCTION apps_main_app() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO apps (project_id, name, created_at) VALUES (NEW.id, '', NEW.created_at)
        ON CONFLICT (project_id, name) DO NOTHING;
    RETURN NEW;
END
$$;
CREATE TRIGGER projects_main_app AFTER INSERT ON projects
    FOR EACH ROW EXECUTE FUNCTION apps_main_app();

-- The apps accepted until now, kept in projects.apps.
INSERT INTO apps (project_id, name, title, for_whom, url, position, created_at)
    SELECT p.id, a.value->>'name', left(coalesce(a.value->>'title', ''), 30), left(coalesce(a.value->>'for', ''), 200),
        coalesce(a.value->>'url', ''), a.ordinality::integer, p.created_at
    FROM projects p, jsonb_array_elements(p.apps) WITH ORDINALITY AS a(value, ordinality)
    WHERE coalesce(a.value->>'name', '') <> ''
    ON CONFLICT (project_id, name) DO NOTHING;

-- An Android app is one of a project's apps.
INSERT INTO apps (project_id, name, title, position)
    SELECT a.project_id, a.app, a.app, 100 + row_number() OVER (PARTITION BY a.project_id ORDER BY a.app)
    FROM android_apps a
    WHERE a.app <> '' AND NOT EXISTS (SELECT 1 FROM apps x WHERE x.project_id = a.project_id AND x.name = a.app);
ALTER TABLE android_apps ADD CONSTRAINT android_apps_app_fkey
    FOREIGN KEY (project_id, app) REFERENCES apps (project_id, name) ON DELETE CASCADE;

-- projects.apps is read by no release from this one on. It stays while a
-- release from before may still serve beside this one, and goes in a later
-- migration.
COMMENT ON COLUMN projects.apps IS 'Unused: a project''s apps are rows of apps (0029). Dropped later.';
