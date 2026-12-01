import { Component } from 'react';
import { useWords } from '../i18n/language.jsx';
import Icon from './Icon.jsx';

// What a person sees when a screen fails as it draws (a bug: data read before
// it loaded, a name used before it was given), in place of a blank page.
// main.jsx puts one around the whole app (whole: the app could not open,
// with a button that opens it again), and Layout one around each screen, so
// the header and the tab bar stay and another screen can be opened; going to
// another screen, or Try again, draws it again.
//
// It catches what fails as a screen draws, never an action's error (a tap
// whose call failed): an action catches its own and says it (a toast, the
// form's error).

// A file of the app that a release replaced is gone: opening the app again
// loads the new one.
function isStale(error) {
  return /dynamically imported module|Importing a module script failed|ChunkLoadError/i.test(
    String(error?.message || error?.name || ''),
  );
}

function Crashed({ whole, onRetry }) {
  const t = useWords();
  return (
    <section className={`crash${whole ? ' crash--whole' : ''}`} role="alert" data-crashed="">
      <span className="crash__mark" aria-hidden="true">
        <Icon name="alert" size={28} />
      </span>
      <h1 className="crash__title">{whole ? t('crash.appTitle') : t('crash.title')}</h1>
      <p className="muted">{whole ? t('crash.appText') : t('crash.text')}</p>
      <div className="crash__actions">
        {whole ? (
          <button type="button" className="button" onClick={() => window.location.reload()}>
            {t('crash.reload')}
          </button>
        ) : (
          <>
            <button type="button" className="button" onClick={onRetry}>
              {t('crash.retry')}
            </button>
            <a className="button button--quiet" href="/">
              {t('crash.home')}
            </a>
          </>
        )}
      </div>
    </section>
  );
}

export default class ErrorBoundary extends Component {
  constructor(props) {
    super(props);
    this.state = { error: null };
    this.retry = this.retry.bind(this);
  }

  static getDerivedStateFromError(error) {
    return { error };
  }

  componentDidCatch(error, info) {
    console.error('A screen failed to draw:', error, info?.componentStack || '');
  }

  retry() {
    if (isStale(this.state.error)) {
      window.location.reload();
      return;
    }
    this.setState({ error: null });
  }

  render() {
    if (this.state.error) {
      return <Crashed whole={this.props.whole} onRetry={this.retry} />;
    }
    return this.props.children;
  }
}
