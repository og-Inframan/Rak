import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { getAndroid, newAndroidVersion, startAndroidBuild, updateAndroid } from '../../api/android.js';
import Icon, { Spinner } from '../../components/Icon.jsx';
import { Badge, Button, ButtonLink, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { saveURL } from '../../lib/download.js';
import '../../styles/android.css';

// --- What the customer types, checked as Play takes it -------------------------

/** The longest package name the card lets through; Play's own limit is higher. */
export const MAX_PACKAGE_LENGTH = 150;

/**
 * Why a package name is not one Google Play takes, or null: two parts or
 * more joined by dots, each starting with a letter, then letters, digits or
 * underscores. The api checks it again.
 */
export function packageProblem(value) {
  const v = String(value ?? '').trim();
  if (!v) return 'Give your app a package name.';
  if (v.length > MAX_PACKAGE_LENGTH) return `That is too long: ${MAX_PACKAGE_LENGTH} characters at most.`;
  if (!/^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$/.test(v)) {
    return 'A package name is two or more words joined by dots, each starting with a letter, like live.inframan.apnidukaan.';
  }
  return null;
}

/** A pasted SHA-256 as hex alone: colons and spaces taken out, upper case. */
function hexOf(value) {
  return String(value ?? '')
    .replace(/[\s:]/g, '')
    .toUpperCase();
}

/** A SHA-256 as Play Console writes it: AB:CD:… (32 pairs). '' for anything that isn't one. */
export function formatPlayKey(value) {
  const hex = hexOf(value);
  if (!/^[0-9A-F]{64}$/.test(hex)) return '';
  return hex.match(/.{2}/g).join(':');
}

/**
 * Why a pasted Play app signing key is not one, or null: 32 bytes as hex,
 * with colons or without. Nothing is a key cleared (only where one was
 * saved); the upload key is RAK's own already.
 */
export function playKeyProblem(value, { uploadSha256 = '' } = {}) {
  const hex = hexOf(value);
  if (!hex) return null;
  if (/^[0-9A-F]{40}$/.test(hex)) return 'That is the SHA-1. Copy the SHA-256, the longer one under it.';
  if (!/^[0-9A-F]{64}$/.test(hex)) {
    return 'Paste the SHA-256 from Play Console: 32 pairs of letters and digits, like AB:CD:12:…';
  }
  if (uploadSha256 && hex === hexOf(uploadSha256)) {
    return 'That is your upload key, which RAK has already. Copy the one under App signing key certificate.';
  }
  return null;
}

// --- The card -------------------------------------------------------------------

const LINKS = {
  none: { badge: 'Not published', tone: 'neutral', words: 'RAK publishes it with your first download.' },
  committed: { badge: 'Being published', tone: 'progress', words: 'Being published with your app’s next release.' },
  live: { badge: 'Live', tone: 'ok', words: 'Chrome sees the app is your site’s own, and opens it full screen.' },
};

function letterOf(name) {
  const m = String(name || '').match(/\p{L}|\p{N}/u);
  return m ? m[0].toUpperCase() : 'A';
}

function Kicker() {
  return (
    <span className="card-kicker">
      <Icon name="phone" size={14} />
      Google Play
    </span>
  );
}

/** How to put the app on Google Play, and how to try it on a phone first. */
function PublishGuide() {
  const [open, setOpen] = useState(false);
  const id = useId();
  return (
    <div className="android-section android-guide">
      <button type="button" className="disclosure" aria-expanded={open} aria-controls={id} onClick={() => setOpen((v) => !v)}>
        <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
        How to publish on Google Play
      </button>
      {open ? (
        <div id={id} className="android-guide-body">
          <ol className="android-steps" aria-label="Publishing on Google Play">
            <li>
              Make a Google Play developer account at{' '}
              <a href="https://play.google.com/console/signup" target="_blank" rel="noopener noreferrer">
                play.google.com/console
              </a>
              . It costs $25, once.
            </li>
            <li>In Play Console, press Create app and give it your app’s name.</li>
            <li>
              Download the AAB here, and upload it to a test track: Test and release, then Internal testing is the
              quickest. Add yourself as a tester and install it from the link Play gives you.
            </li>
            <li>
              Copy the app signing key’s SHA-256 from Setup → App signing → App signing key certificate, and paste it
              above. Then the Play Store’s copy opens full screen too.
            </li>
            <li>
              Fill in the store listing: a short and a full description, your app’s icon (512 × 512 pixels), at least
              two phone screenshots, and a link to your privacy policy page.
            </li>
            <li>
              A new personal developer account must first run a closed test: at least 12 testers keep the app installed
              for 14 days in a row. After that you can apply for production. An organisation’s account can skip this.
            </li>
            <li>Send it to Production. Google reviews it, usually in a few days, and then anyone can install it.</li>
          </ol>
          <h3 className="android-heading">Try it on your phone first</h3>
          <ol className="android-steps" aria-label="Trying it on a phone">
            <li>Press Download to try (APK), and send the file to your Android phone. Sending it to yourself on WhatsApp works.</li>
            <li>Open the file on the phone. Android asks to allow installing unknown apps from there: allow it.</li>
            <li>Press Install, and open your app from the home screen.</li>
          </ol>
          <p className="muted small">
            A new version of the AAB is needed only when your app’s name, icon or address changed. Everything else you
            change in your app reaches the Android app by itself.
          </p>
        </div>
      ) : null}
    </div>
  );
}

/**
 * The package name: editable until the first download, then fixed for good.
 * The card holds what is typed, so a download waits for it to be saved.
 */
function PackageName({ app, draft, onDraft, error, busy, onSave }) {
  const fieldId = useId();
  const hintId = useId();

  if (app.locked) {
    return (
      <div className="android-section android-field">
        <span className="field-label">Package name</span>
        <span className="android-mono android-fixed">{app.packageId}</span>
        <span className="field-hint">Google Play knows an app by its package name, so this one stays as it is now.</span>
      </div>
    );
  }

  const changed = draft.trim() !== app.packageId;
  return (
    <form
      className="android-section android-field"
      onSubmit={(e) => {
        e.preventDefault();
        onSave();
      }}
    >
      <label className="field-label" htmlFor={fieldId}>
        Package name
      </label>
      <div className="android-inline">
        <input
          id={fieldId}
          className="input android-mono"
          type="text"
          autoComplete="off"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          value={draft}
          onChange={(e) => onDraft(e.target.value)}
          aria-describedby={hintId}
          aria-invalid={error ? true : undefined}
        />
        <Button type="submit" variant="secondary" busy={busy === 'package'} disabled={!changed || (busy !== '' && busy !== 'package')}>
          Save
        </Button>
      </div>
      <span id={hintId} className={`field-hint${error ? ' is-error' : ''}`}>
        {error || 'Google Play knows your app by this name. You can change it until your first download.'}
      </span>
    </form>
  );
}

/** Play's app signing key, pasted from Play Console, and whether the site says the app is its own. */
function PlayKey({ app, busy, saveError, onSave }) {
  const fieldId = useId();
  const hintId = useId();
  const [draft, setDraft] = useState(app.playSha256);
  const [error, setError] = useState(null);

  useEffect(() => {
    setDraft(app.playSha256);
    setError(null);
  }, [app.playSha256]);

  const changed = hexOf(draft) !== hexOf(app.playSha256);
  const submit = async (e) => {
    e.preventDefault();
    if (!changed) return;
    const problem = hexOf(draft)
      ? playKeyProblem(draft, { uploadSha256: app.uploadSha256 })
      : 'Paste the SHA-256 from Play Console to save it.';
    setError(problem);
    if (problem) return;
    const refusal = await onSave(formatPlayKey(draft));
    if (refusal) setError(refusal);
  };
  const links = LINKS[app.assetLinks.state] ?? LINKS.none;

  return (
    <div className="android-section">
      <h3 className="android-heading">Play app signing key</h3>
      <p className="muted small">
        Once you upload your first AAB, Google signs your app with its own key. In Play Console, open Setup → App
        signing, and copy the SHA-256 under App signing key certificate. Without it here, the copy people get from
        Google Play opens with an address bar.
      </p>
      <form className="android-field" onSubmit={submit} aria-label="Play app signing key">
        <label className="field-label" htmlFor={fieldId}>
          SHA-256 of the app signing key
        </label>
        <div className="android-inline">
          <input
            id={fieldId}
            className="input android-mono"
            type="text"
            autoComplete="off"
            autoCapitalize="characters"
            autoCorrect="off"
            spellCheck={false}
            placeholder="AB:CD:EF:…"
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              setError(null);
            }}
            aria-describedby={hintId}
            aria-invalid={error ? true : undefined}
          />
          <Button type="submit" variant="secondary" busy={busy === 'play'} disabled={!changed || (busy !== '' && busy !== 'play')}>
            Save
          </Button>
        </div>
        <span id={hintId} className={`field-hint${error ? ' is-error' : ''}`}>
          {error || '32 pairs of letters and digits; with or without the colons.'}
        </span>
      </form>
      <ErrorNote error={saveError} compact />
      <div className="android-links">
        <span className="android-links-label">Your site’s app link</span>
        <Badge tone={links.tone} pulse={app.assetLinks.state === 'committed'}>
          {links.badge}
        </Badge>
        <p className="muted small">
          {links.words}{' '}
          {app.assetLinks.url && app.assetLinks.state !== 'none' ? (
            <a className="android-mono" href={app.assetLinks.url} target="_blank" rel="noopener noreferrer">
              assetlinks.json
            </a>
          ) : null}
        </p>
      </div>
    </div>
  );
}

