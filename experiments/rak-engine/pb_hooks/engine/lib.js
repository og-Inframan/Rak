// rak-engine, week-1 prototype on PocketBase: the generic engine.
//
// Nothing in this file knows an app. Everything comes from spec.json, the
// app.yaml as JSON (compile.py): collections and their PocketBase rules are
// made from it at boot, and its flows, checkout, actions, views, reports,
// exports and timers are served by the routes in ../engine.pb.js.
//
// PocketBase runs every hook in a runtime of its own, so this module is
// required inside each handler and keeps nothing between requests but caches.

const TZ_MINUTES = { "Asia/Kolkata": 330, "UTC": 0 }

let _spec = null
function S() {
  if (!_spec) _spec = JSON.parse(toString($os.readFile(__hooks + "/spec.json")))
  return _spec
}
function C(name) {
  const c = S().collections[name]
  if (!c) throw new NotFoundError("There is no " + name + ".")
  return c
}

// ── small helpers ────────────────────────────────────────────────────────────

function list(v) { return v == null ? [] : (Array.isArray(v) ? v : [v]) }
function pad(n) { return (n < 10 ? "0" : "") + n }
function runes(s) { return Array.from(String(s || "")).length }
function isEmpty(v) { return v == null || v === "" || (Array.isArray(v) && v.length === 0) }
function conflict(msg) { return new ApiError(409, msg) }

function normPhone(s) {
  let d = String(s || "").trim().replace(/[ \-().]/g, "")
  if (d.startsWith("+91")) d = d.slice(3)
  else if (d.length === 12 && d.startsWith("91")) d = d.slice(2)
  else if (d.length === 11 && d.startsWith("0")) d = d.slice(1)
  return /^[6-9]\d{9}$/.test(d) ? "+91" + d : null
}

function slugify(s) {
  return String(s || "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "") || "item"
}

function parseDuration(s) {
  const m = /^(\d+)(m|h|d)$/.exec(String(s))
  if (!m) throw new Error("bad duration " + s)
  return Number(m[1]) * { m: 60000, h: 3600000, d: 86400000 }[m[2]]
}

function toDate(s) {
  if (!s) return null
  const d = new Date(String(s).replace(" ", "T"))
  return isNaN(d.getTime()) ? null : d
}

function pbDate(d) { return new Date(d).toISOString().replace("T", " ") }

// clock is `now` in expressions: the moment, and in the app's time zone the
// time of day (HH:MM), the day's start and the month's start.
function clock(at) {
  const off = (TZ_MINUTES[S().timezone] || 0) * 60000
  const local = new Date(at.getTime() + off)
  const y = local.getUTCFullYear(), mo = local.getUTCMonth(), d = local.getUTCDate()
  return {
    at: at,
    time: pad(local.getUTCHours()) + ":" + pad(local.getUTCMinutes()),
    day: new Date(Date.UTC(y, mo, d) - off),
    month: new Date(Date.UTC(y, mo, 1) - off),
    valueOf: function () { return at.getTime() },
  }
}

function localParts(d) {
  const off = (TZ_MINUTES[S().timezone] || 0) * 60000
  const l = new Date(d.getTime() + off)
  return {
    date: l.getUTCFullYear() + "-" + pad(l.getUTCMonth() + 1) + "-" + pad(l.getUTCDate()),
    time: pad(l.getUTCHours()) + ":" + pad(l.getUTCMinutes()),
  }
}

function dayStart(ymd) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(String(ymd || ""))
  if (!m) return null
  const off = (TZ_MINUTES[S().timezone] || 0) * 60000
  return new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])) - off)
}

// ── expressions (a CEL subset, run as JavaScript) ────────────────────────────

const FUNCS = {
  __in: function (x, xs) { return list(xs).some(function (y) { return y == x }) },
  __sum: function (xs, a, b) {
    let t = 0
    for (const it of list(xs)) {
      if (b && !b(it)) continue
      t += Number(a(it)) || 0
    }
    return Math.round(t * 100) / 100
  },
  __count: function (xs, p) {
    let n = 0
    for (const it of list(xs)) if (!p || p(it)) n++
    return n
  },
  max: function () { return Math.max.apply(null, arguments) },
  min: function () { return Math.min.apply(null, arguments) },
  join: function (xs, sep) { return list(xs).filter(function (x) { return !isEmpty(x) && String(x) !== "" }).map(String).join(sep) },
  keyword_match: function (text, table, fallback) {
    const padded = " " + String(text || "").toLowerCase().split(/[^a-z0-9]+/).filter(Boolean).join(" ") + " "
    for (const key of Object.keys(table || {})) {
      for (const w of table[key]) if (padded.indexOf(" " + w + " ") >= 0) return key
    }
    return fallback
  },
  date: function (d) { return d ? localParts(d).date : "" },
  time: function (d) { return d ? localParts(d).time : "" },
}

// splitArgs splits a call's arguments at its top-level commas.
function splitArgs(s) {
  const out = []
  let depth = 0, quote = null, cur = ""
  for (let i = 0; i < s.length; i++) {
    const ch = s[i]
    if (quote) { cur += ch; if (ch === quote && s[i - 1] !== "\\") quote = null; continue }
    if (ch === "'" || ch === '"') { quote = ch; cur += ch; continue }
    if (ch === "(" || ch === "[" || ch === "{") depth++
    if (ch === ")" || ch === "]" || ch === "}") depth--
    if (ch === "," && depth === 0) { out.push(cur.trim()); cur = ""; continue }
    cur += ch
  }
  if (cur.trim() !== "") out.push(cur.trim())
  return out
}

// closing is the index of the parenthesis that closes the one at open.
function closing(s, open) {
  let depth = 0, quote = null
  for (let i = open; i < s.length; i++) {
    const ch = s[i]
    if (quote) { if (ch === quote && s[i - 1] !== "\\") quote = null; continue }
    if (ch === "'" || ch === '"') { quote = ch; continue }
    if (ch === "(") depth++
    if (ch === ")") { depth--; if (depth === 0) return i }
  }
  throw new Error("unbalanced: " + s)
}

function itemFn(e) { return "function(__it){ with (__it) { return (" + translate(e) + "); } }" }

