import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { BuildPreview, DRIP_SPAN_MS, LiveFeed, mergeFeed } from './LiveBuild.jsx';
import { spec } from '../../test/helpers.jsx';

const line = (id, words, o = {}) => ({ id, build_id: 'b1', at: '2026-11-26T08:00:00Z', step: 1, words, ...o });
const lines = (...l) => mergeFeed([], l);

// The feed's words as drawn, oldest first.
const drawn = () =>
  within(screen.getByRole('list', { name: 'What the builder is doing' }))
    .queryAllByRole('listitem')
    .map((li) => li.textContent);

async function advance(ms) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

describe("the feed's lines", () => {
  it('keeps each line once, and sets a tick on the line it is for', () => {
    let feed = lines(line(1, 'Designing the Menu page'), line(2, 'Running the tests'));
    feed = mergeFeed(feed, [line(2, 'Running the tests'), line(3, 'Running the tests', { done: true })]);
    expect(feed.map((l) => [l.words, l.done])).toEqual([
      ['Designing the Menu page', false],
      ['Running the tests', true],
    ]);
    // The ticked line keeps its place, and its key: it is not drawn again.
    expect(feed[1].key).toBe('2');
    expect(feed[1].id).toBe(3);
    // A tick of a line further up, or with other words, is a line of its own.
    feed = mergeFeed(feed, [line(4, 'Designing the Menu page', { done: true })]);
    expect(feed).toHaveLength(3);
    // A line with no words is none; the feed keeps its newest 60.
    expect(mergeFeed([], [line(5, '  '), { id: 6 }])).toEqual([]);
    const many = mergeFeed(
      [],
      Array.from({ length: 70 }, (_, i) => line(i + 1, `Adding part ${i}`)),
    );
    expect(many).toHaveLength(60);
    expect(many[0].words).toBe('Adding part 10');
  });
});

describe('the live feed', () => {
  it('shows what is there at once, then plays new lines out a second or so apart', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const first = lines(line(1, 'Reading your plan'), line(2, 'Designing the Menu page'));
    const { rerender } = render(<LiveFeed lines={first} loaded current />);
    await advance(0);
    expect(drawn()).toEqual(['Reading your plan', 'Designing the Menu page']);
    // What was there from the first read is drawn as it is.
    for (const li of screen.getAllByRole('listitem')) expect(li).not.toHaveClass('is-new');
    // The newest is the thing being done now.
    expect(screen.getAllByRole('listitem')[1]).toHaveClass('is-now');

    // A read brings three lines: the first at once, the rest spaced out.
    const next = mergeFeed(first, [line(3, 'Adding the cart'), line(4, 'Styling the app'), line(5, 'Running the tests')]);
    rerender(<LiveFeed lines={next} loaded current />);
    await advance(0);
    expect(drawn().slice(-1)).toEqual(['Adding the cart']);
    const gap = Math.floor(DRIP_SPAN_MS / 2);
    await advance(gap - 1);
    expect(drawn()).toHaveLength(3);
    await advance(1);
    expect(drawn().slice(-1)).toEqual(['Styling the app']);
    await advance(gap - 1);
    expect(drawn()).toHaveLength(4);
    await advance(1200);
    expect(drawn().slice(-1)).toEqual(['Running the tests']);
    // Lines that came in grow in; the current one moved down with them.
    const items = screen.getAllByRole('listitem');
    expect(items[4]).toHaveClass('is-new', 'is-now');
    expect(items[1]).not.toHaveClass('is-now');

    // Its tick, read later, marks it where it is.
    rerender(<LiveFeed lines={mergeFeed(next, [line(6, 'Running the tests', { done: true })])} loaded current />);
    await advance(2000);
    expect(drawn()).toHaveLength(5);
    expect(screen.getAllByRole('listitem')[4]).toHaveClass('is-done');
    expect(screen.getAllByRole('listitem')[4]).toHaveTextContent('Running the tests: done');
  });

  it('catches up at once when it is far behind', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const { rerender } = render(<LiveFeed lines={[]} loaded current now="The builder is starting" />);
    await advance(0);
    expect(drawn()).toEqual(['The builder is starting']);
    const many = lines(...Array.from({ length: 20 }, (_, i) => line(i + 1, `Adding part ${String.fromCharCode(97 + i)}`)));
    rerender(<LiveFeed lines={many} loaded current />);
    await advance(0);
    // All but the last two are there at once, the next at once after them,
    // and the last after a pause; the feed draws its newest dozen.
    expect(drawn()).toHaveLength(12);
    expect(drawn().slice(-1)).toEqual(['Adding part s']);
    await advance(1199);
    expect(drawn().slice(-1)).toEqual(['Adding part s']);
    await advance(1);
    expect(drawn().slice(-1)).toEqual(['Adding part t']);
  });

  it("says the build's stage as the current line where the builder is not writing", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    render(<LiveFeed lines={lines(line(1, 'Handing over what it built'))} loaded current={false} now="Putting it live" />);
    await advance(0);
    expect(drawn()).toEqual(['Handing over what it built', 'Putting it live']);
    const items = screen.getAllByRole('listitem');
    expect(items[0]).not.toHaveClass('is-now');
    expect(items[1]).toHaveClass('is-now', 'is-stage');
  });

  it('draws nothing with nothing to say', () => {
    const { container } = render(<LiveFeed lines={[]} loaded />);
    expect(container).toBeEmptyDOMElement();
  });
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const designed = spec({ status: 'accepted', design: { message_id: 42, name: 'Warm counter' } });
const frames = () => document.querySelectorAll('iframe');

