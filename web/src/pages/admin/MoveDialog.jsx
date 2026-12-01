import { useEffect, useId, useState } from 'react';
import { moveToEngine } from '../../api/admin.js';
import Dialog from '../../components/Dialog.jsx';
import { Button, ErrorNote } from '../../components/ui.jsx';

/** The shortest reason a move is asked for with (the api's too). */
export const MIN_MOVE_REASON = 3;

/**
 * Asks for apps' moves onto rak-engine, with why: one app (`project`), or
 * every app still on Go (`every`, with how many there are). The reason, and
 * each move asked for, are kept in the audit log. What a move does is said
 * first: RAK's work on a customer's live app, which changes nothing until it
 * passes its checks.
 */
export default function MoveDialog({ open, project, every = 0, onClose, onMoved }) {
  const reasonId = useId();
  const hintId = useId();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  useEffect(() => {
    if (open) {
      setReason('');
      setError(null);
      setBusy(false);
    }
  }, [open]);

  const valid = reason.trim().length >= MIN_MOVE_REASON;
  const what = project ? project.name : `every app on Go (${every})`;
  const submit = async (e) => {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    setError(null);
    try {
      const got = await moveToEngine(project ? [project.id] : [], reason.trim());
      onMoved?.(got?.moves ?? []);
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
      title={project ? `Move ${project.name} to rak-engine?` : 'Move every Go app to rak-engine?'}
      description="RAK’s builder writes the app’s backend as backend/app.yaml, copies its data, and opens a pull request. RAK checks it, merges and releases it, then checks the live app."
      className="admin-move-dialog"
    >
      <form className="stack" onSubmit={submit}>
        <ul className="admin-move-points">
          <li>The app stays live as it is while it moves, and its old tables are never changed.</li>
          <li>Only once its checks pass is it on rak-engine. A move that falls short changes nothing of the app.</li>
          <li>Moves run one at a time. RAK pays for them: the owner is charged nothing, and told once the app has moved.</li>
        </ul>
        <label className="field" htmlFor={reasonId}>
          <span className="field-label">Why move {what}?</span>
          <input
            id={reasonId}
            className="input"
            type="text"
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder="Its backend is a few routes the engine says"
            aria-describedby={hintId}
            required
          />
        </label>
        <p id={hintId} className="muted small">
          Kept in the audit log with each move.
        </p>
        <ErrorNote error={error} compact />
        <div className="dialog-footer">
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!valid}>
            {project ? 'Move it' : 'Move them'}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
