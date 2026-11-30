-- Bringing a customer's records into their live app on rak-engine
-- (store/data_imports.go, internal/dataimport): the files they uploaded, read
-- into tables and kept only until the import is over, how each file's
-- columns map to the app's collections, and what came of it. The rows
-- themselves are written to the app by its engine, which keeps under the
-- import's id which rows it wrote, so the whole import can be undone.
--
-- (Numbered 0045: 0039 to 0044 are other tracks'.)

CREATE TABLE data_imports (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- Who uploaded the files: the customer, or an admin of RAK's for them
    -- (kept as the audit log keeps one).
    user_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    by_admin     boolean NOT NULL DEFAULT false,
    admin_email  text NOT NULL DEFAULT '',
    status       text NOT NULL DEFAULT 'draft'
                 CHECK (status IN ('draft', 'queued', 'running', 'done', 'failed', 'undoing', 'undone')),
    -- Each file read: its name, its columns and how many rows it holds.
    files        jsonb NOT NULL DEFAULT '[]',
    -- How each file's columns map to the app (dataimport.Plan).
    plan         jsonb NOT NULL DEFAULT '{}',
    -- What came of it so far: counts per file, and the rows refused
    -- (dataimport.Result).
    result       jsonb NOT NULL DEFAULT '{}',
    error        text NOT NULL DEFAULT '',
    -- An undo: the status it was asked from (done, or failed: an import
    -- that stopped part of the way is undone as one that finished), which
    -- it goes back to where the app refuses it, and why it was refused.
    undo_from    text NOT NULL DEFAULT '',
    undo_error   text NOT NULL DEFAULT '',
    -- The process working on it holds it until then: another takes it over
    -- once it lapses.
    lease_until  timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    started_at   timestamptz,
    finished_at  timestamptz,
    undone_at    timestamptz,
    CHECK (by_admin OR admin_email = '')
);
-- One import of a project is under way at a time.
CREATE UNIQUE INDEX data_imports_one_active ON data_imports (project_id)
    WHERE status IN ('queued', 'running', 'undoing');
CREATE INDEX data_imports_project ON data_imports (project_id, created_at DESC);
CREATE INDEX data_imports_work ON data_imports (status, lease_until) WHERE status IN ('queued', 'running', 'undoing');

-- The tables read from the uploaded files (gzipped JSON: their columns and
-- rows), kept until the import is over and then deleted.
CREATE TABLE data_import_files (
    import_id  uuid NOT NULL REFERENCES data_imports (id) ON DELETE CASCADE,
    position   int NOT NULL,
    name       text NOT NULL,
    data       bytea NOT NULL,
    PRIMARY KEY (import_id, position)
);
