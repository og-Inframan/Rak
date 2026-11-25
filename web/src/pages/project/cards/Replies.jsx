import { PaletteStrip } from './palette.jsx';

/**
 * The customer's answers to a questions card, as their message: each
 * question with what was picked. The card it answers gives the questions'
 * words; without it (out of the transcript's reach) the reply's own text,
 * which RAK wrote, says it.
 */
export function AnswersReply({ item, card }) {
  const answers = Array.isArray(item.data?.answers) ? item.data.answers : [];
  const questions = new Map((card?.questions ?? []).map((q) => [q.id, q]));
  if (!answers.length || !questions.size) {
    return <div className="msg-bubble">{plain(item.text) || 'Answered the questions'}</div>;
  }
  return (
    <div className="msg-bubble reply-answers">
      <dl>
        {answers.map((a) => {
          const q = questions.get(a.question_id);
          const words = [...(a.choices ?? [])];
          if (a.other) words.push(a.other);
          return (
            <div key={a.question_id} className="reply-answer">
              <dt>{q?.text ?? a.question_id}</dt>
              <dd>{words.length ? words.join(', ') : 'No preference'}</dd>
            </div>
          );
        })}
      </dl>
    </div>
  );
}

/** The customer's choice of a palette, as their message. */
export function ChoiceReply({ item }) {
  const palette = item.data?.palette;
  const name = palette?.name;
  return (
    <div className="msg-bubble reply-choice">
      <span>{name ? `I'll take ${name}.` : 'I chose a palette.'}</span>
      {palette?.colors ? <PaletteStrip colors={palette.colors} small label={`${name ?? 'The palette'}'s colours`} /> : null}
    </div>
  );
}

/** A reply's text without the Markdown RAK writes it in ("**Who?** Both"). */
function plain(text) {
  return String(text ?? '')
    .replace(/\*\*(.+?)\*\*/g, '$1')
    .trim();
}
