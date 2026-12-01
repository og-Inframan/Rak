import { afterEach, describe, expect, it, vi } from 'vitest';
import { FREE, GO_LIVE, json, mockFetch } from '../test/helpers.jsx';
import { planLines } from '../lib/plans.js';
import { addDomain, domainOf, domainProblem, domainsOf, forgetDomain, getAdminDomains, getDomains, removeDomain } from './domains.js';

afterEach(() => vi.unstubAllGlobals());

describe('the own domains api', () => {
  it('reads the card as the api writes it, and leaves out what is no record', () => {
    const v = domainsOf({
      domains: {
        available: true,
        reason: '',
        max_per_app: 3,
        record: { type: 'A', values: ['34.100.1.2', '', 7] },
        apps: [{ name: '', title: 'Shop', url: 'https://web-shop.example' }],
        domains: [{ id: 'd1', app: '', domain: 'shop.in', state: 'live', url: 'https://shop.in', live_at: '2026-11-30T08:00:00Z' }],
      },
    });
    expect(v.available).toBe(true);
    expect(v.maxPerApp).toBe(3);
    expect(v.record).toEqual({ type: 'A', values: ['34.100.1.2'] });
    expect(v.domains[0]).toMatchObject({ id: 'd1', domain: 'shop.in', state: 'live', liveAt: '2026-11-30T08:00:00Z' });
    expect(domainsOf({ domains: { record: { type: 'TXT', values: ['x'] } } }).record).toBeNull();
    expect(domainsOf({ domains: { record: { type: 'A', values: [] } } }).record).toBeNull();
    expect(domainsOf(null)).toMatchObject({ available: false, domains: [], apps: [], record: null });
    expect(domainOf({ state: 'nonsense' }).state).toBe('dns');
  });

  it('calls the owner’s routes, and the admin’s', async () => {
    const card = { domains: { available: true, apps: [], domains: [] } };
    const { calls } = mockFetch({
      'GET /api/projects/p%201/domains': json(card),
      'POST /api/projects/p%201/domains': json({ ...card, domain: { id: 'd1', domain: 'shop.in', state: 'dns' } }, { status: 201 }),
      'DELETE /api/projects/p%201/domains/d1': json(card),
      'GET /api/admin/projects/p%201/domains': json({ ...card, all: [{ id: 'd9', domain: 'old.in', state: 'detached' }] }),
      'POST /api/admin/domains/d9/forget': json({ forgotten: true }),
    });
    expect((await getDomains('p 1')).available).toBe(true);
    expect((await addDomain('p 1', 'partner', 'shop.in')).added).toMatchObject({ id: 'd1', domain: 'shop.in' });
    expect(calls[1].body).toEqual({ app: 'partner', domain: 'shop.in' });
    await removeDomain('p 1', 'd1');
    expect(calls[2].method).toBe('DELETE');
    expect((await getAdminDomains('p 1'))[0]).toMatchObject({ id: 'd9', state: 'detached' });
    await forgetDomain('d9');
    expect(calls[4].headers.get('X-RAK')).toBe('1');
  });

  it('says what is wrong with a typed domain, and takes a whole address', () => {
    expect(domainProblem('')).toMatch(/Type your domain/);
    expect(domainProblem('shop')).toMatch(/with its ending/);
    expect(domainProblem('shop example.com')).toMatch(/domain alone/);
    expect(domainProblem('https://shop.example.com/menu')).toMatch(/domain alone/);
    expect(domainProblem('me@shop.com')).toMatch(/domain alone/);
    expect(domainProblem('-shop.example.com')).toMatch(/letters, digits, hyphens/);
    expect(domainProblem('shop.example.com')).toBeNull();
    expect(domainProblem(' https://Shop.Example.co.in/ ')).toBeNull();
    expect(domainProblem('xn--80ak6aa92e.com')).toBeNull();
  });

  it('a plan says it serves an app at its own domain where the api says so, once', () => {
    const free = { ...FREE, custom_domains: false };
    const goLive = { ...GO_LIVE, custom_domains: true };
    expect(planLines(free).lines).not.toContain('Your app at your own domain');
    expect(planLines(goLive, free).lines).toContain('Your app at your own domain');
    expect(planLines({ ...goLive, id: 'pro', name: 'Pro' }, goLive).lines).not.toContain('Your app at your own domain');
  });
});
