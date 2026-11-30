import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { json, mockFetch } from '../../test/helpers.jsx';
import AdminDataImport from '../admin/AdminDataImport.jsx';
import BringYourData, { count, stepOf, words } from './BringYourData.jsx';

const BASE = '/api/projects/p1/imports';
const ADMIN = '/api/admin/projects/p1/imports';

// A salon's app, as its engine's import schema answers it.
const SCHEMA = {
  app: 'salon',
  collections: [
    {
      name: 'clients',
      key: [],
      profile: true,
      fields: [
        { name: 'name', type: 'text' },
        { name: 'phone', type: 'phone', unique: true },
      ],
      flows: [],
    },
    {
      name: 'visits',
      key: [],
      fields: [
        { name: 'client', type: 'ref', to: 'clients', required: true },
        { name: 'service', type: 'text', required: true },
        { name: 'paid', type: 'money' },
      ],
      flows: [],
    },
  ],
};

function planFiles(overrides = {}) {
  return [
    {
      file: 'clients',
      collection: 'clients',
      columns: [
        { column: 'id', to: '_source' },
        { column: 'Full Name', to: 'name' },
        { column: 'Mobile', to: 'phone' },
      ],
    },
    {
      file: 'visits',
      collection: 'visits',
      columns: [
        { column: 'id', to: '_source' },
        { column: 'client_id', to: 'client', ref_by: 'source' },
        { column: 'service', to: 'service' },
        { column: 'amount_paid', to: overrides.paid ?? 'paid' },
      ],
    },
  ];
}

function preview({ ready = true, problems = {} } = {}) {
  return {
    ready,
    order: ['clients', 'visits'],
    files: [
      {
        file: 'clients',
        collection: 'clients',
        rows: 2,
        brought: 2,
        columns: [
          { column: 'id', kind: 'id', samples: ['17', '18'], to: '_source' },
          { column: 'Full Name', kind: 'text', samples: ['Asha K', 'Dev P'], to: 'name' },
          { column: 'Mobile', kind: 'phone', samples: ['98200 00001', '+91 90000 00002'], to: 'phone' },
        ],
        targets: [
          { name: 'name', label: 'Name', type: 'text' },
          { name: 'phone', label: 'Phone', type: 'phone', unique: true },
          { name: '_source', label: 'Its id in the old app', type: 'source' },
        ],
        sample: [
          { name: 'Asha K', phone: '+919820000001' },
          { name: 'Dev P', phone: '+919000000002' },
        ],
        problems: problems.clients ?? [],
      },
      {
        file: 'visits',
        collection: 'visits',
        rows: 2,
        brought: 2,
        columns: [
          { column: 'id', kind: 'id', samples: ['1', '2'], to: '_source' },
          { column: 'client_id', kind: 'id', samples: ['17', '18'], to: 'client', ref_by: 'source' },
          { column: 'service', kind: 'text', samples: ['Haircut', 'Facial'], to: 'service' },
          { column: 'amount_paid', kind: 'money', samples: ['₹350', '₹1,200.00'], to: 'paid' },
        ],
        targets: [
          { name: 'client', label: 'Client', type: 'ref', to: 'clients', required: true },
          { name: 'service', label: 'Service', type: 'text', required: true },
          { name: 'paid', label: 'Paid', type: 'money' },
          { name: '_source', label: 'Its id in the old app', type: 'source' },
        ],
        sample: [
          { client: 'Asha K', service: 'Haircut', paid: '₹350.00' },
          { client: 'Dev P', service: 'Facial', paid: '₹1,200.00' },
        ],
        problems: problems.visits ?? [],
      },
    ],
  };
}

/** An import as the api's importView writes it. */
function importView(overrides = {}) {
  return {
    id: 'i1',
    status: 'draft',
    by_admin: false,
    files: [
      { name: 'clients', columns: ['id', 'Full Name', 'Mobile'], rows: 2 },
      { name: 'visits', columns: ['id', 'client_id', 'service', 'amount_paid'], rows: 2 },
    ],
    plan: { schema: SCHEMA, files: planFiles() },
    preview: preview(),
    created_at: '2026-11-30T09:00:00Z',
    ...overrides,
  };
}

function renderCard(props = {}) {
  return render(
    <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <BringYourData projectId="p1" pollMs={5} {...props} />
    </MemoryRouter>,
  );
}

const card = async () => within(await screen.findByRole('region', { name: 'Bring your data' }));

let clicked;
let blobs;

