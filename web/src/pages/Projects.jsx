import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { createProject, listProjects } from '../api/rak.js';
import { Page } from '../components/Layout.jsx';
import Dialog from '../components/Dialog.jsx';
import Icon from '../components/Icon.jsx';
import { Badge, Button, ErrorNote, Skeleton } from '../components/ui.jsx';
import { displayURL, safeHref, timeAgo } from '../lib/format.js';
import { projectStatus } from '../lib/words.js';

const NAME_MAX = 80;

function NewProjectDialog({ open, onClose }) {
  const navigate = useNavigate();
  const inputId = useId();
  const input = useRef(null);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (open) {
      setName('');
      setError(null);
      setBusy(false);
    }
  }, [open]);

  const submit = async (e) => {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) return;
    setBusy(true);
    setError(null);
    try {
      const project = await createProject(trimmed);
      navigate(`/projects/${encodeURIComponent(project.id)}`);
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

export default function Projects() {
  const [projects, setProjects] = useState(null);
  const [error, setError] = useState(null);
  const [creating, setCreating] = useState(false);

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
        <Button variant="primary" icon="plus" onClick={() => setCreating(true)}>
          New project
        </Button>
      </div>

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
            Start one and tell the planner what your business needs. It asks what it must know, then writes a plan for you to
            approve.
          </p>
          <Button variant="primary" icon="plus" onClick={() => setCreating(true)}>
            New project
          </Button>
        </div>
      ) : (
        <ul className="project-grid">
          {projects.map((project) => (
            <ProjectCard key={project.id} project={project} />
          ))}
        </ul>
      )}

      <NewProjectDialog open={creating} onClose={() => setCreating(false)} />
    </Page>
  );
}
