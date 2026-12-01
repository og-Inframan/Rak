import { useId, useState } from 'react';
import { Link } from 'react-router-dom';
import Icon from '../../components/Icon.jsx';
import { Card } from '../../components/ui.jsx';
import { changeName, changeOfBuild, estimateWords, failedStep, planProgress } from '../../lib/changes.js';
import { displayURL, safeHref, timeAgo } from '../../lib/format.js';
import { buildTitle, buildsChange } from '../../lib/words.js';
import BuildProgress from './BuildProgress.jsx';
import { GROUPS, IN_PROJECT, projectPath } from './sections.js';
import { changeWaitsFor } from './StateCards.jsx';

/** A tile's or a link's badge, said to a screen reader after its name. */
function BadgeWords({ badge }) {
  return badge ? <span className="visually-hidden">, {badge.words}</span> : null;
}

/**
 * The home screen's grids: a round tile for each of the project's sections,
 * under a short heading for each group, like the home screen of a phone's
 * app. A tile opens its section; its badge says something waits there.
 */
export function HomeTiles({ projectId, sections }) {
  const titleId = useId();
  return GROUPS.map((group) => {
    const items = sections.filter((s) => s.group === group.id);
    if (!items.length) return null;
    return (
      <section key={group.id} className="card tile-group" aria-labelledby={`${titleId}-${group.id}`}>
        <h2 id={`${titleId}-${group.id}`} className="tile-group-title">
          {group.title}
        </h2>
        <ul className="tile-grid">
          {items.map((s) => (
            <li key={s.id}>
              <Link className="tile" to={projectPath(projectId, s.id)} state={IN_PROJECT} data-section-link={s.id}>
                <span className="tile-icon" aria-hidden="true">
                  <Icon name={s.icon} size={24} />
                  {s.badge ? <span className={`tile-badge is-${s.badge.tone}`} /> : null}
                </span>
                <span className="tile-label">
                  {s.label}
                  <BadgeWords badge={s.badge} />
                </span>
              </Link>
            </li>
          ))}
        </ul>
      </section>
    );
  });
}

/**
 * The side bar on a desktop: the project's home (its chat, before it has an
 * app) and each of its sections, grouped as the home screen groups them, and
 * last each live app itself, every one alike (`apps`, projectApps').
 */
export function ProjectNav({ projectId, sections, current, started, apps = [] }) {
  const link = (id, icon, label, badge = null) => (
    <Link
      key={id || 'home'}
      className="project-nav-link"
      to={projectPath(projectId, id)}
      state={IN_PROJECT}
      aria-current={current === id ? 'page' : undefined}
      data-section-link={id || 'home'}
      title={label}
    >
      <span className="project-nav-icon" aria-hidden="true">
        <Icon name={icon} size={20} />
        {badge ? <span className={`tile-badge is-${badge.tone}`} /> : null}
      </span>
      <span className="project-nav-label">
        {label}
        <BadgeWords badge={badge} />
      </span>
    </Link>
  );
  const live = apps.filter((a) => a.url);
  return (
    <nav className="project-nav" aria-label="Your project">
      {started ? link('', 'home', 'Home') : link('', 'chat', 'Chat with the planner')}
      {GROUPS.map((group) => {
        const items = sections.filter((s) => s.group === group.id);
        if (!items.length) return null;
        return (
          <div key={group.id} className="project-nav-group" role="group" aria-label={group.title}>
            <p className="project-nav-title" aria-hidden="true">
              {group.title}
            </p>
            {items.map((s) => link(s.id, s.icon, s.label, s.badge))}
          </div>
        );
      })}
      {live.length ? (
        <div className="project-nav-group">
          {live.map((a) => {
            const words = live.length > 1 || apps.length > 1 ? `Open ${a.title}` : 'Open your app';
            return (
              <a
                key={a.name || 'own'}
                className="project-nav-link is-out"
                href={a.url}
                target="_blank"
                rel="noopener noreferrer"
                title={words}
              >
                <span className="project-nav-icon" aria-hidden="true">
                  <Icon name="external" size={20} />
                </span>
                <span className="project-nav-label">{words}</span>
              </a>
            );
          })}
        </div>
      ) : null}
    </nav>
  );
}

/**
 * The live apps in a line each, under what is being built: each one's
 * address, and a way to open it. Every app of the project alike, by its
 * title where it has others (`apps`, projectApps').
 */
