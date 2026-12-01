# rak-engine prototype on PocketBase

The week-1 test of [the backend as a template](../../docs/plans/rak-engine.md):
one generic engine that runs an app's whole backend from its `app.yaml`.

- `compile.py`: an app.yaml into `pb_hooks/spec.json`.
- `pb_hooks/engine/lib.js` is the engine, and knows no app. At boot it makes
  the collections, their PocketBase rules (from `access`) and their seeds. It
  then serves checkout, flows, actions, views, reports, exports and timers.
- `pb_hooks/engine.pb.js`: what PocketBase is told: request hooks and routes.
- `test_sidhpura.py`: Sidhpura's key flows, 87 checks, each against what its
  Go backend does.

## Run it

PocketBase v0.40.6 with JS hooks, built from the Go module proxy:

```sh
GOBIN=$PWD/bin GOWORK=off go install github.com/pocketbase/pocketbase/examples/base@v0.40.6
PB=$PWD/bin/base ./run.sh ../../docs/plans/rak-engine/sidhpura.app.yaml 8091 &
python3 test_sidhpura.py http://127.0.0.1:8091
```

`run.sh` starts from an empty database each time, with a superuser
`admin@test.in` and `ADMIN_STAFF=owner@test.in`.

## Routes

PocketBase's own CRUD is at `/api/collections/{name}/records`, under the
rules made from `access`. The engine adds:

| | |
|---|---|
| `GET /api/engine/me` | roles, scope, profile |
| `POST /api/engine/{collection}/checkout` | the collection's `checkout` |
| `POST /api/engine/{collection}/{id}/flows/{flow}/{transition}` | a transition; an order also by its `order_code` |
| `POST /api/engine/{collection}/{id}/actions/{action}` | an action |
| `GET /api/engine/views/{name}`, `/reports/{name}`, `/exports/{name}` | views, reports (`?shop=`), exports (`?from=&to=`) |
| `POST /api/engine/_timers` | a superuser runs the timers, `{"advance_minutes": 31}` to run them as at a later time |

Expressions are a CEL subset run as JavaScript (`translate` in `lib.js`). The
Go engine will use cel-go.
