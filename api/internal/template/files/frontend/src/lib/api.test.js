import { ApiError, api, clearAdminPIN, setAdminPIN } from './api.js';

function answer(status, body, { json = true } = {}) {
  return Promise.resolve(new Response(json ? JSON.stringify(body) : body, { status }));
}

afterEach(() => clearAdminPIN());

test('a call is a relative path under /api, its body JSON', async () => {
  const fetch = vi.spyOn(globalThis, 'fetch').mockReturnValue(answer(201, { id: 7 }));
  await expect(api('/orders', { method: 'POST', body: { name: 'Cake' } })).resolves.toEqual({ id: 7 });
  const [url, init] = fetch.mock.calls[0];
  expect(url).toBe('/api/orders');
  expect(init.method).toBe('POST');
  expect(init.headers['Content-Type']).toBe('application/json');
  expect(init.body).toBe('{"name":"Cake"}');
});

test("an error is the API's own sentence", async () => {
  vi.spyOn(globalThis, 'fetch').mockReturnValue(answer(409, { error: 'That time is taken.' }));
  const err = await api('/bookings', { method: 'POST', body: {} }).catch((e) => e);
  expect(err).toBeInstanceOf(ApiError);
  expect(err.status).toBe(409);
  expect(err.message).toBe('That time is taken.');
});

test('an error with no sentence still says something', async () => {
  vi.spyOn(globalThis, 'fetch').mockReturnValue(answer(502, '<html>Bad gateway</html>', { json: false }));
  const err = await api('/orders').catch((e) => e);
  expect(err.status).toBe(502);
  expect(err.message).toMatch(/502/);
});

test('a network failure is an ApiError too', async () => {
  vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('Failed to fetch'));
  const err = await api('/orders').catch((e) => e);
  expect(err).toBeInstanceOf(ApiError);
  expect(err.status).toBe(0);
});

test('an admin call sends the PIN', async () => {
  const fetch = vi.spyOn(globalThis, 'fetch').mockReturnValue(answer(204, null, { json: false }));
  setAdminPIN('246810');
  await expect(api('/admin/check', { admin: true })).resolves.toBeNull();
  expect(fetch.mock.calls[0][1].headers['X-Admin-PIN']).toBe('246810');
});
