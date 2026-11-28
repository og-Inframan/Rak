// The SchemaDoc /api/_schema answers (engine/core/schema.go), as the admin
// reads it. Fields marked "proposed" are not in schema.go yet: the admin uses
// them where the engine sends them and does without otherwise.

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
}

export interface MeDoc {
  signed_in: boolean;
  name: string;
  roles: string[];
  scope: Record<string, string>;
  profile?: string;
  /** proposed: whether the admin is for this person (a staff role). */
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
  /** proposed: the rows are the person's own (an owner field, or a profile). */
  own?: boolean;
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
  /** proposed: the transition's `when`, as the app.yaml writes it. */
  when?: string;
}

export interface NamedDoc {
  name: string;
  include?: { collection: string; fields: string[] }[];
}

export interface ReportDoc {
  name: string;
  values: string[];
  lists: string[];
  /** the query values it reads (?shop=) */
  input?: string[];
  /** each list's item keys */
  list_fields?: Record<string, string[]>;
  /** proposed: each value's type (int, money). */
  types?: Record<string, string>;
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
  /** proposed: what the person may do to this row, as the server decided. */
  _can?: RowCan;
};

export interface RowCan {
  update?: boolean;
  delete?: boolean;
  fields?: string[];
  /** flow -> the transitions open now */
  transitions?: Record<string, string[]>;
  actions?: string[];
}

export interface Page {
  items: Row[];
  next?: string;
}
