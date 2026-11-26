import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { getProPreview, makeProPreview, proPreviewDesignURL } from '../../../api/rak.js';
import Dialog from '../../../components/Dialog.jsx';
import Icon from '../../../components/Icon.jsx';
import { Button, ErrorNote, Skeleton } from '../../../components/ui.jsx';
import { DesignFrame, DesignRow, PHONE } from './DesignCards.jsx';

/** How often a preview being made is read again, until it is made. */
export const PREVIEW_POLL_MS = 6000;

/** Where Unlock with Pro goes: the account, where plans are bought. */
export const UNLOCK_PATH = '/account';

/**
 * How tall a locked design is drawn when it is shown larger: the whole page at
 * a phone's width, which the person scrolls past (the frame itself takes no
 * pointer), not one screen of it.
 */
export const LOCKED_PAGE_HEIGHT = 2600;

/**
 * The project's Pro preview (GET /api/projects/:id/pro-preview), read again
 * every PREVIEW_POLL_MS while it is made. `preview` is null for a project
 * with none, and for one that could not be read: the card is then as it
 * was. `canMake` says the customer may ask for one, which `make` does
 * (POST): the api answers it making, and it is read again until it is made.
 * `asking` is true while that is sent, and `error` is why it was refused.
 */
export function useProPreview(projectId) {
  const [state, setState] = useState({ preview: null, canMake: false });
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState(null);
  const live = useRef(true);
  const load = useCallback(async () => {
    if (!projectId) return;
    try {
      const next = await getProPreview(projectId);
      if (live.current) setState(next);
    } catch {
      // As it was: the card shows what it showed.
    }
  }, [projectId]);

  useEffect(() => {
    live.current = true;
    load();
    return () => {
      live.current = false;
    };
  }, [load]);

  const { preview } = state;
  useEffect(() => {
    if (preview?.status !== 'making') return undefined;
    const timer = setTimeout(load, PREVIEW_POLL_MS);
    return () => clearTimeout(timer);
  }, [preview, load]);

  const make = useCallback(async () => {
    if (!projectId) return;
    setAsking(true);
    setError(null);
    try {
      const next = await makeProPreview(projectId);
      if (live.current) setState({ preview: next, canMake: false });
    } catch (err) {
      if (live.current) {
        setError(err);
        // Refused (the cap filled, the plan changed): no more asking.
        if (err?.status === 409) setState((s) => ({ ...s, canMake: false }));
      }
    } finally {
      if (live.current) setAsking(false);
    }
  }, [projectId]);

  return { preview, canMake: state.canMake, make, asking, error };
}

/** The Pro badge, with its lock. */
function ProBadge() {
  return (
    <span className="badge badge-accent badge-pro">
      <Icon name="lock" size={12} />
      Pro
    </span>
  );
}

/** Unlock with Pro: to where plans are bought. */
function UnlockLink({ size = 'sm', describedBy }) {
  return (
    <Link to={UNLOCK_PATH} className={`btn btn-primary btn-${size} unlock-pro`} aria-describedby={describedBy}>
      <Icon name="lock" size={16} />
      <span>Unlock with Pro</span>
    </Link>
  );
}

/**
 * A design of the Pro preview: shown whole, as a phone holds it, but locked.
 * The frame takes no pointer and no focus (inert: no link in it is reached,
 * no form, no scroll), and there is no way to build with it: only View
 * larger, and Unlock with Pro.
 */
export function LockedDesignCard({ projectId, design, onView }) {
  const titleId = useId();
  const name = design.name || 'Pro design';
  return (
    <li className="dcard is-locked" aria-labelledby={titleId}>
      <div className="dcard-phone locked-phone" inert="" data-testid="locked-frame">
        <DesignFrame
          className="dcard-frame"
          src={proPreviewDesignURL(projectId, design.index)}
          title={`${name}: Pro's design of the home screen, locked`}
          tabIndex={-1}
        />
      </div>
      <div className="dcard-words">
        <div className="dcard-name-row">
          <h3 id={titleId} className="dcard-name">
            {name}
          </h3>
          <ProBadge />
        </div>
        {design.idea ? <p className="dcard-idea">{design.idea}</p> : null}
      </div>
      <div className="dcard-actions">
        <Button variant="secondary" size="sm" onClick={onView} aria-describedby={titleId}>
          View larger
        </Button>
        <UnlockLink describedBy={titleId} />
      </div>
    </li>
  );
}

