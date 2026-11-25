import { Link } from 'react-router-dom';

export default function NotFound() {
  return (
    <section className="state" aria-labelledby="not-found-title">
      <h1 id="not-found-title">This page is not here</h1>
      <p className="muted">The address may be mistyped, or the page has moved.</p>
      <Link to="/" className="button">
        Go to the home page
      </Link>
    </section>
  );
}
