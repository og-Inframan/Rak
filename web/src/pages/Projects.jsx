import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useAccount } from '../account/AccountContext.jsx';
import { createProject, listProjects } from '../api/rak.js';
import { Page } from '../components/Layout.jsx';
import Dialog from '../components/Dialog.jsx';
import Icon from '../components/Icon.jsx';
import IdeaCard from '../components/IdeaCard.jsx';
import { Badge, Button, ErrorNote, Skeleton } from '../components/ui.jsx';
import { displayURL, safeHref, timeAgo } from '../lib/format.js';
import { projectLimit } from '../lib/plans.js';
import { projectStatus } from '../lib/words.js';
import WhatsAppStrip from '../components/WhatsAppStrip.jsx';

const NAME_MAX = 80;

/**
 * The two ways into the planner's chat: an app the person has in mind, or
 * what they have, for the planner to suggest apps for. Either is only the
 * first words of the chat's first message, left in its box to finish.
 */
export const STARTS = [
  {
    key: 'want',
    title: 'An app I have in mind',
    hint: 'I want an app that…',
    prefix: 'I want an app that ',
    examples: ['takes cake orders', 'books appointments', 'keeps my members'],
  },
  {
    key: 'have',
    title: 'Ideas for what I have',
    hint: 'I have a…, and RAK suggests apps',
    prefix: 'I have a ',
    examples: ['tuition class', 'dairy', 'temple trust', 'kirana shop'],
  },
];

/**
 * For each example of what someone has, one idea of the kind the planner
 * offers: a problem in their place and an app RAK makes for it. A hint of
 * what comes after the first message, not a promise of what it will say.
 */
const HAVE_HINTS = {
  'tuition class': { problem: 'Parents call to ask which batch has room', app: 'Batch sign-ups, with seats left' },
  dairy: { problem: 'Milk orders come in by phone at 6 am', app: 'Daily milk orders, placed on their phones' },
  'temple trust': { problem: 'Donations are noted by hand in a register', app: 'Donations recorded, each with a receipt to print' },
  'kirana shop': { problem: 'Orders by phone get mixed up at the counter', app: 'Orders for pickup, with a UPI QR to pay' },
};

/** The chat's first words for a start and, where one was picked, an example. */
export function startingWords(start, example) {
  const s = STARTS.find((x) => x.key === start);
  if (!s) return '';
  return example ? `${s.prefix}${example}.` : s.prefix;
}

function NewProjectDialog({ open, onClose, initialStart = null }) {
  const navigate = useNavigate();
  const { reload: reloadAccount } = useAccount();
  const inputId = useId();
  const startName = useId();
  const input = useRef(null);
  const [name, setName] = useState('');
  const [start, setStart] = useState(initialStart);
  const [example, setExample] = useState(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (open) {
      setName('');
      setStart(initialStart);
      setExample(null);
      setError(null);
      setBusy(false);
    }
  }, [open, initialStart]);

  const submit = async (e) => {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) return;
    setBusy(true);
    setError(null);
    try {
      const project = await createProject(trimmed);
      reloadAccount();
      const draft = startingWords(start, example);
      navigate(`/projects/${encodeURIComponent(project.id)}`, draft ? { state: { draft } } : undefined);
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      busy={busy}
      title="New project"
      description="Give it a name. You'll describe the app to the planner next."
      initialFocus={input}
    >
      <form onSubmit={submit} className="stack">
        <label className="field" htmlFor={inputId}>
          <span className="field-label">Project name</span>
          <input
            id={inputId}
            ref={input}
            className="input"
            type="text"
            placeholder="e.g. Rosie's Bakery orders"
            maxLength={NAME_MAX}
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoComplete="off"
            required
          />
        </label>
        <fieldset className="starts">
          <legend className="field-label">How would you like to start?</legend>
          <div className="start-choices">
            {STARTS.map((s) => (
              <label key={s.key} className={`start-choice${start === s.key ? ' is-on' : ''}`}>
                <input
                  type="radio"
                  className="start-input"
                  name={startName}
                  value={s.key}
                  checked={start === s.key}
                  onChange={() => {
                    setStart(s.key);
                    setExample(null);
                  }}
                />
                <span className="start-title">{s.title}</span>
                <span className="start-hint">{s.hint}</span>
              </label>
            ))}
          </div>
          {start ? (
            <div className="start-examples" role="group" aria-label="For example">
              {STARTS.find((s) => s.key === start).examples.map((e) => (
                <button
                  key={e}
                  type="button"
                  className="start-example"
                  aria-pressed={example === e}
                  onClick={() => setExample((cur) => (cur === e ? null : e))}
                >
                  {e}
                </button>
              ))}
            </div>
          ) : null}
          {start === 'have' ? (
            <div className="start-ideas">
              <p className="start-ideas-lede">The planner answers with ideas like this, each a problem it would solve:</p>
              <IdeaCard key={example ?? 'none'} className="is-hint" {...HAVE_HINTS[example ?? 'tuition class']} />
            </div>
          ) : null}
          <p className="start-note">
            {start
              ? `Your chat begins “${example ? startingWords(start, example) : `${startingWords(start).trim()}…`}” Add your own words before you send it.`
              : 'Not sure what to build? Start from what you have, and the planner suggests apps that would help.'}
          </p>
        </fieldset>
        <ErrorNote error={error} compact />
        <div className="dialog-footer">
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!name.trim()}>
            Create project
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