/** A design of the Pro preview still being made. */
export function LockedDesignPlaceholder({ n }) {
  return (
    <li className="dcard is-locked is-coming" aria-label={`Pro design ${n}: being made`}>
      <div className="dcard-phone locked-phone locked-coming">
        <Skeleton width="100%" height="100%" radius={0} />
        <span className="locked-coming-words">
          <Icon name="lock" size={16} />
          Pro designs are being made…
        </span>
      </div>
      <div className="dcard-words">
        <div className="dcard-name-row">
          <Skeleton width="60%" height={20} />
          <ProBadge />
        </div>
        <Skeleton width="90%" height={14} />
      </div>
    </li>
  );
}

/**
 * A locked design, larger: the whole page at a phone's width, in a box the
 * person scrolls (the frame inside takes no pointer and no focus), with
 * Unlock with Pro and nothing to build with.
 */
export function LockedDesignViewer({ projectId, design, open, onClose }) {
  if (!design) return null;
  const name = design.name || 'Pro design';
  return (
    <Dialog
      open={open}
      onClose={onClose}
      className="dialog-wide"
      title={name}
      description={design.idea}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Close
          </Button>
          <UnlockLink size="md" />
        </>
      }
    >
      <p className="locked-note viewer-note">
        <ProBadge /> A design Pro’s planner made of your app. It’s locked: Pro builds with designs like it.
      </p>
      <div className="viewer-stage">
        {/* Focusable so a keyboard scrolls it; the page inside is inert. */}
        <div className="locked-viewer" tabIndex={0} role="region" aria-label={`${name}, the whole page`}>
          <div className="locked-viewer-page" inert="">
            <DesignFrame
              src={proPreviewDesignURL(projectId, design.index)}
              title={`${name}, at a phone's width`}
              className="viewer-frame locked-viewer-frame"
              style={{ width: PHONE.width, height: LOCKED_PAGE_HEIGHT }}
              tabIndex={-1}
            />
          </div>
        </div>
      </div>
    </Dialog>
  );
}

/**
 * The Pro preview's designs, locked, for "What Go Pro builds next": the
 * designs made, and while they are made a place for each still to come.
 * Nothing for a project with none, or one whose preview made nothing.
 */
export function ProPreviewDesigns({ projectId, pro }) {
  const [viewing, setViewing] = useState(null);
  const headingId = useId();
  const preview = pro?.preview ?? null;
  if (!preview) return pro ? <AskForProDesigns pro={pro} /> : null;
  const designs = preview.designs.filter((d) => d && d.has_html !== false);
  const making = preview.status === 'making';
  const coming = making ? Math.max(0, (preview.wanted || 2) - designs.length) : 0;
  if (designs.length === 0 && coming === 0) return null;
  const total = designs.length + coming;
  const palette = preview.palette?.name;

  return (
    <section className="go-pro-designs" aria-labelledby={headingId}>
      <h3 id={headingId} className="go-pro-better-title">
        {total === 1 ? 'A design Pro made of your app' : 'Designs Pro made of your app'}
      </h3>
      <p className="muted small">
        {making && designs.length === 0
          ? 'Pro’s planner is drawing your app’s home screen'
          : 'Pro’s planner drew your app’s home screen'}
        {palette ? ` in ${palette}, the colours you chose` : ''}. They’re locked: Pro builds with designs like these.
      </p>
      <DesignRow label="Pro’s designs of your app, locked">
        {designs.map((d) => (
          <LockedDesignCard key={d.index} projectId={projectId} design={d} onView={() => setViewing(d)} />
        ))}
        {Array.from({ length: coming }, (_, i) => (
          <LockedDesignPlaceholder key={`coming-${i}`} n={designs.length + i + 1} />
        ))}
      </DesignRow>
      <LockedDesignViewer projectId={projectId} design={viewing} open={Boolean(viewing)} onClose={() => setViewing(null)} />
    </section>
  );
}

/**
 * Where a project has no Pro preview: the button that asks for one, where
 * the api says one can be made now (`pro.canMake`), and why it was refused
 * where it was. Nothing otherwise.
 */
function AskForProDesigns({ pro }) {
  const headingId = useId();
  if (!pro.canMake && !pro.error) return null;
  return (
    <section className="go-pro-designs go-pro-ask" aria-labelledby={headingId}>
      <h3 id={headingId} className="go-pro-better-title">
        Designs Pro would make of your app
      </h3>
      <p className="muted small">
        Pro’s planner draws your app’s home screen two ways, in the colours you chose. It takes a few minutes, and
        they’re locked: Pro builds with designs like these.
      </p>
      {pro.canMake ? (
        <Button variant="secondary" icon="spark" busy={pro.asking} onClick={pro.make}>
          See what Pro would design for your app
        </Button>
      ) : null}
      <ErrorNote error={pro.error} compact />
    </section>
  );
}
