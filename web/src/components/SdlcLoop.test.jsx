import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen, within } from '@testing-library/react';
import SdlcLoop, { SHAPES, WIDE_FROM, loopGeometry } from './SdlcLoop.jsx';
import { loopStatesAt, loopStatesOf } from '../lib/loop.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const stages = (name = 'How RAK builds each step') => within(screen.getByRole('list', { name })).getAllByRole('listitem');

// A ResizeObserver whose widths the test sets: the loop's own, and the room it is in.
function fakeResizeObserver() {
  const observers = [];
  class FakeResizeObserver {
    constructor(cb) {
      this.cb = cb;
      this.targets = [];
      observers.push(this);
    }
    observe(el) {
      this.targets.push(el);
    }
    disconnect() {}
  }
  vi.stubGlobal('ResizeObserver', FakeResizeObserver);
  return (widths) =>
    act(() => {
      for (const o of observers) {
        o.cb(o.targets.map((target) => ({ target, contentRect: { width: widths(target) } })));
      }
    });
}

describe('the loop, drawn', () => {
  it('starts at the top and goes round clockwise, the stages placed alike on either side', () => {
    for (const shape of [SHAPES.vertical, SHAPES.horizontal, { w: 100, h: 150, rx: 45, ry: 69 }]) {
      const nodes = loopGeometry(shape, 6);
      expect(nodes[0].along).toBe(0);
      expect(nodes[0].x).toBeCloseTo(shape.w / 2);
      expect(nodes[0].y).toBeCloseTo(shape.h / 2 - shape.ry);
      // Clockwise: the second stage is to the right of the top.
      expect(nodes[1].x).toBeGreaterThan(shape.w / 2);
      // Further round each time, mirrored left and right, the fourth at the bottom.
      expect(nodes[1].x - shape.w / 2).toBeCloseTo(shape.w / 2 - nodes[5].x);
      expect(nodes[1].along).toBeCloseTo(1 - nodes[5].along, 2);
      for (let i = 1; i < 6; i++) expect(nodes[i].along).toBeGreaterThan(nodes[i - 1].along);
      expect(nodes[3].along).toBeCloseTo(0.5, 2);
      expect(nodes[3].x).toBeCloseTo(shape.w / 2);
      expect(nodes[3].y).toBeCloseTo(shape.h / 2 + shape.ry);
    }
  });

  it('marks each stage done, now, next or stopped, in words as well as colour', () => {
    render(<SdlcLoop states={loopStatesOf({ status: 'failed', stage: 'release' })} />);
    const li = stages();
    expect(li.map((l) => l.className.replace('sdlc-stage ', ''))).toEqual([
      'is-done',
      'is-done',
      'is-done',
      'is-done',
      'is-failed',
      'is-upcoming',
    ]);
    expect(li[0]).toHaveTextContent('Plan: Turns your idea into steps, done');
    expect(li[4]).toHaveTextContent('Release: Puts it live on its own servers, stopped');
    expect(li[5]).toHaveTextContent('Check live: Tries the live app, then starts the next step, next');
  });

  it('lights the line from the top to the stage being done, and holds what it is given in the middle', () => {
    const { container, rerender } = render(
      <SdlcLoop states={loopStatesAt(2)} label="How RAK builds this step">
        <p>The app</p>
      </SdlcLoop>,
    );
    const lit = container.querySelector('.sdlc-lit');
    // Round to the third stage, ending on it.
    const third = loopGeometry(SHAPES.vertical, 6)[2].along;
    expect(third).toBeGreaterThan(0.3);
    expect(third).toBeLessThan(0.4);
    expect(lit).toHaveAttribute('stroke-dasharray', `${third * 1000} 1000`);
    expect(stages('How RAK builds this step')[2]).toHaveAttribute('aria-current', 'step');
    expect(container.querySelector('.sdlc-center')).toHaveTextContent('The app');

    rerender(<SdlcLoop states={loopStatesOf({ status: 'succeeded', stage: 'done' })} label="How RAK builds this step" />);
    expect(container.querySelector('.sdlc-lit')).toHaveAttribute('stroke-dasharray', '1000 1000');
    expect(container.querySelector('[aria-current]')).toBeNull();
    expect(container.querySelector('.sdlc-center')).toBeNull();
  });

  it('is tall around a phone, and wide where its room allows when asked to choose', () => {
    const resize = fakeResizeObserver();
    const { container } = render(
      <div>
        <SdlcLoop states={loopStatesAt(0)} orientation="auto" />
      </div>,
    );
    const loop = container.querySelector('.sdlc-loop');
    expect(loop).toHaveClass('is-tall');
    expect(container.querySelector('svg')).toHaveAttribute('viewBox', '0 0 100 150');

    // Its own width is given to what it holds; its room chooses its shape.
    resize((el) => (el === loop ? 330 : WIDE_FROM - 1));
    expect(loop).toHaveClass('is-tall');
    expect(loop.style.getPropertyValue('--loop-w')).toBe('330');
    resize((el) => (el === loop ? 640 : WIDE_FROM));
    expect(loop).toHaveClass('is-wide');
    expect(container.querySelector('svg')).toHaveAttribute('viewBox', '0 0 160 100');

    // A loop told to stand tall stays so, whatever its room.
    const tall = render(
      <div>
        <SdlcLoop states={loopStatesAt(0)} />
      </div>,
    );
    resize(() => 900);
    expect(tall.container.querySelector('.sdlc-loop')).toHaveClass('is-tall');
  });
});
