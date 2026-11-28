import Icon from '../../components/Icon.jsx';
import { ButtonLink } from '../../components/ui.jsx';
import { clock, displayURL, safeHref } from '../../lib/format.js';

/** How a notice reads, by what it tells. */
const TONES = {
  live: { tone: 'ok', icon: 'check', label: 'Live' },
  all_live: { tone: 'ok', icon: 'rocket', label: 'All live' },
  change_live: { tone: 'ok', icon: 'check', label: 'Change live' },
  moved: { tone: 'ok', icon: 'rocket', label: 'Moved' },
  failed: { tone: 'err', icon: 'alert', label: 'Didn’t go live' },
};

/** The sentence, its address as a link where it says it. */
function Sentence({ text, url }) {
  const href = safeHref(url);
  const at = href && url ? text.indexOf(url) : -1;
  if (at < 0) return text;
  return (
    <>
      {text.slice(0, at)}
      <a href={href} target="_blank" rel="noopener noreferrer">
        {displayURL(url)}
      </a>
      {text.slice(at + url.length)}
    </>
  );
}

/**
 * RAK's own word in the conversation as the customer's build moves on (a
 * step live and what is built next, a change live, a build that did not make
 * it): a status line with its sentence, and the app's link as a button.
 */
export default function Notice({ item }) {
  const data = item.data ?? {};
  const look = TONES[data.event] ?? { tone: 'info', icon: 'spark', label: 'Update' };
  const text = item.text || data.sentence || '';
  const href = safeHref(data.url);
  const at = clock(item.at);
  return (
    <article className={`msg msg-notice is-${look.tone}`} aria-label="From RAK" data-notice-event={data.event || undefined}>
      <span className="notice-icon" aria-hidden="true">
        <Icon name={look.icon} size={15} />
      </span>
      <div className="notice-body">
        <p className="notice-head">
          <span className="notice-label">{look.label}</span>
          <span className="notice-from">
            From RAK
            {at ? (
              <>
                {' · '}
                <time dateTime={item.at}>{at}</time>
              </>
            ) : null}
          </span>
        </p>
        <p className="notice-text">
          <Sentence text={text} url={data.url} />
        </p>
        {href ? (
          <div className="notice-actions">
            <ButtonLink
              size="sm"
              variant={look.tone === 'ok' ? 'primary' : 'secondary'}
              href={href}
              target="_blank"
              rel="noopener noreferrer"
              iconAfter="external"
            >
              Open your app
            </ButtonLink>
          </div>
        ) : null}
      </div>
    </article>
  );
}
