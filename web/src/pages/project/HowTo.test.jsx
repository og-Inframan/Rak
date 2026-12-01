import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, atPhoneWidth, build, json, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';
import { GUIDES, HOLD_MS, HowToPlayer, MOVE_MS, stateOf } from './cards/HowTo.jsx';
import { SCENES } from './cards/HowToScenes.jsx';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const caption = () => document.querySelector('.howto-caption').textContent;

describe('a how-to guide', () => {
  // Every step's pointer has something to press, on its scene as it is
  // drawn before the press and after it (a step jumped to is shown after).
  it('draws what each step presses, before and after the press', () => {
    for (const [name, guide] of Object.entries(GUIDES)) {
      guide.steps.forEach((step, i) => {
        if (!step.target) return;
        for (const pressedYet of [false, true]) {
          const Scene = SCENES[step.scene];
          const { container, unmount } = render(<Scene state={stateOf(guide.steps, i, pressedYet)} />);
          expect(container.querySelector(`[data-target="${step.target}"]`), `${name} step ${i + 1}, ${pressedYet ? 'after' : 'before'}`).not.toBeNull();
          unmount();
        }
      });
    }
  });

  it('shows a step before its press as the step before left it, or as it says', () => {
    const steps = [
      { scene: 'a', to: { one: true } },
      { scene: 'a', target: 'x', to: { two: true } },
      { scene: 'b', target: 'y', to: { three: true } },
      { scene: 'b', from: { four: true }, target: 'z', to: { five: true } },
    ];
    expect(stateOf(steps, 1, false)).toEqual({ one: true });
    expect(stateOf(steps, 1, true)).toEqual({ two: true });
    expect(stateOf(steps, 2, false)).toEqual({});
    expect(stateOf(steps, 3, false)).toEqual({ four: true });
    expect(stateOf(steps, 0, false)).toEqual({ one: true });
  });

  it('plays its steps in turn, pauses, steps by hand, and plays again from its end', () => {
    vi.useFakeTimers();
    const guide = GUIDES.zip;
    const n = guide.steps.length;
    render(<HowToPlayer guide={guide} />);
    expect(caption()).toContain(`Step 1 of ${n}`);
    expect(caption()).toContain(guide.steps[0].caption);

    // Step 1 presses nothing: it is held, then step 2's pointer moves and presses.
    act(() => vi.advanceTimersByTime(HOLD_MS));
    expect(caption()).toContain(guide.steps[1].caption);
    expect(document.querySelector('.howto-gh-menu')).toBeNull();
    act(() => vi.advanceTimersByTime(MOVE_MS));
    expect(document.querySelector('.howto-gh-menu')).not.toBeNull();
    expect(document.querySelector('[data-target="code"]')).toHaveClass('is-pressed');

    // Paused, it stays.
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    act(() => vi.advanceTimersByTime(HOLD_MS * 4));
    expect(caption()).toContain(guide.steps[1].caption);

    // A step at a time, shown done.
    fireEvent.click(screen.getByRole('button', { name: 'Next step' }));
    expect(caption()).toContain(guide.steps[2].caption);
    expect(document.querySelector('.howto-toast')).toHaveTextContent('your-app-main.zip');
    fireEvent.click(screen.getByRole('button', { name: 'Previous step' }));
    expect(caption()).toContain(guide.steps[1].caption);

    // The last step, by its dot; then Watch again plays from the start.
    fireEvent.click(screen.getByRole('button', { name: `Step ${n}: ${guide.steps[n - 1].caption}` }));
    expect(screen.getByRole('button', { name: 'Next step' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Watch again' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Watch again' }));
    expect(caption()).toContain(guide.steps[0].caption);
    expect(screen.getByRole('button', { name: 'Pause' })).toBeInTheDocument();
  });

  it('plays to its end and stops there', () => {
    vi.useFakeTimers();
    const guide = GUIDES.token;
    render(<HowToPlayer guide={guide} />);
    const total = guide.steps.reduce((ms, s) => ms + (s.target ? MOVE_MS : 0) + HOLD_MS, 0);
    // A tenth of a second at a time, as each step's timer starts once it is drawn.
    for (let t = 0; t < total + HOLD_MS && !screen.queryByRole('button', { name: 'Watch again' }); t += 100) {
      act(() => vi.advanceTimersByTime(100));
    }
    expect(caption()).toContain(`Step ${guide.steps.length} of ${guide.steps.length}`);
    expect(screen.getByRole('button', { name: 'Watch again' })).toBeInTheDocument();
    expect(screen.getByText('Reading the app…')).toBeInTheDocument();
  });

  it('waits for a person where they asked for less motion', () => {
    vi.useFakeTimers();
    vi.stubGlobal('matchMedia', (q) => ({ matches: q.includes('reduce'), addEventListener() {}, removeEventListener() {} }));
    render(<HowToPlayer guide={GUIDES.zip} />);
    expect(screen.getByRole('button', { name: 'Play' })).toBeInTheDocument();
    act(() => vi.advanceTimersByTime(HOLD_MS * 3));
    expect(caption()).toContain('Step 1 of');
  });
});

