import { useId } from 'react';
import { Link } from 'react-router-dom';
import { useAccount } from '../../account/AccountContext.jsx';
import { signInPath, useAuth } from '../../auth/AuthContext.jsx';
import Icon from '../../components/Icon.jsx';
import { Badge, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { monthlyCredits, planLines, planName, priceWords } from '../../lib/plans.js';
import GalleryNotice from '../gallery/GalleryNotice.jsx';
import { productsOf } from './usePlans.js';

/** "₹499 + GST a month", its amount large. */
function Price({ product, free = false }) {
  if (free) {
    return (
      <p className="plan-price">
        <span className="plan-amount">₹0</span>
      </p>
    );
  }
  if (!product) return null;
  const words = priceWords(product);
  const amount = product.price_words || '';
  const rest = amount && words.startsWith(amount) ? words.slice(amount.length) : ` ${words}`;
  return (
    <p className="plan-price">
      <span className="plan-amount">{amount}</span>
      {rest}
    </p>
  );
}

/** Where a card's button goes: to sign in first, or to the account, where plans are bought. */
function Choose({ label, signedIn, current, primary = false }) {
  if (current) {
    return (
      <Link to="/account" className="btn btn-ghost btn-md plan-cta">
        <span>See your plan</span>
      </Link>
    );
  }
  const to = signedIn ? '/account' : signInPath('/account');
  return (
    <Link to={to} className={`btn ${primary ? 'btn-primary' : 'btn-secondary'} btn-md plan-cta`}>
      <span>{label}</span>
    </Link>
  );
}

function PlanCard({ title, current = false, price, alt, credits, before, lines, note, cta, kind }) {
  const id = useId();
  return (
    <li className={`plan-card is-${kind}${current ? ' is-current' : ''}`} aria-labelledby={id}>
      <div className="plan-card-head">
        <h3 id={id} className="plan-name">
          {title}
        </h3>
        {current ? <Badge tone="accent">Your plan</Badge> : null}
      </div>
      {price}
      {alt ? <p className="plan-alt">{alt}</p> : null}
      {credits ? <p className="plan-credits">{credits}</p> : null}
      {before ? <p className="plan-before">{before}</p> : null}
      <ul className="plan-lines">
        {lines.map((line) => (
          <li key={line}>
            <Icon name="check" size={15} className="plan-tick" />
            <span>{line}</span>
          </li>
        ))}
      </ul>
      {note ? <p className="plan-gallery">{note}</p> : null}
      <div className="plan-card-foot">{cta}</div>
    </li>
  );
}

function PlansSkeleton() {
  return (
    <ul className="plans" aria-label="Loading the plans" aria-busy="true">
      {[0, 1, 2, 3].map((i) => (
        <li key={i} className="plan-card">
          <Skeleton width="40%" height={22} />
          <Skeleton width="65%" height={30} />
          <Skeleton width="50%" height={14} />
          <Skeleton width="85%" height={14} />
          <Skeleton width="75%" height={14} />
        </li>
      ))}
    </ul>
  );
}

/**
 * The four cards, Free, Go Live, Pro and Done for you, from GET /api/plans:
 * each says its price before GST, its credits a month, and only what its
 * plan gives. `plans` is usePlans()'s {data, error, reload}.
 */
export default function PlanCards({ plans: { data, error, reload } }) {
  const auth = useAuth();
  const { account } = useAccount();
  const signedIn = auth.status === 'signed_in';
  const mine = signedIn ? account?.plan?.id : null;

  if (error) return <ErrorNote error={error} title="The plans didn't load." onRetry={reload} />;
  if (!data) return <PlansSkeleton />;

  const byID = Object.fromEntries(data.plans.map((p) => [p.id, p]));
  const free = byID.free;
  const goLive = byID.go_live;
  const pro = byID.pro;
  const { goLiveMonth, goLiveYear, proMonth, doneForYou } = productsOf(data.products);

  const cards = [];
  if (free) {
    const { lines } = planLines(free);
    cards.push(
      <PlanCard
        key="free"
        kind="free"
        title={free.name}
        current={mine === 'free'}
        price={<Price free />}
        credits={monthlyCredits(free)}
        lines={lines}
        note={free.gallery ? <GalleryNotice plan={free} /> : null}
        cta={
          signedIn ? (
            mine === 'free' ? (
              <Choose current />
            ) : null
          ) : (
            <Link to={signInPath('/projects')} className="btn btn-primary btn-md plan-cta">
              <span>Start free</span>
            </Link>
          )
        }
      />,
    );
  }
  if (goLive) {
    const { before, lines } = planLines(goLive, free);
    cards.push(
      <PlanCard
        key="go_live"
        kind="go-live"
        title={goLive.name}
        current={mine === 'go_live'}
        price={<Price product={goLiveMonth} />}
        alt={goLiveYear ? `or ${priceWords(goLiveYear)}` : null}
        credits={monthlyCredits(goLive)}
        before={free ? before : null}
        lines={lines}
        cta={<Choose label={`Choose ${goLive.name}`} signedIn={signedIn} current={mine === 'go_live'} />}
      />,
    );
  }
  if (pro) {
    const { before, lines } = planLines(pro, goLive ?? free);
    cards.push(
      <PlanCard
        key="pro"
        kind="pro"
        title={pro.name}
        current={mine === 'pro'}
        price={<Price product={proMonth} />}
        credits={monthlyCredits(pro)}
        before={goLive || free ? before : null}
        lines={lines}
        cta={<Choose label={`Go ${pro.name}`} signedIn={signedIn} current={mine === 'pro'} />}
      />,
    );
  }
  if (doneForYou) {
    const months = doneForYou.months === 1 ? 'a month' : `${doneForYou.months} months`;
    cards.push(
      <PlanCard
        key="done_for_you"
        kind="done"
        title={doneForYou.name}
        price={<Price product={doneForYou} />}
        lines={['We build it with you, on a call', `Includes ${months} of ${planName(doneForYou.plan, data.plans)}`]}
        cta={<Choose label="Have it done for you" signedIn={signedIn} />}
      />,
    );
  }

  return (
    <>
      <ul className="plans" aria-label="Plans">
        {cards}
      </ul>
      {data.gst_percent ? (
        <p className="plans-note">Prices are before GST, which is {data.gst_percent}% and added when you pay.</p>
      ) : null}
    </>
  );
}
