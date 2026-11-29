import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch } from '../../test/helpers.jsx';
import RefreshBuildersDialog, { refreshWords } from './RefreshBuildersDialog.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const BAKERY = { id: 'p1', name: "Rosie's Bakery" };

describe('RefreshBuildersDialog', () => {
  it('asks for why, refreshes the project named, and says what it came to', async () => {
    const { calls } = mockFetch({
      'POST /api/admin/builders/refresh': () =>
        json({
          refreshes: [
            { project_id: 'p1', state: 'committed', commit: 'abc', files: ['.rak/map.sh', 'inframan.yaml'] },
          ],
        }),
    });
    const onRefreshed = vi.fn();
    render(<RefreshBuildersDialog open project={BAKERY} onClose={() => {}} onRefreshed={onRefreshed} />);
    const go = screen.getByRole('button', { name: 'Refresh them' });
    expect(go).toBeDisabled();
    await userEvent.type(screen.getByLabelText('Why refresh them?'), 'Turn the cache off');
    await userEvent.click(go);
    expect(await screen.findByRole('status')).toHaveTextContent('Committed .rak/map.sh, inframan.yaml.');
    expect(calls.at(-1).body).toEqual({ project_ids: ['p1'], reason: 'Turn the cache off' });
    expect(onRefreshed).toHaveBeenCalled();
  });

  it('says why a project was passed over', () => {
    expect(refreshWords({ state: 'skipped', why: 'A build is under way: it brings the builders up to date itself.' })).toMatch(
      /build is under way/,
    );
    expect(refreshWords({ state: 'up_to_date', files: [] })).toBe('Already up to date: nothing was committed.');
    expect(refreshWords({ state: 'committed', files: ['.rak/map.sh'] })).toMatch(/Nothing is released/);
    expect(refreshWords({ state: 'committed', files: ['inframan.yaml'] })).toMatch(/builder app releases/);
  });
});
