import { useEffect, useId, useRef, useState } from 'react';
import Icon from '../../../components/Icon.jsx';
import { Button, ErrorNote } from '../../../components/ui.jsx';
import { MAX_UPLOAD_BYTES } from '../../../api/rak.js';
import { GUIDES, HowToDialog } from './HowTo.jsx';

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

/** A GitHub personal access token: a fine-grained one, or a classic one (the api checks the same). */
const TOKEN = /^(?:github_pat_[A-Za-z0-9_]{20,240}|ghp_[A-Za-z0-9]{20,240})$/;

/** Says a pasted token reads as a GitHub personal access token. */
export function validToken(token) {
  return TOKEN.test(String(token ?? '').trim());
}

/**
 * GitHub's page that makes a fine-grained token, filled in for reading the
 * repository: read-only access to its contents, for one day, its owner as the
 * token's resource owner. The repository itself is chosen on GitHub's page:
 * a link cannot choose it.
 */
export function tokenURL(repo) {
  const [owner, name] = String(repo ?? '').split('/');
  const params = new URLSearchParams();
  params.set('name', (name ? `RAK reads ${name}` : 'RAK reads an app').slice(0, 40));
  params.set(
    'description',
    name
      ? `Lets RAK read ${owner}/${name} once, to adapt its features to my app. Read-only.`
      : 'Lets RAK read one repository once, to adapt its features to my app. Read-only.',
  );
  if (owner && name) params.set('target_name', owner);
  params.set('expires_in', '1');
  params.set('contents', 'read');
  return `https://github.com/settings/personal-access-tokens/new?${params}`;
}

/** The refusals that mean RAK could not see the repository, or the token could not read it: the private part opens. */
const PRIVATE_CODES = new Set(['reference_not_found', 'reference_token_refused', 'reference_token_no_access']);

/**
 * An uploaded .zip's app name, as the api names it from the file: the file's
 * name without .zip, or '' for none.
 */
export function uploadNameOf(fileName) {
  const base = String(fileName ?? '').split(/[\\/]/).pop() ?? '';
  return base.replace(/\.zip$/i, '').trim();
}

