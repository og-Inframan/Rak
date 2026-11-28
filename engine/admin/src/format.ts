// How values read: money in the app's currency, times in its zone, names of
// fields and states as words.

import type { CollectionDoc, FieldDoc, Row } from './schema';

let zone = 'UTC';
let currency = 'INR';
const locale = 'en-IN';

export function setLocale(z: string, c: string) {
  zone = z || 'UTC';
  currency = c || 'INR';
  moneyFmt = null;
}

const WORDS: Record<string, string> = {
  id: 'ID',
  upi: 'UPI',
  utr: 'UTR',
  otp: 'OTP',
  mrp: 'MRP',
  cod: 'COD',
  url: 'URL',
  csv: 'CSV',
  sku: 'SKU',
  gst: 'GST',
  pdf: 'PDF',
};

/** "out_for_delivery" → "Out for delivery"; "upi_id" → "UPI ID". */
export function humanize(name: string): string {
  if (!name) return '';
  const parts = String(name)
    .replace(/([a-z])([A-Z])/g, '$1 $2')
    .split(/[_\-\s]+/)
    .filter(Boolean)
    .map((w) => WORDS[w.toLowerCase()] || w.toLowerCase());
  if (!parts.length) return '';
  const first = parts[0];
  parts[0] = first === first.toUpperCase() ? first : first.charAt(0).toUpperCase() + first.slice(1);
  return parts.join(' ');
}

let moneyFmt: Intl.NumberFormat | null = null;
let moneyFmtWhole: Intl.NumberFormat | null = null;

