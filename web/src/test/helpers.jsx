import { render } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { vi } from 'vitest';
import App from '../App.jsx';

export function json(body, { status = 200, headers = {} } = {}) {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  });
}

/**
 * A text/event-stream response that sends `chunks` (strings) one after the
 * other. With `gate`, each chunk waits for gate() to be called, so a test can
 * look at the page between chunks.
 */
export function sse(chunks, { gated = false } = {}) {
  const encoder = new TextEncoder();
  const waiters = [];
  let release = null;
  const gate = () => {
    const w = waiters.shift();
    if (w) w();
    else release = (release ?? 0) + 1;
  };
  const wait = () =>
    new Promise((resolve) => {
      if (release) {
        release -= 1;
        resolve();
      } else waiters.push(resolve);
    });
  const body = new ReadableStream({
    async start(controller) {
      for (const chunk of chunks) {
        if (gated) await wait();
        controller.enqueue(encoder.encode(chunk));
      }
      controller.close();
    },
  });
  const response = new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
  return { response, gate };
}

/** An SSE event as the backend writes one. */
export function event(name, data) {
  return `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`;
}

/**
 * Replaces fetch with a table of routes, "METHOD /path" (the query string is
 * matched only where the route names one). A handler gets {url, method,
 * headers, body, init} and returns a Response. Unmatched calls answer 599 so a
 * test sees them.
 */
export function mockFetch(routes) {
  const calls = [];
  const fn = vi.fn(async (input, init = {}) => {
    const url = typeof input === 'string' ? input : input.url;
    const method = (init.method || 'GET').toUpperCase();
    const headers = new Headers(init.headers || {});
    const body = init.body ? JSON.parse(init.body) : undefined;
    const call = { url, method, headers, body, init };
    calls.push(call);
    const path = url.split('?')[0];
    const handler = routes[`${method} ${url}`] ?? routes[`${method} ${path}`];
    if (!handler) return json({ error: `unmocked ${method} ${url}`, code: 'unmocked' }, { status: 599 });
    return typeof handler === 'function' ? handler(call) : handler.clone();
  });
  vi.stubGlobal('fetch', fn);
  return { fn, calls, routes };
}

export function LocationProbe() {
  const location = useLocation();
  return (
    <span data-testid="location" hidden>
      {location.pathname + location.search}
    </span>
  );
}

export function renderApp(path = '/') {
  return render(
    <MemoryRouter initialEntries={[path]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <App />
      <LocationProbe />
    </MemoryRouter>,
  );
}

export const USER = { id: 'u1', email: 'rosie@example.com', name: 'Rosie Baker', created_at: '2026-11-20T10:00:00Z' };

export function project(overrides = {}) {
  return {
    id: 'p1',
    user_id: 'u1',
    name: "Rosie's Bakery",
    slug: 'rosies-bakery',
    status: 'chatting',
    created_at: '2026-11-25T08:00:00Z',
    updated_at: '2026-11-25T08:00:00Z',
    ...overrides,
  };
}

export function spec(overrides = {}) {
  return {
    id: 's1',
    project_id: 'p1',
    version: 1,
    title: 'Cake orders',
    summary: 'Customers order cakes online and choose when to collect them.',
    markdown: '# Cake orders\n\n- Order a cake\n- Pick a collection time',
    status: 'proposed',
    created_at: '2026-11-25T08:10:00Z',
    ...overrides,
  };
}

export function build(overrides = {}) {
  return {
    id: 'b1',
    project_id: 'p1',
    kind: 'initial',
    spec_id: 's1',
    attempt: 1,
    status: 'queued',
    stage: 'repo',
    cost_micros: 0,
    created_at: '2026-11-25T08:20:00Z',
    updated_at: '2026-11-25T08:20:00Z',
    ...overrides,
  };
}

// --- The design flow's cards (docs/plans/design-flow.md) ----------------------

export const PALETTES = [
  {
    name: 'Harbour',
    mood: 'Calm blues, like the sea front on a clear morning.',
    colors: { background: '#f4f7fb', surface: '#ffffff', text: '#13233a', muted: '#5b6b80', primary: '#1f5fbf', accent: '#e0a526' },
    fonts: { heading: 'Fraunces', body: 'Inter' },
  },
  {
    name: 'Bakehouse',
    mood: 'Warm flour and crust, a little old-fashioned.',
    colors: { background: '#fbf6ee', surface: '#fffdf9', text: '#2b1d12', muted: '#7a6552', primary: '#8a3b12', accent: '#d9a441' },
    fonts: { heading: 'Playfair Display', body: 'Source Sans 3' },
  },
  {
    name: 'Night market',
    mood: 'Dark and lively, lit by signs.',
    colors: { background: '#121420', surface: '#1c1f30', text: '#f1f1f6', muted: '#a3a6bd', primary: '#ff6b6b', accent: '#4fd1c5' },
    fonts: { heading: 'Space Grotesk', body: 'Inter' },
  },
];

/** A message of the transcript, as the api lists it. */
export function message(id, overrides = {}) {
  return {
    id,
    project_id: 'p1',
    role: 'assistant',
    kind: 'text',
    text: '',
    created_at: `2026-11-25T08:${String(id).padStart(2, '0')}:00Z`,
    ...overrides,
  };
}

export const QUESTIONS = {
  intro: 'A few quick ones first.',
  questions: [
    {
      id: 'who',
      text: 'Who comes to the app?',
      multiple: false,
      options: [{ label: 'People in town' }, { label: 'Shopkeepers', hint: 'They list what they sell' }, { label: 'Both' }],
      other: true,
    },
    {
      id: 'what',
      text: 'What should they be able to do?',
      multiple: true,
      options: [{ label: 'Order cakes' }, { label: 'See the menu' }, { label: 'Book a table' }],
      other: false,
    },
  ],
};

export function questionsCard(id, data = QUESTIONS) {
  return message(id, { kind: 'questions', text: 'Asked 2 questions', data });
}

export function answersReply(id, cardId, answers) {
  return message(id, { role: 'user', kind: 'answers', text: '**Who comes to the app?** Both', data: { message_id: cardId, answers } });
}

export function palettesCard(id, palettes = PALETTES) {
  return message(id, { kind: 'palettes', text: 'Proposed 3 palettes', data: { palettes } });
}

export function choiceReply(id, cardId, index) {
  return message(id, {
    role: 'user',
    kind: 'choice',
    text: `The customer chose ${PALETTES[index].name}.`,
    data: { message_id: cardId, index, palette: PALETTES[index] },
  });
}

export function designCard(id, name, idea = `${name}: the idea in a sentence.`, palette = PALETTES[0]) {
  return message(id, { kind: 'design', text: `Design: ${name}`, data: { name, idea, palette, has_html: true } });
}

export const STEPS = [
  { title: 'Browse shops', description: 'The home page lists the shops in town, with sample shops.' },
  { title: 'List your shop', description: 'A form for a shopkeeper to add their shop.' },
  { title: 'The admin page', description: 'Approve shops before they show.' },
];
