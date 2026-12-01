-- Versions and going back to one (store/versions.go): each step or change of
-- a project's app that went live, newest last, and the customer's going back
-- to an earlier one, run as a build of its own (kind restore), which makes
-- main that version's code again in one commit and releases it. The versions
-- after the one gone back to are marked undone, as are the changes they were
-- of: the planner and the builders read them so.
--
-- (Numbered 0047: the next after 0046, 0048 to 0050 being other tracks'.)

-- A going back is a build of its own kind, beside every kind there is
-- (0046's walkthrough among them).
ALTER TABLE builds DROP CONSTRAINT builds_kind_check;
ALTER TABLE builds ADD CONSTRAINT builds_kind_check
    CHECK (kind IN ('initial', 'step', 'change', 'fix', 'steps', 'move_to_engine', 'walkthrough', 'restore'));

CREATE TABLE versions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    build_id     uuid REFERENCES builds (id) ON DELETE SET NULL,
    kind         text NOT NULL CHECK (kind IN ('step', 'change', 'move', 'restore')),
    title        text NOT NULL DEFAULT '' CHECK (length(title) <= 300),
    spec_id      uuid REFERENCES specs (id) ON DELETE SET NULL,
    step         integer NOT NULL DEFAULT 0 CHECK (step >= 0),
    change_id    uuid REFERENCES changes (id) ON DELETE SET NULL,
    change_step  integer NOT NULL DEFAULT 0 CHECK (change_step >= 0),
    -- The commit that went live; '' for a version kept before versions
    -- were, whose commit is the app's release of its time.
    commit_sha   text NOT NULL DEFAULT '',
    -- The app's Inframan release (revision number) that served it; 0 where
    -- it is not known.
    revision     integer NOT NULL DEFAULT 0 CHECK (revision >= 0),
    -- What the app had for a server then: '' none, go or engine.
    backend      text NOT NULL DEFAULT '' CHECK (backend IN ('', 'go', 'engine')),
    -- A going back's, the version it put back.
    restores     uuid REFERENCES versions (id) ON DELETE SET NULL,
    live_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    undone_at    timestamptz,
    undone_by    uuid REFERENCES versions (id) ON DELETE SET NULL,
    -- A version kept before versions were, from a notice: its key, so it is
    -- kept once.
    notice_key   text,
    CHECK ((kind = 'restore') = (restores IS NOT NULL))
);
CREATE UNIQUE INDEX versions_commit ON versions (project_id, commit_sha) WHERE commit_sha <> '';
CREATE UNIQUE INDEX versions_notice ON versions (project_id, notice_key) WHERE notice_key IS NOT NULL;
CREATE INDEX versions_project ON versions (project_id, live_at DESC);

CREATE TABLE restores (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    build_id         uuid NOT NULL UNIQUE REFERENCES builds (id) ON DELETE CASCADE,
    version_id       uuid NOT NULL REFERENCES versions (id) ON DELETE CASCADE,
    from_version_id  uuid REFERENCES versions (id) ON DELETE SET NULL,
    user_id          uuid REFERENCES users (id) ON DELETE SET NULL,
    status           text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'failed')),
    commit_sha       text NOT NULL DEFAULT '',
    error            text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT clock_timestamp(),
    finished_at      timestamptz
);
CREATE INDEX restores_project ON restores (project_id, created_at DESC);

-- A change a going back undid: from its step undone_from on (1 for all of
-- it), none of it is in the app any more.
ALTER TABLE changes
    ADD COLUMN undone_from integer NOT NULL DEFAULT 0 CHECK (undone_from >= 0),
    ADD COLUMN undone_at   timestamptz;

-- The versions that went live before this migration, as the builds kept
-- them. When a project's server came: a version made before the build that
-- gave it its server had none, and one before its move onto the engine had
-- Go's.
CREATE FUNCTION versions_backend_at(p_project uuid, p_at timestamptz) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN EXISTS (SELECT 1 FROM build_events e JOIN builds b ON b.id = e.build_id
                     WHERE b.project_id = p_project AND e.at > p_at AND e.message LIKE 'Gave the app its server%') THEN ''
        WHEN EXISTS (SELECT 1 FROM builds b WHERE b.project_id = p_project AND b.kind = 'move_to_engine'
                     AND b.status = 'succeeded' AND b.finished_at > p_at) THEN 'go'
        ELSE (SELECT CASE WHEN p.backend IN ('go', 'engine') THEN p.backend ELSE '' END FROM projects p WHERE p.id = p_project)
    END
$$;

-- Each build that put one live and kept its merge: a step of the spec, a
-- change's step, the move.
INSERT INTO versions (project_id, build_id, kind, title, spec_id, step, change_id, change_step,
                      commit_sha, revision, backend, live_at)
