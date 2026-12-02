import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { Link, useLocation, useNavigate } from 'react-router-dom';
import { useAccount } from '../../account/AccountContext.jsx';
import {
  attachReference,
  attachUpload,
  buildWithDesign,
  choosePalette,
  getMessages,
  getMessagesAfter,
  getRetry,
  pickRedesignDesign,
  retryLastMessage,
  sendAnswers,
  sendMessage,
} from '../../api/rak.js';
import { isAbort } from '../../api/client.js';
import Icon from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Button, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { humanize } from '../../lib/words.js';
import AttachApp, { repoOfURL, uploadNameOf } from './cards/AttachApp.jsx';
import { DesignCard, DesignRow, DesignViewer } from './cards/DesignCards.jsx';
import GalleryNotice from '../gallery/GalleryNotice.jsx';
import PalettesCard from './cards/PalettesCard.jsx';
import QuestionsCard from './cards/QuestionsCard.jsx';
import { AnswersReply, ChoiceReply, ReferenceReply } from './cards/Replies.jsx';
import Notice from './Notice.jsx';
import { useSettleIn } from './settle.js';
import { dropAnswer, fromSaved, isCard, isNotice, mergeNotices, newestID, nextKey, orderTurns, readCards } from './transcript.js';
import { ComposerImages, ImagePicker, MessageImages, useChatImages } from './ChatImages.jsx';

export const MESSAGE_MAX = 20000;

/** A number as people here write it: 20,000. */
const count = (n) => n.toLocaleString('en-IN');

/**
 * How often the page looks for RAK's notices while a build runs, and how
 * soon it looks once more after one ends (a notice of a failure can be kept
 * a moment after the build reads as ended).
 */
export const NOTICE_POLL_MS = 10000;
export const NOTICE_AGAIN_MS = 3000;

const SUGGESTIONS = [
  'I run a bakery and want customers to order cakes online for collection.',
  'I need a booking page for my hair salon, with my opening hours.',
  'I want to keep track of my shop’s stock and get told when something runs low.',
];

/** For someone who knows what they have, not yet what to build: the planner suggests apps. */
const HAVE_SUGGESTIONS = ['I run a tuition class.', 'My family has a dairy.', 'We run a temple trust.'];

/** A tool step's line: its summary, or its name in words. */
export function toolLine(step) {
  if (step.summary) return step.summary;
  const name = String(step.tool || '').replace(/^rak_/, '');
  return humanize(name) || 'Worked on it';
}

/** A change the planner proposed, in a line: its title and how many steps, where it has them. */
export function proposedWords(change) {
  const title = String(change?.title ?? '').trim();
  const n = Array.isArray(change?.steps) ? change.steps.length : 0;
  if (change?.amends) return title ? `Proposed new steps: ${title}` : 'Proposed new steps for your change';
  if (!title) return 'Proposed a change to your app';
  return n > 1 ? `Proposed a change: ${title}, in ${n} steps` : `Proposed a change: ${title}`;
}

function Step({ step, onReview }) {
  if (step.type === 'spec') {
    return (
      <div className="step-line step-line-card">
        <Icon name="doc" size={14} />
        <span>
          Wrote plan v{step.spec.version}
          {step.spec.title ? `: ${step.spec.title}` : ''}
        </span>
        {onReview ? (
          <button type="button" className="link-btn" onClick={() => onReview('spec')}>
            Review the plan
          </button>
        ) : null}
      </div>
    );
  }
  if (step.type === 'change') {
    return (
      <div className="step-line step-line-card">
        <Icon name="spark" size={14} />
        <span>{proposedWords(step.change)}</span>
        {onReview ? (
          <button type="button" className="link-btn" onClick={() => onReview('change')}>
            Review the change
          </button>
        ) : null}
      </div>
    );
  }
  return (
    <div className="step-line">
      <Icon name="tool" size={14} />
      <span>{toolLine(step)}</span>
    </div>
  );
}

function AssistantMessage({ item, onReview, streaming = false, footer = null }) {
  const steps = item.steps ?? [];
  if (!streaming && !steps.length && !item.text && !footer) return null;
  return (
    <article className="msg msg-assistant" aria-busy={streaming || undefined} aria-label="The planner">
      <span className="msg-avatar" aria-hidden="true">
        R
      </span>
      <div className="msg-body">
        {steps.length ? (
          <div className="msg-steps">
            {steps.map((step) => (
              <Step key={step.key} step={step} onReview={onReview} />
            ))}
          </div>
        ) : null}
        {item.text ? <Markdown>{item.text}</Markdown> : null}
        {streaming && !item.text ? (
          <p className="thinking">
            <span className="dots" aria-hidden="true">
              <span />
              <span />
              <span />
            </span>
            {steps.length ? 'Working on it' : 'Thinking'}
          </p>
        ) : null}
        {footer}
      </div>
    </article>
  );
}

/**
 * The Retry of the last exchange: the planner asked again for its answer to
 * the customer's last message, which takes the answer's place. Where it
 * can't be asked again now (a build runs from the answer, it is still being
 * written), why, in words, in its place.
 */
