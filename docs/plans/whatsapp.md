# RAK on WhatsApp

People make an app with RAK by chatting on WhatsApp: they describe their
business, answer the planner's questions, tap **Build it** when the plan is
right, and hear on WhatsApp as each step goes live. It goes through
Fast2SMS's WhatsApp API, on RAK's Fast2SMS account and the WhatsApp number
already connected there. The code is `api/internal/whatsapp`.

## What it does

- **A number is a person.** The first message from a number RAK does not know
  makes a Free account for it, as a Google sign-in makes one for an email
  (`users.google_sub` = `whatsapp:<number>`, no email). An account made on the
  web connects its number from **Your plan and credits → WhatsApp → Connect
  WhatsApp**: a link opens a chat with RAK with a one-time code typed in
  (`RAK-` and ten letters and digits, ten minutes, one use). Sending it links
  the number to that account. A number that had made an account of its own on
  WhatsApp, with no apps and no payment, is moved onto the web account (its
  empty account deleted); one with apps or a payment is not, and the person
  is told to disconnect it first. An account made on WhatsApp cannot
  disconnect its number: it is how it signs in.
- **Signing in on the web from WhatsApp.** Whoever made their account on
  WhatsApp sends **web** (or taps **Open on the web**) and gets a link to
  `https://rak.inframan.live/signin/whatsapp?token=…`: a sign-in that works
  once, for 30 minutes. The token is spent by a POST from that page, never by
  opening the link, so a chat app that opens it ahead for a preview spends
  nothing; the page takes it off the address at once. Every other link the
  chat sends to a project's page (a plan, designs, a build) is such a link
  too, whoever the account is: its number was proven its own. An update sent
  as a template (below) links the plain page, where a WhatsApp-only person
  signing in is told to send **web**.
