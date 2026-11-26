import { useCallback, useEffect, useRef, useState } from 'react';
import { designURL } from '../../api/rak.js';
import Icon from '../../components/Icon.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import '../../styles/live-build.css';

// The live view of a build (docs/plans/live-build.md, R2): what the builder
// does now, in the customer's words, beside a phone that shows the design
// being built, then the app itself once a version of it is live.

/** How many of the feed's lines are kept, and how many drawn (the rest fade out above). */
export const FEED_KEPT = 60;
export const FEED_DRAWN = 12;
/** A read's new lines are shown one after another over about this long. */
export const DRIP_SPAN_MS = 2400;
const DRIP_MIN_MS = 400;
const DRIP_MAX_MS = 1200;
/** More than this many waiting, and the feed catches up at once. */
const DRIP_BACKLOG = 8;

/**
 * The feed with the lines a read brought: each once, by its ID. A tick for
 * the line just above it (a test that passed, read after the test began) is
 * set on that line, in place.
 */
export function mergeFeed(list, incoming) {
  let out = list;
  const seen = new Set(list.map((l) => l.id));
  for (const raw of incoming ?? []) {
    const words = typeof raw?.words === 'string' ? raw.words.trim() : '';
    if (!words || raw.id == null || seen.has(raw.id)) continue;
    seen.add(raw.id);
    const line = { id: raw.id, key: String(raw.id), at: raw.at, step: Number(raw.step) || 0, words, done: Boolean(raw.done) };
    const last = out[out.length - 1];
    if (line.done && last && !last.done && last.words === words) {
      out = [...out.slice(0, -1), { ...last, id: line.id, done: true }];
      continue;
    }
    out = [...out, line];
  }
  return out.length > FEED_KEPT ? out.slice(-FEED_KEPT) : out;
}

/**
 * Lines shown one after another, a second or so apart, as the builder did
 * them: a read brings a few seconds of the builder's work at once, and the
 * feed plays it out over the next read's wait. What is there when the feed
 * first loads is shown at once. Returns the lines to show, and the keys of
 * those that were there from the start (drawn without their entry).
 */
export function useDrip(lines, loaded) {
  const [shownKey, setShownKey] = useState(null);
  const first = useRef(null);
  // Whether a line was shown lately: the next waits its turn; after a quiet
  // while, a new line is shown at once.
  const idle = useRef(true);
  const quiet = useRef(null);
  useEffect(() => () => clearTimeout(quiet.current), []);

  // The first read: everything there is shown, as it is.
  useEffect(() => {
    if (!loaded || first.current) return;
    first.current = new Set(lines.map((l) => l.key));
    setShownKey(lines.length ? lines[lines.length - 1].key : '');
  }, [loaded, lines]);

  let end = 0;
  if (shownKey) {
    const at = lines.findIndex((l) => l.key === shownKey);
    end = at < 0 ? lines.length : at + 1;
  }
  const waiting = shownKey == null ? 0 : lines.length - end;

  useEffect(() => {
    if (waiting <= 0) return undefined;
    if (waiting > DRIP_BACKLOG) {
      // Far behind (a tab back from the background): catch up, the last two still played.
      setShownKey(lines[lines.length - 3].key);
      return undefined;
    }
    const gap = Math.min(DRIP_MAX_MS, Math.max(DRIP_MIN_MS, Math.floor(DRIP_SPAN_MS / waiting)));
    const t = setTimeout(
      () => {
        idle.current = false;
        clearTimeout(quiet.current);
        quiet.current = setTimeout(() => {
          idle.current = true;
        }, DRIP_MAX_MS);
        setShownKey(lines[end].key);
      },
      idle.current ? 0 : gap,
    );
    return () => clearTimeout(t);
  }, [waiting, end, lines]);

  return { shown: lines.slice(0, end), steady: first.current ?? new Set() };
}

/**
 * What the builder does now, a line for each thing, the newest at the
 * bottom with a soft pulse while it is the thing being done; above it, what
 * it did, fading. `now` is a line of the build's own (its stage) shown as
 * the current one where the builder is not writing.
 */
export function LiveFeed({ lines, loaded, current = false, now = '', label = 'What the builder is doing' }) {
  const { shown, steady } = useDrip(lines, loaded);
  const drawn = shown.slice(-FEED_DRAWN);
  const pulse = current && !now ? drawn[drawn.length - 1]?.key : null;
  if (!drawn.length && !now) return null;
  return (
    <div className="lb-feed">
      <ol className="lb-feed-lines" aria-label={label}>
        {drawn.map((l) => (
          <li
            key={l.key}
            className={`lb-line${l.done ? ' is-done' : ''}${l.key === pulse ? ' is-now' : ''}${steady.has(l.key) ? '' : ' is-new'}`}
          >
            <span className="lb-line-in">
              <span className="lb-line-dot" aria-hidden="true">
                {l.done ? <Icon name="check" size={11} /> : null}
              </span>
              <span className="lb-line-words">
                {l.words}
                {l.done ? <span className="visually-hidden">: done</span> : null}
              </span>
            </span>
          </li>
        ))}
        {now ? (
          <li key={`now-${now}`} className="lb-line is-now is-stage is-new">
            <span className="lb-line-in">
              <span className="lb-line-dot" aria-hidden="true" />
              <span className="lb-line-words">{now}</span>
            </span>
          </li>
        ) : null}
      </ol>
    </div>
  );
}