export function LiveLines({ apps }) {
  const live = apps.filter((a) => safeHref(a.url));
  if (!live.length) return null;
  const several = apps.length > 1;
  return (
    <div className="live-lines">
      {live.map((a) => {
        const href = safeHref(a.url);
        return (
          <p key={a.name || 'own'} className="live-line">
            <span className="live-line-dot" aria-hidden="true" />
            <span className="live-line-words">
              {several ? <span className="live-line-app">{a.title} </span> : null}
              {several ? 'live at ' : 'Live at '}
              <a href={href} target="_blank" rel="noopener noreferrer" className="live-line-url">
                {displayURL(a.url)}
              </a>
            </span>
            <a
              className="btn btn-ghost btn-sm"
              href={href}
              target="_blank"
              rel="noopener noreferrer"
              aria-label={several ? `Open ${a.title}` : 'Open your app'}
            >
              <span>Open</span>
              <Icon name="external" size={16} />
            </a>
          </p>
        );
      })}
    </div>
  );
}

/**
 * A change, said on the home screen in a line that opens it: one that waits
 * for the owner to read and accept, one next in line, or one that stopped
 * part way. Nothing for a change being built now: its build is on top.
 */
export function ChangeNote({ projectId, view }) {
  const { change } = view;
  if (!view.showChange || !change) return null;
  const proposed = change.status === 'proposed';
  const failed = view.planFailed;
  const next = !proposed && !failed && Boolean(view.waitsFor);
  if (!proposed && !failed && !next) return null;
  const steps = planProgress(change);
  const stuck = failed ? failedStep(change, steps) : null;
  const estimate = proposed ? estimateWords(change.estimate) : '';
  let tone = 'accent';
  let kicker = 'A change waits for you';
  let more = estimate ? `Likely to cost ${estimate}.` : 'Read it, and accept it to have it built.';
  if (failed) {
    tone = 'err';
    kicker = steps.length > 1 && stuck ? `Your change stopped at step ${stuck.n}` : 'Your change stopped';
    more = 'Your app stays live as it is. See what happened, and try again.';
  } else if (next) {
    tone = 'neutral';
    kicker = 'Your change is next';
    more = changeWaitsFor(view.waitsFor);
  }
  return (
    <Link className={`change-strip is-${tone}`} to={projectPath(projectId, 'changes')} state={IN_PROJECT}>
      <span className="change-strip-icon" aria-hidden="true">
        <Icon name={failed ? 'alert' : 'spark'} size={20} />
      </span>
      <span className="change-strip-words">
        <span className="change-strip-kicker">{kicker}</span>
        <span className="change-strip-title">
          <span className="visually-hidden">: </span>
          {changeName(change)}
        </span>
        <span className="change-strip-more">{more}</span>
      </span>
      <Icon name="arrowRight" size={18} className="change-strip-go" />
    </Link>
  );
}

/** A section with nothing in it now: what comes here, and what to do meanwhile. */
export function SectionEmpty({ icon = 'doc', title, children, action = null }) {
  return (
    <div className="card state-empty section-empty">
      <span className="empty-icon">
        <Icon name={icon} size={20} />
      </span>
      <h2 className="card-title">{title}</h2>
      {children ? <p className="muted small">{children}</p> : null}
      {action}
    </div>
  );
}

/** A build that ended, as its history names it. */
export function pastTitle(build, spec, changes) {
  const change = changeOfBuild(build, changes);
  if (build?.kind === 'change' || buildsChange(build)) return change ? `Change: ${changeName(change)}` : 'A change';
  const title = buildTitle(build, spec, change);
  return title === 'Building your app' ? 'Your app' : title;
}

function PastBuild({ projectId, build, spec, changes }) {
  const [open, setOpen] = useState(false);
  const ok = build.status === 'succeeded';
  const when = timeAgo(build.finished_at || build.updated_at || build.created_at);
  return (
    <li className="past-build">
      <div className="past-build-head">
        <span className={`past-build-dot ${ok ? 'is-ok' : 'is-err'}`} aria-hidden="true">
          <Icon name={ok ? 'check' : 'x'} size={12} />
        </span>
        <div className="past-build-words">
          <span className="past-build-title">{pastTitle(build, spec, changes)}</span>
          <span className="past-build-when">
            {ok ? 'Finished' : 'Didn’t finish'}
            {when ? ` · ${when}` : ''}
          </span>
        </div>
      </div>
      <button type="button" className="disclosure" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
        {open ? 'Hide how it was built' : 'See how it was built'}
      </button>
      {open ? <BuildProgress projectId={projectId} build={build} spec={spec} title="How it was built" /> : null}
    </li>
  );
}

/** Every build that ended, newest first: what it made, how it ended, and how it was built. */
export function BuildHistory({ projectId, builds, spec, changes }) {
  return (
    <Card className="builds-card" aria-labelledby="builds-title">
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="clock" size={14} />
          Newest first
        </span>
      </div>
      <h2 id="builds-title" className="card-title">
        What RAK built
      </h2>
      <ol className="past-builds" aria-label="Builds, newest first">
        {builds.map((b) => (
          <PastBuild key={b.id} projectId={projectId} build={b} spec={spec} changes={changes} />
        ))}
      </ol>
    </Card>
  );
}
