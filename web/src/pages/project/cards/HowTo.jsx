import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import Dialog from '../../../components/Dialog.jsx';
import Icon from '../../../components/Icon.jsx';
import { Button } from '../../../components/ui.jsx';
import { SCENES } from './HowToScenes.jsx';
import '../../../styles/howto.css';

/**
 * Short how-to guides that play like a video in the Attach an app panel
 * (docs/plans/adapt-existing-app.md, Uploads): drawings of GitHub's pages and
 * RAK's own, a pointer that moves to what to press and presses it, and a
 * caption for each step, with play, pause, and a step at a time. For people
 * who have never used GitHub: downloading their app as a .zip, and making a
 * read-only token for a private repository.
 *
 * A step is shown on its `scene` in its state `from` (the step before's `to`
 * where it is on the same scene), then the pointer moves to its `target`
 * and presses it, and the scene shows `to`. A step with no target is held.
 */
export const GUIDES = {
  zip: {
    title: 'Download your app from GitHub',
    description: 'No token needed. About 20 seconds.',
    steps: [
      { scene: 'github-repo', to: {}, caption: 'Open your app’s page on GitHub, signed in to your account.' },
      { scene: 'github-repo', target: 'code', to: { menu: true }, caption: 'Press the green Code button.' },
      {
        scene: 'github-repo',
        target: 'zip',
        to: { menu: true, downloaded: true },
        caption: 'Press Download ZIP. Your computer saves the app as one file, such as your-app-main.zip.',
      },
      {
        scene: 'rak',
        from: { mode: 'github' },
        target: 'from-zip',
        to: { mode: 'zip' },
        caption: 'In RAK, open Attach an app and choose A .zip on my computer.',
      },
      { scene: 'rak', target: 'file', to: { mode: 'zip', file: true }, caption: 'Press Choose file, and pick the .zip you downloaded.' },
      {
        scene: 'rak',
        target: 'upload',
        to: { mode: 'zip', file: true, sent: true },
        caption: 'Press Upload and ask the planner. RAK reads the code once and keeps the file nowhere.',
      },
    ],
  },
  token: {
    title: 'Let RAK read a private repository',
    description: 'With a token from GitHub that can only read this one app, for one day. About 40 seconds.',
    steps: [
      {
        scene: 'rak',
        from: { mode: 'github' },
        target: 'private',
        to: { mode: 'github', private: true },
        caption: 'In RAK, paste your app’s GitHub address and tick It’s a private repository.',
      },
      {
        scene: 'rak',
        target: 'make-token',
        to: { mode: 'github', private: true },
        caption: 'Press Make a token on GitHub. GitHub opens in a new tab.',
      },
      {
        scene: 'github-token',
        to: {},
        caption: 'GitHub’s page for a new token opens, filled in for you: its name, one day, and read-only.',
      },
      {
        scene: 'github-token',
        from: { lower: true },
        target: 'only',
        to: { lower: true, only: true },
        caption: 'Under Repository access, choose Only select repositories.',
      },
      {
        scene: 'github-token',
        target: 'picker',
        to: { lower: true, only: true, picker: true },
        caption: 'Open Select repositories…',
      },
      {
        scene: 'github-token',
        target: 'repo',
        to: { lower: true, only: true, picker: true, picked: true },
        caption: '…and pick your app.',
      },
      {
        scene: 'github-token',
        from: { lower: true, only: true, picked: true },
        target: 'generate',
        to: { lower: true, only: true, picked: true },
        caption: 'Press Generate token at the bottom. If GitHub asks again, press Generate token once more.',
      },
      {
        scene: 'github-token-made',
        target: 'copy',
        to: { copied: true },
        caption: 'GitHub shows the token only once. Press Copy next to it.',
      },
      {
        scene: 'rak',
        from: { mode: 'github', private: true },
        target: 'token',
        to: { mode: 'github', private: true, token: true },
        caption: 'Back in RAK, paste it into Token.',
      },
      {
        scene: 'rak',
        target: 'attach',
        to: { mode: 'github', private: true, token: true, sent: true },
        caption: 'Press Attach and ask the planner. RAK uses the token once and keeps it nowhere; it expires in a day.',
      },
    ],
  },
};

/** How long the pointer takes to reach what it presses, and how long a step is held after. */
export const MOVE_MS = 1100;
export const HOLD_MS = 2600;

/** Where the pointer waits on a step that presses nothing, in % of the frame. */
const REST = { x: 93, y: 94 };

/** A step's state as it is shown: before its press, or after. */
export function stateOf(steps, i, pressedYet) {
  const s = steps[i];
  if (pressedYet || !s.target) return s.to ?? {};
  if (s.from) return s.from;
  const before = steps[i - 1];
  return before && before.scene === s.scene ? (before.to ?? {}) : {};
}

function prefersReducedMotion() {
  return typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(prefers-reduced-motion: reduce)').matches
    : false;
}

