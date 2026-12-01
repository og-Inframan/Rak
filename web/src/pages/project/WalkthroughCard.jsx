import { useCallback, useEffect, useRef, useState } from 'react';
import { getWalkthrough } from '../../api/rak.js';
import { WalkthroughScreens } from '../../components/Walkthrough.jsx';
import { Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { timeAgo } from '../../lib/format.js';

/**
 * The project's Walkthrough: every screen of the app, how to get to it and
 * what it does, with a picture of each. The builder keeps it as it changes
 * the app, and RAK reads it as each change goes live; before the first, it
 * says when it comes.
 */
export default function WalkthroughCard({ projectId, version = 0 }) {
  const [walkthrough, setWalkthrough] = useState(undefined);
  const [error, setError] = useState(null);
  const seq = useRef(0);
  const load = useCallback(async () => {
    const mine = ++seq.current;
    try {
      const got = await getWalkthrough(projectId);
      if (mine !== seq.current) return;
      setWalkthrough(got);
      setError(null);
    } catch (err) {
      if (mine === seq.current) setError(err);
    }
  }, [projectId]);
  // Read again when a live note says a newer one is there.
  useEffect(() => {
    load();
    return () => {
      seq.current += 1;
    };
  }, [load, version]);

  return (
    <Card id="walkthrough" className="wt-card" aria-label="Walkthrough">
      <h2 className="card-title">Walkthrough</h2>
      {error ? (
        <ErrorNote error={error} title="The walkthrough didn't load." onRetry={load} compact />
      ) : walkthrough === undefined ? (
        <div className="stack" aria-busy="true" aria-label="Loading the walkthrough">
          <Skeleton width="70%" height={12} />
          <Skeleton height={64} />
        </div>
      ) : walkthrough ? (
        <>
          <p className="muted small">
            Every screen of your app and how to get to it. Updated {timeAgo(walkthrough.created_at)}.
          </p>
          <WalkthroughScreens walkthrough={walkthrough} />
        </>
      ) : (
        <p className="muted small">
          Every screen of your app, how to get to it and what it does, with a picture of each. It appears here when your
          app’s next change goes live.
        </p>
      )}
    </Card>
  );
}
