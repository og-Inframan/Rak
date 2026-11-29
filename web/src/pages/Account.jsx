import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useAccount } from '../account/AccountContext.jsx';
import { listProjects } from '../api/rak.js';
import { buy } from '../api/razorpay.js';
import { Page } from '../components/Layout.jsx';
import Icon from '../components/Icon.jsx';
import NotificationsCard from '../components/NotificationsCard.jsx';
import WhatsAppCard from '../components/WhatsAppCard.jsx';
import { Badge, Button, ButtonLink, Card, ErrorNote, Skeleton } from '../components/ui.jsx';
import { timeAgo } from '../lib/format.js';
import {
  chargeWords,
  creditsWords,
  dayWords,
  planName,
  priceWords,
  rupees,
  writeToUs,
} from '../lib/plans.js';
import usePlans, { productsOf } from './pricing/usePlans.js';
import GalleryNotice from './gallery/GalleryNotice.jsx';

/** How long the plan lasts, in words. */
export function planTimeWords(account) {
  const plan = account?.plan;
  if (!plan) return '';
  if (plan.id === 'free') return 'Free has no end date. It gives new credits each month.';
  if (account.plan_until) {
    return `Your ${plan.name} plan lasts until ${dayWords(account.plan_until)}. After that you are on Free, unless you buy more.`;
  }
  return `Your ${plan.name} plan has no end date.`;
}

/**
 * When the next credits come, and how many: the plan the account is on as
 * the next month starts gives them, so a paid plan that ends before then
 * gives Free's.
 */
export function nextCreditsWords(account, plans = []) {
  const period = account?.period;
  if (!period?.ends_at) return '';
  const when = dayWords(period.ends_at);
  const ends = account.plan_until ? new Date(account.plan_until).getTime() : null;
  const startsNext = new Date(period.ends_at).getTime();
  const free = plans.find((p) => p.id === 'free');
  let n = account.plan?.monthly_credits;
  if (account.plan?.id !== 'free' && ends != null && ends <= startsNext) n = free?.monthly_credits;
  if (!n) return `New credits come on ${when}. What is left now doesn’t carry over.`;
  return `Your next ${n} credits come on ${when}. What is left now doesn’t carry over.`;
}

/** Granted against spent: what is left, as a bar and in words. */
function CreditsCard({ account }) {
  const period = account.period ?? {};
  const granted = Number(period.granted) || 0;
  const words = period.balance_words || creditsWords(period.balance);
  const left = Number(words);
  const out = left <= 0;
  const spent = granted - left;
  const of = Math.max(granted, left, 0);
  const pct = of > 0 ? Math.max(0, Math.min(100, (Math.max(left, 0) / of) * 100)) : 0;
  return (
    <Card className={`credits-card${out ? ' is-out' : ''}`} aria-labelledby="credits-title">
      <span className="card-kicker">
        <Icon name="spark" size={14} />
        This month’s credits
      </span>
      <h2 id="credits-title" className="credits-left">
        <span className="credits-left-n">{words}</span> {left === 1 ? 'credit' : 'credits'} left
      </h2>
      <div
        className="credits-bar"
        role="meter"
        aria-label="Credits left this month"
        aria-valuemin={0}
        aria-valuemax={of}
        aria-valuenow={Math.max(left, 0)}
        aria-valuetext={`${words} of ${granted} credits left`}
      >
        <span className="credits-bar-fill" style={{ width: `${pct}%` }} />
      </div>
      <p className="credits-used">
        {spent >= 0
          ? `Used ${spent.toFixed(1)} of the ${granted} this month gave you.`
          : `This month gave you ${granted}, and RAK gave you more.`}
      </p>
      {out ? (
        <p className="note note-info credits-out">
          You have used this month’s credits. Until more come, the planner and the builder wait.
        </p>
      ) : null}
    </Card>
  );
}