/**
 * A guide, played: the scene in its frame, the pointer, the step's caption,
 * and its controls. It plays once from the start (unless motion is reduced,
 * when it waits on a step at a time), and offers Watch again at its end.
 */
export function HowToPlayer({ guide }) {
  const steps = guide.steps;
  const [still] = useState(prefersReducedMotion);
  const [step, setStep] = useState(0);
  const [phase, setPhase] = useState(steps[0].target ? 'move' : 'hold');
  const [playing, setPlaying] = useState(!still);
  const [pointer, setPointer] = useState(null);
  const frame = useRef(null);
  const s = steps[step];
  const ended = !playing && step === steps.length - 1 && phase === 'hold';

  const go = (i, keepPlaying = playing) => {
    const next = Math.max(0, Math.min(steps.length - 1, i));
    setStep(next);
    // Moved to by hand, a step is shown done; played, its pointer moves first.
    setPhase(keepPlaying && steps[next].target ? 'move' : 'hold');
    setPlaying(keepPlaying);
  };

  useEffect(() => {
    if (!playing) return undefined;
    const t = setTimeout(
      () => {
        if (phase === 'move') {
          setPhase('hold');
        } else if (step + 1 < steps.length) {
          setStep(step + 1);
          setPhase(steps[step + 1].target ? 'move' : 'hold');
        } else {
          setPlaying(false);
        }
      },
      phase === 'move' ? MOVE_MS : HOLD_MS,
    );
    return () => clearTimeout(t);
  }, [playing, step, phase, steps]);

  // The pointer goes to the middle of what the step presses, on the scene as
  // it is drawn; on a step that presses nothing, out of the way.
  useLayoutEffect(() => {
    if (!s.target) {
      setPointer(REST);
      return;
    }
    const box = frame.current;
    const el = box?.querySelector(`[data-target="${s.target}"]`);
    if (!box || !el) return;
    const f = box.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    if (!f.width) return;
    setPointer({ x: ((r.left + r.width / 2 - f.left) / f.width) * 100, y: ((r.top + r.height * 0.6 - f.top) / f.height) * 100 });
  }, [step, phase, s.target]);

  const Scene = SCENES[s.scene];
  const pressedYet = phase === 'hold';
  return (
    <div className="howto">
      <div className="howto-frame" ref={frame} aria-hidden="true">
        <Scene state={stateOf(steps, step, pressedYet)} active={pressedYet ? s.target : undefined} />
        {pointer ? (
          <span className={`howto-pointer${still ? ' is-still' : ''}`} style={{ left: `${pointer.x}%`, top: `${pointer.y}%` }}>
            {pressedYet && s.target ? <span key={step} className="howto-ripple" /> : null}
            <svg viewBox="0 0 24 24" width="100%" height="100%">
              <path d="M5 3l14 8-6.2 1.6L16 20l-2.6 1.2-3.2-7.3L5 18.5z" />
            </svg>
          </span>
        ) : null}
      </div>
      <p className="howto-caption" aria-live={playing ? 'off' : 'polite'}>
        <span className="howto-caption-step">
          Step {step + 1} of {steps.length}
        </span>
        {s.caption}
      </p>
      <div className="howto-controls">
        <button type="button" className="pager-btn" aria-label="Previous step" disabled={step === 0} onClick={() => go(step - 1, false)}>
          <Icon name="arrowLeft" size={18} />
        </button>
        {ended ? (
          <Button type="button" variant="primary" icon="play" onClick={() => go(0, true)}>
            Watch again
          </Button>
        ) : (
          <Button
            type="button"
            variant="primary"
            icon={playing ? 'pause' : 'play'}
            onClick={() => (playing ? setPlaying(false) : go(step, true))}
          >
            {playing ? 'Pause' : 'Play'}
          </Button>
        )}
        <button
          type="button"
          className="pager-btn"
          aria-label="Next step"
          disabled={step === steps.length - 1}
          onClick={() => go(step + 1, false)}
        >
          <Icon name="arrowRight" size={18} />
        </button>
      </div>
      <ol className="howto-dots" aria-label="Steps">
        {steps.map((st, i) => (
          <li key={st.caption}>
            <button
              type="button"
              className={`howto-dot${i === step ? ' is-on' : i < step ? ' is-done' : ''}`}
              aria-label={`Step ${i + 1}: ${st.caption}`}
              aria-current={i === step ? 'step' : undefined}
              onClick={() => go(i, false)}
            />
          </li>
        ))}
      </ol>
      <p className="howto-note">These are drawings of GitHub’s pages: yours may look a little different.</p>
    </div>
  );
}

/** A guide in a dialog, played as it opens. `footer` is what to do next, beside Close. */
export function HowToDialog({ guide, open, onClose, footer = null }) {
  if (!guide) return null;
  return (
    <Dialog
      open={open}
      title={guide.title}
      description={guide.description}
      onClose={onClose}
      className="dialog-howto"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose}>
            Close
          </Button>
          {footer}
        </>
      }
    >
      <HowToPlayer guide={guide} />
    </Dialog>
  );
}
