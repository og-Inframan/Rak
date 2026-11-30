import Icon from '../../components/Icon.jsx';
import { ButtonLink } from '../../components/ui.jsx';
import { clock, displayURL, safeHref } from '../../lib/format.js';

/** How a notice reads, by what it tells. */
const TONES = {
  live: { tone: 'ok', icon: 'check', label: 'Live' },
  all_live: { tone: 'ok', icon: 'rocket', label: 'All live' },
  change_live: { tone: 'ok', icon: 'check', label: 'Change live' },
  moved: { tone: 'ok', icon: 'rocket', label: 'Moved' },
  restored: { tone: 'ok', icon: 'check', label: 'Went back' },
  restore_failed: { tone: 'err', icon: 'alert', label: 'Couldn’t go back' },
  failed: { tone: 'err', icon: 'alert', label: 'Didn’t go live' },
};

/**
 * A change plan's step, as a notice of it says (docs/plans/change-plans.md):
 * the step of the plan and how many it has. A change of one step, and a
 * notice from before plans, name none.
 */
export function noticeChangeStep(data = {}) {
  const step = Number(data.change_step ?? (data.build_kind === 'change' ? data.step : 0)) || 0;
  const steps = Number(data.change_steps ?? (data.build_kind === 'change' ? data.steps : 0)) || 0;
  return { step, steps };
}

/**
 * How a notice reads: a change plan's step live reads as a step of the first
 * build does, the plan's end as its end; a change of one step as before.
 */
export function noticeLook(data = {}) {
  const event = data.event;
  if (event === 'change_live' || event === 'change_step_live' || event === 'change_done' || event === 'plan_live') {
    const { step, steps } = noticeChangeStep(data);
    if (steps > 1 && step > 0 && step < steps && event !== 'change_done' && event !== 'plan_live') {
      return { tone: 'ok', icon: 'check', label: `Step ${step} of ${steps} live` };
    }
    if (steps > 1 || event === 'change_done' || event === 'plan_live') return { tone: 'ok', icon: 'rocket', label: 'Change live' };
  }
  return TONES[event] ?? { tone: 'info', icon: 'spark', label: 'Update' };
}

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
  const look = noticeLook(data);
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