/** The newest things credits went on, in words. */
function RecentCard({ account, projectNames }) {
  const recent = Array.isArray(account.recent) ? account.recent : [];
  return (
    <Card className="recent-card" aria-labelledby="recent-title">
      <h2 id="recent-title" className="card-title">
        What your credits went on
      </h2>
      {recent.length ? (
        <ul className="recent-list">
          {recent.map((entry, i) => {
            const project = entry.project_id ? projectNames.get(entry.project_id) : null;
            const given = Number(entry.credits) < 0;
            return (
              <li key={`${entry.at}-${i}`} className={`recent-row${given ? ' is-given' : ''}`}>
                <div className="recent-what">
                  <span className="recent-note">{entry.note || (given ? 'Credits given' : 'Work by RAK')}</span>
                  <span className="recent-meta">
                    {project ? `${project} · ` : ''}
                    {timeAgo(entry.at)}
                  </span>
                </div>
                <span className="recent-credits">{chargeWords(entry.credits)}</span>
              </li>
            );
          })}
        </ul>
      ) : (
        <p className="muted">Nothing spent yet this month. Each chat turn and build shows here once it is charged.</p>
      )}
    </Card>
  );
}

/** What a product buys, in words: "Go Live for a month". */
function productLabel(product, plans) {
  if (product.one_time) return product.name;
  const name = planName(product.plan, plans);
  if (product.months === 1) return `${name} for a month`;
  if (product.months === 12) return `${name} for a year`;
  return `${name} for ${product.months} months`;
}

function productDetail(product, plans) {
  if (product.one_time) {
    return `RAK’s team builds your app with you on a call, and you get a month of ${planName(product.plan, plans)}.`;
  }
  const plan = plans.find((p) => p.id === product.plan);
  return plan ? `${plan.monthly_credits} credits a month.` : '';
}

/**
 * The upgrades, each opening Razorpay's checkout; with payments not taken
 * online yet, a way to write to RAK in their place.
 */
function UpgradeCard({ account, plans, onPaid }) {
  const [buying, setBuying] = useState(null);
  const [error, setError] = useState(null);
  const ready = Boolean(account.payments_ready ?? plans.data?.payments_ready);
  const all = plans.data?.plans ?? [];
  const { goLiveMonth, goLiveYear, proMonth, doneForYou } = productsOf(plans.data?.products);
  const products = [goLiveMonth, goLiveYear, proMonth, doneForYou].filter(Boolean);

  const start = async (product) => {
    setBuying(product.id);
    setError(null);
    try {
      const answer = await buy(product.id);
      if (answer.status === 'paid') onPaid(answer.account, product);
    } catch (err) {
      setError(err);
    } finally {
      setBuying(null);
    }
  };

  return (
    <Card className="upgrade-card" aria-labelledby="upgrade-title">
      <h2 id="upgrade-title" className="card-title">
        {account.plan?.id === 'free' ? 'Upgrade' : 'Buy more time or another plan'}
      </h2>
      {plans.error ? (
        <ErrorNote error={plans.error} title="The plans didn't load." onRetry={plans.reload} compact />
      ) : !plans.data ? (
        <div className="stack" aria-label="Loading the plans">
          <Skeleton width="70%" height={44} radius={999} />
          <Skeleton width="60%" height={44} radius={999} />
        </div>
      ) : (
        <>
          {!ready ? (
            <p className="muted">
              Paying online isn’t open yet. Write to us with the plan you want, and we’ll set it up for you.
            </p>
          ) : null}
          <ul className="buy-list">
            {products.map((product) => (
              <li key={product.id} className="buy-row">
                <div className="buy-words">
                  <span className="buy-name">{productLabel(product, all)}</span>
                  <span className="buy-price">
                    {priceWords(product)}
                    {product.total_paise ? <span className="buy-total"> · {rupees(product.total_paise)} with GST</span> : null}
                  </span>
                  <span className="buy-detail">{productDetail(product, all)}</span>
                </div>
                {ready ? (
                  <Button
                    variant={product.plan === 'pro' && !product.one_time ? 'primary' : 'secondary'}
                    onClick={() => start(product)}
                    busy={buying === product.id}
                    disabled={buying != null && buying !== product.id}
                    aria-label={`Buy ${productLabel(product, all)}`}
                  >
                    Buy
                  </Button>
                ) : null}
              </li>
            ))}
          </ul>
          {!ready ? (
            <ButtonLink variant="primary" href={writeToUs('A RAK plan')} icon="chat">
              Write to us
            </ButtonLink>
          ) : (
            <p className="muted small">You pay in Razorpay’s own window. RAK never sees your card.</p>
          )}
          <ErrorNote error={error} compact />
        </>
      )}
    </Card>
  );
}

const PAYMENT_STATUS = {
  paid: { label: 'Paid', tone: 'ok' },
  created: { label: 'Not finished', tone: 'neutral' },
  failed: { label: 'Didn’t go through', tone: 'err' },
};

