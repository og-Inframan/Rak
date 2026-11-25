import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import App from './App.jsx';
import { ROUTER_FUTURE } from './app.js';

function renderAt(path) {
  return render(
    <MemoryRouter initialEntries={[path]} future={ROUTER_FUTURE}>
      <App />
    </MemoryRouter>,
  );
}

test('the home page says the app is on its way', () => {
  renderAt('/');
  expect(screen.getByRole('heading', { level: 1, name: /on its way/i })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: /skip to content/i })).toHaveAttribute('href', '#main');
});

test('a path with no page is the not-found page', () => {
  renderAt('/no-such-page');
  expect(screen.getByRole('heading', { level: 1, name: /not here/i })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: /home page/i })).toHaveAttribute('href', '/');
});
