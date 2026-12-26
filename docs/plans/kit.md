# RAK Kit: sign-in, one-time codes and uploads for every app RAK builds

The customer of 2026-11-25 asked that apps built by RAK have Google sign-in,
phone sign-in with a one-time code (Fast2SMS, whose key is on Prod as the
infrastructure secret `THELAWALA_FAST2SMS_API_KEY`), and image uploads. No
payments for now.

None of these can be built into each app alone: Google sign-in needs an OAuth
client per app, SMS needs a provider key, uploads need somewhere to keep the
files. So RAK runs them once, as **RAK Kit**, a service of RAK's own
application with a public address, and every app uses it.

## The service

- **`kit`**, a service of RAK's application on Prod: `api/cmd/kit`, the api's
  image (`/app/kit`), `auto_domain: true`, so it is
  `https://kit-rak.prod-f498af8b.alpha.inframan.live` (`KIT_PUBLIC_URL`).
- **Its database** is RAK's (`DATABASE_URL: postgres/rak-db`), in tables of
  its own (`kit_*`), migrated by the kit at start from
  `api/internal/kit/migrations/` (idempotent SQL, applied in name order,
  recorded in `kit_migrations`).
- **RAK's store** too, for plans and credits: the kit opens it as the mcp
  server does (`serve.OpenStore`), which migrates RAK's own tables as well, on
  a pool of its own of two connections (`store.Postgres` is made from a URL
  alone). Through it the kit reads each app's owner's plan and credits, and
  charges the codes it texts (below).
- **Its settings:**
  - `KIT_PUBLIC_URL`;
  - `KIT_APPS` (optional): apps RAK did not build that sign in with Google
    through the kit too, `slug=https://host` separated by commas. The kit logs
    each one's key as it starts. They get no codes by SMS;
  - `KIT_KEY_SECRET`: the secret `rak-session-secret`, which app keys are made
    from;
  - `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`: RAK's OAuth client, the
    secret `rak-google-client-secret`;
  - `FAST2SMS_API_KEY`: the secret `THELAWALA_FAST2SMS_API_KEY`;
  - the media bucket (track K3 says how);
  - `RAK_SMS_PAISE`, `RAK_PAISE_PER_DOLLAR` and `RAK_PAISE_PER_CREDIT`, as
    the api reads them, each `plans.DefaultRates`' where unset (25 paise an
    SMS, ₹88 to the dollar, ₹10 a credit): what a code texted is charged.
- **Two replicas**: the rate limits (`Limits`, `kit_rate_hits`), the quotas,
  sign-ins, codes and uploads are all kept in Postgres, which both count in
  together.

## An app's key

`kit.AppKey(secret, slug)` is `rkp_<slug>_<mac>`. RAK's orchestrator renders
it into the app's `inframan.yaml`, in the api service's env:
`RAK_KIT_URL: https://kit-…` and `RAK_KIT_KEY: rkp_…`.

