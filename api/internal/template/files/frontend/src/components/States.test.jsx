import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Empty, ErrorState, Loaded, Loading, useLoad } from './States.jsx';
import { word } from '../i18n/language.jsx';

test('loading is announced, and drawn as the shape of what comes', () => {
  render(<Loading />);
  expect(screen.getByRole('status')).toHaveTextContent(word('state.loading'));
  expect(document.querySelector('.skeleton-list')).not.toBeNull();
  expect(document.querySelector('.spinner')).toBeNull();
});

test('an empty state says what to do', () => {
  render(<Empty title="No orders yet">Orders appear here as they come in.</Empty>);
  expect(screen.getByText('No orders yet')).toBeInTheDocument();
});

test('an error can be tried again', async () => {
  const retry = vi.fn();
  render(<ErrorState error={new Error('The app could not be reached.')} onRetry={retry} />);
  expect(screen.getByRole('alert')).toHaveTextContent('The app could not be reached.');
  await userEvent.click(screen.getByRole('button', { name: word('state.retry') }));
  expect(retry).toHaveBeenCalledOnce();
});

function Orders({ load }) {
  const orders = useLoad(load, [load]);
  return (
    <Loaded state={orders} skeleton="list" empty={<Empty title="No orders yet" />}>
      {(list) => (
        <ul>
          {list.map((o) => (
            <li key={o}>{o}</li>
          ))}
        </ul>
      )}
    </Loaded>
  );
}

test('what loads is read only once it is there', async () => {
  let answer;
  const load = vi.fn(() => new Promise((resolve) => (answer = resolve)));
  render(<Orders load={load} />);
  expect(screen.getByRole('status')).toHaveTextContent(word('state.loading'));
  expect(load).toHaveBeenCalledWith(expect.any(AbortSignal));
  answer(['A12', 'B7']);
  expect(await screen.findByText('A12')).toBeInTheDocument();
  expect(screen.queryByRole('status')).toBeNull();
});

test('nothing loaded is the empty state', async () => {
  render(<Orders load={() => Promise.resolve([])} />);
  expect(await screen.findByText('No orders yet')).toBeInTheDocument();
});

test('a load that failed says so, and Try again loads again', async () => {
  const load = vi.fn().mockRejectedValueOnce(new Error('The app could not be reached.')).mockResolvedValueOnce(['A12']);
  render(<Orders load={load} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('The app could not be reached.');
  await userEvent.click(screen.getByRole('button', { name: word('state.retry') }));
  expect(await screen.findByText('A12')).toBeInTheDocument();
  expect(load).toHaveBeenCalledTimes(2);
});