- **The chat is the web's chat.** Each message goes to the person's current
  project, through the same web API the page calls (`web.Server.ServeAs`, as
  that person): the same relay to the planner, the same credits and plan
  checks, the same refusals. The planner's answer is turned from Markdown into
  WhatsApp's formatting (`*bold*`, `_italic_`, lists, links written out, tables
  as lines) and split under WhatsApp's 4096 characters, five messages at most.
  What the page shows as cards is said in words, with buttons where WhatsApp
  has them:
  - questions: one question of one choice is a list to tap; more are written
    out as `1a 2b`, and a reply of letters is read as the answers;
  - a palette choice: each palette its own message, a picture of a phone's
    screen in its colours and fonts above its swatches (drawn by the shots
    service from `whatsapp.PalettePage`, served at `/api/whatsapp/palettes/`
    under a token signed apart from a design's), its name and mood, and
    **Use these colours** under them; in words with its main colours, a
    button each, where no picture can be taken. Never a link to RAK's page;
  - a plan (spec): its title and steps, with a link to read it whole;
  - designs: each design its own message, a picture of its home screen as
    a phone shows it above its name and idea, and **Build with this** under
    them (Designs as pictures, below); in words, with the same button, where
    its picture cannot be taken;
  - a proposed change to a live app: **Make this change**.
- **Build it** is a reply button. Tapping it starts the build exactly as the
  web's Build it does (`POST /api/projects/{id}/build`, with its credits and
  plan checks), and RAK answers "Building has started 🚀" with a link to
  watch it. A refusal (credits out, the plan's limit) is said in words with
  the pricing link.
- **Commands**, in plain words, English, Hinglish or Hindi: **new app** (or
  "new app: a booking app for my salon"), **my apps** (a list to switch
  projects), **status**, **help**, **web**, **build it**, **stop** (no more
  updates on WhatsApp) and **start** (updates again). "naya app", "mere apps",
  "madad", "band karo", "नया ऐप", "मेरे ऐप", "मदद", "बंद", "बनाओ" and the like
  are read too. A message that only begins like a command ("stop the bookings
  at 6pm", "help me plan a bakery app") goes to the planner.
- **Another app.** A message that asks for an app or a website from its first
  words ("Build a web app for Chalo Parcel…", "I need a website for my gym"),
  sent to a chat on an app that knows what it is (past planning, or told
  something already) and not naming it, is held, and RAK asks: **Start a new
  app** or **Add it to this app**. The tap sends the message held there
  (`api/internal/whatsapp/newapp.go`, `whatsapp_numbers.held_text`); the
  current app's planner never gets to turn it into another app. A new app
  over the plan's limit says the limit, with the pricing link.
- **A moment's chat.** An update says "reply here", so telling one makes its
  app the chat's and says so ("Your messages here now go to *Tāla*"), but
  for someone who wrote about another app in the last 10 minutes, who is
  told to send **my apps** and pick it instead.
- **Updates.** RAK's notifier (`api/internal/notify`) gains WhatsApp as a
  channel for a build's moments: a step live, the app live with its address,
  a change live, a build that failed, a build waiting for credits, and the
  planner waiting for an answer. In WhatsApp's 24 hours after the person's
  last message an update is a message with a button that opens the app, and
  the planner waiting is sent itself, after a line ("Your designs for *Tāla*
  are ready 👀"): the designs as pictures with their Build buttons, the
  palettes with theirs, or the questions to answer (where the chat is on
  that app or moves there: letters typed in answer go to the chat's app; a
  person busy with another app is told in words, with the line to send
  *apps*). A button names its app, so a tap reaches it whatever the chat is
  on. After the 24 hours an update is a template (below), which is all Meta
  lets RAK send then. Someone chatting on WhatsApp about the project
  in the last 30 minutes hears there alone, not by push or email as well; one
  watching the project's page hears nothing anywhere, as before. **stop**
  silences WhatsApp's updates (the person can still chat). At most eight a
  number an hour, but the app live, a failure and credits are always told.
  "Credits low" is said in the chat, once a day, when an answer leaves the
  account with a credit or less.
- **There is no "build started" moment in RAK's notifier** (a build's moments
  are what the orchestrator writes as steps go live or fail). On WhatsApp the
  start is said in answer to the Build it tap, which is the moment it starts.

## Designs as pictures

A design is an HTML page (the designer's, `store.DesignCard`), and WhatsApp
shows no page: RAK sends a picture of it. The **shots** service (`shots/`, a
Go module of its own, `github.com/og-inframan/rak/shots`) takes it: `POST
/v1/shot` with `{"html", "width", "height", "scale", "quality"}` (390 by 844
CSS pixels at twice the density, quality 80, unless asked; HTML of 2 MiB at
most) answers a JPEG of the page's first screen, from one headless Chromium
(chromedp's headless-shell, with Noto's fonts for India's scripts and colour
emoji), each page in a browser context of its own, at most two at once (one
more is answered 429 with `Retry-After`), 20 seconds a picture: once its
styles and pictures load, its requests go quiet and its fonts are ready.
`GET /healthz` answers once Chromium runs. It runs on Knative, at zero
between pictures, with no address outside the cluster; the api reaches it at
`SHOTS_URL` (its connection).

**A design reaches nothing of RAK's.** Its HTML is an AI's, from a customer's
words. Its tab runs no script (and its page's own policy says so), and
Chromium is never let onto the network itself: every request it makes is
paused (DevTools' Fetch domain) and answered by the service's own fetcher,
which takes a page's styles, fonts and pictures alone (no script, frame,
fetch, beacon or prefetch), by GET, over http on 80 and https on 443, from
names it resolves itself (never through the cluster's search domains) to
public addresses alone, and dials the address it checked, so a name that
answers one address when checked and another when dialled reaches nothing.
Refused: loopback, private, link-local (the clouds' metadata servers among
them), shared (CGNAT), multicast, unspecified and reserved ranges, IPv4
inside IPv6, GKE's default range of Services (`34.118.224.0/20`), names of a
network's own (`.local`, `.internal`, `.svc`, `.cluster.local` and the like)
and any range `SHOTS_BLOCK_CIDRS` adds (a cluster's own pod and Service
ranges where they look public). A redirect is checked as the first request.
Chromium itself is started with a proxy that never answers and a resolver
that finds no name, so nothing of it that slipped past the pause would reach
anywhere. `shots/render_test.go` runs a real Chromium against a canary on
loopback, asked for by every way a page can ask, and holds it unreached.

**How the bot sends them.** Before a designs message is sent each design's
picture is taken (two at a time, a minute for them all) and kept in the api
(16 MiB of pictures, the oldest let go first). Each design is then a reply
buttons message whose header is the picture, by its link:
`https://rak.inframan.live/api/whatsapp/shots/<token>.jpg`, which WhatsApp
fetches. The token names the design (its project and its message) and when
the address ends (7 days), signed with HMAC-SHA256 under a key made from
RAK's session secret (`rak whatsapp shot v1`); any other address there is a
404, and a picture not kept (another replica, the api started again) is taken
again for the fetch. A design whose picture cannot be taken is sent in words
with its button; where none can be (no `SHOTS_URL`, the service down), the
designs are sent in words as one message, as before, with no link where their
pictures would have been. Then one line: "Tap *Build with this* under the one
you like, or tell me what to change."

## How a message is handled

1. Fast2SMS POSTs the webhook to `https://rak.inframan.live/api/whatsapp/webhook`
   (web's nginx passes it to the api, kept out of its access log). The request
   is checked for the webhook's secret (below), each message is kept in
   `whatsapp_inbox` under its WhatsApp message ID (a message sent twice is
   kept once), and RAK answers 200 at once.
2. A number sending more than 20 messages a minute or 120 an hour is held back:
   what is over is dropped, and the number told once a minute to slow down.
3. Workers (four an api process) claim the oldest waiting message of a number
   with none being worked on, under an advisory lock, so a number's messages
   are answered one at a time and in order whatever the number of replicas. A
   claim holds 25 minutes; a message whose worker died is tried once more, then
   failed. A message waiting six hours is dropped as stale. A message's text is
   forgotten once it is done; rows are pruned after seven days.
4. The message is marked read with RAK typing, and handled: a link code, a
   command, a tap, or words for the planner. While the planner thinks for more
   than 45 seconds, RAK says it is still working on it.

Logs never hold a message's text, a whole phone number (only its last four
digits) or the key. The key is the account's own (`FAST2SMS_API_KEY`), sent
in the `Authorization` header and nowhere else; the client prints as
`whatsapp.Client{…}` and its errors are scrubbed of it.

## What was read, and when (2026-11-28)

Fast2SMS (docs.fast2sms.com, read through its `llms.txt` index and each page's
Markdown, `https://docs.fast2sms.com/reference/<page>.md`):

- Authorization: the API key in the `Authorization` header.
- Send Session Message (`sendsessionmessage`), Send Message (`sendmessage`),
  Send WhatsApp Message (`sendwhatsappmessage`): `POST
  /dev/whatsapp/v26.0/{phone_number_id}/messages`, META Format (Advanced),
  whose body is Meta's Cloud API message (text, interactive button, list and
  cta_url, read receipts with a typing indicator). Session messages are for
  the 24 hours after the person's reply.
- Send Text Template, Send Template (with variable), Send Template CTA
  Button, Send Interactive Template: a `template` message of name, language
  and body parameters.
- Get WABA & Template Details (`get-waba-template-details`), Get Phone Numbers
  (`get-phone-numbers`, with filtering, single number): `GET
  /dev/dlt_manager/whatsapp?type=number|template`, the account's numbers
  (`waba_id`, `phone_number_id`, `number`, `connection_status`) and each
  number's templates (`template_name`, `status`, `language`, `category`).
- WhatsApp Webhook Overview (`whatsapp-webhook`), Create / List / Update
  WhatsApp Webhook (`create-whatsapp-webhook`, `list-whatsapp-webhooks`,
  `update-whatsapp-webhook`): formats Standard, CleverTap and **META DIRECT**
  (Meta's own payload), the dashboard's CREATE WEBHOOK form, and the API's
  `POST /dev/webhook/v2/whatsapp` with `headers`, "key-value pairs of custom
  headers to forward with the payload".
- Create Text Template, Create CTA Template, Get All Templates: `POST/GET
  /dev/whatsapp/v26.0/{waba_id}/message_templates`.
- Get Media URL from Media ID, Fetch Reports Manually, WhatsApp Logs, Error
  Code List: read for what they say of media, delivery reports and errors.

Meta (developers.facebook.com/docs/whatsapp/cloud-api/messages, read the same
day): text messages, interactive reply-button messages and interactive list
messages, for the limits of each (a text 4096 characters; up to 3 buttons,
a title 20, an ID 256, a body 1024, a footer 60; a list's button 20, up to 10
rows, a row's title 24, its description 72, its ID 200). Error 131047 is a
message sent outside the 24 hours.

## Unconfirmed

Each is marked `UNCONFIRMED` in the code where it is relied on.

- **What Fast2SMS answers when it refuses a message.** The docs show no error
  for the send endpoints. RAK reads Meta's shape (`{"error": {"message",
  "code"}}`), Fast2SMS's own (`{"return": false, "status_code", "message"}`)
  and any other body.
- **That Fast2SMS passes Meta's error code on**, 131047 above all: RAK sends a
  template in place of a message refused outside the window only when it sees
  that code. It also keeps the window itself (23 hours 50 minutes from the
  person's last message), so it rarely meets the refusal.
- **That Fast2SMS passes Meta's limits on unchanged**, rather than its own.
- **How a webhook is proven Fast2SMS's.** The docs give no signature. RAK
  takes a secret it is given in a header, `X-RAK-Webhook-Secret`, which the
  webhook API's `headers` can set, or in the URL's last part
  (`/api/whatsapp/webhook/<secret>`). Whether the dashboard's form offers
  custom headers is unconfirmed: the docs' table of its fields does not list
  them, so the steps below set the webhook through the API.
- **Whether Fast2SMS sends a webhook again** when it is not answered 200 (its
  Standard payload counts `post_attempt`). RAK answers 200 at once and keeps a
  message once by its ID either way.
- **What `payload_type` (SIMPLIFIED or RAW) does to a META DIRECT webhook.** The
  steps below send `RAW`.
- **Whether Fast2SMS checks a webhook URL with Meta's `hub.challenge`.** RAK
  answers it where it is asked with the secret.
- **Rate limits.** Fast2SMS documents none for WhatsApp; RAK sends one message
  at a time a number and four numbers at once an api process.
- **A picture in a message's header.** Meta's interactive reply-buttons
  message takes an image header by its link (`"header": {"type": "image",
  "image": {"link": …}}`), which WhatsApp fetches from RAK; unconfirmed that
  Fast2SMS passes it on as it does the rest of Meta's body, and how long
  WhatsApp's fetcher waits for RAK's answer (the picture is taken before the
  message is sent, so it is answered from the api's cache).
- **Media.** A photo, a voice note or a document is answered that RAK reads words
  and taps for now. Fast2SMS can host incoming media (META DIRECT's
  `media_url`), which a later change could use.

## Setting it up in Fast2SMS

You need: the Fast2SMS account RAK Kit sends codes with (its key is already
the infrastructure secret `THELAWALA_FAST2SMS_API_KEY`), with its WhatsApp
number connected (step 2 shows it `CONNECTED`), and a shell with the key in
`FAST2SMS_API_KEY`.

1. **Make the webhook's secret and keep it on Prod.**

   ```sh
   openssl rand -hex 32
   ```

   Keep the value as the infrastructure secret `rak-whatsapp-webhook-secret`
   on Prod (Inframan console → Prod → Settings → Secrets), then uncomment
   `RAK_WHATSAPP_WEBHOOK_SECRET: rak-whatsapp-webhook-secret` under the api's
   `secrets:` in `inframan.yaml` and release. (A release naming a secret Prod
   does not hold fails, which is why it ships commented.) Until it is set the
   bot is off and says so in the api's log.

2. **Find the number's phone number ID** (and the WABA ID, for the templates):

   ```sh
   curl -sS "https://www.fast2sms.com/dev/dlt_manager/whatsapp?type=number" \
     -H "Authorization: $FAST2SMS_API_KEY"
   ```

   The api finds it itself when the account has one connected number. Where
   it has several, set `RAK_WHATSAPP_PHONE_NUMBER_ID` (or `RAK_WHATSAPP_NUMBER`,
   with its country code) under the api's `env:`.

3. **Create the webhook, META DIRECT, with the secret in a header.** With the
   secret in `SECRET` and the phone number ID in `PHONE_NUMBER_ID`:

   ```sh
   curl -sS -X POST "https://www.fast2sms.com/dev/webhook/v2/whatsapp" \
     -H "Authorization: $FAST2SMS_API_KEY" -H "Content-Type: application/json" \
     --data-binary @- <<EOF
   {"name": "RAK", "template": "meta_direct", "event": "all",
    "identity_id": "$PHONE_NUMBER_ID", "method": "POST",
    "url": "https://rak.inframan.live/api/whatsapp/webhook",
    "content_type": "application/json", "payload_transform": "standard",
    "status": "active", "payload_type": "RAW",
    "headers": {"X-RAK-Webhook-Secret": "$SECRET"}}
   EOF
   ```

   Or, in the dashboard's webhooks (**CREATE WEBHOOK**; where it sits in the
   dashboard's menus was not read): Webhook
   Name `RAK`, Select Service **WhatsApp**, Select Format **META DIRECT**,
   Phone Number Id the number's, URL
   `https://rak.inframan.live/api/whatsapp/webhook/<the secret>` (the secret
   as the URL's last part, where no header can be set), Webhook Status on.
   Then check it with `GET /dev/webhook/v2/whatsapp` (List WhatsApp Webhooks).

4. **Submit the update templates.** Each is UTILITY, in English, and must be
   approved by Meta before RAK can send it outside the 24 hours. Their words
   are in `api/internal/whatsapp/moments.go` (`Templates`); this prints a
   ready curl command for each, reading `$FAST2SMS_API_KEY` and `$WABA_ID` from
   your shell:

   ```sh
   cd api && GOWORK=off go run ./cmd/whatsapp-templates
   ```

   Or create them in the dashboard's WhatsApp templates (category Utility,
   language English, body as below, a sample for each variable):

   | Name | Body | Samples |
   | --- | --- | --- |
   | `rak_step_live` | Step {{1}} of your app {{2}} is live ✨ Have a look: {{3}}<br><br>Reply here to keep building it with RAK. | `2 of 4`, `Rosie's Bakery`, `https://web-rosies-bakery.prod-f498af8b.alpha.inframan.live` |
   | `rak_app_live` | Your app {{1}} is live 🎉 Open it here: {{2}}<br><br>Try it on your phone and share it. Reply here to keep building it with RAK. | `Rosie's Bakery`, `https://web-rosies-bakery.prod-f498af8b.alpha.inframan.live` |
   | `rak_change_live` | Your change to {{1}} is live ✅ Have a look: {{2}}<br><br>Reply here to keep building it with RAK. | `Rosie's Bakery`, `https://web-rosies-bakery.prod-f498af8b.alpha.inframan.live` |
   | `rak_build_failed` | Your app {{1}} did not go live this time. {{2}}<br><br>Reply here, and RAK's planner will help you try again. | `Rosie's Bakery`, `The builder could not finish step 2.` |
   | `rak_credits_waiting` | Your app {{1}} is waiting for credits to go on building. See your options: {{2}}<br><br>Reply here to keep building it with RAK. | `Rosie's Bakery`, `https://rak.inframan.live/pricing` |
   | `rak_planner_waiting` | RAK's planner needs your answer to go on with {{1}}. See it here: {{2}}<br><br>Or reply here to carry on on WhatsApp. | `Rosie's Bakery`, `https://rak.inframan.live/projects/0b6f3c3e-8f5a-4d7e-9c1b-2f4e6a8b0c1d` |

   (`<br><br>` is a blank line: two new lines.) As the api starts it reads the
   account's templates and logs any not approved yet; until one is, that update
   is not sent outside the 24 hours (it is still pushed or emailed). A template
   changed later is submitted again under a new name. Templates in another
   language: submit them in it and set `RAK_WHATSAPP_TEMPLATE_LANGUAGE`.

5. **Try it.** Send "hi" to the number from a phone. RAK answers with what it
   does; "a website for my bakery" starts an app.

## Settings

| Variable | What |
| --- | --- |
| `FAST2SMS_API_KEY` | The account's key (secret `THELAWALA_FAST2SMS_API_KEY`, the kit's too). |
| `RAK_WHATSAPP_WEBHOOK_SECRET` | The webhook's secret, 32 characters or more of letters, digits, `-` and `_` (secret `rak-whatsapp-webhook-secret`). The bot is off without it. |
| `RAK_WHATSAPP_PHONE_NUMBER_ID` | Optional: the number's phone number ID, where the account has several. |
| `RAK_WHATSAPP_NUMBER` | Optional: the number, with its country code, to choose it, or for chat links where the account's numbers cannot be read. |
| `RAK_WHATSAPP_TEMPLATE_LANGUAGE` | Optional: the templates' language, `en` unless set. |
| `SHOTS_URL` | The shots service's address (its connection, `service/rak/shots`), which draws the designs as pictures; unset or wrong, designs are sent in words. Their addresses are signed with `RAK_SESSION_SECRET`. |

A setting that is wrong turns the bot off and says why in the api's log; it
never stops RAK.

## The data

Migration `0019_whatsapp.sql` (0018 is another track's, `0018_gallery_featured.sql`;
the number may change again at merge):

- `whatsapp_numbers`: a number (digits with its country code), the account it
  is, its current project, whether its updates are stopped, its last message
  (the 24 hours), when it was last told of its credits, when it was linked.
- `whatsapp_link_codes`: Connect WhatsApp's codes, by hash, one an account.
- `whatsapp_signins`: sign-in links' tokens, by hash, with where they open.
- `whatsapp_inbox`: messages received, by WhatsApp's ID.
- `whatsapp_sent`: messages sent, by WhatsApp's ID, with their delivery
  status.
- `notify_moments` gains `whatsapp_sent` and `whatsapp_note`: what came of
  each moment on WhatsApp.

## Later

- Photos and voice notes (Fast2SMS's hosted `media_url`).
- Templates in Hindi.
- Telling a person on WhatsApp that a build has started from the web.