describe('the phone', () => {
  it('shows the design being built before there is a live app', () => {
    render(<BuildPreview projectId="p1" spec={designed} />);
    const [frame] = frames();
    expect(frames()).toHaveLength(1);
    expect(frame).toHaveAttribute('src', '/api/projects/p1/designs/42');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(frame).toHaveAttribute('title', 'The design your app is built from');
    expect(screen.getByText('The design being built')).toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    // Shown once it has loaded.
    expect(frame).not.toHaveClass('is-loaded');
    fireEvent.load(frame);
    expect(frame).toHaveClass('is-loaded');
  });

  it('shows the live app once it is live and lets RAK show it, and loads it again as a step goes live', () => {
    const { rerender } = render(<BuildPreview projectId="p1" spec={designed} liveURL={LIVE} liveFrame reload={0} />);
    let [frame] = frames();
    expect(frame).toHaveAttribute('src', `${LIVE}/`);
    expect(frame).toHaveAttribute('sandbox', 'allow-scripts allow-same-origin');
    expect(frame).toHaveAttribute('referrerpolicy', 'no-referrer');
    expect(frame).toHaveAttribute('tabindex', '-1');
    expect(screen.getByText('Your app, live')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Open your app, web-rosies-bakery/ })).toHaveAttribute('href', `${LIVE}/`);
    fireEvent.load(frame);

    // Step 2 is live: the app loads again behind the one shown, which stays
    // until the new one has loaded.
    rerender(
      <BuildPreview projectId="p1" spec={designed} liveURL={LIVE} liveFrame reload={1} moment={{ key: 'm1', words: 'Step 2 is live' }} />,
    );
    expect(frames()).toHaveLength(2);
    expect(frames()[0]).toHaveClass('is-loaded');
    expect(frames()[1]).not.toHaveClass('is-loaded');
    expect(document.querySelector('.lb-moment-slot')).toHaveTextContent('Step 2 is live');
    fireEvent.load(frames()[1]);
    expect(frames()).toHaveLength(1);
    [frame] = frames();
    expect(frame).toHaveClass('is-loaded');

    // The moment passes; the app stays.
    rerender(<BuildPreview projectId="p1" spec={designed} liveURL={LIVE} liveFrame reload={1} moment={null} />);
    expect(document.querySelector('.lb-moment-slot')).toBeEmptyDOMElement();
    expect(frames()).toHaveLength(1);
  });

  it('turns from the design to the app as the first version goes live, the design shown until the app has loaded', () => {
    const { rerender } = render(<BuildPreview projectId="p1" spec={designed} />);
    fireEvent.load(frames()[0]);
    rerender(<BuildPreview projectId="p1" spec={designed} liveURL={LIVE} liveFrame moment={{ key: 'm', words: 'Step 1 is live' }} />);
    expect(frames()).toHaveLength(2);
    const [design, app] = frames();
    expect(design).toHaveAttribute('sandbox', '');
    expect(design).toHaveClass('is-loaded');
    expect(app).toHaveAttribute('sandbox', 'allow-scripts allow-same-origin');
    expect(app).toHaveAttribute('src', `${LIVE}/`);
    fireEvent.load(app);
    expect([...frames()]).toEqual([app]);
  });

  it('keeps the design in the phone where the app does not let RAK show it, with a link to it', () => {
    render(<BuildPreview projectId="p1" spec={designed} liveURL={LIVE} liveFrame={false} />);
    expect(frames()[0]).toHaveAttribute('src', '/api/projects/p1/designs/42');
    expect(screen.getByText('The design it’s built from')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Open your app/ })).toHaveAttribute('href', `${LIVE}/`);
  });

  it('frames only an https app, and shows an empty phone with nothing to show', () => {
    const { rerender } = render(<BuildPreview projectId="p1" spec={spec()} liveURL="javascript:alert(1)" liveFrame />);
    expect(frames()).toHaveLength(0);
    expect(screen.getByText('Your app appears here as it’s built')).toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    rerender(<BuildPreview projectId="p1" spec={designed} liveURL="http://web-x.example" liveFrame />);
    expect(frames()[0]).toHaveAttribute('src', '/api/projects/p1/designs/42');
  });

  it('shows a frame that never says it loaded after a few seconds', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    render(<BuildPreview projectId="p1" spec={designed} />);
    expect(frames()[0]).not.toHaveClass('is-loaded');
    await advance(6000);
    expect(frames()[0]).toHaveClass('is-loaded');
  });
});
