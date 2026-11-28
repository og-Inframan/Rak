// What the admin reads out of the SchemaDoc: which fields a form shows, which
// steps a row may take now, how the menu is grouped. Nothing here knows an
// app.

import type { ActionDoc, CollectionDoc, FieldDoc, FlowDoc, MeDoc, Row, SchemaDoc, TransitionDoc, ValueDoc } from './schema';

export const ENGINE_SET = new Set(['id', 'sequence', 'random_digits']);

export function idOf(row: Row | undefined | null): string {
  if (!row) return '';
  const v = row.id;
  return v === undefined || v === null ? '' : String(v);
}

export function collection(schema: SchemaDoc, name: string): CollectionDoc | undefined {
  return schema.collections.find((c) => c.name === name);
}

export function fieldOf(coll: CollectionDoc, name: string): FieldDoc | undefined {
  return coll.fields.find((f) => f.name === name);
}

/** The flow fields' names: a flow is a state machine on the field named as it. */
export function flowFieldNames(coll: CollectionDoc): Set<string> {
  return new Set((coll.flows || []).map((f) => f.name));
}

/** The fields a create form shows. */
export function createFields(coll: CollectionDoc): FieldDoc[] {
  const flows = flowFieldNames(coll);
  return coll.fields.filter((f) => !f.readonly && !ENGINE_SET.has(f.type) && !flows.has(f.name));
}

/** The fields an edit form shows: the role's own where its update is limited. */
export function editFields(coll: CollectionDoc): FieldDoc[] {
  const limit = coll.can.fields;
  const base = createFields(coll);
  if (!limit || !limit.length) return base;
  const allowed = new Set(limit);
  return base.filter((f) => allowed.has(f.name));
}

/** A ref field the person's scope fixes (a shopkeeper's shop): its value, or undefined. */
export function scopedValue(me: MeDoc, field: FieldDoc): string | undefined {
  if (field.type !== 'ref' || !me.scope) return undefined;
  return me.scope[field.name];
}

/** Whether the person may change row now: the engine's word (its _can), else what the collection allows. */
export function rowEditable(coll: CollectionDoc, row: Row): boolean {
  return row._can ? row._can.update : coll.can.update;
}

/** Whether the person may delete row now: the engine's word, else what the collection allows. */
export function rowDeletable(coll: CollectionDoc, row: Row): boolean {
  return row._can ? row._can.delete : coll.can.delete;
}

export interface OpenStep {
  flow: FlowDoc;
  transition: TransitionDoc;
}

/**
 * The transitions row may take now: those its _can names ("<flow>.<step>"),
 * the engine having judged each as it would the step. A row from an engine
 * that sends no _can takes the steps whose `from` holds, through the role
 * the person acts as (and the engine refuses what does not apply).
 */
export function openSteps(coll: CollectionDoc, row: Row, me?: MeDoc): OpenStep[] {
  const out: OpenStep[] = [];
  const served = row._can?.transitions;
  const role = !served && me ? actingRole(coll, me) : undefined;
  for (const flow of coll.flows || []) {
    const state = row[flow.name];
    for (const t of flow.transitions) {
      if (served) {
        if (served.includes(`${flow.name}.${t.name}`)) out.push({ flow, transition: t });
        continue;
      }
      if (role && t.as && t.as.length && !t.as.includes(role)) continue;
      if (state !== undefined && t.to === state) continue;
      if (t.from && t.from.length && state !== undefined && !t.from.includes(String(state))) continue;
      out.push({ flow, transition: t });
    }
  }
  return out;
}

/** The actions row may take now: those its _can names (every one of the collection's, from an engine that sends none). */
export function openActions(coll: CollectionDoc, row: Row): ActionDoc[] {
  const served = row._can?.actions;
  return (coll.actions || []).filter((a) => !served || served.includes(a.name));
}

/** A step that undoes or ends something, which asks before it is taken. */
export function isGrave(name: string, label = ''): boolean {
  return /cancel|reject|refund|void|delete|remove|block|ban|decline|close/i.test(`${name} ${label}`);
}

/**
 * An action that moves a number by a step (stock by ±1): its one whole-number
 * input that may go below 0, and the field it moves, the one whole-number
 * field the action sets (from an engine that does not say what an action
 * sets, the int field its name names).
 */
