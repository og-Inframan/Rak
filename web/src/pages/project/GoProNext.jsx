import { useState } from 'react';
import { Link } from 'react-router-dom';
import { buy } from '../../api/razorpay.js';
import Icon from '../../components/Icon.jsx';
import { Button, ButtonLink, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { goLiveWords, numberWord, planGains, planName, priceWords, writeToUs } from '../../lib/plans.js';
import { isActiveBuild } from '../../lib/words.js';
import usePlans, { productsOf } from '../pricing/usePlans.js';
import { ProPreviewDesigns, useProPreview } from './cards/LockedDesigns.jsx';
import '../../styles/go-pro.css';

/** The plan's steps after the first, as they are planned: [] for a plan of one step. */
export function laterSteps(spec) {
  const steps = Array.isArray(spec?.steps) ? spec.steps : [];
  return steps.slice(1).map((s, i) => ({ n: i + 2, title: String(s?.title ?? '').trim() })).filter((s) => s.title);
}

/**
 * Whether "What Go Pro builds next" is shown: on Free, once its build is
 * done and the app is live. Paid plans show nothing, and nothing shows while
 * something is built, a build needs attention, or a change waits for the
 * customer: their next step comes first.
 */
export function showsGoProNext({ plan, project, spec, build, change = null }) {
  if (plan?.id !== 'free') return false;
  if (spec?.status !== 'accepted' || !project?.live_url || project.status === 'failed') return false;
  if (change?.status === 'proposed') return false;
  return Boolean(build) && build.status === 'succeeded' && !isActiveBuild(build);
}

/** What a purchase made the customer, said once it is paid. */
export function GoProThanks({ product, plans = [] }) {
  const name = planName(product?.plan, plans) || 'your new plan';
  return (
    <p className="note note-ok go-pro-thanks" role="status">
      <Icon name="check" size={16} />
      <span>
        Thank you. You’re on {name} now.
        {product?.plan === 'pro' ? ' Tell the planner when you’d like the next step built.' : ''}
      </span>
    </p>
  );
}

/**
 * After a Free build, what the paid plans would build next and how it would
 * be better: the plan's later steps, each locked; or, for a plan of one step,
 * what Pro adds in general. Then the project's Pro preview
 * (GET /api/projects/:id/pro-preview): the designs Pro's planner drew of the
 * app, locked, each with Unlock with Pro; with none, a button that asks for
 * it where the api says it can be made, else nothing in their place.
 * Then what Pro makes better, its price and Go Pro, and Go Live for an app
 * the owner wants always on with real phone sign-in. Every number is the
 * api's (GET /api/plans); nothing here repeats one.
 */
export default function GoProNext({ project, spec, account, onPaid }) {
  const plans = usePlans();
  const proPreview = useProPreview(project?.id);
  const [buying, setBuying] = useState(null);
  const [error, setError] = useState(null);
  const all = plans.data?.plans ?? [];
  const free = all.find((p) => p.id === 'free') ?? account?.plan ?? null;
  const pro = all.find((p) => p.id === 'pro') ?? null;
  const goLive = all.find((p) => p.id === 'go_live') ?? null;
  const { proMonth, goLiveMonth } = productsOf(plans.data?.products);
  const gains = planGains(free, pro);
  const goLiveFor = goLiveWords(planGains(free, goLive));
  const ready = Boolean(account?.payments_ready ?? plans.data?.payments_ready);
  const later = laterSteps(spec);
  const maxSteps = Number(pro?.max_steps) || 0;

  const start = async (product) => {
    setBuying(product.id);
    setError(null);
    try {
      const answer = await buy(product.id);
      if (answer.status === 'paid') onPaid?.(answer.account, product);
    } catch (err) {
      setError(err);
    } finally {
      setBuying(null);
    }
  };

  return (
    <Card className="go-pro-card" aria-labelledby="go-pro-title">
      <span className="card-kicker">
        <Icon name="lock" size={14} />
        Waiting for Pro
      </span>
      <h2 id="go-pro-title" className="card-title">
        What Go Pro builds next
      </h2>

      {later.length ? (
        <>
          <p className="go-pro-lede">
            {project?.name ? `${project.name}’s first version is live.` : 'Your first version is live.'} The rest of your plan
            is ready, and Pro builds {later.length === 1 ? 'it' : 'every step of it'}:
          </p>
          <ol className="go-pro-steps" aria-label="Your plan’s next steps">
            {later.map((step) => (
              <li key={step.n} className="go-pro-step">
                <span className="go-pro-step-n" aria-hidden="true">
                  {step.n}
                </span>
                <span className="go-pro-step-title">
                  {step.title}
                  <span className="visually-hidden">, step {step.n}: waits for Pro</span>
                </span>
                <Icon name="lock" size={15} />
              </li>
            ))}
          </ol>
        </>
      ) : (
        <p className="go-pro-lede">
          Your app is live, made in one step. Pro plans what your business needs next
          {maxSteps > 1 ? `, in up to ${numberWord(maxSteps)} steps,` : ' step by step,'} and builds every one, each live as
          soon as it’s made.
        </p>
      )}

      {project?.id ? <ProPreviewDesigns projectId={project.id} pro={proPreview} /> : null}

      {plans.error ? (
        <p className="muted small go-pro-quiet">
          What Pro gives and costs didn’t load.{' '}
          <button type="button" className="link-btn" onClick={plans.reload}>
            Try again
          </button>
        </p>
      ) : !plans.data ? (
        <div className="stack" aria-label="Loading what Pro gives">
          <Skeleton width="80%" height={14} />
          <Skeleton width="70%" height={14} />
          <Skeleton width="60%" height={44} radius={999} />
        </div>
      ) : (
        <>
          {gains.length ? (
            <div className="go-pro-better">
              <h3 className="go-pro-better-title">Better on Pro</h3>
              <ul className="go-pro-gains">
                {gains.map((g) => (
                  <li key={g.key}>
                    <Icon name="check" size={15} />
                    <span>{g.text}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}

          {proMonth ? (
            <div className="go-pro-offer">
              <p className="go-pro-price">
                Pro is {priceWords(proMonth)}.
              </p>
              {ready ? (
                <Button
                  variant="primary"
                  icon="spark"
                  onClick={() => start(proMonth)}
                  busy={buying === proMonth.id}
                  disabled={buying != null && buying !== proMonth.id}
                >
                  Go Pro
                </Button>
              ) : null}
            </div>
          ) : null}

          {goLiveMonth && goLiveFor ? (
            <div className="go-pro-offer is-go-live">
              <p className="go-pro-golive">
                Only want it {goLiveFor}? Go Live is {priceWords(goLiveMonth)}.
              </p>
              {ready ? (
                <Button
                  variant="secondary"
                  onClick={() => start(goLiveMonth)}
                  busy={buying === goLiveMonth.id}
                  disabled={buying != null && buying !== goLiveMonth.id}
                >
                  Go Live
                </Button>
              ) : null}
            </div>
          ) : null}

          {!ready ? (
            <div className="go-pro-write">
              <p className="muted small">Paying online isn’t open yet. Write to us with the plan you want, and we’ll set it up.</p>
              <ButtonLink variant="primary" href={writeToUs(project?.name ? `Go Pro for ${project.name}` : 'Go Pro')} icon="chat">
                Write to us
              </ButtonLink>
            </div>
          ) : (
            <p className="muted small">You pay in Razorpay’s own window. RAK never sees your card.</p>
          )}
          <ErrorNote error={error} compact />
        </>
      )}

      <Link to="/pricing" className="link-btn go-pro-compare">
        Compare the plans
      </Link>
    </Card>
  );
}
