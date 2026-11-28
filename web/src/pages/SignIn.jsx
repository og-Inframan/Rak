import { useEffect, useState } from 'react';
import { Navigate, useSearchParams } from 'react-router-dom';
import { getWhatsAppConfig } from '../api/whatsapp.js';
import { useAuth } from '../auth/AuthContext.jsx';
import { Page } from '../components/Layout.jsx';
import { ErrorNote } from '../components/ui.jsx';
import { safeNext } from '../lib/format.js';
import SignInOptions from './SignInOptions.jsx';

export default function SignIn() {
  const auth = useAuth();
  const [params] = useSearchParams();
  const next = safeNext(params.get('next'));
  // Google's callback may send a person back here with why it did not finish.
  const failed = params.get('error');

  // A hint for whoever made their account on WhatsApp, where RAK is there:
  // a page that cannot ask shows none.
  const [whatsapp, setWhatsApp] = useState(null);

  useEffect(() => {
    document.title = 'Sign in · RAK';
    let live = true;
    getWhatsAppConfig()
      .then((c) => {
        if (live && c.available) setWhatsApp(c);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, []);

  if (auth.status === 'signed_in') return <Navigate to={next} replace />;

  return (
    <Page className="signin-page">
      <div className="signin-card card">
        <h1>Sign in to RAK</h1>
        <p className="muted">Your projects and their conversations are kept with your account.</p>
        {failed ? <ErrorNote error={`Sign-in didn't finish: ${failed}`} compact /> : null}
        <SignInOptions next={next} align="stretch" />
        {whatsapp ? (
          <p className="muted small">
            Made your account on WhatsApp? Send web to RAK{' '}
            {whatsapp.chatURL ? (
              <a href={whatsapp.chatURL} target="_blank" rel="noopener noreferrer">
                on WhatsApp
              </a>
            ) : (
              'on WhatsApp'
            )}
            , and it sends you a link that signs you in.
          </p>
        ) : null}
      </div>
    </Page>
  );
}