// translate turns a CEL expression into JavaScript: sum(), count() and
// .map() take their later arguments per item; `x in [..]` is __in; .size() is
// .length.
function translate(expr) {
  let s = String(expr)
  let out = ""
  const re = /\b(sum|count)\(|\.map\(/g
  let last = 0, m
  while ((m = re.exec(s))) {
    const open = m.index + m[0].length - 1
    const close = closing(s, open)
    const args = splitArgs(s.slice(open + 1, close))
    out += s.slice(last, m.index)
    if (m[0] === ".map(") {
      out += ".map(function(" + args[0] + "){ return (" + translate(args[1]) + "); })"
    } else {
      out += "__" + m[1] + "(" + translate(args[0]) + (args.length > 1 ? ", " + args.slice(1).map(itemFn).join(", ") : "") + ")"
    }
    last = close + 1
    re.lastIndex = close + 1
  }
  out += s.slice(last)
  return out
    .replace(/([A-Za-z_][\w.]*)\s+in\s+(\[[^\]]*\])/g, "__in($1, $2)")
    .replace(/\.size\(\)/g, ".length")
}

const compiled = {}
function evaluate(expr, scope) {
  if (typeof expr !== "string") return expr
  let f = compiled[expr]
  if (!f) {
    f = compiled[expr] = new Function("__s", "__f", "__l",
      "with (__f) { with (__l) { with (__s) { return (" + translate(expr) + "); } } }")
  }
  return f(scope, FUNCS, { lookups: S().lookups || {} })
}

// valueOf is a `set`, `default` or `initial` value: a literal, or an
// expression where it starts with "=".
function valueOf(v, scope) {
  return typeof v === "string" && v[0] === "=" ? evaluate(v.slice(1), scope) : v
}

function template(msg, scope) {
  return String(msg).replace(/\{([^{}]+)\}/g, function (_, e) {
    const v = evaluate(e, scope)
    return v == null ? "" : String(v)
  })
}

function within(base, extra) {
  const o = Object.create(base)
  for (const k of Object.keys(extra)) Object.defineProperty(o, k, { value: extra[k], enumerable: true })
  return o
}

// ── records as expression scopes ─────────────────────────────────────────────

function refsTo(target) {
  const out = []
  const cs = S().collections
  for (const name of Object.keys(cs)) {
    for (const f of Object.keys(cs[name].fields || {})) {
      const d = cs[name].fields[f]
      if (d.type === "ref" && d.to === target) out.push({ coll: name, field: f })
    }
  }
  return out
}

function flowFields(c) { return Object.keys(c.flows || {}) }
function totalFields(c) { return c.checkout ? Object.keys(c.checkout.totals || {}) : [] }

// scopeOf is a record as an expression sees it: its fields by name, a ref as
// its id that also reads the other record's fields (shop == me.scope.shop and
// shop.open_now both work), its computed values, and the records that refer
// to it by their collection's name (order_items).
function scopeOf(app, collName, rec, depth, at) {
  const c = C(collName)
  const o = { id: rec.id }
  const fields = c.fields || {}
  for (const f of Object.keys(fields)) {
    const d = fields[f]
    if (d.type === "ref") {
      const id = rec.getString(f)
      Object.defineProperty(o, f, { enumerable: true, get: function () { return refValue(app, d.to, id, depth, at) } })
    } else if (d.type === "timestamp") {
      o[f] = toDate(rec.getString(f))
    } else if (d.optional && (d.type === "int" || d.type === "money") && rec.get(f) === 0) {
      o[f] = null // PocketBase has no empty number: an optional one left out reads 0
    } else {
      o[f] = rec.get(f)
    }
  }
  for (const f of flowFields(c).concat(totalFields(c))) o[f] = rec.get(f)
  if (c.timestamps) {
    o.created_at = toDate(rec.getString("created_at"))
    o.updated_at = toDate(rec.getString("updated_at"))
  }
  if (c.profile_of) o.user = rec.getString("user")
  const now = clock(at || new Date())
  for (const f of Object.keys(c.computed || {})) {
    const expr = c.computed[f]
    Object.defineProperty(o, f, { enumerable: true, get: function () { return evaluate(expr, within(o, { now: now })) } })
  }
  if (depth > 0) {
    for (const r of refsTo(collName)) {
      if (r.coll in o) continue
      Object.defineProperty(o, r.coll, {
        get: function () {
          return app.findRecordsByFilter(r.coll, r.field + " = {:id}", "id", 0, 0, { id: rec.id })
            .map(function (x) { return scopeOf(app, r.coll, x, depth - 1, at) })
        },
      })
    }
  }
  return o
}

function refValue(app, to, id, depth, at) {
  if (!id) return null
  const t0 = C(to)
  let key = id
  if (t0.key && typeof t0.key === "string") { // a keyed collection's ref reads as its key (category == 'beverages')
    try { key = app.findRecordById(to, id).getString(t0.key) } catch (_) {}
  }
  const s = new String(key) // == compares by the id, or the key
  if (depth <= 0) return s
  let loaded
  const load = function () {
    if (loaded === undefined) {
      try { loaded = scopeOf(app, to, app.findRecordById(to, id), depth - 1, at) } catch (_) { loaded = null }
    }
    return loaded
  }
  const t = C(to)
  const names = Object.keys(t.fields || {}).concat(Object.keys(t.computed || {}), flowFields(t), totalFields(t))
  if (t.timestamps) names.push("created_at", "updated_at")
  for (const f of names) {
    Object.defineProperty(s, f, { get: function () { const r = load(); return r ? r[f] : undefined } })
  }
  return s
}

// plain is a record for an answer: its fields, computed values, and what
// `expand` names (refs and the records that refer to it).
function plain(app, collName, rec, expand) {
  const c = C(collName)
  const out = rec.publicExport()
  delete out.collectionId
  delete out.collectionName
  const sc = scopeOf(app, collName, rec, 1)
  for (const f of Object.keys(c.computed || {})) out[f] = sc[f]
  for (const x of list(expand)) {
    const d = (c.fields || {})[x]
    if (d && d.type === "ref") {
      const id = rec.getString(x)
      if (id) { try { out[x] = plain(app, d.to, app.findRecordById(d.to, id)) } catch (_) {} }
    } else {
      const r = refsTo(collName).find(function (q) { return q.coll === x })
      if (r) out[x] = app.findRecordsByFilter(x, r.field + " = {:id}", "created_at", 0, 0, { id: rec.id }).map(function (y) { return plain(app, x, y) })
    }
  }
  return out
}

// ── who is asking ────────────────────────────────────────────────────────────

function staff() {
  return String($os.getenv("ADMIN_STAFF") || "").split(",").map(function (x) { return x.trim().toLowerCase() }).filter(Boolean)
    .map(function (x) { return x.indexOf("@") >= 0 ? x : (normPhone(x) || x) })
}

// me is the person asking: their roles, a role's scope (me.scope.shop) and
// their profile (me.profile, made at first sign-in).
function me(app, auth) {
  const m = { id: "", email: "", phone: "", roles: [], scope: {}, profile: null, signed_in: false }
  if (!auth) { m.roles.push("anyone"); return m }
  m.signed_in = true
  m.id = auth.id
  m.email = String(auth.getString("email") || "").toLowerCase()
  m.phone = normPhone(auth.getString("phone")) || ""
  const roles = S().roles || {}
  for (const role of Object.keys(roles)) {
    const def = roles[role]
    if (def.from === "staff") {
      const st = staff()
      if ((m.email && st.indexOf(m.email) >= 0) || (m.phone && st.indexOf(m.phone) >= 0)) m.roles.push(role)
    } else if (def.from === "signed_in") {
      m.roles.push(role)
      if (def.profile) m.profile = ensureProfile(app, def.profile, auth)
    } else {
      const conds = [], params = {}
      for (const f of list(def.match)) {
        const v = f === "phone" ? m.phone : m[f]
        if (v) { conds.push(f + " = {:" + f + "}"); params[f] = v }
      }
      if (!conds.length) continue
      const found = app.findRecordsByFilter(def.from, conds.join(" || "), "id", 1, 0, params)
      if (found.length) {
        m.roles.push(role)
        for (const k of Object.keys(def.scope || {})) m.scope[k] = found[0].getString(def.scope[k])
      }
    }
  }
  m.roles.push("anyone")
  return m
}

function ensureProfile(app, collName, auth) {
  const got = app.findRecordsByFilter(collName, "user = {:u}", "id", 1, 0, { u: auth.id })
  if (got.length) return got[0].id
  const rec = new Record(app.findCollectionByNameOrId(collName))
  rec.set("user", auth.id)
  const fields = C(collName).fields || {}
  if ("name" in fields) rec.set("name", auth.getString("name") || "")
  if ("email" in fields) rec.set("email", auth.getString("email") || "")
  if ("phone" in fields) rec.set("phone", normPhone(auth.getString("phone")) || "")
  for (const f of Object.keys(fields)) {
    if (fields[f].default != null && isEmpty(rec.get(f))) rec.set(f, valueOf(fields[f].default, {}))
  }
  app.save(rec)
  return rec.id
}

function meScope(m) { return { roles: m.roles, scope: m.scope, profile: m.profile, email: m.email, phone: m.phone } }

// ── access ───────────────────────────────────────────────────────────────────

// entries is an access value as {role: {where, fields, ...}}: a role's
// entry is {} where it may see or do all of it.
function entries(v) {
  const out = {}
  if (v == null || v === "nobody") return out
  if (typeof v === "string") { out[v] = {}; return out }
  if (Array.isArray(v)) { for (const r of v) out[r] = {}; return out }
  if (v.via) return { __via: v.via }
  for (const key of Object.keys(v)) {
    for (const role of key.split(",").map(function (x) { return x.trim() })) {
      const e = v[key]
      out[role] = e === "all" || e == null ? {} : e
    }
  }
  return out
}

function opAccess(c, op) {
  const a = c.access || {}
  if (a.via) return op === "list" || op === "view" ? { __via: a.via } : {} // read with its parent, written by the engine
  return entries(op === "view" ? a.get : a[op])
}

// canSee says whether m may see rec, by the collection's `get` access; as
// only the role named, where one is.
function canSee(app, collName, rec, m, only) {
  const c = C(collName)
  const es = opAccess(c, "view")
  if (es.__via) {
    const parentRef = Object.keys(c.fields).find(function (f) { return f === es.__via })
    const d = c.fields[parentRef]
    return canSee(app, d.to, app.findRecordById(d.to, rec.getString(parentRef)), m, only)
  }
  const sc = within(scopeOf(app, collName, rec, 2), { me: meScope(m) })
  for (const role of m.roles) {
    if (only && role !== only) continue
    const e = es[role]
    if (!e) continue
    if (!e.where) return true
    if (evaluate(e.where, sc)) return true
  }
  return false
}

// ── PocketBase rules, made from the access ───────────────────────────────────

function pbQuote(s) { return '"' + String(s).replace(/"/g, '\\"') + '"' }

function roleRule(role) {
  const def = (S().roles || {})[role]
  if (role === "anyone") return ""
  if (!def) throw new Error("unknown role " + role)
  if (def.from === "staff") {
    const st = staff()
    if (!st.length) return "false"
    return "(" + st.map(function (x) {
      return x.indexOf("@") >= 0 ? "@request.auth.email = " + pbQuote(x) : "@request.auth.phone = " + pbQuote(x)
    }).join(" || ") + ")"
  }
  if (def.from === "signed_in") return '@request.auth.id != ""'
  return "(" + memberMatch(role) + ")"
}

function memberMatch(role) {
  const def = S().roles[role]
  return list(def.match).map(function (f) {
    return "(@request.auth." + f + ' != "" && @collection.' + def.from + ":m_" + role + "." + f + " ?= @request.auth." + f + ")"
  }).join(" || ")
}

// whereRule is a `where` as a PocketBase filter, for the patterns the
// prototype knows: X == me.scope.K, X == me.profile, and a bool field.
function whereRule(where, role, prefix) {
  const w = String(where).trim()
  let m = /^([\w.]+)\s*==\s*me\.scope\.(\w+)$/.exec(w)
  if (m) {
    const def = S().roles[role]
    return "(" + memberMatch(role) + ") && @collection." + def.from + ":m_" + role + "." + def.scope[m[2]] + " ?= " + prefix + m[1]
  }
  m = /^([\w.]+)\s*==\s*me\.profile$/.exec(w)
  if (m) return (m[1] === "id" && !prefix ? "" : prefix + m[1] + ".") + "user = @request.auth.id"
  m = /^(\w+)$/.exec(w)
  if (m) return prefix + m[1] + " = true"
  throw new Error("the prototype cannot make a rule of `" + w + "`")
}

function pbRule(collName, op, prefix) {
  const c = C(collName)
  const es = opAccess(c, op)
  if (es.__via) {
    const d = c.fields[es.__via]
    return pbRule(d.to, op === "list" ? "view" : op, (prefix || "") + es.__via + ".")
  }
  const parts = []
  for (const role of Object.keys(es)) {
    const e = es[role]
    if (role === "anyone" && !e.where) return ""
    let r = roleRule(role)
    if (e.where) r = whereRule(e.where, role, prefix || "")
    if (c.owner && (op === "list" || op === "view" || op === "update" || op === "delete")) {
      const o = c.owner
      if (/^me\.profile$/.test(o.is) && roleProfile(role)) r = "(" + r + ") && " + (prefix || "") + o.field + ".user = @request.auth.id"
    }
    parts.push("(" + (r || "true") + ")")
  }
  return parts.length ? parts.join(" || ") : null
}

function roleProfile(role) { const d = (S().roles || {})[role]; return d && d.profile }

// ── checking and normalising a record before it is saved ─────────────────────

const PATTERNS = {
  email: /^[^@\s]+@[^@\s]+\.[^@\s]+$/,
  upi_id: /^[a-zA-Z0-9._-]{2,}@[a-zA-Z]{2,}$/,
  time_of_day: /^([01]\d|2[0-3]):[0-5]\d$/,
}

function bad(d, fallback) { return new BadRequestError(d.message || (typeof d.required === "string" ? d.required : fallback)) }

function textual(d) { return ["text", "slug", "phone", "email", "upi_id", "time_of_day", "enum"].indexOf(d.type) >= 0 }

// prepare normalises and checks rec as its collection says, setting
// defaults, slugs, refs given by name, and the owner. It throws the message
// to show.
function prepare(app, collName, rec, isCreate, m, original, given) {
  const c = C(collName)
  const fields = c.fields || {}
  if (c.owner && m && m.profile) rec.set(c.owner.field, m.profile)
  const sc = scopeOf(app, collName, rec, 2)
  const withMe = within(sc, { me: m ? meScope(m) : {}, now: clock(new Date()) })
  for (const f of Object.keys(fields)) {
    const d = fields[f]
    let v = rec.get(f)
    if (original && d.readonly) { rec.set(f, original.get(f)); continue }
    if (typeof v === "string" && textual(d)) v = v.trim()
    if (d.lower && typeof v === "string") v = v.toLowerCase()
    for (const n of list(d.normalize)) {
      if (n === "upper") v = String(v || "").toUpperCase()
      if (n === "no_spaces") v = String(v || "").replace(/\s+/g, "")
    }
    if (d.keep_when && !evaluate(d.keep_when, withMe)) v = ""
    const unsent = given ? !(f in given) : isEmpty(v)
    if (isCreate && d.default != null && (isEmpty(v) || (unsent && !textual(d)))) v = valueOf(d.default, withMe)
    if (d.type === "slug" && d.from && isCreate && isEmpty(v)) v = uniqueSlug(app, collName, f, rec.getString(d.from))
    if (isEmpty(v) && d.required) throw bad(d, f + " is required.")
    if (!isEmpty(v)) {
      if (d.type === "phone") { const p = normPhone(v); if (!p) throw bad(d, "Enter a 10-digit mobile number."); v = p }
      if (PATTERNS[d.type] && !PATTERNS[d.type].test(String(v))) throw bad(d, f + " is not valid.")
      if (d.pattern && !new RegExp(d.pattern).test(String(v))) throw bad(d, f + " is not valid.")
      if (d.type === "enum" && list(d.values).indexOf(v) < 0) throw bad(d, "Choose one of the options.")
      if (d.max != null && textual(d) && runes(v) > d.max) throw bad(d, f + " is too long.")
      if (d.type === "int" || d.type === "money") {
        const n = Number(v)
        if (d.min != null && n < d.min) throw bad(d, f + " is too small.")
        if (d.min_exclusive != null && n <= d.min_exclusive) throw bad(d, f + " is too small.")
        if (d.max != null && n > d.max) throw bad(d, f + " is too large.")
      }
      if (d.type === "ref") v = resolveRef(app, d, v, m)
    } else if (d.type === "enum" && list(d.values).indexOf("") < 0 && d.default == null) {
      throw bad(d, "Choose one of the options.")
    } else if ((d.type === "int" || d.type === "money") && d.min_exclusive != null && !d.optional) {
      throw bad(d, f + " is required.")
    }
    rec.set(f, stored(v))
    if (d.unique && !isEmpty(v)) {
      const same = app.findRecordsByFilter(collName, f + " = {:v} && id != {:id}", "id", 1, 0, { v: v, id: rec.id || "" })
      if (same.length) throw new ApiError(409, typeof d.unique === "string" ? d.unique : "That " + f + " is taken.")
    }
  }
  const after = within(scopeOf(app, collName, rec, 2), { me: m ? meScope(m) : {}, now: clock(new Date()) })
  for (const r of list(c.rules)) {
    if (!evaluate(r.check, after)) throw new BadRequestError(template(r.message, after))
  }
  if (isCreate && c.limits && c.limits.per_owner && c.owner) {
    const n = app.findRecordsByFilter(collName, c.owner.field + " = {:o}", "id", 0, 0, { o: rec.getString(c.owner.field) }).length
    if (n >= c.limits.per_owner.max) throw new ApiError(409, c.limits.per_owner.message)
  }
}

function uniqueSlug(app, collName, field, from) {
  const base = slugify(from)
  for (let n = 1; n < 50; n++) {
    const s = n === 1 ? base : base + "-" + n
    if (!app.findRecordsByFilter(collName, field + " = {:s}", "id", 1, 0, { s: s }).length) return s
  }
  throw new ApiError(409, "Choose a different name.")
}

// resolveRef is a ref's id: given as an id, or by the field `by` names (an
// address's area by its name, an order's shop by its slug).
function resolveRef(app, d, v, m) {
  const t = C(d.to)
  let found = null
  try { found = app.findRecordById(d.to, String(v)) } catch (_) {}
  if (!found) {
    const by = d.by || t.key || ((t.fields || {}).slug ? "slug" : null)
    if (by) {
      const r = app.findRecordsByFilter(d.to, by + " = {:v}", "id", 1, 0, { v: String(v) })
      if (r.length) found = r[0]
    }
  }
  if (!found) throw bad(d, "That " + d.to + " was not found.")
  if (d.owned && t.owner && m && found.getString(t.owner.field) !== m.profile) throw bad(d, "That is not yours.")
  return found.id
}

// keepAllowedFields puts back the fields a role may not change (a
// shopkeeper's shop keeps its name, address and area).
function keepAllowedFields(collName, rec, original, m) {
  const es = opAccess(C(collName), "update")
  let allowed = null
  for (const role of m.roles) {
    const e = es[role]
    if (!e) continue
    if (!e.fields) return
    allowed = (allowed || []).concat(e.fields)
  }
  if (!allowed) return
  for (const f of Object.keys(C(collName).fields || {})) {
    if (allowed.indexOf(f) < 0) rec.set(f, original.get(f))
  }
}

// one_per_owner: the first row is the flagged one, setting it unsets the
// others, and the oldest takes over when the flagged one goes.
function flagAfter(app, collName, rec, event) {
  const c = C(collName)
  if (!c.owner) return
  for (const f of Object.keys(c.fields || {})) {
    if (!c.fields[f].one_per_owner) continue
    const owner = rec.getString(c.owner.field)
    const rows = app.findRecordsByFilter(collName, c.owner.field + " = {:o}", "created_at,id", 0, 0, { o: owner })
    if (event === "before") { if (!rows.length) rec.set(f, true); continue }
    if ((event === "create" || event === "update") && rec.getBool(f)) {
      for (const r of rows) if (r.id !== rec.id && r.getBool(f)) { r.set(f, false); app.save(r) }
    }
    if (event === "delete" && rec.getBool(f) && rows.length) {
      const first = rows.find(function (r) { return r.id !== rec.id })
      if (first) { first.set(f, true); app.save(first) }
    }
  }
}

// ── boot: collections, rules and seeds from the spec ─────────────────────────

const PB_TYPES = { text: "text", slug: "text", phone: "text", email: "text", upi_id: "text", time_of_day: "text", enum: "text",
  int: "number", money: "number", bool: "bool", timestamp: "date", photo: "text", sequence: "text", random_digits: "text" }

function bootstrap(app) {
  const spec = S()
  const users = app.findCollectionByNameOrId("users")
  if (!users.fields.getByName("phone")) { users.fields.add(new TextField({ name: "phone" })); app.save(users) }

  const names = Object.keys(spec.collections)
  if (!collectionExists(app, "engine_sequences")) {
    app.save(new Collection({ type: "base", name: "engine_sequences", fields: [{ name: "name", type: "text" }, { name: "value", type: "number" }] }))
  }
  // 1. every collection with its plain fields
  for (const name of names) {
    if (collectionExists(app, name)) continue
    const c = spec.collections[name]
    const fields = []
    for (const f of Object.keys(c.fields || {})) {
      const d = c.fields[f]
      if (d.type === "ref") continue
      fields.push({ name: f, type: PB_TYPES[d.type] || "text" })
    }
    for (const f of flowFields(c)) fields.push({ name: f, type: "text" }, { name: f + "_since", type: "date" })
    for (const f of totalFields(c)) fields.push({ name: f, type: "number" })
    if (c.timestamps) fields.push({ name: "created_at", type: "autodate", onCreate: true, onUpdate: false },
      { name: "updated_at", type: "autodate", onCreate: true, onUpdate: true })
    else fields.push({ name: "created_at", type: "autodate", onCreate: true, onUpdate: false })
    app.save(new Collection({ type: "base", name: name, fields: fields }))
  }
  // 2. refs, now that every collection has an id
  for (const name of names) {
    const c = spec.collections[name]
    const col = app.findCollectionByNameOrId(name)
    let changed = false
    for (const f of Object.keys(c.fields || {})) {
      const d = c.fields[f]
      if (d.type !== "ref" || col.fields.getByName(f)) continue
      col.fields.add(new RelationField({ name: f, collectionId: app.findCollectionByNameOrId(d.to).id, maxSelect: 1,
        cascadeDelete: d.on_delete === "cascade" }))
      changed = true
    }
    if (c.profile_of && !col.fields.getByName("user")) {
      col.fields.add(new RelationField({ name: "user", collectionId: app.findCollectionByNameOrId(c.profile_of).id, maxSelect: 1, cascadeDelete: true }))
      changed = true
    }
    if (changed) app.save(col)
  }
  // 3. rules, made from the access
  for (const name of names) {
    const col = app.findCollectionByNameOrId(name)
    col.listRule = pbRule(name, "list")
    col.viewRule = pbRule(name, "view")
    col.createRule = pbRule(name, "create")
    col.updateRule = pbRule(name, "update")
    col.deleteRule = pbRule(name, "delete")
    app.save(col)
  }
  // 4. seeds, into empty collections
  for (const name of names) seed(app, name)
}

function collectionExists(app, name) {
  try { app.findCollectionByNameOrId(name); return true } catch (_) { return false }
}

function seed(app, name) {
  const c = C(name)
  if (!c.seed) return
  if (app.findRecordsByFilter(name, "", "", 1, 0).length) return
  let rows = []
  if (Array.isArray(c.seed)) rows = c.seed
  else if (c.seed.columns) rows = c.seed.rows.map(function (r) { const o = {}; c.seed.columns.forEach(function (k, i) { o[k] = r[i] }); return o })
  else rows = [c.seed]
  for (const row of rows) {
    const rec = new Record(app.findCollectionByNameOrId(name))
    for (const k of Object.keys(row)) rec.set(k, row[k])
    prepare(app, name, rec, true, null, null, row)
    app.save(rec)
  }
}

// ── flows ────────────────────────────────────────────────────────────────────

// actorEntry is the role m acts as, and that role's terms: the first of the
// transition's roles m has and, given a record, sees it through (a
// shopkeeper is also a signed-in customer, and cancels as the shop).
function actorEntry(t, m, seen) {
  const ok = function (role) { return m.roles.indexOf(role) >= 0 && (!seen || role === "system" || seen(role)) }
  if (typeof t.by === "string" || Array.isArray(t.by)) {
    const role = list(t.by).find(ok)
    return role ? { role: role, entry: t } : null
  }
  for (const key of Object.keys(t.by || {})) {
    const role = key.split(",").map(function (x) { return x.trim() }).find(ok)
    if (role) return { role: role, entry: Object.assign({}, t, t.by[key]) }
  }
  return null
}

function readInput(app, collName, spec, body) {
  const out = {}
  const c = C(collName)
  for (const k of Object.keys(spec || {})) {
    let d = spec[k]
    if (d.field) d = Object.assign({}, c.fields[d.field], d)
    let v = body ? body[k] : undefined
    if (typeof v === "string") v = v.trim()
    for (const n of list(d.normalize)) {
      if (n === "upper") v = String(v || "").toUpperCase()
      if (n === "no_spaces") v = String(v || "").replace(/\s+/g, "")
    }
    if (isEmpty(v)) {
      if (d.required) throw bad(d, k + " is required.")
      out[k] = d.type === "int" ? null : ""
      continue
    }
    if (d.cut && runes(v) > d.cut) v = Array.from(String(v)).slice(0, d.cut).join("")
    if (d.pattern && !new RegExp(d.pattern).test(String(v))) throw bad(d, k + " is not valid.")
    if (d.type === "int") {
      v = Number(v)
      if (!Number.isInteger(v) || (d.min != null && v < d.min) || (d.max != null && v > d.max)) throw bad(d, k + " is not valid.")
    }
    out[k] = v
  }
  return out
}

function stored(v) {
  if (v && typeof v === "object" && v.at instanceof Date) return pbDate(v.at)
  if (v instanceof Date) return pbDate(v)
  if (v instanceof String) return String(v)
  return v
}

// transition moves rec's flow along transition tName for m, inside app (a
// transaction): who may, from where, when; what it is given and sets; the
// history row; and what entering the state does.
function transition(app, collName, rec, flowName, tName, m, body, at) {
  const c = C(collName)
  const flow = (c.flows || {})[flowName]
  if (!flow) throw new NotFoundError("There is no " + flowName + ".")
  const t = flow.transitions[tName]
  if (!t) throw new NotFoundError("There is no " + tName + ".")
  const pick = actorEntry(t, m, function (role) { return canSee(app, collName, rec, m, role) })
  if (!pick) {
    if (actorEntry(t, m)) throw new NotFoundError("That was not found.")
    throw new ForbiddenError("You may not do that.")
  }
  const e = pick.entry
  const refused = e.refused || flow.refused || "That is not possible now."
  const state = rec.getString(flowName)
  const from = list(e.from)
  if (from.length && from.indexOf(state) < 0) throw conflict(refused)
  const now = clock(at || new Date())
  const input = readInput(app, collName, e.input, body)
  const sc = within(scopeOf(app, collName, rec, 2, now.at), { me: meScope(m), now: now, input: input })
  if (e.when && !evaluate(e.when, sc)) throw conflict(refused)
  for (const k of Object.keys(e.set || {})) rec.set(k, stored(valueOf(e.set[k], sc)))
  rec.set(flowName, e.to)
  rec.set(flowName + "_since", pbDate(now.at))
  app.save(rec)
  if (flow.history) history(app, flow.history, collName, rec, e.to)
  for (const effect of list((flow.on_enter || {})[e.to])) {
    if (effect === "release_stock") releaseStock(app, collName, rec)
    else if (effect.transition) {
      const x = effect.transition
      const xsc = within(scopeOf(app, collName, rec, 2, now.at), { now: now })
      if (x.when && !evaluate(x.when, xsc)) continue
      const tf = C(collName).flows[x.flow]
      const name = Object.keys(tf.transitions).find(function (n) {
        const tt = tf.transitions[n]
        return tt.to === x.to && list(tt.by).indexOf("system") >= 0 && (list(tt.from).length === 0 || list(tt.from).indexOf(rec.getString(x.flow)) >= 0)
      })
      if (name) transition(app, collName, rec, x.flow, name, systemMe(), {}, now.at)
    }
  }
  return rec
}

function systemMe() { return { roles: ["system"], scope: {}, profile: null, email: "", phone: "" } }

function history(app, histColl, parentColl, rec, state) {
  const h = C(histColl)
  const ref = Object.keys(h.fields).find(function (f) { return h.fields[f].type === "ref" && h.fields[f].to === parentColl })
  const row = new Record(app.findCollectionByNameOrId(histColl))
  row.set(ref, rec.id)
  row.set("status", state)
  if (h.fields.at) row.set("at", pbDate(new Date()))
  app.save(row)
}

// ── checkout: an order from a cart of one seller's products ──────────────────

function lineFields(co) {
  const lc = C(co.lines.into)
  const fs = lc.fields
  return {
    coll: co.lines.into,
    parent: Object.keys(fs).find(function (f) { return fs[f].type === "ref" && fs[f].to !== co.lines.product }),
    product: Object.keys(fs).find(function (f) { return fs[f].type === "ref" && fs[f].to === co.lines.product }),
    qty: Object.keys(fs).find(function (f) { return f === "quantity" || f === "qty" }),
  }
}

function releaseStock(app, collName, rec) {
  const co = C(collName).checkout
  if (!co || !co.stock) return
  const lf = lineFields(co)
  const [pcoll, pfield] = co.stock.field.split(".")
  for (const line of app.findRecordsByFilter(lf.coll, lf.parent + " = {:id}", "id", 0, 0, { id: rec.id })) {
    const pid = line.getString(lf.product)
    if (!pid) continue
    try {
      const p = app.findRecordById(pcoll, pid)
      p.set(pfield, p.getInt(pfield) + line.getInt(lf.qty))
      app.save(p)
    } catch (_) {}
  }
}

function nextSequence(app, key, start) {
  const got = app.findRecordsByFilter("engine_sequences", "name = {:n}", "id", 1, 0, { n: key })
  let rec
  if (got.length) { rec = got[0]; rec.set("value", rec.getInt("value") + 1) }
  else { rec = new Record(app.findCollectionByNameOrId("engine_sequences")); rec.set("name", key); rec.set("value", start) }
  app.save(rec)
  return rec.getInt("value")
}

function randomDigits(n) { let s = ""; for (let i = 0; i < n; i++) s += Math.floor(Math.random() * 10); return s }

// checkoutInputs are the fields a customer gives at checkout: every field
// that no flow, action, checkout `set`, sequence, snapshot or the profile
// fills.
function checkoutInputs(c) {
  const engine = {}
  for (const k of Object.keys((c.checkout || {}).set || {})) engine[k] = true
  for (const fl of Object.keys(c.flows || {})) {
    for (const tn of Object.keys(c.flows[fl].transitions)) {
      const t = c.flows[fl].transitions[tn]
      const es = typeof t.by === "object" && !Array.isArray(t.by) ? Object.keys(t.by).map(function (k) { return t.by[k] }) : []
      for (const e of [t].concat(es)) for (const k of Object.keys(e.set || {})) engine[k] = true
    }
  }
  for (const an of Object.keys(c.actions || {})) for (const k of Object.keys(c.actions[an].set || {})) engine[k] = true
  return Object.keys(c.fields || {}).filter(function (f) {
    const d = c.fields[f]
    if (engine[f] || d.type === "sequence" || d.type === "random_digits" || d.snapshot || d.readonly) return false
    if (d.type === "ref" && C(d.to).profile_of) return false
    return true
  })
}

function checkout(app, collName, auth, body) {
  const c = C(collName)
  const co = c.checkout
  if (!co) throw new NotFoundError("There is no checkout.")
  const m = me(app, auth)
  if (!actorEntry({ by: co.by }, m)) throw new ForbiddenError("Sign in to place an order.")
  const lf = lineFields(co)
  // the cart, merged by product and capped, in product order (locks are taken in one order)
  const merged = {}
  for (const l of list(body.items)) {
    const q = Number(l && l.qty)
    if (!l || !l[lf.product] || !Number.isInteger(q) || q <= 0) throw new BadRequestError(co.lines.invalid || "Your cart has an item that is not valid.")
    merged[l[lf.product]] = (merged[l[lf.product]] || 0) + q
  }
  const ids = Object.keys(merged).sort()
  let answer = null
  app.runInTransaction(function (tx) {
    const rec = new Record(tx.findCollectionByNameOrId(collName))
    const fields = c.fields || {}
    const given = checkoutInputs(c)
    for (const f of given) if (body[f] !== undefined && body[f] !== null && !(fields[f].type === "ref" && body[f] === "")) rec.set(f, body[f])
    const profileRef = Object.keys(fields).find(function (f) { return fields[f].type === "ref" && C(fields[f].to).profile_of })
    if (profileRef) rec.set(profileRef, m.profile)
    for (const f of Object.keys(fields)) if (fields[f].type === "enum" && fields[f].default == null && list(fields[f].values).indexOf("") >= 0 && isEmpty(rec.get(f))) rec.set(f, "")
    prepare(tx, collName, rec, true, m, null, body)
    const sellerField = co.lines.same_shop
    const lines = []
    const short = []
    const [pcoll, pfield] = co.stock ? co.stock.field.split(".") : [co.lines.product, null]
    for (const id of ids) {
      let p = null
      try { p = tx.findRecordById(co.lines.product, id) } catch (_) {}
      if (!p || !p.getBool("is_active") || (sellerField && p.getString(sellerField) !== rec.getString(sellerField))) {
        throw conflict(co.lines.unavailable || "An item in your cart is no longer available.")
      }
      const qty = Math.min(merged[id], co.lines.max_qty || 1e9)
      const line = { product: id, qty: qty, quantity: qty }
      for (const f of list(co.lines.snapshot)) line[f] = p.get(f)
      line.qty_left = pfield ? p.getInt(pfield) : null
      line.__p = p
      lines.push(line)
    }
    const now = clock(new Date())
    let sc = within(scopeOf(tx, collName, rec, 2), { me: meScope(m), now: now, items: lines, lines: lines })
    for (const r of list(co.require)) if (!evaluate(r.check, sc)) throw conflict(template(r.message, sc))
    if (pfield) {
      for (const l of lines) {
        if (l.qty_left < l.qty) short.push(template(co.stock.short_item, within(l, {})))
      }
      if (short.length) throw conflict(template(co.stock.short, { list: short.join("; ") }))
    }
    for (const k of Object.keys(co.totals || {})) {
      rec.set(k, evaluate(co.totals[k], within(scopeOf(tx, collName, rec, 2), { lines: lines, items: lines, now: now })))
    }
    sc = within(scopeOf(tx, collName, rec, 2), { me: meScope(m), now: now, items: lines, lines: lines })
    for (const k of Object.keys(co.set || {})) rec.set(k, stored(valueOf(co.set[k], sc)))
    for (const f of Object.keys(fields)) {
      const d = fields[f]
      if (d.snapshot) {
        let v = ""
        try { v = evaluate(d.snapshot, sc) || "" } catch (err) {
          if (!(err instanceof TypeError)) throw err // a snapshot of a ref left empty is empty
        }
        rec.set(f, v)
      }
      if (d.type === "sequence") rec.set(f, (d.prefix || "") + nextSequence(tx, collName + "." + f, d.start || 1))
      if (d.type === "random_digits") rec.set(f, randomDigits(d.length || 4))
    }
    for (const fl of flowFields(c)) {
      rec.set(fl, valueOf(c.flows[fl].initial, sc))
      rec.set(fl + "_since", pbDate(now.at))
    }
    tx.save(rec)
    for (const l of lines) {
      const row = new Record(tx.findCollectionByNameOrId(lf.coll))
      row.set(lf.parent, rec.id)
      row.set(lf.product, l.product)
      row.set(lf.qty, l.qty)
      for (const f of list(co.lines.snapshot)) row.set(f, l[f])
      tx.save(row)
      if (pfield) { l.__p.set(pfield, l.__p.getInt(pfield) - l.qty); tx.save(l.__p) }
    }
    for (const fl of flowFields(c)) if (c.flows[fl].history) history(tx, c.flows[fl].history, collName, rec, rec.getString(fl))
    answer = {}
    for (const k of list(co.answer)) answer[k] = rec.get(k)
    answer.id = rec.id
  })
  return answer
}

// findFor is the record a route names: by its id, or by the field its
// collection's `get` access names with `by` (an order by its order_code).
function findFor(app, collName, idOrKey) {
  try { return app.findRecordById(collName, idOrKey) } catch (_) {}
  const es = opAccess(C(collName), "view")
  for (const role of Object.keys(es)) {
    const by = es[role] && es[role].by
    if (!by) continue
    const r = app.findRecordsByFilter(collName, by + " = {:v}", "id", 1, 0, { v: String(idOrKey).toUpperCase() })
    if (r.length) return r[0]
  }
  throw new NotFoundError("That was not found.")
}

function runTransition(app, collName, idOrKey, flowName, tName, auth, body) {
  let out = null
  app.runInTransaction(function (tx) {
    const m = me(tx, auth)
    const rec = findFor(tx, collName, idOrKey)
    transition(tx, collName, rec, flowName, tName, m, body)
    out = rec.id
  })
  return plain(app, collName, app.findRecordById(collName, out), (C(collName).access || {}).expand)
}

function runAction(app, collName, id, actionName, auth, body) {
  const a = (C(collName).actions || {})[actionName]
  if (!a) throw new NotFoundError("There is no " + actionName + ".")
  let out = null
  app.runInTransaction(function (tx) {
    const m = me(tx, auth)
    if (!actorEntry(a, m)) throw new ForbiddenError("You may not do that.")
    const rec = findFor(tx, collName, id)
    if (!canEdit(tx, collName, rec, m)) throw new NotFoundError("That was not found.")
    const input = readInput(tx, collName, a.input, body)
    const sc = within(scopeOf(tx, collName, rec, 2), { me: meScope(m), now: clock(new Date()), input: input })
    for (const k of Object.keys(a.set || {})) rec.set(k, stored(valueOf(a.set[k], sc)))
    tx.save(rec)
    out = rec.id
  })
  return plain(app, collName, app.findRecordById(collName, out), (C(collName).access || {}).expand)
}

// canEdit: an action is for those who may see the row (orders) or, where the
// collection says who updates, update it (products).
function canEdit(app, collName, rec, m) {
  const es = opAccess(C(collName), "update")
  if (!Object.keys(es).length) return canSee(app, collName, rec, m)
  const sc = within(scopeOf(app, collName, rec, 2), { me: meScope(m) })
  for (const role of m.roles) {
    const e = es[role]
    if (e && (!e.where || evaluate(e.where, sc))) return true
  }
  return false
}

// ── timers ───────────────────────────────────────────────────────────────────

// runTimers makes every transition whose `after` has passed, as the system.
function runTimers(app, at) {
  let done = 0
  const cs = S().collections
  for (const collName of Object.keys(cs)) {
    for (const flowName of Object.keys(cs[collName].flows || {})) {
      const flow = cs[collName].flows[flowName]
      for (const tName of Object.keys(flow.transitions)) {
        const t = flow.transitions[tName]
        const pick = actorEntry(t, systemMe())
        if (!pick || !pick.entry.after) continue
        const e = pick.entry
        const before = pbDate(new Date(at.getTime() - parseDuration(e.after)))
        const from = list(e.from).map(function (s) { return flowName + " = " + pbQuote(s) }).join(" || ")
        const due = app.findRecordsByFilter(collName, "(" + from + ") && " + flowName + "_since <= {:t}", "id", 0, 0, { t: before })
        for (const rec of due) {
          app.runInTransaction(function (tx) {
            const fresh = tx.findRecordById(collName, rec.id)
            const sc = within(scopeOf(tx, collName, fresh, 2, at), { now: clock(at), me: meScope(systemMe()) })
            if (e.when && !evaluate(e.when, sc)) return // not due: its `when` does not hold
            transition(tx, collName, fresh, flowName, tName, systemMe(), {}, at)
            done++
          })
        }
      }
    }
  }
  return done
}

// ── views, reports and exports ───────────────────────────────────────────────

function project(sc, fields) {
  if (!fields) return null
  const out = {}
  if (Array.isArray(fields)) {
    for (const f of fields) {
      const m = /^(.+?)\s+as\s+(\w+)$/.exec(f)
      const path = m ? m[1] : f, name = m ? m[2] : f.split(".").pop()
      const v = evaluate(path, sc)
      out[name] = v instanceof String ? String(v) : v
    }
  } else {
    for (const k of Object.keys(fields)) { const v = evaluate(fields[k], sc); out[k] = v instanceof String ? String(v) : v }
  }
  return out
}

function sortRecords(rows, order) {
  const keys = list(order)
  return rows.sort(function (a, b) {
    for (const k of keys) {
      const desc = k[0] === "-"
      const f = desc ? k.slice(1) : k
      const x = a[f], y = b[f]
      if (x == y) continue
      const r = x < y ? -1 : 1
      return desc ? -r : r
    }
    return 0
  })
}

function allScoped(app, collName, at) {
  return app.findRecordsByFilter(collName, "", "", 0, 0).map(function (r) { return scopeOf(app, collName, r, 2, at) })
}

function view(app, name, auth) {
  const v = (S().views || {})[name]
  if (!v) throw new NotFoundError("There is no " + name + ".")
  const m = me(app, auth)
  if (!actorEntry({ by: v.by }, m)) throw new ForbiddenError("You may not see that.")
  const out = {}
  for (const coll of Object.keys(v.include)) {
    const inc = v.include[coll]
    let rows = allScoped(app, coll)
    if (inc.where) rows = rows.filter(function (r) { return evaluate(inc.where, r) })
    rows = sortRecords(rows, inc.order || "id")
    out[coll] = rows.map(function (r) { return project(r, inc.fields) || plainScope(app, coll, r) })
  }
  return out
}

function plainScope(app, coll, sc) {
  const c = C(coll)
  const out = { id: sc.id }
  for (const f of Object.keys(c.fields || {}).concat(Object.keys(c.computed || {}))) {
    const v = sc[f]
    out[f] = v instanceof String ? String(v) : v
  }
  return out
}

function inScope(scopeDef, m, input) {
  return function (r) {
    for (const role of m.roles) {
      const expr = (scopeDef || {})[role]
      if (expr === undefined) continue
      try { return !!evaluate(expr, within(r, { me: meScope(m), input: input })) } catch (err) {
        if (err instanceof ReferenceError) return true // a collection the scope says nothing of
        throw err
      }
    }
    return !scopeDef
  }
}

function queryInput(e) {
  const q = e.request.url.query()
  const out = {}
  for (const k of ["shop", "from", "to", "tab"]) { const v = q.get(k); out[k] = v === "" ? null : v }
  return out
}

function report(app, name, auth, input) {
  const rp = (S().reports || {})[name]
  if (!rp) throw new NotFoundError("There is no " + name + ".")
  const m = me(app, auth)
  if (!actorEntry({ by: rp.by }, m)) throw new ForbiddenError("You may not see that.")
  const now = clock(new Date())
  const keep = inScope(rp.scope, m, input)
  const data = {}
  for (const coll of Object.keys(S().collections)) {
    let memo = null
    Object.defineProperty(data, coll, { get: function () { return memo || (memo = allScoped(app, coll, now.at).filter(keep)) } })
  }
  const sc = within(data, { now: now, me: meScope(m), input: input })
  const out = {}
  for (const k of Object.keys(rp.values || {})) out[k] = evaluate(rp.values[k], sc)
  for (const k of Object.keys(rp.lists || {})) {
    const l = rp.lists[k]
    if (l.only && m.roles.indexOf(l.only) < 0) { out[k] = []; continue }
    let rows = allScoped(app, l.from, now.at)
    if (!l.only) rows = rows.filter(keep)
    if (l.where) rows = rows.filter(function (r) { return evaluate(l.where, within(r, { now: now })) })
    rows = sortRecords(rows, l.order || "id")
    if (l.limit) rows = rows.slice(0, l.limit)
    out[k] = rows.map(function (r) {
      const s = within(r, { record: r, now: now, me: meScope(m), input: input })
      for (const coll of Object.keys(S().collections)) {
        if (!(coll in s)) Object.defineProperty(s, coll, { get: function () { return data[coll] } })
      }
      return project(s, l.fields)
    })
  }
  return out
}

function csvCell(v) {
  if (v == null) return ""
  if (v instanceof Date) v = pbDate(v)
  if (typeof v === "number") v = v.toFixed(2)
  const s = String(v)
  return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s
}

function exportCSV(app, name, auth, input) {
  const x = (S().exports || {})[name]
  if (!x) throw new NotFoundError("There is no " + name + ".")
  const m = me(app, auth)
  if (!actorEntry({ by: x.by }, m)) throw new ForbiddenError("You may not see that.")
  const from = dayStart(input.from), to = dayStart(input.to)
  if (!from || !to || to < from) throw new BadRequestError(x.range.message)
  if ((to - from) / 86400000 > (x.range.max_days || 366)) throw new BadRequestError("Choose a range of one year or less.")
  const end = new Date(to.getTime() + 86400000)
  const keep = inScope(x.scope, m, input)
  let rows = allScoped(app, x.from).filter(keep).filter(function (r) {
    const d = r[x.range.field]
    return d && d >= from && d < end
  })
  rows = sortRecords(rows, "created_at")
  const cols = Object.keys(x.columns)
  const lines = [cols.map(csvCell).join(",")]
  for (const r of rows) lines.push(cols.map(function (k) { const v = evaluate(x.columns[k], r); return csvCell(v instanceof String ? String(v) : v) }).join(","))
  return {
    file: template(x.file, { from: input.from, to: input.to }),
    body: "﻿" + lines.join("\r\n") + "\r\n",
  }
}

module.exports = {
  S, C, me, bootstrap, prepare, keepAllowedFields, flagAfter, checkout, runTransition, runAction, runTimers,
  view, report, exportCSV, queryInput, plain, translate, evaluate,
}
