import { describe, expect, it } from 'vitest';
import { answersOf, fromSaved, mergeNotices, newestID, orderTurns, readCards } from './transcript.js';
import { choiceReply, designCard, message, palettesCard, questionsCard } from '../../test/helpers.jsx';

const items = (messages) => messages.map((m) => fromSaved(m, 'assistant'));
const ids = (list) => list.map((x) => x.id);

describe('a planner turn, in order', () => {
  it("puts the planner's words first and its cards under them, as saved before them", () => {
    const saved = items([
      message(1, { role: 'user', text: 'I run a bakery' }),
      message(2, { role: 'tool', text: 'Asked you a few questions' }),
      questionsCard(3),
      message(4, { text: 'A few questions before the plan.' }),
      message(5, { role: 'user', text: 'Both, really' }),
      message(6, { role: 'tool', text: 'Wrote the plan' }),
      palettesCard(7),
      message(8, { text: 'Here is the plan, and three palettes.' }),
      message(9, { role: 'system', text: 'Build started.' }),
    ]);
    expect(ids(orderTurns(saved))).toEqual([1, 2, 4, 3, 5, 6, 8, 7, 9]);
  });

  it('keeps the order of several cards, and of a turn with no words', () => {
    const saved = items([
      choiceReply(1, 0, 0),
      designCard(2, 'Search first'),
      designCard(3, 'Map first'),
      designCard(4, 'Shops first'),
      message(5, { text: 'Three designs in Harbour.' }),
      message(6, { role: 'user', text: 'Hmm' }),
      designCard(7, 'Late'),
    ]);
    expect(ids(orderTurns(saved))).toEqual([1, 5, 2, 3, 4, 6, 7]);
  });
});

describe('what the cards can do', () => {
  it('only the newest questions card with nothing said after it is live', () => {
    const list = items([questionsCard(1), message(2, { role: 'user', text: 'In my own words' }), questionsCard(3)]);
    expect(readCards(list).liveQuestions).toBe(3);
    const answered = items([questionsCard(1), message(2, { role: 'user', kind: 'answers', data: { message_id: 1, answers: [] } })]);
    expect(readCards(answered).liveQuestions).toBe(null);
    expect(readCards(answered).answers.get(1)).toEqual({ message_id: 1, answers: [] });
  });

  it('knows the newest palette choice, the ones before it, and which designs come after it', () => {
    const list = orderTurns(
      items([
        palettesCard(1),
        choiceReply(2, 1, 0),
        designCard(3, 'Old'),
        palettesCard(4),
        choiceReply(5, 4, 2),
        designCard(6, 'New'),
      ]),
    );
    const cards = readCards(list);
    expect(cards.latestPalettes).toBe(4);
    expect(cards.choice).toMatchObject({ messageId: 4, index: 2 });
    expect([...cards.chosenEarlier]).toEqual(['1:0']);
    expect(cards.afterChoice(list.find((x) => x.id === 3))).toBe(false);
    expect(cards.afterChoice(list.find((x) => x.id === 6))).toBe(true);
  });

  it('sends every question, a skipped one with nothing in it', () => {
    const card = questionsCard(1).data;
    expect(answersOf(card, { who: { choices: [], otherOn: true, other: '  Tourists  ' } })).toEqual([
      { question_id: 'who', choices: [], other: 'Tourists' },
      { question_id: 'what', choices: [], other: '' },
    ]);
  });
});

describe("RAK's notices in the transcript", () => {
  const notice = (id) => message(id, { kind: 'notice', text: `Notice ${id}`, data: { event: 'live' } });

  it('are no planner words: a card before a notice still goes under the words', () => {
    const saved = items([
      message(1, { role: 'user', text: 'Make it blue' }),
      questionsCard(2),
      notice(3),
      message(4, { text: 'A question first.' }),
    ]);
    expect(ids(orderTurns(saved))).toEqual([1, 3, 4, 2]);
    // A turn of a notice alone keeps it.
    expect(ids(orderTurns(items([message(1, { role: 'user', text: 'Hi' }), notice(2)])))).toEqual([1, 2]);
  });

  it('go where a reload would put them, once each', () => {
    const shown = orderTurns(
      items([message(10, { role: 'user', text: 'Go on' }), questionsCard(11), questionsCard(13), message(14, { text: 'Two questions.' })]),
    );
    expect(ids(shown)).toEqual([10, 14, 11, 13]);
    // Kept as the planner answered, and after it.
    const merged = mergeNotices(shown, [notice(15), notice(12), notice(12), message(16, { text: 'not a notice' })]);
    expect(ids(merged)).toEqual([10, 12, 14, 11, 13, 15]);
    const reloaded = orderTurns(items([10, 11, 12, 13, 14, 15].map((id) => [...shown, ...merged].find((x) => x.id === id))));
    expect(ids(reloaded)).toEqual(ids(merged));
    // Shown already: the same list.
    expect(mergeNotices(merged, [notice(12), notice(15)])).toBe(merged);
    // Before the customer's message being sent, which is kept after it.
    const sending = [...merged, { key: 'local-1', role: 'user', kind: 'text', text: 'And red?', pending: true }];
    expect(mergeNotices(sending, [notice(16)]).map((x) => x.id ?? 'sending')).toEqual([10, 12, 14, 11, 13, 15, 16, 'sending']);
    expect(mergeNotices(null, [notice(1)])).toBe(null);
  });

  it('are read after the newest message the page has', () => {
    expect(newestID([message(3), message(9), message(4)])).toBe(9);
    expect(newestID([])).toBe(0);
  });
});
