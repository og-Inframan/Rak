import { useCallback, useEffect, useRef, useState } from 'react';
import { getAdminAndroid, startAdminAndroidBuild } from '../../api/admin.js';
import Icon, { Spinner } from '../../components/Icon.jsx';
import { Badge, Button, ButtonLink, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { saveURL } from '../../lib/download.js';
import { displayURL, safeHref } from '../../lib/format.js';
import { AppPicker, BUILD_POLL_MS, KIND_WORDS, appWords, keptWords, sizeWords } from '../project/AndroidApp.jsx';

/** A failed build is said while it is news: a day. */
const FAILURE_SAID_MS = 24 * 60 * 60 * 1000;

/**
 * A live app's Android app, for an admin: its APK or AAB built for its owner,
 * whatever the owner's plan, and the file to download and send them. Each
 * build and download is kept in the audit log. Shown only for a live app. A
 * project of several apps has an Android app of each
 * (docs/plans/several-apps.md): the card picks which it shows.
 */
export default function AdminAndroid({ projectId }) {
  // The app whose Android app the card shows: '' the project's main app.
  const [which, setWhich] = useState('');
  // The app shown now: an answer of another (asked before a switch) is not shown.
  const shownApp = useRef('');
  // The api's last answer: while another app's is read, it stays, for the
  // apps to pick from, and app is null.
  const [answer, setAnswer] = useState(null);
  const app = answer && answer.app === which ? answer : null;
  const apps = answer?.apps ?? [];
  const [gone, setGone] = useState(false);
  const [loadError, setLoadError] = useState(null);
  const [busy, setBusy] = useState('');
  const [buildError, setBuildError] = useState(null);
  const [saved, setSaved] = useState('');
  // The builds this page started: each is saved once it is ready, if the
  // page is still here then.
  const wanted = useRef(new Set());

  /** Shows an answer of the app shown. */
  const show = useCallback((next) => {
    if ((next?.app ?? '') === shownApp.current) setAnswer(next);
  }, []);

  const pick = useCallback((name) => {
    shownApp.current = name;
    setWhich(name);
  }, []);

  useEffect(() => {
    shownApp.current = '';
    setWhich('');
    setAnswer(null);
  }, [projectId]);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      show(await getAdminAndroid(projectId, { app: which }));
    } catch (err) {
      if (shownApp.current !== which) return;
      // An api from before admin Android builds has no such route; an app
      // the project no longer has, its main app's instead.
      if (err?.status === 404 && which) pick('');
      else if (err?.status === 404) setGone(true);
      else setLoadError(err);
    }
  }, [projectId, which, show, pick]);

  useEffect(() => {
    setGone(false);
    setSaved('');
    setBuildError(null);
    load();
  }, [load]);

  const underWay =
    (app?.builds?.some((b) => b.status === 'building') ?? false) || app?.otherBuild?.status === 'building';
  useEffect(() => {
    if (!underWay) return undefined;
    let stopped = false;
    const timer = setInterval(() => {
      getAdminAndroid(projectId, { app: which })
        .then((next) => !stopped && show(next))
        .catch(() => {});
    }, BUILD_POLL_MS);
    return () => {
      stopped = true;
      clearInterval(timer);
    };
  }, [projectId, which, underWay, show]);

  useEffect(() => {
    for (const b of answer?.builds ?? []) {
      if (!wanted.current.has(b.id) || b.status === 'building') continue;
      wanted.current.delete(b.id);
      if (b.status === 'ready' && b.downloadUrl) {
        saveURL(b.downloadUrl, b.filename);
        setSaved(b.filename);
      }
    }
  }, [answer]);

  const build = async (kind) => {
    setBusy(kind);
    setBuildError(null);
    setSaved('');
    try {
      const out = await startAdminAndroidBuild(projectId, kind, { app: which });
      if (out.build.id && out.build.app === which) wanted.current.add(out.build.id);
      show(out.app);
    } catch (err) {
      setBuildError(err);
      load();
    } finally {
      setBusy('');
    }
  };

  const picker = <AppPicker apps={apps} value={which} onChange={pick} disabled={busy !== ''} />;
  const title = which ? appWords(apps, which) : '';

  if (gone) return null;
  if (loadError) {
    return (
      <Card aria-label="Android app">
        <h2 className="card-title">Android app</h2>
        {picker}
        <ErrorNote error={loadError} title="The Android app didn't load." onRetry={load} compact />
      </Card>
    );
  }
  if (!app) {
    return (
      <Card aria-label="Android app" aria-busy="true">
        {apps.length > 1 ? (
          <>
            <h2 className="card-title">Android app</h2>
            {picker}
          </>
        ) : (
          <Skeleton width="40%" height={20} />
        )}
        <Skeleton width="90%" height={14} />
        <Skeleton width="60%" height={40} radius={999} />
      </Card>
    );
  }
  if (!app.available) {
    let words = 'Its Android app can be built once the app is live.';
    if (app.reason === 'not_set_up') words = 'Android apps aren’t set up on this RAK.';
    else if (which) words = `${title}’s Android app can be built once it is live at its address, after the app’s next release.`;
    return (
      <Card aria-label="Android app">
        <h2 className="card-title">Android app</h2>
        {picker}
        <p className="muted small">{words}</p>
      </Card>
    );
  }

  const builds = app.builds ?? [];
  const buildingNow = builds.find((b) => b.status === 'building') ?? null;
  // The project builds one Android app at a time: this one waits for another's.
  const otherBuilding = app.otherBuild?.status === 'building' ? app.otherBuild : null;
  const address = apps.find((a) => a.name === which)?.url ?? '';
  const addressHref = safeHref(address);
  const files = builds.filter((b) => b.status === 'ready' && b.downloadUrl);
  const failures = builds.filter(
    (b) => b.status === 'failed' && b.error && Date.now() - new Date(b.finishedAt || b.createdAt).getTime() < FAILURE_SAID_MS,
  );
  const others = busy !== '' || buildingNow !== null;

  return (
    <Card aria-label="Android app">
      <h2 className="card-title">Android app</h2>
      {picker}
      <dl className="admin-facts admin-facts-stack">
        {which && addressHref ? (
          <div>
            <dt>Address</dt>
            <dd>
              <a className="admin-address" href={addressHref} target="_blank" rel="noopener noreferrer">
                {displayURL(address)}
              </a>
            </dd>
          </div>
        ) : null}
        <div>
          <dt>Package</dt>
          <dd className="admin-mono">{app.packageId}</dd>
        </div>
        <div>
          <dt>Name</dt>
          <dd>{app.launcherName || app.appName}</dd>
        </div>
        <div>
          <dt>Version</dt>
          <dd>
            {app.versionName} <span className="admin-dim">(code {app.versionCode})</span>
          </dd>
        </div>
        <div>
          <dt>Package name</dt>
          <dd>{app.locked ? <Badge tone="ok">Fixed</Badge> : <span className="admin-dim">Not fixed yet</span>}</dd>
        </div>
      </dl>
      <p className="muted small">
        Builds it as its owner would, whatever their plan, for you to send them the file.
        {app.locked ? '' : ' The first build makes its signing key and fixes the package name above for good.'} Each build
        and download is kept in the audit log.
      </p>
      <div className="admin-actions">
        <Button
          variant="primary"
          size="sm"
          icon="download"
          busy={busy === 'apk' || buildingNow?.kind === 'apk'}
          disabled={(others && busy !== 'apk') || otherBuilding !== null}
          onClick={() => build('apk')}
        >
          Build APK
        </Button>
        <Button
          variant="secondary"
          size="sm"
          icon="download"
          busy={busy === 'aab' || buildingNow?.kind === 'aab'}
          disabled={(others && busy !== 'aab') || otherBuilding !== null}
          onClick={() => build('aab')}
        >
          Build AAB
        </Button>
      </div>
      {otherBuilding && !buildingNow ? (
        <p className="android-building" role="status">
          <Spinner size={14} />
          <span>
            Building the Android app of {otherBuilding.app ? appWords(apps, otherBuilding.app) : 'the main app'} first: this
            one can be built once that’s done.
          </span>
        </p>
      ) : null}
      {buildingNow ? (
        <p className="android-building" role="status">
          <Spinner size={14} />
          <span>Building its {KIND_WORDS[buildingNow.kind]}… (about a minute)</span>
        </p>
      ) : saved ? (
        <p className="android-saved" role="status">
          <Icon name="check" size={14} />
          <span>
            Downloaded <span className="admin-mono">{saved}</span>.
          </span>
        </p>
      ) : null}
      {files.length ? (
        <ul className="android-files" aria-label="Its builds">
          {files.map((f) => (
            <li key={f.id}>
              <ButtonLink variant="ghost" size="sm" icon="download" href={f.downloadUrl} download={f.filename}>
                Download {KIND_WORDS[f.kind]} {f.versionName}
              </ButtonLink>
              <span className="muted small">
                {[sizeWords(f.size), keptWords(f.expiresAt) ? `kept ${keptWords(f.expiresAt)}` : ''].filter(Boolean).join(' · ')}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      {failures.map((f) => (
        <ErrorNote key={f.id} error={{ message: f.error }} title={`Its ${KIND_WORDS[f.kind]} didn't build.`} compact />
      ))}
      <ErrorNote error={buildError} title="That build didn't start." compact />
    </Card>
  );
}
