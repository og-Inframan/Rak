import { useEffect, useId, useRef, useState } from 'react';
import './rak.css';
import { useWords, word } from '../i18n/language.jsx';
import { offline, post, sentenceOf } from './http.js';

// An image field: the person picks (or drops) an image, it goes to RAK Kit,
// which keeps it, and onUploaded({ url, width, height }) gets its public URL
// and size. Keep the URL in the app's own table, and show it with <img>.
//
//   <ImageUpload label="Photo of the dish" value={dish.photo}
//     onUploaded={({ url }) => setDish({ ...dish, photo: url })} />
//
// Only a signed-in person gets a ticket from /api/uploads/ticket. For uploads
// by the staff on the admin page, point ticketUrl at the app's own route that
// serves rakkit.TicketHandler behind a.Admin.Require, and where the admin
// page has a PIN, send it in ticketHeaders:
//
//   <ImageUpload ticketUrl="/api/admin/uploads/ticket"
//     ticketHeaders={{ 'X-Admin-PIN': getAdminPIN() }} onUploaded={…} />
//
// The kit takes JPEG, PNG, WebP and GIF of up to 10 MB, and keeps them at most
// 2,000 pixels on their longest side, with what the file carried (its
// location among it) taken off.

const MAX_BYTES = 10 * 1024 * 1024;

function mb(bytes) {
  return `${(bytes / (1024 * 1024)).toFixed(1).replace(/\.0$/, '')} MB`;
}

/** Posts file to the ticket's upload_url as multipart "file", telling onProgress (0–100). */
function send(uploadURL, file, onProgress, xhrRef) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhrRef.current = xhr;
    xhr.open('POST', uploadURL);
    xhr.responseType = 'text';
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && e.total > 0) onProgress(Math.round((e.loaded / e.total) * 100));
    };
    xhr.onload = () => {
      let data = {};
      try {
        data = xhr.responseText ? JSON.parse(xhr.responseText) : {};
      } catch {
        data = {};
      }
      if (xhr.status >= 200 && xhr.status < 300 && typeof data.url === 'string') resolve(data);
      else reject(new Error(sentenceOf(data, xhr.status)));
    };
    xhr.onerror = () => reject(new Error(offline()));
    xhr.onabort = () => reject(new Error('aborted'));
    const form = new FormData();
    form.append('file', file);
    xhr.send(form);
  });
}

