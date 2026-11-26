import { useEffect, useState } from 'react';
import { acceptPush, declinePush, offerPush } from '../lib/push.js';
import Icon from './Icon.jsx';
import { Button } from './ui.jsx';
import '../styles/notify.css';

/**
 * "Get a ping on your phone when it's ready?", offered as a build starts
 * (docs/plans/live-build/R4.md): once a browser, never again once declined,
 * and nothing where pings can't be had. On an iPhone not opened from the
 * Home Screen it says how to get them there. With installOnly it says that
 * alone: the project page asks its question in R3's words (Moments.jsx).
 */
export default function PushOffer({ installOnly = false }) {
  const [offer, setOffer] = useState(null);
  const [state, setState] = useState('idle'); // idle | busy | on | denied | error | gone

  useEffect(() => {
    let live = true;
    offerPush()
      .then((o) => {
        if (live) setOffer(o);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, []);

  if (!offer || state === 'gone' || (installOnly && offer.kind !== 'install')) return null;

  const no = () => {
    declinePush();
    setState('gone');
  };
  const yes = async () => {
    setState('busy');
    try {
      setState(await acceptPush());
    } catch {
      setState('error');
    }
  };

  if (state === 'on') {
    return (
      <p className="note note-ok push-offer-done" role="status">
        <Icon name="bell" size={16} />
        <span>You’re all set. We’ll ping you here when there’s news. 🔔</span>
      </p>
    );
  }

  if (offer.kind === 'install') {
    return (
      <section className="card push-offer" aria-labelledby="push-offer-title">
        <span className="push-offer-icon" aria-hidden="true">
          <Icon name="bell" size={18} />
        </span>
        <div className="push-offer-words">
          <h2 id="push-offer-title" className="push-offer-title">
            Want a ping on your iPhone when it’s ready?
          </h2>
          <p className="muted small">
            On an iPhone, pings only come to RAK on your Home Screen. Tap Share, then Add to Home Screen, and open RAK
            from there.
          </p>
          <div className="push-offer-actions">
            <Button variant="ghost" size="sm" onClick={no}>
              Not now
            </Button>
          </div>
        </div>
      </section>
    );
  }

  return (
    <section className="card push-offer" aria-labelledby="push-offer-title">
      <span className="push-offer-icon" aria-hidden="true">
        <Icon name="bell" size={18} />
      </span>
      <div className="push-offer-words">
        <h2 id="push-offer-title" className="push-offer-title">
          Get a ping on your phone when it’s ready?
        </h2>
        <p className="muted small">
          Building takes a little while. Go do your thing: we’ll ping this device when a step goes live and when your app
          is ready.
        </p>
        {state === 'denied' ? (
          <p className="small push-offer-note" role="status">
            Your browser said no to pings. You can allow them in its settings for this site.
          </p>
        ) : null}
        {state === 'error' ? (
          <p className="small push-offer-note" role="alert">
            That didn’t work. Try again in a moment.
          </p>
        ) : null}
        <div className="push-offer-actions">
          <Button variant="primary" size="sm" icon="bell" onClick={yes} busy={state === 'busy'}>
            Ping me
          </Button>
          <Button variant="ghost" size="sm" onClick={no} disabled={state === 'busy'}>
            No thanks
          </Button>
        </div>
      </div>
    </section>
  );
}
