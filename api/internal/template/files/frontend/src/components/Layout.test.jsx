import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import { ROUTER_FUTURE } from '../app.js';
import ErrorBoundary from './ErrorBoundary.jsx';
import Layout, { useScreen } from './Layout.jsx';
import Sheet from './Sheet.jsx';
import { ToastProvider, useToast } from './Toast.jsx';
import { word } from '../i18n/language.jsx';

// The shell as a person meets it: tabs at the bottom, a back bar on a screen
// that is not a tab, a sheet and a toast over the page (never inside it), and
// a screen that fails on its own.

function Shop() {
  return (
    <>
      <h1>Shop</h1>
      <Link to="/orders/A12">Order A12</Link>
    </>
  );
}

function Order() {
  useScreen({ title: 'Order A12', back: '/orders' });
  return <h1>Order details</h1>;
}

function Broken() {
  throw new Error('boom');
}

const routes = [
  { path: '/', element: <Shop />, tab: { word: 'tab.home', icon: 'home' } },
  { path: '/orders', element: <h1>Orders</h1>, tab: { word: 'tab.home', icon: 'receipt' } },
  { path: '/orders/:code', element: <Order />, example: '/orders/A12' },
  { path: '/broken', element: <Broken /> },
];

function at(...entries) {
  return render(
    <MemoryRouter initialEntries={entries} initialIndex={entries.length - 1} future={ROUTER_FUTURE}>
      <Routes>
        <Route element={<Layout routes={routes} />}>
          {routes.map((r) => (
            <Route key={r.path} path={r.path} element={r.element} />
          ))}
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

test('the tabs are the routes with a tab, the one open lit', () => {
  at('/');
  const tabs = screen.getAllByRole('navigation', { name: word('shell.sections') });
  // The header's links (a computer's) and the tab bar (a phone's).
  expect(tabs).toHaveLength(2);
  const bar = tabs.find((n) => n.classList.contains('tabbar'));
  expect(within(bar).getAllByRole('link')).toHaveLength(2);
  expect(within(bar).getAllByRole('link')[0]).toHaveAttribute('aria-current', 'page');
  // A tab screen has no back bar.
  expect(screen.queryByRole('button', { name: word('shell.back') })).toBeNull();
});

test('a screen that is not a tab has a back bar with its title; back goes home when it was opened directly', async () => {
  at('/orders/A12');
  expect(screen.getByText('Order A12', { selector: '.app-header__title' })).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: word('shell.back') }));
  expect(screen.getByRole('heading', { name: 'Orders' })).toBeInTheDocument();
});

test('back goes one step back when the app opened the screen', async () => {
  at('/');
  await userEvent.click(screen.getByRole('link', { name: 'Order A12' }));
  expect(screen.getByRole('heading', { name: 'Order details' })).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: word('shell.back') }));
  expect(screen.getByRole('heading', { name: 'Shop' })).toBeInTheDocument();
});

test('a screen that fails shows its error in the shell, which stays', async () => {
  const error = vi.spyOn(console, 'error').mockImplementation(() => {});
  at('/broken');
  expect(screen.getByRole('alert')).toHaveTextContent(word('crash.title'));
  expect(screen.getByRole('link', { name: word('crash.home') })).toHaveAttribute('href', '/');
  // The tabs are still there to go elsewhere.
  expect(screen.getAllByRole('navigation', { name: word('shell.sections') })).toHaveLength(2);
  expect(error).toHaveBeenCalled();
});

test('Try again draws the screen again', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  let fail = true;
  function Flaky() {
    if (fail) throw new Error('not yet');
    return <p>Here now</p>;
  }
  render(
    <ErrorBoundary>
      <Flaky />
    </ErrorBoundary>,
  );
  fail = false;
  await userEvent.click(screen.getByRole('button', { name: word('crash.retry') }));
  expect(screen.getByText('Here now')).toBeInTheDocument();
});

function SheetPage() {
  const [open, setOpen] = useState(false);
  return (
    <div className="page" style={{ transform: 'translateY(8px)' }} data-testid="page">
      <button type="button" onClick={() => setOpen(true)}>
        Open
      </button>
      <Sheet open={open} onClose={() => setOpen(false)} title="Your bag">
        <button type="button">Checkout</button>
      </Sheet>
    </div>
  );
}

test('a sheet is drawn in document.body, over the page, and closes with Escape', async () => {
  render(<SheetPage />);
  const opener = screen.getByRole('button', { name: 'Open' });
  await userEvent.click(opener);
  const dialog = screen.getByRole('dialog', { name: 'Your bag' });
  expect(dialog.closest('.sheet-layer').parentElement).toBe(document.body);
  expect(screen.getByTestId('page')).not.toContainElement(dialog);
  expect(document.body).toHaveClass('is-locked');
  expect(dialog).toContainElement(document.activeElement);
  fireEvent.keyDown(document, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(document.body).not.toHaveClass('is-locked');
  expect(opener).toHaveFocus();
});

test('a sheet closes from its close button and its backdrop', async () => {
  render(<SheetPage />);
  await userEvent.click(screen.getByRole('button', { name: 'Open' }));
  await userEvent.click(screen.getByRole('button', { name: word('shell.close') }));
  expect(screen.queryByRole('dialog')).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: 'Open' }));
  await userEvent.click(document.querySelector('.sheet-backdrop'));
  expect(screen.queryByRole('dialog')).toBeNull();
});

function Saver() {
  const toast = useToast();
  return (
    <button type="button" onClick={() => toast('Saved')}>
      Save
    </button>
  );
}

test('a toast is drawn in document.body and goes by itself', async () => {
  vi.useFakeTimers();
  try {
    render(
      <ToastProvider>
        <div className="page" data-testid="page">
          <Saver />
        </div>
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    const toast = screen.getByText('Saved');
    expect(toast.closest('.toasts').parentElement).toBe(document.body);
    expect(screen.getByTestId('page')).not.toContainElement(toast);
    await act(() => vi.advanceTimersByTime(4000));
    expect(screen.queryByText('Saved')).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});
