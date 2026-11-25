// The conversation as the page shows it: the saved messages read into items,
// a planner's turn put in its order, and what each card of the planner's can
// do now, read from the transcript itself (docs/plans/design-flow.md).

/** The planner's cards (role assistant). */
export const CARD_KINDS = new Set(['questions', 'palettes', 'design']);
/** The customer's replies to a card (role user). */
export const REPLY_KINDS = new Set(['answers', 'choice']);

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

/** The planner's words: an assistant's text message with something in it. */
function isWords(item) {
  return item?.role === 'assistant' && !CARD_KINDS.has(item.kind) && Boolean(item.text || item.steps?.length);
}

/**
 * A planner's turn is everything after one customer message, before the
 * next. Its cards are kept as the planner makes them, before its words are
 * (its answer is saved as it ends); the page shows its words first and its
 * cards under them, so a card made before the turn's last words is moved to
 * just after them. Anything else (its steps, RAK's notes) keeps its place.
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
