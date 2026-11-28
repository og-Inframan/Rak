import { useEffect, useRef, useState } from 'react';
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import { whatsappSignIn } from '../api/whatsapp.js';
import { useAuth } from '../auth/AuthContext.jsx';
import { Page } from '../components/Layout.jsx';
import { Spinner } from '../components/Icon.jsx';
import { ErrorNote } from '../components/ui.jsx';
import { safeNext } from '../lib/format.js';
import '../styles/whatsapp.css';

/** The address of the page a sign-in link from RAK's WhatsApp chat opens. */
export const WHATSAPP_SIGNIN_PATH = '/signin/whatsapp';

/**
 * A sign-in link from RAK's WhatsApp chat: its token is spent once, by a
 * POST from this page (a link a chat app opens ahead to show a preview spends
 * nothing), and the browser is signed in as the account the chat is.
 */
export default function WhatsAppSignIn() {
  const auth = useAuth();
  const navigate = useNavigate();
  const location = useLocation();
  const [params] = useSearchParams();
  const [error, setError] = useState(null);
  // The token, read once: it is taken off the address at once, so it is
  // never in the history, and spent once (a page drawn twice asks once).
  const token = useRef(params.get('token') || '');
  const asked = useRef(false);

  useEffect(() => {
    document.title = 'Signing in · RAK';
  }, []);

  useEffect(() => {
    if (location.search) navigate(location.pathname, { replace: true });
  }, [location.pathname, location.search, navigate]);

  // Who is signed in is read first: an answer of that read coming after this
  // sign-in would say no one is.
  const reading = auth.status === 'loading';
  useEffect(() => {
    if (reading || asked.current) return;
    asked.current = true;
    if (!token.current) {
      setError({ message: 'This link is missing its code. Send web to RAK on WhatsApp for a new one.' });
      return;
    }
    whatsappSignIn(token.current)
      .then(({ next, user }) => {
        if (user) auth.signedIn(user);
        else auth.reload();
        navigate(safeNext(next), { replace: true });
      })
      .catch((err) => setError(err));
  }, [reading, auth, navigate]);

  return (
    <Page className="signin-page">
      <div className="whatsapp-signin-card card">
        <h1>{error ? 'This link didn’t sign you in' : 'Signing you in…'}</h1>
        {error ? (
          <>
            <ErrorNote error={error} compact />
            <p className="muted">
              Each link from the chat works once, for half an hour. Send web to RAK on WhatsApp, and it sends you a new
              one.
            </p>
            <p>
              <Link to="/signin" className="link-btn">
                Sign in another way
              </Link>
            </p>
          </>
        ) : (
          <p className="muted">
            <Spinner size={14} /> Opening your apps.
          </p>
        )}
      </div>
    </Page>
  );
}
