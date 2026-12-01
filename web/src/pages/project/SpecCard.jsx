import { forwardRef, useId, useState } from 'react';
import { usePlan } from '../../account/AccountContext.jsx';
import Icon, { Spinner } from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Badge, Card } from '../../components/ui.jsx';
import { buildsChange, isActiveBuild, isBackgroundBuild, specKindLabel, specSteps, stepOfBuild } from '../../lib/words.js';
import { PaletteStrip } from './cards/palette.jsx';
import { PlanApps } from './ChangePlans.jsx';
import { AppImages } from './ChatImages.jsx';

const SPEC_STATUS = {
  proposed: { label: 'Proposed', tone: 'accent' },
  accepted: { label: 'Approved', tone: 'ok' },
  superseded: { label: 'Replaced', tone: 'neutral' },
};

/**
 * What the customer does next with the plan: pick a palette, then a design
 * (both in the chat), or nothing while it is built. `plan` is the account's,
 * where it is known: a plan that draws one design says one.
 * @returns {{title: string, detail?: string, show?: string, showLabel?: string} | null}
 */
export function nextStep(spec, build, seen = {}, plan = null) {
  const one = plan?.designs === 1;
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
          title: one ? 'Build with the design in the chat' : 'Pick a design in the chat',
          detail: one
            ? `The design uses ${spec.palette.name || 'your palette'}. Building with it starts your app.`
            : `The designs use ${spec.palette.name || 'your palette'}. Building with one starts your app.`,
          show: 'designs',
          showLabel: one ? 'Show the design' : 'Show the designs',
        }
      : {
          title: one ? 'Your design comes next' : 'Pick a design',
          detail: one
            ? `The planner is drawing a design in ${spec.palette.name || 'your palette'}. It appears in the chat.`
            : `The planner is drawing three designs in ${spec.palette.name || 'your palette'}. They appear in the chat.`,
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
 * What the spec card says under a plan's apps: each opens at its own
 * address, and every app of the project shares one store of data and one
 * sign-in. No app is above another.
 */
export const SPEC_APPS_NOTE =
  'Each of your apps opens at its own address, and they all share the same data and sign-in.';

/**
 * The planner's plan: what the app is, the steps it is built in, and the
 * more apps it gives the project beside the one it starts with. There is no Build it here:
 * the customer picks a palette and then a design in the chat, and building
 * with a design starts the app. The card says which of those comes next,
 * and jumps to it.
 */
const SpecCard = forwardRef(function SpecCard({ spec, build, preparing = false, seen, onShow }, headingRef) {
  const bodyId = useId();
  const [open, setOpen] = useState(false);
  const status = SPEC_STATUS[spec.status] ?? { label: spec.status, tone: 'neutral' };
  const proposed = spec.status === 'proposed';
  const steps = specSteps(spec);
  const plan = usePlan();
  const next = nextStep(spec, build, seen, plan);
  // A plan of one step names it.
  const only = !steps.length && Array.isArray(spec.steps) && spec.steps.length === 1 ? spec.steps[0] : null;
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
          <p className="muted small spec-steps-note">Every step is built and put live in turn, as far as your credits go.</p>
        </div>
      ) : null}

      {!steps.length && only ? (
        <div className="spec-steps-wrap spec-one-step">
          <h3 className="spec-steps-title">Built in one step</h3>
          <div className="spec-step is-only">
            <span className="spec-step-n" aria-hidden="true">
              1
            </span>
            <div className="spec-step-text">
              <span className="spec-step-title">{only.title}</span>
              {only.description ? <span className="spec-step-desc">{only.description}</span> : null}
            </div>
          </div>
        </div>
      ) : null}

      <PlanApps apps={spec.apps} note={SPEC_APPS_NOTE} />
      {proposed ? <AppImages projectId={spec.project_id} refresh={spec.id} /> : null}

      <dl className="spec-look">
        <div>
          <dt>What it is</dt>
          <dd>{specKindLabel(spec)}</dd>
        </div>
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
