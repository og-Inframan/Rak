import { describe, expect, it } from 'vitest';
import { hasToolMarkup, withoutToolMarkup } from './markup.js';

// The cause an investigator's malformed call kept: its next argument's tags
// ran into it.
const LEAKED =
  'Only the owner may list orders. Unit tests that stub the API hide it.</cause> <parameter name="evidence">["Boot with ENGINE_TEST_AUTH=1"]';

describe('tool-call markup in a stored text', () => {
  it('cuts a text where the markup begins, and says it cut', () => {
    expect(withoutToolMarkup(LEAKED)).toEqual({ text: 'Only the owner may list orders. Unit tests that stub the API hide it.', cut: true });
    expect(withoutToolMarkup('Fix it. <parameter name="fix_task">x').text).toBe('Fix it.');
    expect(withoutToolMarkup('Done.</parameter>').text).toBe('Done.');
    expect(withoutToolMarkup('Done <invoke name="report_investigation">').text).toBe('Done');
    expect(withoutToolMarkup('<x:parameter name="a">b').text).toBe('');
    expect(hasToolMarkup('seen</evidence>')).toBe(true);
  });

  it('leaves a text with none as it was, HTML a fix may hold among them', () => {
    for (const text of [
      'A cause with no tags.',
      'Add <details><summary>Order</summary></details> to the page.',
      'The invoked handler reads <param name="x"> and its parameters.',
    ]) {
      expect(withoutToolMarkup(text)).toEqual({ text, cut: false });
    }
    expect(withoutToolMarkup(undefined)).toEqual({ text: '', cut: false });
  });
});
