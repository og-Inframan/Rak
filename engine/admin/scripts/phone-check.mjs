// The admin at a phone's width: no page scrolls sideways, every control a
// finger takes is 44px or more, and axe finds nothing (contrast, labels).
//   node scripts/phone-check.mjs <base> [axe.min.js] [scheme]
// Pages as the mock server's people (?as=); against an engine with
// ENGINE_TEST_AUTH=1, set X_TEST_USER to the person's JSON.
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
let playwright;
try {
  playwright = require('playwright');
} catch {
  playwright = require('/opt/node22/lib/node_modules/playwright');
}
const base = process.argv[2] || 'http://localhost:8090';
const axe = process.argv[3] ? readFileSync(process.argv[3], 'utf8') : '';
const scheme = process.argv[4] || 'light';
const paths = (process.env.PAGES || '/admin/,/admin/c/orders,/admin/c/orders/6,/admin/c/products,/admin/c/products/new,/admin/c/shops/shop-tanya/edit,/admin/r/dashboard,/admin/x/orders,/admin/c/business').split(',');

const browser = await playwright.chromium.launch({ channel: 'chrome' });
let bad = 0;
for (const who of (process.env.WHO || 'owner,shopkeeper').split(',')) {
  const headers = process.env.X_TEST_USER ? { 'X-Test-User': process.env.X_TEST_USER } : {};
  const ctx = await browser.newContext({ viewport: { width: 360, height: 780 }, colorScheme: scheme, extraHTTPHeaders: headers });
  const page = await ctx.newPage();
  if (!process.env.X_TEST_USER) await page.goto(`${base}/admin/?as=${who}`);
  for (const p of paths) {
    await page.goto(base + p);
    await page.waitForLoadState('networkidle');
    await page.waitForTimeout(300);
    const r = await page.evaluate(() => {
      const wide = document.documentElement.scrollWidth > window.innerWidth + 1;
      const small = [];
      for (const el of document.querySelectorAll('a, button, input, select, textarea, label.btn')) {
        if (el.matches('.rowcard__title')) continue; // it stretches over its whole card
        const target = el.matches('input') && el.closest('label') ? el.closest('label') : el; // a switch is tapped by its label
        const box = target.getBoundingClientRect();
        if (!box.width || !box.height) continue;
        if (getComputedStyle(el).visibility === 'hidden') continue;
        if (el.closest('.side, .visually-hidden, dd, .skip')) continue; // the side bar is hidden on a phone; a link in a sentence is a word
        if (el.matches('input[type=radio], input[type=checkbox]:not([role=switch]), input[type=file]')) continue;
        if (box.height < 43.5) small.push(`${el.tagName.toLowerCase()} "${(el.textContent || el.getAttribute('aria-label') || '').trim().slice(0, 30)}" ${Math.round(box.width)}x${Math.round(box.height)}`);
      }
      return { wide, small };
    });
    let ax = [];
    if (axe) {
      await page.addScriptTag({ content: axe });
      ax = await page.evaluate(async () => {
        const res = await window.axe.run(document, { runOnly: ['wcag2a', 'wcag2aa', 'wcag21aa', 'best-practice'] });
        return res.violations.map((v) => `${v.id} (${v.nodes.length}): ${v.nodes.slice(0, 2).map((n) => n.target.join(' ')).join(', ')}`);
      });
    }
    const problems = [...(r.wide ? ['scrolls sideways'] : []), ...r.small.map((s) => `small: ${s}`), ...ax.map((a) => `axe ${a}`)];
    bad += problems.length;
    console.log(`${who} ${p}: ${problems.length ? '' : 'ok'}`);
    for (const x of problems) console.log(`   ${x}`);
  }
  await ctx.close();
}
await browser.close();
process.exit(bad ? 1 : 0);
