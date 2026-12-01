-- Images in the chat: a customer sends the planner a screenshot, a design
-- they like, their logo or photos of their products (store/images.go). Each
-- is kept here as the api wrote it again (smaller, nothing of its file but
-- its pixels) with a thumbnail, and the message that carried it names it in
-- its data. An image the planner marks as part of the app is an asset: given
-- a path in the app's repository, which the orchestrator commits it to
-- before the next builder's run.
--
-- (Numbered 0037: 0030 to 0036 are other tracks'.)

CREATE TABLE chat_images (
    id            text PRIMARY KEY CHECK (id ~ '^img_[a-z0-9]{12}$'),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- The message that carried it; NULL while it is uploaded and not sent.
    message_id    bigint REFERENCES messages (id) ON DELETE SET NULL,
    name          text NOT NULL CHECK (name <> ''),
    content_type  text NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png')),
    width         integer NOT NULL CHECK (width > 0),
    height        integer NOT NULL CHECK (height > 0),
    data          bytea NOT NULL,
    thumb         bytea NOT NULL,
    thumb_type    text NOT NULL CHECK (thumb_type IN ('image/jpeg', 'image/png')),
    -- What the planner marked it for in the app ('' for no asset), and its
    -- file in the app's repository, kept once given.
    asset_use     text NOT NULL DEFAULT '',
    asset_path    text NOT NULL DEFAULT '',
    asset_at      timestamptz,
    -- When the orchestrator put the asset in the repository.
    committed_at  timestamptz,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (asset_use = '' OR asset_path <> '')
);
CREATE INDEX chat_images_project ON chat_images (project_id, created_at);
CREATE INDEX chat_images_user ON chat_images (user_id, created_at);
CREATE UNIQUE INDEX chat_images_asset_path ON chat_images (project_id, asset_path) WHERE asset_path <> '';