export function ImageUpload({
  onUploaded,
  value = '',
  label: labelGiven,
  hint: hintGiven,
  alt = '',
  ticketUrl = '/api/uploads/ticket',
  ticketHeaders,
  accept = 'image/*',
  disabled = false,
  className = '',
}) {
  const t = useWords();
  const label = labelGiven || t('kit.image.label');
  const hint = hintGiven || t('kit.image.hint');
  const id = useId();
  const inputRef = useRef(null);
  const xhrRef = useRef(null);
  const localRef = useRef('');
  const [preview, setPreview] = useState(value || '');
  const [phase, setPhase] = useState('idle'); // idle, ticket, uploading, done
  const [progress, setProgress] = useState(0);
  const [error, setError] = useState('');
  const [dragging, setDragging] = useState(false);

  const busy = phase === 'ticket' || phase === 'uploading';

  // A new value from the parent is the picture, unless an upload is under way.
  useEffect(() => {
    if (!busy) setPreview(value || '');
  }, [value]); // busy is read, not followed: only a new value moves the picture

  useEffect(
    () => () => {
      xhrRef.current?.abort();
      if (localRef.current) URL.revokeObjectURL(localRef.current);
    },
    [],
  );

  function letGoOfLocal() {
    if (localRef.current) URL.revokeObjectURL(localRef.current);
    localRef.current = '';
  }

  async function upload(file) {
    if (!file || busy || disabled) return;
    setError('');
    if (!file.type || !file.type.startsWith('image/')) {
      setError(t('kit.image.notImage'));
      return;
    }
    if (file.size > MAX_BYTES) {
      setError(t('kit.image.tooBig', { size: mb(file.size), max: '10 MB' }));
      return;
    }
    const before = preview;
    letGoOfLocal();
    if (typeof URL.createObjectURL === 'function') {
      localRef.current = URL.createObjectURL(file);
      setPreview(localRef.current);
    }
    const giveUp = (sentence) => {
      setError(sentence);
      setPhase('idle');
      setProgress(0);
      letGoOfLocal();
      setPreview(before);
    };

    setPhase('ticket');
    let ticket;
    try {
      const res = await post(ticketUrl, undefined, ticketHeaders);
      if (!res.ok || typeof res.data.upload_url !== 'string') {
        giveUp(sentenceOf(res.data, res.ok ? 502 : res.status));
        return;
      }
      ticket = res.data;
    } catch {
      giveUp(offline());
      return;
    }
    if (ticket.max_bytes && file.size > ticket.max_bytes) {
      giveUp(word('kit.image.tooBig', { size: mb(file.size), max: mb(ticket.max_bytes) }));
      return;
    }

    setPhase('uploading');
    setProgress(0);
    try {
      const out = await send(ticket.upload_url, file, setProgress, xhrRef);
      letGoOfLocal();
      setPreview(out.url);
      setPhase('done');
      setProgress(100);
      onUploaded?.({ url: out.url, width: out.width, height: out.height });
    } catch (err) {
      if (err.message === 'aborted') return;
      giveUp(err.message);
    } finally {
      xhrRef.current = null;
    }
  }

  function onChange(e) {
    const file = e.target.files && e.target.files[0];
    e.target.value = ''; // the same file can be picked again
    upload(file);
  }

  function onDrop(e) {
    e.preventDefault();
    setDragging(false);
    upload(e.dataTransfer?.files?.[0]);
  }

  const inputId = `${id}-file`;
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const status =
    phase === 'ticket'
      ? t('kit.image.preparing')
      : phase === 'uploading'
        ? t('kit.image.uploading', { progress })
        : phase === 'done'
          ? t('kit.image.uploaded')
          : '';

  return (
    <div className={`rak-field rak-upload ${className}`.trim()}>
      <span className="rak-label" id={`${id}-label`}>
        {label}
      </span>
      <div
        className={`rak-upload__zone${dragging ? ' rak-upload__zone--over' : ''}${busy ? ' rak-upload__zone--busy' : ''}`}
        onDragOver={(e) => {
          e.preventDefault();
          if (!busy && !disabled) setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
      >
        {preview ? (
          <img className="rak-upload__preview" src={preview} alt={alt || t('kit.image.alt', { label })} />
        ) : (
          <span className="rak-upload__empty" aria-hidden="true">
            <svg viewBox="0 0 24 24" width="28" height="28" fill="none" stroke="currentColor" strokeWidth="1.6">
              <rect x="3" y="4" width="18" height="16" rx="2" />
              <circle cx="9" cy="10" r="2" />
              <path d="M21 16l-5-5-9 9" />
            </svg>
          </span>
        )}
        <input
          ref={inputRef}
          id={inputId}
          className="rak-visually-hidden"
          type="file"
          accept={accept}
          onChange={onChange}
          disabled={busy || disabled}
          aria-labelledby={`${id}-label ${id}-choose`}
          aria-describedby={[hintId, error ? errorId : ''].filter(Boolean).join(' ')}
        />
        <label
          id={`${id}-choose`}
          className={`rak-button${preview ? ' rak-button--quiet' : ''}`}
          htmlFor={inputId}
          aria-disabled={busy || disabled || undefined}
        >
          {preview ? t('kit.image.chooseAnother') : t('kit.image.choose')}
        </label>
      </div>
      {phase === 'uploading' && (
        <div
          className="rak-progress"
          role="progressbar"
          aria-label={t('kit.image.uploadingLabel', { label })}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={progress}
        >
          <div className="rak-progress__bar" style={{ width: `${progress}%` }} />
        </div>
      )}
      <p className="rak-message" role="status" aria-live="polite">
        {status}
      </p>
      <p id={hintId} className="rak-hint">
        {hint}
      </p>
      {error && (
        <p id={errorId} className="rak-message rak-message--error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
