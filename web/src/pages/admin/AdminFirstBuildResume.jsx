import { useEffect, useState } from 'react';
import { resumeBuildForCustomer } from '../../api/admin.js';
import { Button, Card, ErrorNote } from '../../components/ui.jsx';

/** Where a first build stopped, in a sentence: "Steps 1 to 2 are live; step 3 of 5 didn’t make it." */
export function stoppedWords(step, steps = 0) {
  const live = step - 1 > 1 ? `Steps 1 to ${step - 1} are live` : 'Step 1 is live';
  return `${live}; step ${step}${steps > 0 ? ` of ${steps}` : ''} didn’t make it.`;
}

/**
 * A first build that stopped part-way (the project read's first_build_resume,
 * {step, steps}): Try again from step N on the customer's behalf
 * (api/internal/web/first_build_resume.go). Their credits pay, their chat
 * says RAK support started it, and the audit log keeps who did. A refusal
 * is said in place; once the build is queued, `onResumed` reads the page
 * again. Nothing is shown where there is no such build.
 */
export default function AdminFirstBuildResume({ project, resume, onResumed }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [done, setDone] = useState('');
  useEffect(() => {
    setError(null);
  }, [resume?.step]);
  const step = Number(resume?.step);
  const shown = Number.isInteger(step) && step >= 1;
  if (!shown && !done) return null;

  const tryAgain = async () => {
    setBusy(true);
    setError(null);
    try {
      await resumeBuildForCustomer(project.id);
      setDone(`Tried again for the customer: step ${step} is queued.`);
      onResumed?.();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card aria-label="The first build stopped">
      <h2 className="card-title">The first build stopped</h2>
      {shown ? (
        <>
          <p>{stoppedWords(step, Number(resume?.steps) || 0)}</p>
          <p className="muted small">
            Try again builds it from step {step}, as the customer’s own button does. Their credits pay, their chat says RAK support
            started it, and it is kept in the audit log with your name.
          </p>
          <div className="admin-actions">
            <Button variant="primary" size="sm" icon="play" busy={busy} onClick={tryAgain}>
              {`Try again from step ${step}`}
            </Button>
          </div>
          <ErrorNote error={error} title="Refused, as it would be for the customer" compact />
        </>
      ) : null}
      {done ? <p role="status">{done}</p> : null}
    </Card>
  );
}
