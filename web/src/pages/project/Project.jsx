import { useCallback, useEffect, useRef, useState } from 'react';
import { useParams } from 'react-router-dom';
import { useAccount } from '../../account/AccountContext.jsx';
import { designURL, getProject } from '../../api/rak.js';
import { BackLink, Page } from '../../components/Layout.jsx';
import Icon from '../../components/Icon.jsx';
import PushOffer from '../../components/PushOffer.jsx';
import { Badge, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import { MOMENT, momentOfNotice, momentOfTurn } from '../../lib/notify.js';
import { usePresence } from '../../lib/presence.js';
import { installPushProvider, pushReadiness } from '../../lib/push.js';
import { changeOfBuild } from '../../lib/changes.js';
import { isActiveBuild, isBackgroundBuild, projectStatus, stepsProgress, waitsForCredits } from '../../lib/words.js';
import AndroidApp from './AndroidApp.jsx';
import BringYourData from './BringYourData.jsx';
import BuildProgress from './BuildProgress.jsx';
import ChangePlans, { plansShown, useChangePlans } from './ChangePlans.jsx';
import Chat from './Chat.jsx';
import GoProNext, { GoProThanks, showsGoProNext } from './GoProNext.jsx';
import Moments, { useMoments } from './Moments.jsx';
import SpecCard from './SpecCard.jsx';
import { ChangeCard, FailureCard, LiveCard } from './StateCards.jsx';
import TestNumbers from './TestNumbers.jsx';
import WalkthroughCard from './WalkthroughCard.jsx';

/**
 * The project's apps besides its main one (docs/plans/several-apps.md), each
 * an entry point of its own at its own address, shown beside the main app's
 * live address: a link to each live one, with its title, and one with no
 * address yet says it goes live with the next release. Nothing for a project
 * of one app.
 */
export function ProjectApps({ apps }) {
  const list = (Array.isArray(apps) ? apps : []).filter((a) => a && typeof a.name === 'string' && a.name);
  if (!list.length) return null;
  return (
    <ul className="project-head-apps" aria-label="Your other apps">
      {list.map((a) => {
        const href = safeHref(a.url);
        const title = a.title || a.name;
        return (
          <li key={a.name}>
            {href ? (
              <a className="project-head-live" href={href} target="_blank" rel="noopener noreferrer">
                <span className="project-head-app">{title}</span>
                <span>{displayURL(a.url)}</span>
                <Icon name="external" size={14} />
              </a>
            ) : (
              <span className="project-head-soon">
                <span className="project-head-app">{title}</span>
                <span className="muted">goes live with the next release</span>
              </span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/** The build the page is about: the backend's active one, else the newest. */
export function currentBuild(data) {
  if (data?.build) return data.build;
  const builds = [...(data?.builds ?? [])];
  builds.sort((a, b) => new Date(b.created_at || 0) - new Date(a.created_at || 0));
  return builds[0] ?? null;
}

function PastBuild({ projectId, build }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="past-build">
      <button type="button" className="disclosure" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
        {open ? 'Hide how it was built' : 'See how it was built'}
      </button>
      {open ? <BuildProgress projectId={projectId} build={build} title="How it was built" /> : null}
    </div>
  );
}

function ProjectState({
  data,
  seen,
  onShow,
  onBuildStarted,
  onChangeWaiting,
  onBuildFinished,
  onBuildProgress,
  specRef,
  changeRef,
  account = null,
  upgraded = null,
  onPaid,
  history = null,
}) {
  const { project, spec, change } = data;
  const build = currentBuild(data);
  const active = isActiveBuild(build);
  // The background build, begun by a palette choice, is a quiet line until a design is built with.
  const background = active && isBackgroundBuild(build);
  // A change plan that failed past its fix is its change card's: which step, why, and Try again from it.
  const planFailed = change?.status === 'failed' && !active && !waitsForCredits(build);
  const failed =
    !active &&
    !planFailed &&
    ((build?.status === 'failed' && !isBackgroundBuild(build)) || project.status === 'failed');
  const changing = project.status === 'changing' || (active && Boolean(project.live_url));
  // An accepted change is shown while its build runs, or while it waits for the build running now;
  // one whose build failed is the failure card's, but a plan stopped at a step, which is its own.
  const showChange = change && (change.status === 'proposed' || (change.status === 'accepted' && active) || planFailed);
  const waitsFor = change?.status === 'accepted' && active && build.change_id !== change.id ? build : null;
  const steps = spec?.status === 'accepted' ? stepsProgress(spec, data.builds, active ? build : null) : null;
  const nothingYet = !spec && !build && !project.live_url;
  // After a Free build: what a paid plan adds, until one is bought.
  const goPro = !upgraded && showsGoProNext({ plan: account?.plan, project, spec, build, change });
  // The change plan a build makes: the newest change, or one of the history's (a plan being
  // built while an amendment of it is proposed).
  const plan = changeOfBuild(build, change, history?.list);
  const amended = change?.amends ? changeOfBuild({ change_id: change.amends }, history?.list) : null;
  const plans = plansShown(history?.list, change, showChange ? change.id : null);
  const changeCard = showChange ? (
    <ChangeCard
      ref={changeRef}
      projectId={project.id}
      change={change}
      buildActive={active && !background}
      waitsFor={waitsFor}
      amended={amended}
      onBuildStarted={onBuildStarted}
      onWaiting={onChangeWaiting}
      onResumed={onChangeWaiting}
    />
  ) : null;

  return (
    <div className="state-stack">
      {project.live_url ? (
        <LiveCard
          project={project}
          changing={changing}
          steps={steps}
          preview={spec?.design?.message_id ? designURL(project.id, spec.design.message_id) : null}
          inGallery={Boolean(data.gallery?.shown)}
        />
      ) : null}
      {failed ? <FailureCard project={project} build={build} /> : null}
      {/* A plan stopped at a step says which and why, with Try again, before how far it got. */}
      {planFailed ? changeCard : null}
      {build && !background && (active || failed || planFailed) ? (
        <BuildProgress
          key={build.id}
          projectId={project.id}
          build={build}
          spec={spec}
          change={plan}
          onFinished={onBuildFinished}
          onProgress={onBuildProgress}
          title={!active ? 'How far it got' : undefined}
        />
      ) : null}
      {showChange && !planFailed ? changeCard : null}
      {upgraded ? <GoProThanks product={upgraded} /> : null}
      {goPro ? <GoProNext project={project} steps={steps} build={build} account={account} onPaid={onPaid} /> : null}
      {spec ? <SpecCard ref={specRef} spec={spec} build={build} preparing={background} seen={seen} onShow={onShow} /> : null}
      {history ? (
        <ChangePlans
          plans={plans}
          all={history.list ?? []}
          error={history.error}
          onRetry={history.reload}
        />
      ) : null}
      {nothingYet ? (
        <div className="card state-empty">
          <span className="empty-icon">
            <Icon name="doc" size={20} />
          </span>
          <h2 className="card-title">Your plan appears here</h2>
          <p className="muted small">
            Once the planner knows enough, it writes a plan for your app. Then you pick a palette and a design, and RAK builds it.
          </p>
        </div>
      ) : null}
      {build && build.status === 'succeeded' && !active ? (
        <PastBuild key={build.id} projectId={project.id} build={build} />
      ) : null}
    </div>
  );
}

/** What the change plans' history is read again for: the change, its steps' states, and the builds. */
function historyKey(data) {
  if (!data?.project) return '';
  const c = data.change;
  const states = Array.isArray(c?.progress) ? c.progress.map((p) => p?.state ?? '').join(',') : '';
  const b = currentBuild(data);
  return [c?.id, c?.status, states, b?.id, b?.status, data.builds?.length ?? 0].join('|');
}

/** Whether the app is being built now: on a phone, its build comes first then. */
function isBuildingNow(data) {
  const build = currentBuild(data);
  return isActiveBuild(build) && !isBackgroundBuild(build);
}

/**
 * On a phone the state is below the chat: this says what it holds, and
 * jumps there. Not while the app is being built: its build is above the chat
 * then, the app in the middle of the loop RAK builds it in.
 */
function StateStrip({ data }) {
  const build = currentBuild(data);
  let text = null;
  let tone = '';
  if (isBuildingNow(data)) return null;
  if (data.change?.status === 'proposed') text = 'A change waits for you';
  else if (data.spec?.status === 'proposed') text = data.spec.palette ? 'Your plan is ready: pick a design' : 'Your plan is ready: pick a palette';
  else if (data.project.status === 'failed' || build?.status === 'failed') {
    text = 'The build needs attention';
    tone = ' is-err';
  } else if (data.project.live_url) {
    text = 'Your app is live';
    tone = ' is-ok';
  }
  if (!text) return null;
  return (
    <a className={`state-strip${tone}`} href="#project-state">
      <span>{text}</span>
      <Icon name="chevronDown" size={16} />
    </a>
  );
}

function ProjectSkeleton() {
  return (
    <Page wide className="project-page">
      <div className="project-head" aria-busy="true" aria-label="Loading the project">
        <Skeleton width={90} height={14} />
        <Skeleton width={260} height={28} />
      </div>
      <div className="project-layout">
        <div className="card chat">
          <div className="chat-skeleton">
            <Skeleton width="62%" height={44} radius={14} className="sk-right" />
            <Skeleton width="80%" height={64} radius={14} />
          </div>
        </div>
        <div className="project-state">
          <div className="card">
            <Skeleton width="40%" height={14} />
            <Skeleton width="70%" height={22} />
            <Skeleton width="90%" height={14} />
          </div>
        </div>
      </div>
    </Page>
  );
}

export default function ProjectPage() {
  const { id } = useParams();
  const [data, setData] = useState(null);
  const [error, setError] = useState(null);
  const [refreshError, setRefreshError] = useState(null);
  const specRef = useRef(null);
  const changeRef = useRef(null);

  const load = useCallback(
    async ({ quiet = false } = {}) => {
      if (!quiet) setError(null);
      try {
        setData(await getProject(id));
        setRefreshError(null);
      } catch (err) {
        if (err?.status === 401) return;
        if (quiet) setRefreshError(err);
        else setError(err);
      }
    },
    [id],
  );

  useEffect(() => {
    setData(null);
    load();
  }, [load]);

  const name = data?.project?.name;
  useEffect(() => {
    if (name) document.title = `${name} · RAK`;
  }, [name]);

  // The page says when it is in front of the customer: what they see here
  // is not pinged or emailed too.
  usePresence(data?.project?.id);

  // Web Push is the pings' way where this device can take them (lib/push.js):
  // R3's "Want a ping?" then turns on pings that reach it with RAK closed.
  const [pushReady, setPushReady] = useState(false);
  useEffect(() => {
    const off = installPushProvider();
    let live = true;
    pushReadiness().then((ready) => live && setPushReady(ready));
    return () => {
      live = false;
      off();
    };
  }, []);

  const refresh = useCallback(() => load({ quiet: true }), [load]);
  const { account, reload: reloadAccount, setAccount } = useAccount();

  // A plan bought from "What Go Pro builds next": the account as it is now,
  // and a thank-you in the card's place.
  const [upgraded, setUpgraded] = useState(null);
  const onPaid = useCallback(
    (next, product) => {
      if (next) setAccount(next);
      else reloadAccount();
      setUpgraded(product);
    },
    [reloadAccount, setAccount],
  );
  useEffect(() => setUpgraded(null), [id]);

  // A build that ended is told in the chat by RAK: the chat looks for it. It
  // was charged as it ended: the credits are read again.
  const [noticeNudge, setNoticeNudge] = useState(0);
  const onBuildFinished = useCallback(() => {
    refresh();
    reloadAccount();
    setNoticeNudge((n) => n + 1);
  }, [refresh, reloadAccount]);

  // One run builds the steps after the first: each step it puts live shows
  // on the page at once, and its notice in the chat.
  const onBuildProgress = useCallback(
    (build) => {
      setData((d) =>
        d && build
          ? {
              ...d,
              build: d.build?.id === build.id ? build : d.build,
              builds: d.builds.map((b) => (b.id === build.id ? build : b)),
            }
          : d,
      );
      refresh();
      setNoticeNudge((n) => n + 1);
    },
    [refresh],
  );

  const onSpec = useCallback((spec) => {
    setData((d) =>
      d
        ? {
            ...d,
            spec,
            project: { ...d.project, status: d.project.status === 'chatting' ? 'spec_proposed' : d.project.status },
          }
        : d,
    );
  }, []);

  const onChange = useCallback((change) => setData((d) => (d ? { ...d, change } : d)), []);

  // The palette chosen in the chat is the plan's at once: the plan card says to pick a design.
  const onChoice = useCallback((choice) => {
    if (!choice?.palette) return;
    setData((d) => (d?.spec?.status === 'proposed' ? { ...d, spec: { ...d.spec, palette: choice.palette } } : d));
  }, []);

  /**
   * A build begun: by Build with this design (`design` is the card built
   * with), by accepting a change, or the background build a palette choice
   * began, which leaves the project as it is.
   */
  const onBuildStarted = useCallback(
    (build, { design } = {}) => {
      if (build) {
        setData((d) => {
          if (!d) return d;
          const background = isBackgroundBuild(build);
          let { spec } = d;
          if (build.spec_id && spec?.id === build.spec_id) {
            spec = { ...spec, status: 'accepted' };
            if (design) spec.design = { message_id: design.id, ...(design.data ?? {}) };
          }
          return {
            ...d,
            build,
            builds: [build, ...d.builds.filter((b) => b.id !== build.id)],
            spec,
            change: build.change_id && d.change?.id === build.change_id ? { ...d.change, status: 'accepted' } : d.change,
            project: background ? d.project : { ...d.project, status: d.project.live_url ? 'changing' : 'building', error: '' },
          };
        });
      }
      refresh();
    },
    [refresh],
  );

  // A change accepted while something is built waits for it, and runs next.
  const onChangeWaiting = useCallback(
    (change, waitsFor) => {
      setData((d) => {
        if (!d) return d;
        const build = waitsFor ?? d.build;
        return {
          ...d,
          change,
          build,
          builds: build ? [build, ...d.builds.filter((b) => b.id !== build.id)] : d.builds,
        };
      });
      refresh();
    },
    [refresh],
  );

  // The change plans built since the app went live: read again as the change, its steps or a build move on.
  const history = useChangePlans(data?.project?.id, {
    enabled: Boolean(data?.project?.live_url || data?.change),
    key: historyKey(data),
  });

  // Which of the planner's cards the chat shows: the plan card points to them.
  const [seen, setSeen] = useState({ palettes: false, designs: false });
  const onCards = useCallback((next) => {
    setSeen((s) => (s.palettes === next.palettes && s.designs === next.designs ? s : next));
  }, []);

  // Jumps to the newest card of a kind in the chat.
  const onShow = useCallback((kind) => {
    const found = document.querySelectorAll(`[data-card-kind="${kind}"]`);
    const el = found[found.length - 1];
    if (!el) return;
    el.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
    el.focus?.({ preventScroll: true });
  }, []);

  const onReview = useCallback((kind) => {
    const el = (kind === 'change' ? changeRef : specRef).current;
    if (!el) return;
    el.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
    el.focus?.({ preventScroll: true });
  }, []);

  // A moment's own place: the card it asks about in the chat, else the app's
  // state (below the chat on a phone).
  const onMoment = useCallback(
    (moment) => {
      if (moment?.kind === MOMENT.NEEDS_YOU) {
        if (moment.need === 'change' || moment.need === 'plan') return onReview(moment.need === 'change' ? 'change' : 'spec');
        if (moment.need === 'designs' || moment.need === 'palettes' || moment.need === 'questions') return onShow(moment.need);
        return undefined;
      }
      const el = document.getElementById('project-state');
      el?.scrollIntoView?.({ behavior: 'smooth', block: 'start' });
      return undefined;
    },
    [onReview, onShow],
  );

  // What the page tells as the build moves on (lib/notify.js).
  const moments = useMoments({ project: name, onOpen: onMoment });
  const { tell } = moments;
  // A live note of a newer walkthrough has the Walkthrough read again.
  const [walkthroughSeen, setWalkthroughSeen] = useState(0);
  const onNotices = useCallback(
    (notices) => {
      notices.forEach((n) => tell(momentOfNotice(n)));
      const newest = Math.max(0, ...notices.map((n) => Number(n?.data?.walkthrough) || 0));
      if (newest) setWalkthroughSeen((v) => Math.max(v, newest));
    },
    [tell],
  );
  const onTurn = useCallback((turn) => tell(momentOfTurn(turn)), [tell]);

  if (error) {
    const missing = error.status === 404;
    return (
      <Page>
        <BackLink to="/projects">Projects</BackLink>
        {missing ? (
          <div className="empty card">
            <h1>This project isn’t here</h1>
            <p className="muted">It may have been removed, or the link is wrong.</p>
          </div>
        ) : (
          <ErrorNote error={error} title="The project didn't load." onRetry={() => load()} />
        )}
      </Page>
    );
  }
  if (!data?.project) return <ProjectSkeleton />;

  const { project } = data;
  const status = projectStatus(project.status);
  const live = safeHref(project.live_url);
  const building = currentBuild(data);
  const watchNotices = isActiveBuild(building) && !isBackgroundBuild(building);

  return (
    <Page wide className={`project-page${isBuildingNow(data) ? ' is-building' : ''}`}>
      <div className="project-head">
        <BackLink to="/projects">Projects</BackLink>
        <div className="project-title-row">
          <h1>{project.name}</h1>
          <Badge tone={status.tone} pulse={status.tone === 'progress'}>
            {status.label}
          </Badge>
          {live ? (
            <a className="project-head-live" href={live} target="_blank" rel="noopener noreferrer">
              <span>{displayURL(project.live_url)}</span>
              <Icon name="external" size={14} />
            </a>
          ) : null}
        </div>
        {live ? <ProjectApps apps={project.apps} /> : null}
      </div>

      <StateStrip data={data} />

      <div className={`project-layout${isBuildingNow(data) ? ' is-building' : ''}`}>
        <Chat
          projectId={project.id}
          spec={data.spec}
          onSpec={onSpec}
          onChange={onChange}
          onAnswered={refresh}
          onReview={onReview}
          onChoice={onChoice}
          onBackgroundBuild={onBuildStarted}
          onBuildStarted={onBuildStarted}
          onCards={onCards}
          watchNotices={watchNotices}
          noticeNudge={noticeNudge}
          onNotices={onNotices}
          onTurn={onTurn}
          onRetried={refresh}
        />
        <aside className="project-state" id="project-state" aria-label="Your app">
          {refreshError ? <ErrorNote error={refreshError} title="This may be out of date." onRetry={refresh} compact /> : null}
          {watchNotices ? <PushOffer installOnly /> : null}
          <ProjectState
            data={data}
            seen={seen}
            onShow={onShow}
            onBuildStarted={onBuildStarted}
            onChangeWaiting={onChangeWaiting}
            onBuildFinished={onBuildFinished}
            onBuildProgress={onBuildProgress}
            specRef={specRef}
            changeRef={changeRef}
            account={account}
            upgraded={upgraded}
            onPaid={onPaid}
            history={history}
          />
          {/* A live app's Android app: nothing before it is live. */}
          {project.live_url ? <AndroidApp key={project.id} projectId={project.id} /> : null}
          {project.live_url ? <WalkthroughCard key={`walkthrough-${project.id}`} projectId={project.id} version={walkthroughSeen} /> : null}
          {project.live_url ? <BringYourData key={`data-${project.id}`} projectId={project.id} /> : null}
          {account?.plan && account.plan.phone_codes === false ? (
            <TestNumbers projectId={project.id} planName={account.plan.name} />
          ) : null}
        </aside>
      </div>

      <Moments
        toast={moments.toast}
        onDismiss={moments.dismiss}
        onAction={onMoment}
        asking={watchNotices}
        projectId={project.id}
        push={pushReady}
      />
    </Page>
  );
}
