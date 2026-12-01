import { useCallback, useEffect, useId, useState } from 'react';
import { Link } from 'react-router-dom';
import { connectPayments, disconnectPayments, getPayments, keyMode, newWebhookSecret } from '../../api/appPayments.js';
import Icon from '../../components/Icon.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import '../../styles/payments.css';

/** The words of a key's mode. */
export const MODE_WORDS = { test: 'Test mode', live: 'Live mode' };

/** What the form says of a key id as it is typed: its mode, or what is wrong. */
export function keyIdNote(keyId) {
  const typed = (keyId ?? '').trim();
  if (!typed) return null;
  const mode = keyMode(typed);
  if (mode === 'test') return { mode, text: 'A test key: no money moves, and Razorpay’s test cards and UPI pay.' };
  if (mode === 'live') return { mode, text: 'A live key: customers pay real money into your Razorpay account.' };
  return { mode: null, text: 'A Razorpay key id starts with rzp_test_ or rzp_live_.' };
}

function Kicker() {
  return (
    <div className="card-head">
      <span className="card-kicker">
        <Icon name="lock" size={14} />
        Razorpay
      </span>
    </div>
  );
}

/** The form that connects (or changes) the keys. */
function KeysForm({ projectId, connected, onConnected, onCancel }) {
  const keyIdField = useId();
  const keySecretField = useId();
  const hookField = useId();
  const keyHint = useId();
  const [keyId, setKeyId] = useState('');
  const [keySecret, setKeySecret] = useState('');
  const [webhookSecret, setWebhookSecret] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState(null);
  const note = keyIdNote(keyId);

  const submit = async (e) => {
    e.preventDefault();
    setError(null);
    if (!keyMode(keyId) || !keySecret.trim() || !webhookSecret.trim()) return;
    setSaving(true);
    try {
      const card = await connectPayments(projectId, { keyId: keyId.trim(), keySecret: keySecret.trim(), webhookSecret: webhookSecret.trim() });
      // The keys are not kept here either once they are sent.
      setKeySecret('');
      onConnected(card, webhookSecret.trim());
    } catch (err) {
      setError(err);
    } finally {
      setSaving(false);
    }
  };

  return (
    <form className="payments-form" onSubmit={submit} aria-label="Connect Razorpay">
      <p className="muted small">
        In Razorpay’s dashboard, open <strong>Account &amp; Settings → API Keys</strong> and generate a key. Paste its key
        id and key secret here. RAK hands them to the platform your app runs on, which keeps them as your app’s secrets:
        RAK keeps no copy, and never shows them again.
      </p>
      <div className="field">
        <label className="field-label" htmlFor={keyIdField}>
          Key id
        </label>
        <input
          id={keyIdField}
          className="input"
          autoComplete="off"
          spellCheck="false"
          placeholder="rzp_test_…"
          value={keyId}
          onChange={(e) => setKeyId(e.target.value)}
          aria-describedby={note ? keyHint : undefined}
          aria-invalid={note && !note.mode ? true : undefined}
          required
        />
        {note ? (
          <span id={keyHint} className={`field-hint${note.mode ? '' : ' is-error'}`}>
            {note.mode ? <Badge tone={note.mode === 'live' ? 'ok' : 'accent'}>{MODE_WORDS[note.mode]}</Badge> : null} {note.text}
          </span>
        ) : null}
      </div>
      <div className="field">
        <label className="field-label" htmlFor={keySecretField}>
          Key secret
        </label>
        <input
          id={keySecretField}
          className="input"
          type="password"
          autoComplete="off"
          value={keySecret}
          onChange={(e) => setKeySecret(e.target.value)}
          required
        />
      </div>
      <div className="field">
        <label className="field-label" htmlFor={hookField}>
          Webhook secret
        </label>
        <div className="payments-secret-row">
          <input
            id={hookField}
            className="input"
            autoComplete="off"
            spellCheck="false"
            value={webhookSecret}
            onChange={(e) => setWebhookSecret(e.target.value)}
            required
          />
          <Button variant="ghost" size="sm" onClick={() => setWebhookSecret(newWebhookSecret())}>
            Make one
          </Button>
        </div>
        <span className="field-hint">
          Any secret you choose: give the same one to the webhook you add in Razorpay’s dashboard, below once connected.
        </span>
      </div>
      <ErrorNote error={error} compact />
      <div className="payments-actions">
        <Button type="submit" variant="primary" busy={saving} disabled={!keyMode(keyId) || !keySecret.trim() || !webhookSecret.trim()}>
          {connected ? 'Save the new keys' : 'Connect Razorpay'}
        </Button>
        {onCancel ? (
          <Button variant="ghost" onClick={onCancel} disabled={saving}>
            Cancel
          </Button>
        ) : null}
      </div>
    </form>
  );
}

