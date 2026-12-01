import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { APPS, appURL, currentApp } from './apps.js';

// The apps as a project of three apps' apps.json lists them: the main app is
// none of them.
vi.mock('./apps.json', () => ({
  default: {
    apps: [
      { name: 'partner', title: 'Partner app', for: 'Shopkeepers list their stock.', url: 'https://partner-shop.prod.example' },
      { name: 'rider', title: 'Riders', for: 'Riders take orders to customers.', url: '' },
    ],
  },
}));

// A location as the page has it.
function at(url) {
  const u = new URL(url);
  return { hostname: u.hostname, search: u.search };
}

beforeEach(() => window.sessionStorage.clear());
afterEach(() => window.sessionStorage.clear());

test('the apps are apps.json\'s', () => {
  expect(APPS.map((a) => a.name)).toEqual(['partner', 'rider']);
});

test("an app's own address is that app", () => {
  expect(currentApp(at('https://partner-shop.prod.example/'))?.name).toBe('partner');
  expect(currentApp(at('https://PARTNER-shop.prod.example/orders'))?.name).toBe('partner');
  expect(currentApp(at('https://rider-shop.prod.example/'))?.title).toBe('Riders');
});

test("the main app's address, and one of no app, are the main app", () => {
  expect(currentApp(at('https://web-shop.prod.example/'))).toBeNull();
  expect(currentApp(at('https://partners-shop.prod.example/'))).toBeNull();
  expect(currentApp(at('http://localhost:5173/'))).toBeNull();
});

test('?app= wins, and is kept for the tab', () => {
  expect(currentApp(at('https://web-shop.prod.example/?app=rider'))?.name).toBe('rider');
  // The pages after it stay in that app, whatever the address.
  expect(currentApp(at('https://web-shop.prod.example/orders'))?.name).toBe('rider');
  expect(currentApp(at('https://partner-shop.prod.example/?app=rider'))?.name).toBe('rider');
});

test('?app=main, or ?app= alone, goes back to the main app', () => {
  currentApp(at('https://web-shop.prod.example/?app=partner'));
  expect(currentApp(at('https://web-shop.prod.example/?app=main'))).toBeNull();
  expect(currentApp(at('https://web-shop.prod.example/'))).toBeNull();
  currentApp(at('https://web-shop.prod.example/?app=partner'));
  expect(currentApp(at('https://web-shop.prod.example/?app='))).toBeNull();
  expect(currentApp(at('https://web-shop.prod.example/'))).toBeNull();
});

test('a name of no app is passed over', () => {
  expect(currentApp(at('https://web-shop.prod.example/?app=ghost'))).toBeNull();
  expect(currentApp(at('https://partner-shop.prod.example/?app=ghost'))?.name).toBe('partner');
});

test('storage that refuses keeps the choice for the page alone', () => {
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw new DOMException('denied', 'SecurityError');
  });
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
    throw new DOMException('denied', 'SecurityError');
  });
  expect(currentApp(at('https://web-shop.prod.example/?app=partner'))?.name).toBe('partner');
  expect(currentApp(at('https://web-shop.prod.example/'))).toBeNull();
});

test("an app's address, or null where it has none yet", () => {
  expect(appURL('partner')).toBe('https://partner-shop.prod.example');
  expect(appURL('rider')).toBeNull();
  expect(appURL('ghost')).toBeNull();
});

test('the page is read where no location is given', () => {
  expect(currentApp()).toBeNull();
});

test("the repository's apps.json is a list of apps", async () => {
  const real = await vi.importActual('./apps.json');
  expect(Array.isArray(real.default.apps)).toBe(true);
  for (const a of real.default.apps) expect(typeof a.name).toBe('string');
});

test("an app's own domain is that app, the main app's own domain the main app", async () => {
  const { appOfDomain } = await import('./apps.js');
  const domains = { 'shop.example.com': '', 'partners.example.com': 'partner', 'old.example.com': 'gone' };
  expect(appOfDomain('partners.example.com', domains)?.name).toBe('partner');
  expect(appOfDomain('PARTNERS.example.com.', domains)?.name).toBe('partner');
  // The main app's own domain, though its first word were an app's name.
  expect(appOfDomain('shop.example.com', domains)).toBeNull();
  // An app no longer there is the main app.
  expect(appOfDomain('old.example.com', domains)).toBeNull();
  // A host that is no app's own domain says nothing.
  expect(appOfDomain('partner-shop.prod.example', domains)).toBeUndefined();
  expect(appOfDomain('', domains)).toBeUndefined();
});

test("the repository's own domains, where it has any, each name an app", async () => {
  const { DOMAINS } = await import('./apps.js');
  for (const [domain, name] of Object.entries(DOMAINS)) {
    expect(domain).toBe(domain.toLowerCase());
    expect(typeof name).toBe('string');
  }
});
