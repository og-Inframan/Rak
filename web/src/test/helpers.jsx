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
    // A JSON body is read back as its object; a form (an upload) is kept as it was sent.
    const body = typeof init.body === 'string' ? JSON.parse(init.body) : init.body || undefined;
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

/**
 * Renders at a phone's width: matchMedia answers as a screen this wide does
 * (a min-width query never matches). Undone with vi.unstubAllGlobals().
 */
export function atPhoneWidth(width = 360) {
  vi.stubGlobal('innerWidth', width);
  vi.stubGlobal('matchMedia', (query) => ({
    matches: /max-width/.test(query) ? Number(query.match(/(\d+)px/)?.[1]) >= width : !/min-width/.test(query),
    media: query,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
  }));
  window.dispatchEvent(new Event('resize'));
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
    kind: 'web_app',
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

// --- Plans and credits (docs/plans/plans-and-credits.md, Web API) --------------

export const FREE = {
  id: 'free',
  name: 'Free',
  monthly_credits: 8,
  max_apps: 1,
  agents: 'lite',
  hosting: 'scale_to_zero',
  designs: 1,
  // Every plan builds every step, as far as its credits go: the api says 6 on each.
  max_steps: 6,
  phone_codes: false,
  test_numbers: 10,
  gallery: true,
};
export const GO_LIVE = {
  ...FREE,
  id: 'go_live',
  name: 'Go Live',
  monthly_credits: 30,
  hosting: 'always_on',
  phone_codes: true,
  gallery: false,
};
export const PRO = {
  ...GO_LIVE,
  id: 'pro',
  name: 'Pro',
  monthly_credits: 100,
  max_apps: 3,
  agents: 'full',
  designs: 3,
  max_steps: 6,
};

export const PRODUCTS = [
  { id: 'go_live_month', name: 'Go Live, one month', plan: 'go_live', months: 1, one_time: false, price_paise: 49900, gst_paise: 8982, total_paise: 58882, price_words: '₹499' },
  { id: 'go_live_year', name: 'Go Live, one year', plan: 'go_live', months: 12, one_time: false, price_paise: 499900, gst_paise: 89982, total_paise: 589882, price_words: '₹4,999' },
  { id: 'pro_month', name: 'Pro, one month', plan: 'pro', months: 1, one_time: false, price_paise: 176000, gst_paise: 31680, total_paise: 207680, price_words: '₹1,760' },
  { id: 'done_for_you', name: 'Done for you', plan: 'pro', months: 1, one_time: true, price_paise: 499900, gst_paise: 89982, total_paise: 589882, price_words: '₹4,999' },
];

/** GET /api/plans's answer. */
export function plansBody(overrides = {}) {
  return { plans: [FREE, GO_LIVE, PRO], products: PRODUCTS, gst_percent: 18, payments_ready: false, ...overrides };
}

/** GET /api/account's answer: Free, 6.4 of 8 credits left. */
export function accountBody(overrides = {}) {
  return {
    plan: FREE,
    plan_until: null,
    shape: 'lite/scale_to_zero',
    period: {
      starts_at: '2026-11-20T00:00:00Z',
      ends_at: '2026-12-20T00:00:00Z',
      granted: 8,
      spent: 1.6,
      balance: 6.4,
      balance_words: '6.4',
    },
    recent: [],
    apps: { count: 0, max: 1 },
    projects: 0,
    payments: [],
    payments_ready: false,
    admin: false,
    ...overrides,
  };
}

// --- Built with RAK (docs/plans/live-build/R5.md) -------------------------------

/** An app of the gallery, as GET /api/showcase lists it. */
export function galleryApp(n, overrides = {}) {
  return {
    slug: `app-${n}`,
    name: `App ${n}`,
    description: `What app ${n} does.`,
    live_url: `https://web-app-${n}.prod.inframan.live`,
    live_at: `2026-11-2${n % 10}T08:00:00Z`,
    has_preview: true,
    ...overrides,
  };
}
