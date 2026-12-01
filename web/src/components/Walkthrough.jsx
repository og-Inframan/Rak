import { useState } from 'react';
import Dialog from './Dialog.jsx';
import Icon from './Icon.jsx';
import '../styles/walkthrough.css';

// The app's walkthrough (api/internal/store/walkthrough.go): every screen of
// every part of the app, how to reach it and what it does, with a picture of
// it at a phone's size. The owner's project page shows it, and so does the
// admin console, read-only; a screen opens larger with its steps.

/** A screen's way to it from its part of the app's start: "Open /admin → Tap Partners". */
export function howWords(how) {
  return (Array.isArray(how) ? how : []).filter(Boolean).join(' → ');
}

/** The walkthrough's screens in order, each with its part of the app: what the dialog steps through. */
export function screensOf(walkthrough) {
  const out = [];
  for (const section of walkthrough?.sections ?? []) {
    for (const screen of section.screens ?? []) out.push({ section, screen });
  }
  return out;
}

/** A screen's picture, small: its thumbnail, or a frame where it has none. */
function Thumb({ screen }) {
  if (!screen.thumb_url) {
    return (
      <span className="wt-thumb is-empty" aria-hidden="true">
        <Icon name="photo" size={18} />
      </span>
    );
  }
  return <img className="wt-thumb" src={screen.thumb_url} alt="" loading="lazy" decoding="async" />;
}

/** One screen larger: its picture, the way to it and what it does. */
function ScreenView({ section, screen }) {
  const how = Array.isArray(screen.how) ? screen.how.filter(Boolean) : [];
  return (
    <div className="wt-view">
      {screen.image_url ? (
        <img className="wt-picture" src={screen.image_url} alt={`${screen.title}, as it looks`} />
      ) : (
        <p className="muted small">No picture of this screen yet.</p>
      )}
      <div className="wt-view-words">
        {screen.say ? <p>{screen.say}</p> : null}
        {how.length ? (
          <>
            <p className="wt-view-label">How to get there, from {section.title}</p>
            <ol className="wt-steps">
              {how.map((step, i) => (
                <li key={i}>{step}</li>
              ))}
            </ol>
          </>
        ) : null}
        {screen.url_path ? <p className="wt-path">{screen.url_path}</p> : null}
      </div>
    </div>
  );
}

/**
 * The walkthrough's parts, each with its screens: a picture, a title and the
 * way to it. A screen opens larger in a dialog, which steps through them all.
 */
export function WalkthroughScreens({ walkthrough }) {
  const all = screensOf(walkthrough);
  const [open, setOpen] = useState(-1);
  const shown = open >= 0 && open < all.length ? all[open] : null;
  let n = 0;
  return (
    <div className="wt">
      {(walkthrough?.sections ?? []).map((section) => {
        const screens = section.screens ?? [];
        if (!screens.length) return null;
        return (
          <section key={section.id} className="wt-section" aria-label={section.title}>
            <h3 className="wt-section-title">{section.title}</h3>
            <ol className="wt-screens">
              {screens.map((screen) => {
                const at = n++;
                const how = howWords(screen.how);
                return (
                  <li key={screen.id}>
                    <button type="button" className="wt-screen" onClick={() => setOpen(at)}>
                      <Thumb screen={screen} />
                      <span className="wt-screen-words">
                        <span className="wt-screen-title">{screen.title}</span>
                        {how ? <span className="wt-screen-how">{how}</span> : null}
                      </span>
                    </button>
                  </li>
                );
              })}
            </ol>
          </section>
        );
      })}
      <Dialog
        open={Boolean(shown)}
        onClose={() => setOpen(-1)}
        title={shown ? shown.screen.title : ''}
        description={shown ? shown.section.title : ''}
        className="wt-dialog"
        nav={
          all.length > 1
            ? {
                position: `Screen ${open + 1} of ${all.length}`,
                previous: 'Previous screen',
                next: 'Next screen',
                onPrevious: () => setOpen((i) => (i - 1 + all.length) % all.length),
                onNext: () => setOpen((i) => (i + 1) % all.length),
              }
            : undefined
        }
      >
        {shown ? <ScreenView section={shown.section} screen={shown.screen} /> : null}
      </Dialog>
    </div>
  );
}
