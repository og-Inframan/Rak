import { useCallback, useEffect, useRef, useState } from 'react';
import { connectWhatsApp, disconnectWhatsApp, getWhatsApp } from '../api/whatsapp.js';
import Dialog from './Dialog.jsx';
import Icon from './Icon.jsx';
import { Button, ButtonLink, Card, ErrorNote, Skeleton } from './ui.jsx';
import '../styles/whatsapp.css';

/** How often the card looks again while a Connect WhatsApp link is open. */
export const LINK_POLL_MS = 3000;

function chatURLOf(number) {
  const digits = String(number || '').replace(/\D/g, '');
  return digits ? `https://wa.me/${digits}` : '';
}

/**
 * The account page's WhatsApp: connect the account's number, so its apps
 * can be made and changed by chatting there and their updates come there
 * too. Nothing shows where RAK is not on WhatsApp.
 */
export default function WhatsAppCard() {
  const [info, setInfo] = useState(null);
  const [error, setError] = useState(null);
  const [link, setLink] = useState(null);
  const [busy, setBusy] = useState('');
  const [asking, setAsking] = useState(false);
  const [actionError, setActionError] = useState(null);
  const cancelRef = useRef(null);

  const load = useCallback(async () => {
    setError(null);
    try {
      setInfo(await getWhatsApp());
    } catch (err) {
      setError(err);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  // While a link is open, look again until the number is connected, or the
  // link has run out.
  useEffect(() => {
    if (!link) return undefined;
    let stopped = false;
    const tick = async () => {
      if (stopped) return;
      if (link.expiresAt && Date.now() > new Date(link.expiresAt).getTime()) {
        setLink((l) => (l ? { ...l, expired: true } : l));
        return;
      }
      try {
        const next = await getWhatsApp();
        if (stopped) return;
        setInfo(next);
        if (next.linked) setLink(null);
      } catch {
        // Looked at again at the next tick.
      }
    };
    const timer = setInterval(tick, LINK_POLL_MS);
    return () => {
      stopped = true;
      clearInterval(timer);
    };
  }, [link]);

  if (error) return <ErrorNote error={error} title="Your WhatsApp didn't load." onRetry={load} compact />;
  if (!info) {
    return (
      <Card aria-busy="true" aria-label="Loading your WhatsApp">
        <Skeleton width="40%" height={18} />
        <Skeleton width="80%" height={12} />
      </Card>
    );
  }
  if (!info.available && !info.linked) return null;

  const connect = async () => {
    setBusy('connect');
    setActionError(null);
    try {
      setLink(await connectWhatsApp());
    } catch (err) {
      setActionError(err);
    } finally {
      setBusy('');
    }
  };

  const disconnect = async () => {
    setBusy('disconnect');
    setActionError(null);
    try {
      await disconnectWhatsApp();
      setAsking(false);
      setLink(null);
      await load();
    } catch (err) {
      setActionError(err);
      setAsking(false);
    } finally {
      setBusy('');
    }
  };

  const chat = chatURLOf(info.number);

  return (
    <Card className="whatsapp-card" id="whatsapp" aria-labelledby="whatsapp-title">
      <span className="card-kicker">
        <Icon name="chat" size={14} />
        WhatsApp
      </span>
      <h2 id="whatsapp-title" className="card-title">
        {info.linked ? 'You chat with RAK on WhatsApp' : 'Chat with RAK on WhatsApp'}
      </h2>

      {info.linked ? (
        <>
          <p>
            Your number: <span className="whatsapp-number">{info.linked.number}</span>
          </p>
          <p className="muted small">
            {info.linked.updates
              ? 'Your apps’ updates come there too: when a step goes live, when your app is ready, and when something goes wrong. Send stop to RAK to pause them.'
              : 'You paused the updates there. Send start to RAK on WhatsApp to have them again.'}
          </p>
          <div className="whatsapp-actions">
            {chat ? (
              <ButtonLink variant="primary" href={chat} target="_blank" rel="noopener noreferrer" icon="chat">
                Open the chat
              </ButtonLink>
            ) : null}
            {info.whatsappOnly ? null : (
              <Button variant="ghost" onClick={() => setAsking(true)} busy={busy === 'disconnect'}>
                Disconnect
              </Button>
            )}
          </div>
          {info.whatsappOnly ? (
            <p className="muted small">This account was made on WhatsApp, so its number stays connected: it is how you sign in.</p>
          ) : null}
        </>
      ) : link ? (
        <div className="whatsapp-link" role="status">
          {link.expired ? (
            <>
              <p>That link has run out. Make a new one to connect.</p>
              <div className="whatsapp-actions">
                <Button variant="primary" onClick={connect} busy={busy === 'connect'}>
                  Make a new link
                </Button>
              </div>
            </>
          ) : (
            <>
              <p>
                Open WhatsApp and send the message it types in for you. This page sees it once it arrives. The link
                works for 10 minutes.
              </p>
              <div className="whatsapp-actions">
                <ButtonLink variant="primary" href={link.url} target="_blank" rel="noopener noreferrer" icon="external">
                  Open WhatsApp
                </ButtonLink>
              </div>
              <p className="muted small">
                On another phone? Send <span className="whatsapp-code">{link.code}</span> to {link.number} on WhatsApp.
              </p>
            </>
          )}
        </div>
      ) : (
        <>
          <p className="muted">
            Make and change your apps by chatting with RAK on WhatsApp, in English or Hindi, and hear there when they go
            live.
          </p>
          <div className="whatsapp-actions">
            <Button variant="primary" onClick={connect} busy={busy === 'connect'} icon="chat">
              Connect WhatsApp
            </Button>
          </div>
        </>
      )}

      <ErrorNote error={actionError} compact />

      <Dialog
        open={asking}
        onClose={() => setAsking(false)}
        busy={busy === 'disconnect'}
        title="Disconnect WhatsApp?"
        description="RAK forgets this number. Your apps and their chats stay, and updates no longer come to WhatsApp. You can connect it again any time."
        initialFocus={cancelRef}
        footer={
          <>
            <Button ref={cancelRef} variant="secondary" onClick={() => setAsking(false)} disabled={busy === 'disconnect'}>
              Keep it
            </Button>
            <Button variant="danger" onClick={disconnect} busy={busy === 'disconnect'}>
              Disconnect
            </Button>
          </>
        }
      />
    </Card>
  );
}
