// RAK's web API (docs/plans/rak-platform.md, C4). The shapes are the backend's
// store types (rak/api/internal/store/store.go) as JSON.

import { ApiError, isAbort, request, send } from './client.js';
import { readEventStream } from './sse.js';

const p = (id) => encodeURIComponent(id);

// --- Sign-in -----------------------------------------------------------------

/** @returns {Promise<{google: boolean, dev_login: boolean}>} */
export async function getAuthConfig() {
  const body = await request('/api/auth/config');
  return { google: Boolean(body?.google), dev_login: Boolean(body?.dev_login) };
}

/** Where Google's sign-in starts; a full-page navigation, never fetch. */
export function googleStartURL(next) {
  return `/api/auth/google/start?next=${encodeURIComponent(next)}`;
}

export async function devLogin(email, name) {
  const body = await request('/api/auth/dev-login', { method: 'POST', body: { email, name } });
  return body?.user ?? null;
}

export async function logout() {
  await request('/api/auth/logout', { method: 'POST' });
}

/** The person signed in, or null: a 401 here is an answer, not a redirect. */
export async function getMe() {
  try {
    const body = await request('/api/me', { allow401: true });
    return body?.user ?? null;
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) return null;
    throw err;
  }
}

// --- Projects ----------------------------------------------------------------

export async function listProjects() {
  const body = await request('/api/projects');
  return body?.projects ?? [];
}

export async function createProject(name) {
  const body = await request('/api/projects', { method: 'POST', body: { name } });
  return body?.project;
}

/**
 * A project, its newest spec and change, and its builds. `gallery` is said
 * once it is live: whether it is in RAK's gallery ({shown}).
 * @returns {Promise<{project: object, spec?: object, change?: object, build?: object, builds: object[], gallery: {shown: boolean} | null}>}
 */
export async function getProject(id) {
  const body = await request(`/api/projects/${p(id)}`);
  return {
    project: body?.project,
    spec: body?.spec ?? null,
    change: body?.change ?? null,
    build: body?.build ?? null,
    builds: Array.isArray(body?.builds) ? body.builds : [],
    gallery: body?.gallery && typeof body.gallery === 'object' ? { shown: Boolean(body.gallery.shown) } : null,
    // A first build that stopped part-way: {step, steps}, the step Try again goes on from.
    firstBuildResume: body?.first_build_resume && typeof body.first_build_resume === 'object' ? body.first_build_resume : null,
  };
}

export async function getMessages(id) {
  const body = await request(`/api/projects/${p(id)}/messages`);
  return body?.messages ?? [];
}

/**
 * The messages kept after a message (its ID), oldest first, of a kind alone
 * where one is named: how the page reads the notices RAK writes while it
 * shows the project. `more` says there are more after the last.
 * @returns {Promise<{messages: object[], more: boolean}>}
 */
export async function getMessagesAfter(id, after, { kind } = {}) {
  const q = new URLSearchParams({ after: String(Math.max(0, Number(after) || 0)) });
  if (kind) q.set('kind', kind);
  const body = await request(`/api/projects/${p(id)}/messages?${q}`);
  return { messages: Array.isArray(body?.messages) ? body.messages : [], more: Boolean(body?.more) };
}

/**
 * Build with this design: the spec accepted with a design card of the chat
 * (its message ID), and its build queued or the background build given it.
 * @returns {Promise<object>} the build
 */
export async function buildWithDesign(projectId, specId, designId) {
  const body = await request(`/api/projects/${p(projectId)}/build`, {
    method: 'POST',
    body: { spec_id: specId, design_id: designId },
  });
  return body?.build;
}

/**
 * Build with this design, for a live app's new look: the design card (its
 * message ID) is the open redesign's, and the planner is then asked for the
 * change that builds it (api/internal/web/redesign.go).
 * @returns {Promise<object>} the redesign
 */
export async function pickRedesignDesign(projectId, designId) {
  const body = await request(`/api/projects/${p(projectId)}/redesign/design`, {
    method: 'POST',
    body: { design_id: designId },
  });
  return body?.redesign ?? null;
}

/**
 * The app's look now ({palette, design}), its redesigns newest first, the
 * one open (null for none), and whether it can be redesigned (it is live).
 * @returns {Promise<{look: object, redesigns: object[], open: object | null, canRedesign: boolean}>}
 */
