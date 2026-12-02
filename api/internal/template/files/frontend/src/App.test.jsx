import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import App from './App.jsx';
import { ROUTER_FUTURE } from './app.js';
import { word } from './i18n/language.jsx';

function renderAt(path) {
  return render(
    <MemoryRouter initialEntries={[path]} future={ROUTER_FUTURE}>
      <App />
    </MemoryRouter>,
  );
}

test('the home page says the app is on its way', () => {
  renderAt('/');
  expect(screen.getByRole('heading', { level: 1, name: word('home.heading') })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: word('shell.skip') })).toHaveAttribute('href', '#main');
});

test('a path with no page is the not-found page', () => {
  renderAt('/no-such-page');
  expect(screen.getByRole('heading', { level: 1, name: word('notFound.title') })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: word('notFound.home') })).toHaveAttribute('href', '/');
});
