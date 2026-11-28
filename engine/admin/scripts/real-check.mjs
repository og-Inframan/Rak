// Drives the admin against a running rak-engine (ENGINE_TEST_AUTH=1) and
// says what it saw: node scripts/real-check.mjs <base> <out-dir>
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
let playwright;
try {
  playwright = require('playwright');
} catch {
  playwright = require('/opt/node22/lib/node_modules/playwright');
}
const base = process.argv[2] || 'http://localhost:8097';
const out = process.argv[3] || '.';
const OWNER = JSON.stringify({ email: 'owner@example.com', name: 'Owner' });
const KEEPER = JSON.stringify({ phone: '+919876543210', name: 'Tanya Gupta' });

const browser = await playwright.chromium.launch({ channel: 'chrome' });
const say = (...a) => console.log(...a);
async function as(user, viewport = { width: 360, height: 780 }) {
  const ctx = await browser.newContext({ viewport, deviceScaleFactor: 2, extraHTTPHeaders: { 'X-Test-User': user }, colorScheme: 'light' });
  const page = await ctx.newPage();
  page.on('console', (m) => m.type() === 'error' && say('  console error:', m.text()));
  page.on('pageerror', (e) => say('  page error:', e.message));
  return { ctx, page };
}

{
  const { ctx, page } = await as(OWNER);
  await page.goto(`${base}/admin/c/orders`);
  await page.getByRole('link', { name: 'AD-1003' }).waitFor();
  say('owner, New:', await page.locator('.rowcard__title').allTextContents());
  const card = page.locator('.rowcard', { hasText: 'AD-1003' });
  say('  AD-1003 buttons:', await card.getByRole('button').allTextContents());
  await card.getByRole('button', { name: 'Confirm' }).click();
  await page.getByText('AD-1003: Confirm.').waitFor();
  await page.waitForTimeout(500);
  say('  after Confirm, New:', await page.locator('.rowcard__title').allTextContents());
  await page.screenshot({ path: `${out}/real-phone-owner-orders.png`, fullPage: true });

  await page.getByRole('link', { name: 'AD-1002' }).click();
  await page.getByRole('heading', { name: 'AD-1002', level: 1 }).waitFor();
  say('  AD-1002 steps:', await page.getByRole('group', { name: 'What to do' }).getByRole('button').allTextContents());
  await page.getByRole('group', { name: 'What to do' }).getByRole('button', { name: 'Cancel' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await dialog.locator('.field__error').waitFor();
  say('  cancel with no reason:', await dialog.locator('.field__error').textContent(), '| at:', await dialog.locator('[aria-invalid=true]').getAttribute('name'));
  await page.screenshot({ path: `${out}/real-phone-owner-cancel-refused.png` });
  await dialog.getByLabel('Reason').fill('Out of Pepsi today');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await dialog.waitFor({ state: 'detached' });
  await page.waitForTimeout(500);
  say('  after cancel:', await page.locator('.rowhead .badge').allTextContents());
  await page.screenshot({ path: `${out}/real-phone-owner-order.png`, fullPage: true });

  await page.goto(`${base}/admin/c/products/new`);
  const form = page.getByRole('form', { name: 'Add product' });
  await form.waitFor();
  await form.getByLabel('Shop').selectOption({ label: 'Tanya Agency' });
  await form.getByLabel('Name', { exact: true }).fill('Kinley Soda');
  await form.getByLabel('Unit').fill('750 ml');
  await form.getByLabel('Price').fill('0');
  await form.getByRole('button', { name: 'Add product' }).click();
  await page.locator('.field__error').first().waitFor();
  say('  product with price 0:', await page.locator('.field__error').first().textContent(), '| at:', await page.locator('[aria-invalid=true]').first().getAttribute('name'));
  await page.screenshot({ path: `${out}/real-phone-owner-product-refused.png` });
  await form.getByLabel('Price').fill('20');
  await form.getByRole('button', { name: 'Add product' }).click();
  await page.getByRole('heading', { name: 'Kinley Soda', level: 1 }).waitFor();
  say('  added: Kinley Soda, category', await page.locator('dt:has-text("Category") + dd').textContent());

  await page.goto(`${base}/admin/`);
  await page.getByText('Today orders').first().waitFor();
  await page.waitForTimeout(500);
  say('  dashboard tiles:', (await page.locator('.tile').allTextContents()).join(' | '));
  await page.goto(`${base}/admin/x/orders`);
  const [dl] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'Download CSV' }).click()]);
  say('  export:', dl.suggestedFilename());
  await ctx.close();
}
{
  const { ctx, page } = await as(KEEPER);
  await page.goto(`${base}/admin/c/shops`);
  await page.locator('.rowcard').first().waitFor();
  await page.locator('.rowcard__title').first().click();
  await page.getByRole('link', { name: 'Edit' }).click();
  const form = page.getByRole('form');
  await form.waitFor();
  say('shopkeeper, shop form fields:', await form.locator('.field__label, .switch .field__label').allTextContents());
  await page.screenshot({ path: `${out}/real-phone-shopkeeper-shop-edit.png`, fullPage: true });
  await form.getByLabel('Phone', { exact: true }).fill('12345');
  await form.getByRole('button', { name: 'Save' }).click();
  await page.locator('.field__error').first().waitFor();
  say('  phone 12345:', await page.locator('.field__error').first().textContent(), '| at:', await page.locator('[aria-invalid=true]').first().getAttribute('name'));
  await page.goto(`${base}/admin/c/products`);
  await page.locator('.rowcard').first().waitFor();
  say('  products:', (await page.locator('.rowcard__title').allTextContents()).length);
  await page.goto(`${base}/admin/c/orders?tab=progress`);
  await page.waitForTimeout(800);
  say('  orders in progress:', await page.locator('.rowcard__title').allTextContents());
  await ctx.close();
}
await browser.close();
