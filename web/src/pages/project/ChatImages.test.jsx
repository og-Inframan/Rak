import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, event, json, mockFetch, project, renderApp, spec, sse } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

/** An image as RAK answers one it kept (web.imageView). */
function image(id, name = `${id}.jpg`, extra = {}) {
  return {
    id,
    name,
    content_type: 'image/jpeg',
    width: 1200,
    height: 900,
    bytes: 120000,
    url: `/api/projects/p1/images/${id}`,
    thumb_url: `/api/projects/p1/images/${id}?size=thumb`,
    sent: false,
    asset_use: '',
    in_app: false,
    created_at: '2026-11-30T08:00:00Z',
    ...extra,
  };
}

function photo(name = 'shop.jpg', { type = 'image/jpeg', size = 2048 } = {}) {
  const file = new File([new Uint8Array(size)], name, { type });
  return file;
}

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json({ project: project(), builds: [] }),
    'GET /api/projects/p1/messages': json({
      messages: [
        {
          id: 1,
          project_id: 'p1',
          role: 'user',
          text: 'This is my logo',
          data: { images: [{ id: 'img_logo00000000', name: 'logo.png', content_type: 'image/png', width: 512, height: 512 }] },
          created_at: '2026-11-30T08:00:00Z',
        },
        { id: 2, project_id: 'p1', role: 'assistant', text: 'Lovely logo.', created_at: '2026-11-30T08:00:05Z' },
      ],
    }),
    ...extra,
  };
}

/** The composer's file input, as the photo button opens it. */
async function attach(files) {
  const input = await screen.findByTestId('image-input');
  await act(async () => {
    fireEvent.change(input, { target: { files } });
  });
}

