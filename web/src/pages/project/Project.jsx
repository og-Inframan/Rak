import { useCallback, useEffect, useRef, useState } from 'react';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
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
import { isActiveBuild, isBackgroundBuild, projectStatus } from '../../lib/words.js';
import AndroidApp from './AndroidApp.jsx';
import BringYourData from './BringYourData.jsx';
import BuildProgress from './BuildProgress.jsx';
import ChangePlans, { useChangePlans } from './ChangePlans.jsx';
import Chat from './Chat.jsx';
import { ChatBar, ChatFab, useDockClosed } from './ChatDock.jsx';
import GoProNext, { GoProThanks } from './GoProNext.jsx';
import Moments, { useMoments } from './Moments.jsx';
import OwnDomain from './OwnDomain.jsx';
import Payments from './Payments.jsx';
import { BuildHistory, ChangeNote, HomeTiles, LiveLine, ProjectNav, SectionEmpty } from './ProjectHome.jsx';
import {
  HASH_SECTIONS,
  IN_PROJECT,
  SECTION_IDS,
  currentBuild,
  projectPath,
  projectView,
  sectionTitle,
  sectionsOf,
} from './sections.js';
import SpecCard from './SpecCard.jsx';
import { ChangeCard, FailureCard, LiveCard } from './StateCards.jsx';
import TestNumbers from './TestNumbers.jsx';
import useWide from './useWide.js';
import Design from './Design.jsx';
import Versions from './Versions.jsx';
import WalkthroughCard from './WalkthroughCard.jsx';
import '../../styles/project-home.css';

export { currentBuild };

/**
 * The project's apps besides its main one (docs/plans/several-apps.md), each
 * an entry point of its own at its own address, shown beside the main app's
 * live address: a link to each live one, with its title, and one with no
 * address yet says it goes live with the next release. Nothing for a project
 * of one app. `compact`, on a phone's home screen: each app's title alone.
 */
