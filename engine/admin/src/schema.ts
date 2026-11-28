// The SchemaDoc /api/_schema answers (engine/core/schema.go), as the admin
// reads it. Every field here is the engine's; the few the admin does without
// where an older engine leaves them out are optional.

export interface SchemaDoc {
  app: string;
  timezone: string;
  currency: string;
  me: MeDoc;
  collections: CollectionDoc[];
  views: NamedDoc[];
  reports: ReportDoc[];
  exports: ExportDoc[];
  uploads: boolean;
  brand?: Record<string, string>;
  /** How a person signs in, and whether an admin PIN is set (never the PIN). */
  auth?: AuthDoc;
}

export interface AuthDoc {
  /** The ways to sign in the app turns on: phone_otp, google. */
  sign_in: string[];
  /** An admin PIN is set: the admin may be opened with it. */
  pin: boolean;
}

/** A value of an answer and its type: money, int, count, text, timestamp, bool, or ref (to its collection). */
export interface ValueDoc {
  name: string;
  type?: string;
  to?: string;
}

export interface MeDoc {
  signed_in: boolean;
  name: string;
  roles: string[];
  scope: Record<string, string>;
  profile?: string;
  /** The person keeps the app: one of their roles is a staff role (from staff, or one that manages data not its own). */
  staff?: boolean;
  /** what /api/me also carries: the signed-in user, and whether the admin PIN opened the request */
  user?: { id: string; name: string; email: string; phone: string } | null;
  pin?: boolean;
  phone?: string;
  email?: string;
}

export interface CollectionDoc {
  name: string;
  label: string;
  key?: string[];
  singleton?: boolean;
  fields: FieldDoc[];
  computed?: string[];
  can: CanDoc;
  filters?: string[];
  actions?: ActionDoc[];
  flows?: FlowDoc[];
  checkout?: boolean;
  expand?: string[];
  order?: string[];
  /** The ref field the rows are read with (order_items with their order): read only through it. */
  via?: string;
  /** What a checkout is sent, where checkout is true. */
  checkout_input?: CheckoutDoc;
  /** The rows are the person's own: the collection is owned by them, or their profile. */
  own?: boolean;
  /** The computed values, each with its type. */
  computed_types?: ValueDoc[];
}

export interface CheckoutDoc {
  fields: FieldDoc[];
  lines: string;
  product: string;
  max_qty?: number;
  totals?: string[];
  answer?: string[];
  item?: FieldDoc[];
}

export interface CanDoc {
  list: boolean;
  get: boolean;
  create: boolean;
  update: boolean;
  delete: boolean;
  fields?: string[];
}

export interface FieldDoc {
  name: string;
  label: string;
  type: string;
  required?: boolean;
  values?: string[];
  to?: string;
  by?: string;
  min?: number;
  max?: number;
  readonly?: boolean;
  default?: unknown;
  hint?: string;
  /** a number above this, not at it */
  min_exclusive?: number;
  /** a number or ref that may be empty (null) */
  optional?: boolean;
  /** a regular expression the value must match */
  pattern?: string;
}

export interface ActionDoc {
  name: string;
  label: string;
  input?: FieldDoc[];
  /** The row's fields the action sets (adjust_stock sets stock_count). */
  sets?: string[];
}

export interface FlowDoc {
  name: string;
  states: string[];
  transitions: TransitionDoc[];
}

export interface TransitionDoc {
  name: string;
  label: string;
  from?: string[];
  to: string;
  input?: FieldDoc[];
  /** the person's roles it is theirs through */
  as?: string[];
}

export interface NamedDoc {
  name: string;
  include?: { collection: string; fields: string[]; types?: ValueDoc[] }[];
}

export interface ReportDoc {
  name: string;
  values: string[];
  lists: string[];
  /** the query values it reads (?shop=) */
  input?: string[];
  /** each list's item keys */
  list_fields?: Record<string, string[]>;
  /** each value, with its type */
  value_types?: ValueDoc[];
  /** each list: the collection its items are rows of, the item field that names that row, and its fields' types */
  list_docs?: ReportListDoc[];
}

export interface ReportListDoc {
  name: string;
  from: string;
  key?: string;
  fields: ValueDoc[];
}

export interface ExportDoc {
  name: string;
  format: string;
  range: boolean;
  columns: string[];
  /** the query values it reads, from and to first where range */
  input?: string[];
  /** the longest range, in days */
  max_days?: number;
}

/** A row as the engine answers it. */
export type Row = Record<string, unknown> & {
  id?: string | number;
  /** What the person may do to this row now, as the engine decided each. */
  _can?: RowCan;
};

export interface RowCan {
  update: boolean;
  delete: boolean;
  /** "<flow>.<step>": the steps the engine would let the person take now (given nothing). */
  transitions: string[];
  actions: string[];
}

export interface Page {
  items: Row[];
  next?: string;
}