export async function getDesign(projectId, { signal } = {}) {
  const body = await request(`/api/projects/${p(projectId)}/design`, { signal });
  return {
    look: body?.look ?? { palette: null, design: null },
    redesigns: Array.isArray(body?.redesigns) ? body.redesigns : [],
    open: body?.open ?? null,
    canRedesign: Boolean(body?.can_redesign),
  };
}

/**
 * Accepts a change. With no build running its build starts ({build}); while
 * one runs the change waits for it ({change, waitsFor}), and runs next.
 * @returns {Promise<{build: object | null, change: object | null, waitsFor: object | null}>}
 */
export async function acceptChange(projectId, changeId) {
  const body = await request(`/api/projects/${p(projectId)}/changes/${p(changeId)}/accept`, { method: 'POST' });
  return { build: body?.build ?? null, change: body?.change ?? null, waitsFor: body?.waits_for ?? null };
}

/**
 * A failed change plan builds its failed step again: its build starts
 * ({build}), and the plan reads accepted again ({change}). Refused (409)
 * while another build runs, and (402) for credits.
 * @returns {Promise<{build: object | null, change: object | null}>}
 */
export async function resumeChange(projectId, changeId) {
  const body = await request(`/api/projects/${p(projectId)}/changes/${p(changeId)}/resume`, { method: 'POST' });
  return { build: body?.build ?? null, change: body?.change ?? null };
}

/**
 * A first build that stopped part-way (the project's first_build_resume) is
 * built again from its first step not live: its build starts ({build}).
 * Refused (409) while a build is queued or running (build_running) or where
 * nothing stopped (nothing_to_resume), and (402) for credits.
 * @returns {Promise<{build: object | null}>}
 */
export async function resumeBuild(projectId) {
  const body = await request(`/api/projects/${p(projectId)}/build/resume`, { method: 'POST' });
  return { build: body?.build ?? null };
}

/**
 * The project's change plans, newest first, each with its steps' progress:
 * what has been built since the app went live (docs/plans/change-plans.md).
 * @returns {Promise<object[]>}
 */
export async function listChanges(projectId) {
  const body = await request(`/api/projects/${p(projectId)}/changes`);
  const list = Array.isArray(body) ? body : body?.changes;
  return Array.isArray(list) ? list.filter((c) => c && typeof c === 'object') : [];
}

/** Where a design card's page is, for an iframe: the api serves it sandboxed. */
export function designURL(projectId, messageId) {
  return `/api/projects/${p(projectId)}/designs/${p(messageId)}`;
}

/** A Pro preview as the api answers it, or null for none. */
function proPreviewOf(preview) {
  if (!preview || typeof preview !== 'object') return null;
  return {
    status: typeof preview.status === 'string' ? preview.status : 'failed',
    wanted: Number(preview.wanted) || 0,
    palette: preview.palette ?? null,
    designs: Array.isArray(preview.designs) ? preview.designs : [],
  };
}

/**
 * The project's Pro preview: two designs of a live Free app's home screen by
 * the Pro planner, in the palette it was built with, shown locked (never
 * built with), made only when its customer asks (makeProPreview). `preview`
 * is null for a project with none; its status is making, ready or failed,
 * and each design is {index, name, idea, palette, preview: 'pro', locked:
 * true, has_html}. `canMake` says the customer may ask for one now.
 * @returns {Promise<{preview: {status: string, wanted: number, palette: object, designs: object[]} | null, canMake: boolean}>}
 */
export async function getProPreview(projectId) {
  const body = await request(`/api/projects/${p(projectId)}/pro-preview`);
  return { preview: proPreviewOf(body?.preview), canMake: body?.can_make === true };
}

/**
 * Asks for the project's Pro preview: the api starts making it and answers
 * it making (or the one it has already); a project that cannot have one is
 * refused with a 409 and the reason's code.
 * @returns {Promise<{status: string, wanted: number, palette: object, designs: object[]} | null>}
 */
export async function makeProPreview(projectId) {
  const body = await request(`/api/projects/${p(projectId)}/pro-preview`, { method: 'POST' });
  return proPreviewOf(body?.preview);
}

/** Where a design of the project's Pro preview is, for an iframe, by its place (from 0). */
export function proPreviewDesignURL(projectId, index) {
  return `/api/projects/${p(projectId)}/pro-preview/designs/${p(index)}`;
}

/**
 * A build's events after an event (its ID), and its live view: the lines of
 * its live feed after `activityAfter` (the newest of them where none is
 * named), each {id, at, step, words, done}; how long a step takes here
 * (pace: {step_seconds, step_started_at}, either absent where not known);
 * the project's live address, and whether the app there lets this page show
 * it in a frame.
 * @returns {Promise<{build: object, events: object[], activity: object[], pace: object, liveURL: string, liveFrame: boolean}>}
 */
