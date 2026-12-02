import { useCallback, useEffect, useRef, useState } from 'react';
import { getDesign, getWalkthrough } from '../../api/rak.js';
import { WalkthroughScreens } from '../../components/Walkthrough.jsx';
import { Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { timeAgo } from '../../lib/format.js';
import { DesignCard, DesignRow, DesignViewer } from './cards/DesignCards.jsx';
import { PaletteStrip } from './cards/palette.jsx';
import '../../styles/design.css';

/** The words the Redesign button puts in the chat's box, for the customer to finish. */
export const REDESIGN_DRAFT = 'I’d like a new look for my app. ';

/** What each redesign's status says to the customer. */
const STATUS_WORDS = {
  open: 'Being chosen',
  picked: 'Design chosen',
  proposed: 'Change waiting for you',
  building: 'Being built',
  done: 'Live',
  failed: 'Didn’t make it',
  dropped: 'Set aside',
};

/** A chosen design as a design card's item: its card's message ID and data. */
function itemOf(design) {
  return { key: `look-${design.message_id}`, id: design.message_id, data: design };
}

/**
 * The project's Design: the look the app has now (its palette and design),
 * its screens as they are, and the redesigns asked for before, each with the
 * design picked in it. Redesign opens the chat with the words that ask the
 * planner for a new look (`onRedesign`), where the customer can add images or
 * name apps and sites they like; the planner then proposes palettes and
 * designs there, as it did for the first build (docs/plans/design-flow.md,
 * Redesign).
 */
export default function Design({ projectId, version = 0, onRedesign }) {
  const [look, setLook] = useState(undefined);
  const [walkthrough, setWalkthrough] = useState(undefined);
  const [error, setError] = useState(null);
  const [viewing, setViewing] = useState(null);
  const seq = useRef(0);
  const load = useCallback(async () => {
    const mine = ++seq.current;
    try {
      const [got, wt] = await Promise.all([getDesign(projectId), getWalkthrough(projectId).catch(() => null)]);
      if (mine !== seq.current) return;
      setLook(got);
      setWalkthrough(wt);
      setError(null);
    } catch (err) {
      if (mine === seq.current) setError(err);
    }
  }, [projectId]);
  useEffect(() => {
    load();
    return () => {
      seq.current += 1;
    };
  }, [load, version]);

  if (error) {
    return <ErrorNote error={error} title="Your app’s design didn’t load." onRetry={load} />;
  }
  if (look === undefined) {
    return (
      <Card className="look-card" aria-busy="true" aria-label="Loading your app’s design">
        <Skeleton width="50%" height={14} />
        <Skeleton height={120} />
      </Card>
    );
  }

  const { palette, design } = look.look ?? {};
  const past = look.redesigns.filter((r) => r.design);
  const view = (item, designs) => setViewing({ item, designs });

  return (
    <div className="stack">
      <Card className="look-card" aria-labelledby="look-title">
        <div className="look-head">
          <h2 id="look-title" className="card-title">
            Your app’s look
          </h2>
          {look.canRedesign ? (
            <Button variant="primary" size="md" icon="spark" onClick={() => onRedesign?.(REDESIGN_DRAFT)}>
              Redesign
            </Button>
          ) : null}
        </div>
        {palette ? (
          <div className="look-palette">
            <p className="small">
              <strong>{palette.name || 'Palette'}</strong>
              {palette.fonts?.heading ? <span className="muted"> · {palette.fonts.heading}</span> : null}
            </p>
            <PaletteStrip colors={palette.colors} label={`${palette.name || 'The palette'}’s colours`} />
          </div>
        ) : null}
        {design ? (
          <DesignRow label="Your app’s design">
            <DesignCard
              projectId={projectId}
              item={itemOf(design)}
              state="chosen"
              canBuild={false}
              onView={() => view(itemOf(design), [itemOf(design)])}
            />
          </DesignRow>
        ) : !palette ? (
          <p className="muted small">Your app was built before designs were drawn: Redesign gives it one.</p>
        ) : null}
        {look.canRedesign ? (
          <p className="muted small look-hint">
            Redesign asks the planner for a new look: say what you’d like, add pictures of apps or sites you like, or
            name them. It proposes three palettes, then designs, and you accept the change that builds the one you pick.
          </p>
        ) : null}
        {look.open ? (
          <p className="small look-open">
            A redesign is open in the chat: {STATUS_WORDS[look.open.status]?.toLowerCase() ?? 'being chosen'}.
          </p>
        ) : null}
      </Card>

      {walkthrough ? (
        <Card className="wt-card" aria-label="Your screens now">
          <h2 className="card-title">Your screens now</h2>
          <p className="muted small">As your app looks today. Updated {timeAgo(walkthrough.created_at)}.</p>
          <WalkthroughScreens walkthrough={walkthrough} />
        </Card>
      ) : null}

      {past.length ? (
        <Card className="look-past" aria-labelledby="look-past-title">
          <h2 id="look-past-title" className="card-title">
            Redesigns
          </h2>
          <ul className="look-past-list">
            {past.map((r) => (
              <li key={r.id} className="look-past-item">
                <p className="small">
                  <strong>{STATUS_WORDS[r.status] ?? r.status}</strong>
                  <span className="muted"> · {timeAgo(r.updated_at || r.created_at)}</span>
                </p>
                <DesignRow label={`The design picked ${timeAgo(r.created_at)}`}>
                  <DesignCard
                    projectId={projectId}
                    item={itemOf(r.design)}
                    state={r.status === 'done' ? 'chosen' : 'earlier'}
                    canBuild={false}
                    onView={() => view(itemOf(r.design), [itemOf(r.design)])}
                  />
                </DesignRow>
              </li>
            ))}
          </ul>
        </Card>
      ) : null}

      <DesignViewer
        projectId={projectId}
        item={viewing?.item ?? null}
        designs={viewing?.designs ?? []}
        onMove={(next) => setViewing((v) => (v ? { ...v, item: next } : v))}
        open={Boolean(viewing)}
        onClose={() => setViewing(null)}
        canBuild={false}
      />
    </div>
  );
}