/** What to do in Razorpay's dashboard once connected: the webhook. */
function WebhookSteps({ card, webhookSecret }) {
  const [copied, setCopied] = useState(false);
  if (!card.webhook_url) {
    return <p className="muted small">The webhook’s address is shown here once your app is live.</p>;
  }
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(card.webhook_url);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };
  return (
    <div className="payments-webhook">
      <p className="small">
        <strong>One more step in Razorpay’s dashboard:</strong> under <strong>Account &amp; Settings → Webhooks</strong>,
        add a webhook with this address, {webhookSecret ? 'the webhook secret you just chose' : 'the webhook secret you gave RAK'}, and
        these events. It tells your app of a payment even when a customer closes the page before it finishes.
      </p>
      <div className="payments-url">
        <code>{card.webhook_url}</code>
        {navigator.clipboard ? (
          <Button variant="ghost" size="sm" icon={copied ? 'check' : 'copy'} onClick={copy} aria-label="Copy the webhook address">
            {copied ? 'Copied' : 'Copy'}
          </Button>
        ) : null}
      </div>
      {webhookSecret ? (
        <p className="small">
          Webhook secret: <code>{webhookSecret}</code>
        </p>
      ) : null}
      <ul className="payments-events" aria-label="Webhook events">
        {(card.webhook_events ?? []).map((e) => (
          <li key={e}>
            <code>{e}</code>
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * Online payments of a live app through its owner's own Razorpay account
 * (rak/api/internal/web/app_payments.go), the project page's Payments
 * section: customers pay an order in the app with UPI, a card, netbanking or
 * a wallet, into the owner's account. Go Live and Pro; a Free app's card says
 * what Go Live adds. RAK keeps only that it is connected, the keys' mode and
 * when. Customers pay in one of the project's apps today, the one at the
 * project's own address: where the project has others, `payingApp` names it.
 * Where the api has no such route, `nothing` is shown.
 */
export default function Payments({ projectId, payingApp = '', nothing = null }) {
  const titleId = useId();
  const [card, setCard] = useState(null);
  const [gone, setGone] = useState(false);
  const [loadError, setLoadError] = useState(null);
  const [editing, setEditing] = useState(false);
  const [justSecret, setJustSecret] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [disconnecting, setDisconnecting] = useState(false);
  const [disconnectError, setDisconnectError] = useState(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      setCard(await getPayments(projectId));
    } catch (err) {
      if (err?.status === 401) return;
      // An api from before online payments has no such route: nothing to show.
      if (err?.status === 404) setGone(true);
      else setLoadError(err);
    }
  }, [projectId]);

  useEffect(() => {
    setCard(null);
    setGone(false);
    load();
  }, [load]);

  if (gone) return nothing;
  if (loadError) {
    return (
      <Card className="payments-card" aria-labelledby={titleId}>
        <Kicker />
        <h2 id={titleId} className="card-title">
          Online payments
        </h2>
        <ErrorNote error={loadError} title="Your online payments didn't load." onRetry={load} compact />
      </Card>
    );
  }
  if (!card) {
    return (
      <Card className="payments-card" aria-busy="true" aria-label="Loading online payments">
        <Skeleton width="40%" height={14} />
        <Skeleton width="80%" height={14} />
      </Card>
    );
  }

  if (card.reason === 'not_set_up') {
    return (
      <Card className="payments-card payments-quiet" aria-labelledby={titleId}>
        <Kicker />
        <h2 id={titleId} className="card-title">
          Online payments
        </h2>
        <p className="muted small">Online payments aren’t set up on this RAK yet.</p>
      </Card>
    );
  }

  if (card.reason === 'plan') {
    return (
      <Card className="payments-card" aria-labelledby={titleId}>
        <Kicker />
        <h2 id={titleId} className="card-title">
          Online payments
        </h2>
        <p className="muted small">
          {card.plan_name || 'Go Live'} lets customers pay in your app with UPI, cards, netbanking or a wallet, straight
          into your own Razorpay account.
        </p>
        <Link to="/pricing" className="payments-plan-link">
          See the plans
          <Icon name="arrowRight" size={14} />
        </Link>
      </Card>
    );
  }

  const disconnect = async () => {
    setDisconnecting(true);
    setDisconnectError(null);
    try {
      setCard(await disconnectPayments(projectId));
      setConfirming(false);
      setJustSecret('');
    } catch (err) {
      setDisconnectError(err);
    } finally {
      setDisconnecting(false);
    }
  };

  return (
    <Card className="payments-card" aria-labelledby={titleId}>
      <Kicker />
      <h2 id={titleId} className="card-title">
        Online payments
      </h2>
      {payingApp ? (
        <p className="muted small">
          Customers pay in <strong>{payingApp}</strong>. Your other apps don’t take online payments yet.
        </p>
      ) : null}
      {card.reason === 'no_server' ? (
        <p className="muted small">
          Customers can pay online once your app saves orders: connect Razorpay here after the step that saves them is
          live. Ask the planner to add online payment to your app.
        </p>
      ) : card.connected && !editing ? (
        <>
          <div className="payments-state" role="status">
            <Badge tone={card.mode === 'live' ? 'ok' : 'accent'}>{MODE_WORDS[card.mode] ?? 'Connected'}</Badge>
            <span className="small">Razorpay is connected{card.connected_at ? ` since ${new Date(card.connected_at).toLocaleDateString()}` : ''}.</span>
          </div>
          {card.mode === 'test' ? (
            <p className="muted small">
              Test mode moves no money: pay with Razorpay’s test cards and UPI to try it. Once Razorpay has finished your
              account’s KYC, connect your live keys here.
            </p>
          ) : (
            <p className="muted small">Customers pay real money into your Razorpay account. Refund an order from your app’s admin page.</p>
          )}
          <WebhookSteps card={card} webhookSecret={justSecret} />
          {confirming ? (
            <div className="payments-confirm" role="group" aria-label="Disconnect Razorpay?">
              <p className="small">
                Your app stops taking payments online, and RAK takes the keys out of it. Orders already paid stay paid.
              </p>
              <ErrorNote error={disconnectError} compact />
              <div className="payments-actions">
                <Button variant="danger" busy={disconnecting} onClick={disconnect}>
                  Disconnect
                </Button>
                <Button variant="ghost" onClick={() => setConfirming(false)} disabled={disconnecting}>
                  Keep it
                </Button>
              </div>
            </div>
          ) : (
            <div className="payments-actions">
              <Button variant="secondary" size="sm" icon="key" onClick={() => setEditing(true)}>
                Change keys
              </Button>
              <Button variant="ghost" size="sm" onClick={() => setConfirming(true)}>
                Disconnect
              </Button>
            </div>
          )}
        </>
      ) : (
        <>
          {!card.connected ? (
            <p className="muted small">
              Let customers pay in your app with UPI, cards, netbanking or a wallet, straight into your own Razorpay
              account. You need a Razorpay account; for real payments, one whose KYC Razorpay has finished.
            </p>
          ) : null}
          <KeysForm
            projectId={projectId}
            connected={card.connected}
            onConnected={(next, secret) => {
              setCard(next);
              setEditing(false);
              setJustSecret(secret);
            }}
            onCancel={card.connected ? () => setEditing(false) : null}
          />
        </>
      )}
    </Card>
  );
}