function RetryLine({ state, busy, error, onRetry, align = 'start' }) {
  return (
    <div className={`msg-retry msg-retry-${align}`}>
      {state.allowed ? (
        <Button
          variant="ghost"
          size="sm"
          icon="retry"
          busy={busy}
          onClick={onRetry}
          className="msg-retry-btn"
          title="Ask the planner again: its new answer takes this one's place"
        >
          {busy ? 'Retrying…' : 'Retry'}
        </Button>
      ) : state.reason ? (
        <p className="msg-retry-note">{state.reason}</p>
      ) : null}
      {error ? <ErrorNote error={error} compact /> : null}
    </div>
  );
}

/** A card of the planner's sits under its words, in the planner's column. */
function CardSlot({ children, label = 'The planner', kind }) {
  return (
    <article className="msg msg-assistant msg-card" aria-label={label} data-card-kind={kind} tabIndex={-1}>
      <span className="msg-avatar-space" aria-hidden="true" />
      <div className="msg-body">{children}</div>
    </article>
  );
}

function UserItem({ item, cards, projectId, footer = null }) {
  let bubble;
  if (item.kind === 'answers') bubble = <AnswersReply item={item} card={cards.get(item.data?.message_id)?.data} />;
  else if (item.kind === 'choice') bubble = <ChoiceReply item={item} />;
  else if (item.kind === 'reference') bubble = <ReferenceReply item={item} />;
  else if (item.text) bubble = <div className="msg-bubble">{item.text}</div>;
  // The images the customer's words carried (ChatImages.jsx).
  const images = item.kind === 'text' || !item.kind ? item.data?.images : null;
  return (
    <article className={`msg msg-user${item.pending ? ' is-pending' : ''}`} aria-label="You">
      <MessageImages projectId={projectId} images={images} />
      {bubble}
      {item.pending ? <span className="msg-status">{item.pendingLabel ?? 'Sending…'}</span> : null}
      {footer}
    </article>
  );
}

/** The transcript's items as they are drawn: designs made one after another share a row. */
function groupDesigns(list) {
  const out = [];
  for (const item of list) {
    const last = out[out.length - 1];
    if (isCard(item) && item.kind === 'design') {
      if (last?.designs) last.designs.push(item);
      else out.push({ key: `designs-${item.key}`, designs: [item] });
    } else out.push(item);
  }
  return out;
}

function ChatSkeleton() {
  return (
    <div className="chat-skeleton" aria-label="Loading the conversation">
      <Skeleton width="62%" height={44} radius={14} className="sk-right" />
      <Skeleton width="80%" height={64} radius={14} />
      <Skeleton width="45%" height={36} radius={14} className="sk-right" />
    </div>
  );
}

/**
 * The conversation with the planner. A message's answer streams in as it is
 * written: the planner's steps as quiet lines, then its words, then the cards
 * it made (questions, palettes, designs) under them. A spec or a change it
 * proposes is handed up as it arrives, so the project's state beside the chat
 * shows it before the answer ends.
 *
 * The customer answers a card in the card: the answers, a palette or a design
 * are sent from there, an answer streaming in as a message's does.
 *
 * RAK's own notices (a step live, what is built next, a build that did not
 * make it) are written as a build moves on, not in an answer: while
 * `watchNotices` (a build runs) the chat looks for new ones every
 * NOTICE_POLL_MS, and each time `noticeNudge` changes (a build ended) at
 * once and NOTICE_AGAIN_MS later, and puts them in their place in time.
 *
 * The last exchange has a Retry (api/internal/web/retry.go): the planner's
 * answer to the customer's last message, or that message where no answer
 * came, is asked again; the new answer streams in its place as an answer
 * does, and `onRetried` is told as it begins (what the answer it replaces
 * proposed is set aside). Where the answer can't be asked again now, the
 * chat says why where the Retry would be.
 *
 * The page's moments (lib/notify.js) are told what arrives: `onNotices` the
 * notices kept since the transcript was read, as they are found, and
 * `onTurn` each answer of the planner's as it ends ({id, cards: [{id, kind}],
 * spec, change, text}), so a question or a design that came while the
 * customer was away can say so.
 *
 * The page keeps the chat as it moves between its screens, hiding it where
 * it is not shown: `shown` false while it is hidden. Shown again, the newest
 * is in view, as it is while open. `onCards` is told which of the planner's
 * cards there are: palettes, designs, and questions not answered yet.
 *
 * A live app's `redesign` (the open one, or null) is chosen in the chat as
 * the first build's look was: the palettes and designs made since it started
 * can be chosen, and Build with this design picks the design, then asks the
 * planner for the change that builds it (`onRedesign` told the redesign as
 * it is then). `seed` ({text}) puts words in the box, each new one once.
 */
