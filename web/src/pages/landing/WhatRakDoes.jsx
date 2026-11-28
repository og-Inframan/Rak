import { useEffect, useState } from 'react';
import SdlcLoop from '../../components/SdlcLoop.jsx';
import { LOOP, loopStatesAt } from '../../lib/loop.js';
import '../../styles/does.css';

/** What RAK makes for an app, and runs: the four parts a team would build. */
const PARTS = [
  {
    key: 'frontend',
    title: 'Frontend',
    body: 'The screens your customers use, made from the design you pick, for phones first.',
  },
  {
    key: 'backend',
    title: 'Backend',
    body: 'The server behind them: sign-in, orders, bookings and your business’s own rules.',
  },
  {
    key: 'database',
    title: 'Database',
    body: 'Where your customers, orders and stock are kept, made and changed as your app grows.',
  },
  {
    key: 'servers',
    title: 'Servers',
    body: 'Your app runs on RAK’s servers at its own HTTPS address, kept up for you. Nothing to host or set up.',
  },
];

/** How long the demonstration stays at each stage of the loop. */
export const DEMO_STAGE_MS = 2600;

/** What each stage of the loop makes, drawn small in its middle. */
function Scene({ stage }) {
  switch (stage) {
    case 'plan':
      return (
        <span className="loop-scene scene-plan">
          <b>Your plan</b>
          <span className="scene-row is-on">1 · Menu and ordering</span>
          <span className="scene-row">2 · Table bookings</span>
          <span className="scene-row">3 · Staff page</span>
        </span>
      );
    case 'design':
      return (
        <span className="loop-scene scene-design">
          <b>Your look</b>
          <span className="scene-swatches">
            <i style={{ background: '#136c3a' }} />
            <i style={{ background: '#e8a317' }} />
            <i style={{ background: '#fbf8f1' }} />
          </span>
          <span className="scene-type">Aa</span>
        </span>
      );
    case 'code':
      return (
        <span className="loop-scene scene-code">
          <span className="scene-code-line">
            <em>frontend</em> &lt;Menu /&gt; &lt;Cart /&gt;
          </span>
          <span className="scene-code-line">
            <em>backend</em> POST /orders
          </span>
          <span className="scene-code-line">
            <em>database</em> table orders
          </span>
        </span>
      );
    case 'test':
      return (
        <span className="loop-scene scene-test">
          <span className="scene-row is-ok">✓ 48 tests pass</span>
          <span className="scene-row is-ok">✓ Every screen checked</span>
          <span className="scene-row is-ok">✓ Works on a phone</span>
        </span>
      );
    case 'release':
      return (
        <span className="loop-scene scene-release">
          <b>Live</b>
          <span className="scene-url">https://your-app.inframan.live</span>
          <span className="scene-row">Servers, database and HTTPS ready</span>
        </span>
      );
    default:
      return (
        <span className="loop-scene scene-check">
          <span className="scene-row is-ok">✓ Opened and tried, live</span>
          <span className="scene-row">Next: step 2, Table bookings</span>
        </span>
      );
  }
}

/**
 * The stage the demonstration is at, moving on every DEMO_STAGE_MS, round
 * and round; still (at Code, the stage that shows the parts) where the
 * reader asks for less motion.
 */
function useDemoStage() {
  const [at, setAt] = useState(2);
  useEffect(() => {
    const still = typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    if (still) return undefined;
    const t = setInterval(() => setAt((i) => (i + 1) % LOOP.length), DEMO_STAGE_MS);
    return () => clearInterval(t);
  }, []);
  return at;
}

/**
 * What RAK does, said plainly: it makes the whole app (frontend, backend,
 * database) and runs it on its servers. Beside it, the loop each step of an
 * app goes round, running.
 */
export default function WhatRakDoes() {
  const at = useDemoStage();
  const stage = LOOP[at];

  return (
    <section className="band band-does" id="what-rak-does" aria-labelledby="does-title">
      <div className="band-head">
        <h2 id="does-title" className="band-title">
          It builds the whole app, and runs it
        </h2>
        <p className="band-lede">
          You talk about your business. RAK does what a team of developers would: it writes every part of your app, tests it,
          and keeps it running.
        </p>
      </div>

      <div className="does">
        <ul className="does-parts">
          {PARTS.map((part) => (
            <li key={part.key} className={`does-part is-${part.key}`}>
              <span className="does-bulb" aria-hidden="true" />
              <h3>{part.title}</h3>
              <p>{part.body}</p>
            </li>
          ))}
        </ul>

        <figure className="does-loop">
          <SdlcLoop states={loopStatesAt(at)} orientation="auto" label="The loop RAK builds each step of your app in">
            <Scene key={stage.key} stage={stage.key} />
          </SdlcLoop>
          <figcaption>
            <strong>{stage.label}:</strong> {stage.words}.{' '}
            <span className="does-loop-more">Every step of your plan goes round this loop, then the next one starts.</span>
          </figcaption>
        </figure>
      </div>
    </section>
  );
}