export function money(v: unknown): string {
  if (v === null || v === undefined || v === '') return '—';
  const n = Number(v);
  if (!Number.isFinite(n)) return String(v);
  if (!moneyFmt) {
    try {
      moneyFmt = new Intl.NumberFormat(locale, { style: 'currency', currency, minimumFractionDigits: 2, maximumFractionDigits: 2 });
      moneyFmtWhole = new Intl.NumberFormat(locale, { style: 'currency', currency, minimumFractionDigits: 0, maximumFractionDigits: 0 });
    } catch {
      moneyFmt = new Intl.NumberFormat(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
      moneyFmtWhole = new Intl.NumberFormat(locale, { maximumFractionDigits: 0 });
    }
  }
  return Number.isInteger(n) ? moneyFmtWhole!.format(n) : moneyFmt.format(n);
}

/** The currency's symbol ("₹"). */
export function currencySymbol(): string {
  try {
    const parts = new Intl.NumberFormat(locale, { style: 'currency', currency }).formatToParts(0);
    return parts.find((p) => p.type === 'currency')?.value || currency;
  } catch {
    return currency;
  }
}

export function number(v: unknown): string {
  if (v === null || v === undefined || v === '') return '—';
  const n = Number(v);
  return Number.isFinite(n) ? n.toLocaleString(locale) : String(v);
}

function toDate(v: unknown): Date | null {
  if (v === null || v === undefined || v === '') return null;
  const d = v instanceof Date ? v : new Date(String(v));
  return Number.isNaN(d.getTime()) ? null : d;
}

export function dateTime(v: unknown): string {
  const d = toDate(v);
  if (!d) return v ? String(v) : '—';
  return new Intl.DateTimeFormat(locale, {
    timeZone: zone,
    day: 'numeric',
    month: 'short',
    year: d.getFullYear() === new Date().getFullYear() ? undefined : 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  }).format(d);
}

export function timeOnly(v: unknown): string {
  const d = toDate(v);
  if (!d) return '—';
  return new Intl.DateTimeFormat(locale, { timeZone: zone, hour: 'numeric', minute: '2-digit' }).format(d);
}

/** "5 min ago", "2 h ago", else the date and time. */
export function ago(v: unknown, now = Date.now()): string {
  const d = toDate(v);
  if (!d) return '—';
  const s = Math.round((now - d.getTime()) / 1000);
  if (s < 0) return dateTime(d);
  if (s < 45) return 'just now';
  if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min ago`;
  if (s < 6 * 3600) return `${Math.round(s / 3600)} h ago`;
  return dateTime(d);
}

/** "07:00" → "7:00 am". */
export function timeOfDay(v: unknown): string {
  const m = /^(\d{1,2}):(\d{2})/.exec(String(v ?? ''));
  if (!m) return v ? String(v) : '—';
  const h = Number(m[1]);
  const suffix = h >= 12 ? 'pm' : 'am';
  const h12 = h % 12 === 0 ? 12 : h % 12;
  return `${h12}:${m[2]} ${suffix}`;
}

/** "+918171516616" → "+91 81715 16616". */
export function phone(v: unknown): string {
  const s = String(v ?? '');
  const m = /^\+91(\d{5})(\d{5})$/.exec(s);
  if (m) return `+91\u00a0${m[1]}\u00a0${m[2]}`; // kept on one line
  return s || '—';
}

/** Today in the app's zone, YYYY-MM-DD. */
export function today(offsetDays = 0): string {
  const d = new Date(Date.now() + offsetDays * 86400000);
  const parts = new Intl.DateTimeFormat('en-CA', { timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(d);
  const get = (t: string) => parts.find((p) => p.type === t)?.value || '';
  return `${get('year')}-${get('month')}-${get('day')}`;
}

/** A field's value as words, without what refs point at (see refs.ts). */
export function plain(field: Pick<FieldDoc, 'type' | 'values'> | undefined, v: unknown): string {
  if (v === null || v === undefined) return '—';
  const type = field?.type || '';
  switch (type) {
    case 'money':
      return money(v);
    case 'int':
    case 'count':
      return number(v);
    case 'bool':
      return v ? 'Yes' : 'No';
    case 'timestamp':
      return dateTime(v);
    case 'time_of_day':
      return timeOfDay(v);
    case 'phone':
      return phone(v);
    case 'enum':
      return v === '' ? '—' : humanize(String(v));
    default:
      if (typeof v === 'object') return '';
      return v === '' ? '—' : String(v);
  }
}

/** A guess at a value's type, for an engine that does not say it (a report's values, a computed value). */
export function guessType(name: string, v: unknown): string {
  const n = name.toLowerCase();
  if (typeof v === 'boolean') return 'bool';
  if (typeof v === 'number' || (typeof v === 'string' && v !== '' && !Number.isNaN(Number(v)) && /^-?\d/.test(v))) {
    if (/(^|_)(sales|total|amount|revenue|price|mrp|fee|cost|paid|due|collect|received|balance|spend|spent|income|value)(_|$)/.test(n)) return 'money';
    if (typeof v === 'number') return 'int';
  }
  if (/(^|_)(at|time|date|on)$/.test(n) && typeof v === 'string' && /^\d{4}-\d{2}-\d{2}T/.test(v)) return 'timestamp';
  if (/phone|whatsapp|mobile/.test(n)) return 'phone';
  return 'text';
}

/** The fields that name a row, best first. */
const TITLE_NAMES = ['name', 'title', 'label', 'customer_name', 'full_name', 'heading'];

/** The field that names a row of coll. */
export function titleField(coll: CollectionDoc): FieldDoc | undefined {
  const fs = coll.fields;
  return (
    fs.find((f) => f.type === 'sequence') ||
    TITLE_NAMES.map((n) => fs.find((f) => f.name === n)).find(Boolean) ||
    (coll.key && coll.key.length === 1 ? fs.find((f) => f.name === coll.key![0]) : undefined) ||
    fs.find((f) => f.type === 'text' && (f.max === undefined || f.max <= 120))
  );
}

/** A row's name, in its collection's words. */
export function titleOf(coll: CollectionDoc, row: Row): string {
  if (coll.singleton) return coll.label;
  const f = titleField(coll);
  const v = f ? row[f.name] : undefined;
  if (v !== undefined && v !== null && v !== '') {
    const s = plain(f, v);
    if (s && s !== '—') return s;
  }
  // The first non-empty short text.
  for (const g of coll.fields) {
    if (g.type === 'text' && typeof row[g.name] === 'string' && row[g.name]) return String(row[g.name]);
  }
  if (coll.singleton) return coll.label;
  return row.id !== undefined ? `${singular(coll.label)} ${row.id}` : singular(coll.label);
}

/** "Delivery areas" → "Delivery area"; "Categories" → "Category". */
export function singular(label: string): string {
  if (/ies$/i.test(label)) return label.replace(/ies$/i, 'y');
  if (/(ss|us)$/i.test(label)) return label;
  if (/(x|ch|sh|ss)es$/i.test(label)) return label.replace(/es$/i, '');
  if (/s$/i.test(label)) return label.replace(/s$/i, '');
  return label;
}

/** "Delivery areas" → "delivery areas"; "UPI ID" stays as it is. */
export function lowerFirst(s: string): string {
  if (!s || /^[A-Z]{2}/.test(s)) return s;
  return s.charAt(0).toLowerCase() + s.slice(1);
}
