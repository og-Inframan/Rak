import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Empty, ErrorState, Loading } from './States.jsx';

test('loading is announced', () => {
  render(<Loading />);
  expect(screen.getByRole('status')).toHaveTextContent('Loading…');
});

test('an empty state says what to do', () => {
  render(<Empty title="No orders yet">Orders appear here as they come in.</Empty>);
  expect(screen.getByText('No orders yet')).toBeInTheDocument();
});

test('an error can be tried again', async () => {
  const retry = vi.fn();
  render(<ErrorState error={new Error('The app could not be reached.')} onRetry={retry} />);
  expect(screen.getByRole('alert')).toHaveTextContent('The app could not be reached.');
  await userEvent.click(screen.getByRole('button', { name: /try again/i }));
  expect(retry).toHaveBeenCalledOnce();
});
