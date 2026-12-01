import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  PALETTES,
  QUESTIONS,
  STEPS,
  USER,
  answersReply,
  build,
  choiceReply,
  designCard,
  event,
  json,
  message,
  mockFetch,
  palettesCard,
  project,
  questionsCard,
  renderApp,
  spec,
  sse,
} from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

/** The api's routes for a project, `messages` its transcript as saved. */
function routes({ messages = [], body, ...extra } = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1':
      typeof body === 'function' || body instanceof Response
        ? body
        : json(body ?? { project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS }), builds: [] }),
    'GET /api/projects/p1/messages': json({ messages }),
    ...extra,
  };
}

const log = () => screen.getByRole('log');

/** Whether `a` comes before `b` in the page. */
function before(a, b) {
  return Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
}

const card = (kind) => {
  const found = log().querySelectorAll(`[data-card-kind="${kind}"]`);
  return found[found.length - 1];
};

describe('question cards', () => {
  const asked = [
    message(1, { role: 'user', text: 'I run a bakery in town' }),
    // Saved as the planner made it, before its words: shown under them.
    questionsCard(2),
    message(3, { text: 'Lovely. A few quick ones first.' }),
  ];

  it('pick one, pick any, or say something else, and Send answers sends them all', async () => {
    const stream = sse([
      event('message', {
        message: answersReply(4, 2, [
          { question_id: 'who', choices: [], other: 'Tourists too' },
          { question_id: 'what', choices: ['Order cakes'], other: '' },
        ]),
      }),
      event('text', { delta: 'Thanks, that helps.' }),
      event('done', { message: message(5, { text: 'Thanks, that helps.' }) }),
    ]);
    const { calls } = mockFetch(routes({ messages: asked, 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');

    const form = await screen.findByRole('form', { name: 'A few questions' });
    expect(within(form).getByText('A few quick ones first.')).toBeInTheDocument();
    // Under the planner's words, though it was saved before them.
    expect(before(within(log()).getByText('Lovely. A few quick ones first.'), form)).toBe(true);

    const who = within(form).getByRole('group', { name: 'Who comes to the app? Pick one' });
    const what = within(form).getByRole('group', { name: 'What should they be able to do? Pick any' });
    const send = within(form).getByRole('button', { name: 'Send answers' });
    expect(send).toBeDisabled();
    expect(within(form).getByText('Tap an answer, or type your own below.')).toBeInTheDocument();

    // One of several is a radio; a hint describes its option.
    const both = within(who).getByRole('radio', { name: 'Both' });
    expect(within(who).getByRole('radio', { name: 'Shopkeepers' })).toHaveAccessibleDescription('They list what they sell');
    await user.click(both);
    expect(both).toBeChecked();
    expect(send).toBeEnabled();
    expect(within(form).getByText('A question you leave is sent as “No preference”.')).toBeInTheDocument();

    // Something else opens a field of its own, which takes the typing.
    expect(within(form).queryByRole('textbox')).not.toBeInTheDocument();
    await user.click(within(who).getByRole('radio', { name: 'Something else' }));
    expect(both).not.toBeChecked();
    const other = within(form).getByRole('textbox', { name: 'Something else: Who comes to the app?' });
    expect(other).toHaveFocus();
    await user.type(other, '  Tourists too ');

    // Any of several are checkboxes, on and off.
    const cakes = within(what).getByRole('checkbox', { name: 'Order cakes' });
    const menu = within(what).getByRole('checkbox', { name: 'See the menu' });
    await user.click(cakes);
    await user.click(menu);
    await user.click(menu);
    expect(cakes).toBeChecked();
    expect(menu).not.toBeChecked();
    expect(within(what).queryByRole('checkbox', { name: 'Something else' })).not.toBeInTheDocument();
    expect(within(form).getByText('You can add more in the box below afterwards.')).toBeInTheDocument();

    await user.click(send);
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/messages');
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(post.body).toEqual({
      answers: {
        message_id: 2,
        answers: [
          { question_id: 'who', choices: [], other: 'Tourists too' },
          { question_id: 'what', choices: ['Order cakes'], other: '' },
        ],
      },
    });

    // Answered: the card shows what was picked, and the reply is the customer's.
    expect(await within(log()).findByText('Thanks, that helps.')).toBeInTheDocument();
    const answered = card('questions');
    expect(within(answered).getByText('You answered')).toBeInTheDocument();
    expect(within(answered).queryByRole('radio')).not.toBeInTheDocument();
    expect(within(answered).getByRole('list', { name: 'Your answer to: Who comes to the app?' })).toHaveTextContent('Tourists too');
    expect(within(answered).getByRole('list', { name: 'Your answer to: What should they be able to do?' })).toHaveTextContent(
      'Order cakes',
    );
    const replies = within(log()).getAllByRole('article', { name: 'You' });
    const reply = replies[replies.length - 1];
    expect(within(reply).getByText('Who comes to the app?')).toBeInTheDocument();
    expect(within(reply).getByText('Tourists too')).toBeInTheDocument();
    expect(before(answered, reply)).toBe(true);
  });

  it('picks with the keyboard: arrows move along one of several, Space ticks one of any', async () => {
    mockFetch(routes({ messages: asked }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const form = await screen.findByRole('form', { name: 'A few questions' });
    const town = within(form).getByRole('radio', { name: 'People in town' });
    town.focus();
    await user.keyboard(' ');
    expect(town).toBeChecked();
    await user.keyboard('{ArrowDown}');
    expect(within(form).getByRole('radio', { name: 'Shopkeepers' })).toBeChecked();
    expect(within(form).getByRole('radio', { name: 'Shopkeepers' })).toHaveFocus();
    const cakes = within(form).getByRole('checkbox', { name: 'Order cakes' });
    cakes.focus();
    await user.keyboard(' ');
    expect(cakes).toBeChecked();
    expect(within(form).getByRole('button', { name: 'Send answers' })).toBeEnabled();
  });

  it('only the newest card with nothing said after it can be answered', async () => {
    const second = {
      questions: [
        { id: 'look', text: 'How should it feel?', multiple: false, options: [{ label: 'Calm' }, { label: 'Lively' }], other: false },
      ],
    };
    mockFetch(
      routes({
        messages: [
          ...asked,
          message(4, { role: 'user', text: 'Mostly shopkeepers, honestly.' }),
          questionsCard(5, second),
          message(6, { text: 'And one about the look.' }),
        ],
      }),
    );
    renderApp('/projects/p1');
    const live = await screen.findByRole('form', { name: 'A few questions' });
    expect(within(live).getByRole('radio', { name: 'Calm' })).toBeEnabled();
    expect(screen.getAllByRole('button', { name: 'Send answers' })).toHaveLength(1);

    const past = screen.getByRole('form', { name: 'Questions the conversation went past' });
    expect(within(past).getByRole('radio', { name: 'Both' })).toBeDisabled();
    expect(within(past).queryByRole('button', { name: 'Send answers' })).not.toBeInTheDocument();
    expect(before(past, live)).toBe(true);
  });

  it('an answered card shows what was picked, read from the reply after it', async () => {
    mockFetch(
      routes({
        messages: [
          ...asked,
          answersReply(4, 2, [
            { question_id: 'who', choices: ['Both'] },
            { question_id: 'what', choices: [] },
          ]),
          message(5, { text: 'Got it.' }),
        ],
      }),
    );
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Got it.');
    const answered = card('questions');
    expect(within(answered).getByText('You answered')).toBeInTheDocument();
    expect(within(answered).getByRole('list', { name: 'Your answer to: Who comes to the app?' })).toHaveTextContent('Both');
    expect(within(answered).getByText('No preference')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Send answers' })).not.toBeInTheDocument();

    const replies = within(log()).getAllByRole('article', { name: 'You' });
    const answers = replies[replies.length - 1];
    expect(within(answers).getByText('What should they be able to do?')).toBeInTheDocument();
    expect(within(answers).getAllByText('No preference')).toHaveLength(1);
  });

  it('a refusal of the answers is said in the card, and the picks stay', async () => {
    mockFetch(
      routes({
        messages: asked,
        'POST /api/projects/p1/messages': json(
          { error: 'Those answers are for questions that were asked before.', code: 'not_current' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const form = await screen.findByRole('form', { name: 'A few questions' });
    await user.click(within(form).getByRole('radio', { name: 'Both' }));
    await user.click(within(form).getByRole('button', { name: 'Send answers' }));
    // Refused before anything was sent: the card is the one to answer again.
    const again = await screen.findByRole('form', { name: 'A few questions' });
    expect(await within(again).findByRole('alert')).toHaveTextContent('Those answers are for questions that were asked before.');
    expect(within(again).getByRole('radio', { name: 'Both' })).toBeChecked();
    expect(within(log()).getAllByRole('article', { name: 'You' })).toHaveLength(1);
  });
});

describe('a card the planner makes while it answers', () => {
  it('is put into the turn as it comes, under the words, and kept there once the answer is saved', async () => {
    const stream = sse(
      [
        event('message', { message: message(2, { role: 'user', text: 'We sell cakes and bread.' }) }),
        event('tool', { tool: 'rak_ask_questions', summary: 'Asked you a few questions' }),
        event('text', { delta: 'Nice. Pick what fits.' }),
        event('card', { message: questionsCard(3) }),
        // The card again, as a stream sent twice might: shown once.
        event('card', { message: questionsCard(3) }),
        event('done', { message: message(4, { text: 'Nice. Pick what fits.' }) }),
      ],
      { gated: true },
    );
    mockFetch(
      routes({
        messages: [message(1, { text: 'Hello! What does your business do?' })],
        'POST /api/projects/p1/messages': () => stream.response,
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const box = await screen.findByLabelText('Message the planner');
    await within(log()).findByText('Hello! What does your business do?');
    await user.type(box, 'We sell cakes and bread.{Enter}');

    for (let i = 0; i < 3; i++) await act(async () => stream.gate());
    const words = await within(log()).findByText('Nice. Pick what fits.');
    expect(screen.queryByRole('form', { name: 'A few questions' })).not.toBeInTheDocument();

    await act(async () => stream.gate());
    const live = await screen.findByRole('form', { name: 'A few questions' });
    expect(before(words, live)).toBe(true);
    expect(before(within(log()).getByText('Asked you a few questions'), live)).toBe(true);
    // While the planner is still answering, the card waits for it.
    expect(within(live).getByRole('radio', { name: 'Both' })).toBeDisabled();

    await act(async () => stream.gate());
    expect(screen.getAllByRole('form', { name: 'A few questions' })).toHaveLength(1);
    await act(async () => stream.gate());
    // Saved: the card is the turn's, under its words, and can be answered.
    await waitFor(() =>
      expect(within(screen.getByRole('form', { name: 'A few questions' })).getByRole('radio', { name: 'Both' })).toBeEnabled(),
    );
    expect(screen.getAllByRole('form', { name: 'A few questions' })).toHaveLength(1);
    const after = screen.getByRole('form', { name: 'A few questions' });
    const saidOnce = within(log()).getAllByText('Nice. Pick what fits.');
    expect(saidOnce).toHaveLength(1);
    expect(before(saidOnce[0], after)).toBe(true);
  });
});

describe('palette cards', () => {
  const offered = [
    message(1, { role: 'user', text: 'Both, really.' }),
    message(2, { role: 'tool', text: 'Wrote the plan' }),
    palettesCard(3),
    message(4, { text: 'Here is the plan, and three palettes.' }),
  ];

  it('shows each palette as a swatch: its colours, a sample, its fonts, and no mock-up', async () => {
    mockFetch(routes({ messages: offered }));
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Here is the plan, and three palettes.');
    const palettes = card('palettes');
    expect(within(palettes).getByRole('heading', { name: 'Pick a palette' })).toBeInTheDocument();
    expect(before(within(log()).getByText('Here is the plan, and three palettes.'), palettes)).toBe(true);
    const swatches = within(palettes).getAllByRole('button');
    expect(swatches).toHaveLength(3);

    const harbour = within(palettes).getByRole('button', { name: 'Harbour palette' });
    expect(harbour).toHaveAttribute('aria-pressed', 'false');
    expect(harbour).toHaveAccessibleDescription(
      'Calm blues, like the sea front on a clear morning. Fraunces for headings Inter for text',
    );
    // Six colours in the strip, and the sample in the palette's own.
    expect(harbour.querySelectorAll('.palette-chip')).toHaveLength(6);
    expect(harbour.querySelector('.palette-chip').style.background).toBe('rgb(244, 247, 251)');
    expect(harbour.querySelector('.swatch-sample').style.background).toBe('rgb(244, 247, 251)');
    expect(harbour.querySelector('.swatch-aa').style.color).toBe('rgb(19, 35, 58)');
    expect(harbour.querySelector('.swatch-block.is-primary').style.background).toBe('rgb(31, 95, 191)');
    expect(within(harbour).getByText('Fraunces').style.fontFamily).toContain('Fraunces');
    // Swatches only: nothing in it is a page's controls or text.
    expect(harbour.querySelectorAll('input, a, iframe, img')).toHaveLength(0);
  });

  it('a tap chooses a palette: the choice is the customer’s message, the background build starts, and designs come in under the words', async () => {
    const background = build({ spec_id: '', status: 'queued', stage: 'repo' });
    let chosen = false;
    const stream = sse(
      [
        event('message', { message: choiceReply(5, 3, 1) }),
        event('build', { build: background }),
        event('text', { delta: 'Lovely. Three designs in Bakehouse.' }),
        event('card', { message: designCard(6, 'Search first', 'One big box finds any cake.', PALETTES[1]) }),
        event('card', { message: designCard(7, 'Menu first', 'The menu is the home page.', PALETTES[1]) }),
        event('card', { message: designCard(8, 'Order first', 'A big Order button.', PALETTES[1]) }),
        event('done', { message: message(9, { text: 'Lovely. Three designs in Bakehouse.' }) }),
      ],
      { gated: true },
    );
    const { calls } = mockFetch(
      routes({
        messages: offered,
        body: () =>
          json({
            project: project({ status: 'spec_proposed' }),
            spec: spec({ steps: STEPS, palette: chosen ? PALETTES[1] : undefined }),
            build: chosen ? background : undefined,
            builds: chosen ? [background] : [],
          }),
        'POST /api/projects/p1/messages': () => {
          chosen = true;
          return stream.response;
        },
      }),
    );
    const user = userEvent.setup();
    // The plan's own screen, the chat docked beside it.
    renderApp('/projects/p1/spec');
    await within(await screen.findByRole('log')).findByText('Here is the plan, and three palettes.');
    const state = document.querySelector('.project-main');
    expect(await within(state).findByText('Pick a palette in the chat')).toBeInTheDocument();

    await user.click(within(card('palettes')).getByRole('button', { name: 'Bakehouse palette' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.body).toEqual({ choose: { message_id: 3, index: 1 } });
    expect(post.headers.get('X-RAK')).toBe('1');
    // At once: the choice as the customer's message, and the swatch marked as being chosen.
    const replies = within(log()).getAllByRole('article', { name: 'You' });
    expect(replies[replies.length - 1]).toHaveTextContent("I'll take Bakehouse.");
    expect(within(card('palettes')).getByText('Choosing…')).toBeInTheDocument();
    // While it is sent, no other palette can be tapped.
    expect(within(card('palettes')).getByRole('button', { name: 'Harbour palette' })).toBeDisabled();

    await act(async () => stream.gate());
    const bakehouse = await within(card('palettes')).findByRole('button', { name: 'Bakehouse palette' });
    await waitFor(() => expect(bakehouse).toHaveAttribute('aria-pressed', 'true'));
    expect(within(bakehouse).getByText('Chosen')).toBeInTheDocument();
    expect(await within(state).findByText('Pick a design')).toBeInTheDocument();

    // The background build is one quiet line.
    await act(async () => stream.gate());
    expect(await within(state).findByText('Getting your app’s home ready…')).toBeInTheDocument();
    expect(within(state).queryByRole('list', { name: 'Build steps' })).not.toBeInTheDocument();

    await act(async () => stream.gate());
    const words = await within(log()).findByText('Lovely. Three designs in Bakehouse.');

    // Each design appears as it arrives, under the words, while the answer is still being written.
    await act(async () => stream.gate());
    const designs = await within(log()).findByRole('list', { name: 'Designs for your home screen' });
    expect(within(designs).getAllByRole('listitem')).toHaveLength(1);
    expect(before(words, designs)).toBe(true);
    expect(within(designs).getByRole('button', { name: 'Build with this design' })).toBeDisabled();
    await act(async () => stream.gate());
    await act(async () => stream.gate());
    await waitFor(() => expect(within(designs).getAllByRole('listitem')).toHaveLength(3));

    await act(async () => stream.gate());
    await waitFor(() => {
      for (const b of within(log()).getAllByRole('button', { name: 'Build with this design' })) expect(b).toBeEnabled();
    });
    expect(within(log()).getAllByRole('list', { name: 'Designs for your home screen' })).toHaveLength(1);
    expect(await within(state).findByText('Pick a design in the chat')).toBeInTheDocument();
    expect(within(state).getByText('Getting your app’s home ready…')).toBeInTheDocument();
  });

  it('the newest card is the one to choose from; an earlier card and an earlier choice read as earlier', async () => {
    mockFetch(
      routes({
        messages: [
          ...offered,
          choiceReply(5, 3, 0),
          message(6, { text: 'Designs in Harbour.' }),
          message(7, { role: 'user', text: 'Can I see other colours?' }),
          palettesCard(8),
          message(9, { text: 'Three more.' }),
          choiceReply(10, 8, 2),
          message(11, { text: 'Designs in Night market.' }),
        ],
        body: json({
          project: project({ status: 'spec_proposed' }),
          spec: spec({ steps: STEPS, palette: PALETTES[2] }),
          builds: [],
        }),
      }),
    );
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Designs in Night market.');
    const cards = log().querySelectorAll('[data-card-kind="palettes"]');
    expect(cards).toHaveLength(2);
    const [earlier, latest] = cards;

    expect(within(earlier).getByRole('heading', { name: 'Earlier palettes' })).toBeInTheDocument();
    const harbour = within(earlier).getByRole('button', { name: 'Harbour palette, chosen earlier' });
    expect(harbour).toBeDisabled();
    expect(within(harbour).getByText('Chosen earlier')).toBeInTheDocument();
    expect(within(earlier).getByRole('button', { name: 'Bakehouse palette' })).toBeDisabled();

    expect(within(latest).getByRole('heading', { name: 'Pick a palette' })).toBeInTheDocument();
    expect(within(latest).getByRole('button', { name: 'Night market palette' })).toHaveAttribute('aria-pressed', 'true');
    expect(within(latest).getByRole('button', { name: 'Harbour palette' })).toBeEnabled();
    expect(within(latest).getByText('Tap another to see designs in it instead.')).toBeInTheDocument();
  });
});

describe('design cards', () => {
  // A palette chosen, a design drawn in it; another chosen, two more drawn.
  const drawn = [
    message(1, { role: 'user', text: 'Both, really.' }),
    palettesCard(2),
    message(3, { text: 'The plan, and three palettes.' }),
    choiceReply(4, 2, 0),
    designCard(5, 'Search first', 'One big box that finds any shop.', PALETTES[0]),
    message(6, { text: 'A design in Harbour.' }),
    choiceReply(7, 2, 1),
    designCard(8, 'Map first', 'The shops on a map of the town.', PALETTES[1]),
    designCard(9, 'Shops first', 'A list of shops, newest first.', PALETTES[1]),
    message(10, { text: 'Two designs in Bakehouse.' }),
  ];
  const proposed = () =>
    json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, palette: PALETTES[1] }), builds: [] });

  const designNamed = (name) => within(log()).getByRole('listitem', { name });

  it("frames each design's page from the api, sandboxed and lazy, in a phone", async () => {
    mockFetch(routes({ messages: drawn, body: proposed() }));
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Two designs in Bakehouse.');
    const map = designNamed('Map first');
    const frame = within(map).getByTitle('Map first: a preview of the home screen');
    expect(frame.tagName).toBe('IFRAME');
    expect(frame).toHaveAttribute('src', '/api/projects/p1/designs/8');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(frame).toHaveAttribute('loading', 'lazy');
    // The preview is a picture: its frame takes no focus, the card's buttons do.
    expect(frame).toHaveAttribute('tabindex', '-1');
    expect(within(map).getByText('The shops on a map of the town.')).toBeInTheDocument();
    expect(frame.closest('.dcard-phone')).toBeInTheDocument();
  });

  it('only a design made after the newest palette choice can be built; the others read as earlier', async () => {
    mockFetch(routes({ messages: drawn, body: proposed() }));
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Two designs in Bakehouse.');

    const old = designNamed('Search first');
    expect(within(old).getByText('Earlier')).toBeInTheDocument();
    expect(within(old).queryByRole('button', { name: 'Build with this design' })).not.toBeInTheDocument();
    expect(within(old).getByRole('button', { name: 'View larger' })).toBeEnabled();

    for (const name of ['Map first', 'Shops first']) {
      const current = designNamed(name);
      expect(within(current).queryByText('Earlier')).not.toBeInTheDocument();
      const go = within(current).getByRole('button', { name: 'Build with this design' });
      expect(go).toBeEnabled();
      expect(go).toHaveAccessibleDescription(name);
    }
    // The two drawn together share a row; the earlier one has its own.
    const rows = within(log()).getAllByRole('list', { name: 'Designs for your home screen' });
    expect(rows).toHaveLength(2);
    expect(within(rows[1]).getAllByRole('listitem')).toHaveLength(2);
    // Words first, then the designs, in each turn.
    expect(before(within(log()).getByText('A design in Harbour.'), rows[0])).toBe(true);
    expect(before(rows[0], within(log()).getByText('Two designs in Bakehouse.'))).toBe(true);
    expect(before(within(log()).getByText('Two designs in Bakehouse.'), rows[1])).toBe(true);
  });

  it('a plan proposed since has no palette yet: the designs before it are the old plan’s', async () => {
    mockFetch(
      routes({
        messages: drawn,
        body: json({ project: project({ status: 'spec_proposed' }), spec: spec({ version: 2, steps: STEPS }), builds: [] }),
      }),
    );
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Two designs in Bakehouse.');
    expect(within(log()).queryByRole('button', { name: 'Build with this design' })).not.toBeInTheDocument();
    expect(within(designNamed('Map first')).getByText('Earlier')).toBeInTheDocument();
  });

  it('View larger shows it at a phone’s width and a computer’s, and can build from there', async () => {
    mockFetch(routes({ messages: drawn, body: proposed() }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Two designs in Bakehouse.');
    const view = within(designNamed('Shops first')).getByRole('button', { name: 'View larger' });
    await user.click(view);

    const dialog = screen.getByRole('dialog', { name: 'Shops first' });
    expect(dialog).toHaveAccessibleDescription('A list of shops, newest first.');
    const phone = within(dialog).getByRole('button', { name: 'Phone' });
    const computer = within(dialog).getByRole('button', { name: 'Computer' });
    expect(phone).toHaveAttribute('aria-pressed', 'true');
    expect(computer).toHaveAttribute('aria-pressed', 'false');
    const small = within(dialog).getByTitle("Shops first, at a phone's width");
    expect(small).toHaveAttribute('src', '/api/projects/p1/designs/9');
    expect(small).toHaveAttribute('sandbox', '');

    await user.click(computer);
    expect(computer).toHaveAttribute('aria-pressed', 'true');
    const wide = within(dialog).getByTitle("Shops first, at a computer's width");
    expect(wide).toHaveAttribute('src', '/api/projects/p1/designs/9');
    expect(wide.style.width).toBe('1280px');
    expect(within(dialog).getByRole('button', { name: 'Build with this design' })).toBeEnabled();

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(view).toHaveFocus();

    // An earlier design can be looked at, not built.
    await user.click(within(designNamed('Search first')).getByRole('button', { name: 'View larger' }));
    const earlier = screen.getByRole('dialog', { name: 'Search first' });
    expect(within(earlier).queryByRole('button', { name: 'Build with this design' })).not.toBeInTheDocument();
    expect(within(earlier).getByRole('button', { name: 'Phone' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('View larger moves between the designs drawn together, without closing, at the width chosen', async () => {
    mockFetch(routes({ messages: drawn, body: proposed() }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Two designs in Bakehouse.');
    await user.click(within(designNamed('Shops first')).getByRole('button', { name: 'View larger' }));

    let dialog = screen.getByRole('dialog', { name: 'Shops first' });
    expect(within(dialog).getByText('Design 2 of 2')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Computer' }));

    // Next goes round to the first, in the same dialog, still at a computer's width.
    const next = within(dialog).getByRole('button', { name: 'Next design' });
    await user.click(next);
    dialog = screen.getByRole('dialog', { name: 'Map first' });
    expect(dialog).toHaveAccessibleDescription('The shops on a map of the town.');
    expect(within(dialog).getByText('Design 1 of 2')).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Computer' })).toHaveAttribute('aria-pressed', 'true');
    expect(within(dialog).getByTitle("Map first, at a computer's width")).toHaveAttribute('src', '/api/projects/p1/designs/8');
    expect(within(dialog).getByRole('button', { name: 'Build with this design' })).toBeEnabled();
    expect(next).toHaveFocus();

    await user.click(within(dialog).getByRole('button', { name: 'Previous design' }));
    expect(screen.getByRole('dialog', { name: 'Shops first' })).toBeInTheDocument();

    // The arrow keys do the same.
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('dialog', { name: 'Map first' })).toBeInTheDocument();
    await user.keyboard('{ArrowLeft}');
    expect(screen.getByRole('dialog', { name: 'Shops first' })).toBeInTheDocument();

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    // A design drawn on its own has nothing to move to.
    await user.click(within(designNamed('Search first')).getByRole('button', { name: 'View larger' }));
    const alone = screen.getByRole('dialog', { name: 'Search first' });
    expect(within(alone).queryByRole('button', { name: 'Next design' })).not.toBeInTheDocument();
    expect(within(alone).queryByText(/Design \d of/)).not.toBeInTheDocument();
  });

  it('Build with this design sends the plan and the design, and the build names its step', async () => {
    const started = build({ step: 1, status: 'running', stage: 'go' });
    let built = false;
    const accepted = () =>
      spec({
        status: 'accepted',
        steps: STEPS,
        palette: PALETTES[1],
        design: { message_id: 8, name: 'Map first', idea: 'The shops on a map of the town.', palette: PALETTES[1], has_html: true },
      });
    const { calls } = mockFetch(
      routes({
        messages: drawn,
        body: () =>
          built
            ? json({ project: project({ status: 'building' }), spec: accepted(), build: started, builds: [started] })
            : json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, palette: PALETTES[1] }), builds: [] }),
        'POST /api/projects/p1/build': () => {
          built = true;
          return json({ build: started }, { status: 202 });
        },
        'GET /api/projects/p1/builds/b1/events': json({
          build: started,
          events: [{ id: 1, build_id: 'b1', at: '2026-11-25T08:30:00Z', stage: 'go', message: 'Committed the plan and the design' }],
        }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Two designs in Bakehouse.');
    await user.click(within(designNamed('Map first')).getByRole('button', { name: 'Build with this design' }));

    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/build');
    expect(post.body).toEqual({ spec_id: 's1', design_id: 8 });
    expect(post.headers.get('X-RAK')).toBe('1');

    // The app has started: the home screen, its build on top, the chat docked beside it.
    const home = within(await screen.findByRole('region', { name: 'Home' }));
    expect(await home.findByRole('heading', { name: 'Step 1 of 3: Browse shops' })).toBeInTheDocument();

    // The design built with is the customer's; nothing else can be built now.
    await waitFor(() => expect(within(designNamed('Map first')).getByText('Your design')).toBeInTheDocument());
    expect(within(log()).queryByRole('button', { name: 'Build with this design' })).not.toBeInTheDocument();
    expect(screen.getByText('Building with Map first.')).toBeInTheDocument();

    const nav = within(screen.getByRole('navigation', { name: 'Your project' }));
    await user.click(nav.getByRole('link', { name: /Progress/ }));
    expect(await screen.findAllByText('Committed the plan and the design')).not.toHaveLength(0);
    await user.click(nav.getByRole('link', { name: 'What we’re building' }));
    const plan = within(document.querySelector('.project-main'));
    expect(plan.getByText('Building step 1 of 3…')).toBeInTheDocument();
    expect(plan.getByText('Approved')).toBeInTheDocument();
  });

  it('a refusal to build is said under the design', async () => {
    mockFetch(
      routes({
        messages: drawn,
        body: proposed(),
        'POST /api/projects/p1/build': json(
          { error: 'Pick one of the designs in the palette you chose last.', code: 'no_design' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Two designs in Bakehouse.');
    const shops = designNamed('Shops first');
    await user.click(within(shops).getByRole('button', { name: 'Build with this design' }));
    expect(await within(shops).findByRole('alert')).toHaveTextContent('Pick one of the designs in the palette you chose last.');
    expect(within(shops).getByRole('button', { name: 'Build with this design' })).toBeEnabled();
  });
});
