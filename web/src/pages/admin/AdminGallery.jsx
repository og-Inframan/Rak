import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { getAdminGallery, setGalleryFeatured, setGalleryHidden } from '../../api/rak.js';
import Icon from '../../components/Icon.jsx';
import { Badge, Button, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import { dayWords, planName } from '../../lib/plans.js';
import { GALLERY_PATH } from '../gallery/GalleryNotice.jsx';
import '../../styles/gallery.css';

/** Where an app stands in the gallery, in words. */
function standing(app, plans) {
  if (app.hidden) return { label: 'Hidden', tone: 'err' };
  if (app.featured && app.shown) return { label: 'Featured', tone: 'ok' };
  if (app.shown) return { label: 'In the gallery', tone: 'ok' };
  if (app.plan && app.plan !== 'free') return { label: `${planName(app.plan, plans)}: kept out`, tone: 'neutral' };
  return { label: 'Not shown', tone: 'neutral' };
}

function AppRow({ app, plans, busy, disabled, onToggle, onFeature }) {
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
            {!app.hidden && app.featured && app.featured_at ? (
              <span className="admin-until">since {dayWords(app.featured_at)}</span>
            ) : null}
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
          variant={app.featured ? 'secondary' : 'ghost'}
          size="sm"
          busy={busy === 'featured'}
          disabled={disabled || (busy != null && busy !== 'featured')}
          onClick={() => onFeature(app)}
          aria-label={app.featured ? `Stop featuring ${app.name} in the gallery` : `Feature ${app.name} in the gallery`}
        >
          {app.featured ? 'Stop featuring' : 'Feature'}
        </Button>
        <Button
          variant={app.hidden ? 'secondary' : 'ghost'}
          size="sm"
          busy={busy === 'hidden'}
          disabled={disabled || (busy != null && busy !== 'hidden')}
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
 * owner's is unless hidden, a paid owner's is kept out unless featured.
 * Feature puts any live app in, before the rest, whatever its owner's plan;
 * Hide from gallery takes one out for good, whatever plan its owner is on
 * later, featured or not; Show again puts it back.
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

  /** Writes one of an app's switches, and puts its row as it is now. */
  const write = async (app, what, call, said) => {
    setWorking({ id: app.project_id, what });
    setActionError(null);
    setDone('');
    try {
      const row = await call();
      if (row) setApps((list) => list?.map((a) => (a.project_id === row.project_id ? row : a)) ?? list);
      else await load();
      setDone(said(row ?? app));
    } catch (err) {
      setActionError(err);
    } finally {
      setWorking(null);
    }
  };

  const toggle = (app) =>
    write(
      app,
      'hidden',
      () => setGalleryHidden(app.project_id, !app.hidden),
      () => (app.hidden ? `${app.name} is back in the gallery.` : `${app.name} is hidden from the gallery.`),
    );

  const feature = (app) =>
    write(
      app,
      'featured',
      () => setGalleryFeatured(app.project_id, !app.featured),
      (row) =>
        app.featured
          ? `${app.name} is no longer featured.`
          : row.hidden
            ? `${app.name} is featured, but stays out of the gallery while it is hidden.`
            : `${app.name} is featured in the gallery.`,
    );

  return (
    <section className="admin-gallery" aria-labelledby="admin-gallery-title">
      <div className="admin-gallery-head">
        <h2 id="admin-gallery-title">Built with RAK</h2>
        <p className="muted">
          Every live app. A Free owner’s is in <Link to={GALLERY_PATH}>the gallery</Link> unless you hide it; a paid owner’s is
          kept out unless you feature it. A featured app comes first, whatever its owner’s plan. A hide stays, whatever plan
          its owner is on later, and wins over a feature.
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
              busy={working?.id === app.project_id ? working.what : null}
              disabled={working != null && working.id !== app.project_id}
              onToggle={toggle}
              onFeature={feature}
            />
          ))}
        </ul>
      ) : (
        <p className="muted">No app is live yet.</p>
      )}
    </section>
  );
}