The key is **publishable**, not a secret: Inframan offers RAK no way to put a
secret on an app (`create_infra_secret` and `update_env_group_vars` are a
person's). It names the app and is held to its quotas, and nothing it opens is
worth more than that:
- a sign-in's code goes only to the app's own origin, and is exchanged with
  PKCE;
- an upload needs a ticket the app's backend asks for.

The app's origins are its project's live address (`projects.live_url` in RAK's
database), `https` alone (`App.Allows`).

## Plans and test numbers

An app is on its project's owner's plan
(`docs/plans/plans-and-credits.md`). The directory (`AppDirectory`) gives each
app its project, its owner and the owner's plan: the project is read each
time, so an app that has just gone live is served from its address at once,
and the plan, read through RAK's billing (`store.Billing.Account`), is kept a
minute, or until a paid plan ends where that is sooner. A plan that cannot be
read holds back only what the plan decides: the app still signs people in
with Google, takes uploads and signs in its test numbers, and a code to any
other number is 503 `unavailable` until the plan is read, never texted, or
refused, by mistake.

The plan says what is done with a phone code (`Plan.PhoneCodes`):
- **A test number** is one the owner added to the app on RAK
  (`project_test_numbers`, in RAK's database, read by the app's slug and the
  number's 10 digits, as `NormalizePhone` gives them), with a fixed code. On
  any plan it is texted nothing and charged nothing, and counts against no
  limit and no quota; its code is the one the owner set, kept hashed
  (`TestCodeHash` under the kit's key secret, the slug, the 10 digits and the
  code), and a try is hashed the same way and compared in constant time.
- **On a plan without phone codes** (Free), any other number is texted
  nothing.
- **On a paid plan**, a code is texted as below, and charged to the owner:
  one SMS (`RAK_SMS_PAISE`, in credits at `RAK_PAISE_PER_CREDIT`: 25
  milli-credits by default), `store.RefSMS`, its `RefID` the code's own ID (a
  UUID, the `id` of its `kit_otp_codes` row, which each send replaces), noted
  "Sign-in code by SMS". It is charged once Fast2SMS says it is sent; a send
  Fast2SMS refused or did not answer is charged nothing. A charge that could
  not be kept is logged with the code's ID, and the person still has their
  code. While the owner's balance is at or below zero nothing is texted; the
  code that spends their last credit may take it below, by the one SMS.

## Quotas, per app and UTC day

One-time codes 100, sign-ins 2,000, image uploads 200 MiB, video uploads
500 MiB (`DefaultQuotas`).
They are counted in `kit_usage` (app, kind, day, count), which billing will
read. A call over its quota is 429 `quota_reached`, with a sentence saying
which allowance, and when it starts again.

## The API

Errors are `{"error": "<a sentence>", "code": "<a word>"}`. A call with no
key, or the wrong one, is 401 `bad_key`.

### Google sign-in (K1): OAuth's authorization code with PKCE, RAK in the middle

1. **`GET /v1/auth/google/start`**, with query `key`, `return_to` (a URL on
   one of the app's origins), `state` (the app's, 8–200 characters) and
   `code_challenge` (S256, 43 characters).
   - The kit keeps them under a state of its own for 10 minutes.
   - It counts a sign-in against the quota.
   - It sends the browser to Google: scopes `openid email profile`, its own
     PKCE, a nonce, and the redirect `KIT_PUBLIC_URL/v1/auth/google/callback`.
   - A `return_to` off the app's origins is a 400 page that says so, never a
     redirect.
2. **`GET /v1/auth/google/callback`** is Google's return.
   - The kit exchanges Google's code and verifies the ID token. Reuse
     `api/internal/auth`'s OIDC code, exporting what the kit needs.
   - It makes a one-time code: 32 random bytes, kept hashed for 60 seconds,
     bound to the app and the challenge.
   - It sends the browser to `return_to?code=<code>&state=<app state>`.
   - A person who cancels at Google is sent to
     `return_to?error=access_denied&state=…`.
3. **`POST /v1/auth/google/exchange`** (bearer key), `{"code", "code_verifier"}`:
   - answers `{"provider": "google", "sub", "email", "email_verified", "name", "picture"}`;
   - the code works once, for that app, with the verifier of its challenge;
   - anything else is 400 `bad_code`.

The app keeps its own users and sessions. Google's consent screen names RAK's
client.

### One-time codes by SMS (K2): Fast2SMS

- **`POST /v1/otp/send`** (bearer key), `{"phone", "visitor"}`: `visitor`,
  optional, is the address of the person asking, as the app's backend read
  it.
  - The phone is an Indian mobile number: 10 digits starting 6–9, a leading
    `+91`, `91` or `0` and spaces taken off. Any other is 400 `bad_phone`.
  - To one of the app's test numbers, on any plan: nothing is texted, and the
    answer is a sent code's (below).
  - To any other number, on a plan without phone codes: 403
    `phone_codes_not_on_plan`, "Phone codes are not on this app's plan. Sign
    in with Google." The app shows the sentence.
  - On a paid plan whose owner has no credits left: 403
    `owner_out_of_credits`, "Sign-in codes are paused until this app's owner
    has credits again."
  - Neither refusal counts against a limit or the quota.
  - The kit makes a 6-digit code (`crypto/rand`), keeps it hashed with the
    app and the phone for 5 minutes, and sends it through Fast2SMS's OTP route.
  - Limits: one send a phone every 30 seconds and 5 a phone an hour,
    whichever app asks; and 20 an hour for one of an app's visitors (the
    caller's address where the app names none). Every app's backend reaches
    the kit from its cluster's one outbound address, so a limit on that
    address alone would hold every app's visitors to one count. A send over a
    limit is 429 `too_many`, with `retry_after`.
  - It counts against the quota.
  - Answers `{"sent": true, "expires_in": 300, "resend_after": 30}`.
  - Fast2SMS refusing, or not answering, is 502 `sms_failed`, with a sentence
    and nothing of the key.
- **`POST /v1/otp/verify`** (bearer key), `{"phone", "code"}`.
  - Answers `{"verified": true, "phone": "+91XXXXXXXXXX"}`, and the code is
    used up.
  - A wrong code is `{"verified": false, "attempts_left": n}` (200), at most 5
    tries a code.
  - An expired or used code is `{"verified": false, "expired": true}`.
  - A test number's try is compared with the code its owner set, which no
    send replaces and the right try does not use up. Its wrong tries are held
    to the kit's limits instead: five in 15 minutes, each answered with the
    `attempts_left` before the number locks; then every try, the right code
    among them, is 429 `too_many` with `retry_after`, until the first of the
    five is 15 minutes old.

### Image and video uploads (K3)

1. **`POST /v1/media/tickets`** (bearer key, from the app's backend).
   - Answers `{"ticket", "upload_url": "KIT_PUBLIC_URL/v1/media?ticket=…", "expires_at", "max_bytes": 10485760}`.
   - A ticket is good for one upload within 10 minutes. It is signed (HMAC
     with `KIT_KEY_SECRET`) and names the app.
   - With `?kind=video` it is for a short video, and `max_bytes` is 33554432.
2. **`POST /v1/media?ticket=…`**, from the browser: multipart, field `file`.
   - CORS: the app's origins, `POST` and `OPTIONS`.
   - The kit reads the image itself, whatever the browser called it: JPEG,
     PNG, WebP, or GIF (its first frame). At most 10 MiB and 40 megapixels.
   - It writes it again, which drops what the file carried (EXIF and location
     among it): JPEG at quality 82, PNG where it has transparency, its longest
     side at most 2,000 pixels.
   - It keeps it as `apps/<slug>/<random>.<ext>` and counts the bytes against
     the quota.
   - Answers `{"url": "KIT_PUBLIC_URL/media/<slug>/<random>.<ext>", "width", "height", "bytes", "content_type", "delete_key"}`.
   - A video (its ticket asked for with `?kind=video`) is kept as it came: the
     kit has nothing to decode one with, so the app's page writes the clip small
     before it sends it. The kit takes an MP4 of one H.264 track and at most one
     of AAC sound, which every phone plays, and refuses any other (400
     `not_a_video`). It blanks every box not needed to play it (the place, the
     title, what filmed it) and the times it was made. At most 32 MiB; it counts
     against the day's video quota, not the images'. The answer has `seconds` too.
3. **`GET /media/{slug}/{file}`** is the image or the video:
   - public, `Cache-Control: public, max-age=31536000, immutable`, its content
     type, `X-Content-Type-Options: nosniff`;
   - a video in parts too (`Range`), which iPhones need to play one;
   - 404 for one there isn't.
4. **`DELETE /media/{slug}/{file}`** (bearer: the `delete_key` its upload was
   answered with) deletes the file and every version the bucket keeps of it.
   - Each key deletes one file (HMAC with `KIT_KEY_SECRET` of its object).
     The kit keeps none, so an app that wants to delete an image keeps its
     key, away from its pages. The app's own key does not delete: it is
     publishable, and an image's address is in the app's pages.
   - Answers `{"deleted": true}`, for one gone already too; 403
     `bad_delete_key` for any other key.
   - No CORS: an app's backend calls it. The day's quota is not given back,
     and a copy a browser cached stays there until it drops it.

## In each app (track D, beside the template's starter app, track B)

The starter app's backend has `internal/rakkit` (Go module `app`):
- a client of the three APIs;
- the routes the frontend calls:
  - `GET /api/auth/google/start` and `GET /api/auth/google/callback`;
  - `POST /api/auth/otp/send` and `POST /api/auth/otp/verify`;
  - `GET /api/auth/me` and `POST /api/auth/logout`;
  - `POST /api/uploads/ticket`;
- the app's own users and sessions (tables `users`, `sessions`; an HttpOnly,
  Secure, SameSite=Lax cookie);
- `rakkit.CurrentUser(r)` for the app's own routes.

Its frontend has `src/rak/`: a "Continue with Google" button, a phone sign-in
form (number, then code), an image upload field (it asks for a ticket, then
posts the file to the kit), and `useUser()`.

The starter's `main.go` mounts it: `rakkit.Mount(mux, pool, rakkit.ConfigFromEnv())`. The builder's prompt says
to use these, and never to build sign-in or uploads of its own.

## What a person does once

- Add `https://kit-rak.prod-f498af8b.alpha.inframan.live/v1/auth/google/callback`
  to RAK's Google OAuth client's authorized redirect URIs.
- **The media bucket** (track K3). The kit keeps uploads in a Cloud Storage
  bucket of Prod's own project (og-inframan), which Inframan's Storage app
  makes, and writes to it as its own Google service account (Workload
  Identity: the GKE metadata server gives the kit's pod that account's token,
  so no key exists anywhere). Inframan makes the bucket and the account's
  name, and cannot grant one to the other: that is a person's, once, in this
  order.
  1. **Make the bucket** (done on 2026-11-25: instance `rak-media`,
     `installed_app_id` `46163456-1944-4d54-aa68-742af70cae50`). In the console, Prod → **Apps** → **Add app** →
     **Storage**, instance name `rak-media` (or an assistant's
     `install_addon` with Prod's `infrastructure_id`
     `f498af8b-46c1-4a34-9c5e-c75546d1f819`, `app_id`
     `00000000-0000-0000-0000-000000000012`, `instance_name: rak-media`,
     `tier: basic`). It needs no identity of its own, so it starts at once;
     wait until the instance reads ready (`get_installed_app`). The bucket is
     `inframan-st-f498af8b-rak-media`, in asia-south1, uniform access,
     versioned, private: nothing reads it but the kit, which serves the
     images itself at `/media/…`. It cannot be declared under `appstore:`
     (only Postgres and Redis can).
  2. **Release `kit` once without the bucket.** A service's identity is set
     up on its row, which its first release makes, and a release that
     connects to a bucket is refused until the grant is verified. Without
     `KIT_MEDIA_BUCKET` the kit runs and answers 503 `unavailable` to
     everything under `/v1/media` and `/media/`.
  3. **Give `kit` its Google account.** The kit service → **Settings** →
     **Identity** → **Enable Workload Identity** (`enable_wif` with its
     `service_id`). Run the script it shows in Cloud Shell on og-inframan: it
     makes `svc-rak-kit@og-inframan.iam.gserviceaccount.com` and lets
     `serviceAccount:og-inframan.svc.id.goog[rak/svc-rak-kit]` (the kit's
     Kubernetes service account) be it, with
     `roles/iam.workloadIdentityUser`. Then **Verify** (`verify_wif`, then
     `get_service_wif_info` until `wif_status` is `BOUND`); Inframan releases
     the application again so the kit's pod runs as the account.
  4. **Grant it the bucket.** The kit service → **Variables** → add a
     connection to `storage/rak-media` (`get_storage_access_setup` with the
     rak-media instance's `installed_app_id` and the kit's `service_id`). It
     shows two commands; run them in Cloud Shell:
     ```
     gcloud storage buckets add-iam-policy-binding "gs://inframan-st-f498af8b-rak-media" \
       --project="og-inframan" \
       --member="serviceAccount:svc-rak-kit@og-inframan.iam.gserviceaccount.com" \
       --role="roles/storage.objectAdmin"
     gcloud storage buckets add-iam-policy-binding "gs://inframan-st-f498af8b-rak-media" \
       --project="og-inframan" \
       --member="serviceAccount:svc-rak-kit@og-inframan.iam.gserviceaccount.com" \
       --role="roles/storage.legacyBucketReader"
     ```
     Then **Verify** (`verify_storage_access`, then `get_storage_access_setup`
     until `status` is `verified`). These are the account's only grants.
  5. **Connect it in inframan.yaml** and release. The kit service's
     `connections:` gains
     ```yaml
           KIT_MEDIA_BUCKET: storage/rak-media
     ```
     which gives the pod `KIT_MEDIA_BUCKET=inframan-st-f498af8b-rak-media`
     (the bucket's name; `cmd/kit` then gives the kit
     `kit.NewGCSBlobs(bucket)` and `kit.NewPostgresMediaStore(pool)`).
     Decoding a 40-megapixel image takes hundreds of MiB, and the kit lets
     its decodes take 512 MiB at once (one larger runs alone), so the
     service's `resources` want `memory_limit: "1Gi"` (its request can stay
     small, `128Mi`), with `GOMEMLIMIT: 900MiB` in its `env`.