export function ProjectApps({ apps, compact = false }) {
  const list = (Array.isArray(apps) ? apps : []).filter((a) => a && typeof a.name === 'string' && a.name);
  if (!list.length) return null;
  return (
    <ul className={`project-head-apps${compact ? ' is-compact' : ''}`} aria-label="Your other apps">
      {list.map((a) => {
        const href = safeHref(a.url);
        const title = a.title || a.name;
        return (
          <li key={a.name}>
            {href ? (
              <a className="project-head-live" href={href} target="_blank" rel="noopener noreferrer">
                <span className="project-head-app">{title}</span>
                {compact ? null : <span>{displayURL(a.url)}</span>}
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

/** What the change plans' history is read again for: the change, its steps' states, and the builds. */
function historyKey(data) {
  if (!data?.project) return '';
  const c = data.change;
  const states = Array.isArray(c?.progress) ? c.progress.map((p) => p?.state ?? '').join(',') : '';
  const b = currentBuild(data);
  return [c?.id, c?.status, states, b?.id, b?.status, data.builds?.length ?? 0].join('|');
}

function ProjectSkeleton() {
  return (
    <Page wide className="project-page">
      <div className="project-head" aria-busy="true" aria-label="Loading the project">
        <Skeleton width={90} height={14} />
        <Skeleton width={260} height={28} />
      </div>
      <div className="project-shell is-loading">
        <div className="project-main-skeleton">
          <div className="card">
            <Skeleton width="40%" height={14} />
            <Skeleton width="70%" height={22} />
            <Skeleton width="90%" height={14} />
          </div>
          <div className="card tile-group">
            <Skeleton width="30%" height={14} />
            <div className="tile-grid">
              {[0, 1, 2, 3].map((i) => (
                <Skeleton key={i} width={56} height={56} radius={999} className="tile-skeleton" />
              ))}
            </div>
          </div>
        </div>
      </div>
    </Page>
  );
}

/**
 * The home screen's top: the app as it stands. What is being built (its
 * progress is the card above this, the same one its own screen shows in
 * full), a change that waits, what went wrong, and the live app with its
 * address and its other apps. Under it, the tiles.
 */
function HomeTop({ view, data, wide, onOpenChat }) {
  const { project, spec } = view;
  const preview = spec?.design?.message_id ? designURL(project.id, spec.design.message_id) : null;
  const shown = view.building || view.failed || view.live;
  return (
    <>
      {view.building && view.live ? <LiveLine project={project} /> : null}
      <ChangeNote projectId={project.id} view={view} />
      {view.failed ? (
        <FailureCard project={project} build={view.build}>
          <div className="home-actions">
            <button type="button" className="btn btn-secondary btn-md" onClick={onOpenChat}>
              <Icon name="chat" size={16} />
              <span>Tell the planner</span>
            </button>
            {view.showsBuild ? (
              <Link className="btn btn-ghost btn-md" to={projectPath(project.id, 'build')} state={IN_PROJECT}>
                <span>See how far it got</span>
                <Icon name="arrowRight" size={16} />
              </Link>
            ) : null}
          </div>
        </FailureCard>
      ) : null}
      {view.live && !view.building ? (
        <LiveCard
          project={project}
          changing={view.changing}
          steps={view.steps}
          preview={preview}
          inGallery={Boolean(data.gallery?.shown)}
          compact={!wide}
        >
          <ProjectApps apps={project.apps} compact={!wide} />
        </LiveCard>
      ) : null}
      {view.live && view.building ? <ProjectApps apps={project.apps} compact={!wide} /> : null}
      {!shown && !view.planFailed ? (
        <SectionEmpty
          icon="rocket"
          title="Your app is on its way"
          action={
            <button type="button" className="btn btn-secondary btn-md" onClick={onOpenChat}>
              <Icon name="chat" size={16} />
              <span>Ask the planner</span>
            </button>
          }
        >
          {projectStatus(project.status).label}. The planner can tell you where it stands.
        </SectionEmpty>
      ) : null}
    </>
  );
}

export default function ProjectPage() {
  const { id, '*': rest = '' } = useParams();
  const navigate = useNavigate();
  const location = useLocation();
  const wide = useWide();
  const [data, setData] = useState(null);
  const [error, setError] = useState(null);
  const [refreshError, setRefreshError] = useState(null);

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
    setData((d) => {
      if (d?.spec?.status === 'proposed') return { ...d, spec: { ...d.spec, palette: choice.palette } };
      // A live app's redesign: the palette its designs are made in, the design chosen before let go.
      if (d?.redesign) return { ...d, redesign: { ...d.redesign, palette: choice.palette, design: undefined } };
      return d;
    });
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
  const [seen, setSeen] = useState({ palettes: false, designs: false, questions: false });
  const onCards = useCallback((next) => {
    setSeen((s) =>
      s.palettes === next.palettes && s.designs === next.designs && s.questions === Boolean(next.questions)
        ? s
        : { palettes: next.palettes, designs: next.designs, questions: Boolean(next.questions) },
    );
  }, []);

  // --- Where things are: the section shown, and where the chat is -------------

  const view = data?.project ? projectView(data, { account, upgraded, history }) : null;
  const started = Boolean(view?.started);
  const asked = rest.split('/')[0] || '';
  const section = SECTION_IDS.has(asked) && asked !== 'chat' ? asked : '';
  const [closed, setClosed] = useDockClosed();

  // The chat is the page before the project has an app; after, a screen of
  // its own on a phone, docked beside the sections on a desktop.
  let place = 'hidden';
  if (!wide) {
    if (!started) place = section ? 'hidden' : 'page';
    else if (asked === 'chat') place = 'overlay';
  } else if (!started && !section) place = 'main';
  else if (!closed) place = 'docked';
  const chatShown = place !== 'hidden';
  const chatShownRef = useRef(chatShown);
  chatShownRef.current = chatShown;

  // An old address of the page (#walkthrough, #project-state), one of no
  // section, and the chat's own where it has no screen of its own go where
  // they now are.
  useEffect(() => {
    if (!data?.project) return;
    const hash = location.hash.replace(/^#/, '');
    let to = null;
    if (hash && Object.hasOwn(HASH_SECTIONS, hash)) to = projectPath(id, HASH_SECTIONS[hash]);
    else if (asked && !SECTION_IDS.has(asked)) to = projectPath(id);
    else if (asked === 'chat' && (wide || !started)) {
      to = projectPath(id);
      if (wide) setClosed(false);
    }
    if (to) navigate(to, { replace: true, state: location.state });
  }, [data?.project, location.hash, location.state, asked, id, wide, started, navigate, setClosed]);

  /** Back from a section, or from the chat's own screen: where it was opened from, else home. */
  const back = useCallback(() => {
    if (location.state?.inProject) navigate(-1);
    else navigate(projectPath(id), { replace: true });
  }, [id, location.state, navigate]);

  // A section opened from inside the page: Back comes back here.
  const goTo = useCallback(
    (to) => {
      if (to === asked) return;
      navigate(projectPath(id, to), { state: IN_PROJECT });
    },
    [asked, id, navigate],
  );

  // A card of the planner's, the newest of a kind, brought into view in the chat.
  const showCard = useCallback((kind) => {
    const found = document.querySelectorAll(`[data-card-kind="${kind}"]`);
    const el = found[found.length - 1];
    if (!el) return;
    el.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
    el.focus?.({ preventScroll: true });
  }, []);

  // Opens the chat where it is closed, then shows the card asked for; open
  // already, its box takes the typing, or the card is shown.
  const pendingCard = useRef(null);
  const openChat = useCallback(
    (kind = null) => {
      if (chatShownRef.current) {
        if (kind) showCard(kind);
        else document.querySelector('.project-chat .composer-input')?.focus();
        return;
      }
      pendingCard.current = kind;
      if (wide) setClosed(false);
      else if (!started) navigate(projectPath(id));
      else navigate(projectPath(id, 'chat'), { state: IN_PROJECT });
    },
    [id, navigate, setClosed, showCard, started, wide],
  );

  // Redesign (the Design section): the chat opened with the words that ask
  // the planner for a new look in its box, for the customer to finish.
  const [chatSeed, setChatSeed] = useState(null);
  const redesign = useCallback(
    (text) => {
      setChatSeed({ text });
      openChat();
    },
    [openChat],
  );
  // The redesign as the chat moves it on: a design picked in it.
  const onRedesign = useCallback((picked) => {
    if (picked) setData((d) => (d ? { ...d, redesign: picked } : d));
  }, []);

  const closeChat = useCallback(() => {
    if (wide) setClosed(true);
    else back();
  }, [back, setClosed, wide]);

  // The newest card of a kind in the chat (the plan card points to them).
  const onShow = useCallback((kind) => openChat(kind), [openChat]);

  // The plan or the change the planner wrote: its own screen.
  const onReview = useCallback((kind) => goTo(kind === 'change' ? 'changes' : 'spec'), [goTo]);

  // A moment's own place: the card it asks about in the chat, the plan or
  // the change, else the app's state on the home screen.
  const onMoment = useCallback(
    (moment) => {
      if (moment?.kind === MOMENT.NEEDS_YOU) {
        if (moment.need === 'change' || moment.need === 'plan') return onReview(moment.need === 'change' ? 'change' : 'spec');
        if (moment.need === 'designs' || moment.need === 'palettes' || moment.need === 'questions') return openChat(moment.need);
        return openChat();
      }
      goTo('');
      return undefined;
    },
    [goTo, onReview, openChat],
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

  // The planner's answer while the chat is closed lights its button.
  const [answered, setAnswered] = useState(false);
  const onTurn = useCallback(
    (turn) => {
      tell(momentOfTurn(turn));
      if (!chatShownRef.current) setAnswered(true);
    },
    [tell],
  );
  useEffect(() => {
    if (chatShown) setAnswered(false);
  }, [chatShown]);

  // Opened, the chat takes focus at its close button, and its card where one
  // was asked for; closed, its button does.
  const closeRef = useRef(null);
  const fabRef = useRef(null);
  const lastPlace = useRef(null);
  useEffect(() => {
    const before = lastPlace.current;
    lastPlace.current = place;
    if (before === null || before === place) return undefined;
    if (before === 'hidden' && (place === 'overlay' || place === 'docked')) closeRef.current?.focus({ preventScroll: true });
    else if (place === 'hidden' && (before === 'overlay' || before === 'docked')) fabRef.current?.focus({ preventScroll: true });
    if (place === 'hidden' || !pendingCard.current) return undefined;
    const kind = pendingCard.current;
    pendingCard.current = null;
    // Once the chat is drawn where it now is.
    const t = setTimeout(() => showCard(kind), 40);
    return () => clearTimeout(t);
  }, [place, showCard]);

  // Over the whole screen, Escape closes the chat, and the page under it stays put.
  useEffect(() => {
    if (place !== 'overlay') return undefined;
    const onKey = (e) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (e.target?.closest?.('.attach-app, .dialog-backdrop')) return;
      closeChat();
    };
    document.addEventListener('keydown', onKey);
    const { overflow } = document.body.style;
    document.body.style.overflow = 'hidden';
    return () => {
      document.removeEventListener('keydown', onKey);
      document.body.style.overflow = overflow;
    };
  }, [place, closeChat]);

  // A section opened is read from its top, its title in focus; back home,
  // the tile it was opened from has focus again.
  const headingRef = useRef(null);
  const lastSection = useRef(null);
  useEffect(() => {
    if (!data?.project) return;
    const before = lastSection.current;
    lastSection.current = section;
    if (before === null || before === section) return;
    document.documentElement.scrollTop = 0;
    document.body.scrollTop = 0;
    if (section) headingRef.current?.focus({ preventScroll: true });
    else document.querySelector(`.tile[data-section-link="${before}"]`)?.focus({ preventScroll: false });
  }, [data?.project, section]);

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
  // A going back to an earlier version is no build of the app, but it tells
  // the chat as it ends too.
  const building = data.build ?? currentBuild(data);
  const watchNotices = isActiveBuild(building) && !isBackgroundBuild(building);
  const sections = sectionsOf(view);
  const current = sections.find((s) => s.id === section) ?? null;
  const title = current?.label ?? sectionTitle(section);

  // The planner waits for the customer: questions to answer, a palette or a design to pick.
  const waiting =
    seen.questions ||
    (data.spec?.status === 'proposed' && (data.spec.palette ? seen.designs : seen.palettes));
  const lit = chatShown ? null : waiting ? 'waiting' : answered ? 'answered' : null;

  // A phone shows one screen at a time: the chat, a section, or home.
  const phoneSection = !wide && Boolean(section);
  const mainHidden = place === 'page' || place === 'main' || place === 'overlay';
  const headHidden = phoneSection || place === 'overlay';
  const fab = place === 'hidden';

  // The build's progress is one card, followed while there is a build: on
  // top of home while it is built, in full on its own screen.
  const buildShown = view.showsBuild && (section === 'build' || (section === '' && view.building));
  const progress = view.showsBuild ? (
    <BuildProgress
      key={view.build.id}
      projectId={project.id}
      build={view.build}
      spec={data.spec}
      change={view.plan}
      onFinished={onBuildFinished}
      onProgress={onBuildProgress}
      title={!view.active ? 'How far it got' : undefined}
      compact={section !== 'build'}
      more={
        <Link className="btn btn-secondary btn-md build-more" to={projectPath(project.id, 'build')} state={IN_PROJECT}>
          <span>See it being built</span>
          <Icon name="arrowRight" size={16} />
        </Link>
      }
    />
  ) : null;

  const changeCard = view.showChange ? (
    <ChangeCard
      projectId={project.id}
      change={view.change}
      buildActive={view.active && !view.background}
      waitsFor={view.waitsFor}
      amended={view.amended}
      onBuildStarted={onBuildStarted}
      onWaiting={onChangeWaiting}
      onResumed={onChangeWaiting}
    />
  ) : null;

  const openChatButton = (words) => (
    <button type="button" className="btn btn-secondary btn-md" onClick={() => openChat()}>
      <Icon name="chat" size={16} />
      <span>{words}</span>
    </button>
  );

  let content = null;
  switch (section) {
    case '':
      content = (
        <>
          <HomeTop view={view} data={data} wide={wide} onOpenChat={() => openChat()} />
          {watchNotices ? <PushOffer installOnly /> : null}
          <HomeTiles projectId={project.id} sections={sections} />
        </>
      );
      break;
    case 'build':
      content = view.showsBuild ? null : (
        <SectionEmpty icon="tool" title="Nothing is being built right now">
          When RAK builds your app, or a change to it, you can watch it here, step by step.
        </SectionEmpty>
      );
      break;
    case 'changes':
      content = changeCard ?? (
        <SectionEmpty icon="spark" title="No change waits for you" action={openChatButton('Tell the planner')}>
          Tell the planner what you’d like to be different. It writes the change up for you to read and accept.
        </SectionEmpty>
      );
      break;
    case 'spec':
      content = data.spec ? (
        <SpecCard spec={data.spec} build={view.build} preparing={view.background} seen={seen} onShow={onShow} />
      ) : (
        <SectionEmpty title="Your plan appears here" action={openChatButton('Chat with the planner')}>
          Once the planner knows enough, it writes a plan for your app. Then you pick a palette and a design, and RAK builds it.
        </SectionEmpty>
      );
      break;
    case 'plan':
      content = view.plans.length ? (
        <ChangePlans plans={view.plans} all={history.list ?? []} error={history.error} onRetry={history.reload} />
      ) : history.error ? (
        <ErrorNote error={history.error} title="Your changes didn’t load." onRetry={history.reload} />
      ) : (
        <SectionEmpty icon="list" title="Nothing changed yet">
          Each change you accept is built step by step, and listed here once it is.
        </SectionEmpty>
      );
      break;
    case 'builds':
      content = view.finished.length ? (
        <BuildHistory projectId={project.id} builds={view.finished} spec={data.spec} changes={history.list ?? []} />
      ) : (
        <SectionEmpty icon="clock" title="No build has finished yet">
          Each build RAK finishes is listed here, with how it was built.
        </SectionEmpty>
      );
      break;
    case 'walkthrough':
      content = view.live ? (
        <WalkthroughCard key={`walkthrough-${project.id}`} projectId={project.id} version={walkthroughSeen} />
      ) : null;
      break;
    case 'design':
      content = view.live ? (
        <Design
          key={`design-${project.id}`}
          projectId={project.id}
          version={`${historyKey(data)}|${data.redesign?.id ?? ''}|${data.redesign?.status ?? ''}`}
          onRedesign={redesign}
        />
      ) : null;
      break;
    case 'versions':
      content = view.live ? (
        <Versions
          key={`versions-${project.id}`}
          projectId={project.id}
          refreshKey={historyKey(data)}
          onChanged={onBuildFinished}
          nothing={
            <SectionEmpty icon="history" title="No versions yet">
              Each step and change of your app that goes live is kept here, so you can go back to an earlier one.
            </SectionEmpty>
          }
        />
      ) : null;
      break;
    case 'android':
      content = view.live ? (
        <AndroidApp
          key={project.id}
          projectId={project.id}
          nothing={
            <SectionEmpty icon="phone" title="No Android app here yet">
              An Android app of your app can be made once it is live at its own address.
            </SectionEmpty>
          }
        />
      ) : null;
      break;
    case 'payments':
      content = view.live ? (
        <Payments
          key={`payments-${project.id}`}
          projectId={project.id}
          mainApp={project.apps?.length ? project.name : ''}
          nothing={
            <SectionEmpty icon="card" title="No online payments here yet">
              Your app can take payments online, into your own Razorpay account, once RAK offers it here.
            </SectionEmpty>
          }
        />
      ) : null;
      break;
    case 'domain':
      content = view.live ? (
        <OwnDomain
          key={`domain-${project.id}`}
          projectId={project.id}
          nothing={(why) =>
            why === 'not_live' ? (
              <SectionEmpty icon="globe" title="Here once your app is live">
                A domain of your own can be added while your app is live and its latest build is done.
              </SectionEmpty>
            ) : (
              <SectionEmpty icon="globe" title="Own domains aren’t set up here yet">
                Your app answers at its RAK address. Serving it at a domain you own isn’t open here yet.
              </SectionEmpty>
            )
          }
        />
      ) : null;
      break;
    case 'data':
      content = view.live ? <BringYourData key={`data-${project.id}`} projectId={project.id} /> : null;
      break;
    case 'test-numbers':
      content = view.testNumbers ? (
        <TestNumbers
          projectId={project.id}
          planName={account.plan.name}
          nothing={
            <SectionEmpty icon="key" title="No test numbers needed">
              Your plan sends real sign-in codes by text message, so anyone can sign in to your app with their own number.
            </SectionEmpty>
          }
        />
      ) : null;
      break;
    case 'go-pro':
      content = upgraded ? (
        <GoProThanks product={upgraded} />
      ) : view.goPro ? (
        <GoProNext project={project} steps={view.steps} build={view.build} account={account} onPaid={onPaid} />
      ) : null;
      break;
    default:
      content = null;
  }
  if (content === null && section && section !== 'build') {
    const afterLive =
      section === 'walkthrough' ||
      section === 'versions' ||
      section === 'design' ||
      section === 'android' ||
      section === 'payments' ||
      section === 'domain' ||
      section === 'data';
    content = (
      <SectionEmpty
        icon={current?.icon ?? 'doc'}
        title={afterLive ? 'Here once your app is live' : 'Nothing here right now'}
        action={
          <Link className="btn btn-secondary btn-md" to={projectPath(project.id)}>
            <Icon name="home" size={16} />
            <span>{started ? 'Back to your project' : 'Back to the chat'}</span>
          </Link>
        }
      >
        {afterLive ? 'This part of your project opens once your app is live.' : 'There is nothing to show here for your project now.'}
      </SectionEmpty>
    );
  }

  let sectionHead = null;
  if (section && !wide) {
    sectionHead = (
      <div className="section-bar">
        <button type="button" className="icon-btn section-back" aria-label="Back" onClick={back}>
          <Icon name="arrowLeft" size={18} />
        </button>
        <div className="section-bar-words">
          <p className="section-bar-project">{project.name}</p>
          <h1 className="section-bar-title" ref={headingRef} tabIndex={-1}>
            {title}
          </h1>
        </div>
      </div>
    );
  } else if (section) {
    sectionHead = (
      <h2 className="section-title" ref={headingRef} tabIndex={-1}>
        {title}
      </h2>
    );
  }

  const pageClass = [
    'project-page',
    place === 'page' ? 'is-chat-page' : '',
    place === 'overlay' ? 'is-chat-open' : '',
    phoneSection ? 'is-section' : '',
    fab ? 'has-fab' : '',
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <Page wide className={pageClass}>
      {headHidden ? null : (
        <div className="project-head">
          <BackLink to="/projects">Projects</BackLink>
          <div className="project-title-row">
            <h1>{project.name}</h1>
            <Badge tone={status.tone} pulse={status.tone === 'progress'}>
              {status.label}
            </Badge>
            {!wide && !started && data.spec ? (
              <Link className="project-head-plan" to={projectPath(project.id, 'spec')} state={IN_PROJECT}>
                <Icon name="doc" size={16} />
                <span>Your plan</span>
                {data.spec.status === 'proposed' ? (
                  <>
                    <span className="tile-badge is-accent" aria-hidden="true" />
                    <span className="visually-hidden">, waiting for you</span>
                  </>
                ) : null}
              </Link>
            ) : null}
          </div>
        </div>
      )}

      <div className="project-shell" data-chat={place}>
        {wide ? <ProjectNav projectId={project.id} sections={sections} current={section} started={started} liveURL={live} /> : null}

        <div
          className="project-main"
          role={section ? undefined : 'region'}
          aria-label={section ? undefined : 'Home'}
          hidden={mainHidden}
        >
          {sectionHead}
          {refreshError ? <ErrorNote error={refreshError} title="This may be out of date." onRetry={refresh} compact /> : null}
          <div className="project-build-slot" hidden={!buildShown}>
            {progress}
          </div>
          {content}
        </div>

        <div className="project-chat" data-place={place} hidden={!chatShown}>
          {place === 'docked' || place === 'overlay' ? (
            <ChatBar ref={closeRef} place={place} projectName={project.name} onClose={closeChat} />
          ) : null}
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
            shown={chatShown}
            redesign={data.redesign ?? null}
            seed={chatSeed}
            onRedesign={onRedesign}
          />
        </div>
      </div>

      {fab ? <ChatFab ref={fabRef} lit={lit} onOpen={() => openChat()} /> : null}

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
