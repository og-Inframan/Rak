// The conversation as the page shows it: the saved messages read into items,
// a planner's turn put in its order, and what each card of the planner's can
// do now, read from the transcript itself (docs/plans/design-flow.md).

/** The planner's cards (role assistant). */
export const CARD_KINDS = new Set(['questions', 'palettes', 'design']);
/** The customer's replies to a card (role user). */
export const REPLY_KINDS = new Set(['answers', 'choice']);
/**
 * RAK's own word to the customer as their build moves on (role assistant):
 * not the planner's, and not a card. A notice keeps its place in time.
 */
export const NOTICE_KIND = 'notice';

let seq = 0;
export const nextKey = (prefix) => `${prefix}-${++seq}`;

/** A saved message as an item of the transcript. */
export function fromSaved(message, role) {
  const key = message.id != null ? `m-${message.id}` : nextKey('saved');
  return {
    key,
    id: message.id,
    role: message.role || role,
    kind: message.kind || 'text',
    text: message.text ?? '',
    data: message.data ?? null,
    at: message.created_at,
  };
}

export function isCard(item) {
  return item?.role === 'assistant' && CARD_KINDS.has(item.kind);
}

export function isNotice(item) {
  return item?.kind === NOTICE_KIND;
}

/** The planner's words: an assistant's text message with something in it. */
function isWords(item) {
  return item?.role === 'assistant' && !CARD_KINDS.has(item.kind) && !isNotice(item) && Boolean(item.text || item.steps?.length);
}

/**
 * A planner's turn is everything after one customer message, before the
 * next. Its cards are kept as the planner makes them, before its words are
 * (its answer is saved as it ends); the page shows its words first and its
 * cards under them, so a card made before the turn's last words is moved to
 * just after them. Anything else (its steps, RAK's notes and notices) keeps
 * its place.
 */
export function orderTurns(items) {
  const out = [];
  let turn = [];
  const flush = () => {
    out.push(...orderTurn(turn));
    turn = [];
  };
  for (const item of items) {
    if (item.role === 'user') {
      flush();
      out.push(item);
    } else turn.push(item);
  }
  flush();
  return out;
}

function orderTurn(turn) {
  let last = -1;
  turn.forEach((item, i) => {
    if (isWords(item)) last = i;
  });
  if (last < 0) return turn;
  const moved = turn.filter((item, i) => i < last && isCard(item));
  if (!moved.length) return turn;
  const rest = turn.filter((item, i) => !(i < last && isCard(item)));
  const at = rest.indexOf(turn[last]) + 1;
  return [...rest.slice(0, at), ...moved, ...rest.slice(at)];
}

/**
 * What the transcript says of its cards, given every item in the order shown
 * (the saved ones, then the answer being written):
 *
 * - answers: a questions card's ID → the answers sent to it;
 * - liveQuestions: the questions card that can be answered now, the newest
 *   with no message of the customer's after it (null for none);
 * - latestPalettes: the newest palettes card;
 * - choice: the customer's newest palette choice ({messageId, index}), and
 *   chosenEarlier, every other palette chosen before it ("<card>:<index>");
 * - afterChoice: a card's place is after the newest choice (a design made in
 *   the palette chosen last; with no choice in the transcript, every design).
 */
export function readCards(list) {
  const answers = new Map();
  const choices = [];
  let lastUser = -1;
  let choicePlace = -1;
  let questions = -1;
  let palettes = null;
  const place = new Map();

  list.forEach((item, i) => {
    if (item.id != null) place.set(item.id, i);
    if (item.role === 'user') {
      lastUser = i;
      if (item.kind === 'answers' && item.data?.message_id != null) answers.set(item.data.message_id, item.data);
      if (item.kind === 'choice' && item.data?.message_id != null) {
        choices.push({ messageId: item.data.message_id, index: item.data.index, palette: item.data.palette ?? null });
        choicePlace = i;
      }
    }
    if (isCard(item)) {
      if (item.kind === 'questions') questions = i;
      if (item.kind === 'palettes') palettes = item.id;
    }
  });

  const choice = choices[choices.length - 1] ?? null;
  const chosenEarlier = new Set(
    choices.slice(0, -1).map((c) => `${c.messageId}:${c.index}`).filter((k) => !choice || k !== `${choice.messageId}:${choice.index}`),
  );
  const liveQuestions = questions >= 0 && questions > lastUser && !answers.has(list[questions].id) ? list[questions].id : null;

  return {
    answers,
    liveQuestions,
    latestPalettes: palettes,
    choice,
    chosenEarlier,
    afterChoice: (item) => {
      if (choicePlace < 0) return true;
      const i = item.id != null && place.has(item.id) ? place.get(item.id) : list.indexOf(item);
      return i > choicePlace;
    },
  };
}

/**
 * The answers to a questions card as the api takes them: every question,
 * a skipped one with no choices and no "other".
 * @param {object} card the QuestionsCard
 * @param {Record<string, {choices: string[], otherOn: boolean, other: string}>} picks
 */
export function answersOf(card, picks) {
  return (card?.questions ?? []).map((q) => {
    const pick = picks[q.id] ?? {};
    const other = q.other && pick.otherOn ? String(pick.other ?? '').trim() : '';
    return { question_id: q.id, choices: [...(pick.choices ?? [])], other };
  });
}

/** Whether an answer says anything: a choice, or words of its own. */
export function isAnswered(answer) {
  return Boolean(answer && ((answer.choices?.length ?? 0) > 0 || answer.other));
}

/**
 * The transcript with the notices among messages that it does not show yet,
 * each put where the page would put it on a reload: before the first item
 * kept after it (or before the customer's message being sent), else last.
 * A notice shown already is not shown twice; anything that is no notice is
 * left out (the page shows the planner's answers as they stream).
 */
export function mergeNotices(list, messages) {
  if (!list) return list;
  const shown = new Set(list.filter((x) => x.id != null).map((x) => x.id));
  const fresh = (messages ?? [])
    .filter((m) => m?.kind === NOTICE_KIND && m.id != null && !shown.has(m.id))
    .sort((a, b) => a.id - b.id);
  if (!fresh.length) return list;
  const out = [...list];
  for (const m of fresh) {
    if (shown.has(m.id)) continue;
    shown.add(m.id);
    const at = out.findIndex((x) => (x.id != null && x.id > m.id) || (x.id == null && x.pending));
    if (at < 0) out.push(fromSaved(m, 'assistant'));
    else out.splice(at, 0, fromSaved(m, 'assistant'));
  }
  return out;
}

/**
 * The transcript without the answer a retry replaced: the messages it names
 * (`replaced`, a Set of their IDs), and what the page kept of an answer
 * that was never saved (anything with no ID after the customer's last
 * message). RAK's notices keep their places.
 */
export function dropAnswer(list, replaced) {
  if (!list) return list;
  let last = -1;
  list.forEach((item, i) => {
    if (item.role === 'user') last = i;
  });
  return list.filter((item, i) => {
    if (item.id != null) return !replaced.has(item.id);
    return i <= last || isNotice(item);
  });
}

/** The newest ID among saved messages, 0 for none. */
export function newestID(messages) {
  let max = 0;
  for (const m of messages ?? []) if (typeof m?.id === 'number' && m.id > max) max = m.id;
  return max;
}
