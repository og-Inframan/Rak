// Tool-call markup a model wrote into a text by mistake: a call whose
// arguments ran into one another, kept as one argument's text, such as a
// cause that ends `…hide it.</cause> <parameter name="evidence">[…]`.
// RAK's MCP server refuses such a text now (api/internal/mcpserver/markup.go);
// what was kept before it did is shown up to where the markup begins.

// A tag of a tool call (invoke, parameter, function_calls, function_results,
// with or without a namespace), or the closing tag of one of the
// investigator's own arguments. Never an HTML element's name: a fix may hold
// HTML.
const TOOL_MARKUP =
  /<\/?(?:[a-z][\w-]*:)?(?:invoke|parameters?|function_calls|function_results)\b|<\/(?:cause|evidence|fix_task|reproduced|verdict|issues|reproduce)>/i;

/** Whether text holds tool-call markup. */
export function hasToolMarkup(text) {
  return typeof text === 'string' && TOOL_MARKUP.test(text);
}

/**
 * The text up to where tool-call markup begins, trimmed, and whether
 * anything was cut: {text, cut}. Text with none is as it was.
 */
export function withoutToolMarkup(text) {
  if (typeof text !== 'string') return { text: '', cut: false };
  const m = TOOL_MARKUP.exec(text);
  if (!m) return { text, cut: false };
  return { text: text.slice(0, m.index).trimEnd(), cut: true };
}
