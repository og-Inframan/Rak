import { useEffect, useId, useRef, useState } from 'react';
import Icon from '../../../components/Icon.jsx';
import { Button, ErrorNote } from '../../../components/ui.jsx';

/** The longest note on an app the customer attaches, as the api takes it. */
export const NOTE_MAX = 600;

const GITHUB = /^(?:https?:\/\/)?(?:www\.)?github\.com\/([A-Za-z0-9][A-Za-z0-9-]{0,38})\/([A-Za-z0-9._-]{1,100}?)(?:\.git)?(?:[/?#].*)?$/i;

/**
 * The repository an address names, as owner/name, or '' for an address that
 * is not a GitHub repository's (the api says so too: this only spares a
 * round trip).
 */
export function repoOfURL(url) {
  const m = GITHUB.exec(String(url ?? '').trim());
  if (!m || m[2] === '.' || m[2] === '..') return '';
  return `${m[1]}/${m[2]}`;
}

/** A GitHub repository's address to link to, or '' for anything else. */
export function githubLink(url) {
  const s = String(url ?? '').trim();
  return /^https:\/\/github\.com\/[A-Za-z0-9][A-Za-z0-9-]*\/[A-Za-z0-9._-]+$/.test(s) ? s : '';
}

/**
 * Attach an app (docs/plans/adapt-existing-app.md): the address of a public
 * GitHub repository, and what the customer likes about it, sent to the
 * planner to adapt the app's features. RAK reads it before the planner
 * answers; a refusal comes back here, with what was typed kept.
 */
export default function AttachApp({ initial = null, error = null, disabled = false, onAttach, onCancel }) {
  const [url, setURL] = useState(initial?.url ?? '');
  const [note, setNote] = useState(initial?.note ?? '');
  const [problem, setProblem] = useState('');
  const urlRef = useRef(null);
  const urlId = useId();
  const noteId = useId();
  const hintId = useId();
  const titleId = useId();

  useEffect(() => {
    urlRef.current?.focus();
  }, []);

  const submit = (e) => {
    e.preventDefault();
    if (disabled) return;
    if (!repoOfURL(url)) {
      setProblem('Paste the address of a GitHub repository, such as https://github.com/owner/app.');
      urlRef.current?.focus();
      return;
    }
    if (note.length > NOTE_MAX) {
      setProblem(`What you like about it can be ${NOTE_MAX} characters at most.`);
      return;
    }
    setProblem('');
    onAttach?.({ url: url.trim(), note: note.trim() });
  };

  return (
    <form className="attach-app" aria-labelledby={titleId} noValidate onSubmit={submit} onKeyDown={(e) => e.key === 'Escape' && onCancel?.()}>
      <div className="attach-app-head">
        <Icon name="paperclip" size={16} />
        <h3 id={titleId}>Adapt an app you like</h3>
      </div>
      <p className="muted small attach-app-intro">
        Paste the address of a public GitHub repository. The planner reads how that app works, and suggests how its pages and
        journeys could work for your business. It copies none of its code.
      </p>
      {error ? <ErrorNote error={error} compact /> : null}
      <label className="field" htmlFor={urlId}>
        <span className="field-label">Its GitHub address</span>
        <input
          id={urlId}
          ref={urlRef}
          className="input"
          type="text"
          inputMode="url"
          placeholder="https://github.com/owner/app"
          autoComplete="off"
          spellCheck={false}
          value={url}
          onChange={(e) => {
            setURL(e.target.value);
            setProblem('');
          }}
          aria-describedby={hintId}
          aria-invalid={problem && !repoOfURL(url) ? true : undefined}
        />
      </label>
      <label className="field" htmlFor={noteId}>
        <span className="field-label">What do you like about it? (optional)</span>
        <textarea
          id={noteId}
          className="input attach-app-note"
          rows={2}
          placeholder="The way people book a table, the menu with photos…"
          value={note}
          onChange={(e) => {
            setNote(e.target.value);
            setProblem('');
          }}
        />
      </label>
      <p id={hintId} className={`field-hint${problem ? ' is-error' : ''}`} role={problem ? 'alert' : undefined}>
        {problem || (note.length > NOTE_MAX - 100 ? `${note.length} of ${NOTE_MAX} characters` : 'Public repositories only, for now.')}
      </p>
      <div className="attach-app-actions">
        <Button type="button" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" variant="primary" disabled={disabled || !url.trim()}>
          Attach and ask the planner
        </Button>
      </div>
    </form>
  );
}