## How each app uses it (track D, as built)

**Backend**: `backend/internal/rakkit` (files `*.go.tmpl`, like the
starter's), standard library and pgx alone. `rakkit.Mount(mux, pool,
rakkit.ConfigFromEnv())` returns at once and makes `users` (id uuid, name,
email, phone, picture, google_sub, created_at; email, phone and google_sub
unique where set) and `sessions` (token_hash, user_id, expires_at) in the
background. An app table that belongs to a person has
`user_id uuid REFERENCES users (id)`, and its migrations call
`rakkit.Migrate(ctx, pool)` first.

- `Config{URL, Key, PublicURL}` from `RAK_KIT_URL`, `RAK_KIT_KEY` and the
  optional `APP_PUBLIC_URL`; without it the app's origin is the request's
  `X-Forwarded-Proto` and `X-Forwarded-Host`, which the starter's nginx sets.
  Optional: `CanUpload`, `Logger`, `HTTPClient`, `Now`.
- `rakkit.CurrentUser(r) (User, bool)`, `rakkit.RequireUser(h)` (401
  `signed_out`), `rakkit.RequireUserFunc(f)`, `rakkit.TicketHandler()` (a
  ticket for whoever reaches it: behind the admin PIN, say).
- The session is `__Host-rak_session` (HttpOnly, Secure, SameSite=Lax, 30
  days), kept by the token's SHA-256. A sign-in by one way while signed in by
  the other adds it to the same user; a Google sign-in links a user by email
  only where Google verified it.
- A Google sign-in that did not finish comes back to `next` with
  `?signin_error=cancelled|expired|failed|unavailable`; the kit's
  `error_description` for a `server_error` travels in a one-minute
  `__Host-rak_signin_error` cookie, never the URL.
- The kit's refusals pass on with their status, sentence, code and
  `retry_after`; a key it refuses is a 502 with its code, logged without the
  key. A send names the visitor (`visitor`, the address the app read),
  which the kit holds to 20 an hour; the app holds each visitor to 10 an hour
  too.
- Its POST routes refuse a request from another site (`CrossOriginProtection`).

**Frontend**: `frontend/src/rak`: `GoogleButton` (`next`, `label`, `theme`),
`PhoneSignIn` (`onSignedIn`), `ImageUpload` (`onUploaded({url, width,
height})`, `value`, `label`, `ticketUrl`, `ticketHeaders`), and `useUser()`
(`{user, loading, error, signedIn, refresh, signOut}`), styled from
theme.css's tokens. Their tests need vitest, jsdom and
@testing-library/react, which the starter has.
