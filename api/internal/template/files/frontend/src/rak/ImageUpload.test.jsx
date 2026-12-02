// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { ImageUpload } from './ImageUpload.jsx';
import { word } from '../i18n/language.jsx';

// A stand-in for XMLHttpRequest whose upload the test drives.
class FakeXHR {
  static last = null;
  constructor() {
    this.upload = {};
    this.status = 0;
    this.responseText = '';
    FakeXHR.last = this;
  }
  open(method, url) {
    this.method = method;
    this.url = url;
  }
  send(body) {
    this.body = body;
  }
  abort() {
    this.aborted = true;
  }
  progress(loaded, total) {
    this.upload.onprogress?.({ lengthComputable: true, loaded, total });
  }
  answer(status, body) {
    this.status = status;
    this.responseText = JSON.stringify(body);
    this.onload?.();
  }
}

const ticket = {
  ticket: 'tkt_1',
  upload_url: 'https://kit.example/v1/media?ticket=tkt_1',
  expires_at: '2026-11-25T10:10:00Z',
  max_bytes: 10485760,
};
const stored = {
  url: 'https://kit.example/media/shop/abc.jpg',
  width: 1200,
  height: 800,
  bytes: 123456,
  content_type: 'image/jpeg',
};

let fetch;
beforeEach(() => {
  FakeXHR.last = null;
  vi.stubGlobal('XMLHttpRequest', FakeXHR);
  URL.createObjectURL = vi.fn(() => 'blob:local-1');
  URL.revokeObjectURL = vi.fn();
  fetch = vi.fn(async () => new Response(JSON.stringify(ticket), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetch);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function image(name = 'dish.jpg', type = 'image/jpeg', size = 2048) {
  const file = new File(['x'], name, { type });
  Object.defineProperty(file, 'size', { value: size });
  return file;
}

async function choose(file) {
  await act(async () => {
    fireEvent.change(screen.getByLabelText(/Photo/), { target: { files: [file] } });
  });
}

describe('ImageUpload', () => {
  it('asks a ticket, posts the file to the kit with progress, and hands back the url', async () => {
    const onUploaded = vi.fn();
    render(<ImageUpload label="Photo" onUploaded={onUploaded} />);
    const input = screen.getByLabelText(/Photo/);
    expect(input.getAttribute('accept')).toBe('image/*');
    expect(input.getAttribute('type')).toBe('file');

    const file = image();
    await choose(file);
    expect(fetch).toHaveBeenCalledTimes(1);
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe('/api/uploads/ticket');
    expect(init.method).toBe('POST');
    expect(init.credentials).toBe('same-origin');

    const xhr = FakeXHR.last;
    expect(xhr.method).toBe('POST');
    expect(xhr.url).toBe(ticket.upload_url);
    expect(xhr.body).toBeInstanceOf(FormData);
    expect(xhr.body.get('file')).toBe(file);
    // The local preview while it goes.
    expect(screen.getByRole('img').getAttribute('src')).toBe('blob:local-1');

    act(() => xhr.progress(512, 2048));
    const bar = screen.getByRole('progressbar');
    expect(bar.getAttribute('aria-valuenow')).toBe('25');
    expect(screen.getByRole('status').textContent).toBe(word('kit.image.uploading', { progress: 25 }));

    await act(async () => xhr.answer(200, stored));
    expect(onUploaded).toHaveBeenCalledWith({ url: stored.url, width: 1200, height: 800 });
    expect(screen.getByRole('img').getAttribute('src')).toBe(stored.url);
    expect(screen.queryByRole('progressbar')).toBeNull();
    expect(screen.getByRole('status').textContent).toBe(word('kit.image.uploaded'));
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:local-1');
    expect(screen.getByText(word('kit.image.chooseAnother'))).toBeTruthy();
  });

  it('shows the picture it is given', () => {
    render(<ImageUpload label="Photo" value="https://kit.example/media/shop/old.jpg" alt="The shop front" />);
    const img = screen.getByRole('img', { name: 'The shop front' });
    expect(img.getAttribute('src')).toBe('https://kit.example/media/shop/old.jpg');
  });

  it('refuses what is not an image, or too big, before asking anything', async () => {
    render(<ImageUpload label="Photo" />);
    await choose(image('notes.pdf', 'application/pdf'));
    expect(screen.getByRole('alert').textContent).toBe(word('kit.image.notImage'));
    await choose(image('huge.jpg', 'image/jpeg', 11 * 1024 * 1024));
    expect(screen.getByRole('alert').textContent).toBe(word('kit.image.tooBig', { size: '11 MB', max: '10 MB' }));
    expect(fetch).not.toHaveBeenCalled();
    expect(FakeXHR.last).toBeNull();
  });

  it("shows the backend's sentence when there is no ticket", async () => {
    fetch.mockResolvedValueOnce(
      new Response(JSON.stringify({ error: 'Sign in to upload images.', code: 'signed_out' }), { status: 401 }),
    );
    render(<ImageUpload label="Photo" value="https://kit.example/media/shop/old.jpg" />);
    await choose(image());
    expect(screen.getByRole('alert').textContent).toBe('Sign in to upload images.');
    expect(FakeXHR.last).toBeNull();
    // The picture from before is back.
    expect(screen.getByRole('img').getAttribute('src')).toBe('https://kit.example/media/shop/old.jpg');
  });

  it("shows the kit's sentence when it refuses the file", async () => {
    const onUploaded = vi.fn();
    render(<ImageUpload label="Photo" onUploaded={onUploaded} />);
    await choose(image());
    await act(async () =>
      FakeXHR.last.answer(415, { error: 'That file is not a JPEG, PNG, WebP or GIF image.', code: 'bad_image' }),
    );
    expect(screen.getByRole('alert').textContent).toBe('That file is not a JPEG, PNG, WebP or GIF image.');
    expect(onUploaded).not.toHaveBeenCalled();
    expect(screen.queryByRole('img')).toBeNull();
  });

  it('says so when the upload is cut off', async () => {
    render(<ImageUpload label="Photo" />);
    await choose(image());
    await act(async () => FakeXHR.last.onerror());
    expect(screen.getByRole('alert').textContent).toBe(word('kit.offline'));
  });

  it('sends the headers given to its own ticket route', async () => {
    render(<ImageUpload label="Photo" ticketUrl="/api/admin/uploads/ticket" ticketHeaders={{ 'X-Admin-PIN': '4321' }} />);
    await choose(image());
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe('/api/admin/uploads/ticket');
    expect(init.headers['X-Admin-PIN']).toBe('4321');
  });

  it('takes a dropped image', async () => {
    render(<ImageUpload label="Photo" />);
    const zone = screen.getByText(word('kit.image.choose')).parentElement;
    await act(async () => fireEvent.drop(zone, { dataTransfer: { files: [image()] } }));
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(FakeXHR.last.url).toBe(ticket.upload_url);
  });

  it('stops its upload when it goes', async () => {
    const { unmount } = render(<ImageUpload label="Photo" />);
    await choose(image());
    const xhr = FakeXHR.last;
    unmount();
    expect(xhr.aborted).toBe(true);
  });
});