export function stepperOf(coll: CollectionDoc): { action: ActionDoc; input: FieldDoc; field?: FieldDoc } | undefined {
  for (const a of coll.actions || []) {
    const ins = a.input || [];
    if (ins.length !== 1 || ins[0].type !== 'int') continue;
    if (ins[0].min !== undefined && ins[0].min >= 0) continue;
    let field: FieldDoc | undefined;
    if (a.sets) {
      const set = a.sets.length === 1 ? fieldOf(coll, a.sets[0]) : undefined;
      field = set && set.type === 'int' ? set : undefined;
    } else {
      const words = a.name.split('_').filter((w) => !['adjust', 'change', 'move', 'set', 'update', 'add', 'by'].includes(w));
      field = coll.fields.find((f) => f.type === 'int' && words.some((w) => w && f.name.split('_').includes(w)));
    }
    return { action: a, input: ins[0], field };
  }
  return undefined;
}

/** The first yes/no field the person may change from a list: a quick switch. */
export function quickToggleOf(coll: CollectionDoc): FieldDoc | undefined {
  if (!coll.can.update) return undefined;
  const fields = editFields(coll);
  return fields.find((f) => f.type === 'bool');
}

const AMOUNT_ORDER = [/grand_?total/, /^total$/, /total/, /amount/, /price/];

/** The money field a row's list card shows on its right. */
export function amountField(coll: CollectionDoc): FieldDoc | undefined {
  const money = coll.fields.filter((f) => f.type === 'money');
  for (const re of AMOUNT_ORDER) {
    const f = money.find((m) => re.test(m.name));
    if (f) return f;
  }
  return money[0];
}

export function photoField(coll: CollectionDoc): FieldDoc | undefined {
  return coll.fields.find((f) => f.type === 'photo');
}

/** The few fields a list card shows under its name. */
export function summaryFields(schema: SchemaDoc, coll: CollectionDoc, me: MeDoc, title?: FieldDoc): FieldDoc[] {
  const skip = new Set<string>([title?.name || '', amountField(coll)?.name || '', ...flowFieldNames(coll)]);
  const quick = quickToggleOf(coll);
  if (quick) skip.add(quick.name);
  const step = stepperOf(coll);
  if (step?.field) skip.add(step.field.name);
  const rank = (f: FieldDoc): number => {
    if (f.type === 'ref') {
      if (me.scope && me.scope[f.name] !== undefined) return 99; // the person's own shop: said once, not on every row
      const to = f.to ? collection(schema, f.to) : undefined;
      // A ref with no name to show says nothing; nor does one to the person's own rows (their addresses), on others' rows.
      return to && to.can.list && !isOwn(schema, to) ? 1 : 99;
    }
    if (f.type === 'text' && /(^|_)name$/.test(f.name)) return 2;
    if (f.type === 'phone') return 3;
    if (f.type === 'enum') return 4;
    if (f.type === 'text' && !f.readonly && f.max !== undefined && f.max <= 40) return 4.5; // a short attribute: a unit, a size
    if (f.type === 'text' && !f.readonly && (f.max === undefined || f.max <= 100)) return 5;
    if (f.type === 'int' || f.type === 'money' || f.type === 'time_of_day') return 6;
    return 99;
  };
  return coll.fields
    .filter((f) => !skip.has(f.name) && f.type !== 'photo' && !ENGINE_SET.has(f.type) && f.type !== 'bool')
    .filter((f) => rank(f) < 99)
    .sort((a, b) => rank(a) - rank(b))
    .slice(0, 4);
}

/** A profile collection: the person's own row, reached by its id alone (not listed). */
function isProfile(coll: CollectionDoc): boolean {
  if (coll.own !== undefined) return coll.own && coll.can.get && !coll.can.list && !coll.singleton;
  return coll.can.get && !coll.can.list && !coll.can.create && !coll.singleton;
}

/** Whether coll's rows are the person's own: the engine says (own); an older engine's, guessed from its refs. */
export function isOwn(schema: SchemaDoc, coll: CollectionDoc): boolean {
  if (coll.own !== undefined) return coll.own;
  if (isProfile(coll)) return true;
  if (!coll.can.create) return false;
  return coll.fields.some((f) => {
    if (f.type !== 'ref' || !f.readonly || !f.to) return false;
    const to = collection(schema, f.to);
    return Boolean(to && isProfile(to));
  });
}

/** Whether the person can change anything in coll. */
export function canWrite(coll: CollectionDoc): boolean {
  return (
    coll.can.create ||
    coll.can.update ||
    coll.can.delete ||
    Boolean(coll.flows?.some((f) => f.transitions.length)) ||
    Boolean(coll.actions?.length)
  );
}

export interface NavSections {
  work: CollectionDoc[];
  manage: CollectionDoc[];
  reference: CollectionDoc[];
  own: CollectionDoc[];
}

