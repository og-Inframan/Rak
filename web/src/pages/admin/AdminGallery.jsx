import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { getAdminGallery, setGalleryHidden } from '../../api/rak.js';
import Icon from '../../components/Icon.jsx';
import { Badge, Button, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import { dayWords, planName } from '../../lib/plans.js';
import { GALLERY_PATH } from '../gallery/GalleryNotice.jsx';
import '../../styles/gallery.css';

/** Where an app stands in the gallery, in words. */
function standing(app, plans) {
  if (app.hidden) return { label: 'Hidden', tone: 'err' };
  if (app.shown) return { label: 'In the gallery', tone: 'ok' };
  if (app.plan && app.plan !== 'free') return { label: `${planName(app.plan, plans)}: kept out`, tone: 'neutral' };
  return { label: 'Not shown', tone: 'neutral' };
}

function AppRow({ app, plans, busy, disabled, onToggle }) {
  const href = safeHref(app.live_url);
  const now = standing(app, plans);
  return (
    <li className="admin-row card">
      <div className="admin-who">
        <strong className="admin-name">{app.name}</strong>
        {href ? (
          <a className="admin-app-link" href={href} target="_blank" rel="noopener noreferrer">
            {displayURL(app.live_url)}
            <Icon name="external" size={13} />
          </a>
        ) : null}
      </div>
      <dl className="admin-facts">
        <div>
          <dt>Gallery</dt>
          <dd>
            <Badge tone={now.tone}>{now.label}</Badge>
            {app.hidden && app.hidden_at ? <span className="admin-until">since {dayWords(app.hidden_at)}</span> : null}
          </dd>
        </div>
        <div>
          <dt>Owner</dt>
          <dd>{app.owner?.email}</dd>
        </div>
        <div>
          <dt>Live since</dt>
          <dd>{dayWords(app.live_at)}</dd>
        </div>
      </dl>
      <div className="admin-actions">
        <Button
          variant={app.hidden ? 'secondary' : 'ghost'}
          size="sm"
          busy={busy}
          disabled={disabled}
          onClick={() => onToggle(app)}
          aria-label={app.hidden ? `Show ${app.name} in the gallery again` : `Hide ${app.name} from the gallery`}
        >
          {app.hidden ? 'Show again' : 'Hide from gallery'}
        </Button>
      </div>
    </li>
  );
}

/**
 * Every live app, for RAK's admins, with whether it is in the gallery: a Free
 * owner's is unless hidden, a paid owner's is kept out. Hide from gallery
 * takes one out for good, whatever plan its owner is on later; Show again
 * puts it back.
 */
export default function AdminGallery({ plans = [] }) {
  const [apps, setApps] = useState(null);
  const [error, setError] = useState(null);
  const [working, setWorking] = useState(null);
  const [actionError, setActionError] = useState(null);
  const [done, setDone] = useState('');

  const load = useCallback(async () => {
    setError(null);
    try {
      setApps(await getAdminGallery());
    } catch (err) {
      if (err?.status !== 401) setError(err);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const toggle = async (app) => {
    setWorking(app.project_id);
    setActionError(null);
    setDone('');
    try {
      const row = await setGalleryHidden(app.project_id, !app.hidden);
      if (row) setApps((list) => list?.map((a) => (a.project_id === row.project_id ? row : a)) ?? list);
      else await load();
      setDone(app.hidden ? `${app.name} is back in the gallery.` : `${app.name} is hidden from the gallery.`);
    } catch (err) {
      setActionError(err);
    } finally {
      setWorking(null);
    }
  };

  return (
    <section className="admin-gallery" aria-labelledby="admin-gallery-title">
      <div className="admin-gallery-head">
        <h2 id="admin-gallery-title">Built with RAK</h2>
        <p className="muted">
          Every live app. A Free owner’s is in <Link to={GALLERY_PATH}>the gallery</Link> unless you hide it; a paid owner’s is
          kept out. A hide stays, whatever plan its owner is on later.
        </p>
      </div>
      {done ? (
        <p className="note note-ok" role="status">
          {done}
        </p>
      ) : null}
      <ErrorNote error={actionError} compact />
      {error ? (
        <ErrorNote error={error} title="The gallery’s apps didn’t load." onRetry={load} />
      ) : apps === null ? (
        <ul className="admin-list" aria-label="Loading the live apps">
          {[0, 1].map((i) => (
            <li key={i} className="admin-row card">
              <Skeleton width="40%" height={16} />
              <Skeleton width="65%" height={12} />
            </li>
          ))}
        </ul>
      ) : apps.length ? (
        <ul className="admin-list" aria-label="Live apps">
          {apps.map((app) => (
            <AppRow
              key={app.project_id}
              app={app}
              plans={plans}
              busy={working === app.project_id}
              disabled={working != null && working !== app.project_id}
              onToggle={toggle}
            />
          ))}
        </ul>
      ) : (
        <p className="muted">No app is live yet.</p>
      )}
    </section>
  );
}
