import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { getVersions, goBackTo } from '../../api/versions.js';
import Dialog from '../../components/Dialog.jsx';
import Icon, { Spinner } from '../../components/Icon.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { timeAgo } from '../../lib/format.js';
import '../../styles/versions.css';

/** How often the card looks again while a going back runs. */
export const VERSIONS_POLL_MS = 5000;

/** How many versions the card shows before Show all. */
export const VERSIONS_SHOWN = 5;

/** The api's word for "wait for the build running now" (web/versions.go waitBuildWords). */
const BUSY_PREFIX = 'RAK is working on your app now.';

/**
 * The versions a going back to `target` undoes: every one newer than it that
 * is not undone already, newest first (the list is newest first).
 */
export function undoneBy(versions, target) {
  const at = versions.findIndex((v) => v.id === target.id);
  if (at < 0) return [];
  return versions.slice(0, at).filter((v) => !v.undone);
}

/** A version's title as the list says it. */
export function versionTitle(v) {
  if (v.kind === 'restore') return `Went back to ${v.restores ? `“${v.restores}”` : 'an earlier version'}`;
  if (v.kind === 'move') return 'Moved onto RAK’s new engine';
  return v.title || 'A version of your app';
}

/** Why a version can't be gone back to, where it is worth saying beside it. */
function whyNotShown(v) {
  if (v.live || v.undone || v.can_go_back || !v.why_not) return '';
  if (v.why_not.startsWith(BUSY_PREFIX)) return '';
  return v.why_not;
}

/**
 * The card's own reads that failed, said politely (role status): the
 * versions are beside the page's main work, never in its way.
 */
function LoadError({ error, title, onRetry }) {
  return (
    <div className="note note-err note-compact" role="status">
      <Icon name="alert" size={16} className="note-icon" />
      <div className="note-body">
        <strong className="note-title">{title}</strong>
        <span>{typeof error === 'string' ? error : error?.message}</span>
      </div>
      <Button variant="ghost" size="sm" onClick={onRetry} className="note-action">
        Try again
      </Button>
    </div>
  );
}

function When({ at }) {
  const d = at ? new Date(at) : null;
  if (!d || Number.isNaN(d.getTime())) return null;
  return (
    <time dateTime={d.toISOString()} title={d.toLocaleString()}>
      {timeAgo(at)}
    </time>
  );
}

function VersionRow({ version, onGoBack, disabled }) {
  const why = whyNotShown(version);
  return (
    <li className={`version${version.live ? ' is-live' : ''}${version.undone ? ' is-undone' : ''}`}>
      <div className="version-main">
        <span className="version-title">{versionTitle(version)}</span>
        <span className="version-meta">
          <When at={version.live_at} />
          {version.live ? <Badge tone="ok">Live now</Badge> : null}
          {version.undone ? <Badge tone="neutral">Undone</Badge> : null}
        </span>
        {why ? <span className="version-why">{why}</span> : null}
      </div>
      {version.can_go_back ? (
        <Button
          size="sm"
          variant="secondary"
          icon="arrowLeft"
          className="version-go"
          disabled={disabled}
          onClick={() => onGoBack(version)}
          aria-label={`Go back to ${versionTitle(version)}`}
        >
          Go back to this version
        </Button>
      ) : null}
    </li>
  );
}

/** Go back to this version?: what it does, in plain words, before it is done. */
function ConfirmGoBack({ target, versions, busy, error, onCancel, onConfirm }) {
  const goButton = useRef(null);
  const undone = target ? undoneBy(versions, target) : [];
  const shown = undone.slice(0, 3);
  const more = undone.length - shown.length;
  return (
    <Dialog
      open={Boolean(target)}
      onClose={onCancel}
      busy={busy}
      title="Go back to this version?"
      description={target ? `Your app goes back to “${versionTitle(target)}”.` : undefined}
      initialFocus={goButton}
    >
      {target ? (
        <div className="stack versions-confirm">
          {undone.length ? (
            <div>
              <p>
                {undone.length === 1 ? 'This is taken out of your app:' : `These ${undone.length} are taken out of your app:`}
              </p>
              <ul className="versions-undone">
                {shown.map((v) => (
                  <li key={v.id}>{versionTitle(v)}</li>
                ))}
                {more > 0 ? <li>and {more} more</li> : null}
              </ul>
            </div>
          ) : null}
          <p>
            Your data stays. Anything people saved with the features you go back past is kept, out of sight, and comes back
            if you build those features again.
          </p>
          <p className="muted small">It takes a few minutes, and your app keeps working meanwhile.</p>
          <ErrorNote error={error} compact />
          <div className="dialog-footer">
            <Button variant="ghost" onClick={onCancel} disabled={busy}>
              Cancel
            </Button>
            <Button ref={goButton} variant="primary" busy={busy} onClick={onConfirm}>
              Go back
            </Button>
          </div>
        </div>
      ) : null}
    </Dialog>
  );
}