/** A Free app's card: what Go Live adds. */
function OnAnotherPlan({ titleId }) {
  return (
    <Card className="android-card" aria-labelledby={titleId}>
      <Kicker />
      <h2 id={titleId} className="card-title">
        Android app
      </h2>
      <p className="muted small">
        Go Live adds an Android app of this app, ready to put on Google Play in your name. Every change RAK makes
        to your app is in it as soon as it is live.
      </p>
      <Link to="/pricing" className="android-plan-link">
        See the plans
        <Icon name="arrowRight" size={14} />
      </Link>
    </Card>
  );
}

/** How often the card reads the app again while a build is under way. */
export const BUILD_POLL_MS = 3000;

export const KIND_WORDS = { apk: 'APK', aab: 'AAB' };

/** A file's size as a person reads it: 2.1 MB, 640 KB. */
export function sizeWords(bytes) {
  if (!bytes) return '';
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(bytes / 1024))} KB`;
}

/** When a kept file goes: "until 4:30 PM", or "until tomorrow, 4:30 PM". */
export function keptWords(expiresAt, now = new Date()) {
  const t = new Date(expiresAt);
  if (!expiresAt || Number.isNaN(t.getTime())) return '';
  const time = t.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  const day = new Date(now);
  day.setHours(0, 0, 0, 0);
  const tomorrow = new Date(day);
  tomorrow.setDate(day.getDate() + 1);
  const after = new Date(tomorrow);
  after.setDate(tomorrow.getDate() + 1);
  if (t < tomorrow) return `until ${time}`;
  if (t < after) return `until tomorrow, ${time}`;
  return `until ${t.toLocaleDateString([], { day: 'numeric', month: 'short' })}, ${time}`;
}

/** A failure is said while it is news: a day. */
const FAILURE_SAID_MS = 24 * 60 * 60 * 1000;

// --- Several apps in one project ---------------------------------------------------

/** What the picker calls one of the project's apps: the main app "Main app", another its title. */
export function appLabel(choice) {
  if (!choice?.name) return 'Main app';
  return choice.title || choice.name;
}

/** One of the project's apps as a sentence names it: "your main app", or its title. */
export function appWords(apps, name) {
  if (!name) return 'your main app';
  return apps.find((a) => a.name === name)?.title || name;
}

/**
 * Which of the project's apps the card shows the Android app of: its main
 * app and each of its others (docs/plans/several-apps.md). Shown only where
 * the project has more than one.
 */
export function AppPicker({ apps, value, onChange, disabled = false }) {
  if (apps.length < 2) return null;
  return (
    <div className="android-apps" role="group" aria-label="Which app">
      {apps.map((a) => (
        <button
          key={a.name || 'main'}
          type="button"
          className="seg"
          aria-pressed={a.name === value}
          disabled={disabled && a.name !== value}
          onClick={() => a.name !== value && onChange(a.name)}
        >
          {appLabel(a)}
        </button>
      ))}
    </div>
  );
}

/**
 * The Android app card (docs/plans/android-app.md): a live app packaged as an
 * Android app, the web app opened full screen, to try from an APK or to put on
 * Google Play from an AAB. Nothing shows before the app is live. A project of
 * several apps has an Android app of each (docs/plans/several-apps.md): the
 * card picks which it shows. Where there is none to show, `nothing` is shown.
 */
export default function AndroidApp({ projectId, nothing = null }) {
  const titleId = useId();
  // The app whose Android app the card shows: '' the project's main app.
  const [which, setWhich] = useState('');
  // The app shown now, for the answers that come back: one of another app's
  // (asked before the card was switched) is not shown.
  const shownApp = useRef('');
  // The api's last answer: while another app's is read, it stays, for the
  // apps to pick from, and app is null.
  const [answer, setAnswer] = useState(null);
  const app = answer && answer.app === which ? answer : null;
  const apps = answer?.apps ?? [];
  const [gone, setGone] = useState(false);
  const [loadError, setLoadError] = useState(null);
  const [busy, setBusy] = useState(''); // package, play, version, apk or aab
  const [buildError, setBuildError] = useState(null);
  const [versionError, setVersionError] = useState(null);
  const [saveError, setSaveError] = useState(null); // {kind, err}: said by the field it was for
  const [saved, setSaved] = useState('');
  const [raised, setRaised] = useState('');
  const [packageDraft, setPackageDraft] = useState('');
  const [packageError, setPackageError] = useState(null);
  // The builds this page started: each is saved once it is ready, if the
  // page is still here then.
  const wanted = useRef(new Set());
  const savedPackage = app?.packageId ?? '';

  // What is typed follows what is saved, each time that changes.
  useEffect(() => {
    setPackageDraft(savedPackage);
    setPackageError(null);
  }, [savedPackage]);

  /** Shows an answer of the app shown; answers whether it was. */
  const show = useCallback((next) => {
    if ((next?.app ?? '') !== shownApp.current) return false;
    setAnswer(next);
    return true;
  }, []);

  const pick = useCallback((name) => {
    shownApp.current = name;
    setWhich(name);
  }, []);

  // Another project's card starts at its main app.
  useEffect(() => {
    shownApp.current = '';
    setWhich('');
    setAnswer(null);
  }, [projectId]);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      show(await getAndroid(projectId, { app: which }));
    } catch (err) {
      if (err?.status === 401 || shownApp.current !== which) return;
      // An api from before Android apps has no such route: nothing to show.
      // An app the project no longer has: its main app's instead.
      if (err?.status === 404 && which) pick('');
      else if (err?.status === 404) setGone(true);
      else setLoadError(err);
    }
  }, [projectId, which, show, pick]);

  useEffect(() => {
    setGone(false);
    setSaved('');
    setRaised('');
    setBuildError(null);
    setVersionError(null);
    setSaveError(null);
    load();
  }, [load]);

  // While a build is under way (this app's, or another's it waits for), the
  // card reads the app again, until it ends.
  const underWay =
    (app?.builds?.some((b) => b.status === 'building') ?? false) || app?.otherBuild?.status === 'building';
  useEffect(() => {
    if (!underWay) return undefined;
    let stopped = false;
    const timer = setInterval(() => {
      getAndroid(projectId, { app: which })
        .then((next) => !stopped && show(next))
        .catch(() => {});
    }, BUILD_POLL_MS);
    return () => {
      stopped = true;
      clearInterval(timer);
    };
  }, [projectId, which, underWay, show]);

  // A build this page started is saved once it is ready.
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

  /** Saves fields; answers a refusal's sentence for its field, or null. */
  const save = useCallback(
    async (kind, fields) => {
      setBusy(kind);
      setSaveError(null);
      try {
        show(await updateAndroid(projectId, fields, { app: which }));
        return null;
      } catch (err) {
        if (err?.code === 'package_locked') {
          load();
          return err.message;
        }
        if (err?.status === 400 || err?.status === 409 || err?.status === 422) return err.message;
        setSaveError({ kind, err });
        return null;
      } finally {
        setBusy('');
      }
    },
    [load, projectId, which, show],
  );

  const picker = <AppPicker apps={apps} value={which} onChange={pick} disabled={busy !== ''} />;
  const title = appWords(apps, which);

  if (gone) return nothing;
  if (loadError) {
    return (
      <Card className="android-card" aria-labelledby={titleId}>
        <Kicker />
        <h2 id={titleId} className="card-title">
          Android app
        </h2>
        {picker}
        <ErrorNote error={loadError} title="Your Android app didn't load." onRetry={load} compact />
      </Card>
    );
  }
  if (!app) {
    if (apps.length > 1) {
      // Another of the project's apps is being read: the picker stays.
      return (
        <Card className="android-card" aria-labelledby={titleId}>
          <Kicker />
          <h2 id={titleId} className="card-title">
            Android app
          </h2>
          {picker}
          <div className="android-loading" aria-busy="true" aria-label={`Loading the Android app of ${title}`}>
            <Skeleton width="88%" height={14} />
            <Skeleton width="100%" height={48} radius={999} />
          </div>
        </Card>
      );
    }
    return (
      <Card className="android-card" aria-busy="true" aria-label="Loading your Android app">
        <Skeleton width="34%" height={14} />
        <Skeleton width="52%" height={24} />
        <Skeleton width="88%" height={14} />
        <Skeleton width="100%" height={48} radius={999} />
      </Card>
    );
  }
  if (!app.available) {
    if (app.reason === 'plan') return <OnAnotherPlan titleId={titleId} />;
    if (app.reason === 'not_set_up') {
      return (
        <Card className="android-card android-quiet" aria-labelledby={titleId}>
          <Kicker />
          <h2 id={titleId} className="card-title">
            Android app
          </h2>
          <p className="muted small">Android apps aren’t set up on this RAK yet.</p>
        </Card>
      );
    }
    if (which) {
      // One of the project's apps not live at its address yet.
      return (
        <Card className="android-card" aria-labelledby={titleId}>
          <Kicker />
          <h2 id={titleId} className="card-title">
            Android app
          </h2>
          {picker}
          <p className="muted small">
            {title} gets an Android app of its own once it is live at its address. It goes live with your app’s next
            release.
          </p>
        </Card>
      );
    }
    return nothing;
  }

  const builds = app.builds ?? [];
  const buildingNow = builds.find((b) => b.status === 'building') ?? null;
  const otherBuilding = app.otherBuild?.status === 'building' ? app.otherBuild : null;
  const files = builds.filter((b) => b.status === 'ready' && b.downloadUrl);
  const failures = builds.filter(
    (b) => b.status === 'failed' && b.error && Date.now() - new Date(b.finishedAt || b.createdAt).getTime() < FAILURE_SAID_MS,
  );

  const build = async (kind) => {
    setBusy(kind);
    setBuildError(null);
    setSaved('');
    try {
      const started = await startAndroidBuild(projectId, kind, { app: which });
      if (started.build.id && started.build.app === which) wanted.current.add(started.build.id);
      show(started.app);
    } catch (err) {
      setBuildError(err);
    } finally {
      setBusy('');
    }
  };

  const raise = async () => {
    setBusy('version');
    setVersionError(null);
    setRaised('');
    try {
      const next = await newAndroidVersion(projectId, { app: which });
      if (show(next)) setRaised(next.versionName);
    } catch (err) {
      setVersionError(err);
    } finally {
      setBusy('');
    }
  };

  const savePackage = async () => {
    const typed = packageDraft.trim();
    const problem = packageProblem(typed);
    setPackageError(problem);
    if (problem || typed === app.packageId) return;
    const refusal = await save('package', { packageId: typed });
    if (refusal) setPackageError(refusal);
  };

  const others = busy !== '' || buildingNow !== null;
  // A download builds with the saved package name: what is typed waits for Save.
  const unsaved = !app.locked && packageDraft.trim() !== app.packageId;
  // The project builds one Android app at a time: this one waits for another's.
  const waits = otherBuilding !== null;
  const fullName = app.appName && app.appName !== app.launcherName ? app.appName : '';

  return (
    <Card className="android-card" aria-labelledby={titleId}>
      <Kicker />
      <h2 id={titleId} className="card-title">
        Android app
      </h2>
      {picker}
      {which ? (
        <p className="muted small">
          {title} as an Android app of its own, opened full screen on Android phones. It shows {title} as it is live,
          so every change RAK makes is in it as soon as it is live.
        </p>
      ) : (
        <p className="muted small">
          Your app, opened full screen on Android phones. It shows your live app, so every change RAK makes is in it
          as soon as it is live.
        </p>
      )}

      <div className="android-identity">
        <span className="android-icon" aria-hidden="true">
          {letterOf(app.launcherName || app.appName)}
        </span>
        <dl className="android-facts">
          <div>
            <dt>Name under the icon</dt>
            <dd>{app.launcherName || app.appName}</dd>
          </div>
          {fullName ? (
            <div>
              <dt>Full name</dt>
              <dd>{fullName}</dd>
            </div>
          ) : null}
        </dl>
      </div>

      <PackageName
        app={app}
        draft={packageDraft}
        onDraft={(v) => {
          setPackageDraft(v);
          setPackageError(null);
        }}
        error={packageError}
        busy={busy}
        onSave={savePackage}
      />
      {saveError?.kind === 'package' ? <ErrorNote error={saveError.err} compact /> : null}

      <div className="android-section">
        <h3 className="android-heading">Download</h3>
        {!app.locked ? (
          <p className="muted small">A build takes about a minute. The first one fixes the package name above for good.</p>
        ) : null}
        <div className="android-downloads">
          <Button
            variant="primary"
            icon="download"
            busy={busy === 'apk' || buildingNow?.kind === 'apk'}
            disabled={(others && busy !== 'apk') || unsaved || waits}
            onClick={() => build('apk')}
          >
            Build to try (APK)
          </Button>
          <Button
            variant="secondary"
            icon="download"
            busy={busy === 'aab' || buildingNow?.kind === 'aab'}
            disabled={(others && busy !== 'aab') || unsaved || waits}
            onClick={() => build('aab')}
          >
            Build for Google Play (AAB)
          </Button>
        </div>
        {unsaved ? <p className="field-hint">Save the package name, or put it back, to build.</p> : null}
        {otherBuilding && !buildingNow ? (
          <p className="android-building" role="status">
            <Spinner size={14} />
            <span>
              RAK is building the Android app of {appWords(apps, otherBuilding.app)} just now. This one can be built once
              that’s done.
            </span>
          </p>
        ) : null}
        {buildingNow ? (
          <p className="android-building" role="status">
            <Spinner size={14} />
            <span>
              Building your {KIND_WORDS[buildingNow.kind]}… (about a minute) You can leave this page: it’ll be here to
              download when you come back.
            </span>
          </p>
        ) : saved ? (
          <p className="android-saved" role="status">
            <Icon name="check" size={14} />
            <span>
              Downloaded <span className="android-mono">{saved}</span>.
            </span>
          </p>
        ) : null}
        {files.length ? (
          <ul className="android-files" aria-label="Your builds">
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
          <ErrorNote key={f.id} error={{ message: f.error }} title={`Your ${KIND_WORDS[f.kind]} didn't build.`} compact />
        ))}
        <ErrorNote error={buildError} title="That build didn't start." compact />
      </div>

      <div className="android-section">
        <div className="android-row">
          <h3 className="android-heading">Version {app.versionName}</h3>
          <Button variant="ghost" size="sm" icon="plus" busy={busy === 'version'} disabled={others && busy !== 'version'} onClick={raise}>
            New version
          </Button>
        </div>
        <p className="muted small">
          Press it only when your app’s name, icon or address changed. Changes inside your app need no new version:
          the Android app shows them as soon as they are live. Google Play counts this one as version code{' '}
          {app.versionCode}.
        </p>
        {app.iconChanged && !raised ? (
          <p className="android-icon-changed" role="status">
            <Icon name="alert" size={14} />
            <span>
              Your app’s icon has changed since its last download. Press New version, then download the AAB again and
              upload it to Google Play: phones show the new icon once Google Play has it.
            </span>
          </p>
        ) : null}
        {raised ? (
          <p className="android-saved" aria-live="polite">
            <Icon name="check" size={14} />
            <span>Now version {raised}. Download the AAB again to upload it to Google Play.</span>
          </p>
        ) : null}
        <ErrorNote error={versionError} compact />
      </div>

      <PlayKey
        app={app}
        busy={busy}
        saveError={saveError?.kind === 'play' ? saveError.err : null}
        onSave={(playSha256) => save('play', { playSha256 })}
      />

      <PublishGuide />
    </Card>
  );
}
