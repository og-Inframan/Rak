import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { DOMAIN_STATES, PENDING_STATES, addDomain, checkDomain, domainProblem, getDomains, removeDomain, retryDomain } from '../../api/domains.js';
import Dialog from '../../components/Dialog.jsx';
import Icon from '../../components/Icon.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import '../../styles/domains.css';

/** How often the card reads its domains again while one of them is on its way. */
export const POLL_MS = 5000;

/** How often, while every domain on its way waits for its DNS record alone. */
export const DNS_POLL_MS = 15000;

/** How often the card reads its domains again, or 0 for not at all. */
export function pollEvery(domains) {
  const pending = (domains ?? []).filter((d) => PENDING_STATES.has(d.state));
  if (!pending.length) return 0;
  return pending.every((d) => d.state === 'dns') ? DNS_POLL_MS : POLL_MS;
}

/** What a domain's state says, a sentence for its owner. */
export const STATE_WORDS = {
  dns: 'Set the record below at your domain’s provider. RAK looks for it every half a minute.',
  issuing: 'Your domain points at RAK. Its HTTPS certificate is being issued: a minute or two.',
  connecting: 'Its certificate is ready. RAK is adding it to your app, which goes live with it in a few minutes.',
  live: 'Your app answers here, with HTTPS.',
  failed: 'Its certificate could not be issued.',
  removing: 'Being taken off your app.',
};

/** One of the project's apps as the card names it: the one at the project's own address by the project's name. */
export function appTitle(apps, name) {
  if (!name) return apps[0]?.title || 'Your app';
  const app = apps.find((a) => a.name === name);
  return app?.title || name;
}

function Kicker() {
  return (
    <span className="card-kicker">
      <Icon name="globe" size={14} />
      Domain
    </span>
  );
}

/** A value to copy, with its button: the record's name or its value. */
function CopyValue({ label, value }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return undefined;
    const t = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(t);
  }, [copied]);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };
  return (
    <div className="domain-record-row">
      <dt>{label}</dt>
      <dd>
        <span className="domain-mono">{value}</span>
        {typeof navigator !== 'undefined' && navigator.clipboard ? (
          <Button variant="ghost" size="sm" icon={copied ? 'check' : 'copy'} onClick={copy} aria-label={`Copy the ${label.toLowerCase()}: ${value}`}>
            {copied ? 'Copied' : 'Copy'}
          </Button>
        ) : null}
      </dd>
    </div>
  );
}

/** The DNS record to set for a domain: an A record at each address, or a CNAME. */
export function DnsRecord({ domain, record }) {
  if (!record) return null;
  return (
    <div className="domain-record">
      <p className="small">Add this record at the company you bought {domain} from:</p>
      {record.values.map((value, i) => (
        <dl key={value} className="domain-record-table" aria-label={`DNS record ${i + 1} for ${domain}`}>
          <div className="domain-record-row">
            <dt>Type</dt>
            <dd>
              <span className="domain-mono">{record.type}</span>
            </dd>
          </div>
          <CopyValue label="Name" value={domain} />
          <CopyValue label="Value" value={value} />
        </dl>
      ))}
      <ul className="domain-tips small muted">
        {record.values.length > 1 ? <li>Add every one of these records: each points at RAK.</li> : null}
        <li>
          If the name field wants only the start of the domain, type what comes before your main domain (shop for
          shop.example.com), or @ for the main domain itself.
        </li>
        <li>Remove any other A, AAAA or CNAME record of {domain}, and on Cloudflare set it to DNS only.</li>
        <li>A new record can take a few minutes, sometimes up to an hour, to be seen.</li>
      </ul>
    </div>
  );
}

function DomainRow({ d, apps, record, busy, onCheck, onRetry, onRemove }) {
  const state = DOMAIN_STATES[d.state] ?? DOMAIN_STATES.dns;
  const href = d.state === 'live' ? safeHref(d.url) : null;
  const several = apps.length > 1;
  return (
    <li className="domain-item">
      <div className="domain-item-head">
        {href ? (
          <a className="domain-name domain-mono" href={href} target="_blank" rel="noopener noreferrer">
            {displayURL(d.url)}
            <Icon name="external" size={14} />
          </a>
        ) : (
          <span className="domain-name domain-mono">{d.domain}</span>
        )}
        <Badge tone={state.tone} pulse={PENDING_STATES.has(d.state) && d.state !== 'dns'}>
          {state.label}
        </Badge>
      </div>
      {several ? <span className="small muted">For {appTitle(apps, d.app)}</span> : null}
      <p className="small">{STATE_WORDS[d.state]}</p>
      {d.error ? (
        <p className={`small domain-why${d.state === 'failed' ? ' is-error' : ''}`} role={d.state === 'failed' ? 'alert' : undefined}>
          {d.error}
        </p>
      ) : null}
      {d.state === 'dns' || d.state === 'failed' ? <DnsRecord domain={d.domain} record={record} /> : null}
      <div className="domain-actions">
        {d.state === 'dns' ? (
          <Button variant="secondary" size="sm" busy={busy === `check:${d.id}`} disabled={busy !== '' && busy !== `check:${d.id}`} onClick={() => onCheck(d)}>
            Check now
          </Button>
        ) : null}
        {d.state === 'failed' ? (
          <Button variant="secondary" size="sm" busy={busy === `retry:${d.id}`} disabled={busy !== '' && busy !== `retry:${d.id}`} onClick={() => onRetry(d)}>
            Try again
          </Button>
        ) : null}
        {d.state !== 'removing' ? (
          <Button variant="ghost" size="sm" disabled={busy !== ''} onClick={() => onRemove(d)}>
            Remove
          </Button>
        ) : null}
      </div>
    </li>
  );
}

