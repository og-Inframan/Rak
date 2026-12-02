// RAK's admin console, as its pages call it (api/internal/web/admin.go). Every
// route answers 404 to anyone but an admin. Lists are pages:
// {<rows>, page, limit, has_more, total?}.

import { request } from './client.js';
import { androidBuildOf, androidOf, appQuery } from './android.js';
import { streamEvents } from './rak.js';

const p = (id) => encodeURIComponent(id);

/** A query string of the values that are set, "" for none. */
export function queryOf(params = {}) {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== null && value !== '') q.set(key, String(value));
  }
  const s = q.toString();
  return s ? `?${s}` : '';
}

/** RAK's business in numbers for a period: today, 7d, 30d or all. */
export function getOverview(period, { signal } = {}) {
  return request(`/api/admin/overview${queryOf({ period })}`, { signal });
}

/** A page of accounts: {q, plan, since, sort, period, page, limit}. */
export function listAccounts(params = {}, { signal } = {}) {
  return request(`/api/admin/accounts${queryOf(params)}`, { signal });
}

/** One customer: their account, credits, ledger, payments, projects and audit. */
export function getPerson(userId, { signal } = {}) {
  return request(`/api/admin/accounts/${p(userId)}`, { signal });
}

/** A page of a customer's credit entries, newest first. */
export function getLedger(userId, page, { signal } = {}) {
  return request(`/api/admin/accounts/${p(userId)}/ledger${queryOf({ page })}`, { signal });
}

/** Gives a plan for `days` days (0 for Free), with why. */
export function givePlan(userId, plan, days, reason) {
  const body = { plan, days };
  if (reason) body.reason = reason;
  return request(`/api/admin/accounts/${p(userId)}/plan`, { method: 'POST', body });
}

/** Gives (positive) or takes (negative) credits: a note the customer reads, a reason they don't. */
export function giveCredits(userId, credits, note, reason) {
  const body = { credits, note };
  if (reason) body.reason = reason;
  return request(`/api/admin/accounts/${p(userId)}/credits`, { method: 'POST', body });
}

/** A page of projects: {q, state, plan, sort, period, page, limit}. */
export function listProjects(params = {}, { signal } = {}) {
  return request(`/api/admin/projects${queryOf(params)}`, { signal });
}

/** One project: its spec, builds, gallery and how much its conversation holds. */
export function getAdminProject(projectId, { signal } = {}) {
  return request(`/api/admin/projects/${p(projectId)}`, { signal });
}

/** A page of a project's builds, newest first. */
export function getProjectBuilds(projectId, page, { signal } = {}) {
  return request(`/api/admin/projects/${p(projectId)}/builds${queryOf({ page })}`, { signal });
}

/** A build's stages, as the orchestrator wrote them. */
export async function getBuildEvents(projectId, buildId) {
  const body = await request(`/api/admin/projects/${p(projectId)}/builds/${p(buildId)}/events`);
  return Array.isArray(body?.events) ? body.events : [];
}

/**
 * A project's conversation, for a reason that is kept in the audit log first:
 * {messages, cut, retries, retry}. A message a retry replaced is in its
 * place with replaced_at and replaced_by (the retry); retries are who asked
 * again, and when; retry is whether the last message may be asked again now
 * (null where the customer has said nothing).
 */
export function readConversation(projectId, reason) {
  return request(`/api/admin/projects/${p(projectId)}/conversation`, { method: 'POST', body: { reason } });
}

/**
 * Asks the planner again for its answer to the customer's last message, on
 * their behalf, for a reason the audit log keeps with who asked: RAK pays,
 * and the customer sees the answer as any other. Streams it as the chat's
 * answers stream (streamEvents); a refusal before the stream rejects.
 */
export function retryConversation(projectId, messageId, reason, on, opts) {
  return streamEvents(`/api/admin/projects/${p(projectId)}/conversation/retry`, { message_id: messageId, reason }, on, opts);
}

/**
 * The change the planner proposed and the customer has not accepted yet:
 * {change, plan, balance}, change null where there is none. balance is the
 * owner's credits left, which pay for it once accepted.
 */
export async function getPendingChange(projectId, { signal } = {}) {
  const body = await request(`/api/admin/projects/${p(projectId)}/changes/pending`, { signal });
  return { change: body?.change ?? null, plan: body?.plan ?? '', balance: Number(body?.balance) || 0 };
}

/**
 * Accepts the change on the customer's behalf, as their own accept does: the
 * same checks and refusals (rejected with the customer's ApiError), and the
 * customer's credits pay. Kept in the audit log; the chat says RAK support
 * accepted it. Resolves to {build, change, waitsFor, amended}.
 */
export async function acceptChangeForCustomer(projectId, changeId) {
  const body = await request(`/api/admin/projects/${p(projectId)}/changes/${p(changeId)}/accept`, { method: 'POST' });
  return {
    build: body?.build ?? null,
    change: body?.change ?? null,
    waitsFor: body?.waits_for ?? null,
    amended: body?.amended === true,
  };
}