function ProjectCard({ project }) {
  const status = projectStatus(project.status);
  const href = safeHref(project.live_url);
  return (
    <li className="project-card card">
      <div className="project-card-top">
        <h2 className="project-card-name">
          <Link to={`/projects/${encodeURIComponent(project.id)}`} className="stretched">
            {project.name}
          </Link>
        </h2>
        <Badge tone={status.tone} pulse={status.tone === 'progress'}>
          {status.label}
        </Badge>
      </div>
      {href ? (
        <a className="project-card-live" href={href} target="_blank" rel="noopener noreferrer">
          <Icon name="external" size={14} />
          <span>{displayURL(project.live_url)}</span>
        </a>
      ) : (
        <span className="project-card-live muted">Not live yet</span>
      )}
      {project.updated_at || project.created_at ? (
        <span className="project-card-meta">Updated {timeAgo(project.updated_at || project.created_at)}</span>
      ) : null}
    </li>
  );
}

function ProjectsSkeleton() {
  return (
    <ul className="project-grid" aria-label="Loading projects">
      {[0, 1, 2].map((i) => (
        <li key={i} className="project-card card">
          <Skeleton width="55%" height={18} />
          <Skeleton width="40%" height={12} />
          <Skeleton width="30%" height={12} />
        </li>
      ))}
    </ul>
  );
}

/** New project, held while the plan's apps are all made, saying why. */
function NewProjectButton({ limit, onClick, variant = 'primary', children = 'New project', describedBy }) {
  return (
    <Button variant={variant} icon={variant === 'primary' ? 'plus' : undefined} onClick={onClick} disabled={Boolean(limit)} aria-describedby={limit ? describedBy : undefined}>
      {children}
    </Button>
  );
}

export default function Projects() {
  const [params, setParams] = useSearchParams();
  const { account } = useAccount();
  const limit = projectLimit(account);
  const limitId = useId();
  const [projects, setProjects] = useState(null);
  const [error, setError] = useState(null);
  // Opened from the landing's "Start from what you have": the box opens on it.
  const [creating, setCreating] = useState(() => params.get('start') === 'have' && !limit);
  const [initialStart, setInitialStart] = useState(() => (params.get('start') === 'have' ? 'have' : null));

  useEffect(() => {
    if (params.has('start')) setParams({}, { replace: true });
  }, [params, setParams]);

  const startNew = (from = null) => {
    if (limit) return;
    setInitialStart(from);
    setCreating(true);
  };

  const load = useCallback(async () => {
    setError(null);
    try {
      setProjects(await listProjects());
    } catch (err) {
      setError(err);
    }
  }, []);

  useEffect(() => {
    document.title = 'Projects · RAK';
    load();
  }, [load]);

  return (
    <Page>
      <div className="page-head">
        <div>
          <h1>Projects</h1>
          <p className="muted">Each project is one app: its conversation, its plan and the app itself.</p>
        </div>
        <div className="page-head-action">
          <NewProjectButton limit={limit} describedBy={limitId} onClick={() => startNew()} />
          {limit ? (
            <p id={limitId} className="limit-note">
              {limit.words} {limit.upgrade ? <Link to="/account">{limit.upgrade}</Link> : null}
            </p>
          ) : null}
        </div>
      </div>

      <WhatsAppStrip />

      {error ? (
        <ErrorNote error={error} title="Your projects didn't load." onRetry={load} />
      ) : projects === null ? (
        <ProjectsSkeleton />
      ) : projects.length === 0 ? (
        <div className="empty card">
          <span className="empty-icon">
            <Icon name="spark" size={22} />
          </span>
          <h2>No projects yet</h2>
          <p className="muted">
            Start one and tell the planner what you need. It asks what it must know, then writes a plan for you to
            approve.
          </p>
          <div className="empty-actions">
            <NewProjectButton limit={limit} describedBy={limitId} onClick={() => startNew()} />
            <NewProjectButton limit={limit} describedBy={limitId} variant="ghost" onClick={() => startNew('have')}>
              Not sure? Start from what you have
            </NewProjectButton>
          </div>
        </div>
      ) : (
        <ul className="project-grid">
          {projects.map((project) => (
            <ProjectCard key={project.id} project={project} />
          ))}
        </ul>
      )}

      <NewProjectDialog open={creating} initialStart={initialStart} onClose={() => setCreating(false)} />
    </Page>
  );
}
