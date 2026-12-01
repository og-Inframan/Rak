import { useCallback, useEffect, useRef, useState } from 'react';
import { MAX_IMAGES, imageURL, listImages, uploadImage } from '../../api/rak.js';
import Dialog from '../../components/Dialog.jsx';
import Icon, { Spinner } from '../../components/Icon.jsx';
import { Button } from '../../components/ui.jsx';
import { IMAGE_ACCEPT, imageFiles, imageProblem, prepareImage } from '../../lib/images.js';
import { nextKey } from './transcript.js';

// Images in the chat (api/internal/web/chat_images.go): the customer attaches
// up to MAX_IMAGES to a message, from the camera or their photos on a phone,
// a file or a paste on a computer. Each is uploaded as it is chosen, so its
// message waits for nothing but the send; the planner is told each by its ID
// and looks at the ones it needs. Their logo or product photos the planner
// makes part of the app.

/** The words a refusal of an image is shown in: the api's sentence, or one of ours. */
function errorWords(err) {
  if (!err) return '';
  if (typeof err === 'string') return err;
  return err.message || 'RAK couldn’t take that image. Try another.';
}

/**
 * The images attached to the message being written: each uploading, ready
 * (its image as RAK kept it) or refused (why). `add` takes files from the
 * picker, a paste or a drop; one past MAX_IMAGES is said in `notice`.
 */
export function useChatImages(projectId) {
  const [attachments, setAttachments] = useState([]);
  const [notice, setNotice] = useState('');
  const live = useRef(true);
  const count = useRef(0);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  // A project of its own: what was attached to another's message is let go.
  useEffect(() => {
    setAttachments([]);
    setNotice('');
    count.current = 0;
  }, [projectId]);

  const update = useCallback((key, change) => {
    if (!live.current) return;
    setAttachments((list) => list.map((a) => (a.key === key ? { ...a, ...change } : a)));
  }, []);

  const add = useCallback(
    (files) => {
      const chosen = imageFiles(files);
      if (!chosen.length) return;
      const room = Math.max(0, MAX_IMAGES - count.current);
      const taken = chosen.slice(0, room);
      setNotice(
        chosen.length > room ? `A message carries ${MAX_IMAGES} images at most: ${room ? `the first ${room} are attached.` : 'send these first.'}` : '',
      );
      if (!taken.length) return;
      count.current += taken.length;
      const fresh = taken.map((file) => ({ key: nextKey('image'), name: file.name || 'image', file, status: 'uploading', image: null, error: '' }));
      setAttachments((list) => [...list, ...fresh]);
      for (const a of fresh) {
        const problem = imageProblem(a.file);
        if (problem) {
          update(a.key, { status: 'error', error: problem, file: null });
          continue;
        }
        (async () => {
          try {
            const ready = await prepareImage(a.file);
            const image = await uploadImage(projectId, ready);
            if (!image?.id) throw new Error('RAK couldn’t keep that image. Try it again.');
            update(a.key, { status: 'ready', image, file: null });
          } catch (err) {
            update(a.key, { status: 'error', error: errorWords(err), file: null });
          }
        })();
      }
    },
    [projectId, update],
  );

  const remove = useCallback((key) => {
    setAttachments((list) => {
      const next = list.filter((a) => a.key !== key);
      count.current = next.length;
      return next;
    });
    setNotice('');
  }, []);

  /** Takes every attachment off, as the message is sent; `restore` puts them back where it was refused. */
  const clear = useCallback(() => {
    setAttachments([]);
    setNotice('');
    count.current = 0;
  }, []);
  const restore = useCallback((list) => {
    setAttachments(list);
    count.current = list.length;
  }, []);

  const ready = attachments.filter((a) => a.status === 'ready').map((a) => a.image);
  const uploading = attachments.some((a) => a.status === 'uploading');
  return { attachments, ready, uploading, full: attachments.length >= MAX_IMAGES, notice, add, remove, clear, restore };
}

/** The camera-or-photos button of the composer, and its hidden file input. */
export function ImagePicker({ onFiles, disabled }) {
  const input = useRef(null);
  return (
    <>
      <button
        type="button"
        className="composer-attach composer-photo"
        aria-label="Attach images"
        title="Attach images: a screenshot, a design you like, your logo or photos"
        disabled={disabled}
        onClick={() => input.current?.click()}
      >
        <Icon name="photo" size={18} />
      </button>
      <input
        ref={input}
        type="file"
        accept={IMAGE_ACCEPT}
        multiple
        hidden
        tabIndex={-1}
        aria-hidden="true"
        data-testid="image-input"
        onChange={(e) => {
          onFiles(e.target.files);
          // The same photo can be chosen again after it is taken off.
          e.target.value = '';
        }}
      />
    </>
  );
}

