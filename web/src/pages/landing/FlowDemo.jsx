import { useCallback, useEffect, useId, useRef, useState } from 'react';
import Icon from '../../components/Icon.jsx';

// The landing's showcase: RAK's flow, played as a short scripted loop of an
// example bakery's app being made. Everything is drawn here, in React and
// CSS; nothing is fetched. Each scene's resting state is its last frame, and
// its motion plays from the frame before: with reduced motion a scene is a
// still, and the steps under the stage show each one.

export const SCENES = [
  { key: 'ask', label: 'Answer a few questions', ms: 5800 },
  { key: 'palette', label: 'Pick a palette', ms: 4600 },
  { key: 'design', label: 'Pick a design', ms: 5200 },
  { key: 'build', label: 'Watch it being made', ms: 5400 },
  { key: 'live', label: 'Your app is live', ms: 5600 },
];

const ADDRESS = 'web-mehtas-bakery.prod-4f2a9c1e.inframan.live';

const PALETTES = [
  { name: 'Morning Bake', bg: '#F3E7D3', text: '#2A1A10', primary: '#B4602E', accent: '#E6B26A' },
  { name: 'Rose & Pistachio', bg: '#FBEFF1', text: '#3B2230', primary: '#C25478', accent: '#8DB580' },
  { name: 'Saffron Night', bg: '#1D1410', text: '#F6E6C8', primary: '#F29A2E', accent: '#9C3B24' },
];

const DESIGNS = ['Window display', 'Order counter', 'Daily board'];

function reducedMotion() {
  try {
    return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
  } catch {
    return false;
  }
}

function Planner({ children, className = '' }) {
  return (
    <div className={`d-row d-planner ${className}`.trim()}>
      <span className="d-avatar">R</span>
      <p>{children}</p>
    </div>
  );
}

function Ask() {
  return (
    <>
      <div className="d-row d-you d-in-1">
        <p>We’re a bakery in Pune. I want people to order cakes for pickup.</p>
      </div>
      <Planner className="d-in-2">Lovely, cakes for pickup. A couple of quick questions.</Planner>
      <div className="d-card d-in-3">
        <p className="d-card-q">
          What should people do? <span>Pick any</span>
        </p>
        <div className="d-chips">
          <span className="d-chip d-tap-1">
            <span className="d-check" />
            Order a cake
          </span>
          <span className="d-chip d-tap-2">
            <span className="d-check" />
            Pick a pickup time
          </span>
          <span className="d-chip">
            <span className="d-check" />
            See the menu
          </span>
          <span className="d-chip">
            <span className="d-check" />
            Message us on WhatsApp
          </span>
        </div>
        <span className="d-send d-tap-3">Send answers</span>
      </div>
    </>
  );
}

function Palettes() {
  return (
    <>
      <div className="d-row d-you d-in-1">
        <p>Order a cake, and pick a pickup time.</p>
      </div>
      <Planner className="d-in-2">Here’s your plan, in three steps. Now, a palette.</Planner>
      <div className="d-swatches d-in-3">
        {PALETTES.map((p, i) => (
          <span key={p.name} className={`d-swatch${i === 0 ? ' d-pick' : ''}`}>
            <span className="d-swatch-sample" style={{ background: p.bg, color: p.text }}>
              <span className="d-swatch-aa">Aa</span>
              <span className="d-swatch-dots">
                <span style={{ background: p.primary }} />
                <span style={{ background: p.accent }} />
              </span>
            </span>
            <span className="d-swatch-name">{p.name}</span>
            {i === 0 ? <span className="d-chosen">Chosen</span> : null}
          </span>
        ))}
      </div>
    </>
  );
}

/** A design's home screen, in miniature. */
function MiniHome({ variant }) {
  return (
    <span className={`d-mini d-mini-${variant}`}>
      <span className="d-mini-bar" />
      <span className="d-mini-title">Mehta’s</span>
      <span className="d-mini-art" />
      <span className="d-mini-line" />
      <span className="d-mini-line is-short" />
      <span className="d-mini-cta" />
    </span>
  );
}

function Designs() {
  return (
    <>
      <div className="d-row d-you d-in-1">
        <p>I’ll take Morning Bake.</p>
      </div>
      <Planner className="d-in-2">Three designs of your home, in Morning Bake.</Planner>
      <div className="d-designs d-in-3">
        {DESIGNS.map((name, i) => (
          <span key={name} className={`d-design${i === 1 ? ' d-lift' : ''}`}>
            <MiniHome variant={i} />
            <span className="d-design-name">{name}</span>
          </span>
        ))}
      </div>
      <span className="d-build d-tap-4">Build with this design</span>
    </>
  );
}

function Build() {
  return (
    <>
      <Planner className="d-in-1">Building with Order counter. Keep chatting while it’s made.</Planner>
      <p className="d-build-title d-in-1">
        Made in 3 steps <span>Each goes live as it’s made</span>
      </p>
      <ol className="d-steps">
        <li className="d-step is-done d-in-1">
          <span className="d-dot" />
          <span>
            Home &amp; menu<em>Live</em>
          </span>
        </li>
        <li className="d-step d-fill-2">
          <span className="d-dot" />
          <span>
            Orders &amp; pickup slots<em className="d-was">Being made now</em>
            <em className="d-now">Live just now</em>
          </span>
        </li>
        <li className="d-step d-fill-3">
          <span className="d-dot" />
          <span>
            The staff’s admin<em className="d-was">Next</em>
            <em className="d-now">Being made now</em>
          </span>
        </li>
      </ol>
      <div className="d-notice d-in-4">
        <span className="d-notice-mark" />
        <p>Step 2 is live. Customers can order a cake and pick a pickup slot.</p>
      </div>
    </>
  );
}

