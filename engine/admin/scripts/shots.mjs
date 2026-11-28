// Screenshots of the admin on the mock server, at a phone's width and a
// desktop's: node scripts/shots.mjs <out-dir> [base-url]
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
let playwright;
try {
  playwright = require('playwright');
} catch {
  playwright = require('/opt/node22/lib/node_modules/playwright');
}

const out = process.argv[2] || 'shots';
const base = process.argv[3] || 'http://localhost:8090';
const only = process.argv[4];

const pages = [
  ['owner-home', 'owner', '/admin/'],
  ['owner-orders', 'owner', '/admin/c/orders'],
  ['owner-order', 'owner', '/admin/c/orders/6'],
  ['owner-order-packed', 'owner', '/admin/c/orders/4'],
  ['owner-products', 'owner', '/admin/c/products'],
  ['owner-product-new', 'owner', '/admin/c/products/new'],
  ['owner-shop-edit', 'owner', '/admin/c/shops/shop-tanya/edit'],
  ['owner-dashboard', 'owner', '/admin/r/dashboard'],
  ['owner-export', 'owner', '/admin/x/orders'],
  ['owner-business', 'owner', '/admin/c/business'],
  ['shopkeeper-shop-edit', 'shopkeeper', '/admin/c/shops/shop-tanya/edit'],
  ['shopkeeper-orders', 'shopkeeper', '/admin/c/orders?tab=progress'],
  ['signin', 'out', '/admin/'],
];

const sizes = [
  ['phone', { width: 360, height: 780 }, 3],
  ['desktop', { width: 1366, height: 860 }, 1],
];

const browser = await playwright.chromium.launch({ channel: 'chrome' });
for (const [label, viewport, scale] of sizes) {
  for (const [name, who, path] of pages) {
    if (only && !name.includes(only)) continue;
    const ctx = await browser.newContext({ viewport, deviceScaleFactor: scale, colorScheme: process.env.SCHEME || 'light' });
    const page = await ctx.newPage();
    await page.goto(`${base}/admin/?as=${who}`);
    await page.waitForTimeout(150);
    await page.goto(base + path);
    await page.waitForLoadState('networkidle');
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${out}/${label}-${name}.png`, fullPage: true });
    await ctx.close();
  }
}
await browser.close();
console.log('done');
