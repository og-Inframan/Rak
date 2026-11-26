import '@testing-library/jest-dom/vitest';
import { cleanup, configure } from '@testing-library/react';
import { afterEach, vi } from 'vitest';

// The image is built, tests and all, on a shared builder machine, where a
// page that renders in 100 ms on a laptop can take seconds. Testing Library's
// waits (findBy*, waitFor) give up after 1 s by default, which failed three
// releases in a row on the builder; 10 s is still quick when a test is wrong.
configure({ asyncUtilTimeout: 10_000 });

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  document.documentElement.removeAttribute('data-theme');
});

// jsdom has no layout: scrolling a card into view is a no-op here.
if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = function scrollIntoView() {};
