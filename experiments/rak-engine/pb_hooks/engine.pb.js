// rak-engine prototype: what PocketBase is told. Every handler requires the
// generic engine (engine/lib.js); nothing here knows an app.

onBootstrap((e) => {
  e.next()
  require(`${__hooks}/engine/lib.js`).bootstrap(e.app)
})

onRecordCreateRequest((e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  const name = e.collection.name
  if (!lib.S().collections[name]) return e.next()
  const m = lib.me(e.app, e.auth)
  lib.prepare(e.app, name, e.record, true, m, null, e.requestInfo().body || {})
  lib.flagAfter(e.app, name, e.record, "before")
  e.next()
  lib.flagAfter(e.app, name, e.record, "create")
})

onRecordUpdateRequest((e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  const name = e.collection.name
  if (!lib.S().collections[name]) return e.next()
  const m = lib.me(e.app, e.auth)
  const original = e.record.original()
  lib.keepAllowedFields(name, e.record, original, m)
  lib.prepare(e.app, name, e.record, false, m, original)
  e.next()
  lib.flagAfter(e.app, name, e.record, "update")
})

onRecordDeleteRequest((e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  const name = e.collection.name
  if (!lib.S().collections[name]) return e.next()
  e.next()
  lib.flagAfter(e.app, name, e.record, "delete")
})

routerAdd("GET", "/api/engine/me", (e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  const m = lib.me(e.app, e.auth)
  return e.json(200, { roles: m.roles, scope: m.scope, profile: m.profile })
})

routerAdd("POST", "/api/engine/{collection}/checkout", (e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  return e.json(201, lib.checkout(e.app, e.request.pathValue("collection"), e.auth, e.requestInfo().body))
})

routerAdd("POST", "/api/engine/{collection}/{id}/flows/{flow}/{transition}", (e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  const p = (k) => e.request.pathValue(k)
  return e.json(200, lib.runTransition(e.app, p("collection"), p("id"), p("flow"), p("transition"), e.auth, e.requestInfo().body))
})

routerAdd("POST", "/api/engine/{collection}/{id}/actions/{action}", (e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  const p = (k) => e.request.pathValue(k)
  return e.json(200, lib.runAction(e.app, p("collection"), p("id"), p("action"), e.auth, e.requestInfo().body))
})

routerAdd("GET", "/api/engine/views/{name}", (e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  return e.json(200, lib.view(e.app, e.request.pathValue("name"), e.auth))
})

routerAdd("GET", "/api/engine/reports/{name}", (e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  return e.json(200, lib.report(e.app, e.request.pathValue("name"), e.auth, lib.queryInput(e)))
})

routerAdd("GET", "/api/engine/exports/{name}", (e) => {
  const lib = require(`${__hooks}/engine/lib.js`)
  const x = lib.exportCSV(e.app, e.request.pathValue("name"), e.auth, lib.queryInput(e))
  e.response.header().set("Content-Type", "text/csv; charset=utf-8")
  e.response.header().set("Content-Disposition", `attachment; filename="${x.file}"`)
  return e.string(200, x.body)
})

// Timers run every minute. A superuser may run them as at a later time, for
// tests: POST /api/engine/_timers {"advance_minutes": 31}.
routerAdd("POST", "/api/engine/_timers", (e) => {
  if (!e.hasSuperuserAuth()) throw new ForbiddenError("Only a superuser may run the timers.")
  const lib = require(`${__hooks}/engine/lib.js`)
  const adv = Number((e.requestInfo().body || {}).advance_minutes || 0)
  return e.json(200, { done: lib.runTimers(e.app, new Date(Date.now() + adv * 60000)) })
})

cronAdd("engine-timers", "* * * * *", () => {
  require(`${__hooks}/engine/lib.js`).runTimers($app, new Date())
})