export async function getBuildEvents(projectId, buildId, after = 0, { activityAfter = 0 } = {}) {
  const q = new URLSearchParams({ after: String(after) });
  if (Number(activityAfter) > 0) q.set('activity_after', String(activityAfter));
  const body = await request(`/api/projects/${p(projectId)}/builds/${p(buildId)}/events?${q}`);
  return {
    build: body?.build,
    events: Array.isArray(body?.events) ? body.events : [],
    activity: Array.isArray(body?.activity) ? body.activity : [],
    pace: body?.pace && typeof body.pace === 'object' ? body.pace : {},
    liveURL: typeof body?.live_url === 'string' ? body.live_url : '',
    liveFrame: Boolean(body?.live_frame),
  };
}

// --- The chat ----------------------------------------------------------------

const EVENTS = new Set(['message', 'retry', 'text', 'tool', 'spec', 'change', 'card', 'build', 'credits', 'done', 'error']);

function nameOf(event, payload) {
  if (event.type !== 'message') return event.type;
  // An unnamed event is SSE's "message"; one whose JSON says its kind is that kind.
  const kind = payload && (payload.type ?? payload.kind);
  return typeof kind === 'string' && EVENTS.has(kind) ? kind : 'message';
}

/**
 * Posts to the conversation and reads the planner's answer as it is written.
 * The body is one of {text}, {answers}, {choose} (docs/plans/design-flow.md)
 * or {reference} (docs/plans/adapt-existing-app.md), or a FormData of an
 * upload (attachUpload).
 *
 * Events: message {message} the customer's message, saved; text {delta};
 * tool {tool, summary}; spec {spec}; change {change}; card {message} a card
 * the planner made, saved (a design without its HTML); build {build} the
 * background build a palette choice started; credits {balance,
 * balance_words} the customer's credits once the turn is charged, which may
 * come after done; done {message} the planner's, saved; error {code, message}.
 *
 * Resolves with {outcome: 'done' | 'error' | 'cut'}: 'cut' is a stream that
 * ended, or dropped, before it said done or error. A refusal before the stream
 * begins (429, 409, 401…) rejects with its ApiError; an abort rejects with the
 * AbortError.
 *
 * @param {string} projectId
 * @param {object} body
 * @param {{ onMessage?, onText?, onTool?, onSpec?, onChange?, onCard?, onBuild?, onCredits?, onDone?, onError? }} on
 * @param {{ signal?: AbortSignal }} [opts]
 */
/** A credits event's {balance, balance_words}, or null for one that says neither. */
function creditsOf(payload) {
  if (!payload || typeof payload !== 'object') return null;
  const balance = Number(payload.balance);
  const words = typeof payload.balance_words === 'string' ? payload.balance_words : '';
  if (!Number.isFinite(balance) && !words) return null;
  return { balance: Number.isFinite(balance) ? balance : Number(words), balance_words: words || (Math.floor(balance * 10) / 10).toFixed(1) };
}

async function streamAnswer(projectId, body, on = {}, opts = {}) {
  return streamEvents(`/api/projects/${p(projectId)}/messages`, body, on, opts);
}

/**
 * Posts body to path and reads the planner's answer it streams, as
 * streamAnswer does: the chat's messages, a retry of the last of them, and
 * an admin's retry for a customer. A retry's stream begins with retry
 * {retry, message, replaced} (onRetry): the retry, the customer's message
 * asked again, and the IDs of the messages of the answer it replaced.
 */