export default function Chat({
  projectId,
  spec = null,
  onSpec,
  onChange,
  onAnswered,
  onReview,
  onChoice,
  onBackgroundBuild,
  onBuildStarted,
  onCards,
  watchNotices = false,
  noticeNudge = 0,
  onNotices,
  onTurn,
  onRetried,
  shown = true,
  redesign = null,
  seed = null,
  onRedesign,
}) {
  const noticesTold = useRef(onNotices);
  noticesTold.current = onNotices;
  const turnTold = useRef(onTurn);
  turnTold.current = onTurn;
  const [items, setItems] = useState(null);
  const [loadError, setLoadError] = useState(null);
  const [draft, setDraftState] = useState(null);
  const draftRef = useRef(null);
  // A new project may arrive with the first words of its first message, to finish.
  const location = useLocation();
  const navigate = useNavigate();
  const [text, setText] = useState(() => (typeof location.state?.draft === 'string' ? location.state.draft : ''));
  const startedWith = useRef(Boolean(location.state?.draft));
  const [sending, setSending] = useState(false);
  const sendingRef = useRef(false);
  const [busy, setBusy] = useState(null); // {kind, id, index?}: the card whose answer is being sent
  const [cardErrors, setCardErrors] = useState({});
  const [building, setBuilding] = useState(null); // the design being built with
  // The design shown larger, and the ones drawn beside it to move through.
  const [viewing, setViewing] = useState(null); // { item, designs }
  const [sendError, setSendError] = useState(null);
  // The last exchange's Retry: what the api says of it, a refusal of one
  // asked, and whether one is asked and not begun yet.
  const [retryState, setRetryState] = useState(null);
  const [retryError, setRetryError] = useState(null);
  const [retrying, setRetrying] = useState(false);
  const retrySeq = useRef(0);
  // Attach an app: the panel open, what was typed in it, and its refusal.
  const [attaching, setAttaching] = useState(null); // {initial, error} while open
  // Images attached to the message being written (ChatImages.jsx).
  const pictures = useChatImages(projectId);
  const [announce, setAnnounce] = useState('');
  const abortRef = useRef(null);
  const logRef = useRef(null);
  const stick = useRef(true);
  const inputRef = useRef(null);
  const inputId = useId();
  const hintId = useId();
  useSettleIn(logRef);
  // Each turn's charge says what is left: the header's credits follow it.
  const { account, setCredits } = useAccount();
  const plan = account?.plan ?? null;

  const setDraft = useCallback((update) => {
    draftRef.current = typeof update === 'function' ? update(draftRef.current) : update;
    setDraftState(draftRef.current);
  }, []);

  // The newest message read: the notices kept since are those after it.
  const noticesAfter = useRef(null);

  const load = useCallback(async () => {
    setLoadError(null);
    noticesAfter.current = null;
    try {
      const messages = await getMessages(projectId);
      setItems(orderTurns(messages.map((m) => fromSaved(m, 'assistant'))));
      noticesAfter.current = newestID(messages);
      setDraft(null);
      stick.current = true;
    } catch (err) {
      setLoadError(err);
    }
  }, [projectId, setDraft]);

  /** Reads what the api says of the last exchange's Retry; one that can't be read offers none. */
  const loadRetry = useCallback(async () => {
    const seq = ++retrySeq.current;
    let state = null;
    try {
      state = await getRetry(projectId);
    } catch {
      state = null;
    }
    if (seq === retrySeq.current) setRetryState(state);
  }, [projectId]);

  const reload = useCallback(() => {
    load();
    loadRetry();
  }, [load, loadRetry]);

  /** Reads the notices kept since the last read, and shows each once, in its place. */
  const readNotices = useCallback(async () => {
    if (noticesAfter.current == null) return; // the transcript is not read yet: it has them
    const since = noticesAfter.current;
    const found = [];
    try {
      for (let page = 0; page < 5; page++) {
        const { messages, more } = await getMessagesAfter(projectId, noticesAfter.current, { kind: 'notice' });
        if (noticesAfter.current == null) return; // read again meanwhile
        found.push(...messages);
        noticesAfter.current = Math.max(noticesAfter.current, newestID(messages));
        if (!more || !messages.length) break;
      }
    } catch {
      // Looked for again at the next look.
    }
    const notices = found.filter(isNotice);
    if (!notices.length) return;
    setItems((list) => mergeNotices(list, notices));
    setAnnounce(notices[notices.length - 1].text ?? '');
    // Only what is new since the transcript was read is a moment.
    const fresh = notices.filter((n) => Number(n.id) > Number(since));
    if (fresh.length) noticesTold.current?.(fresh);
  }, [projectId]);

  // While a build runs, a look every so often.
  useEffect(() => {
    if (!watchNotices) return undefined;
    let timer = null;
    let stopped = false;
    const tick = async () => {
      await readNotices();
      if (!stopped) timer = setTimeout(tick, NOTICE_POLL_MS);
    };
    timer = setTimeout(tick, NOTICE_POLL_MS);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [watchNotices, readNotices]);

  // A build ended: a look now, and once more a moment later.
  useEffect(() => {
    if (!noticeNudge) return undefined;
    readNotices();
    const timer = setTimeout(readNotices, NOTICE_AGAIN_MS);
    return () => clearTimeout(timer);
  }, [noticeNudge, readNotices]);

  useEffect(() => {
    setItems(null);
    load();
  }, [load]);

  // The Retry is read with the conversation, and again as a build starts or
  // ends, and as the plan changes: what the last answer proposed may be
  // being built from now.
  const specStatus = spec?.status ?? null;
  useEffect(() => {
    setRetryError(null);
    loadRetry();
  }, [loadRetry, watchNotices, noticeNudge, specStatus]);

  // The first words are taken once: the page's history forgets them, and the box
  // takes the typing, its caret after them.
  useEffect(() => {
    if (location.state?.draft) navigate(`${location.pathname}${location.search}`, { replace: true, state: null });
  }, [location, navigate]);

  useEffect(() => {
    const el = inputRef.current;
    if (!items || !startedWith.current || !el) return;
    startedWith.current = false;
    el.focus({ preventScroll: true });
    el.setSelectionRange(el.value.length, el.value.length);
  }, [items]);

  // Words the page puts in the box (the Design section's Redesign): each new
  // seed takes the box's place, unless a message is being written there, and
  // the box takes the typing once it is shown.
  const seeded = useRef(null);
  useEffect(() => {
    if (!seed || seeded.current === seed) return;
    seeded.current = seed;
    setText((t) => (t.trim() ? t : seed.text));
    startedWith.current = true;
  }, [seed]);
  useEffect(() => {
    const el = inputRef.current;
    if (!shown || !seed || !startedWith.current || !items || !el) return;
    startedWith.current = false;
    el.focus({ preventScroll: true });
    el.setSelectionRange(el.value.length, el.value.length);
  }, [seed, shown, items, text]);

  useEffect(() => () => abortRef.current?.abort(), []);

  // The newest is kept in view; an empty conversation's intro is read from its top.
  useLayoutEffect(() => {
    const el = logRef.current;
    if (el && stick.current && (items?.length || draft)) el.scrollTop = el.scrollHeight;
  }, [items, draft]);

  // Shown again: the newest is in view, unless the customer had scrolled up.
  useLayoutEffect(() => {
    const el = logRef.current;
    if (shown && el && stick.current) el.scrollTop = el.scrollHeight;
  }, [shown]);

  // The box grows with what is typed, up to a limit, then scrolls.
  useLayoutEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 200)}px`;
  }, [text, shown]);

  const onScroll = () => {
    const el = logRef.current;
    if (!el) return;
    stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  };

  const setCardError = (key, error) => setCardErrors((all) => ({ ...all, [key]: error }));

  /** An answer that ended without finishing stays in the transcript when the next is asked. */
  const commitDraft = () => {
    const d = draftRef.current;
    if (!d) return;
    const kept = [];
    if (d.text || d.steps.length) kept.push({ key: nextKey('answer'), role: 'assistant', kind: 'text', steps: d.steps, text: d.text });
    kept.push(...d.cards);
    setDraft(null);
    if (kept.length) setItems((list) => [...(list ?? []), ...kept]);
  };

  /**
   * Posts to the conversation and streams the planner's answer: `local` is
   * the customer's message as shown until it is saved; `post` sends it.
   * A refusal before the answer begins removes the message again and is
   * handed to onRefused.
   */
  const run = async ({ local, post, onRefused, busyAs = null, retry = false }) => {
    if (sendingRef.current) return;
    sendingRef.current = true;
    setSending(true);
    setBusy(busyAs);
    setRetryError(null);
    stick.current = true;
    // A retry keeps what is shown until the api takes it: its answer's
    // place is cleared as its stream begins (onRetry).
    let localKey = null;
    if (retry) {
      setRetrying(true);
    } else {
      commitDraft();
      localKey = nextKey('local');
      const key = localKey;
      setItems((list) => [...(list ?? []), { key, role: 'user', kind: 'text', text: '', data: null, ...local, pending: true }]);
      setDraft({ steps: [], text: '', cards: [], status: 'streaming', error: null });
      setAnnounce('The planner is answering.');
    }

    const controller = new AbortController();
    abortRef.current = controller;
    const settle = () => {
      if (localKey) setItems((list) => list?.map((x) => (x.key === localKey ? { ...x, pending: false } : x)));
    };
    const addStep = (step) => setDraft((d) => (d ? { ...d, steps: [...d.steps, { key: nextKey('step'), ...step }] } : d));

    try {
      const { outcome } = await post(
        {
          onRetry: ({ replaced }) => {
            // The answer replaced leaves the transcript, and the new one
            // streams in its place.
            const gone = new Set(replaced);
            setItems((list) => dropAnswer(list, gone));
            setDraft({ steps: [], text: '', cards: [], status: 'streaming', error: null });
            setRetrying(false);
            setAnnounce('The planner is answering again.');
            onRetried?.();
          },
          onMessage: (saved) => {
            setItems((list) => list?.map((x) => (x.key === localKey ? fromSaved(saved, 'user') : x)));
            // Kept: the card it answers says so, while the planner goes on.
            setBusy(null);
            // The palette is the plan's once the choice is kept: the one RAK kept, else the one tapped.
            if (saved?.kind === 'choice') {
              onChoice?.({ ...local.data, ...saved.data, palette: saved.data?.palette ?? local.data?.palette ?? null });
            }
          },
          onText: (delta) => setDraft((d) => (d ? { ...d, text: d.text + delta } : d)),
          onTool: (step) => addStep({ type: 'tool', ...step }),
          onSpec: (s) => {
            addStep({ type: 'spec', spec: s });
            onSpec?.(s);
          },
          onChange: (change) => {
            addStep({ type: 'change', change });
            onChange?.(change);
          },
          onCard: (message) =>
            setDraft((d) =>
              d && !d.cards.some((c) => c.id === message.id) ? { ...d, cards: [...d.cards, fromSaved(message, 'assistant')] } : d,
            ),
          onBuild: (build) => onBackgroundBuild?.(build),
          onCredits: (credits) => setCredits(credits),
          onDone: (saved) => {
            const d = draftRef.current ?? { steps: [], text: '', cards: [] };
            const answer = saved
              ? { ...fromSaved(saved, 'assistant'), steps: d.steps, text: saved.text || d.text }
              : { key: nextKey('answer'), role: 'assistant', kind: 'text', steps: d.steps, text: d.text };
            setDraft(null);
            setItems((list) => [...(list ?? []), answer, ...d.cards]);
            turnTold.current?.({
              id: saved?.id ?? null,
              cards: d.cards.map((c) => ({ id: c.id, kind: c.kind })),
              spec: d.steps.some((s) => s.type === 'spec'),
              change: d.steps.some((s) => s.type === 'change'),
              text: answer.text ?? '',
            });
          },
          onError: (error) => setDraft((d) => (d ? { ...d, status: 'error', error } : d)),
        },
        { signal: controller.signal },
      );
      settle();
      if (outcome === 'cut') setDraft((d) => (d ? { ...d, status: 'cut' } : d));
      setAnnounce(outcome === 'done' ? 'The planner answered.' : 'The answer did not finish.');
      if (outcome === 'done') onAnswered?.();
    } catch (err) {
      if (isAbort(err)) return;
      // Refused before the answer began: nothing was sent.
      if (localKey) {
        setItems((list) => list?.filter((x) => x.key !== localKey));
        setDraft(null);
      }
      setAnnounce('');
      onRefused?.(err);
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
      sendingRef.current = false;
      setSending(false);
      setBusy(null);
      setRetrying(false);
      // What the Retry can do now: a turn ended, or was refused.
      loadRetry();
    }
  };

  /** The Retry: the planner asked again for its answer to the customer's last message. */
  const retryLast = () => {
    const state = retryState;
    if (!state?.allowed || sendingRef.current) return;
    run({
      retry: true,
      post: (on, opts) => retryLastMessage(projectId, state.message_id, on, opts),
      onRefused: (err) => setRetryError(err),
    });
  };

  const send = (value) => {
    const message = value.trim();
    // Its images, uploaded as they were chosen: a message waits for none.
    const images = pictures.ready;
    if ((!message && !images.length) || pictures.uploading || sendingRef.current || message.length > MESSAGE_MAX) return;
    setSendError(null);
    setText('');
    const attached = pictures.attachments;
    pictures.clear();
    const ids = images.map((im) => im.id);
    const shown = images.map(({ id, name, width, height, content_type: type }) => ({ id, name, width, height, content_type: type }));
    run({
      local: { text: message, data: shown.length ? { images: shown } : null },
      post: (on, opts) => sendMessage(projectId, message, on, opts, ids),
      onRefused: (err) => {
        setText(message);
        // Images RAK no longer has waiting are not offered again.
        if (err?.code !== 'images_gone') pictures.restore(attached);
        setSendError(err);
      },
    });
  };

  const answer = (card, answers) => {
    setCardError(card.id, null);
    run({
      local: { kind: 'answers', data: { message_id: card.id, answers } },
      post: (on, opts) => sendAnswers(projectId, card.id, answers, on, opts),
      busyAs: { kind: 'answers', id: card.id },
      onRefused: (err) => setCardError(card.id, err),
    });
  };

  const choose = (card, index) => {
    setCardError(card.id, null);
    const palette = card.data?.palettes?.[index] ?? null;
    run({
      local: { kind: 'choice', data: { message_id: card.id, index, palette } },
      post: (on, opts) => choosePalette(projectId, card.id, index, on, opts),
      busyAs: { kind: 'choice', id: card.id, index },
      onRefused: (err) => setCardError(card.id, err),
    });
  };

  /** Attaches an app to adapt: RAK reads it, then the planner answers, as a message's answer streams. */
  // A private repository's token goes to the api alone: the message shown
  // while it is read is the repository's, and the token is back in the
  // panel (in memory, never stored) only where the read was refused. An
  // uploaded .zip is the same: back in the panel only where it was refused.
  const attach = ({ url, note, token, file }) => {
    if (sendingRef.current) return;
    setAttaching(null);
    if (file) {
      run({
        local: {
          kind: 'reference',
          data: { source: 'upload', repo: uploadNameOf(file.name), file_name: file.name, note },
          pendingLabel: 'Reading the code…',
        },
        post: (on, opts) => attachUpload(projectId, { file, note }, on, opts),
        onRefused: (err) => setAttaching({ initial: { file, note }, error: err }),
      });
      return;
    }
    run({
      local: { kind: 'reference', data: { repo: repoOfURL(url), url, note }, pendingLabel: 'Reading the app…' },
      post: (on, opts) => attachReference(projectId, { url, note, token }, on, opts),
      onRefused: (err) => setAttaching({ initial: { url, note, token }, error: err }),
    });
  };

  // A live app's new look: its design is chosen in the redesign, then the
  // planner is asked for the change that builds it, which the customer
  // reads and accepts as any change.
  const redesignWith = async (item) => {
    setBuilding(item.id);
    setCardError(`design-${item.id}`, null);
    try {
      const picked = await pickRedesignDesign(projectId, item.id);
      setViewing(null);
      onRedesign?.(picked);
    } catch (err) {
      setCardError(`design-${item.id}`, err);
      return;
    } finally {
      setBuilding(null);
    }
    const message = `Build my app's new look with the ${item.data?.name ?? 'chosen'} design.`;
    run({
      local: { text: message },
      post: (on, opts) => sendMessage(projectId, message, on, opts),
      onRefused: (err) => setSendError(err),
    });
  };

  const buildWith = async (item) => {
    if (building || sendingRef.current) return;
    if (redesigning) {
      redesignWith(item);
      return;
    }
    if (!spec) return;
    setBuilding(item.id);
    setCardError(`design-${item.id}`, null);
    try {
      const build = await buildWithDesign(projectId, spec.id, item.id);
      setViewing(null);
      setAnnounce(`Building with ${item.data?.name ?? 'this design'}.`);
      onBuildStarted?.(build, { design: item });
      // Built from the last answer: it is not asked again now.
      loadRetry();
    } catch (err) {
      setCardError(`design-${item.id}`, err);
    } finally {
      setBuilding(null);
    }
  };

  const onKeyDown = (e) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      send(text);
    }
  };

  // What the cards can do now, read from everything shown.
  const all = items ? [...items, ...(draft?.cards ?? [])] : [];
  const cards = readCards(all);
  const cardData = new Map(all.filter(isCard).map((c) => [c.id, c]));
  const specOpen = spec?.status === 'proposed';

  // A design is the plan's to build with when it came after the newest palette
  // choice, and the plan has that palette: a plan proposed since has none
  // until one of its own palettes is chosen, and the designs before it are
  // the old plan's.
  //
  // A live app's redesign is the same, in its own cards: those made since it
  // started, once a palette is chosen in it (docs/plans/design-flow.md,
  // Redesign).
  const redesigning = !specOpen && redesign != null;
  const sinceRedesign = (item) => !item?.at || !redesign?.created_at || Date.parse(item.at) >= Date.parse(redesign.created_at);
  const lastChoice = all.findLast((x) => x.role === 'user' && x.kind === 'choice') ?? null;
  const redesignChosen = redesigning && lastChoice != null && sinceRedesign(lastChoice);
  const designState = (item) => {
    if (redesigning) {
      if (redesign.design?.message_id === item.id) return 'chosen';
      if (!sinceRedesign(item) || !cards.afterChoice(item) || !redesignChosen) return 'earlier';
      return 'current';
    }
    if (spec?.design?.message_id === item.id) return 'chosen';
    if (!cards.afterChoice(item)) return 'earlier';
    if (specOpen && !spec.palette) return 'earlier';
    return 'current';
  };
  const canBuild = (item) => (specOpen || redesigning) && designState(item) === 'current';
  const canChooseIn = (item) => specOpen || (redesigning && sinceRedesign(item));

  // The plan card beside the chat points to the cards: it is told which there are.
  const hasPalettes = cards.latestPalettes != null;
  const hasDesigns = all.some((item) => isCard(item) && item.kind === 'design' && designState(item) === 'current');
  const hasQuestions = cards.liveQuestions != null;
  useEffect(() => {
    onCards?.({ palettes: hasPalettes, designs: hasDesigns, questions: hasQuestions });
  }, [hasPalettes, hasDesigns, hasQuestions, onCards]);

  const renderCard = (item) => {
    if (item.kind === 'questions') {
      return (
        <CardSlot key={item.key} kind="questions">
          <QuestionsCard
            item={item}
            answers={cards.answers.get(item.id)}
            live={cards.liveQuestions === item.id}
            disabled={sending}
            busy={busy?.kind === 'answers' && busy.id === item.id}
            error={cardErrors[item.id]}
            onSend={(answers) => answer(item, answers)}
          />
        </CardSlot>
      );
    }
    if (item.kind === 'palettes') {
      return (
        <CardSlot key={item.key} kind="palettes">
          <PalettesCard
            item={item}
            latest={cards.latestPalettes === item.id}
            choice={cards.choice}
            chosenEarlier={cards.chosenEarlier}
            canChoose={cards.latestPalettes === item.id && canChooseIn(item) && !sending && !building}
            busyIndex={busy?.kind === 'choice' && busy.id === item.id ? busy.index : null}
            error={cardErrors[item.id]}
            onChoose={(index) => choose(item, index)}
          />
        </CardSlot>
      );
    }
    return null;
  };

  const renderDesigns = (group) => (
    <CardSlot key={group.key} kind="designs" label="The planner's designs">
      <DesignRow>
        {group.designs.map((item) => (
          <DesignCard
            key={item.key}
            projectId={projectId}
            item={item}
            state={designState(item)}
            canBuild={canBuild(item)}
            busy={building === item.id}
            disabled={sending || (building != null && building !== item.id)}
            error={cardErrors[`design-${item.id}`]}
            onBuild={() => buildWith(item)}
            onView={() => setViewing({ item, designs: group.designs })}
          />
        ))}
      </DesignRow>
      {group.designs.some(canBuild) ? (
        <p className="muted small drow-hint">
          {redesigning
            ? 'The planner then writes the change that gives your app this look, for you to read and accept.'
            : 'Building with a design starts your app. You can keep chatting while it’s built.'}
        </p>
      ) : null}
      {plan?.designs === 1 && group.designs.length === 1 ? (
        <p className="locked-note drow-locked">
          {plan.name} shows one design. <Link to="/pricing">Go Pro for three.</Link>
        </p>
      ) : null}
      {plan?.gallery && group.designs.some(canBuild) ? (
        <p className="locked-note drow-gallery">
          <GalleryNotice plan={plan} />
        </p>
      ) : null}
    </CardSlot>
  );

  // The Retry is the last exchange's alone: under the planner's answer to the
  // customer's last message, under the answer that ended without being kept,
  // or under the message where no answer came. None while an answer streams.
  const lastUser = items ? [...items].reverse().find((x) => x.role === 'user') ?? null : null;
  const retryOn =
    retryState && lastUser && !lastUser.pending && lastUser.id === retryState.message_id && (!sending || retrying)
      ? retryState
      : null;
  const retryAnswerShown = Boolean(retryOn?.reply_id) && Boolean(items?.some((x) => x.id === retryOn.reply_id));
  let retryPlace = null;
  if (retryOn && !(draft?.status === 'streaming')) {
    if (retryAnswerShown) retryPlace = 'reply';
    else if (draft) retryPlace = 'draft';
    else retryPlace = 'message';
  }
  const retryLine = (align) => (
    <RetryLine state={retryOn} busy={retrying} error={retryError} onRetry={retryLast} align={align} />
  );

  const renderItem = (item) => {
    if (item.designs) return renderDesigns(item);
    if (isNotice(item)) return <Notice key={item.key} item={item} projectId={projectId} />;
    if (isCard(item)) return renderCard(item);
    if (item.role === 'user') {
      const footer = retryPlace === 'message' && item.id === retryOn.message_id ? retryLine('end') : null;
      return <UserItem key={item.key} item={item} cards={cardData} projectId={projectId} footer={footer} />;
    }
    if (item.role === 'tool') return <Step key={item.key} step={{ type: 'tool', summary: item.text }} />;
    if (item.role === 'system') {
      return (
        <p key={item.key} className="msg-system">
          {item.text}
        </p>
      );
    }
    const footer = retryPlace === 'reply' && item.id === retryOn.reply_id ? retryLine('start') : null;
    return <AssistantMessage key={item.key} item={item} onReview={onReview} footer={footer} />;
  };

  const tooLong = text.length > MESSAGE_MAX;
  const nearLimit = text.length > MESSAGE_MAX - 2000;
  const empty = items && items.length === 0 && !draft;
  const viewingItem = viewing ? (cardData.get(viewing.item.id) ?? viewing.item) : null;
  const viewingDesigns = viewing ? viewing.designs.map((d) => cardData.get(d.id) ?? d) : [];

  return (
    <section className="chat card" aria-labelledby={`${inputId}-title`}>
      <h2 id={`${inputId}-title`} className="visually-hidden">
        Conversation with the planner
      </h2>
      <div className="chat-log" ref={logRef} onScroll={onScroll} role="log" aria-live="off">
        {loadError ? (
          <ErrorNote error={loadError} title="The conversation didn't load." onRetry={reload} />
        ) : items === null ? (
          <ChatSkeleton />
        ) : empty ? (
          <div className="chat-intro">
            <span className="msg-avatar" aria-hidden="true">
              R
            </span>
            <div>
              <h2>What should your app do?</h2>
              <p className="muted">
                Tell the planner about your business and what you want people to be able to do. It will ask what it needs to know,
                write a plan, and show you palettes and designs to pick from. Nothing is built until you pick a design.
              </p>
              <div className="suggestions" role="group" aria-label="Start from an app you have in mind">
                {SUGGESTIONS.map((s) => (
                  <button
                    key={s}
                    type="button"
                    className="suggestion"
                    onClick={() => {
                      setText(s);
                      inputRef.current?.focus();
                    }}
                  >
                    {s}
                  </button>
                ))}
              </div>
              <p className="suggestions-attach">
                Like how another app works?{' '}
                <button type="button" className="link-btn" onClick={() => setAttaching({ initial: null, error: null })}>
                  Attach its GitHub repository
                </button>
                , and the planner adapts its features to your business.
              </p>
              <div className="suggestions-have">
                <p className="suggestions-have-head" id={`${inputId}-have`}>
                  Not sure what to build? Say what you have, and the planner suggests apps that would help.
                </p>
                <div className="suggestions is-have" role="group" aria-labelledby={`${inputId}-have`}>
                  {HAVE_SUGGESTIONS.map((s) => (
                    <button
                      key={s}
                      type="button"
                      className="suggestion"
                      onClick={() => {
                        setText(s);
                        inputRef.current?.focus();
                      }}
                    >
                      {s}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          </div>
        ) : (
          <>
            {groupDesigns(items).map(renderItem)}
            {draft ? (
              <>
                <AssistantMessage item={draft} onReview={onReview} streaming={draft.status === 'streaming'} />
                {groupDesigns(draft.cards).map(renderItem)}
                {draft.status === 'error' ? (
                  <ErrorNote error={draft.error} title="The planner couldn't finish its answer." />
                ) : null}
                {draft.status === 'cut' ? (
                  <ErrorNote
                    error="The connection closed before the planner finished. Its answer may still be saved."
                    onRetry={reload}
                    retryLabel="Reload the conversation"
                  />
                ) : null}
                {retryPlace === 'draft' ? retryLine('start') : null}
              </>
            ) : null}
          </>
        )}
      </div>

      <p className="visually-hidden" role="status">
        {announce}
      </p>

      <DesignViewer
        projectId={projectId}
        item={viewingItem}
        designs={viewingDesigns}
        onMove={(next) => setViewing((v) => (v ? { ...v, item: next } : v))}
        open={Boolean(viewingItem)}
        onClose={() => setViewing(null)}
        canBuild={viewingItem ? canBuild(viewingItem) && !sending : false}
        busy={viewingItem ? building === viewingItem.id : false}
        error={viewingItem ? cardErrors[`design-${viewingItem.id}`] : null}
        onBuild={() => viewingItem && buildWith(viewingItem)}
        note={plan?.gallery ? <GalleryNotice plan={plan} /> : null}
      />

      {attaching ? (
        <AttachApp
          key={attaching.initial?.url ?? attaching.initial?.file?.name ?? 'new'}
          initial={attaching.initial}
          error={attaching.error}
          disabled={sending || !items}
          onAttach={attach}
          onCancel={() => {
            setAttaching(null);
            inputRef.current?.focus();
          }}
        />
      ) : null}

      <form
        className="composer"
        onSubmit={(e) => {
          e.preventDefault();
          send(text);
        }}
      >
        {sendError ? <ErrorNote error={sendError} compact /> : null}
        <ComposerImages attachments={pictures.attachments} notice={pictures.notice} onRemove={pictures.remove} />
        <div className="composer-box">
          <button
            type="button"
            className="composer-attach"
            aria-label="Attach an app to adapt"
            aria-expanded={Boolean(attaching)}
            title="Attach an app to adapt"
            disabled={!items || sending}
            onClick={() => setAttaching((open) => (open ? null : { initial: null, error: null }))}
          >
            <Icon name="paperclip" size={18} />
          </button>
          <ImagePicker onFiles={pictures.add} disabled={!items || sending || pictures.full} />
          <label htmlFor={inputId} className="visually-hidden">
            Message the planner
          </label>
          <textarea
            id={inputId}
            ref={inputRef}
            className="composer-input"
            rows={1}
            placeholder={sending ? 'The planner is answering…' : 'Tell the planner what you need…'}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={onKeyDown}
            onPaste={(e) => {
              // A screenshot pasted is attached, as one chosen is.
              const files = e.clipboardData?.files;
              if (files?.length && Array.from(files).some((f) => String(f.type).startsWith('image/'))) {
                e.preventDefault();
                pictures.add(files);
              }
            }}
            aria-describedby={hintId}
            aria-invalid={tooLong || undefined}
            disabled={!items}
          />
          <Button
            type="submit"
            variant="primary"
            className="composer-send"
            icon="arrowUp"
            busy={sending}
            disabled={(!text.trim() && !pictures.ready.length) || pictures.uploading || tooLong || !items}
            aria-label={pictures.uploading ? 'Send, once your images are uploaded' : 'Send'}
          />
        </div>
        <p id={hintId} className={`composer-hint${tooLong ? ' is-error' : ''}`}>
          {tooLong
            ? `Too long to send: ${count(text.length)} of ${count(MESSAGE_MAX)} characters. Cut it down, or send it in two parts.`
            : nearLimit
              ? `${count(text.length)} of ${count(MESSAGE_MAX)} characters`
              : 'Enter sends · Shift+Enter for a new line'}
        </p>
      </form>
    </section>
  );
}