function PaymentsCard({ payments, plans }) {
  if (!payments?.length) return null;
  const products = plans.data?.products ?? [];
  return (
    <Card className="payments-card" aria-labelledby="payments-title">
      <h2 id="payments-title" className="card-title">
        Your payments
      </h2>
      <ul className="recent-list">
        {payments.map((p, i) => {
          const product = products.find((x) => x.id === p.product);
          const status = PAYMENT_STATUS[p.status] ?? { label: p.status, tone: 'neutral' };
          return (
            <li key={`${p.created_at}-${i}`} className="recent-row">
              <div className="recent-what">
                <span className="recent-note">{product?.name ?? p.product}</span>
                <span className="recent-meta">{dayWords(p.created_at)}</span>
              </div>
              <span className="recent-credits">{rupees(p.amount_paise)}</span>
              <Badge tone={status.tone}>{status.label}</Badge>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

function AccountSkeleton() {
  return (
    <div className="account-grid" aria-busy="true" aria-label="Loading your account">
      {[0, 1].map((i) => (
        <div key={i} className="card">
          <Skeleton width="40%" height={14} />
          <Skeleton width="60%" height={28} />
          <Skeleton width="90%" height={12} />
        </div>
      ))}
    </div>
  );
}

export default function Account() {
  const { account, error, reload, setAccount } = useAccount();
  const plans = usePlans();
  const [thanks, setThanks] = useState('');
  const [projectNames, setProjectNames] = useState(() => new Map());

  useEffect(() => {
    document.title = 'Your plan and credits · RAK';
    reload();
    // The charges name their projects: read once, and left out where they don't load.
    listProjects()
      .then((list) => setProjectNames(new Map(list.map((p) => [p.id, p.name]))))
      .catch(() => {});
  }, [reload]);

  const onPaid = useCallback(
    (next, product) => {
      if (next) setAccount(next);
      else reload();
      const name = planName(next?.plan?.id ?? product.plan, plans.data?.plans);
      const until = next?.plan_until ? ` until ${dayWords(next.plan_until)}` : '';
      setThanks(
        product.one_time
          ? `Thank you. You are on ${name}${until}, and RAK’s team will be in touch to set up your call.`
          : `Thank you. You are on ${name}${until}.`,
      );
    },
    [plans.data, reload, setAccount],
  );

  return (
    <Page className="account-page">
      <div className="page-head">
        <div>
          <h1>Your plan and credits</h1>
          <p className="muted">What your plan gives, what you have left this month, and what it went on.</p>
        </div>
      </div>

      {thanks ? (
        <p className="note note-ok" role="status">
          <Icon name="check" size={16} />
          <span>{thanks}</span>
        </p>
      ) : null}

      {!account ? (
        error ? (
          <ErrorNote error={error} title="Your account didn't load." onRetry={reload} />
        ) : (
          <AccountSkeleton />
        )
      ) : (
        <div className="account-grid">
          <div className="account-col">
            <Card className="plan-now" aria-labelledby="plan-now-title">
              <span className="card-kicker">
                <Icon name="key" size={14} />
                Your plan
              </span>
              <h2 id="plan-now-title" className="card-title plan-now-name">
                {account.plan?.name}
              </h2>
              <p>{planTimeWords(account)}</p>
              <p className="muted small">{nextCreditsWords(account, plans.data?.plans)}</p>
              {account.apps ? (
                <p className="muted small">
                  Apps: {account.apps.count} of {account.apps.max}, across your projects.
                </p>
              ) : null}
              {account.plan?.gallery ? (
                <p className="plan-gallery">
                  <GalleryNotice plan={account.plan} own />
                </p>
              ) : null}
              <Link to="/pricing" className="link-btn">
                Compare the plans
              </Link>
            </Card>
            <CreditsCard account={account} />
            <NotificationsCard />
            <WhatsAppCard />
          </div>
          <div className="account-col">
            <UpgradeCard account={account} plans={plans} onPaid={onPaid} />
            <RecentCard account={account} projectNames={projectNames} />
            <PaymentsCard payments={account.payments} plans={plans} />
            {account.admin ? (
              <Card className="admin-link-card">
                <p>You look after RAK’s accounts.</p>
                <Link to="/admin" className="btn btn-secondary btn-md">
                  <span>See every account</span>
                </Link>
              </Card>
            ) : null}
          </div>
        </div>
      )}
    </Page>
  );
}

