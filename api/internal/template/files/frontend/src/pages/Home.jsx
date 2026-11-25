import { useEffect } from 'react';
import { APP_NAME } from '../app.js';

// The page the app shows until its first screens are built.
export default function Home() {
  useEffect(() => {
    document.title = `${APP_NAME} is on its way`;
  }, []);
  return (
    <section className="coming" aria-labelledby="coming-title">
      <span className="coming__mark" aria-hidden="true" />
      <h1 id="coming-title">Your app is on its way</h1>
      <p className="muted">It is being built right now. This page is replaced by the app as soon as its first screens are live.</p>
    </section>
  );
}