/** The menu: what is worked on (flows) first, then what is kept, then what is only read. */
export function navSections(schema: SchemaDoc): NavSections {
  const out: NavSections = { work: [], manage: [], reference: [], own: [] };
  for (const c of schema.collections) {
    if (!c.can.list && !c.can.get && !c.singleton) continue;
    if (c.via) continue; // read with the row it belongs to
    if (!c.can.list && !c.singleton && !isProfile(c)) continue; // read only with another row
    if (isOwn(schema, c)) out.own.push(c);
    else if (c.flows?.some((f) => f.transitions.length) && c.can.list) out.work.push(c);
    else if (canWrite(c)) out.manage.push(c);
    else out.reference.push(c);
  }
  return out;
}

/** Whether the admin is for this person: the engine says (me.staff: a staff role of theirs). */
export function isStaff(schema: SchemaDoc): boolean {
  return schema.me.staff === true;
}

/** The type of a named value an answer carries, as the schema's docs say (docs), else a guess from its name and value. */
export function typeIn(docs: ValueDoc[] | undefined, name: string, v: unknown, guess: (name: string, v: unknown) => string): string {
  const t = docs?.find((d) => d.name === name)?.type;
  return t || guess(name, v);
}

/** The expanded relation `name` of row: in place, or under row.expand. */
export function expanded(row: Row, name: string): unknown {
  const ex = row.expand as Record<string, unknown> | undefined;
  if (ex && typeof ex === 'object' && name in ex) return ex[name];
  return row[name];
}

/** The value of a ref as the row holds it: a key, an id, or the row it points to. */
export function refKey(v: unknown, target?: CollectionDoc): string {
  if (v === null || v === undefined || v === '') return '';
  if (typeof v === 'object') {
    const r = v as Row;
    if (target?.key && target.key.length === 1 && r[target.key[0]] !== undefined) return String(r[target.key[0]]);
    return idOf(r);
  }
  return String(v);
}

/** What a ref is sent as: its target's single key where it has one, else its id. */
export function refValueOf(row: Row, target?: CollectionDoc): string {
  if (target?.key && target.key.length === 1 && row[target.key[0]] !== undefined) return String(row[target.key[0]]);
  return idOf(row);
}

/** The orders to offer a list: the default, newest and oldest, and by name. */
export function orderChoices(coll: CollectionDoc, titleName?: string): { value: string; label: string }[] {
  const out = [{ value: '', label: 'Default order' }];
  const stamped = coll.fields.some((f) => f.name === 'created_at');
  out.push({ value: stamped ? '-created_at' : '-id', label: 'Newest first' });
  out.push({ value: stamped ? 'created_at' : 'id', label: 'Oldest first' });
  if (titleName) out.push({ value: titleName, label: 'By name, A to Z' });
  const amount = amountField(coll);
  if (amount) {
    out.push({ value: `-${amount.name}`, label: `${amount.label}, highest first` });
    out.push({ value: amount.name, label: `${amount.label}, lowest first` });
  }
  return out;
}

/**
 * A report's or an export's query values (?shop=) as fields of a form: a
 * value named as a collection the person lists ("shop" for shops) is picked
 * from its rows. From and to are the range's, and a value the person's scope
 * fixes (a shopkeeper's shop) is not asked.
 */
export function inputFields(schema: SchemaDoc, names: string[] | undefined): FieldDoc[] {
  const scope = schema.me.scope || {};
  return (names || [])
    .filter((n) => n !== 'from' && n !== 'to' && scope[n] === undefined)
    .map((n) => {
      const to = [n, `${n}s`, `${n}es`, n.replace(/y$/, 'ies')].map((c) => collection(schema, c)).find((c) => c && c.can.list);
      return to
        ? { name: n, label: singularLabel(to.label), type: 'ref', to: to.name, optional: true }
        : { name: n, label: n.charAt(0).toUpperCase() + n.slice(1).replace(/_/g, ' '), type: 'text' };
    });
}

function singularLabel(label: string): string {
  if (/ies$/i.test(label)) return label.replace(/ies$/i, 'y');
  return label.replace(/s$/i, '');
}

/**
 * The role the person acts through on coll's rows: the first of their roles
 * any of its steps is theirs through. A shop's owner who is also a customer
 * keeps the shop's steps and not the customer's ("I have paid").
 */
export function actingRole(coll: CollectionDoc, me: MeDoc): string | undefined {
  const through = new Set<string>();
  for (const f of coll.flows || []) for (const t of f.transitions) for (const r of t.as || []) through.add(r);
  if (!through.size) return undefined;
  return (me.roles || []).find((r) => through.has(r));
}