describe('the guides in Attach an app', () => {
  function routes() {
    return {
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project(), builds: [] }),
      'GET /api/projects/p1/messages': json({ messages: [] }),
    };
  }

  it('offers the easier .zip first for a private repository, and the token guide after its steps', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');

    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    const panel = screen.getByRole('form', { name: 'Adapt an app you like' });
    await user.click(within(panel).getByLabelText('It’s a private repository'));
    expect(within(panel).getByText(/New to GitHub\?/)).toBeInTheDocument();

    // The .zip guide, and from it, the .zip.
    await user.click(within(panel).getByRole('button', { name: 'Watch how (20 s)' }));
    let dialog = screen.getByRole('dialog', { name: 'Download your app from GitHub' });
    expect(within(dialog).getByText(/Open your app’s page on GitHub/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Upload a .zip' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(within(panel).getByLabelText('A .zip on my computer')).toBeChecked();

    // In the .zip's place, the same guide, with nothing more to switch to.
    await user.click(within(panel).getByRole('button', { name: 'Is it on GitHub? Watch how to download it' }));
    dialog = screen.getByRole('dialog', { name: 'Download your app from GitHub' });
    expect(within(dialog).queryByRole('button', { name: 'Upload a .zip' })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));

    // Back on GitHub, the token guide.
    await user.click(within(panel).getByLabelText('On GitHub'));
    await user.click(within(panel).getByRole('button', { name: 'Watch how to make a token (40 s)' }));
    dialog = screen.getByRole('dialog', { name: 'Let RAK read a private repository' });
    expect(within(dialog).getByText(/tick It’s a private repository/)).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    // Escape closed the guide alone: the panel stays open.
    expect(screen.getByRole('form', { name: 'Adapt an app you like' })).toBeInTheDocument();
  });
  // A live app's chat is docked beside its home on a desktop, and over the
  // whole screen on a phone, where Escape closes the chat: there it closes the
  // guide alone, and the chat and its panel stay open.
  for (const [place, phone] of [
    ['docked beside a desktop’s home', false],
    ['over a phone’s screen', true],
  ]) {
    it(`opens from the chat of a live app ${place}, and Escape closes only the guide`, async () => {
      if (phone) atPhoneWidth(390);
      localStorage.clear();
      mockFetch({
        'GET /api/me': json({ user: USER }),
        'GET /api/projects/p1': json({
          project: project({ status: 'live', live_url: 'https://web-rosies-bakery.prod-802407c6.inframan.live' }),
          spec: spec({ status: 'accepted' }),
          builds: [build({ status: 'succeeded', stage: 'done' })],
        }),
        'GET /api/projects/p1/messages': json({ messages: [] }),
      });
      const user = userEvent.setup();
      renderApp(phone ? '/projects/p1/chat' : '/projects/p1');

      expect(await screen.findByRole('log')).toBeInTheDocument();
      if (phone) expect(screen.queryByRole('region', { name: 'Home' })).not.toBeInTheDocument();
      else expect(screen.getByRole('region', { name: 'Home' })).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Attach an app to adapt' }));
      const panel = screen.getByRole('form', { name: 'Adapt an app you like' });
      await user.click(within(panel).getByLabelText('It’s a private repository'));
      await user.click(within(panel).getByRole('button', { name: 'Watch how to make a token (40 s)' }));
      expect(screen.getByRole('dialog', { name: 'Let RAK read a private repository' })).toBeInTheDocument();

      await user.keyboard('{Escape}');
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      expect(screen.getByRole('form', { name: 'Adapt an app you like' })).toBeInTheDocument();
      expect(screen.getByRole('log')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Close the chat' })).toBeInTheDocument();
    });
  }
});
