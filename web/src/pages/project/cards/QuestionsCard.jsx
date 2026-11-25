import { useId, useState } from 'react';
import Icon from '../../../components/Icon.jsx';
import { Button, ErrorNote } from '../../../components/ui.jsx';
import { answersOf, isAnswered } from '../transcript.js';

export const OTHER_LABEL = 'Something else';
export const OTHER_MAX = 300;

/**
 * A chip that is a radio button or a checkbox: the browser's own semantics and
 * keys. Its label is its name; a hint describes it.
 */
function Chip({ type, name, checked, onChange, label, hint, disabled }) {
  const hintId = useId();
  return (
    <label className={`chip${checked ? ' is-on' : ''}${disabled ? ' is-off' : ''}`}>
      <input
        type={type}
        name={name}
        className="chip-input"
        checked={checked}
        onChange={onChange}
        disabled={disabled}
        aria-describedby={hint ? hintId : undefined}
      />
      <span className="chip-mark" aria-hidden="true">
        {checked ? <Icon name="check" size={13} /> : null}
      </span>
      <span className="chip-words">
        <span className="chip-label">{label}</span>
        {hint ? (
          <span id={hintId} className="chip-hint" aria-hidden="true">
            {hint}
          </span>
        ) : null}
      </span>
    </label>
  );
}

function Question({ question, pick, onPick, disabled, name }) {
  const multiple = Boolean(question.multiple);
  const type = multiple ? 'checkbox' : 'radio';
  const choices = pick?.choices ?? [];
  const otherOn = Boolean(pick?.otherOn);
  const otherId = useId();

  const choose = (label) => {
    if (multiple) {
      const next = choices.includes(label) ? choices.filter((c) => c !== label) : [...choices, label];
      onPick({ ...pick, choices: next });
    } else onPick({ ...pick, choices: [label], otherOn: false });
  };
  const toggleOther = () => {
    if (multiple) onPick({ ...pick, otherOn: !otherOn });
    else onPick({ ...pick, choices: [], otherOn: true });
  };

  return (
    <fieldset className="q">
      <legend className="q-legend">
        <span className="q-text">{question.text}</span>{' '}
        <span className="q-how">{multiple ? 'Pick any' : 'Pick one'}</span>
      </legend>
      <div className="chips">
        {(question.options ?? []).map((option) => (
          <Chip
            key={option.label}
            type={type}
            name={name}
            label={option.label}
            hint={option.hint}
            checked={choices.includes(option.label)}
            onChange={() => choose(option.label)}
            disabled={disabled}
          />
        ))}
        {question.other ? (
          <Chip type={type} name={name} label={OTHER_LABEL} checked={otherOn} onChange={toggleOther} disabled={disabled} />
        ) : null}
      </div>
      {question.other && otherOn ? (
        <div className="q-other">
          <label htmlFor={otherId} className="visually-hidden">
            {`${OTHER_LABEL}: ${question.text}`}
          </label>
          <input
            id={otherId}
            className="input"
            value={pick?.other ?? ''}
            onChange={(e) => onPick({ ...pick, other: e.target.value })}
            placeholder="Say it in your own words"
            maxLength={OTHER_MAX}
            disabled={disabled}
            // The field opens because it was asked for: it takes the typing.
            autoFocus
          />
        </div>
      ) : null}
    </fieldset>
  );
}

/** What was picked for a question, as quiet chips. */
function Picked({ question, answer }) {
  const words = [...(answer?.choices ?? [])];
  if (answer?.other) words.push(answer.other);
  return (
    <div className="q q-done">
      <p className="q-text">{question.text}</p>
      {words.length ? (
        <ul className="chips" aria-label={`Your answer to: ${question.text}`}>
          {words.map((w) => (
            <li key={w} className="chip is-on is-static">
              <span className="chip-mark" aria-hidden="true">
                <Icon name="check" size={13} />
              </span>
              <span className="chip-label">{w}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="q-none">No preference</p>
      )}
    </div>
  );
}

/**
 * The planner's questions, as options to tap (a QuestionsCard). Only the live
 * card, the newest with nothing said after it, can be answered: one Send
 * answers sends them all, a question left alone as "No preference". An
 * answered card shows what was picked; one the conversation went past, what
 * it asked.
 */
export default function QuestionsCard({ item, answers, live, busy, disabled, error, onSend }) {
  const card = item.data ?? {};
  const questions = Array.isArray(card.questions) ? card.questions : [];
  const [picks, setPicks] = useState({});
  const baseName = useId();
  const titleId = useId();

  if (answers) {
    const byID = new Map((answers.answers ?? []).map((a) => [a.question_id, a]));
    return (
      <div className="qcard is-answered" role="group" aria-labelledby={titleId}>
        <p id={titleId} className="qcard-head">
          <Icon name="check" size={14} />
          You answered
        </p>
        {questions.map((q) => (
          <Picked key={q.id} question={q} answer={byID.get(q.id)} />
        ))}
      </div>
    );
  }

  const sent = answersOf(card, picks);
  const any = sent.some(isAnswered);
  const skipped = sent.filter((a) => !isAnswered(a)).length;
  const frozen = !live || disabled || busy;

  return (
    <form
      className={`qcard${live ? ' is-live' : ' is-past'}`}
      aria-labelledby={titleId}
      onSubmit={(e) => {
        e.preventDefault();
        if (!frozen && any) onSend?.(sent);
      }}
    >
      <p id={titleId} className="qcard-head">
        {live ? 'A few questions' : 'Questions the conversation went past'}
      </p>
      {card.intro ? <p className="qcard-intro">{card.intro}</p> : null}
      {questions.map((q) => (
        <Question
          key={q.id}
          question={q}
          name={`${baseName}-${q.id}`}
          pick={picks[q.id]}
          onPick={(pick) => setPicks((all) => ({ ...all, [q.id]: pick }))}
          disabled={frozen}
        />
      ))}
      {live ? (
        <div className="qcard-actions">
          <Button type="submit" variant="primary" icon="arrowUp" busy={busy} disabled={!any || disabled}>
            Send answers
          </Button>
          <p className="muted small">
            {!any
              ? 'Tap an answer, or type your own below.'
              : skipped
                ? `${skipped === 1 ? 'A question' : `${skipped} questions`} you leave ${skipped === 1 ? 'is' : 'are'} sent as “No preference”.`
                : 'You can add more in the box below afterwards.'}
          </p>
        </div>
      ) : null}
      <ErrorNote error={error} compact />
    </form>
  );
}
