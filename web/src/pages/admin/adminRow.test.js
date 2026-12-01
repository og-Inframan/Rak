import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { noReportWords } from './AdminMoves.jsx';

// The admin list row (app.css's .admin-row): who, its facts and its actions
// side by side from 860px, and nothing else in a column of its own. Before,
// its third column was `auto`: a reason, a report or a build's stages put
// there took their whole width and squeezed who and the facts, with
// overflow-wrap: anywhere, to a letter a line.
const app = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8');
const admin = readFileSync(resolve(process.cwd(), 'src/styles/admin.css'), 'utf8');

function desktopRow() {
  const at = app.indexOf('@media (min-width: 860px) {\n  .admin-row {');
  expect(at).toBeGreaterThan(-1);
  return app.slice(at, app.indexOf('\n}\n', at));
}

describe("the admin's list row", () => {
  it('gives its third column to its actions alone, never wider than 300px', () => {
    const rules = desktopRow();
    expect(rules).toMatch(/grid-template-columns: minmax\(0, 1\.2fr\) minmax\(0, 1\.4fr\) fit-content\(300px\);/);
    expect(rules).not.toMatch(/grid-template-columns:[^;]*\bauto\b/);
    expect(rules).toMatch(/\.admin-row > \.admin-actions \{[^}]*grid-column: 3;[^}]*grid-row: 1;/);
  });

  it('runs everything else the row holds under who and its facts, the whole width', () => {
    expect(desktopRow()).toMatch(/\.admin-row > :not\(\.admin-who, \.admin-facts, \.admin-actions\) \{\s*grid-column: 1 \/ -1;/);
    expect(app).toMatch(/\.admin-row > \* \{\s*min-width: 0;/);
  });

  it("keeps an investigation, a card of its own, out of the row's grid", () => {
    const rule = admin.match(/\n\.admin-investigation \{([^}]*)\}/)[1];
    expect(rule).not.toMatch(/grid/);
    expect(admin).toMatch(/\.admin-investigation-report \{[^}]*overflow-wrap: anywhere;/);
  });

  it("breaks a fact's long value rather than widening the row", () => {
    expect(app).toMatch(/\.admin-facts dd \{[^}]*overflow-wrap: anywhere;/);
    expect(app).toMatch(/\.admin-facts > div \{\s*min-width: 0;/);
  });
});

describe("a move's report, where there is none", () => {
  it('says why, plainly', () => {
    expect(noReportWords({ state: 'running' })).toMatch(/^No report yet/);
    expect(noReportWords({ state: 'failed' })).toMatch(/failed before the builder wrote one/);
    expect(noReportWords({ state: 'stopped' })).toMatch(/stopped before/);
    expect(noReportWords({ state: 'live' })).toMatch(/wrote none/);
  });
});
