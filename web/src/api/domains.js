// A live app's own domains: the card on the project's page adds one to one of
// the project's apps, says the DNS record to set at the domain's provider,
// follows it until it is live, and removes it. The routes are the signed-in
// owner's project only; the admin console reads any project's.

import { request } from './client.js';

const p = (id) => encodeURIComponent(id);

/** What a domain's state is called, and its badge's tone. */
export const DOMAIN_STATES = {
  dns: { label: 'Waiting for DNS', tone: 'neutral' },
  issuing: { label: 'Issuing certificate', tone: 'progress' },
  connecting: { label: 'Adding to your app', tone: 'progress' },
  live: { label: 'Live', tone: 'ok' },
  failed: { label: 'Failed', tone: 'err' },
  removing: { label: 'Removing', tone: 'progress' },
  detached: { label: 'Off the app, on Inframan', tone: 'neutral' },
};

/** The states a domain moves along in, which the card polls while it shows one. */
export const PENDING_STATES = new Set(['dns', 'issuing', 'connecting', 'removing']);

const str = (v) => (typeof v === 'string' ? v : '');

/**
 * One of the project's domains as the card reads it.
 * @returns {{id: string, app: string, domain: string, state: string, error: string, url: string, liveAt: string, checkedAt: string, createdAt: string, projectId: string, projectName: string, projectSlug: string}}
 */
export function domainOf(d) {
  return {
    id: str(d?.id),
    app: str(d?.app),
    domain: str(d?.domain),
    state: DOMAIN_STATES[d?.state] ? d.state : 'dns',
    error: str(d?.error),
    url: str(d?.url),
    liveAt: str(d?.live_at),
    checkedAt: str(d?.checked_at),
    createdAt: str(d?.created_at),
    projectId: str(d?.project_id),
    projectName: str(d?.project_name),
    projectSlug: str(d?.project_slug),
  };
}

/**
 * The api's card as the page reads it: whether a domain can be added (and
 * why not: `plan`, `not_live` or `not_set_up`; for `plan` the plan that has
 * it), the DNS record to set, the project's apps (the main app first, `name`
 * '') and its domains.
 */
export function domainsOf(body) {
  const v = body?.domains && typeof body.domains === 'object' && !Array.isArray(body.domains) ? body.domains : {};
  const record =
    v.record && typeof v.record === 'object' && ['A', 'CNAME'].includes(v.record.type)
      ? { type: v.record.type, values: (Array.isArray(v.record.values) ? v.record.values : []).filter((x) => typeof x === 'string' && x) }
      : null;
  return {
    available: v.available === true,
    reason: str(v.reason),
    plan: str(v.plan),
    planName: str(v.plan_name),
    maxPerApp: Number(v.max_per_app) || 0,
    record: record && record.values.length ? record : null,
    recordError: str(v.record_error),
    apps: (Array.isArray(v.apps) ? v.apps : []).map((a) => ({ name: str(a?.name), title: str(a?.title), url: str(a?.url) })),
    domains: (Array.isArray(v.domains) ? v.domains : []).map(domainOf),
  };
}

export async function getDomains(projectId, { signal } = {}) {
  return domainsOf(await request(`/api/projects/${p(projectId)}/domains`, { signal }));
}

/** Adds domain to the project's app ('' its main app); the card as it is then, and the domain added. */
export async function addDomain(projectId, app, domain) {
  const body = await request(`/api/projects/${p(projectId)}/domains`, { method: 'POST', body: { app, domain } });
  return { ...domainsOf(body), added: domainOf(body?.domain) };
}

export async function checkDomain(projectId, domainId) {
  return domainsOf(await request(`/api/projects/${p(projectId)}/domains/${p(domainId)}/check`, { method: 'POST' }));
}

export async function retryDomain(projectId, domainId) {
  return domainsOf(await request(`/api/projects/${p(projectId)}/domains/${p(domainId)}/retry`, { method: 'POST' }));
}

export async function removeDomain(projectId, domainId) {
  return domainsOf(await request(`/api/projects/${p(projectId)}/domains/${p(domainId)}`, { method: 'DELETE' }));
}

/** An admin's view of a project's domains: every one, those taken off its app and left on Inframan too. */
export async function getAdminDomains(projectId) {
  const body = await request(`/api/admin/projects/${p(projectId)}/domains`);
  return (Array.isArray(body?.all) ? body.all : []).map(domainOf);
}

/** Forgets a domain taken off its app, once Inframan has it no more (an admin's). */
export async function forgetDomain(domainId) {
  await request(`/api/admin/domains/${p(domainId)}/forget`, { method: 'POST' });
}

/** Why a typed domain is not one, or null; the api checks it again, and more. */
export function domainProblem(value) {
  let v = String(value ?? '').trim().toLowerCase();
  if (!v) return 'Type your domain, like shop.example.com.';
  v = v.replace(/^https?:\/\//, '').replace(/\/+$/, '').replace(/\.$/, '');
  if (/[/?#@\s]/.test(v)) return 'Type the domain alone, like shop.example.com.';
  if (!v.includes('.')) return 'Type the whole domain, with its ending, like shop.example.com.';
  if (!/^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/.test(v)) {
    return 'A domain is letters, digits, hyphens and dots, like shop.example.com.';
  }
  return null;
}
