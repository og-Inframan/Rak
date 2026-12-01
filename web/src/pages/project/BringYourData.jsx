import { useCallback, useEffect, useId, useRef, useState } from 'react';
import {
  adminImportsBase,
  downloadImportErrors,
  getImports,
  importsBase,
  saveImportPlan,
  startImport,
  undoImport,
  uploadImport,
} from '../../api/dataImport.js';
import Dialog from '../../components/Dialog.jsx';
import Icon from '../../components/Icon.jsx';
import { Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { saveBlob } from '../../lib/download.js';
import '../../styles/data-import.css';

// Bring your data (the api's internal/dataimport): a live app's owner brings their
// old app's records (customers, orders, bookings…) into it from files. Upload,
// match each file's columns to the app, see the first rows as they would land,
// import them in the background, and undo it all if it isn't right. RAK
// matches the columns itself, with no model: an import costs no credits.

/** The import's steps, as the card shows where it is. */
export const STEPS = ['Upload', 'Match columns', 'Import', 'Done'];

/** Where a status is among STEPS. */
export function stepOf(status) {
  switch (status) {
    case 'draft':
      return 1;
    case 'queued':
    case 'running':
      return 2;
    case 'done':
    case 'failed':
    case 'undoing':
    case 'undone':
      return 3;
    default:
      return 0;
  }
}

/** A collection's name as words: order_items is "Order items". */
export function words(name = '') {
  const s = String(name).replace(/[_-]+/g, ' ').trim();
  return s ? s[0].toUpperCase() + s.slice(1) : s;
}

/** The special targets a column may go to, beside the fields. */
export const PEOPLE = '_people';
const NOT_BROUGHT = '';

/** How many, in words: 1 row, 2 rows. */
export function count(n, one, many = `${one}s`) {
  const num = Number(n) || 0;
  return `${num.toLocaleString('en-IN')} ${num === 1 ? one : many}`;
}

/** The file sizes a person reads: 1.2 MB. */
function sizeWords(bytes) {
  if (bytes >= 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(bytes / 1024))} KB`;
}

/** The most files' bytes an upload may hold (the api's MaxUploadBytes). */
export const MAX_UPLOAD = 50 << 20;

/** How often a running import is read again. */
export const POLL_MS = 2000;

/**
 * The card, for a project's owner; `admin` is RAK's support doing it for a
 * customer, through the admin console's routes (each step on the audit log).
 */
export default function BringYourData({ projectId, admin = false, pollMs = POLL_MS }) {
  const base = admin ? adminImportsBase(projectId) : importsBase(projectId);
  const titleId = useId();
  const [state, setState] = useState(null); // {can_import, why, import}
  const [loadError, setLoadError] = useState(null);
  const [starting, setStarting] = useState(false); // a new upload asked for over a finished import

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      setState(await getImports(base));
    } catch (err) {
      if (err?.status === 401) return;
      setLoadError(err);
    }
  }, [base]);

  useEffect(() => {
    setState(null);
    setStarting(false);
    load();
  }, [load]);

  const imp = state?.import ?? null;
  const status = imp?.status ?? '';
  const active = status === 'queued' || status === 'running' || status === 'undoing';

  // A running import is read again until it is over.
  useEffect(() => {
    if (!active) return undefined;
    const t = setTimeout(load, pollMs);
    return () => clearTimeout(t);
  }, [active, state, load, pollMs]);

  const setImport = (next) => setState((s) => ({ ...(s ?? { can_import: true, why: '' }), import: next }));

  let body;
  if (loadError) {
    body = <ErrorNote error={loadError} title="Bringing your data in didn’t load." onRetry={load} compact />;
  } else if (!state) {
    body = (
      <div className="stack" aria-label="Loading">
        <Skeleton width="70%" height={14} />
        <Skeleton width="45%" height={14} />
      </div>
    );
  } else if (!imp || starting || status === 'undone') {
    body = state.can_import ? (
      <UploadStep base={base} admin={admin} after={status === 'undone' ? imp : null} onDraft={(d) => { setStarting(false); setImport(d); }} />
    ) : (
      <p className="note note-info">{state.why}</p>
    );
  } else if (status === 'draft') {
    body = <MatchStep base={base} imp={imp} onChange={setImport} onAgain={() => setStarting(true)} admin={admin} />;
  } else if (status === 'queued' || status === 'running') {
    body = <Progress imp={imp} />;
  } else {
    body = <Outcome base={base} imp={imp} onChange={setImport} onAgain={() => setStarting(true)} canImport={state.can_import} admin={admin} />;
  }

  return (
    <Card className="bring-data" aria-labelledby={titleId}>
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="download" size={14} />
          {admin ? 'For the customer' : 'Your old app’s records'}
        </span>
      </div>
      <h2 id={titleId} className="card-title">
        Bring your data
      </h2>
      {state && (state.can_import || imp) ? <Steps at={starting ? 0 : stepOf(status)} /> : null}
      {body}
    </Card>
  );
}

function Steps({ at }) {
  return (
    <ol className="import-steps" aria-label="Steps">
      {STEPS.map((s, i) => (
        <li key={s} className={i < at ? 'done' : i === at ? 'current' : ''} aria-current={i === at ? 'step' : undefined}>
          {s}
        </li>
      ))}
    </ol>
  );
}

function UploadStep({ base, admin, after, onDraft }) {
  const inputId = useId();
  const hintId = useId();
  const [files, setFiles] = useState([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const total = files.reduce((n, f) => n + (f.size || 0), 0);
  const tooBig = total > MAX_UPLOAD;

  const submit = async (e) => {
    e.preventDefault();
    if (!files.length || tooBig) return;
    setBusy(true);
    setError(null);
    try {
      onDraft(await uploadImport(base, files));
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="stack import-upload" onSubmit={submit} aria-label="Upload your files">
      {after?.result?.undo ? (
        <p className="note note-info" role="status">
          The last import was undone: {count(after.result.undo.deleted, 'record')} taken out
          {after.result.undo.restored ? `, ${count(after.result.undo.restored, 'record')} put back as they were` : ''}.
        </p>
      ) : null}
      <p className="muted small">
        {admin
          ? 'Upload the files the customer sent. RAK matches their columns to the app; you check them before anything is brought in.'
          : 'Bring your customers, orders, bookings and products from your old app. Upload its tables as files: RAK matches their columns to your app, and you check them before anything comes in. It costs no credits.'}
      </p>
      <details className="import-how">
        <summary>How to get your files</summary>
        <ul>
          <li>
            <strong>From Supabase</strong> (where a Rocket app keeps its data): open each table in the Table Editor and export it as
            CSV. Upload the CSV files, or a .zip of them.
          </li>
          <li>
            <strong>Your customers’ accounts</strong>: in Supabase’s SQL Editor run{' '}
            <code>select id, email, phone from auth.users</code> and download the result as CSV. People sign in again with their
            phone’s code or Google: passwords don’t come across.
          </li>
          <li>
            <strong>A spreadsheet</strong>: save each sheet as CSV (File → Download → CSV).
          </li>
          <li>JSON (a list of records) and a plain SQL dump’s COPY blocks are read too.</li>
        </ul>
      </details>
      <div className="field">
        <label className="field-label" htmlFor={inputId}>
          Your files
        </label>
        <input
          id={inputId}
          className="input import-file-input"
          type="file"
          multiple
          accept=".csv,.tsv,.txt,.json,.jsonl,.zip,.sql"
          aria-describedby={hintId}
          onChange={(e) => {
            setFiles(Array.from(e.target.files ?? []));
            setError(null);
          }}
        />
        <span id={hintId} className={`field-hint${tooBig ? ' is-error' : ''}`}>
          {files.length
            ? `${count(files.length, 'file')}, ${sizeWords(total)}${tooBig ? `: more than ${MAX_UPLOAD >> 20} MB. Zip them, or bring them in parts.` : ''}`
            : `CSV, a .zip of CSVs, JSON or a SQL dump; up to ${MAX_UPLOAD >> 20} MB in all.`}
        </span>
      </div>
      <ErrorNote error={error} compact />
      <div>
        <Button type="submit" variant="primary" busy={busy} disabled={!files.length || tooBig} icon="arrowUp">
          Upload and match
        </Button>
      </div>
    </form>
  );
}

/** A file's plan, from the import's plan. */
function planOf(imp, file) {
  return imp.plan?.files?.find((f) => f.file === file) ?? { file, collection: '', columns: [] };
}

function MatchStep({ base, imp, onChange, onAgain, admin }) {
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState(null);
  const [startError, setStartError] = useState(null);
  const [starting, setStarting] = useState(false);
  const asked = useRef(0);
  const preview = imp.preview ?? { files: [], ready: false };
  const schema = imp.plan?.schema ?? { collections: [] };

  const change = async (file, patch) => {
    const files = (imp.plan?.files ?? []).map((f) => (f.file === file ? { ...f, ...patch } : f));
    onChange({ ...imp, plan: { ...imp.plan, files } });
    const n = ++asked.current;
    setSaving(true);
    setError(null);
    try {
      const next = await saveImportPlan(base, imp.id, files);
      if (n === asked.current) onChange(next);
    } catch (err) {
      if (n === asked.current) setError(err);
    } finally {
      if (n === asked.current) setSaving(false);
    }
  };

  const start = async () => {
    setStarting(true);
    setStartError(null);
    try {
      onChange(await startImport(base, imp.id, imp.plan?.files ?? []));
    } catch (err) {
      setStartError(err);
    } finally {
      setStarting(false);
    }
  };

  const brought = preview.files.reduce((n, f) => n + (f.collection && f.collection !== PEOPLE ? f.brought : 0), 0);

  return (
    <div className="stack import-match">
      <p className="muted small">
        RAK matched each file’s columns to {admin ? 'the' : 'your'} app. Check where each goes, and what the first rows will look like.
      </p>
      {preview.files.map((f) => (
        <FileMatch key={f.file} preview={f} plan={planOf(imp, f.file)} schema={schema} onPatch={(p) => change(f.file, p)} />
      ))}
      <ErrorNote error={error} compact />
      <ErrorNote error={startError} compact />
      <div className="import-actions">
        <Button variant="primary" onClick={start} busy={starting} disabled={!preview.ready || saving} icon="check">
          {brought ? `Bring in ${count(brought, 'record')}` : 'Bring them in'}
        </Button>
        <Button variant="ghost" onClick={onAgain} disabled={starting}>
          Upload other files
        </Button>
        {saving ? <span className="muted small" role="status">Checking…</span> : null}
      </div>
      {!preview.ready ? <p className="muted small">Put right what is marked above first.</p> : null}
    </div>
  );
}

/** The fields of a collection a ref may name its rows by, beside its id in the files. */
function refWays(schema, to) {
  const c = schema.collections?.find((x) => x.name === to);
  const ways = [
    { value: 'source', label: 'Its id in the old app' },
    { value: '', label: 'Its id or key in this app' },
  ];
  for (const f of c?.fields ?? []) {
    if (['phone', 'email', 'slug'].includes(f.type) || f.unique) ways.push({ value: f.name, label: `Its ${words(f.name).toLowerCase()}` });
  }
  return ways;
}

function FileMatch({ preview, plan, schema, onPatch }) {
  const id = useId();
  const cols = plan.columns ?? [];
  const targets = preview.targets ?? [];
  const coll = plan.collection ?? '';
  const collection = schema.collections?.find((c) => c.name === coll);
  const setColumn = (column, patch) =>
    onPatch({ columns: cols.map((c) => (c.column === column ? { ...c, ...patch } : c)) });
  const errors = (preview.problems ?? []).filter((p) => p.level === 'error');
  const warnings = (preview.problems ?? []).filter((p) => p.level === 'warning');
  const infos = (preview.problems ?? []).filter((p) => p.level === 'info');
  const shownFields = targets.filter((t) => cols.some((c) => c.to === t.name) && !t.name.startsWith('_'));

  return (
    <section className="import-file" aria-labelledby={`${id}-name`}>
      <div className="import-file-head">
        <h3 id={`${id}-name`} className="import-file-name">
          {preview.file}
        </h3>
        <span className="muted small">{count(preview.rows, 'row')}</span>
      </div>
      <div className="field">
        <label className="field-label" htmlFor={`${id}-to`}>
          Its rows go to
        </label>
        <select
          id={`${id}-to`}
          className="input"
          value={coll}
          onChange={(e) => onPatch({ collection: e.target.value, key: '' })}
        >
          <option value={NOT_BROUGHT}>Nowhere: leave this file out</option>
          {schema.collections?.map((c) => (
            <option key={c.name} value={c.name}>
              {words(c.name)}
            </option>
          ))}
          <option value={PEOPLE}>Only to find the people other files name</option>
        </select>
      </div>

      {coll ? (
        <ul className="import-columns" aria-label={`Where ${preview.file}’s columns go`}>
          {preview.columns.map((c) => {
            const plan = cols.find((p) => p.column === c.column) ?? { column: c.column, to: '' };
            const t = targets.find((x) => x.name === plan.to);
            return (
              <li key={c.column} className="import-column">
                <div className="import-column-name">
                  <strong>{c.column}</strong>
                  {c.samples?.length ? <span className="muted small import-samples">{c.samples.join(' · ')}</span> : null}
                </div>
                <div className="import-column-to">
                  <label className="visually-hidden" htmlFor={`${id}-${c.column}`}>
                    Where {c.column} goes
                  </label>
                  <select
                    id={`${id}-${c.column}`}
                    className="input"
                    value={plan.to ?? ''}
                    onChange={(e) => setColumn(c.column, { to: e.target.value, ref_by: e.target.value === plan.to ? plan.ref_by : '' })}
                  >
                    <option value="">Not brought</option>
                    {targets.map((x) => (
                      <option key={x.name} value={x.name}>
                        {x.label}
                        {x.required ? ' (needed)' : ''}
                      </option>
                    ))}
                  </select>
                  {t?.type === 'ref' ? (
                    <select
                      className="input"
                      aria-label={`How ${c.column} names its ${words(t.to).toLowerCase()}`}
                      value={plan.ref_by ?? ''}
                      onChange={(e) => setColumn(c.column, { ref_by: e.target.value })}
                    >
                      {refWays(schema, t.to).map((w) => (
                        <option key={w.value} value={w.value}>
                          {w.label}
                        </option>
                      ))}
                    </select>
                  ) : null}
                  {t?.type === 'money' ? (
                    <label className="import-paise small">
                      <input
                        type="checkbox"
                        checked={Boolean(plan.paise)}
                        onChange={(e) => setColumn(c.column, { paise: e.target.checked })}
                      />{' '}
                      In paise
                    </label>
                  ) : null}
                </div>
              </li>
            );
          })}
        </ul>
      ) : null}

      {collection && !collection.profile && !(collection.key ?? []).length ? (
        <div className="field">
          <label className="field-label" htmlFor={`${id}-key`}>
            A row already in the app is
          </label>
          <select id={`${id}-key`} className="input" value={plan.key ?? ''} onChange={(e) => onPatch({ key: e.target.value })}>
            <option value="">Added again, as a new one</option>
            {collection.fields
              .filter((f) => f.type !== 'bool' && f.type !== 'user' && cols.some((c) => c.to === f.name))
              .map((f) => (
                <option key={f.name} value={f.name}>
                  Updated, where its {words(f.name).toLowerCase()} matches
                </option>
              ))}
          </select>
        </div>
      ) : null}

      {errors.map((p, i) => (
        <p key={`e${i}`} className="note note-err note-compact" role="alert">
          {p.text}
        </p>
      ))}
      {warnings.map((p, i) => (
        <p key={`w${i}`} className="note note-info import-warning">
          {p.text}
        </p>
      ))}
      {infos.map((p, i) => (
        <p key={`i${i}`} className="muted small">
          {p.text}
        </p>
      ))}

      {preview.sample?.length && shownFields.length ? (
        <div className="import-sample" role="region" aria-label={`The first rows of ${preview.file}, as they will land`} tabIndex={0}>
          <table>
            <thead>
              <tr>
                {shownFields.map((t) => (
                  <th key={t.name} scope="col">
                    {t.label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {preview.sample.map((row, i) => (
                <tr key={i}>
                  {shownFields.map((t) => (
                    <td key={t.name}>{row[t.name] ?? '—'}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
    </section>
  );
}

function Progress({ imp }) {
  const files = imp.result?.files ?? [];
  const rows = files.reduce((n, f) => n + f.rows, 0) || (imp.files ?? []).reduce((n, f) => n + (f.rows || 0), 0);
  const sent = files.reduce((n, f) => n + f.sent, 0);
  const pct = rows ? Math.round((sent / rows) * 100) : 0;
  return (
    <div className="stack" role="status" aria-live="polite">
      <p>{imp.status === 'queued' ? 'Starting the import…' : `Bringing your records in: ${count(sent, 'row')} of ${rows.toLocaleString('en-IN')}.`}</p>
      <div className="import-bar" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label="Imported">
        <span style={{ width: `${pct}%` }} />
      </div>
      <p className="muted small">You can leave this page: it goes on, and nothing your customers do is held up.</p>
    </div>
  );
}

function Outcome({ base, imp, onChange, onAgain, canImport, admin }) {
  const [confirm, setConfirm] = useState(false);
  const [undoing, setUndoing] = useState(false);
  const [undoError, setUndoError] = useState(null);
  const [downloadError, setDownloadError] = useState(null);
  const res = imp.result ?? { files: [], errors: [], refused: 0 };
  const made = res.files.reduce((n, f) => n + f.made, 0);
  const changed = res.files.reduce((n, f) => n + f.changed, 0);
  const stopped = imp.status === 'failed';
  // An import that stopped part of the way keeps what it brought until it
  // is undone, as one that finished does.
  const canUndo = (imp.status === 'done' || stopped) && made + changed > 0;

  const undo = async () => {
    setUndoing(true);
    setUndoError(null);
    try {
      onChange(await undoImport(base, imp.id));
      setConfirm(false);
    } catch (err) {
      setUndoError(err);
    } finally {
      setUndoing(false);
    }
  };

  const download = async () => {
    setDownloadError(null);
    try {
      saveBlob(await downloadImportErrors(base, imp.id), 'rows-not-brought.csv');
    } catch (err) {
      setDownloadError(err);
    }
  };

  if (imp.status === 'undoing') {
    return (
      <p className="note note-info" role="status" aria-live="polite">
        Undoing the import…
      </p>
    );
  }

  return (
    <div className="stack import-outcome">
      {stopped ? (
        <ErrorNote error={imp.error || 'The import stopped.'} title="The import stopped." compact />
      ) : (
        <p className="note note-ok" role="status">
          <Icon name="check" size={16} />
          <span>
            {count(made, 'record')} brought in{changed ? `, ${count(changed, 'record')} updated` : ''}
            {res.users_made ? `, ${count(res.users_made, 'person', 'people')} can now sign in` : ''}.
          </span>
        </p>
      )}
      {stopped && made + changed > 0 ? (
        <p className="small">
          {count(made + changed, 'record')} came in before it stopped. Undo them before you bring the same files again, or some
          may come in twice.
        </p>
      ) : null}
      {imp.undo_error ? <ErrorNote error={imp.undo_error} title="It could not be undone." compact /> : null}
      {res.files.length ? (
        <ul className="import-results" aria-label="Each file">
          {res.files.map((f) => (
            <li key={f.file}>
              <strong>{f.file}</strong> → {words(f.collection)}: {count(f.made, 'new', 'new')}
              {f.changed ? `, ${f.changed.toLocaleString('en-IN')} updated` : ''}
              {f.refused ? `, ${count(f.refused, 'row')} not brought` : ''}
            </li>
          ))}
        </ul>
      ) : null}
      {res.refused ? (
        <div className="stack import-refused">
          <p className="small">
            {count(res.refused, 'row')} {res.refused === 1 ? 'was' : 'were'} not brought. Download them with why, put them right, and
            upload them again.
          </p>
          <ul className="import-errors">
            {res.errors.slice(0, 5).map((e, i) => (
              <li key={i} className="small">
                {e.file}, row {e.row}: {e.error}
              </li>
            ))}
          </ul>
          <div>
            <Button variant="secondary" size="sm" icon="download" onClick={download}>
              Download the rows not brought
            </Button>
          </div>
          <ErrorNote error={downloadError} compact />
        </div>
      ) : null}
      <div className="import-actions">
        {canUndo ? (
          <Button variant="danger" onClick={() => setConfirm(true)} icon="retry">
            {stopped ? 'Undo what came in' : 'Undo this import'}
          </Button>
        ) : null}
        {canImport ? (
          <Button variant="ghost" onClick={onAgain}>
            {stopped ? 'Upload again' : 'Bring more data'}
          </Button>
        ) : null}
      </div>
      <Dialog
        open={confirm}
        title="Undo this import?"
        description={`The ${count(made, 'record')} it brought in are taken out of ${admin ? 'the' : 'your'} app, and the ${count(changed, 'record')} it updated are put back as they were.`}
        onClose={() => setConfirm(false)}
        busy={undoing}
        footer={
          <>
            <Button variant="ghost" onClick={() => setConfirm(false)} disabled={undoing}>
              Keep it
            </Button>
            <Button variant="danger" onClick={undo} busy={undoing}>
              Undo the import
            </Button>
          </>
        }
      >
        <p className="muted small">
          If people have made orders or bookings with the records it brought since, the undo is refused, so nothing of theirs is lost.
        </p>
        <ErrorNote error={undoError} compact />
      </Dialog>
    </div>
  );
}
