import { describe, expect, it } from 'vitest';
import { createSSEParser, readEventStream } from './sse.js';

function parseAll(chunks) {
  const events = [];
  const parser = createSSEParser((e) => events.push(e));
  for (const chunk of chunks) parser.push(chunk);
  parser.end();
  return events;
}

// A chunk at each read; then the end, or (with error) a failed read, as when
// the connection drops.
function streamOf(chunks, { error } = {}) {
  const encoder = new TextEncoder();
  const queue = [...chunks];
  return new ReadableStream({
    pull(controller) {
      if (queue.length) {
        const chunk = queue.shift();
        controller.enqueue(typeof chunk === 'string' ? encoder.encode(chunk) : chunk);
      } else if (error) controller.error(error);
      else controller.close();
    },
  });
}

const STREAM =
  'event: message\ndata: {"message":{"id":7,"role":"user","text":"Hi"}}\n\n' +
  'event: text\ndata: {"delta":"Hello"}\n\n' +
  ': keep-alive\n\n' +
  'event: text\ndata: {"delta":" there"}\n\n' +
  'event: done\ndata: {"message":{"id":8,"role":"assistant","text":"Hello there"}}\n\n';

describe('the event-stream parser', () => {
  it('reads named events with JSON data', () => {
    const events = parseAll([STREAM]);
    expect(events.map((e) => e.type)).toEqual(['message', 'text', 'text', 'done']);
    expect(JSON.parse(events[1].data)).toEqual({ delta: 'Hello' });
  });

  it('gives the same events however the stream is cut into chunks', () => {
    const whole = parseAll([STREAM]);
    // Every character its own chunk: fields, lines and events split everywhere.
    expect(parseAll(STREAM.split(''))).toEqual(whole);
    // And a few uneven cuts, one in the middle of a JSON value.
    const cuts = [3, 17, 40, 41, 90, 133, 200];
    const pieces = [];
    let at = 0;
    for (const cut of cuts) {
      pieces.push(STREAM.slice(at, cut));
      at = cut;
    }
    pieces.push(STREAM.slice(at));
    expect(parseAll(pieces)).toEqual(whole);
  });

  it('reads CRLF and CR line ends, a CRLF split across chunks among them', () => {
    const crlf = STREAM.replace(/\n/g, '\r\n');
    expect(parseAll([crlf])).toEqual(parseAll([STREAM]));
    const at = crlf.indexOf('\r\n') + 1; // between the CR and its LF
    expect(parseAll([crlf.slice(0, at), crlf.slice(at)])).toEqual(parseAll([STREAM]));
    expect(parseAll([STREAM.replace(/\n/g, '\r')])).toEqual(parseAll([STREAM]));
  });

  it('joins data lines, keeps a value without a space, ignores comments and empty events', () => {
    const events = parseAll([': hello\n\nevent: text\ndata:first\ndata: second\n\nevent: nothing\n\n']);
    expect(events).toEqual([{ type: 'text', data: 'first\nsecond', id: '' }]);
  });

  it('calls an event with no event line "message"', () => {
    expect(parseAll(['data: {"type":"text"}\n\n'])[0].type).toBe('message');
  });

  it('drops an event the stream ends before its blank line', () => {
    const events = parseAll(['event: text\ndata: {"delta":"a"}\n\nevent: done\ndata: {"message"']);
    expect(events.map((e) => e.type)).toEqual(['text']);
  });

  it('decodes a character split across two network chunks', async () => {
    const bytes = new TextEncoder().encode('event: text\ndata: {"delta":"café ☕"}\n\n');
    const split = bytes.indexOf(0xe2) + 1; // inside the three bytes of ☕
    const events = [];
    await readEventStream(streamOf([bytes.slice(0, split), bytes.slice(split)]), (e) => events.push(e));
    expect(JSON.parse(events[0].data).delta).toBe('café ☕');
  });

  it('resolves when a stream is cut off, with only the events that finished', async () => {
    const events = [];
    await readEventStream(streamOf(['event: text\ndata: {"delta":"Hel"}\n\nevent: text\ndata: {"del']), (e) => events.push(e));
    expect(events).toHaveLength(1);
  });

  it('rejects when reading fails, after the events before it', async () => {
    const events = [];
    const failure = new TypeError('network error');
    await expect(
      readEventStream(streamOf(['event: text\ndata: {"delta":"a"}\n\n'], { error: failure }), (e) => events.push(e)),
    ).rejects.toBe(failure);
    expect(events).toHaveLength(1);
  });
});
