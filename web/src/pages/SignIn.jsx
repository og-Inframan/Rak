import { useEffect } from 'react';
import { Navigate, useSearchParams } from 'react-router-dom';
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

  useEffect(() => {
    document.title = 'Sign in · RAK';
  }, []);

  if (auth.status === 'signed_in') return <Navigate to={next} replace />;

  return (
    <Page className="signin-page">
      <div className="signin-card card">
        <h1>Sign in to RAK</h1>
        <p className="muted">Your projects and their conversations are kept with your account.</p>
        {failed ? <ErrorNote error={`Sign-in didn't finish: ${failed}`} compact /> : null}
        <SignInOptions next={next} align="stretch" />
      </div>
    </Page>
  );
}
