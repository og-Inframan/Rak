// Server-sent events read from a fetch body. EventSource cannot POST, and the
// chat's answer is the response to a POST, so the stream is parsed here, as the
// HTML standard's event-stream rules say
// (https://html.spec.whatwg.org/multipage/server-sent-events.html#parsing-an-event-stream):
//
// - lines end in CRLF, LF or CR, and a CRLF may be split across two chunks;
// - a line starting with ":" is a comment (a keep-alive);
// - "field: value" drops one space after the colon; a line with no colon is a
//   field with an empty value;
// - data lines are joined with "\n"; a blank line dispatches the event, typed
//   by its last "event" line, else "message";
// - an event the stream ends before its blank line is never dispatched.

/**
 * @typedef {{ type: string, data: string, id: string }} SSEEvent
 */

/**
 * A push parser: feed it decoded text in whatever pieces the network gives.
 * @param {(event: SSEEvent) => void} onEvent
 */
export function createSSEParser(onEvent) {
  let buffer = '';
  let pendingCR = false; // the last chunk ended in a CR whose LF may come next
  let started = false;
  let type = '';
  let data = [];
  let lastId = '';

  function dispatch() {
    if (data.length === 0) {
      type = '';
      return;
    }
    const event = { type: type || 'message', data: data.join('\n'), id: lastId };
    type = '';
    data = [];
    onEvent(event);
  }

  function line(text) {
    if (text === '') {
      dispatch();
      return;
    }
    if (text[0] === ':') return;
    const colon = text.indexOf(':');
    let field = text;
    let value = '';
    if (colon !== -1) {
      field = text.slice(0, colon);
      value = text.slice(colon + 1);
      if (value[0] === ' ') value = value.slice(1);
    }
    switch (field) {
      case 'event':
        type = value;
        break;
      case 'data':
        data.push(value);
        break;
      case 'id':
        if (!value.includes('\u0000')) lastId = value;
        break;
      default:
        // "retry" and unknown fields mean nothing to a fetch reader.
        break;
    }
  }

  return {
    /** @param {string} chunk */
    push(chunk) {
      if (!chunk) return;
      let text = chunk;
      if (!started) {
        started = true;
        if (text.charCodeAt(0) === 0xfeff) text = text.slice(1);
      }
      if (pendingCR) {
        pendingCR = false;
        if (text[0] === '\n') text = text.slice(1);
      }
      buffer += text;
      const ends = /\r\n|\r|\n/g;
      let from = 0;
      let match;
      while ((match = ends.exec(buffer)) !== null) {
        // A CR as the buffer's last character may be the first half of a CRLF.
        if (match[0] === '\r' && match.index === buffer.length - 1) pendingCR = true;
        line(buffer.slice(from, match.index));
        from = match.index + match[0].length;
      }
      buffer = buffer.slice(from);
    },
    /** The stream ended: an event without its blank line is dropped. */
    end() {
      buffer = '';
      data = [];
      type = '';
      pendingCR = false;
    },
  };
}

/**
 * Reads a fetch body to its end, calling onEvent for each event. It resolves
 * when the stream ends, however it ends; it rejects when reading fails (the
 * connection dropped, or the request was aborted).
 *
 * @param {ReadableStream<Uint8Array>} body
 * @param {(event: SSEEvent) => void} onEvent
 */
export async function readEventStream(body, onEvent) {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  const parser = createSSEParser(onEvent);
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      parser.push(decoder.decode(value, { stream: true }));
    }
    parser.push(decoder.decode());
  } finally {
    parser.end();
    try {
      reader.releaseLock();
    } catch {
      /* already released */
    }
  }
}