/** Which of the project's apps a new domain is for, where it has more than one. */
function AppChoice({ apps, value, onChange, disabled }) {
  if (apps.length < 2) return null;
  return (
    <div className="domain-apps" role="group" aria-label="Which app">
      {apps.map((a) => (
        <button
          key={a.name || 'main'}
          type="button"
          className="seg"
          aria-pressed={a.name === value}
          disabled={disabled && a.name !== value}
          onClick={() => a.name !== value && onChange(a.name)}
        >
          {a.title || a.name || 'Your app'}
        </button>
      ))}
    </div>
  );
}

/** A plan without own domains: what has them. Any domain kept from a plan before is still shown. */
function Locked({ planName }) {
  return (
    <div className="domain-locked">
      <p className="muted small">
        <Icon name="lock" size={14} /> {planName || 'Go Live'} lets you serve your app at your own domain, like
        shop.example.com, with HTTPS, beside its RAK address.
      </p>
      <Link to="/pricing" className="domain-plan-link">
        See the plans
        <Icon name="arrowRight" size={14} />
      </Link>
    </div>
  );
}

/**
 * The project's own domains: each of its apps served at a domain its owner
 * has, beside its automatic address. Shown once the app is live. The owner
 * adds a domain, sets the DNS record the card shows, and RAK takes it from
 * there: the certificate, the app's file, its release. It is the project
 * page's Your own domain section; where there is nothing to show (the app
 * is not live, or own domains are not set up here and it has none),
 * `nothing` is shown: an element, or a function of why (`not_live` or
 * `not_set_up`) that gives one.
 */
