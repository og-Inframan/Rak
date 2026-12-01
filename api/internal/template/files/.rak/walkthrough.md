# The app's walkthrough

RAK keeps this file: never edit it. Read it before each task's pull request.

`.rak/walkthrough.json` and `.rak/walkthrough/<screen-id>.png` are the app's
walkthrough: every screen of every app, how to reach it and what it does,
with a picture of it at a phone's size. The owner opens it whenever they like
(their project's Walkthrough), and when a task goes live RAK shows them the
way to what changed, screen by screen, from the walkthrough at the merge.

## Keep it true, in each task's pull request

- Shoot again every screen the task added or changed, add a screen for each
  new one, and take out each screen the app no longer has, with its PNG.
  Leave every other screen and PNG as it is: never shoot the whole app in one
  task (a PNG shot again is a new picture for RAK to read).
- No `.rak/walkthrough.json` yet (every app made before it)? Make it in this
  task: the screens the task touches, the app's home screen and the admin's
  home. It grows with each task.
- Change nothing else for it: it is no code, and no test reads it.

## The file

```json
{
  "sections": [
    {"id": "app", "title": "Customer app", "start": "/"},
    {"id": "partner", "title": "Partner app", "app": "partner", "start": "/?app=partner"},
    {"id": "admin", "title": "Admin", "start": "/admin"}
  ],
  "screens": [
    {"id": "admin-home", "section": "admin", "title": "Admin",
     "say": "Your admin: a tile for each list.", "how": ["Open /admin"],
     "shot": ".rak/walkthrough/admin-home.png", "url_path": "/admin", "role": "owner"},
    {"id": "partners", "section": "admin", "title": "Partner accounts",
     "say": "Every partner who signed up. Approve the pending ones here.",
     "how": ["Open /admin", "Tap Partner accounts"],
     "shot": ".rak/walkthrough/partners.png", "url_path": "/admin/c/partner_accounts", "role": "owner"}
  ]
}
```

- A section is a part a person opens on its own: the main app, each of the
  project's other apps (`"app": "<name>"`; in your run `?app=<name>` opens
  it), and the admin. 12 at most.
- A screen's `id` is lower-case letters, digits, hyphens and underscores (48
  at most, a letter or a digit first) and its `shot` is
  `.rak/walkthrough/<id>.png`. `how` is the way to it from its
  section's start, a short line a step (8 at most), each step a screen of the
  walkthrough where it can be; `say` is what it does, in a sentence or two;
  `url_path` its path, `""` for a tab or a dialog with none; `role` who sees
  it (customer, partner, owner…). 80 screens at most, each PNG under 1 MB.
- `title`, `say` and `how` are in the app's language, as SPEC.md writes it:
  Hinglish for a Hinglish app.
- The admin: with backend/app.yaml it is the engine's, at /admin, its home a
  tile a list; a list is /admin/c/<collection>, a report /admin/r/<report>,
  an export /admin/x/<export>. There is no /admin/<page>: say /admin and the
  tile to press.

## Shooting a screen

On test data in your run, never a real customer's. With backend/app.yaml,
`sh .rak/engine.sh start --frontend`: the engine serves the app and /admin
from one address, so a test sign-in reaches both. With a Go backend or none,
build the frontend and serve it (`sh .rak/tc.sh sh -c 'cd frontend && npm run
build && npx vite preview --port 4173'`), and shoot what needs no sign-in.
Then, a screen at a time:

```sh
U=$(sh .rak/engine.sh url)
inframan-browser screenshot -header "$(sh .rak/engine.sh header owner)" \
  -highlight 'a[href="/admin/c/partner_accounts"]' \
  -o .rak/walkthrough/admin-home.png "$U/admin"
```

- `-o FILE` writes the PNG where it belongs: `.rak/walkthrough/<id>.png`.
- `-highlight CSS` boxes what the person presses to go on from that screen
  (on the last screen, what the task changed); give exactly that, once a
  screen. It prints `Boxed N elements matching …`: N is 1, or you boxed more
  than the one thing.
- `-header "Name: value"` is sent on every request: `sh .rak/engine.sh header
  <person>` signs a test person in (customer, customer2, delivery,
  shopkeeper, or owner, the admin's). `-cookie name=value` does it with a
  session instead: `-cookie "$(sh .rak/engine.sh cookie <person>)"`. The
  header goes to every address the page calls, so keep the page on the
  engine's own address.
- `-click CSS`, in order, taps through to a screen with no address of its own
  (a tab, a dialog) before the shot; each is repeatable, 20 at most.
- It stops with 1, naming the selector, where a `-click` or `-highlight`
  target is missing, hidden or covered, and with 2 where a selector does not
  parse: fix the selector or the taps, never drop the box.
- An older inframan-browser stops with 2 naming an unknown flag: shoot
  without `-header`, `-cookie`, `-click` and `-highlight` (and without `-o`
  if it names that one, then `cp "$(ls -t /tmp/inframan-browser/*.png | head
  -n 1)" .rak/walkthrough/<id>.png`), and say so in the pull request.

## Telling RAK

With the pull request, tell rak_next_task where the owner finds what changed
and the way there:

```json
{"published": {"task_id": "t3", "pr": 12, "summary": "Partners are approved before they sell",
  "where": "/admin → Partner accounts → Pending",
  "screens": ["admin-home", "partners", "partners-pending"]}}
```

`where` is a line (300 characters at most), as the owner would follow it;
`screens` are the walkthrough's ids on the way, in order (6 at most), the first
its section's start, the last the screen of the change.
