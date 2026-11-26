import { useId, useLayoutEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { galleryPreviewURL } from '../../api/rak.js';
import { signInPath, useAuth } from '../../auth/AuthContext.jsx';
import Icon from '../../components/Icon.jsx';
import { Button, ButtonLink, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { safeHref } from '../../lib/format.js';
import '../../styles/gallery.css';

// Built with RAK (docs/plans/live-build/R5.md): the apps RAK has built on its
// Free plan, each a card with its home screen, its name, what it is, and Open
// the app. The screen is the design the app was built from, served by RAK
// with nothing able to run (no script, no form, no request but its fonts and
// photos), never the live app: a Free app sleeps when nobody visits, and a
// card that loaded it would wake it. Only Open the app does.

/** The size a design is drawn at: a phone's screen, shrunk to the card. */
const PHONE = { width: 390, height: 844 };

/** How wide an element is, as it changes. */
function useWidth(ref) {
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return undefined;
    setWidth(el.clientWidth);
    if (typeof ResizeObserver === 'undefined') return undefined;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, [ref]);
  return width;
}

/**
 * The app's home screen at a phone's width, shrunk to the card's: loaded
 * only once the card comes near the screen, sandboxed with nothing allowed.
 */
function GalleryScreen({ app }) {
  const box = useRef(null);
  const width = useWidth(box);
  const [loaded, setLoaded] = useState(false);
  const scale = width > 0 ? width / PHONE.width : 0.5;
  if (!app.has_preview) {
    return (
      <div className="gallery-phone is-bare" aria-hidden="true">
        <span className="gallery-initial">{(app.name || '?').trim().charAt(0).toUpperCase()}</span>
      </div>
    );
  }
  return (
    <div ref={box} className="gallery-phone" aria-hidden="true">
      <iframe
        className={`gallery-frame${loaded ? ' is-loaded' : ''}`}
        src={galleryPreviewURL(app.slug)}
        title={`${app.name}: its home screen`}
        sandbox=""
        loading="lazy"
        referrerPolicy="no-referrer"
        tabIndex={-1}
        onLoad={() => setLoaded(true)}
        style={{ width: PHONE.width, height: PHONE.height, transform: `scale(${scale})` }}
      />
    </div>
  );
}

/** One app of the gallery. */
export function GalleryCard({ app }) {
  const titleId = useId();
  const href = safeHref(app.live_url);
  return (
    <li className="gallery-card" aria-labelledby={titleId}>
      <GalleryScreen app={app} />
      <div className="gallery-words">
        <h3 id={titleId} className="gallery-name">
          {app.name}
        </h3>
        {app.description ? <p className="gallery-line">{app.description}</p> : null}
      </div>
      {href ? (
        <ButtonLink
          variant="secondary"
          size="sm"
          className="gallery-open"
          href={href}
          target="_blank"
          rel="noopener noreferrer"
          iconAfter="external"
          aria-describedby={titleId}
        >
          Open the app
        </ButtonLink>
      ) : null}
    </li>
  );
}

/** Cards in the shape of the gallery's, while it loads. */
export function GallerySkeleton({ count = 6 }) {
  return (
    <ul className="gallery-grid" aria-label="Loading the apps" aria-busy="true">
      {Array.from({ length: count }, (_, i) => (
        <li key={i} className="gallery-card">
          <span className="gallery-phone is-loading">
            <Skeleton width="100%" height="100%" radius={0} />
          </span>
          <div className="gallery-words">
            <Skeleton width="70%" height={16} />
            <Skeleton width="90%" height={12} />
          </div>
        </li>
      ))}
    </ul>
  );
}

/** The gallery with nothing in it yet. */
export function GalleryEmpty() {
  const auth = useAuth();
  const to = auth.status === 'signed_in' ? '/projects' : signInPath('/projects');
  return (
    <div className="empty card gallery-empty">
      <span className="empty-icon">
        <Icon name="spark" size={22} />
      </span>
      <h2>The first apps are being built</h2>
      <p className="muted">Apps made on RAK’s Free plan show here as soon as they’re live.</p>
      <Link to={to} className="btn btn-primary btn-md">
        <span>Build yours</span>
      </Link>
    </div>
  );
}

/**
 * The gallery as useGallery() reads it: loading, failed, empty, or its apps,
 * with Load more where `more` is set and there are more.
 */
export default function GalleryShelf({ gallery, label = 'Apps built with RAK', skeletons = 6, more = false }) {
  const { apps, next, error, reload, loadMore, loadingMore, moreError } = gallery;
  if (error) return <ErrorNote error={error} title="The gallery didn’t load." onRetry={reload} />;
  if (!apps) return <GallerySkeleton count={skeletons} />;
  if (!apps.length) return <GalleryEmpty />;
  return (
    <>
      <ul className="gallery-grid" aria-label={label}>
        {apps.map((app) => (
          <GalleryCard key={app.slug} app={app} />
        ))}
      </ul>
      {more && moreError ? <ErrorNote error={moreError} title="More apps didn’t load." onRetry={loadMore} compact /> : null}
      {more && next && !moreError ? (
        <div className="gallery-more">
          <Button variant="secondary" onClick={loadMore} busy={loadingMore}>
            Load more
          </Button>
        </div>
      ) : null}
    </>
  );
}