/** A file's size in words: "1.2 MB", "300 KB". */
export function sizeWords(bytes) {
  const n = Number(bytes) || 0;
  if (n >= 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(n / 1024))} KB`;
}

/** What is wrong with a file chosen to upload, or '' for nothing. */
export function uploadProblem(file) {
  if (!file) return 'Choose the .zip of the app’s code.';
  if (!/\.zip$/i.test(file.name ?? '')) return 'Choose a .zip file: zip the app’s folder first, then choose the .zip.';
  if (file.size > MAX_UPLOAD_BYTES) {
    return `That .zip is ${sizeWords(file.size)}: RAK reads ${MAX_UPLOAD_BYTES / (1024 * 1024)} MB at most. Zip the app’s code without its node_modules, builds and pictures.`;
  }
  if (file.size === 0) return 'That .zip is empty. Zip the app’s folder again.';
  return '';
}

/** A GitHub repository's address to link to, or '' for anything else. */
export function githubLink(url) {
  const s = String(url ?? '').trim();
  return /^https:\/\/github\.com\/[A-Za-z0-9][A-Za-z0-9-]*\/[A-Za-z0-9._-]+$/.test(s) ? s : '';
}

/**
 * Attach an app (docs/plans/adapt-existing-app.md): the address of a GitHub
 * repository, or a .zip of the app's code for a customer who would rather not
 * connect GitHub, and what the customer likes about it, sent to the planner
 * to adapt the app's features. A private repository needs a read-only token
 * the customer makes for it: RAK uses it for that one read and keeps it
 * nowhere, and this panel keeps it only while it is open. A .zip is read
 * once, in memory, and kept nowhere. RAK reads the app before the planner
 * answers; a refusal comes back here, with what was typed or chosen kept.
 */
export default function AttachApp({ initial = null, error = null, disabled = false, onAttach, onCancel }) {
  const [from, setFrom] = useState(initial?.file ? 'upload' : 'github');
  const [file, setFile] = useState(initial?.file ?? null);
  const [url, setURL] = useState(initial?.url ?? '');
  const [note, setNote] = useState(initial?.note ?? '');
  const [token, setToken] = useState(initial?.token ?? '');
  const [isPrivate, setPrivate] = useState(Boolean(initial?.token) || PRIVATE_CODES.has(error?.code));
  const [problem, setProblem] = useState('');
  // The how-to guide open, zip or token, or null.
  const [guide, setGuide] = useState(null);
  const urlRef = useRef(null);
  const tokenRef = useRef(null);
  const urlId = useId();
  const noteId = useId();
  const hintId = useId();
  const titleId = useId();
  const privateId = useId();
  const tokenId = useId();
  const tokenHintId = useId();
  const fileId = useId();
  const fileHintId = useId();
  const fromName = useId();
  const fileRef = useRef(null);
  const upload = from === 'upload';
  const repo = repoOfURL(url);
  const repoName = repo ? repo.split('/')[1] : '';

  useEffect(() => {
    (initial?.file ? fileRef : urlRef).current?.focus();
    // Focus on opening alone: choosing GitHub or a .zip leaves it where it is.
  }, []);

  // The easier way, for someone new to GitHub: their app downloaded as a .zip.
  const switchToZip = () => {
    setFrom('upload');
    setProblem('');
  };

  const submit = (e) => {
    e.preventDefault();
    if (disabled) return;
    if (upload) {
      const why = uploadProblem(file);
      if (why) {
        setProblem(why);
        fileRef.current?.focus();
        return;
      }
      if (note.length > NOTE_MAX) {
        setProblem(`What you like about it can be ${NOTE_MAX} characters at most.`);
        return;
      }
      setProblem('');
      onAttach?.({ file, note: note.trim() });
      return;
    }
    if (!repoOfURL(url)) {
      setProblem('Paste the address of a GitHub repository, such as https://github.com/owner/app.');
      urlRef.current?.focus();
      return;
    }
    if (note.length > NOTE_MAX) {
      setProblem(`What you like about it can be ${NOTE_MAX} characters at most.`);
      return;
    }
    if (isPrivate && !token.trim()) {
      setProblem('Paste the token you made for it, or untick “It’s a private repository”.');
      tokenRef.current?.focus();
      return;
    }
    if (isPrivate && !validToken(token)) {
      setProblem('That isn’t a GitHub token. Paste the token GitHub showed you when you made it: it starts with github_pat_.');
      tokenRef.current?.focus();
      return;
    }
    setProblem('');
    const sent = { url: url.trim(), note: note.trim() };
    if (isPrivate) sent.token = token.trim();
    onAttach?.(sent);
  };

  return (
    <form className="attach-app" aria-labelledby={titleId} noValidate onSubmit={submit} onKeyDown={(e) => e.key === 'Escape' && onCancel?.()}>
      <div className="attach-app-head">
        <Icon name="paperclip" size={16} />
        <h3 id={titleId}>Adapt an app you like</h3>
      </div>
      <p className="muted small attach-app-intro">
        {upload ? 'Upload a .zip of the app’s code. ' : 'Paste the address of a GitHub repository. '}
        The planner reads how that app works, and suggests how its pages and journeys could work for your business. It copies none
        of its code.
      </p>
      <fieldset className="attach-app-from">
        <legend className="visually-hidden">Where the app’s code is</legend>
        {[
          ['github', 'On GitHub'],
          ['upload', 'A .zip on my computer'],
        ].map(([value, label]) => (
          <label key={value} className={`attach-app-from-choice${from === value ? ' is-on' : ''}`}>
            <input
              type="radio"
              name={fromName}
              value={value}
              checked={from === value}
              onChange={() => {
                setFrom(value);
                setProblem('');
              }}
            />
            <span>{label}</span>
          </label>
        ))}
      </fieldset>
      {error ? <ErrorNote error={error} compact /> : null}
      {upload ? (
        <div className="field">
          <label className="field-label" htmlFor={fileId}>
            The app’s code, as a .zip
          </label>
          <input
            id={fileId}
            ref={fileRef}
            className="attach-app-file"
            type="file"
            accept=".zip,application/zip,application/x-zip-compressed"
            onChange={(e) => {
              setFile(e.target.files?.[0] ?? null);
              setProblem('');
            }}
            aria-describedby={fileHintId}
            aria-invalid={problem && uploadProblem(file) ? true : undefined}
          />
          <p id={fileHintId} className="field-hint">
            {file
              ? `${file.name} · ${sizeWords(file.size)}`
              : 'On a Mac, right-click the app’s folder and choose Compress. On Windows, choose Send to, Compressed folder.'}
          </p>
          <Button type="button" size="sm" variant="secondary" icon="play" className="attach-app-howto" onClick={() => setGuide('zip')}>
            Is it on GitHub? Watch how to download it
          </Button>
        </div>
      ) : (
        <>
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
          <label className="attach-app-private-toggle" htmlFor={privateId}>
            <input
              id={privateId}
              type="checkbox"
              checked={isPrivate}
              onChange={(e) => {
                setPrivate(e.target.checked);
                setProblem('');
                if (!e.target.checked) setToken('');
              }}
            />
            <span>It’s a private repository</span>
          </label>
        </>
      )}
      {isPrivate && !upload ? (
        <div className="attach-app-private">
          <div className="attach-app-easier">
            <p className="small">
              <strong>New to GitHub?</strong> It’s easier to download your app from GitHub as a .zip and upload it here. No token
              needed.
            </p>
            <div className="attach-app-easier-actions">
              <Button type="button" size="sm" variant="secondary" icon="play" onClick={() => setGuide('zip')}>
                Watch how (20 s)
              </Button>
              <Button type="button" size="sm" variant="ghost" onClick={switchToZip}>
                Upload a .zip instead
              </Button>
            </div>
          </div>
          <p className="small">
            RAK needs a read-only token for it. RAK uses it once, to read the app, and keeps it nowhere. You can delete it on GitHub
            once the planner has answered; it expires in a day anyway.
          </p>
          <ol className="small attach-app-steps">
            <li>
              <a href={tokenURL(repo)} target="_blank" rel="noopener noreferrer">
                Make a token on GitHub
              </a>
              : it opens with read-only access to code, for one day.
            </li>
            <li>
              Under <strong>Repository access</strong>, choose <strong>Only select repositories</strong> and pick{' '}
              <strong>{repoName || 'the repository'}</strong>. Then press <strong>Generate token</strong>.
            </li>
            <li>Copy the token, and paste it here.</li>
          </ol>
          <Button type="button" size="sm" variant="secondary" icon="play" className="attach-app-howto" onClick={() => setGuide('token')}>
            Watch how to make a token (40 s)
          </Button>
          <label className="field" htmlFor={tokenId}>
            <span className="field-label">Token</span>
            <input
              id={tokenId}
              ref={tokenRef}
              className="input"
              type="password"
              placeholder="github_pat_…"
              autoComplete="off"
              spellCheck={false}
              value={token}
              onChange={(e) => {
                setToken(e.target.value);
                setProblem('');
              }}
              aria-describedby={tokenHintId}
              aria-invalid={problem && isPrivate && !validToken(token) ? true : undefined}
            />
          </label>
          <p id={tokenHintId} className="field-hint">
            A repository of an organization may need the organization to approve the token first.
          </p>
        </div>
      ) : null}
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
        {problem ||
          (note.length > NOTE_MAX - 100
            ? `${note.length} of ${NOTE_MAX} characters`
            : upload
              ? `${MAX_UPLOAD_BYTES / (1024 * 1024)} MB at most. RAK reads the code once and keeps the .zip nowhere.`
              : 'Public repositories, or private ones with a token.')}
      </p>
      <div className="attach-app-actions">
        <Button type="button" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" variant="primary" disabled={disabled || (upload ? !file : !url.trim())}>
          {upload ? 'Upload and ask the planner' : 'Attach and ask the planner'}
        </Button>
      </div>
      <HowToDialog
        guide={guide ? GUIDES[guide] : null}
        open={Boolean(guide)}
        onClose={() => setGuide(null)}
        footer={
          guide === 'zip' && !upload ? (
            <Button
              type="button"
              variant="primary"
              onClick={() => {
                setGuide(null);
                switchToZip();
              }}
            >
              Upload a .zip
            </Button>
          ) : null
        }
      />
    </form>
  );
}