function Live() {
  return (
    <div className="d-drop">
      <span className="d-pool" />
      <div className="d-app">
        <div className="d-app-screen">
          <span className="d-app-kick">Fresh every morning</span>
          <span className="d-app-name">Mehta’s Bakery</span>
          <span className="d-app-tiles">
            <span />
            <span />
          </span>
          <span className="d-app-buttons">
            <span>Order a cake</span>
            <span>Pickup slots</span>
          </span>
        </div>
        <span className="d-app-at">Your app is live at</span>
        <span className="d-app-url">{ADDRESS}</span>
        <span className="d-app-open">Open your app</span>
      </div>
    </div>
  );
}

const DRAW = { ask: Ask, palette: Palettes, design: Designs, build: Build, live: Live };

/**
 * The loop. It plays while it is on screen and the page is in front; Pause
 * stops it where it is, and each step under the stage shows its scene.
 */
export default function FlowDemo() {
  const titleId = useId();
  const box = useRef(null);
  const [reduced] = useState(reducedMotion);
  const [scene, setScene] = useState(() => (reduced ? SCENES.length - 1 : 0));
  const [run, setRun] = useState(0);
  const [paused, setPaused] = useState(false);
  const [seen, setSeen] = useState(true);
  const [front, setFront] = useState(() => typeof document === 'undefined' || !document.hidden);
  const elapsed = useRef({ showing: null, ms: 0 });

  const playing = !reduced && !paused && seen && front;

  useEffect(() => {
    const el = box.current;
    if (!el || typeof IntersectionObserver === 'undefined') return undefined;
    const io = new IntersectionObserver(([entry]) => setSeen(entry.isIntersecting), { threshold: 0.2 });
    io.observe(el);
    return () => io.disconnect();
  }, []);

  useEffect(() => {
    const onVis = () => setFront(!document.hidden);
    document.addEventListener('visibilitychange', onVis);
    return () => document.removeEventListener('visibilitychange', onVis);
  }, []);

  // A scene runs for its time, counting only while it plays: a pause keeps
  // what it had run, which belongs to that showing of that scene alone.
  useEffect(() => {
    if (!playing) return undefined;
    const showing = `${scene}-${run}`;
    const before = elapsed.current.showing === showing ? elapsed.current.ms : 0;
    const started = Date.now() - before;
    let ended = false;
    const timer = setTimeout(() => {
      ended = true;
      setScene((s) => (s + 1) % SCENES.length);
      setRun((r) => r + 1);
    }, Math.max(0, SCENES[scene].ms - before));
    return () => {
      clearTimeout(timer);
      if (!ended) elapsed.current = { showing, ms: Math.min(SCENES[scene].ms, Date.now() - started) };
    };
  }, [playing, scene, run]);

  const show = useCallback((i) => {
    setScene(i);
    setRun((r) => r + 1);
  }, []);

  const { key, label } = SCENES[scene];
  const Draw = DRAW[key];

  return (
    <figure ref={box} className={`demo${playing ? '' : ' is-still'}`} aria-labelledby={titleId}>
      <div className="demo-stage" aria-hidden="true">
        <div className="demo-top">
          <span className="demo-top-name">Mehta’s Bakery</span>
          <span className={`demo-top-state${key === 'live' ? ' is-live' : key === 'build' ? ' is-making' : ''}`}>
            {key === 'live' ? 'Live' : key === 'build' ? 'Building' : 'Planning'}
          </span>
        </div>
        <div key={`${scene}-${run}`} className={`demo-screen scene-${key}`}>
          <Draw />
        </div>
      </div>
      <figcaption className="demo-caption">
        <span id={titleId} className="demo-title">
          <span className="demo-example">Example</span>
          <span className="demo-label">{label}</span>
        </span>
        <span className="demo-controls">
          <span className="demo-steps" role="group" aria-label="Show a step">
            {SCENES.map((s, i) => (
              <button
                key={s.key}
                type="button"
                className={`demo-step${i === scene ? ' is-now' : ''}`}
                aria-label={`${i + 1}. ${s.label}`}
                aria-pressed={i === scene}
                onClick={() => show(i)}
              >
                <span />
              </button>
            ))}
          </span>
          {reduced ? null : (
            <button
              type="button"
              className="demo-pause"
              aria-label={paused ? 'Play the example' : 'Pause the example'}
              onClick={() => setPaused((p) => !p)}
            >
              <Icon name={paused ? 'play' : 'pause'} size={16} />
            </button>
          )}
        </span>
      </figcaption>
      <p className="visually-hidden">
        An example of RAK at work: a bakery owner answers the planner’s questions by tapping, picks a palette and one of
        three designs, watches the app built in steps, and gets it live at its own address.
      </p>
    </figure>
  );
}
