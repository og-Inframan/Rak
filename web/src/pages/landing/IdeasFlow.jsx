import { useCallback, useEffect, useId, useLayoutEffect, useReducer, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import Icon from '../../components/Icon.jsx';
import IdeaCard from '../../components/IdeaCard.jsx';

// For people who know what they have, not what to build: the planner's ideas
// flow, played as a scripted loop of three example businesses. It follows
// what the planner does (planner/AGENT.md, "When they don't know what to
// build"): the person says what they have; the planner answers with apps,
// each for a problem in their place, says which it would start with, and in
// the same turn asks which to build; then it plans and builds. Every app
// shown is one RAK makes. Everything is drawn here; nothing is fetched.

/** Where "Start from what you have" goes: sign in, then a new project begun from it. */
export const START_FROM_WHAT_YOU_HAVE = `/signin?next=${encodeURIComponent('/projects?start=have')}`;

export const BUSINESSES = [
  {
    key: 'clinic',
    label: 'Medical shop',
    title: 'A medical shop and clinic',
    name: 'Sai Medical & Clinic',
    message: 'I own a medical shop and a clinic. What can we solve there?',
    reply: 'Here’s what I’d build for you, each for something in your day.',
    ideas: [
      { problem: 'Patients wait without knowing their turn', app: 'Appointments and a live token board', chip: 'Token board' },
      {
        problem: '“Is this medicine in stock?” calls, all day',
        app: 'Medicine orders for pickup, with a prescription photo',
        chip: 'Medicine orders',
      },
      { problem: 'Regulars forget their monthly refills', app: 'Refill reminders inside the app', chip: 'Refill reminders' },
      { problem: 'Stock running low, or close to expiry', app: 'A stock and expiry board', chip: 'Stock & expiry' },
    ],
    pick: 0,
    startWith: 'I’d start with the token board: it saves the most waiting, for your patients and your front desk.',
    tapped: [0, 1],
    steps: ['Appointments & token board', 'Medicine orders for pickup', 'The staff’s admin'],
  },
  {
    key: 'tuition',
    label: 'Tuition class',
    title: 'A tuition class',
    name: 'Bright Minds Tuition',
    message: 'I run a tuition class in Thane. What could help us?',
    reply: 'A few things I’d build for your class.',
    ideas: [
      { problem: 'Parents call to ask which batch has room', app: 'Batch sign-ups, with seats left', chip: 'Batch sign-ups' },
      { problem: 'Attendance lives in a paper register', app: 'Attendance on a phone, batch by batch', chip: 'Attendance' },
      { problem: 'Fees slip, and nobody likes asking', app: 'Fee reminders shown in the app', chip: 'Fee reminders' },
      { problem: 'A holiday notice reaches half the class', app: 'A notice board for every batch', chip: 'Notice board' },
    ],
    pick: 0,
    startWith: 'I’d start with batch sign-ups: they end the calls, and bring new students in.',
    tapped: [0, 3],
    steps: ['Batches & sign-ups', 'The notice board', 'The staff’s admin'],
  },
  {
    key: 'dairy',
    label: 'Dairy',
    title: 'A family dairy',
    name: 'Gokul Dairy',
    message: 'My family has a dairy. What can we build for it?',
    reply: 'Here’s what I’d build for your dairy.',
    ideas: [
      { problem: 'Milk orders come in by phone at 6 am', app: 'Daily milk orders, placed on their phones', chip: 'Daily orders' },
      { problem: 'The round changes as homes join and pause', app: 'Today’s delivery round, home by home', chip: 'Delivery round' },
      { problem: 'Month-end bills are written by hand', app: 'A monthly bill for every home', chip: 'Monthly bills' },
      { problem: 'Chasing who has paid', app: 'A UPI QR on each bill, marked paid', chip: 'UPI on bills' },
    ],
    pick: 0,
    startWith: 'I’d start with daily orders: it saves you the most calls, every morning.',
    tapped: [0, 2],
    steps: ['Daily milk orders', 'Monthly bills with UPI', 'The delivery round'],
  },
];

// One business, in order: how long each moment holds once it is reached. The
// message types itself first, a letter at a time, and then holds.
const PHASES = [
  { key: 'type', ms: 700 },
  { key: 'sent', ms: 1100 },
  { key: 'reply', ms: 900 },
  { key: 'idea', n: 0, ms: 1350 },
  { key: 'idea', n: 1, ms: 1350 },
  { key: 'idea', n: 2, ms: 1350 },
  { key: 'idea', n: 3, ms: 1700 },
  { key: 'pick', ms: 2800 },
  { key: 'ask', ms: 1300 },
  { key: 'tap', ms: 2300 },
  { key: 'build', ms: 2400 },
  { key: 'built', ms: 3400 },
];
const AT = Object.fromEntries(PHASES.map((p, i) => [p.n == null ? p.key : `${p.key}${p.n}`, i]));
const TYPE_MS = 36;

/** What the reader is told is happening, each from the moment it starts. */
export const BEATS = [
  { label: 'Say what you have', from: AT.type },
  { label: 'RAK answers with apps, one problem each', from: AT.reply },
  { label: 'It says which it would start with', from: AT.pick },
  { label: 'You pick, and it plans and builds', from: AT.ask },
];

/** The moment shown still: every idea in, and the one to start with picked. */
const STILL = AT.pick;

function beatOf(phase) {
  let at = 0;
  BEATS.forEach((b, i) => {
    if (phase >= b.from) at = i;
  });
  return at;
}

function reducedMotion() {
  try {
    return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
  } catch {
    return false;
  }
}

function reducer(s, a) {
  switch (a.type) {
    case 'type':
      return { ...s, typed: s.typed + 1 };
    case 'next':
      if (s.phase < PHASES.length - 1) return { ...s, phase: s.phase + 1 };
      return { biz: (s.biz + 1) % BUSINESSES.length, phase: 0, typed: 0, run: s.run + 1, from: 0 };
    case 'show':
      // A moment shown on asking is there already: only what comes after it arrives.
      return { biz: a.biz, phase: a.phase, typed: a.typed, run: s.run + 1, from: a.phase };
    default:
      return s;
  }
}

const STEP_WORDS = { done: 'Live', making: 'Being made now', next: 'Next' };

function stepStates(phase) {
  return phase >= AT.built ? ['done', 'done', 'making'] : ['done', 'making', 'next'];
}

function describe(b) {
  const apps = b.ideas.map((i) => i.app.charAt(0).toLowerCase() + i.app.slice(1)).join('; ');
  return `An example of the planner’s ideas: the owner of ${b.title.charAt(0).toLowerCase()}${b.title.slice(1)} says what they have. RAK answers with four apps, each for a problem in their day: ${apps}. It says it would start with the first, asks which to build, and builds them in steps.`;
}

/**
 * The conversation, one business, as far as it has got. What was reached by
 * the moment it was drawn from (`from`) is there already; what is reached
 * after it arrives.
 */
function Conversation({ b, phase, from }) {
  const sent = phase >= AT.sent;
  const fresh = (at) => (at > from ? ' is-new' : '');
  const tappedOrder = (i) => b.tapped.indexOf(i);
  const states = stepStates(phase);
  return (
    <>
      {sent ? null : <p className="ideas-intro">Not sure what to build? Say what you have.</p>}
      {sent ? (
        <div className={`d-row d-you ideas-row${fresh(AT.sent)}`}>
          <p>{b.message}</p>
        </div>
      ) : null}
      {sent ? (
        <div className={`d-row d-planner ideas-row${fresh(AT.sent)}`}>
          <span className="d-avatar">R</span>
          {phase >= AT.reply ? (
            <p>{b.reply}</p>
          ) : (
            <p className="dots ideas-dots">
              <span />
              <span />
              <span />
            </p>
          )}
        </div>
      ) : null}
      {phase >= AT.idea0 ? (
        <div className="ideas-ideas">
          {b.ideas.map((idea, i) => {
            if (phase < AT.idea0 + i) return null;
            const picked = phase >= AT.pick && i === b.pick;
            const aside = phase >= AT.tap && !b.tapped.includes(i);
            return (
              <IdeaCard
                key={idea.app}
                problem={idea.problem}
                app={idea.app}
                tag={picked ? 'I’d start here' : null}
                className={[
                  AT.idea0 + i > from ? 'is-in' : 'is-there',
                  picked ? 'is-picked' : '',
                  picked && AT.pick > from ? 'is-new' : '',
                  aside ? 'is-aside' : '',
                ]
                  .filter(Boolean)
                  .join(' ')}
              />
            );
          })}
        </div>
      ) : null}
      {phase >= AT.pick ? (
        <div className={`d-row d-planner ideas-row${fresh(AT.pick)}`}>
          <span className="d-avatar">R</span>
          <p>{b.startWith}</p>
        </div>
      ) : null}
      {phase >= AT.ask ? (
        <div className={`d-card ideas-row ideas-ask${fresh(AT.ask)}`}>
          <p className="d-card-q">
            Which would you like? <span>Pick any</span>
          </p>
          <div className="d-chips">
            {b.ideas.map((idea, i) => {
              const n = tappedOrder(i);
              const tapped = phase >= AT.tap && n >= 0;
              return (
                <span
                  key={idea.chip}
                  className={`d-chip${tapped ? ` is-tapped${fresh(AT.tap)}` : ''}`}
                  style={tapped ? { '--d': `${0.3 + n * 0.75}s` } : undefined}
                >
                  <span className="d-check" />
                  {idea.chip}
                </span>
              );
            })}
          </div>
          <span className={`d-send${phase >= AT.tap ? ` is-sent${fresh(AT.tap)}` : ''}`}>Send answers</span>
        </div>
      ) : null}
      {phase >= AT.build ? (
        <>
          <p className={`ideas-later ideas-row${fresh(AT.build)}`}>A few answers and a look later</p>
          <div className={`ideas-build ideas-row${fresh(AT.build)}`}>
            <p className="d-build-title">
              Made in 3 steps <span>Each goes live as it’s made</span>
            </p>
            <ol className="ideas-steps">
              {b.steps.map((step, i) => (
                <li key={step} className={`ideas-step is-${states[i]}`}>
                  <span className="ideas-dot" />
                  <span className="ideas-step-words">
                    {step}
                    <em>{STEP_WORDS[states[i]]}</em>
                  </span>
                </li>
              ))}
            </ol>
          </div>
        </>
      ) : null}
    </>
  );
}

/**
 * The section. The loop plays while it is on screen and the page is in
 * front; Pause stops it where it is, each step beside it shows its moment,
 * and each business under it plays from its start. With reduced motion it is
 * one still frame: every idea in, and the one to start with picked.
 */
export default function IdeasSection() {
  const titleId = useId();
  const box = useRef(null);
  const view = useRef(null);
  const log = useRef(null);
  const [reduced] = useState(reducedMotion);
  const [state, dispatch] = useReducer(
    reducer,
    reduced
      ? { biz: 0, phase: STILL, typed: BUSINESSES[0].message.length, run: 0, from: STILL }
      : { biz: 0, phase: 0, typed: 0, run: 0, from: 0 },
  );
  const [paused, setPaused] = useState(false);
  const [seen, setSeen] = useState(true);
  const [front, setFront] = useState(() => typeof document === 'undefined' || !document.hidden);
  const elapsed = useRef({ showing: null, ms: 0 });

  const { biz, phase, typed, run, from } = state;
  const b = BUSINESSES[biz];
  const playing = !reduced && !paused && seen && front;
  const typing = phase === AT.type && typed < b.message.length;

  useEffect(() => {
    const el = box.current;
    if (!el || typeof IntersectionObserver === 'undefined') return undefined;
    const io = new IntersectionObserver(([entry]) => setSeen(entry.isIntersecting), { threshold: 0.25 });
    io.observe(el);
    return () => io.disconnect();
  }, []);

  useEffect(() => {
    const onVis = () => setFront(!document.hidden);
    document.addEventListener('visibilitychange', onVis);
    return () => document.removeEventListener('visibilitychange', onVis);
  }, []);

  // The message types itself a letter at a time; every other moment holds for
  // its time, counting only while it plays.
  useEffect(() => {
    if (!playing) return undefined;
    if (typing) {
      const timer = setTimeout(() => dispatch({ type: 'type' }), TYPE_MS);
      return () => clearTimeout(timer);
    }
    const showing = `${run}-${phase}`;
    const ms = PHASES[phase].ms;
    const before = elapsed.current.showing === showing ? elapsed.current.ms : 0;
    const started = Date.now() - before;
    let ended = false;
    const timer = setTimeout(
      () => {
        ended = true;
        dispatch({ type: 'next' });
      },
      Math.max(0, ms - before),
    );
    return () => {
      clearTimeout(timer);
      if (!ended) elapsed.current = { showing, ms: Math.min(ms, Date.now() - started) };
    };
  }, [playing, typing, typed, phase, run]);

  // The conversation keeps its newest words in view, as a chat does: what is
  // older rises out of the top. While the planner says where it would start,
  // the idea it picked stays in view too.
  const picking = useRef(false);
  picking.current = phase === AT.pick;
  const follow = useCallback(() => {
    const v = view.current;
    const l = log.current;
    if (!v || !l) return;
    let off = reduced ? 0 : Math.max(0, l.offsetHeight - v.clientHeight);
    const picked = picking.current ? l.querySelector('.idea-card.is-picked') : null;
    if (picked && off) off = Math.min(off, Math.max(0, picked.offsetTop - 30));
    l.style.transform = off ? `translateY(${-off}px)` : '';
  }, [reduced]);

  useLayoutEffect(follow);

  useEffect(() => {
    if (typeof ResizeObserver === 'undefined') return undefined;
    const ro = new ResizeObserver(() => follow());
    if (view.current) ro.observe(view.current);
    if (log.current) ro.observe(log.current);
    return () => ro.disconnect();
  }, [follow, biz, run]);

  const showBusiness = (i) =>
    dispatch({
      type: 'show',
      biz: i,
      phase: playing ? 0 : STILL,
      typed: playing ? 0 : BUSINESSES[i].message.length,
    });

  const showBeat = (i) => {
    const at = BEATS[i].from;
    dispatch({ type: 'show', biz, phase: at, typed: at === 0 && playing ? 0 : b.message.length });
  };

  const beat = beatOf(phase);
  const building = phase >= AT.build;
  const shown = phase === AT.type ? b.message.slice(0, typed) : '';
  const ready = phase === AT.type && typed >= b.message.length;

  return (
    <section className="band band-ideas" id="ideas" aria-labelledby="ideas-title">
      <div className="ideas-side">
        <h2 id="ideas-title" className="band-title ideas-title">
          Don’t know what to build? <span>Tell RAK what you have.</span>
        </h2>
        <p className="band-lede">
          Say what you run: a shop, a clinic, a tuition class, a dairy. The planner answers with apps that would help, each
          for something that gets in the way of your day, and says which it would start with.
        </p>
        <ol className="ideas-beats" aria-label="What happens">
          {BEATS.map((s, i) => (
            <li key={s.label} className={`ideas-beat${i === beat ? ' is-now' : i < beat ? ' is-past' : ''}`}>
              <button type="button" className="ideas-beat-button" aria-pressed={i === beat} onClick={() => showBeat(i)}>
                <span className="ideas-beat-bulb" aria-hidden="true" />
                <span className="ideas-beat-n" aria-hidden="true">
                  {i + 1}
                </span>
                <span className="ideas-beat-words">{s.label}</span>
              </button>
            </li>
          ))}
        </ol>
      </div>

      <div className="ideas-main">
        <figure
          ref={box}
          className={`ideas-flow${reduced ? ' is-still' : ''}${!reduced && !playing ? ' is-paused' : ''}`}
          aria-labelledby={titleId}
        >
          <div className="ideas-stage" aria-hidden="true">
            <div className="demo-top">
              <span className="demo-top-name">{b.name}</span>
              <span className={`demo-top-state${building ? ' is-making' : ''}`}>{building ? 'Building' : 'Planning'}</span>
            </div>
            <div ref={view} className="ideas-view">
              <div key={`${biz}-${run}`} ref={log} className="ideas-log">
                <Conversation b={b} phase={phase} from={from} />
              </div>
            </div>
            <div className={`ideas-composer${phase === AT.type ? ' is-typing' : ''}`}>
              <span className="ideas-field">
                {shown ? <span className="ideas-typed">{shown}</span> : <span className="ideas-placeholder">Message the planner</span>}
                {phase === AT.type ? <span className="ideas-caret" /> : null}
              </span>
              <span className={`ideas-send${ready ? ' is-ready' : ''}`}>
                <Icon name="arrowUp" size={17} />
              </span>
            </div>
          </div>
          <figcaption className="ideas-caption">
            <span id={titleId} className="demo-title">
              <span className="demo-example">Example</span>
              <span className="demo-label">{b.title}</span>
            </span>
            <span className="ideas-controls">
              <span className="ideas-bizs" role="group" aria-label="Show a business">
                {BUSINESSES.map((x, i) => (
                  <button
                    key={x.key}
                    type="button"
                    className={`ideas-biz${i === biz ? ' is-now' : ''}`}
                    aria-pressed={i === biz}
                    onClick={() => showBusiness(i)}
                  >
                    {x.label}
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
          <p className="visually-hidden">{describe(b)}</p>
        </figure>

        <div className="ideas-cta">
          <Link to={START_FROM_WHAT_YOU_HAVE} className="btn btn-primary btn-lg ideas-start">
            <span>Start from what you have</span>
            <Icon name="arrowRight" size={18} />
          </Link>
          <p className="ideas-cta-note">Your first message begins “I have a …”, and you finish it in your own words.</p>
        </div>
      </div>
    </section>
  );
}
