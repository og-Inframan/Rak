import '@testing-library/jest-dom/vitest';
import { cleanup, configure } from '@testing-library/react';
import { afterEach } from 'vitest';

// Testing Library's waits give up after 1 s by default; a shared builder can
// be slower than that.
configure({ asyncUtilTimeout: 10_000 });

afterEach(() => cleanup());

// jsdom has no scrolling.
window.scrollTo = () => {};
