-- An Android app of every live app (rak/docs/plans/android-app.md): the web
-- app opened full screen by Chrome (a Trusted Web Activity), packaged by RAK's
-- Android service and published by the business from its own Play account.
-- One a project, deleted with it.
CREATE TABLE android_apps (
    project_id         uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    -- Its Play Store package: Play keys an app by it, so it is fixed once a
    -- file has been downloaded (locked_at), and one is one app's alone.
    package_id         text NOT NULL UNIQUE CHECK (length(package_id) <= 150 AND
                           package_id ~ '^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$'),
    -- The store's and the system's name, and the name under its icon.
    app_name           text NOT NULL CHECK (length(app_name) BETWEEN 1 AND 50),
    launcher_name      text NOT NULL CHECK (length(launcher_name) BETWEEN 1 AND 30),
    version_code       integer NOT NULL DEFAULT 1 CHECK (version_code BETWEEN 1 AND 2100000000),
    version_name       text NOT NULL DEFAULT '1.0.0' CHECK (length(version_name) BETWEEN 1 AND 50),
    -- The upload key: a PKCS#12 keystore and its password, each sealed
    -- (AES-256-GCM, its key made from RAK's session secret), made by the
    -- Android service at the first download. NULL before.
    keystore           bytea,
    keystore_password  bytea,
    -- The upload key's certificate's SHA-256, and Play's app signing key's
    -- once its owner pastes it: upper-case hex with colons, "" for none.
    upload_sha256      text NOT NULL DEFAULT '' CHECK (upload_sha256 ~ '^([0-9A-F]{2}(:[0-9A-F]{2}){31})?$'),
    play_sha256        text NOT NULL DEFAULT '' CHECK (play_sha256 ~ '^([0-9A-F]{2}(:[0-9A-F]{2}){31})?$'),
    -- When the first file was downloaded: the package is fixed from then.
    locked_at          timestamptz,
    -- The commit that last wrote frontend/public/.well-known/assetlinks.json
    -- to the app's repository; "" before one did.
    assetlinks_sha     text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at         timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((keystore IS NULL) = (keystore_password IS NULL)),
    CHECK ((keystore IS NULL) = (upload_sha256 = ''))
);