/** What the newest going back came to, said at the top of the card. */
function RestoreState({ restore, live }) {
  if (!restore) return null;
  if (restore.status === 'running') {
    return (
      <div className="note note-info versions-state" role="status">
        <Spinner size={16} />
        <div className="note-body">
          <strong className="note-title">Going back to “{restore.to || 'an earlier version'}”</strong>
          <span>Your app keeps working while RAK does it. This takes a few minutes.</span>
        </div>
      </div>
    );
  }
  if (restore.status === 'failed' && restore.fresh) {
    return (
      <ErrorNote
        compact
        title={`Couldn’t go back to “${restore.to || 'an earlier version'}”`}
        error={restore.error || 'Your app is as it was.'}
      />
    );
  }
  if (restore.status === 'done' && restore.fresh) {
    return (
      <div className="note note-ok versions-state" role="status">
        <Icon name="check" size={16} className="note-icon" />
        <div className="note-body">
          <strong className="note-title">Your app is back to “{restore.to || live?.restores || 'the earlier version'}”</strong>
          <span>Data from the features after it is kept, but hidden.</span>
        </div>
      </div>
    );
  }
  return null;
}

/**
 * Versions: every step and change of the app that went live, newest first,
 * which is live now, and Go back to this version on the earlier ones. The
 * customer's own project's alone; every plan has it. Its own section of the
 * project (/projects/:id/versions) once the app is live.
 * `onChanged` is called once a going back has begun and once it has ended,
 * for the page to read the project again; `nothing` is shown in the card's
 * place while the app has no version yet.
 */
export default function Versions({ projectId, refreshKey = '', onChanged, nothing = null }) {
  const titleId = useId();
  const [answer, setAnswer] = useState(null);
  const [loadError, setLoadError] = useState(null);
  const [all, setAll] = useState(false);
  const [target, setTarget] = useState(null);
  const [busy, setBusy] = useState(false);
  const [goError, setGoError] = useState(null);
  // The going back this page saw run: what it came to is said once it ends.
  const watched = useRef('');
  const [fresh, setFresh] = useState('');
  const changed = useRef(onChanged);
  changed.current = onChanged;

  const load = useCallback(async () => {
    try {
      const next = await getVersions(projectId);
      setAnswer(next);
      setLoadError(null);
      const r = next.restore;
      if (r?.status === 'running') watched.current = r.id;
      else if (r && watched.current === r.id) {
        watched.current = '';
        setFresh(r.id);
        changed.current?.();
      }
    } catch (err) {
      if (err?.status === 401) return;
      setLoadError(err);
    }
  }, [projectId]);

  useEffect(() => {
    setAnswer(null);
    load();
  }, [load]);

  // The page's project moved on (a build began or ended): read again, quietly.
  const lastKey = useRef(refreshKey);
  useEffect(() => {
    if (lastKey.current === refreshKey) return;
    lastKey.current = refreshKey;
    load();
  }, [refreshKey, load]);

  const running = answer?.restore?.status === 'running';
  useEffect(() => {
    if (!running) return undefined;
    const timer = setInterval(load, VERSIONS_POLL_MS);
    return () => clearInterval(timer);
  }, [running, load]);

  const confirm = async () => {
    if (!target) return;
    setBusy(true);
    setGoError(null);
    try {
      await goBackTo(projectId, target.id);
      setTarget(null);
      await load();
      changed.current?.();
    } catch (err) {
      setGoError(err);
      if (err?.code === 'not_restorable' || err?.code === 'build_running') load();
    } finally {
      setBusy(false);
    }
  };

  if (!answer) {
    return (
      <Card className="versions-card" aria-labelledby={titleId}>
        <h2 id={titleId} className="card-title">
          Versions
        </h2>
        {loadError ? (
          <LoadError error={loadError} title="Your app’s versions didn’t load." onRetry={load} />
        ) : (
          <div className="stack" aria-hidden="true">
            <Skeleton width="70%" />
            <Skeleton width="55%" />
          </div>
        )}
      </Card>
    );
  }
  const { versions, busy: working } = answer;
  if (!versions.length) return nothing;
  const live = versions.find((v) => v.live);
  const shown = all ? versions : versions.slice(0, VERSIONS_SHOWN);
  const restore = answer.restore ? { ...answer.restore, fresh: answer.restore.id === fresh } : null;

  return (
    <Card className="versions-card" aria-labelledby={titleId}>
      <div>
        <h2 id={titleId} className="card-title">
          Versions
        </h2>
        <p className="card-sub">
          Each step and change of your app that went live. If something new isn’t right, go back to an earlier one.
        </p>
      </div>
      <RestoreState restore={restore} live={live} />
      {working && !running ? <p className="versions-wait muted small">{BUSY_PREFIX} You can go back once it is done.</p> : null}
      {loadError ? <LoadError error={loadError} title="This may be out of date." onRetry={load} /> : null}
      <ol className="versions-list">
        {shown.map((v) => (
          <VersionRow key={v.id} version={v} disabled={running || working} onGoBack={(t) => {
            setGoError(null);
            setTarget(t);
          }} />
        ))}
      </ol>
      {versions.length > VERSIONS_SHOWN ? (
        <button type="button" className="disclosure" aria-expanded={all} onClick={() => setAll((v) => !v)}>
          <Icon name="chevronDown" size={16} className={all ? 'rot-180' : ''} />
          {all ? 'Show fewer' : `Show all ${versions.length} versions`}
        </button>
      ) : null}
      <p className="versions-note muted small">
        Going back never deletes your data: what people saved with features you go back past is kept, but hidden.
      </p>
      <ConfirmGoBack
        target={target}
        versions={versions}
        busy={busy}
        error={goError}
        onCancel={() => setTarget(null)}
        onConfirm={confirm}
      />
    </Card>
  );
}
