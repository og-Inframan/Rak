// Every golden SchemaDoc the reads agent keeps (engine/core/testdata) opens
// the admin: whoever it is for, the admin draws from it alone.

import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderAdmin } from './render';
import { MockEngine } from './mockEngine';

const goldens = import.meta.glob('../../../core/testdata/schema_*.json', { eager: true, import: 'default' });

describe('the goldens', () => {
  it('are there', () => {
    expect(Object.keys(goldens).length).toBeGreaterThanOrEqual(4);
  });

  for (const [path, doc] of Object.entries(goldens)) {
    const who = /schema_(\w+)\.json/.exec(path)![1];
    it(`open the admin for ${who}`, async () => {
      const engine = new MockEngine(who === 'anyone' ? null : (who as 'owner'));
      const handle = engine.handle.bind(engine);
      engine.handle = (method, url, body) => (url.startsWith('/api/_schema') ? { status: 200, body: doc } : handle(method, url, body));
      renderAdmin('/', who === 'anyone' ? null : (who as 'owner'), engine);
      if (who === 'anyone') await screen.findByRole('heading', { name: 'Sign in' });
      else if (who === 'customer') await screen.findByText(/This page is for the people who run/);
      else await screen.findByRole('heading', { name: /^Hello/ });
    });
  }
});
