import { useCallback, useEffect, useId, useReducer, useRef, useState } from 'react';
import Icon from '../../components/Icon.jsx';
import Lights from '../../components/Lights.jsx';
import { Button, ButtonLink } from '../../components/ui.jsx';
import { safeHref } from '../../lib/format.js';
import { MOMENT, createNotifier, sayNo, sayYes, shouldOffer } from '../../lib/notify.js';
import '../../styles/moments.css';

/** How long a toast stays: a celebration a little less than something to act on. */
export const TOAST_MS = 9000;
export const GENTLE_TOAST_MS = 14000;
/** How long "Done, you'll get a ping" stays once answered. */
export const ANSWERED_MS = 5000;

/**
 * The project page's moments (lib/notify.js): `tell(moment)` tells one, and
 * `toast` is the one shown in the app now. `onOpen(moment)` is a browser
 * notification clicked: the page is focused, and shows what it is about.
 */
export function useMoments({ project = '', onOpen } = {}) {
  const [toast, setToast] = useState(null);
  const notifier = useRef(null);
  const name = useRef(project);
  name.current = project;
  const open = useRef(onOpen);
  open.current = onOpen;

  useEffect(() => {
    const n = createNotifier({
      project: () => name.current,
      onShow: (moment, words) => setToast({ moment, words }),
      onClick: (moment) => open.current?.(moment),
    });
    notifier.current = n;
    return () => {
      n.dispose();
      if (notifier.current === n) notifier.current = null;
    };
  }, []);

  const tell = useCallback((moment) => notifier.current?.moment(moment) ?? false, []);
  const dismiss = useCallback(() => setToast(null), []);
  return { toast, tell, dismiss };
}

function prefersStill() {
  try {
    return Boolean(window.matchMedia?.('(prefers-reduced-motion: reduce)').matches);
  } catch {
    return false;
  }
}

const SPARKS = Array.from({ length: 12 }, (_, i) => {
  const angle = (i / 12) * Math.PI * 2 + (i % 2 ? 0.2 : -0.1);
  const reach = 34 + (i % 3) * 14;
  return { x: Math.round(Math.cos(angle) * reach), y: Math.round(Math.sin(angle) * reach * 0.7 - 18), delay: (i % 4) * 70 };
});

/**
 * A short celebration: the market's string of lights comes on along the top
 * of the toast, one bulb after another; for the app done, a few sparks rise
 * from it too. With reduced motion the lights are simply on, and no sparks.
 */
