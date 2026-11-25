import { useCallback, useEffect, useRef, useState } from 'react';
import { useParams } from 'react-router-dom';
import { getProject } from '../../api/rak.js';
import { BackLink, Page } from '../../components/Layout.jsx';
import Icon from '../../components/Icon.jsx';
import { Badge, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import { isActiveBuild, projectStatus } from '../../lib/words.js';
import BuildProgress from './BuildProgress.jsx';
import Chat from './Chat.jsx';
import SpecCard from './SpecCard.jsx';
import { ChangeCard, FailureCard, LiveCard } from './StateCards.jsx';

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

function ProjectState({ data, onBuildStarted, onBuildFinished, specRef, changeRef }) {
  const { project, spec, change } = data;
  const build = currentBuild(data);
  const active = isActiveBuild(build);
  const failed = !active && (build?.status === 'failed' || project.status === 'failed');
  const changing = project.status === 'changing' || (active && Boolean(project.live_url));
  // An accepted change is shown while its build runs; one whose build failed is the failure card's.
  const showChange = change && (change.status === 'proposed' || (change.status === 'accepted' && active));
  const nothingYet = !spec && !build && !project.live_url;

  return (
    <div className="state-stack">
      {project.live_url ? <LiveCard project={project} changing={changing} /> : null}
      {failed ? <FailureCard project={project} build={build} /> : null}
      {build && (active || failed) ? (
        <BuildProgress
          key={build.id}
          projectId={project.id}
          build={build}
          onFinished={onBuildFinished}
          title={failed ? 'How far it got' : undefined}
        />
      ) : null}
      {showChange ? (
        <ChangeCard ref={changeRef} projectId={project.id} change={change} buildActive={active} onBuildStarted={onBuildStarted} />
      ) : null}
      {spec ? (
        <SpecCard ref={specRef} projectId={project.id} spec={spec} buildActive={active} onBuildStarted={onBuildStarted} />
      ) : null}
      {nothingYet ? (
        <div className="card state-empty">
          <span className="empty-icon">
            <Icon name="doc" size={20} />
          </span>
          <h2 className="card-title">Your plan appears here</h2>
          <p className="muted small">
            Once the planner knows enough, it writes a plan for your app. Read it, ask for changes, then press Build it.
          </p>
        </div>
      ) : null}
      {build && build.status === 'succeeded' && !active ? (
        <PastBuild key={build.id} projectId={project.id} build={build} />
      ) : null}
    </div>
  );
}

/** On a phone the state is below the chat: this says what it holds, and jumps there. */
function StateStrip({ data }) {
  const build = currentBuild(data);
  let text = null;
  let tone = '';
  if (isActiveBuild(build)) text = 'Your app is being built';
  else if (data.change?.status === 'proposed') text = 'A change waits for you';
  else if (data.spec?.status === 'proposed') text = 'Your plan is ready to review';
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

  const refresh = useCallback(() => load({ quiet: true }), [load]);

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

  const onBuildStarted = useCallback(
    (build) => {
      if (build) {
        setData((d) =>
          d
            ? {
                ...d,
                build,
                builds: [build, ...d.builds.filter((b) => b.id !== build.id)],
                spec: build.spec_id && d.spec?.id === build.spec_id ? { ...d.spec, status: 'accepted' } : d.spec,
                change: build.change_id && d.change?.id === build.change_id ? { ...d.change, status: 'accepted' } : d.change,
                project: { ...d.project, status: d.project.live_url ? 'changing' : 'building', error: '' },
              }
            : d,
        );
      }
      refresh();
    },
    [refresh],
  );

  const onReview = useCallback((kind) => {
    const el = (kind === 'change' ? changeRef : specRef).current;
    if (!el) return;
    el.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
    el.focus?.({ preventScroll: true });
  }, []);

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

  return (
    <Page wide className="project-page">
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
      </div>

      <StateStrip data={data} />

      <div className="project-layout">
        <Chat projectId={project.id} onSpec={onSpec} onChange={onChange} onAnswered={refresh} onReview={onReview} />
        <aside className="project-state" id="project-state" aria-label="Your app">
          {refreshError ? <ErrorNote error={refreshError} title="This may be out of date." onRetry={refresh} compact /> : null}
          <ProjectState
            data={data}
            onBuildStarted={onBuildStarted}
            onBuildFinished={refresh}
            specRef={specRef}
            changeRef={changeRef}
          />
        </aside>
      </div>
    </Page>
  );
}
