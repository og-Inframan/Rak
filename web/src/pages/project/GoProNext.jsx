import { useState } from 'react';
import { Link } from 'react-router-dom';
import { buy } from '../../api/razorpay.js';
import Icon from '../../components/Icon.jsx';
import { Button, ButtonLink, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { goLiveWords, nextCreditsPhrase, numberWord, planGains, planName, priceWords, writeToUs } from '../../lib/plans.js';
import { isActiveBuild, waitsForCredits } from '../../lib/words.js';
import usePlans, { productsOf } from '../pricing/usePlans.js';
import { ProPreviewDesigns, useProPreview } from './cards/LockedDesigns.jsx';
import '../../styles/go-pro.css';

/**
 * The plan's steps not built yet, where the newest build waits for credits
 * (`steps` is the live card's, stepsProgress): what builds once credits
 * come. [] while nothing waits.
 */
export function stepsWaitingForCredits(steps, build) {
  if (!Array.isArray(steps) || !waitsForCredits(build)) return [];
  return steps.filter((s) => s.state !== 'live');
}

/**
 * Whether "What Pro adds" is shown: on Free, once its app is live and its
 * build is done, or waits for credits to build the next step. Paid plans
 * show nothing, and nothing shows while something is built, a build needs
 * attention for another reason, or a change waits for the customer: their
 * next step comes first.
 */
export function showsGoProNext({ plan, project, spec, build, change = null }) {
  if (plan?.id !== 'free') return false;
  if (spec?.status !== 'accepted' || !project?.live_url || project.status === 'failed') return false;
  if (change?.status === 'proposed') return false;
  if (!build || (isActiveBuild(build) && !waitsForCredits(build))) return false;
  return build.status === 'succeeded' || waitsForCredits(build);
}

/** What a purchase made the customer, said once it is paid. */
export function GoProThanks({ product, plans = [] }) {
  const name = planName(product?.plan, plans) || 'your new plan';
  return (
    <p className="note note-ok go-pro-thanks" role="status">
      <Icon name="check" size={16} />
      <span>Thank you. You’re on {name} now.</span>
    </p>
  );
}

/** What the card says first: the app as it stands, and what waits for credits. */
function Lede({ project, steps, waiting, account, plans }) {
  const name = project?.name || 'Your app';
  if (waiting.length) {
    const live = steps.filter((s) => s.state === 'live').length;
    const next = waiting[0];
    const when = nextCreditsPhrase(account, plans);
    const has = live === 1 ? `step 1 of ${steps.length}` : `${live} of ${steps.length} steps`;
    return (
      <div className="go-pro-wait">
        <p className="go-pro-lede">
          {name} has {has} live. The rest is built as far as your credits go, and they’ve run out for now.
        </p>
        <p className="go-pro-next">
          <Icon name="pause" size={15} />
          <span>
            Step {next.n}
            {next.title ? `, ${next.title},` : ''} builds once credits come: {when ? `${when}, ` : 'your next month’s, '}or at
            once with a plan that has more.
          </span>
        </p>
      </div>
    );
  }
  const built = steps?.length > 1 ? ` All ${numberWord(steps.length)} steps are built.` : '';
  return (
    <p className="go-pro-lede">
      {name} is live.{built} Every plan builds every step of your plan, and every change, as far as its credits go. Pro gives
      you more credits, and more besides.
    </p>
  );
}

/**
 * After a Free build, what the paid plans add: no more steps (every plan
 * builds every step, as far as its credits go), but more credits a month,
 * the best builders, more designs, an app always on with real phone sign-in,
 * and more apps. Where the next step waits for credits, it says it builds
 * once they come. Then the project's Pro preview
 * (GET /api/projects/:id/pro-preview): the designs Pro's planner drew of the
 * app, locked, each with Unlock with Pro; with none, a button that asks for
 * it where the api says it can be made, else nothing in their place.
 * Then Pro's price and Go Pro, and Go Live for an app the owner wants always
 * on with real phone sign-in. Every number is the api's (GET /api/plans,
 * GET /api/account); nothing here repeats one.
 */
export default function GoProNext({ project, steps = null, build = null, account, onPaid }) {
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
  const waiting = stepsWaitingForCredits(steps, build);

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
        <Icon name="spark" size={14} />
        {waiting.length ? 'Waiting for credits' : 'Make it better'}
      </span>
      <h2 id="go-pro-title" className="card-title">
        What Pro adds
      </h2>

      <Lede project={project} steps={steps ?? []} waiting={waiting} account={account} plans={all} />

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