/** The images attached to the message being written, above the box: each its thumbnail, or why it was refused, and a way to take it off. */
export function ComposerImages({ attachments, notice, onRemove }) {
  if (!attachments.length && !notice) return null;
  return (
    <div className="composer-images">
      {attachments.length ? (
        <ul className="composer-image-list" aria-label="Images attached to your message">
          {attachments.map((a) => (
            <li key={a.key} className={`composer-image is-${a.status}`}>
              {a.status === 'ready' ? (
                <img src={a.image.thumb_url} alt={a.image.name} width={56} height={56} />
              ) : a.status === 'uploading' ? (
                <span className="composer-image-busy" role="status" aria-label={`Uploading ${a.name}`}>
                  <Spinner size={16} />
                </span>
              ) : (
                <span className="composer-image-failed" aria-hidden="true">
                  <Icon name="alert" size={16} />
                </span>
              )}
              <button type="button" className="composer-image-remove" aria-label={`Remove ${a.image?.name ?? a.name}`} onClick={() => onRemove(a.key)}>
                <Icon name="x" size={12} />
              </button>
              {a.status === 'error' ? (
                <span className="composer-image-error" role="alert">
                  {a.error}
                </span>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
      {notice ? (
        <p className="composer-image-notice" role="status">
          {notice}
        </p>
      ) : null}
    </div>
  );
}

/**
 * The images a message of the customer's carries, as thumbnails above its
 * words; one opens larger. `images` are the message's ({id, name, width,
 * height}); a message being sent shows them too.
 */
export function MessageImages({ projectId, images }) {
  const [open, setOpen] = useState(null);
  if (!Array.isArray(images) || !images.length) return null;
  const at = open == null ? -1 : images.findIndex((im) => im.id === open);
  const shown = at >= 0 ? images[at] : null;
  const move = (step) => setOpen(images[(at + step + images.length) % images.length].id);
  return (
    <>
      <ul className={`msg-images is-${Math.min(images.length, 4)}`} aria-label={images.length === 1 ? 'An image' : `${images.length} images`}>
        {images.map((im) => (
          <li key={im.id}>
            <button type="button" className="msg-image" onClick={() => setOpen(im.id)} aria-label={`Show ${im.name || 'the image'} larger`}>
              <img src={imageURL(projectId, im.id, { thumb: true })} alt={im.name || 'An image'} loading="lazy" />
            </button>
          </li>
        ))}
      </ul>
      <Dialog
        open={Boolean(shown)}
        title={shown?.name || 'Your image'}
        onClose={() => setOpen(null)}
        className="image-viewer"
        nav={
          images.length > 1 && shown
            ? {
                position: `Image ${at + 1} of ${images.length}`,
                previous: 'Previous image',
                next: 'Next image',
                onPrevious: () => move(-1),
                onNext: () => move(1),
              }
            : undefined
        }
        footer={<Button onClick={() => setOpen(null)}>Close</Button>}
      >
        {shown ? (
          <img className="image-viewer-img" src={imageURL(projectId, shown.id)} alt={shown.name || 'Your image'} width={shown.width} height={shown.height} />
        ) : null}
      </Dialog>
    </>
  );
}

/**
 * The customer's images the planner made part of the app (their logo,
 * product photos), as a proposed plan or change carries them: each its
 * thumbnail and what it is for. RAK puts them in the app before the build.
 * `refresh` reads them again where it changes (a new version of the plan).
 */
export function AppImages({ projectId, refresh }) {
  const [images, setImages] = useState([]);
  useEffect(() => {
    if (!projectId) return undefined;
    const controller = new AbortController();
    listImages(projectId, { signal: controller.signal })
      .then((all) => setImages(all.filter((im) => im.asset_use)))
      .catch(() => {
        // Shown again at the next version; the plan's words name them too.
      });
    return () => controller.abort();
  }, [projectId, refresh]);
  if (!images.length) return null;
  return (
    <div className="app-images">
      <h3 className="spec-steps-title">Your images in the app</h3>
      <ul className="app-image-list">
        {images.map((im) => (
          <li key={im.id} className="app-image">
            <img src={im.thumb_url} alt="" width={44} height={44} loading="lazy" />
            <span className="app-image-text">
              <span className="app-image-use">{im.asset_use}</span>
              <span className="muted small">{im.in_app ? 'In your app' : 'Goes into your app when it is built'}</span>
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
