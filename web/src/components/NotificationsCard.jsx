import { useCallback, useEffect, useState } from 'react';
import { getNotifications, setEmailNotices } from '../api/notifications.js';
import { acceptPush, pushState, unsubscribePush } from '../lib/push.js';
import Icon from './Icon.jsx';
import { Card, ErrorNote, Skeleton } from './ui.jsx';
import '../styles/notify.css';

/** A switch: a checkbox that looks like one. */
function Switch({ id, checked, disabled, busy, onChange, label, hint }) {
  return (
    <div className="notify-row">
      <label className="notify-label" htmlFor={id}>
        <span className="notify-name">{label}</span>
        {hint ? <span className="notify-hint">{hint}</span> : null}
      </label>
      <input
        id={id}
        type="checkbox"
        role="switch"
        className="switch"
        checked={checked}
        disabled={disabled || busy}
        aria-busy={busy || undefined}
        onChange={(e) => onChange(e.target.checked)}
      />
    </div>
  );
}

const PUSH_HINT = {
  on: 'This device gets a ping when a step goes live, when your app is ready, and when RAK needs you.',
  off: 'A ping on this device when a step goes live, when your app is ready, and when RAK needs you.',
  denied: 'Your browser blocks pings from RAK. Allow them in its settings for this site, then come back.',
  install: 'On an iPhone, pings only come to RAK on your Home Screen. Tap Share, then Add to Home Screen, and open RAK from there.',
  unsupported: 'This browser can’t show pings. Try RAK in Chrome, Edge, Firefox or Safari.',
};

/**
 * The account page's notifications: pings on this device and emails, each
 * on or off. Nothing shows where RAK can send neither.
 */
export default function NotificationsCard() {
  const [info, setInfo] = useState(null);
  const [push, setPush] = useState(null);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState('');

  const load = useCallback(async () => {
    setError(null);
    try {
      const [n, p] = await Promise.all([getNotifications(), pushState()]);
      setInfo(n);
      setPush(p);
    } catch (err) {
      setError(err);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  if (error) return <ErrorNote error={error} title="Your notifications didn't load." onRetry={load} compact />;
  if (!info) {
    return (
      <Card aria-busy="true" aria-label="Loading your notifications">
        <Skeleton width="40%" height={18} />
        <Skeleton width="80%" height={12} />
      </Card>
    );
  }
  const showPush = info.push.available && push !== 'unavailable';
  if (!showPush && !info.email.available) return null;

  const togglePush = async (on) => {
    setBusy('push');
    setError(null);
    try {
      if (on) setPush(await acceptPush());
      else {
        await unsubscribePush();
        setPush('off');
      }
    } catch (err) {
      setError(err);
    } finally {
      setBusy('');
    }
  };
  const toggleEmail = async (on) => {
    setBusy('email');
    try {
      setInfo(await setEmailNotices(on));
    } catch (err) {
      setError(err);
    } finally {
      setBusy('');
    }
  };

  return (
    <Card className="notify-card" aria-labelledby="notify-title">
      <span className="card-kicker">
        <Icon name="bell" size={14} />
        Notifications
      </span>
      <h2 id="notify-title" className="card-title">
        Hear when your app is ready
      </h2>
      {showPush ? (
        <Switch
          id="notify-push"
          label="Pings on this device"
          hint={PUSH_HINT[push] ?? PUSH_HINT.off}
          checked={push === 'on'}
          disabled={push === 'denied' || push === 'install' || push === 'unsupported'}
          busy={busy === 'push'}
          onChange={togglePush}
        />
      ) : null}
      {info.email.available ? (
        <Switch
          id="notify-email"
          label="Emails"
          hint={`To ${info.email.address}: when your app is live, when a build needs you, and steps you didn’t see on the page. A few an hour at most.`}
          checked={info.email.on}
          busy={busy === 'email'}
          onChange={toggleEmail}
        />
      ) : null}
    </Card>
  );
}
