import { useEffect, useId, useState } from 'react';
import { refreshBuilders } from '../../api/admin.js';
import Dialog from '../../components/Dialog.jsx';
import { Button, ErrorNote } from '../../components/ui.jsx';

/** The shortest reason a refresh is asked for with (the api's too). */
export const MIN_REFRESH_REASON = 3;

/** What a project's refresh came to, in words. */
export function refreshWords(r) {
  switch (r?.state) {
    case 'committed':
      return r.files.includes('inframan.yaml')
        ? `Committed ${r.files.join(', ')}. The builder app releases with them before the builders' next run.`
        : `Committed ${r.files.join(', ')}. Nothing is released: the builders read .rak/ as they run.`;
    case 'up_to_date':
      return 'Already up to date: nothing was committed.';
    case 'skipped':
    case 'failed':
      return r.why || 'Nothing was committed.';
    default:
      return '';
  }
}

/**
 * Brings a project's builders to the template's instructions and tools
 * without a build, with why: the commit RAK makes before each build after
 * the first, to the project's repository. What it does is said first; once
 * asked, what it came to.
 */
export default function RefreshBuildersDialog({ open, project, onClose, onRefreshed }) {
  const reasonId = useId();
  const hintId = useId();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [result, setResult] = useState(null);
  useEffect(() => {
    if (open) {
      setReason('');
      setError(null);
      setBusy(false);
      setResult(null);
    }
  }, [open]);

  const valid = reason.trim().length >= MIN_REFRESH_REASON;
  const submit = async (e) => {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    setError(null);
    try {
      const got = await refreshBuilders([project.id], reason.trim());
      setResult(got?.refreshes?.[0] ?? null);
      setBusy(false);
      onRefreshed?.();
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      busy={busy}
      title={`Refresh ${project?.name ?? 'the project'}’s builders?`}
      description="RAK commits its builders’ instructions and tools as the template has them now to the project’s repository, as it does before each build. Nothing of the app changes."
      className="admin-move-dialog"
    >
      {result ? (
        <div className="stack">
          <p role="status">{refreshWords(result)}</p>
          <div className="dialog-footer">
            <Button variant="primary" onClick={onClose}>
              Done
            </Button>
          </div>
        </div>
      ) : (
        <form className="stack" onSubmit={submit}>
          <ul className="admin-move-points">
            <li>One commit to the project’s main branch. Its builder app releases with it; the customer’s app does not.</li>
            <li>A project with a build under way is left: that build makes the same commit.</li>
          </ul>
          <label className="field" htmlFor={reasonId}>
            <span className="field-label">Why refresh them?</span>
            <input
              id={reasonId}
              className="input"
              type="text"
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder="Turn the builders’ cache disk off"
              aria-describedby={hintId}
              required
            />
          </label>
          <p id={hintId} className="muted small">
            Kept in the audit log with the commit.
          </p>
          <ErrorNote error={error} compact />
          <div className="dialog-footer">
            <Button variant="ghost" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" busy={busy} disabled={!valid}>
              Refresh them
            </Button>
          </div>
        </form>
      )}
    </Dialog>
  );
}