export async function streamEvents(path, body, on = {}, { signal } = {}) {
  const res = await send(path, {
    method: 'POST',
    body,
    accept: 'text/event-stream',
    signal,
  });
  const type = res.headers.get('Content-Type') || '';
  if (!type.includes('text/event-stream') || !res.body) {
    throw new ApiError('RAK answered in a way this page does not understand. Reload and try again.', {
      status: res.status,
      code: 'bad_stream',
    });
  }

  let outcome = null;
  const dispatch = (event) => {
    let payload = null;
    if (event.data) {
      try {
        payload = JSON.parse(event.data);
      } catch {
        payload = null;
      }
    }
    const name = nameOf(event, payload);
    // The turn is charged as its answer is done: what is left may follow done.
    if (name === 'credits') {
      const credits = creditsOf(payload);
      if (credits) on.onCredits?.(credits);
      return;
    }
    if (outcome) return;
    switch (name) {
      case 'message':
        if (payload?.message) on.onMessage?.(payload.message);
        break;
      case 'retry':
        on.onRetry?.({
          retry: payload?.retry ?? null,
          message: payload?.message ?? null,
          replaced: Array.isArray(payload?.replaced) ? payload.replaced.filter((id) => typeof id === 'number') : [],
        });
        break;
      case 'text': {
        let delta = '';
        if (payload && typeof payload === 'object' && typeof payload.delta === 'string') delta = payload.delta;
        else if (typeof payload === 'string') delta = payload;
        else if (payload === null) delta = event.data; // not JSON: the words themselves
        if (delta) on.onText?.(delta);
        break;
      }
      case 'tool':
        on.onTool?.({ tool: payload?.tool ?? '', summary: payload?.summary ?? '' });
        break;
      case 'spec':
        if (payload?.spec) on.onSpec?.(payload.spec);
        break;
      case 'change':
        if (payload?.change) on.onChange?.(payload.change);
        break;
      case 'card':
        if (payload?.message) on.onCard?.(payload.message);
        break;
      case 'build':
        if (payload?.build) on.onBuild?.(payload.build);
        break;
      case 'done':
        outcome = 'done';
        on.onDone?.(payload?.message ?? null);
        break;
      case 'error':
        outcome = 'error';
        on.onError?.({
          code: payload?.code ?? 'error',
          message: payload?.message || 'The planner ran into a problem.',
        });
        break;
      default:
        break;
    }
  };

  try {
    await readEventStream(res.body, dispatch);
  } catch (err) {
    if (isAbort(err) || signal?.aborted) throw err;
    // The connection dropped mid-answer: the same as a stream that just ended.
  }
  return { outcome: outcome ?? 'cut' };
}

/**
 * Sends the customer's words, and streams the answer (streamAnswer). `images`
 * are the IDs of images uploaded for it (uploadImage), which it carries; the
 * words may be empty where it carries some.
 */
export function sendMessage(projectId, text, on, opts, images = []) {
  const body = { text };
  if (images?.length) body.images = images;
  return streamAnswer(projectId, body, on, opts);
}

// --- Retry (api/internal/web/retry.go) ---------------------------------------

/**
 * The project's last message as the chat shows its Retry, or null where the
 * customer has said nothing yet: {message_id, reply_id (0 where no answer
 * came), allowed, code, reason (why not, in words)}. A read that fails is
 * null: the chat offers no Retry then.
 */
export async function getRetry(projectId, { signal } = {}) {
  const body = await request(`/api/projects/${p(projectId)}/retry`, { signal });
  const r = body?.retry;
  if (!r || typeof r !== 'object' || typeof r.message_id !== 'number') return null;
  return {
    message_id: r.message_id,
    reply_id: typeof r.reply_id === 'number' ? r.reply_id : 0,
    allowed: Boolean(r.allowed),
    code: typeof r.code === 'string' ? r.code : '',
    reason: typeof r.reason === 'string' ? r.reason : '',
  };
}

/**
 * Asks the planner again for its answer to the customer's last message
 * (messageId, which must be the last), and streams the new answer as a
 * message's streams, after retry (onRetry). It costs what a message costs.
 * A refusal before the stream (answering, retry_running, answer_building,
 * answer_built, not_last, 402, 429…) rejects with its ApiError.
 */
export function retryLastMessage(projectId, messageId, on, opts) {
  return streamEvents(`/api/projects/${p(projectId)}/messages/retry`, { message_id: messageId }, on, opts);
}

// --- Images in the chat (api/internal/web/chat_images.go) --------------------

/** The largest image RAK takes, before it is made smaller (web.MaxImageUpload). */
export const MAX_IMAGE_BYTES = 10 * 1024 * 1024;
/** The most images one message carries (store.MaxImagesPerMessage). */
export const MAX_IMAGES = 4;

/**
 * Uploads one image for the project's next message. RAK reads it by what it
 * is, writes it again smaller with nothing of its file but its pixels (no
 * location), and answers it: {id, name, width, height, url, thumb_url,
 * sent}. One RAK cannot take is refused with its ApiError (not_an_image,
 * image_too_large, images_rate_limited, images_full).
 * @param {File|Blob} file
 */
export async function uploadImage(projectId, file, { signal } = {}) {
  const form = new FormData();
  form.append('file', file, file.name || 'image.jpg');
  const body = await request(`/api/projects/${p(projectId)}/images`, { method: 'POST', body: form, signal });
  return body?.image ?? null;
}

