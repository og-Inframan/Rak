import { useEffect, useId, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { getAdminProject, getBuildEvents, getProjectBuilds, readConversation, retryConversation } from '../../api/admin.js';
import Dialog from '../../components/Dialog.jsx';
import Icon from '../../components/Icon.jsx';
import { BackLink } from '../../components/Layout.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { displayURL, safeHref, timeAgo } from '../../lib/format.js';
import { creditsWords, dayWords, planName, rupees } from '../../lib/plans.js';
import { stageLabel } from '../../lib/words.js';
import AdminAndroid from './AdminAndroid.jsx';
import AdminDataImport from './AdminDataImport.jsx';
import AdminDomains from './AdminDomains.jsx';
import AdminFirstBuildResume from './AdminFirstBuildResume.jsx';
import AdminPendingChange from './AdminPendingChange.jsx';
import AdminWalkthrough from './AdminWalkthrough.jsx';
import { AuditList } from './AdminAccount.jsx';
import { AdminError, useAdminRead } from './AdminBits.jsx';
import { backendOf, buildStatus, dollars, moveEnded, moveState, retryWords, secondsWords, stateOf, when } from './adminWords.js';
import InvestigationsCard from './Investigations.jsx';
import { MoveReport, moveWhen } from './AdminMoves.jsx';
import MoveDialog from './MoveDialog.jsx';
import RefreshBuildersDialog from './RefreshBuildersDialog.jsx';

function ProjectSkeleton() {
  return (
    <div className="stack" aria-busy="true" aria-label="Loading the project">
      <Skeleton width={280} height={30} />
      <Skeleton width="45%" height={14} />
      <div className="card">
        <Skeleton width="30%" height={16} />
        <Skeleton width="80%" height={12} />
        <Skeleton width="70%" height={12} />
      </div>
    </div>
  );
}

/** A build's stages, read when they are asked for. */
function Stages({ projectId, buildId }) {
  const [events, setEvents] = useState(null);
  const [error, setError] = useState(null);
  const load = async () => {
    setError(null);
    try {
      setEvents(await getBuildEvents(projectId, buildId));
    } catch (err) {
      setError(err);
    }
  };
  useEffect(() => {
    load();
    // Read once, as it is opened.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [projectId, buildId]);
  if (error) return <ErrorNote error={error} compact onRetry={load} />;
  if (!events) return <Skeleton width="60%" height={12} />;
  if (!events.length) return <p className="muted small">No stages written yet.</p>;
  return (
    <ol className="admin-stages">
      {events.map((e) => (
        <li key={e.id}>
          <span className="admin-stage-when">{when(e.at)}</span>
          <span className="admin-stage-name">{stageLabel(e.stage)}</span>
          <span>{e.message}</span>
        </li>
      ))}
    </ol>
  );
}

/** One build: what it built, how it went, how long, what it cost and was charged, its run and pull request, why it failed. */
export function BuildRow({ b, projectId, withProject = false }) {
  const [open, setOpen] = useState(false);
  const status = buildStatus(b.status);
  const run = safeHref(b.run_url);
  const pr = safeHref(b.pr_url);
  const active = b.status === 'running' || b.status === 'queued';
  return (
    <li className="admin-row card admin-build">
      <div className="admin-who">
        {withProject ? (
          <Link className="admin-name" to={`/admin/projects/${b.project_id}`}>
            {b.project?.name || 'A project'}
          </Link>
        ) : (
          <strong className="admin-name">{b.title}</strong>
        )}
        <span className="admin-email">
          {withProject ? `${b.title} · ` : ''}
          {b.background ? 'Begun before Build it · ' : ''}
          {b.attempt > 1 ? `Try ${b.attempt} · ` : ''}
          {active ? stageLabel(b.stage) : when(b.finished_at || b.created_at)}
          {withProject && b.owner ? (
            <>
              {' · '}
              <Link to={`/admin/accounts/${b.owner.id}`}>{b.owner.name || b.owner.email}</Link>
            </>
          ) : null}
        </span>
      </div>
      <dl className="admin-facts">
        <div>
          <dt>Status</dt>
          <dd>
            <Badge tone={status.tone} pulse={b.status === 'running'}>
              {status.label}
            </Badge>
          </dd>
        </div>
        <div>
          <dt>Started</dt>
          <dd>{b.started_at ? timeAgo(b.started_at) : 'Not yet'}</dd>
        </div>
        <div>
          <dt>{active ? 'For' : 'Took'}</dt>
          <dd>{b.duration_seconds != null ? secondsWords(b.duration_seconds) : '—'}</dd>
        </div>
        <div>
          <dt>Credits</dt>
          <dd>{creditsWords(b.credits)}</dd>
        </div>
        <div>
          <dt>Cost</dt>
          <dd>
            {dollars(b.cost_micros)} <span className="admin-until">≈ {rupees(b.cost_paise)}</span>
          </dd>
        </div>
      </dl>
      {b.status === 'failed' ? <p className="admin-reason">{b.error || 'No reason recorded.'}</p> : null}
      <div className="admin-actions">
        {run ? (
          <a className="btn btn-ghost btn-sm" href={run} target="_blank" rel="noopener noreferrer">
            <span>Inframan run</span>
            <Icon name="external" size={14} />
          </a>
        ) : b.run_id ? (
          <span className="admin-mono admin-dim admin-id">{b.run_id}</span>
        ) : null}
        {pr ? (
          <a className="btn btn-ghost btn-sm" href={pr} target="_blank" rel="noopener noreferrer">
            <span>Pull request #{b.pr_number}</span>
            <Icon name="external" size={14} />
          </a>
        ) : null}
        <button type="button" className="disclosure" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
          <span>{open ? 'Hide stages' : 'Stages'}</span>
        </button>
      </div>
      {open ? <Stages projectId={projectId ?? b.project_id} buildId={b.id} /> : null}
    </li>
  );
}

/**
 * The conversation's messages as the admin reads them, oldest first, each
 * retry's line after the last message there was as it began: "Retried by
 * <operator> at <time>" (or by the customer). A message a retry replaced is
 * marked Replaced: the customer no longer sees it.
 */
export function conversationLines(messages = [], retries = []) {
  const lines = messages.map((m) => ({ key: `m-${m.id}`, message: m }));
  const marks = [...retries].sort((a, b) => a.after_message_id - b.after_message_id || a.id - b.id);
  for (const r of marks) {
    let at = -1;
    lines.forEach((line, i) => {
      if (line.message && line.message.id <= r.after_message_id) at = i;
    });
    // After the retry's own earlier lines of the same place, in order.
    while (at + 1 < lines.length && lines[at + 1].retry) at += 1;
    lines.splice(at + 1, 0, { key: `r-${r.id}`, retry: r });
  }
  return lines;
}

function whoSaid(m) {
  if (m.role === 'user') return 'Customer';
  if (m.role === 'assistant') return 'Planner';
  if (m.role === 'tool') return 'Planner’s step';
  return 'RAK';
}

/**
 * The customer's conversation: their own words, shown only after a reason
 * is given, which the audit log keeps first; RAK shows nothing it could not
 * record. Its last message can be asked again, on the customer's behalf
 * (api/internal/web/retry.go): RAK pays, the reason is kept with who asked,
 * and the customer sees the new answer as any other.
 */
function ConversationDialog({ open, project, onClose, onRead }) {
  const reasonId = useId();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [convo, setConvo] = useState(null);
  // The retry being streamed: its words as they come, and what came of it.
  const [retry, setRetry] = useState(null); // {text, status: 'asking' | 'streaming' | 'error', error}
  const [retryError, setRetryError] = useState(null);
  useEffect(() => {
    if (open) {
      setReason('');
      setError(null);
      setConvo(null);
      setBusy(false);
      setRetry(null);
      setRetryError(null);
    }
  }, [open]);

  const valid = reason.trim().length >= 3;
  const read = async () => {
    const got = await readConversation(project.id, reason.trim());
    setConvo(got);
    onRead?.();
  };
  const submit = async (e) => {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    setError(null);
    try {
      await read();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const askAgain = async () => {
    const last = convo?.retry;
    if (!last?.allowed || retry) return;
    setRetryError(null);
    setRetry({ text: '', status: 'asking' });
    let failed = null;
    try {
      const { outcome } = await retryConversation(project.id, last.message_id, reason.trim(), {
        onRetry: () => setRetry((r) => (r ? { ...r, status: 'streaming' } : r)),
        onText: (delta) => setRetry((r) => (r ? { ...r, text: r.text + delta } : r)),
        onError: (err) => {
          failed = err;
        },
      });
      if (outcome !== 'done') failed = failed ?? 'The planner’s answer ended before it was done. Read the conversation again.';
      // Read again with the same reason: the new answer in its place, the
      // one it replaced marked.
      await read();
    } catch (err) {
      failed = failed ?? err;
    }
    setRetry(null);
    if (failed) setRetryError(failed);
  };

  const lines = convo ? conversationLines(convo.messages, convo.retries ?? []) : [];
  const last = convo?.retry ?? null;

  return (
    <Dialog
      open={open}
      onClose={onClose}
      busy={busy || Boolean(retry)}
      title={convo ? `${project.name}: the conversation` : 'Read the conversation?'}
      description={
        convo
          ? 'The customer’s own words. Your reading is in the audit log.'
          : 'These are the customer’s own words. Say why you need them: your reason, and that you read it, are kept in the audit log.'
      }
      className="admin-convo-dialog"
    >
      {convo ? (
        <div className="stack">
          {convo.cut ? <p className="muted small">The newest {convo.messages.length} messages.</p> : null}
          {lines.length ? (
            <ol className="admin-convo" aria-label="Messages">
              {lines.map((line) =>
                line.retry ? (
                  <li key={line.key} className="admin-convo-retry">
                    <Icon name="retry" size={14} />
                    <span>{retryWords(line.retry)}</span>
                  </li>
                ) : (
                  <li
                    key={line.key}
                    className={`admin-convo-msg is-${line.message.role}${line.message.replaced_at ? ' is-replaced' : ''}`}
                  >
                    <span className="admin-convo-who">
                      {whoSaid(line.message)}
                      {' · '}
                      {when(line.message.created_at)}
                      {line.message.via_whatsapp ? ' · on WhatsApp' : ''}
                      {line.message.replaced_at ? (
                        <span className="admin-convo-replaced">Replaced: the customer no longer sees it</span>
                      ) : null}
                    </span>
                    <span className="admin-convo-text">{line.message.text}</span>
                  </li>
                ),
              )}
              {retry ? (
                <li className="admin-convo-msg is-assistant is-streaming" aria-busy="true">
                  <span className="admin-convo-who">Planner · answering again</span>
                  <span className="admin-convo-text">
                    {retry.text || (retry.status === 'asking' ? 'Asking the planner again…' : 'Thinking…')}
                  </span>
                </li>
              ) : null}
            </ol>
          ) : (
            <p className="muted">No messages.</p>
          )}
          {last && !retry ? (
            last.allowed ? (
              <div className="admin-convo-again">
                <p className="muted small">
                  Retry asks the planner again for its answer to the customer’s last message, on their behalf: RAK pays,
                  not the customer, and they see the new answer in the old one’s place. Your reason is kept with your name.
                </p>
                <Button variant="secondary" size="sm" icon="retry" onClick={askAgain}>
                  Retry the last message
                </Button>
              </div>
            ) : last.reason ? (
              <p className="muted small">{last.reason}</p>
            ) : null
          ) : null}
          <ErrorNote error={retryError} compact />
          <div className="dialog-footer">
            <Button variant="secondary" onClick={onClose} disabled={Boolean(retry)}>
              Close
            </Button>
          </div>
        </div>
      ) : (
        <form className="stack" onSubmit={submit}>
          <label className="field" htmlFor={reasonId}>
            <span className="field-label">Why are you reading it?</span>
            <input
              id={reasonId}
              className="input"
              type="text"
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder="The customer wrote that the planner stopped"
              required
            />
          </label>
          <ErrorNote error={error} compact />
          <div className="dialog-footer">
            <Button variant="ghost" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" busy={busy} disabled={!valid}>
              Show conversation
            </Button>
          </div>
        </form>
      )}
    </Dialog>
  );
}

function galleryWords(g) {
  if (!g) return null;
  if (g.hidden) return { label: 'Hidden from the gallery', tone: 'err' };
  if (g.shown) return { label: 'On the wall', tone: 'ok' };
  if (g.live) return { label: 'Not shown: a paid plan', tone: 'neutral' };
  return { label: 'Not live', tone: 'neutral' };
}

/** A project's builds, newest first, with older ones a page at a time. */
function Builds({ projectId, first, firstMore }) {
  const [builds, setBuilds] = useState(first);
  const [more, setMore] = useState(firstMore);
  const [page, setPage] = useState(1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  useEffect(() => {
    setBuilds(first);
    setMore(firstMore);
    setPage(1);
  }, [first, firstMore]);
  const loadMore = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await getProjectBuilds(projectId, page + 1);
      setBuilds((list) => [...list, ...(next?.builds ?? [])]);
      setMore(Boolean(next?.has_more));
      setPage((n) => n + 1);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };
  if (!builds.length) return <p className="muted">Nothing built yet.</p>;
  return (
    <>
      <ul className="admin-list" aria-label="Builds">
        {builds.map((b) => (
          <BuildRow key={b.id} b={b} projectId={projectId} />
        ))}
      </ul>
      <ErrorNote error={error} compact />
      {more ? (
        <Button variant="ghost" size="sm" busy={busy} onClick={loadMore}>
          Show older builds
        </Button>
      ) : null}
    </>
  );
}

/**
 * What serves the app's API, and its move onto rak-engine: Move to the
 * engine where it runs a Go backend and no move is under way, and the newest
 * move with its report.
 */
function EngineCard({ project, onMove }) {
  const [showReport, setShowReport] = useState(false);
  const backend = backendOf(project.backend);
  const move = project.move;
  const open = move && !moveEnded(move);
  const state = move ? moveState(move.state) : null;
  return (
    <Card aria-label="Its backend">
      <h2 className="card-title">Its backend</h2>
      <p>
        <Badge tone={backend.tone}>{backend.label}</Badge>{' '}
        <span className="muted small">
          {project.backend === 'go'
            ? 'A Go backend the builder wrote.'
            : project.backend === 'engine'
              ? 'backend/app.yaml, run by rak-engine.'
              : 'The app has no server.'}
        </span>
      </p>
      {move ? (
        <div className="stack">
          <p>
            <Badge tone={state.tone} pulse={move.state === 'running'}>
              {state.label}
            </Badge>{' '}
            <span className="admin-move-meta">{moveWhen(move)}</span>
          </p>
          {move.reason ? <p className="admin-move-meta">Why: {move.reason}</p> : null}
          {move.error ? <p className="admin-reason">{move.error}</p> : null}
          {move.state !== 'queued' ? (
            <button type="button" className="disclosure" aria-expanded={showReport} onClick={() => setShowReport((v) => !v)}>
              <Icon name="chevronDown" size={16} className={showReport ? 'rot-180' : ''} />
              <span>{showReport ? 'Hide the report' : 'The move’s report'}</span>
            </button>
          ) : null}
          {showReport ? <MoveReport move={move} /> : null}
        </div>
      ) : null}
      <div className="admin-actions">
        {project.backend === 'go' && !open ? (
          <Button variant="primary" size="sm" icon="rocket" onClick={onMove}>
            Move to the engine
          </Button>
        ) : null}
        {move ? (
          <Link className="btn btn-ghost btn-sm" to="/admin/migrations">
            <span>Every move</span>
          </Link>
        ) : null}
      </div>
    </Card>
  );
}

/**
 * One project, for an admin: whose it is and on what plan, where it is, the
 * spec it was built from, every build with what it cost, its place in the
 * gallery, and how much its conversation holds. The conversation itself is
 * behind Show conversation, for a reason the audit log keeps. Builds are the
 * orchestrator's: this page starts and stops none.
 */
export default function AdminProject() {
  const { projectId } = useParams();
  const [reading, setReading] = useState(false);
  const [moving, setMoving] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [showSpec, setShowSpec] = useState(false);
  const { data, error, loading, reload } = useAdminRead((signal) => getAdminProject(projectId, { signal }), [projectId]);

  useEffect(() => {
    document.title = `${data?.project?.name || 'A project'} · RAK admin`;
  }, [data]);

  if (error) {
    return (
      <>
        <BackLink to="/admin/projects">Projects</BackLink>
        <AdminError error={error} title="This project didn’t load." onRetry={reload} />
      </>
    );
  }
  if (loading && !data) return <ProjectSkeleton />;
  if (!data) return null;

  const p = data.project;
  const state = stateOf(p.state);
  const live = safeHref(p.live_url);
  // The project's apps besides its main one (docs/plans/several-apps.md), each
  // at its own address once a release gives it one.
  const otherApps = Array.isArray(p.apps) ? p.apps.filter((a) => a && typeof a.name === 'string' && a.name) : [];
  const repo = safeHref(p.repo_url);
  const gallery = galleryWords(data.gallery);
  const convo = data.conversation ?? {};
  return (
    <>
      <BackLink to="/admin/projects">Projects</BackLink>
      <div className="admin-head">
        <div>
          <h1>{p.name}</h1>
          <p className="muted">
            <Link to={`/admin/accounts/${p.owner?.id}`}>{p.owner?.name || p.owner?.email}</Link> · {planName(p.owner?.plan)}
            {p.owner?.plan_until ? ` until ${dayWords(p.owner.plan_until)}` : ''}
          </p>
        </div>
        <div className="admin-head-tools">
          <Badge tone={state.tone} pulse={p.state === 'building'}>
            {state.label}
          </Badge>
          {gallery ? (
            <Link to="/admin/gallery" className="admin-badge-link">
              <Badge tone={gallery.tone}>{gallery.label}</Badge>
            </Link>
          ) : null}
        </div>
      </div>

      <div className="admin-grid">
        <Card aria-label="Where it is">
          <h2 className="card-title">Where it is</h2>
          <dl className="admin-facts admin-facts-stack">
            <div>
              <dt>Address</dt>
              <dd>
                {live ? (
                  <a className="admin-address" href={live} target="_blank" rel="noopener noreferrer">
                    {displayURL(p.live_url)}
                  </a>
                ) : (
                  <span className="admin-dim">Not live yet</span>
                )}
              </dd>
            </div>
            {otherApps.map((a) => {
              const href = safeHref(a.url);
              return (
                <div key={a.name}>
                  <dt>{a.title || a.name}</dt>
                  <dd>
                    {href ? (
                      <a className="admin-address" href={href} target="_blank" rel="noopener noreferrer">
                        {displayURL(a.url)}
                      </a>
                    ) : (
                      <span className="admin-dim">Live with the next release</span>
                    )}
                  </dd>
                </div>
              );
            })}
            <div>
              <dt>Repository</dt>
              <dd>
                {repo ? (
                  <a className="admin-address" href={repo} target="_blank" rel="noopener noreferrer">
                    {displayURL(p.repo_url)}
                  </a>
                ) : (
                  <span className="admin-dim">Not made yet</span>
                )}
              </dd>
            </div>
            <div>
              <dt>Started</dt>
              <dd>{dayWords(p.created_at)}</dd>
            </div>
            <div>
              <dt>Last active</dt>
              <dd>{timeAgo(p.active_at)}</dd>
            </div>
            <div>
              <dt>Backend</dt>
              <dd>{backendOf(p.backend).label}</dd>
            </div>
            <div>
              <dt>Builds cost</dt>
              <dd>
                {dollars(p.cost_micros)} <span className="admin-until">≈ {rupees(data.cost_paise)}</span>
              </dd>
            </div>
          </dl>
          {p.state === 'failed' && p.error ? <p className="admin-reason">{p.error}</p> : null}
        </Card>
        <Card aria-label="The conversation">
          <h2 className="card-title">The conversation</h2>
          <p>
            {convo.messages ?? 0} message{convo.messages === 1 ? '' : 's'}, {convo.customer_messages ?? 0} from the customer, in{' '}
            {convo.conversations ?? 0} conversation{convo.conversations === 1 ? '' : 's'} with the planner.
          </p>
          <p className="muted small">The customer’s own words. Reading them is kept in the audit log, with why.</p>
          <div>
            <Button variant="secondary" size="sm" icon="lock" onClick={() => setReading(true)} disabled={!convo.messages}>
              Show conversation
            </Button>
          </div>
        </Card>
      </div>

      <AdminFirstBuildResume project={p} resume={data.first_build_resume} onResumed={reload} />
      <AdminPendingChange project={p} onAccepted={reload} />

      <EngineCard project={p} onMove={() => setMoving(true)} />
      {p.repo_url ? (
        <Card aria-label="Its builders">
          <h2 className="card-title">Its builders</h2>
          <p className="muted small">
            RAK brings the builders’ instructions and tools to the template’s before each build. Refresh them here for a project that
            isn’t building.
          </p>
          <div className="admin-actions">
            <Button variant="secondary" size="sm" icon="tool" onClick={() => setRefreshing(true)}>
              Refresh builders
            </Button>
          </div>
        </Card>
      ) : null}

      {p.repo_url ? <InvestigationsCard project={p} /> : null}
      {p.repo_url ? <AdminWalkthrough project={p} /> : null}

      {live ? <AdminAndroid projectId={p.id} /> : null}
      {live && p.backend === 'engine' ? <AdminDataImport projectId={p.id} /> : null}
      <AdminDomains projectId={p.id} />

      <Card aria-label="The spec">
        <h2 className="card-title">The spec</h2>
        {data.spec ? (
          <>
            <p>
              <strong>{data.spec.title}</strong> <span className="muted small">· version {data.spec.version} · {data.spec.status}</span>
            </p>
            <p className="muted">{data.spec.summary}</p>
            {data.spec.steps?.length ? (
              <ol className="admin-steps">
                {data.spec.steps.map((s, i) => (
                  <li key={i}>
                    <strong>{s.title}</strong>
                    {s.description ? <span className="muted"> — {s.description}</span> : null}
                  </li>
                ))}
              </ol>
            ) : null}
            <button type="button" className="disclosure" aria-expanded={showSpec} onClick={() => setShowSpec((v) => !v)}>
              <Icon name="chevronDown" size={16} className={showSpec ? 'rot-180' : ''} />
              <span>{showSpec ? 'Hide the whole spec' : 'The whole spec'}</span>
            </button>
            {showSpec ? <pre className="admin-spec">{data.spec.markdown}</pre> : null}
          </>
        ) : (
          <p className="muted">No spec proposed yet: the planner is still finding out what to build.</p>
        )}
      </Card>

      <Card aria-label="Builds">
        <h2 className="card-title">Builds</h2>
        <Builds projectId={p.id} first={data.builds ?? []} firstMore={Boolean(data.builds_more)} />
      </Card>

      {data.test_numbers?.length ? (
        <Card aria-label="Test phone numbers">
          <h2 className="card-title">Test phone numbers</h2>
          <ul className="admin-tests">
            {data.test_numbers.map((n) => (
              <li key={n.phone + n.created_at}>
                <span className="admin-mono">{n.phone}</span> <span className="muted small">added {dayWords(n.created_at)}</span>
              </li>
            ))}
          </ul>
        </Card>
      ) : null}

      <Card aria-label="Admin actions">
        <h2 className="card-title">What admins did</h2>
        <AuditList rows={data.audit} empty="No admin has acted on this project." allTo={`/admin/audit?project=${p.id}`} />
      </Card>

      <ConversationDialog open={reading} project={p} onClose={() => setReading(false)} onRead={reload} />
      <RefreshBuildersDialog open={refreshing} project={p} onClose={() => setRefreshing(false)} onRefreshed={reload} />
      <MoveDialog
        open={moving}
        project={p}
        onClose={() => setMoving(false)}
        onMoved={() => {
          setMoving(false);
          reload();
        }}
      />
    </>
  );
}