/**
 * Tries the customer's stopped first build again from its first step not
 * live, as their own Try again from step N does: the same checks and
 * refusals (rejected with the customer's ApiError), and the customer's
 * credits pay. Kept in the audit log; the chat says RAK support started it.
 * Resolves to {build}.
 */
export async function resumeBuildForCustomer(projectId) {
  const body = await request(`/api/admin/projects/${p(projectId)}/build/resume`, { method: 'POST' });
  return { build: body?.build ?? null };
}

/** The builds running and queued, and a page of failures: {since: 1d|7d|30d, page}. */
export function listBuilds(params = {}, { signal } = {}) {
  return request(`/api/admin/builds${queryOf(params)}`, { signal });
}

/** A page of payments: {status, period, q, page}. */
export function listPayments(params = {}, { signal } = {}) {
  return request(`/api/admin/payments${queryOf(params)}`, { signal });
}

/** A page of the audit log: {action, user, project, page}. */
export function listAudit(params = {}, { signal } = {}) {
  return request(`/api/admin/audit${queryOf(params)}`, { signal });
}

/**
 * Asks for Go apps' moves onto rak-engine, with why (kept in the audit log
 * for each): the projects named, or, with none, every app still on Go. The
 * moves run one at a time; the answer is {moves}.
 */
export function moveToEngine(projectIds, reason) {
  const body = { reason };
  if (projectIds?.length) body.project_ids = projectIds;
  return request('/api/admin/migrations/engine', { method: 'POST', body });
}

/**
 * Brings the projects named to the template's builder instructions and tools
 * without a build, with why (kept in the audit log for each): the commit a
 * build makes before it runs. The answer is {refreshes}, each with its
 * project and state: committed (with its commit and files), up_to_date,
 * skipped or failed (with why).
 */
export function refreshBuilders(projectIds, reason) {
  return request('/api/admin/builders/refresh', { method: 'POST', body: { project_ids: projectIds, reason } });
}

/** A page of the moves onto rak-engine, newest first: {state, project_id, page}; with their counts and how many apps are on Go. */
export function listMoves(params = {}, { signal } = {}) {
  return request(`/api/admin/migrations/engine${queryOf(params)}`, { signal });
}

/** One move onto rak-engine, with its report. */
export function getMove(moveId, { signal } = {}) {
  return request(`/api/admin/migrations/engine/${p(moveId)}`, { signal });
}

/**
 * A live app's Android app as an admin builds it: what its owner's card
 * shows, whatever the owner's plan (`reason` not_live or not_set_up where it
 * cannot be made), its builds' files at the admin console's address. `app`
 * is one of the project's apps ('' its main app).
 */
export async function getAdminAndroid(projectId, { app = '', signal } = {}) {
  return androidOf(await request(`/api/admin/projects/${p(projectId)}/android${appQuery(app)}`, { signal }));
}

/**
 * Builds a live app's APK or AAB for its owner, kept in the audit log. The
 * first build of an app makes its signing key and fixes its package name.
 * @param {'apk' | 'aab'} kind
 */
export async function startAdminAndroidBuild(projectId, kind, { app = '' } = {}) {
  const body = await request(`/api/admin/projects/${p(projectId)}/android/builds${appQuery(app)}`, {
    method: 'POST',
    body: { kind },
  });
  return { app: androidOf(body), build: androidBuildOf(body?.build), started: body?.started === true };
}

/**
 * Asks RAK's investigator to find why something in a project's app is
 * broken (docs/plans/haiku-checker.md, mode 2): it runs the app's engine in
 * its own run with test people signed in, reproduces it, finds its cause and
 * reports it, changing nothing. RAK pays; the reason, if any, is kept in the
 * audit log. The answer is {investigation}, queued.
 */
export function startInvestigation(projectId, complaint, reason) {
  const body = { complaint };
  if (reason) body.reason = reason;
  return request(`/api/admin/projects/${p(projectId)}/investigations`, { method: 'POST', body });
}

/** A project's investigations, newest first: {investigations}. */
export function listInvestigations(projectId, { signal } = {}) {
  return request(`/api/admin/projects/${p(projectId)}/investigations`, { signal });
}

/** One investigation, with its report once there is one: {investigation}. */
export function getInvestigation(investigationId, { signal } = {}) {
  return request(`/api/admin/investigations/${p(investigationId)}`, { signal });
}

/**
 * A project's walkthrough as the admin console reads it: {walkthrough} (null
 * for none; its pictures at the console's routes), {run}, the newest run that
 * makes it (null for none: state running, done or failed with error), and
 * {refusal}, {code, message} where a run cannot start now (null where it can).
 */
export function getAdminWalkthrough(projectId, { signal } = {}) {
  return request(`/api/admin/projects/${p(projectId)}/walkthrough`, { signal });
}

/**
 * Starts a run of the project's builder that shoots every screen of every app
 * and makes the whole walkthrough, or makes it again, with why (kept in the
 * audit log). RAK pays. The answer is {run}, running.
 */
export function startWalkthrough(projectId, reason) {
  return request(`/api/admin/projects/${p(projectId)}/walkthrough`, { method: 'POST', body: { reason } });
}