/** An image's address, or its thumbnail's. */
export function imageURL(projectId, imageId, { thumb = false } = {}) {
  return `/api/projects/${p(projectId)}/images/${p(imageId)}${thumb ? '?size=thumb' : ''}`;
}

/**
 * The app's walkthrough: every screen, how to reach it and what it does, with
 * a picture of each (api/internal/web/walkthrough.go). null before it has one:
 * it comes with the app's next change. Each screen's image_url and thumb_url
 * are its picture's, owner's alone.
 */
export async function getWalkthrough(projectId, { signal } = {}) {
  const body = await request(`/api/projects/${p(projectId)}/walkthrough`, { signal });
  return body?.walkthrough ?? null;
}

/** A walkthrough picture's address by its ID (a live note's screens carry it), or its thumbnail's. */
export function walkthroughImageURL(projectId, imageId, { thumb = false } = {}) {
  return `/api/projects/${p(projectId)}/walkthrough/images/${p(imageId)}${thumb ? '?size=thumb' : ''}`;
}

/** The project's images that were sent, each with what it is in the app (asset_use, asset_url, in_app). */
export async function listImages(projectId, { signal } = {}) {
  const body = await request(`/api/projects/${p(projectId)}/images`, { signal });
  return Array.isArray(body?.images) ? body.images : [];
}

/**
 * Sends the answers to a questions card, and streams the answer. Every
 * question is sent: a skipped one with no choices and no "other".
 * @param {number} messageId the questions card's message
 * @param {Array<{question_id: string, choices: string[], other: string}>} answers
 */
export function sendAnswers(projectId, messageId, answers, on, opts) {
  return streamAnswer(projectId, { answers: { message_id: messageId, answers } }, on, opts);
}

/**
 * Attaches an existing app's GitHub repository, for the planner to adapt
 * its features (docs/plans/adapt-existing-app.md), and streams the answer.
 * A private one is read with `token`, a read-only token the customer made
 * for it, which RAK uses for that one read and keeps nowhere. RAK reads the
 * repository before the planner is asked: one it cannot read is refused
 * before the stream begins, with its ApiError (invalid_reference,
 * reference_refused, reference_not_found, reference_token_refused,
 * reference_token_no_access, reference_empty or reference_unavailable).
 * @param {{url: string, note?: string, token?: string}} reference
 */
export function attachReference(projectId, { url, note = '', token = '' }, on, opts) {
  const reference = { url, note };
  if (token) reference.token = token;
  return streamAnswer(projectId, { reference }, on, opts);
}

/** The largest .zip RAK reads, as the api takes it (reference.MaxUploadBytes). */
export const MAX_UPLOAD_BYTES = 20 * 1024 * 1024;

/**
 * Uploads a .zip of an existing app's code, for the planner to adapt its
 * features, for a customer who would rather not connect GitHub, and streams
 * the answer. RAK reads it in memory and keeps it nowhere; one it cannot read
 * is refused before the stream begins, with its ApiError (invalid_reference,
 * reference_too_large, reference_empty, reference_busy or
 * reference_unavailable).
 * @param {{file: File, note?: string}} upload
 */
export function attachUpload(projectId, { file, note = '' }, on, opts) {
  const form = new FormData();
  form.append('file', file, file.name);
  if (note) form.append('note', note);
  return streamAnswer(projectId, form, on, opts);
}

/**
 * Chooses a palette of a palettes card, and streams the answer: the
 * background build's `build`, then the planner's designs as `card`s.
 * @param {number} messageId the palettes card's message
 * @param {number} index the palette's place in it, from 0
 */
export function choosePalette(projectId, messageId, index, on, opts) {
  return streamAnswer(projectId, { choose: { message_id: messageId, index } }, on, opts);
}

// --- Plans and credits (docs/plans/plans-and-credits.md, Web API) -------------

/**
 * Every plan and what is for sale, for the pricing page: public.
 * @returns {Promise<{plans: object[], products: object[], gst_percent: number, payments_ready: boolean}>}
 */
export async function getPlans() {
  const body = await request('/api/plans');
  return {
    plans: Array.isArray(body?.plans) ? body.plans : [],
    products: Array.isArray(body?.products) ? body.products : [],
    gst_percent: Number(body?.gst_percent) || 0,
    payments_ready: Boolean(body?.payments_ready),
  };
}

/** The signed-in customer's plan, credits and newest charges (GET /api/account). */
export async function getAccount() {
  return request('/api/account');
}