beforeEach(() => {
  clicked = [];
  blobs = [];
  Object.defineProperty(URL, 'createObjectURL', {
    configurable: true,
    writable: true,
    value: vi.fn((blob) => {
      blobs.push(blob);
      return `blob:http://localhost/file-${blobs.length}`;
    }),
  });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: vi.fn() });
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click() {
    clicked.push({ href: this.href, download: this.download });
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('its words', () => {
  it('places each status among the steps', () => {
    expect(stepOf('')).toBe(0);
    expect(stepOf('draft')).toBe(1);
    expect(stepOf('running')).toBe(2);
    expect(stepOf('done')).toBe(3);
    expect(stepOf('undone')).toBe(3);
  });

  it('says names and counts as a person reads them', () => {
    expect(words('order_items')).toBe('Order items');
    expect(count(1, 'row')).toBe('1 row');
    expect(count(12345, 'row')).toBe('12,345 rows');
    expect(count(2, 'person', 'people')).toBe('2 people');
  });
});

describe('Bring your data', () => {
  it('says why when the app cannot take records, and offers no upload', async () => {
    mockFetch({
      [`GET ${BASE}`]: json({
        can_import: false,
        why: 'Your app keeps its data in a way RAK cannot import into yet. Write to RAK’s support, and we will bring your records across.',
        import: null,
      }),
    });
    renderCard();
    const c = await card();
    expect(await c.findByText(/cannot import into yet/)).toBeInTheDocument();
    expect(c.queryByLabelText('Your files')).not.toBeInTheDocument();
  });

  it('says when it could not load, and tries again', async () => {
    let tries = 0;
    mockFetch({
      [`GET ${BASE}`]: () => {
        tries += 1;
        return tries === 1 ? json({ error: 'Something went wrong.' }, { status: 500 }) : json({ can_import: true, why: '', import: null });
      },
    });
    const user = userEvent.setup();
    renderCard();
    const c = await card();
    await user.click(await c.findByRole('button', { name: 'Try again' }));
    expect(await c.findByLabelText('Your files')).toBeInTheDocument();
  });

  it('goes from upload to matching, a preview, the import and its undo', async () => {
    let state = { can_import: true, why: '', import: null };
    const plans = [];
    let reads = 0;
    const { calls } = mockFetch({
      [`GET ${BASE}`]: () => {
        reads += 1;
        return json(state);
      },
      [`POST ${BASE}`]: () => {
        state = { ...state, import: importView() };
        return json(state.import, { status: 201 });
      },
      [`PUT ${BASE}/i1/plan`]: (call) => {
        plans.push(call.body.files);
        const visits = call.body.files.find((f) => f.file === 'visits');
        const paid = visits.columns.find((c) => c.column === 'amount_paid').to;
        const clients = call.body.files.find((f) => f.file === 'clients');
        const phone = clients.columns.find((c) => c.column === 'Mobile').to;
        const problems = {};
        if (!phone) problems.clients = [{ level: 'error', text: 'Choose the column of each person’s email or mobile number: they sign in with it.' }];
        if (!paid) problems.visits = [{ level: 'info', text: 'Not brought: amount_paid.' }];
        state.import = importView({ plan: { schema: SCHEMA, files: call.body.files }, preview: preview({ ready: Boolean(phone), problems }) });
        return json(state.import);
      },
      [`POST ${BASE}/i1/start`]: (call) => {
        expect(call.body.files).toHaveLength(2);
        state.import = { ...state.import, status: 'queued', preview: undefined };
        // The runner takes it, sends half, then finishes.
        let next = 0;
        const steps = [
          { status: 'running', result: { files: [{ file: 'clients', collection: 'clients', rows: 2, sent: 2, made: 2, changed: 0, refused: 0 }, { file: 'visits', collection: 'visits', rows: 2, sent: 0, made: 0, changed: 0, refused: 0 }], errors: [], refused: 0, users_made: 0 } },
          {
            status: 'done',
            result: {
              files: [
                { file: 'clients', collection: 'clients', rows: 2, sent: 2, made: 2, changed: 0, refused: 0 },
                { file: 'visits', collection: 'visits', rows: 2, sent: 2, made: 1, changed: 0, refused: 1 },
              ],
              errors: [{ file: 'visits', row: 3, column: 'service', error: 'Service is needed.' }],
              refused: 1,
              users_made: 2,
            },
          },
        ];
        const queued = state.import;
        state = {
          ...state,
          get import() {
            const s = steps[Math.min(next, steps.length - 1)];
            next += 1;
            return { ...queued, ...s };
          },
        };
        return json(queued, { status: 202 });
      },
      [`GET ${BASE}/i1/errors.csv`]: () =>
        new Response('file,row,column,why\nvisits,3,service,Service is needed.\n', { headers: { 'Content-Type': 'text/csv' } }),
      [`POST ${BASE}/i1/undo`]: () => {
        const undone = {
          ...importView({ preview: undefined }),
          status: 'undone',
          result: { files: [], errors: [], refused: 0, users_made: 2, undo: { deleted: 3, restored: 0 } },
        };
        state = { can_import: true, why: '', import: undone };
        return json({ ...undone, status: 'undoing' }, { status: 202 });
      },
    });
    const user = userEvent.setup();
    renderCard();
    const c = await card();

    // Upload.
    const input = await c.findByLabelText('Your files');
    const clients = new File(['id,Full Name,Mobile\n17,Asha K,98200 00001\n'], 'clients.csv', { type: 'text/csv' });
    const visits = new File(['id,client_id,service,amount_paid\n1,17,Haircut,₹350\n'], 'visits.csv', { type: 'text/csv' });
    await user.upload(input, [clients, visits]);
    expect(c.getByText(/2 files/)).toBeInTheDocument();
    await user.click(c.getByRole('button', { name: 'Upload and match' }));
    const upload = calls.find((x) => x.method === 'POST' && x.url === BASE);
    expect(upload.body).toBeInstanceOf(FormData);
    expect(upload.body.getAll('file').map((f) => f.name)).toEqual(['clients.csv', 'visits.csv']);

    // Match: each file's columns, with what they hold.
    const visitsFile = within(await c.findByRole('region', { name: 'visits' }));
    expect(c.getByRole('heading', { name: 'clients' })).toBeInTheDocument();
    expect(visitsFile.getByText('₹350 · ₹1,200.00')).toBeInTheDocument();
    expect(visitsFile.getByLabelText('Where amount_paid goes')).toHaveValue('paid');
    expect(visitsFile.getByLabelText('How client_id names its clients')).toHaveValue('source');
    // The preview shows rows as they will land.
    expect(visitsFile.getByRole('columnheader', { name: 'Paid' })).toBeInTheDocument();
    expect(visitsFile.getByText('₹1,200.00')).toBeInTheDocument();

    // Leaving the amount out: the plan is kept, and the preview says so.
    await user.selectOptions(visitsFile.getByLabelText('Where amount_paid goes'), '');
    await waitFor(() => expect(plans).toHaveLength(1));
    expect(plans[0].find((f) => f.file === 'visits').columns.find((x) => x.column === 'amount_paid').to).toBe('');
    expect(await c.findByText('Not brought: amount_paid.')).toBeInTheDocument();

    // Without a way to sign in, it can't start.
    const clientsFile = within(c.getByRole('region', { name: 'clients' }));
    await user.selectOptions(clientsFile.getByLabelText('Where Mobile goes'), '');
    expect(await c.findByText(/they sign in with it/)).toBeInTheDocument();
    expect(c.getByRole('button', { name: /Bring in/ })).toBeDisabled();
    await user.selectOptions(clientsFile.getByLabelText('Where Mobile goes'), 'phone');
    await waitFor(() => expect(c.getByRole('button', { name: 'Bring in 4 records' })).toBeEnabled());

    // Bring them in: progress, then what came of it.
    await user.click(c.getByRole('button', { name: 'Bring in 4 records' }));
    expect(await c.findByText(/3 records brought in, 2 people can now sign in/)).toBeInTheDocument();
    expect(reads).toBeGreaterThan(1);
    expect(c.getByText(/visits, row 3: Service is needed\./)).toBeInTheDocument();

    // The rows not brought, as a file.
    await user.click(c.getByRole('button', { name: 'Download the rows not brought' }));
    await waitFor(() => expect(clicked).toHaveLength(1));
    expect(clicked[0].download).toBe('rows-not-brought.csv');
    expect(await blobs[0].text()).toMatch(/^file,row,column,why/);

    // Undo, asked first.
    await user.click(c.getByRole('button', { name: 'Undo this import' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Undo this import?' }));
    await user.click(dialog.getByRole('button', { name: 'Undo the import' }));
    expect(await c.findByText(/The last import was undone: 3 records taken out/)).toBeInTheDocument();
    expect(c.getByLabelText('Your files')).toBeInTheDocument();
  });

  it('says an app’s refusal of an undo, and keeps the import', async () => {
    const done = importView({
      status: 'done',
      preview: undefined,
      result: { files: [{ file: 'clients', collection: 'clients', rows: 2, sent: 2, made: 2, changed: 0, refused: 0 }], errors: [], refused: 0, users_made: 0 },
    });
    mockFetch({
      [`GET ${BASE}`]: json({ can_import: true, why: '', import: done }),
      [`POST ${BASE}/i1/undo`]: json({ error: 'This import is being undone already.', code: 'conflict' }, { status: 409 }),
    });
    const user = userEvent.setup();
    renderCard();
    const c = await card();
    await user.click(await c.findByRole('button', { name: 'Undo this import' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Undo this import?' }));
    await user.click(dialog.getByRole('button', { name: 'Undo the import' }));
    expect(await dialog.findByText('This import is being undone already.')).toBeInTheDocument();
  });

  it('undoes an import that stopped part of the way, and says why an undo was refused', async () => {
    const stopped = importView({
      status: 'failed',
      preview: undefined,
      error: 'Your app is busy or starting. Try again in a few minutes. (visits, rows 2 to 3)',
      undo_error: 'This import cannot be undone: 1 visit made since names clients it brought in.',
      result: {
        files: [
          { file: 'clients', collection: 'clients', rows: 2, sent: 2, made: 2, changed: 0, refused: 0 },
          { file: 'visits', collection: 'visits', rows: 2, sent: 0, made: 0, changed: 0, refused: 0 },
        ],
        errors: [],
        refused: 0,
        users_made: 2,
      },
    });
    // Once the undo is asked for, the server says it is undoing: a poll
    // that came after the POST must not bring the stopped import back.
    const undoing = { ...stopped, status: 'undoing', undo_error: '' };
    let undoAsked = false;
    const { calls } = mockFetch({
      [`GET ${BASE}`]: () => json({ can_import: true, why: '', import: undoAsked ? undoing : stopped }),
      [`POST ${BASE}/i1/undo`]: () => {
        undoAsked = true;
        return json(undoing, { status: 202 });
      },
    });
    const user = userEvent.setup();
    renderCard();
    const c = await card();
    expect(await c.findByText(/busy or starting/)).toBeInTheDocument();
    expect(c.getByText(/2 records came in before it stopped/)).toBeInTheDocument();
    expect(c.getByText(/1 visit made since names clients/)).toBeInTheDocument();
    expect(c.getByRole('button', { name: 'Upload again' })).toBeInTheDocument();
    await user.click(c.getByRole('button', { name: 'Undo what came in' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Undo this import?' }));
    await user.click(dialog.getByRole('button', { name: 'Undo the import' }));
    expect(await c.findByText('Undoing the import…')).toBeInTheDocument();
    expect(calls.some((x) => x.method === 'POST' && x.url === `${BASE}/i1/undo`)).toBe(true);
  });

  it('refuses more than 50 MB before sending it', async () => {
    const { calls } = mockFetch({ [`GET ${BASE}`]: json({ can_import: true, why: '', import: null }) });
    const user = userEvent.setup({ applyAccept: false });
    renderCard();
    const c = await card();
    const big = new File(['x'], 'orders.csv', { type: 'text/csv' });
    Object.defineProperty(big, 'size', { value: 51 << 20 });
    await user.upload(await c.findByLabelText('Your files'), big);
    expect(c.getByText(/more than 50 MB/)).toBeInTheDocument();
    expect(c.getByRole('button', { name: 'Upload and match' })).toBeDisabled();
    expect(calls.filter((x) => x.method === 'POST')).toHaveLength(0);
  });

  it('does the same for RAK’s support, on the admin console’s routes', async () => {
    const { calls } = mockFetch({
      [`GET ${ADMIN}`]: json({ can_import: true, why: '', import: null }),
      [`POST ${ADMIN}`]: json(importView({ by_admin: true }), { status: 201 }),
    });
    const user = userEvent.setup();
    render(
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <AdminDataImport projectId="p1" />
      </MemoryRouter>,
    );
    const c = await card();
    expect(c.getByText('For the customer')).toBeInTheDocument();
    await user.upload(await c.findByLabelText('Your files'), new File(['a\n1\n'], 'clients.csv', { type: 'text/csv' }));
    await user.click(c.getByRole('button', { name: 'Upload and match' }));
    expect(await c.findByRole('heading', { name: 'visits' })).toBeInTheDocument();
    expect(calls.every((x) => x.url.startsWith(ADMIN))).toBe(true);
  });
});
