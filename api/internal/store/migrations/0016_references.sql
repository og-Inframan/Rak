-- Adapt an existing app (docs/plans/adapt-existing-app.md): the customer
-- attaches a GitHub repository to their project, and the planner
-- adapts its features. The api reads the repository when it is attached and
-- keeps a digest of it here, which the planner reads through its tools; the
-- customer's message attaching it is a message of its own kind.

ALTER TABLE messages DROP CONSTRAINT messages_kind_check;
ALTER TABLE messages ADD CONSTRAINT messages_kind_check
    CHECK (kind IN ('text', 'questions', 'palettes', 'design', 'answers', 'choice', 'notice', 'reference'));

-- A repository attached to a project, as RAK read it: the project's newest
-- is its current one.
CREATE TABLE reference_repos (
    id          bigserial PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- owner/name, as GitHub writes it, and its address.
    repo        text NOT NULL CHECK (repo <> ''),
    url         text NOT NULL,
    branch      text NOT NULL,
    commit_sha  text NOT NULL,
    -- GitHub's SPDX identifier of its licence, '' for none it knows.
    license     text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    -- Not shown to everyone on GitHub: read with the customer's own token,
    -- which is kept nowhere.
    private     boolean NOT NULL DEFAULT false,
    files       integer NOT NULL DEFAULT 0 CHECK (files >= 0),
    -- What the planner reads of it, and whether something was left out.
    digest      text NOT NULL,
    digest_cut  boolean NOT NULL DEFAULT false,
    -- Where the project was when it was attached.
    stage       text NOT NULL CHECK (stage IN ('start', 'middle')),
    -- The project's own app as its repository read then: the routes its
    -- frontend declares, and its builder's design notes.
    app_routes  jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(app_routes) = 'array'),
    app_notes   text NOT NULL DEFAULT '',
    app_read_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX reference_repos_project ON reference_repos (project_id, id DESC);