/**
 * The phone: the frames it holds, the newest shown once it has loaded, so
 * a reload never shows a blank screen. A frame that never says it loaded is
 * shown anyway after a few seconds.
 */
function useFrames(src, live, reload) {
  const [frames, setFrames] = useState(() => (src ? [{ id: 1, src, live, loaded: false }] : []));
  const next = useRef(2);
  const last = useRef({ src, reload });
  useEffect(() => {
    if (last.current.src === src && last.current.reload === reload) return;
    last.current = { src, reload };
    if (!src) {
      setFrames([]);
      return;
    }
    const id = next.current++;
    setFrames((list) => [...list.filter((f) => f.loaded).slice(-1), { id, src, live, loaded: false }]);
  }, [src, live, reload]);
  const loadedFrame = useCallback(
    (id) =>
      setFrames((list) => {
        const i = list.findIndex((f) => f.id === id);
        if (i < 0 || list[i].loaded) return list;
        // Shown: those before it go.
        return list.slice(i).map((f) => (f.id === id ? { ...f, loaded: true } : f));
      }),
    [],
  );
  return [frames, loadedFrame];
}

const FRAME_SHOWN_AFTER_MS = 6000;

function PhoneFrame({ frame, onLoaded }) {
  useEffect(() => {
    if (frame.loaded) return undefined;
    const t = setTimeout(() => onLoaded(frame.id), FRAME_SHOWN_AFTER_MS);
    return () => clearTimeout(t);
  }, [frame.id, frame.loaded, onLoaded]);
  return (
    <iframe
      className={`lb-frame${frame.loaded ? ' is-loaded' : ''}`}
      src={frame.src}
      title={frame.live ? 'Your app, live' : 'The design your app is built from'}
      // The live app runs its own scripts, in its own origin; a design's page runs none.
      sandbox={frame.live ? 'allow-scripts allow-same-origin' : ''}
      referrerPolicy={frame.live ? 'no-referrer' : 'same-origin'}
      tabIndex={-1}
      onLoad={() => onLoaded(frame.id)}
    />
  );
}

/**
 * The app in a phone, beside the feed. Before its first version is live, the
 * design being built (the one chosen, which RAK serves); once a version is
 * live, and the app lets RAK's page show it, the app itself, loaded again
 * each time a step goes live (`reload`). `moment` says so over the phone for
 * a while ("Step 2 is live").
 */
export function BuildPreview({ projectId, spec, liveURL = '', liveFrame = false, reload = 0, moment = null }) {
  const live = safeHref(liveURL);
  const framed = liveFrame && live && live.startsWith('https:') ? live : null;
  const design = spec?.design?.message_id ? designURL(projectId, spec.design.message_id) : null;
  const src = framed || design;
  const [frames, loadedFrame] = useFrames(src, Boolean(framed), framed ? reload : 0);

  let caption = 'Your app appears here as it’s built';
  if (framed) caption = 'Your app, live';
  else if (live) caption = 'The design it’s built from';
  else if (design) caption = 'The design being built';

  return (
    <figure className={`lb-preview${framed ? ' is-live' : ''}${moment ? ' has-moment' : ''}`}>
      <div className="lb-phone">
        <div className="lb-screen">
          {frames.map((f) => (
            <PhoneFrame key={f.id} frame={f} onLoaded={loadedFrame} />
          ))}
          {!src ? (
            <span className="lb-screen-empty" aria-hidden="true">
              <Icon name="spark" size={20} />
            </span>
          ) : null}
        </div>
        {/* Seen, not heard: the project page's toast (Moments.jsx) says the
            same moment to a screen reader, once. */}
        <div className="lb-moment-slot" aria-hidden="true">
          {moment ? (
            <p key={moment.key} className="lb-moment">
              <span className="lb-moment-bulb" aria-hidden="true" />
              {moment.words}
            </p>
          ) : null}
        </div>
      </div>
      <figcaption className="lb-caption">
        <span>{caption}</span>
        {live ? (
          <a className="lb-open" href={live} target="_blank" rel="noopener noreferrer" aria-label={`Open your app, ${displayURL(live)}`}>
            Open it
            <Icon name="external" size={13} />
          </a>
        ) : null}
      </figcaption>
    </figure>
  );
}
