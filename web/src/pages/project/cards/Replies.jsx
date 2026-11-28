import Icon from '../../../components/Icon.jsx';
import { githubLink, repoOfURL, uploadNameOf } from './AttachApp.jsx';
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

/**
 * The customer's message attaching an app to adapt
 * (docs/plans/adapt-existing-app.md): the repository, linked, their note,
 * and the commit and licence RAK read it at; or, for a .zip they uploaded,
 * the app's name and the file it came in, with no link.
 */
export function ReferenceReply({ item }) {
  const d = item.data ?? {};
  const upload = d.source === 'upload';
  const repo = d.repo || (upload ? uploadNameOf(d.file_name) : repoOfURL(d.url)) || 'an app';
  const link = upload ? '' : githubLink(d.url);
  const commit = typeof d.commit === 'string' ? d.commit.slice(0, 7) : '';
  return (
    <div className="msg-bubble reply-reference">
      <span className="reply-reference-head">
        <Icon name="paperclip" size={14} />
        Adapt this app
      </span>
      {link ? (
        <a className="reply-reference-repo" href={link} target="_blank" rel="noopener noreferrer">
          {repo}
        </a>
      ) : (
        <span className="reply-reference-repo">{repo}</span>
      )}
      {d.note ? <span className="reply-reference-note">{d.note}</span> : null}
      {upload ? (
        <span className="reply-reference-meta">Uploaded as {d.file_name || 'a .zip'}</span>
      ) : commit ? (
        <span className="reply-reference-meta">
          Read at {commit}
          {d.private ? ' · private' : ''}
          {d.license ? ` · ${d.license}` : ''}
        </span>
      ) : null}
    </div>
  );
}

/** A reply's text without the Markdown RAK writes it in ("**Who?** Both"). */
function plain(text) {
  return String(text ?? '')
    .replace(/\*\*(.+?)\*\*/g, '$1')
    .trim();
}
