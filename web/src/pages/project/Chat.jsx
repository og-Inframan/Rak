import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { getMessages, sendMessage } from '../../api/rak.js';
import { isAbort } from '../../api/client.js';
import Icon from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Button, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { humanize } from '../../lib/words.js';

export const MESSAGE_MAX = 4000;

const SUGGESTIONS = [
  'I run a bakery and want customers to order cakes online for collection.',
  'I need a booking page for my hair salon, with my opening hours.',
  'I want to keep track of my shop’s stock and get told when something runs low.',
];

let seq = 0;
const nextKey = (prefix) => `${prefix}-${++seq}`;

function fromSaved(message, role) {
  const key = message.id != null ? `m-${message.id}` : nextKey('saved');
  return { key, id: message.id, role: message.role || role, text: message.text ?? '', at: message.created_at };
}

/** A tool step's line: its summary, or its name in words. */
export function toolLine(step) {
  if (step.summary) return step.summary;
  const name = String(step.tool || '').replace(/^rak_/, '');
  return humanize(name) || 'Worked on it';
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
        <span>Proposed a change to your app</span>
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

function AssistantMessage({ item, onReview, streaming = false }) {
  const steps = item.steps ?? [];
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
      </div>
    </article>
  );
}

function Item({ item, onReview }) {
  if (item.role === 'user') {
    return (
      <article className={`msg msg-user${item.pending ? ' is-pending' : ''}`} aria-label="You">
        <div className="msg-bubble">{item.text}</div>
        {item.pending ? <span className="msg-status">Sending…</span> : null}
      </article>
    );
  }
  if (item.role === 'tool') {
    return <Step step={{ type: 'tool', summary: item.text }} />;
  }
  if (item.role === 'system') {
    return <p className="msg-system">{item.text}</p>;
  }
  return <AssistantMessage item={item} onReview={onReview} />;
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
 * written: the planner's steps as quiet lines, then its words. A spec or a
 * change it proposes is handed up as it arrives, so the project's state beside
 * the chat shows it before the answer ends.
 */
export default function Chat({ projectId, onSpec, onChange, onAnswered, onReview }) {
  const [items, setItems] = useState(null);
  const [loadError, setLoadError] = useState(null);
  const [draft, setDraftState] = useState(null);
  const draftRef = useRef(null);
  const [text, setText] = useState('');
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState(null);
  const [announce, setAnnounce] = useState('');
  const abortRef = useRef(null);
  const logRef = useRef(null);
  const stick = useRef(true);
  const inputRef = useRef(null);
  const inputId = useId();
  const hintId = useId();

  const setDraft = useCallback((update) => {
    draftRef.current = typeof update === 'function' ? update(draftRef.current) : update;
    setDraftState(draftRef.current);
  }, []);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const messages = await getMessages(projectId);
      setItems(messages.map((m) => fromSaved(m, 'assistant')));
      setDraft(null);
      stick.current = true;
    } catch (err) {
      setLoadError(err);
    }
  }, [projectId, setDraft]);

  useEffect(() => {
    setItems(null);
    load();
  }, [load]);

  useEffect(() => () => abortRef.current?.abort(), []);

  useLayoutEffect(() => {
    const el = logRef.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [items, draft]);

  // The box grows with what is typed, up to a limit, then scrolls.
  useLayoutEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 200)}px`;
  }, [text]);

  const onScroll = () => {
    const el = logRef.current;
    if (!el) return;
    stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  };

  const send = async (value) => {
    const message = value.trim();
    if (!message || sending || message.length > MESSAGE_MAX) return;
    setSendError(null);
    setText('');
    setSending(true);
    stick.current = true;
    const localKey = nextKey('local');
    setItems((list) => [...(list ?? []), { key: localKey, role: 'user', text: message, pending: true }]);
    setDraft({ steps: [], text: '', status: 'streaming', error: null });
    setAnnounce('The planner is answering.');

    const controller = new AbortController();
    abortRef.current = controller;
    const settle = () => setItems((list) => list?.map((x) => (x.key === localKey ? { ...x, pending: false } : x)));
    const addStep = (step) => setDraft((d) => (d ? { ...d, steps: [...d.steps, { key: nextKey('step'), ...step }] } : d));

    try {
      const { outcome } = await sendMessage(
        projectId,
        message,
        {
          onMessage: (saved) => setItems((list) => list?.map((x) => (x.key === localKey ? fromSaved(saved, 'user') : x))),
          onText: (delta) => setDraft((d) => (d ? { ...d, text: d.text + delta } : d)),
          onTool: (step) => addStep({ type: 'tool', ...step }),
          onSpec: (spec) => {
            addStep({ type: 'spec', spec });
            onSpec?.(spec);
          },
          onChange: (change) => {
            addStep({ type: 'change', change });
            onChange?.(change);
          },
          onDone: (saved) => {
            const d = draftRef.current ?? { steps: [], text: '' };
            const answer = saved
              ? { ...fromSaved(saved, 'assistant'), steps: d.steps, text: saved.text || d.text }
              : { key: nextKey('answer'), role: 'assistant', steps: d.steps, text: d.text };
            setDraft(null);
            setItems((list) => [...(list ?? []), answer]);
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
      // Refused before the answer began: the message was not sent.
      setItems((list) => list?.filter((x) => x.key !== localKey));
      setDraft(null);
      setText(message);
      setSendError(err);
      setAnnounce('');
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
      setSending(false);
    }
  };

  const onKeyDown = (e) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      send(text);
    }
  };

  const tooLong = text.length > MESSAGE_MAX;
  const nearLimit = text.length > MESSAGE_MAX - 400;
  const empty = items && items.length === 0 && !draft;

  return (
    <section className="chat card" aria-label="Conversation with the planner">
      <div className="chat-log" ref={logRef} onScroll={onScroll} role="log" aria-live="off">
        {loadError ? (
          <ErrorNote error={loadError} title="The conversation didn't load." onRetry={load} />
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
                then write a plan for you to approve. Nothing is built until you press Build it.
              </p>
              <div className="suggestions">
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
            </div>
          </div>
        ) : (
          <>
            {items.map((item) => (
              <Item key={item.key} item={item} onReview={onReview} />
            ))}
            {draft ? (
              <>
                <AssistantMessage item={draft} onReview={onReview} streaming={draft.status === 'streaming'} />
                {draft.status === 'error' ? (
                  <ErrorNote error={draft.error.message} title="The planner couldn't finish its answer." />
                ) : null}
                {draft.status === 'cut' ? (
                  <ErrorNote
                    error="The connection closed before the planner finished. Its answer may still be saved."
                    onRetry={load}
                    retryLabel="Reload the conversation"
                  />
                ) : null}
              </>
            ) : null}
          </>
        )}
      </div>

      <p className="visually-hidden" role="status">
        {announce}
      </p>

      <form
        className="composer"
        onSubmit={(e) => {
          e.preventDefault();
          send(text);
        }}
      >
        {sendError ? <ErrorNote error={sendError} compact /> : null}
        <div className="composer-box">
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
            disabled={!text.trim() || tooLong || !items}
            aria-label="Send"
          />
        </div>
        <p id={hintId} className={`composer-hint${tooLong ? ' is-error' : ''}`}>
          {nearLimit ? `${text.length} of ${MESSAGE_MAX} characters` : 'Enter sends · Shift+Enter for a new line'}
        </p>
      </form>
    </section>
  );
}
