-- A project's builder agent is an Inframan application of its own, made from
-- the second section of the repository's inframan.yaml (<slug>-builder), so
-- it is released without waiting for the app's first release: the app is
-- app_id, the builder's application builder_app_id. A project made before
-- has one application holding both: its builder_app_id is '', and the
-- builder is in app_id.
ALTER TABLE projects ADD COLUMN builder_app_id text NOT NULL DEFAULT '';
