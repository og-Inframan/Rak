import { forwardRef, useId, useState } from 'react';
import Icon, { Spinner } from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Badge, Card } from '../../components/ui.jsx';
import { buildsChange, isActiveBuild, isBackgroundBuild, specSteps, stepOfBuild } from '../../lib/words.js';
import { PaletteStrip } from './cards/palette.jsx';

const SPEC_STATUS = {
  proposed: { label: 'Proposed', tone: 'accent' },
  accepted: { label: 'Approved', tone: 'ok' },
  superseded: { label: 'Replaced', tone: 'neutral' },
};

/**
 * What the customer does next with the plan: pick a palette, then a design
 * (both in the chat), or nothing while it is built.
 * @returns {{title: string, detail?: string, show?: string, showLabel?: string} | null}
 */
export function nextStep(spec, build, seen = {}) {
  if (spec.status === 'proposed') {
    if (!spec.palette) {
      return seen.palettes
        ? {
            title: 'Pick a palette in the chat',
            detail: 'Three palettes are waiting under the planner’s message. Tap the one that feels like your business.',
            show: 'palettes',
            showLabel: 'Show the palettes',
          }
        : { title: 'Palettes come next', detail: 'Once you’re happy with the plan, the planner shows you three palettes to pick from.' };
    }
    return seen.designs
      ? {
          title: 'Pick a design in the chat',
          detail: `The designs use ${spec.palette.name || 'your palette'}. Building with one starts your app.`,
          show: 'designs',
          showLabel: 'Show the designs',
        }
      : {
          title: 'Pick a design',
          detail: `The planner is drawing three designs in ${spec.palette.name || 'your palette'}. They appear in the chat.`,
        };
  }
  if (spec.status === 'accepted' && isActiveBuild(build) && !isBackgroundBuild(build) && !buildsChange(build)) {
    const steps = specSteps(spec);
    const n = stepOfBuild(build);
    return { title: steps.length && n ? `Building step ${n} of ${steps.length}…` : 'Building your app…' };
  }
  return null;
}

/**
 * The planner's plan: what the app is, and the steps it is built in. There
 * is no Build it here: the customer picks a palette and then a design in the
 * chat, and building with a design starts the app. The card says which of
 * those comes next, and jumps to it.
 */
const SpecCard = forwardRef(function SpecCard({ spec, build, preparing = false, seen, onShow }, headingRef) {
  const bodyId = useId();
  const [open, setOpen] = useState(false);
  const status = SPEC_STATUS[spec.status] ?? { label: spec.status, tone: 'neutral' };
  const proposed = spec.status === 'proposed';
  const steps = specSteps(spec);
  const next = nextStep(spec, build, seen);
  const building = isActiveBuild(build) && !isBackgroundBuild(build) ? stepOfBuild(build) : 0;

  return (
    <Card className={`spec-card${proposed ? ' is-proposed' : ''}`} id="spec-card" aria-labelledby={`${bodyId}-title`}>
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="doc" size={14} />
          Your plan · v{spec.version}
        </span>
        <Badge tone={status.tone}>{status.label}</Badge>
      </div>
      <h2 id={`${bodyId}-title`} className="card-title spec-title" ref={headingRef} tabIndex={-1}>
        {spec.title}
      </h2>
      {spec.summary ? <p className="spec-summary">{spec.summary}</p> : null}

      {steps.length ? (
        <div className="spec-steps-wrap">
          <h3 className="spec-steps-title">Built in {steps.length} steps</h3>
          <ol className="spec-steps">
            {steps.map((step, i) => (
              <li key={`${i}-${step.title}`} className={`spec-step${building === i + 1 ? ' is-building' : ''}`}>
                <span className="spec-step-n" aria-hidden="true">
                  {i + 1}
                </span>
                <div className="spec-step-text">
                  <span className="spec-step-title">
                    {step.title}{' '}
                    {building === i + 1 ? (
                      <span className="spec-step-note is-now">being built now</span>
                    ) : i === 0 ? (
                      <span className="spec-step-note">the first live version</span>
                    ) : null}
                  </span>
                  {step.description ? <span className="spec-step-desc">{step.description}</span> : null}
                </div>
              </li>
            ))}
          </ol>
        </div>
      ) : null}

      {spec.palette || spec.design ? (
        <dl className="spec-look">
          {spec.palette ? (
            <div>
              <dt>Palette</dt>
              <dd>
                <PaletteStrip colors={spec.palette.colors} small label={`${spec.palette.name ?? 'The palette'}'s colours`} />
                <span>{spec.palette.name}</span>
              </dd>
            </div>
          ) : null}
          {spec.design ? (
            <div>
              <dt>Design</dt>
              <dd>{spec.design.name}</dd>
            </div>
          ) : null}
        </dl>
      ) : null}

      {spec.markdown ? (
        <>
          <button
            type="button"
            className="disclosure"
            aria-expanded={open}
            aria-controls={bodyId}
            onClick={() => setOpen((v) => !v)}
          >
            <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
            {open ? 'Hide the full plan' : 'Read the full plan'}
          </button>
          <div id={bodyId} className="spec-markdown" hidden={!open}>
            {open ? <Markdown>{spec.markdown}</Markdown> : null}
          </div>
        </>
      ) : null}

      {next ? (
        <div className={`spec-next${proposed ? ' is-yours' : ''}`}>
          <p className="spec-next-title">
            {proposed ? <Icon name="arrowRight" size={16} /> : <Spinner size={14} />}
            <span>{next.title}</span>
          </p>
          {next.detail ? <p className="muted small">{next.detail}</p> : null}
          {next.show && onShow ? (
            <button type="button" className="link-btn spec-next-show" onClick={() => onShow(next.show)}>
              {next.showLabel}
            </button>
          ) : null}
          {proposed ? <p className="muted small">Not quite right? Tell the planner what to change and it writes a new version.</p> : null}
        </div>
      ) : spec.status === 'accepted' ? (
        <p className="muted small">You approved this plan. It is what the builder works from.</p>
      ) : null}

      {preparing ? (
        <p className="getting-ready" role="status">
          <Spinner size={12} />
          Getting your app’s home ready…
        </p>
      ) : null}
    </Card>
  );
});

export default SpecCard;
