# An Android app of every live app

A business on RAK wants its app on the Play Store ("can I have an app?"),
and RAK will not write a second frontend for it. Every app RAK builds is a
web app already, live at an address; an Android app of it is that web app
opened full screen by Chrome, with no address bar: a **Trusted Web
Activity** (TWA), Google's own way to ship a website as a Play Store app.

- **One frontend.** The Android app has no screens of its own. Every change
  RAK makes to the web app is in the Android app the moment it is live, with
  no new upload to the Play Store.
- **No model calls.** The Android app is packaged, not written: a fixed
  Android project with the app's name, address, colours and icon put in,
  built by Gradle on a service of RAK's own. A build costs no credits.
- **The business publishes it.** RAK gives the files; the business uploads
  them from its own Google Play developer account, so the app is theirs on
  the store, in their name.

## What the customer sees

On a live app's page, for a plan that has it (Go Live, Pro), an **Android
app** card:

- the app's name on the phone, its Play Store package name (editable until
  the first download, fixed for good after: Play keys an app by it), and its
  version;
- **Build to try (APK)**: an APK to install on an Android phone (sent
  over WhatsApp, opened, installed with "Install unknown apps" allowed);
- **Build for Google Play (AAB)**: the bundle the Play Console takes. A
  build is made on RAK's side (Builds, below): the page may be refreshed or
  closed while it builds, and the card shows it under way, then **Download**
  for its file, kept a day;