export function Celebration({ big = false, salt = 0 }) {
  const still = prefersStill();
  return (
    <div className={`moment-celebration${big ? ' is-big' : ''}`} aria-hidden="true" data-celebration={big ? 'big' : 'small'}>
      <Lights className="moment-lights" sag={0.55} salt={salt} />
      {big && !still ? (
        <div className="moment-sparks">
          {SPARKS.map((s, i) => (
            <span
              key={i}
              className="moment-spark"
              style={{ '--x': `${s.x}px`, '--y': `${s.y}px`, '--delay': `${s.delay}ms` }}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}

const ICON = {
  [MOMENT.STEP_LIVE]: 'check',
  [MOMENT.DONE]: 'rocket',
  [MOMENT.CHANGE_LIVE]: 'check',
  [MOMENT.FAILED]: 'alert',
  [MOMENT.NEEDS_YOU]: 'chat',
};

/** One moment, said in the app: its words, what to do, and a celebration where it earned one. */
export function MomentToast({ toast, onDismiss, onAction }) {
  const headingId = useId();
  const [held, setHeld] = useState(false);
  const { moment, words } = toast;
  const celebrate = Boolean(words.celebrate);
  const ms = celebrate ? TOAST_MS : GENTLE_TOAST_MS;

  // It goes by itself, but never while it is pointed at or a button in it has focus.
  useEffect(() => {
    if (held) return undefined;
    const t = setTimeout(onDismiss, ms);
    return () => clearTimeout(t);
  }, [held, ms, onDismiss, moment.key]);

  const href = words.action === 'open' ? safeHref(moment.url) : null;
  const tone = moment.kind === MOMENT.FAILED ? 'err' : moment.kind === MOMENT.NEEDS_YOU ? 'info' : 'ok';

  return (
    <div
      className={`moment is-${tone}${celebrate ? ' is-celebrating' : ''}${words.celebrate === 'big' ? ' is-big' : ''}`}
      role="group"
      aria-labelledby={headingId}
      data-moment={moment.kind}
      onMouseEnter={() => setHeld(true)}
      onMouseLeave={() => setHeld(false)}
      onFocus={() => setHeld(true)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setHeld(false);
      }}
    >
      {celebrate ? <Celebration big={words.celebrate === 'big'} salt={moment.step || 1} /> : null}
      <div className="moment-row">
        <span className="moment-icon" aria-hidden="true">
          <Icon name={ICON[moment.kind] ?? 'spark'} size={16} />
        </span>
        <div className="moment-words">
          <p id={headingId} className="moment-heading">
            {words.heading}
          </p>
          <p className="moment-text">{words.text}</p>
        </div>
        <button type="button" className="moment-close" aria-label="Close" onClick={onDismiss}>
          <Icon name="x" size={16} />
        </button>
      </div>
      {href || (words.action && words.action !== 'open') ? (
        <div className="moment-actions">
          {href ? (
            <ButtonLink
              size="sm"
              variant="primary"
              href={href}
              target="_blank"
              rel="noopener noreferrer"
              iconAfter="external"
              onClick={onDismiss}
            >
              Open your app
            </ButtonLink>
          ) : null}
          {words.action === 'show' ? (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => {
                onAction?.(moment);
                onDismiss();
              }}
            >
              Show me
            </Button>
          ) : null}
          {words.action === 'see' ? (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => {
                onAction?.(moment);
                onDismiss();
              }}
            >
              See what happened
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

const ANSWER_WORDS = {
  granted: 'Done. You’ll get a ping when it’s ready.',
  denied: 'Your browser said no, so there won’t be pings. You’ll still see it here when you’re back.',
};

/**
 * "Want a ping when it's ready?", asked in RAK's own words as a build starts
 * (`asking`), and only once the customer says yes is the browser asked. No
 * thanks is remembered in this browser, and never asked again.
 */
export function PingOffer({ asking, projectId, push = false }) {
  const headingId = useId();
  const [answer, setAnswer] = useState(null); // the browser's, once asked
  const [busy, setBusy] = useState(false);
  const [, reread] = useReducer((n) => n + 1, 0);

  // A build that ends before an answer takes the question with it; the next build asks again.
  useEffect(() => {
    if (!asking && !busy) setAnswer((a) => (a === 'granted' || a === 'denied' ? a : null));
  }, [asking, busy]);

  useEffect(() => {
    if (answer !== 'granted' && answer !== 'denied') return undefined;
    const t = setTimeout(() => setAnswer('shown'), ANSWERED_MS);
    return () => clearTimeout(t);
  }, [answer]);

  if (answer === 'granted' || answer === 'denied') {
    return (
      <div className="ping-offer is-answered" role="status">
        <span className="ping-bulb" aria-hidden="true" data-off={answer === 'denied' || undefined} />
        <p className="ping-text">{ANSWER_WORDS[answer]}</p>
      </div>
    );
  }
  if (!asking || answer || !shouldOffer()) return null;

  const yes = async () => {
    setBusy(true);
    try {
      const permission = await sayYes({ projectId });
      setAnswer(permission === 'granted' || permission === 'denied' ? permission : 'shown');
    } finally {
      setBusy(false);
    }
  };
  const no = () => {
    sayNo();
    reread();
  };

  return (
    <div className="ping-offer" role="group" aria-labelledby={headingId}>
      <span className="ping-bulb" aria-hidden="true" />
      <div className="ping-words">
        <p id={headingId} className="ping-heading">
          Want a ping when it’s ready?
        </p>
        <p className="ping-text">
          {push
            ? 'Go do your thing: RAK pings this device the moment it’s live, even with RAK closed.'
            : 'Keep this tab open, and RAK tells you the moment it’s live, even while you’re doing something else.'}
        </p>
        <div className="ping-actions">
          <Button size="sm" variant="primary" onClick={yes} busy={busy}>
            Yes, ping me
          </Button>
          <Button size="sm" variant="ghost" onClick={no} disabled={busy}>
            No thanks
          </Button>
        </div>
      </div>
    </div>
  );
}

/**
 * Where moments are said in the app, over the page: the question about pings,
 * and the toast. Read out politely as they come.
 */
export default function Moments({ toast, onDismiss, onAction, asking = false, projectId = '', push = false }) {
  return (
    <div className="moments" aria-live="polite">
      <PingOffer asking={asking} projectId={projectId} push={push} />
      {toast ? <MomentToast key={toast.moment.key} toast={toast} onDismiss={onDismiss} onAction={onAction} /> : null}
    </div>
  );
}