SELECT b.project_id, b.id,
    CASE WHEN b.kind = 'move_to_engine' THEN 'move' WHEN b.change_id IS NOT NULL THEN 'change' ELSE 'step' END,
    left(CASE
        WHEN b.kind = 'move_to_engine' THEN 'Moved onto RAK''s new engine'
        WHEN b.change_id IS NOT NULL THEN
            CASE WHEN jsonb_array_length(c.steps) > 1 THEN
                coalesce(nullif(c.title, ''), 'A change') || ', step ' || greatest(b.change_step, 1) || ' of '
                    || jsonb_array_length(c.steps)
                    || coalesce(': ' || nullif(c.steps -> (greatest(b.change_step, 1) - 1) ->> 'title', ''), '')
            ELSE coalesce(nullif(c.title, ''), nullif(left(c.description, 80), ''), 'A change') END
        WHEN jsonb_array_length(s.steps) >= greatest(b.step, 1) AND jsonb_array_length(s.steps) > 0 THEN
            'Step ' || greatest(b.step, 1) || ' of ' || jsonb_array_length(s.steps) || ': '
                || coalesce(s.steps -> (greatest(b.step, 1) - 1) ->> 'title', '')
        ELSE coalesce(nullif(s.title, ''), 'Your app')
    END, 300),
    CASE WHEN b.change_id IS NULL AND b.kind <> 'move_to_engine' THEN b.spec_id END,
    CASE WHEN b.change_id IS NULL AND b.kind <> 'move_to_engine' THEN greatest(b.step, 1) ELSE 0 END,
    b.change_id,
    CASE WHEN b.change_id IS NOT NULL THEN greatest(b.change_step, 1) ELSE 0 END,
    b.merged_sha, b.revision,
    CASE WHEN b.kind = 'move_to_engine' THEN 'engine' ELSE versions_backend_at(b.project_id, b.finished_at) END,
    b.finished_at
FROM builds b
LEFT JOIN specs s ON s.id = b.spec_id
LEFT JOIN changes c ON c.id = b.change_id
WHERE b.status = 'succeeded' AND b.merged_sha <> '' AND b.revision > 0 AND b.finished_at IS NOT NULL
  AND b.kind IN ('initial', 'step', 'change', 'fix', 'move_to_engine')
ON CONFLICT DO NOTHING;

-- Each step a steps build put live, as its notice told it: its merge was not
-- kept, so it is found by its time among the app's releases.
INSERT INTO versions (project_id, build_id, kind, title, spec_id, step, change_id, change_step,
                      backend, live_at, notice_key)
SELECT m.project_id, b.id,
    CASE WHEN nullif(m.data ->> 'change_id', '') IS NOT NULL THEN 'change' ELSE 'step' END,
    left(CASE
        WHEN nullif(m.data ->> 'change_id', '') IS NOT NULL THEN
            CASE WHEN coalesce((m.data ->> 'change_steps')::int, 1) > 1 THEN
                coalesce(nullif(m.data ->> 'change_title', ''), 'A change') || ', step ' || coalesce(m.data ->> 'change_step', '1')
                    || ' of ' || (m.data ->> 'change_steps')
            ELSE coalesce(nullif(m.data ->> 'change_title', ''), nullif(left(c.description, 80), ''), 'A change') END
        WHEN coalesce((m.data ->> 'steps')::int, 0) > 0 THEN
            'Step ' || coalesce(m.data ->> 'step', '1') || ' of ' || (m.data ->> 'steps')
                || coalesce(': ' || nullif(m.data ->> 'title', ''), '')
        ELSE coalesce(nullif(s.title, ''), 'Your app')
    END, 300),
    CASE WHEN nullif(m.data ->> 'change_id', '') IS NULL THEN b.spec_id END,
    CASE WHEN nullif(m.data ->> 'change_id', '') IS NULL THEN coalesce((m.data ->> 'step')::int, 0) ELSE 0 END,
    c.id,
    CASE WHEN c.id IS NOT NULL THEN coalesce((m.data ->> 'change_step')::int, 1) ELSE 0 END,
    versions_backend_at(m.project_id, m.created_at),
    m.created_at, m.notice_key
FROM messages m
JOIN builds b ON b.id::text = m.data ->> 'build_id' AND b.kind = 'steps'
LEFT JOIN specs s ON s.id = b.spec_id
LEFT JOIN changes c ON c.id::text = nullif(m.data ->> 'change_id', '')
WHERE m.kind = 'notice' AND m.notice_key IS NOT NULL
  AND m.data ->> 'event' IN ('live', 'all_live', 'change_live', 'change_step_live')
ON CONFLICT DO NOTHING;

DROP FUNCTION versions_backend_at(uuid, timestamptz);