describe('images in the chat', () => {
  it('shows the images a message carried, and one larger', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const thumb = await within(log).findByRole('img', { name: 'logo.png' });
    expect(thumb).toHaveAttribute('src', '/api/projects/p1/images/img_logo00000000?size=thumb');
    expect(within(log).getByText('This is my logo')).toBeInTheDocument();

    await user.click(within(log).getByRole('button', { name: 'Show logo.png larger' }));
    const dialog = await screen.findByRole('dialog', { name: 'logo.png' });
    expect(within(dialog).getByRole('img', { name: 'logo.png' })).toHaveAttribute('src', '/api/projects/p1/images/img_logo00000000');
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('uploads an image as it is chosen, and sends it with the message', async () => {
    const stream = sse([
      event('message', {
        message: {
          id: 3,
          project_id: 'p1',
          role: 'user',
          text: 'Use this on the home page',
          data: { images: [{ id: 'img_shop00000000', name: 'shop.jpg', content_type: 'image/jpeg', width: 1200, height: 900 }] },
        },
      }),
      event('done', { message: { id: 4, project_id: 'p1', role: 'assistant', text: 'I see your shop.' } }),
    ]);
    const { calls } = mockFetch(
      routes({
        'POST /api/projects/p1/images': json({ image: image('img_shop00000000', 'shop.jpg') }),
        'POST /api/projects/p1/messages': () => stream.response,
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await screen.findByText('Lovely logo.');
    expect(screen.getByRole('button', { name: 'Attach images' })).toBeEnabled();

    await attach([photo('shop.jpg')]);
    const attached = await screen.findByRole('list', { name: 'Images attached to your message' });
    expect(await within(attached).findByRole('img', { name: 'shop.jpg' })).toHaveAttribute(
      'src',
      '/api/projects/p1/images/img_shop00000000?size=thumb',
    );
    const upload = calls.find((c) => c.method === 'POST' && c.url === '/api/projects/p1/images');
    expect(upload.body).toBeInstanceOf(FormData);
    expect(upload.body.get('file').name).toBe('shop.jpg');
    expect(upload.headers.get('X-RAK')).toBe('1');

    await user.type(screen.getByLabelText('Message the planner'), 'Use this on the home page{Enter}');
    await screen.findByText('I see your shop.');
    const post = calls.find((c) => c.method === 'POST' && c.url === '/api/projects/p1/messages');
    expect(post.body).toEqual({ text: 'Use this on the home page', images: ['img_shop00000000'] });
    // The attachments are gone from the composer; the message shows its image.
    expect(screen.queryByRole('list', { name: 'Images attached to your message' })).not.toBeInTheDocument();
    const log = screen.getByRole('log');
    expect(within(log).getByRole('button', { name: 'Show shop.jpg larger' })).toBeInTheDocument();
  });

  it('sends an image with no words', async () => {
    const stream = sse([event('done', { message: { id: 4, project_id: 'p1', role: 'assistant', text: 'What is this for?' } })]);
    const { calls } = mockFetch(
      routes({
        'POST /api/projects/p1/images': json({ image: image('img_cake00000000', 'cake.jpg') }),
        'POST /api/projects/p1/messages': () => stream.response,
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await screen.findByText('Lovely logo.');
    const send = screen.getByRole('button', { name: 'Send' });
    expect(send).toBeDisabled();
    await attach([photo('cake.jpg')]);
    await screen.findByRole('img', { name: 'cake.jpg' });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Send' }));
    await screen.findByText('What is this for?');
    const post = calls.find((c) => c.method === 'POST' && c.url === '/api/projects/p1/messages');
    expect(post.body).toEqual({ text: '', images: ['img_cake00000000'] });
  });

  it('says why an image was refused, and lets it be taken off', async () => {
    const { calls } = mockFetch(
      routes({
        'POST /api/projects/p1/images': json(
          { error: 'That file isn’t a photo RAK can read: send a JPEG, PNG or WebP.', code: 'not_an_image' },
          { status: 415 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await screen.findByText('Lovely logo.');

    await attach([photo('scan.jpg')]);
    expect(await screen.findByText('That file isn’t a photo RAK can read: send a JPEG, PNG or WebP.')).toBeInTheDocument();
    // A refused image holds no message back, and is not sent.
    expect(screen.getByRole('button', { name: 'Send' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Remove scan.jpg' }));
    expect(screen.queryByText(/RAK can read/)).not.toBeInTheDocument();

    // One too large is refused before it is sent anywhere.
    const uploads = calls.filter((c) => c.url === '/api/projects/p1/images').length;
    await attach([photo('huge.jpg', { size: 11 * 1024 * 1024 })]);
    expect(await screen.findByText(/huge\.jpg is larger than 10 MB/)).toBeInTheDocument();
    expect(calls.filter((c) => c.url === '/api/projects/p1/images').length).toBe(uploads);

    // A file that is no image is passed over.
    await attach([new File(['hello'], 'notes.txt', { type: 'text/plain' })]);
    expect(screen.queryByText(/notes\.txt/)).not.toBeInTheDocument();
  });

  it('takes four images a message, and says so of more', async () => {
    let n = 0;
    mockFetch(
      routes({
        'POST /api/projects/p1/images': () => {
          n += 1;
          return json({ image: image(`img_pic${String(n).padStart(9, '0')}`, `pic${n}.jpg`) });
        },
      }),
    );
    renderApp('/projects/p1');
    await screen.findByText('Lovely logo.');
    await attach([1, 2, 3, 4, 5, 6].map((i) => photo(`pic${i}.jpg`)));
    const attached = await screen.findByRole('list', { name: 'Images attached to your message' });
    await waitFor(() => expect(within(attached).getAllByRole('img')).toHaveLength(4));
    expect(screen.getByText('A message carries 4 images at most: the first 4 are attached.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attach images' })).toBeDisabled();
    expect(n).toBe(4);
  });

  it('puts the images back where the message was refused', async () => {
    mockFetch(
      routes({
        'POST /api/projects/p1/images': json({ image: image('img_shop00000000', 'shop.jpg') }),
        'POST /api/projects/p1/messages': json({ error: 'The planner is busy right now.', code: 'planner_busy' }, { status: 503 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await screen.findByText('Lovely logo.');
    await attach([photo('shop.jpg')]);
    await screen.findByRole('img', { name: 'shop.jpg' });
    await user.type(screen.getByLabelText('Message the planner'), 'Here{Enter}');
    expect(await screen.findByText('The planner is busy right now.')).toBeInTheDocument();
    const attached = await screen.findByRole('list', { name: 'Images attached to your message' });
    expect(within(attached).getByRole('img', { name: 'shop.jpg' })).toBeInTheDocument();
    expect(screen.getByLabelText('Message the planner')).toHaveValue('Here');
  });

  it("shows the plan's images that go into the app", async () => {
    mockFetch(
      routes({
        'GET /api/projects/p1': json({ project: project(), spec: spec({ status: 'proposed' }), builds: [] }),
        'GET /api/projects/p1/images': json({
          images: [
            image('img_logo00000000', 'logo.png', { sent: true, asset_use: "the app's logo", asset_url: '/uploads/logo.png' }),
            image('img_bug000000000', 'bug.png', { sent: true }),
          ],
        }),
      }),
    );
    renderApp('/projects/p1/spec');
    const heading = await screen.findByRole('heading', { name: 'Your images in the app' });
    const box = heading.closest('.app-images');
    expect(within(box).getByText("the app's logo")).toBeInTheDocument();
    expect(within(box).getByText('Goes into your app when it is built')).toBeInTheDocument();
    expect(within(box).queryByText(/bug/)).not.toBeInTheDocument();
  });
});
