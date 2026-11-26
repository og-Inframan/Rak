-- What the builder does now, in the customer's words (rak/docs/plans/
-- live-build.md, R2): a line for each meaningful tool call of a build's run,
-- read from its transcript by the orchestrator, once for every viewer. Apart
-- from build_events, which keeps the build's stages: a run writes hundreds of
-- these, and the stages' readers read their events whole.
--
-- run_id and seq are the run and the transcript's event a line was read from,
-- so a build resumed by another process writes no line twice; at is when the
-- builder did it; done marks a test or build that came out right.

CREATE TABLE build_activity (
    id        bigserial PRIMARY KEY,
    build_id  uuid NOT NULL REFERENCES builds (id) ON DELETE CASCADE,
    run_id    text NOT NULL DEFAULT '',
    seq       integer NOT NULL DEFAULT 0,
    at        timestamptz NOT NULL DEFAULT clock_timestamp(),
    step      integer NOT NULL DEFAULT 0 CHECK (step >= 0),
    words     text NOT NULL,
    done      boolean NOT NULL DEFAULT false
);
CREATE INDEX build_activity_build ON build_activity (build_id, id);