/**
 * Makes the payment gateway's order for a product.
 * @returns {Promise<{order_id: string, key_id: string, amount_paise: number, currency: string, name: string, description: string, prefill: object}>}
 */
export async function startCheckout(product) {
  return request('/api/billing/checkout', { method: 'POST', body: { product } });
}

/**
 * Hands RAK what the gateway's checkout returned, to be checked; answers the
 * account as it is once paid.
 */
export async function verifyPayment({ orderID, paymentID, signature }) {
  const body = await request('/api/billing/verify', {
    method: 'POST',
    body: { order_id: orderID, payment_id: paymentID, signature },
  });
  return body?.account ?? null;
}

// --- Test phone numbers ---------------------------------------------------------

/** @returns {Promise<{numbers: Array<{phone: string, created_at: string}>, max: number, phone_codes: boolean}>} */
export async function listTestNumbers(projectId) {
  const body = await request(`/api/projects/${p(projectId)}/test-numbers`);
  return {
    numbers: Array.isArray(body?.numbers) ? body.numbers : [],
    max: Number(body?.max) || 0,
    phone_codes: Boolean(body?.phone_codes),
  };
}

/**
 * Adds a test number. Without a code RAK picks one; either way the answer's
 * code is shown this once.
 * @returns {Promise<{phone: string, code: string, created_at: string}>}
 */
export async function addTestNumber(projectId, phone, code) {
  const body = { phone };
  if (code) body.code = code;
  return request(`/api/projects/${p(projectId)}/test-numbers`, { method: 'POST', body });
}

export async function removeTestNumber(projectId, phone) {
  await request(`/api/projects/${p(projectId)}/test-numbers/${p(phone)}`, { method: 'DELETE' });
}

// --- Admin ----------------------------------------------------------------------

/** Every account, for an admin; any one else is answered 404. */
export async function getAdminAccounts() {
  const body = await request('/api/admin/accounts');
  return Array.isArray(body?.accounts) ? body.accounts : [];
}

/** Gives an account a plan for `days` days (0 for Free). */
export async function giveAdminPlan(userId, plan, days) {
  return request(`/api/admin/accounts/${p(userId)}/plan`, { method: 'POST', body: { plan, days } });
}

/** Gives (positive) or takes (negative) credits, with a note the customer reads. */
export async function giveAdminCredits(userId, credits, note) {
  return request(`/api/admin/accounts/${p(userId)}/credits`, { method: 'POST', body: { credits, note } });
}

// --- Built with RAK (docs/plans/live-build/R5.md) -------------------------------

/**
 * A page of RAK's gallery of what it has built, for anyone: the newest live
 * apps first, featured ones before the rest, `limit` of them (24 at most),
 * after `cursor`. `next` is the cursor of the page after, null at the end.
 * @returns {Promise<{apps: Array<{slug: string, name: string, description: string, live_url: string, live_at: string, has_preview: boolean, featured: boolean}>, next: string | null, total: number}>}
 */
export async function getGallery({ cursor, limit, signal } = {}) {
  const q = new URLSearchParams();
  if (cursor) q.set('cursor', cursor);
  if (limit) q.set('limit', String(limit));
  const qs = q.toString();
  const body = await request(`/api/showcase${qs ? `?${qs}` : ''}`, { signal });
  return {
    apps: Array.isArray(body?.apps) ? body.apps : [],
    next: typeof body?.next === 'string' && body.next ? body.next : null,
    total: Number(body?.total) || 0,
  };
}

/** Where a gallery app's design is served, for its card's sandboxed frame. */
export function galleryPreviewURL(slug) {
  return `/api/showcase/${p(slug)}/preview`;
}

/** Every live app, on every plan, with whether it is shown: for an admin. */
export async function getAdminGallery() {
  const body = await request('/api/admin/gallery');
  return Array.isArray(body?.apps) ? body.apps : [];
}

/** Hides an app from the gallery, or shows it again; answers its row as it is now. */
export async function setGalleryHidden(projectId, hidden) {
  const body = await request(`/api/admin/projects/${p(projectId)}/gallery`, { method: 'POST', body: { hidden } });
  return body?.app ?? null;
}

/**
 * Features an app in the gallery, whatever its owner's plan, or stops
 * featuring it; answers its row as it is now. A hide wins over a feature.
 */
export async function setGalleryFeatured(projectId, featured) {
  const body = await request(`/api/admin/projects/${p(projectId)}/gallery/featured`, { method: 'POST', body: { featured } });
  return body?.app ?? null;
}