export default function OwnDomain({ projectId, nothing = null }) {
  const titleId = useId();
  const fieldId = useId();
  const hintId = useId();
  const [card, setCard] = useState(null);
  const [loadError, setLoadError] = useState(null);
  const [app, setApp] = useState('');
  const [draft, setDraft] = useState('');
  const [fieldError, setFieldError] = useState(null);
  const [addError, setAddError] = useState(null);
  const [actionError, setActionError] = useState(null);
  const [busy, setBusy] = useState(''); // add, check:<id>, retry:<id>, remove
  const [removing, setRemoving] = useState(null);
  const shown = useRef(projectId);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const next = await getDomains(projectId);
      if (shown.current === projectId) setCard(next);
    } catch (err) {
      if (err?.status === 401) return;
      setLoadError(err);
    }
  }, [projectId]);

  useEffect(() => {
    shown.current = projectId;
    setCard(null);
    load();
  }, [load, projectId]);

  const every = pollEvery(card?.domains);
  useEffect(() => {
    if (!every) return undefined;
    const t = setInterval(() => {
      getDomains(projectId)
        .then((next) => shown.current === projectId && setCard(next))
        .catch(() => {});
    }, every);
    return () => clearInterval(t);
  }, [every, projectId]);

  if (loadError) {
    return (
      <Card className="domain-card" aria-labelledby={titleId}>
        <Kicker />
        <h2 id={titleId} className="card-title">
          Your own domain
        </h2>
        {/* Said quietly, not as an alert: the card is beside the page's work, not its point. */}
        <div className="domain-unloaded">
          <p className="muted small">Your domains didn’t load. {loadError?.message || ''}</p>
          <Button variant="ghost" size="sm" onClick={load}>
            Try again
          </Button>
        </div>
      </Card>
    );
  }
  if (!card) {
    return (
      <Card className="domain-card" aria-labelledby={titleId}>
        <Kicker />
        <h2 id={titleId} className="card-title">
          Your own domain
        </h2>
        <div className="stack" aria-busy="true" aria-label="Loading your domains">
          <Skeleton width="90%" height={14} />
          <Skeleton width="100%" height={44} radius={12} />
        </div>
      </Card>
    );
  }
  if (card.reason === 'not_live' || (card.reason === 'not_set_up' && card.domains.length === 0)) {
    return typeof nothing === 'function' ? nothing(card.reason) : nothing;
  }

  const apps = card.apps.length ? card.apps : [{ name: '', title: '', url: '' }];
  const forApp = card.domains.filter((d) => d.app === app);
  const full = card.maxPerApp > 0 && forApp.length >= card.maxPerApp;

  const submit = async (e) => {
    e.preventDefault();
    const problem = domainProblem(draft);
    setFieldError(problem);
    setAddError(null);
    if (problem) return;
    setBusy('add');
    try {
      const next = await addDomain(projectId, app, draft.trim());
      setCard(next);
      setDraft('');
    } catch (err) {
      if (err?.code === 'bad_domain' || err?.code === 'domain_added' || err?.code === 'domain_taken') setFieldError(err.message);
      else setAddError(err);
    } finally {
      setBusy('');
    }
  };

  const act = async (key, fn) => {
    setBusy(key);
    setActionError(null);
    try {
      setCard(await fn());
    } catch (err) {
      setActionError(err);
    } finally {
      setBusy('');
    }
  };

  const confirmRemove = async () => {
    const d = removing;
    setBusy('remove');
    setActionError(null);
    try {
      setCard(await removeDomain(projectId, d.id));
      setRemoving(null);
    } catch (err) {
      setActionError(err);
      setRemoving(null);
    } finally {
      setBusy('');
    }
  };

  return (
    <Card className="domain-card" aria-labelledby={titleId}>
      <Kicker />
      <h2 id={titleId} className="card-title">
        Your own domain
      </h2>
      {card.available ? (
        <p className="muted small">
          Serve {apps.length > 1 ? 'any of your apps' : 'your app'} at a domain you own, like shop.example.com. RAK gets it
          an HTTPS certificate, and the RAK address keeps working too.
        </p>
      ) : card.reason === 'plan' ? (
        <Locked planName={card.planName} />
      ) : (
        <p className="muted small">Own domains aren’t set up here yet.</p>
      )}

      {card.domains.length ? (
        <ul className="domain-list" aria-label="Your domains">
          {card.domains.map((d) => (
            <DomainRow
              key={d.id}
              d={d}
              apps={apps}
              record={card.record}
              busy={busy}
              onCheck={(x) => act(`check:${x.id}`, () => checkDomain(projectId, x.id))}
              onRetry={(x) => act(`retry:${x.id}`, () => retryDomain(projectId, x.id))}
              onRemove={(x) => setRemoving(x)}
            />
          ))}
        </ul>
      ) : null}
      {card.recordError && card.domains.some((d) => d.state === 'dns') ? <ErrorNote error={card.recordError} compact /> : null}
      <ErrorNote error={actionError} compact />

      {card.available ? (
        <form className="domain-add" onSubmit={submit} aria-label="A new domain">
          <AppChoice apps={apps} value={app} onChange={setApp} disabled={busy !== ''} />
          <label className="field-label" htmlFor={fieldId}>
            {apps.length > 1 ? `A domain for ${appTitle(apps, app)}` : 'Add a domain'}
          </label>
          <div className="domain-inline">
            <input
              id={fieldId}
              className="input domain-mono"
              type="text"
              inputMode="url"
              autoComplete="off"
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              placeholder="shop.example.com"
              value={draft}
              disabled={full}
              onChange={(e) => {
                setDraft(e.target.value);
                setFieldError(null);
              }}
              aria-describedby={hintId}
              aria-invalid={fieldError ? true : undefined}
            />
            <Button type="submit" variant="primary" busy={busy === 'add'} disabled={full || !draft.trim() || (busy !== '' && busy !== 'add')}>
              Add
            </Button>
          </div>
          <span id={hintId} className={`field-hint${fieldError ? ' is-error' : ''}`}>
            {fieldError ||
              (full
                ? `${appTitle(apps, app)} has ${card.maxPerApp} domains, the most it can: remove one to add another.`
                : 'A domain you own. Add www.shop.example.com too if people type it.')}
          </span>
          <ErrorNote error={addError} compact />
        </form>
      ) : null}

      <Dialog
        open={removing !== null}
        onClose={() => setRemoving(null)}
        busy={busy === 'remove'}
        title={removing ? `Remove ${removing.domain}?` : 'Remove the domain?'}
        description={
          removing
            ? `Your app stops answering at ${removing.domain} after its next release, in a few minutes. Its RAK address keeps working. Then remove the domain's record at its provider, or point it elsewhere.`
            : undefined
        }
        footer={
          <>
            <Button variant="ghost" onClick={() => setRemoving(null)} disabled={busy === 'remove'}>
              Keep it
            </Button>
            <Button variant="danger" onClick={confirmRemove} busy={busy === 'remove'}>
              Remove
            </Button>
          </>
        }
      />
    </Card>
  );
}