- **New version**: raises the version, for when the app's name, icon or
  address changed (the web app's own changes need none);
- **Play app signing key**: after the first upload, Play Console shows the
  app's "App signing key certificate" SHA-256 (Setup → App signing). Pasted
  here, RAK adds it to the site's `assetlinks.json`, without which the Play
  Store's copy of the app opens with an address bar;
- how to publish, step by step: a Play developer account ($25 once), a new
  app, the AAB in a test track, the store listing (the 512 px icon RAK
  gives, screenshots, a privacy policy page), and for a new *personal*
  developer account, Google's closed test of 12 testers for 14 days before
  it may publish.

A Free app has the card with what Go Live adds; a project not live yet has
none.

## How it works

1. **The signing key.** At the first download RAK asks the Android service
   for a new upload key (`POST /v1/keystore`): a PKCS#12 keystore, its
   password and the certificate's SHA-256. RAK keeps the keystore and its
   password encrypted (AES-256-GCM, its key HMAC-SHA256 of the session
   secret with the label `rak android keystore v1`, as the kit's app keys
   are made from it) and the fingerprint in clear. It is the *upload* key:
   with Play App Signing, Google signs what users install, and a lost upload
   key can be reset by the developer with Google.
2. **The site says the app is its own.** RAK commits
   `frontend/public/.well-known/assetlinks.json` to the app's repository
   (through RAK's GitHub App, on its default branch) naming the package and
   the fingerprints: the upload key's, and Play's once pasted. The push
   releases the web app like any change. Chrome checks this file to open the
   app with no address bar.
3. **The build.** RAK reads the live app's `manifest.webmanifest` for its
   name, short name, theme and background colours, and its `favicon.svg`
   (else an icon of the name's first letter in the theme colour), and asks
   the Android service to build (`POST /v1/build`): it fills a fixed TWA
   project (androidbrowserhelper's `LauncherActivity`), renders the launcher
   and splash icons from the SVG, and runs Gradle offline, signing with the
   upload key. The file comes back in the response, and RAK keeps it a day
   for its owner to download (Builds, below). The release build is not
   shrunk (no R8): the app has no code of its own, and R8 was most of a
   build's time, past its four minutes on a busy node (2026-11-29).
4. **The package name is fixed** once a file has been downloaded
   (`android_apps.locked_at`): Play never takes another package for an app.

## Contracts

### The Android service (`android/`, a service of RAK's inframan.yaml)

A web service with no address of its own (only the api calls it), scaled to
zero when idle (`scaling: concurrency`, at most one pod), on an image with
JDK 17, the Android SDK (the platform and build tools the Play Store's
current target API needs), Gradle with the TWA project's dependencies
fetched at image build, and `rsvg-convert`. It keeps nothing.

`GET /healthz` → 200 `ok`.

`POST /v1/keystore`, JSON `{"common_name": "Apni Dukaan"}` →
`200 {"p12": "<base64>", "password": "<32 chars>", "alias": "upload",
"sha256": "AB:CD:…"}`: an RSA 2048 key, a self-signed certificate of 25
years.

`POST /v1/build`, JSON:

```json
{
  "kind": "apk",                      // or "aab"
  "package_id": "live.inframan.apnidukaan",
  "app_name": "Apni Dukaan · Sidhpura", // the store's and the system's name, ≤ 50
  "launcher_name": "Apni Dukaan",     // under the icon, ≤ 30
  "host": "web-apni-dukaan-sidhpura-s-bpx7z.prod-f498af8b.alpha.inframan.live",
  "start_path": "/",
  "theme_color": "#136c3a",
  "background_color": "#fbf8f1",
  "icon_svg": "<svg …>",              // or "icon_png": "<base64>", or neither
  "version_code": 1,
  "version_name": "1.0.0",
  "signing": {"p12": "<base64>", "password": "…", "alias": "upload"}
}
```

→ `200`, the file as the body (`application/vnd.android.package-archive`
for an APK, `application/octet-stream` for an AAB), with
`X-Upload-SHA256: AB:CD:…`. Refusals are JSON `{"error": {"code",
"message"}}`: `400 invalid` (each field checked: a package name as Play
takes it, a host name, colours `#rrggbb`, a version code 1 to 2100000000,
an SVG or PNG under 1 MiB), `500 build_failed` with the build log's last
4 KiB in `error.log`. One build at a time (`429 busy` for a second); a
build has 4 minutes.

### The api (`api/`)

`plans.Plan` gains `Android bool` (`json:"android"`): Free false, Go Live
and Pro true.

Table `android_apps` (migration 0025): `project_id` (key), `package_id`
(unique), `app_name`, `launcher_name`, `version_code`, `version_name`,
`keystore` and `keystore_password` (sealed, bytea), `upload_sha256`,
`play_sha256`, `locked_at`, `assetlinks_sha` (the commit that last wrote
the file), `created_at`, `updated_at`. Deleted with the project.

`ANDROID_URL` (the service's connection, `service/rak/android`); without it
the card says Android apps are not set up here.

Routes, the signed-in owner's project only:

- `GET /api/projects/{id}/android` →

  ```json
  {"android": {
    "available": true,
    "reason": "",                 // "plan", "not_live" or "not_set_up" where not available
    "package_id": "live.inframan.apnidukaan",
    "app_name": "Apni Dukaan · Sidhpura",
    "launcher_name": "Apni Dukaan",
    "version_code": 1,
    "version_name": "1.0.0",
    "host": "web-….inframan.live",
    "locked": false,
    "upload_sha256": "",
    "play_sha256": "",
    "asset_links": {"state": "none", "url": "https://<host>/.well-known/assetlinks.json"}
  }}
  ```

  Before anything is saved it answers the defaults: the package
  `live.inframan.<the slug with its hyphens taken out>`, and the names from
  the live app's manifest (else the project's name). `asset_links.state`
  is `none` (no file committed), `committed` (committed, not yet served)
  or `live` (served, naming every fingerprint RAK has).
- `PUT /api/projects/{id}/android`, any of `package_id`, `app_name`,
  `launcher_name`, `play_sha256` → the same answer. `package_id` once
  locked is refused (`409 package_locked`); `play_sha256` must be 32 bytes
  as hex, colons or not (kept upper case with colons), and a new one
  commits `assetlinks.json` again.
- `POST /api/projects/{id}/android/version` → the version code one up and
  the version name's last part one up; the same answer.
- `POST /api/projects/{id}/android/build`, `{"kind": "apk" | "aab"}` → the
  file, `Content-Disposition: attachment; filename="<slug>-<version_name>.<kind>"`.
  The first one makes the key and commits `assetlinks.json`, and every one
  locks the package. Refusals are the api's own `{"error": "<sentence>",
  "code": "<code>"}` (as `writeError` writes every refusal of the web API):
  `402 plan` (with `"plan": "go_live"`, the cheapest plan that has it, and
  `"upgrade": true`), `409 not_live`, `503 not_set_up`, `503 busy` (the
  service builds another app; `Retry-After: 60`), `502 build_failed` (the
  service's message, never its log).

As built (`api/internal/android`, `api/internal/web/android.go`): the PUT,
version and build routes refuse as the build does (`402 plan`, `409
not_live`, `503 not_set_up`); the PUT's own are `400 invalid_package_id`,
`invalid_app_name`, `invalid_launcher_name`, `invalid_play_sha256`, `409
package_locked` and `409 package_taken` (another app on RAK has it); the
version's `409 version_limit`; the build's `400 invalid_kind`. GET answers
`"plan": "go_live"` beside `reason: "plan"`, and a PUT whose
`assetlinks.json` could not be written says so in `asset_links.error` (it
is written again at the next download). `asset_links.state` is `none`
until a file naming the fingerprints RAK has now is committed (a new Play
fingerprint makes it `none` until it is), and `live` is read from the site
every 30 s at most. A default package another app has is given a number
(`live.inframan.shop2`).

#### Builds (2026-11-29)

A build was the request that asked for it: a page refreshed or closed while
it built cancelled it, and nothing was kept. Now it is made apart from the
request, and its file kept:

- Table `android_builds` (migration 0027): `id`, `project_id`, `kind`,
  `status` (`building`, `ready`, `failed`), the version it was asked at,
  `filename`, `content_type`, `size`, `file` (bytea, NULL once let go of),
  `error`, `heartbeat_at`, `created_at`, `finished_at`, `expires_at`. One
  build at a time a project (a partial unique index); deleted with the
  project.
- `POST /api/projects/{id}/android/builds`, `{"kind": "apk" | "aab"}` →
  `202 {"android": <the card>, "build": <the build>, "started": true}`, or
  `200` with the build under way (`"started": false`) where the project
  builds one already. Refused as the card is (`402 plan`, `409 not_live`,
  `503 not_set_up`, `400 invalid_kind`).
- The api packages it on its own (`web/android_builds.go`): one at a time a
  process, beating every 20 s; while the service builds another app it asks
  again every 20 s, fifteen minutes in all. Ready, its file is kept 24 hours
  and the project's earlier file of its kind let go of; failed, `error` is
  its owner's sentence (the service's log stays RAK's). A build that stopped
  beating 90 s ago (the api restarted under it) reads failed, "RAK restarted
  while it built your Android app. Build it again."
- `GET /api/projects/{id}/android` gains `builds`: the newest of each kind,
  APK first, each `{id, kind, status, version_code, version_name, filename,
  size, error, created_at, finished_at, expires_at, download_url}`;
  `download_url` is there while the file is kept.
- `GET /api/projects/{id}/android/builds/{build}/file` → the file, as an
  attachment; `404 not_found` once it is not kept.
- `POST /api/projects/{id}/android/build` stays, answering the file in the
  request as before, for a page from before.

#### From the admin console

An admin builds any live app's Android app for its owner, whatever the
owner's plan, and sends them the file (`web/android_admin.go`):
`GET /api/admin/projects/{projectId}/android`,
`POST /api/admin/projects/{projectId}/android/builds` and
`GET /api/admin/projects/{projectId}/android/builds/{build}/file`, each an
admin's alone (404 to anyone else) and answered as the owner's are, the
plan check passed over and every `download_url` under `/api/admin`. The
build is the owner's: its first makes the signing key and fixes the
package name, and the owner's card, on a plan with Android apps, lists its
file too. Each build is kept in the audit log as `android.build` (its kind,
the build, whether it started one) and each download as `android.download`.

### The web (`web/`)

The **Android app** card on a project's page (`web/src/pages/project/`), as
above, with its own small API module. A build is started on RAK's side and
shown as "Building your APK… (about a minute) You can leave this page: it'll
be here to download when you come back"; the card reads the app every 3 s
while one is under way, saves the file of a build this page started once it
is ready, and lists the files kept with **Download**, their size and until
when. A build that failed in the last day says why. On a phone the card is
one column.

Admin → Projects → a project shows an **Android app** card for a live app
(`web/src/pages/admin/AdminAndroid.jsx`): its package, name and version,
**Build APK** and **Build AAB**, the build under way, and the files kept
with **Download**.

## Later

- The Play Store listing kit: the 512 px icon, a 1024×500 feature graphic
  and phone screenshots, made by RAK from the live app.
- A privacy policy page every app can have (the store asks for one).
- On WhatsApp: *android app* sends the APK.
- An App Store app (Capacitor; needs a Mac and an Apple account).
