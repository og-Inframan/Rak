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
  /** what /api/me may also carry */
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
  /** proposed: the rows are the person's own (an owner field, or a profile). */
  own?: boolean;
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
  /** proposed: the transition's `when`, as the app.yaml writes it. */
  when?: string;
}

export interface NamedDoc {
  name: string;
}

export interface ReportDoc {
  name: string;
  values: string[];
  lists: string[];
  /** proposed: what the report may be asked for (?shop=). */
  input?: FieldDoc[];
  /** proposed: each value's type (int, money). */
  types?: Record<string, string>;
}

export interface ExportDoc {
  name: string;
  format: string;
  range: boolean;
  columns: string[];
  /** proposed: what the export may be asked for beside the range (?shop=). */
  input?: FieldDoc[];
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
