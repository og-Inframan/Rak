import { useEffect, useRef } from 'react';
import { Link } from 'react-router-dom';
import { Logo, Page } from '../components/Layout.jsx';
import Icon from '../components/Icon.jsx';
import Lights from '../components/Lights.jsx';
import Examples from './landing/Examples.jsx';
import FlowDemo from './landing/FlowDemo.jsx';
import SignInOptions from './SignInOptions.jsx';

const STEPS = [
  {
    title: 'Talk it through',
    body: 'Tell RAK’s planner about your business. It asks a few questions, and you answer by tapping, or in your own words.',
  },
  {
    title: 'Pick a look',
    body: 'The planner writes a plan in steps. You pick one of three palettes, then one of three designs of your home screen.',
  },
  {
    title: 'Watch it go live',
    body: 'RAK makes step 1 and puts it live at its own address, then the steps after it. The chat tells you as each one goes live.',
  },
];

/** Each feature shown as it looks in an app, in small: a picture, not a control. */
function ShowSignIn() {
  return (
    <span className="show show-signin">
      <span className="show-pill">
        <span className="show-g" />
        Continue with Google
      </span>
      <span className="show-field">
        <b>+91</b>
        <span>Mobile number</span>
      </span>
    </span>
  );
}

/** Three photos, drawn: a cake, a loaf and the shop's front. */
function ShowPhotos() {
  return (
    <span className="show show-photos">
      <svg viewBox="0 0 56 56" className="show-photo" focusable="false">
        <rect width="56" height="56" fill="#f1dcc0" />
        <ellipse cx="28" cy="45" rx="20" ry="4.5" fill="#e3c39c" />
        <rect x="13" y="26" width="30" height="18" rx="3" fill="#7a3f1f" />
        <path d="M13 29c3 0 3 5 6 5s3-4 6-4 3 6 6 6 3-5 6-5 3 3 6 3v-6a3 3 0 0 0-3-3H16a3 3 0 0 0-3 3z" fill="#f6ecdc" />
        <rect x="18" y="16" width="20" height="11" rx="2.5" fill="#9a4d22" />
        <circle cx="28" cy="13" r="3" fill="#c7372f" />
      </svg>
      <svg viewBox="0 0 56 56" className="show-photo" focusable="false">
        <rect width="56" height="56" fill="#2a1a10" />
        <path d="M9 38c0-12 8-20 19-20s19 8 19 20c0 3-2 5-5 5H14c-3 0-5-2-5-5z" fill="#c98a4b" />
        <path d="M18 27l5 8M26 24l5 9M34 25l5 8" stroke="#8a4f22" strokeWidth="2.5" strokeLinecap="round" />
      </svg>
      <svg viewBox="0 0 56 56" className="show-photo" focusable="false">
        <rect width="56" height="56" fill="#e7cfae" />
        <rect x="8" y="22" width="40" height="28" fill="#fffaf1" />
        <path d="M6 14h44l-3 9H9z" fill="#b4602e" />
        <path d="M15 14l-2 9M24 14l-1 9M33 14l1 9M42 14l2 9" stroke="#f6ecdc" strokeWidth="3" />
        <rect x="23" y="31" width="10" height="19" fill="#2a1a10" />
        <rect x="11" y="30" width="9" height="8" fill="#e6b26a" />
        <rect x="36" y="30" width="9" height="8" fill="#e6b26a" />
      </svg>
      <span className="show-add">+</span>
    </span>
  );
}

function ShowAdmin() {
  return (
    <span className="show show-admin">
      <span className="show-admin-head">Staff only</span>
      <span className="show-pin">
        <i />
        <i />
        <i />
        <i />
      </span>
    </span>
  );
}

function ShowAddress() {
  return (
    <span className="show show-address">
      <span className="show-url">web-your-app.prod-1a2b3c4d.inframan.live</span>
      <span className="show-home">
        <span />
        Add to home screen
      </span>
    </span>
  );
}

const EVERY = [
  {
    icon: 'person',
    title: 'Sign-in for your customers',
    body: 'Continue with Google, or an Indian mobile number and a 6-digit code. No passwords to forget.',
    Show: ShowSignIn,
  },
  {
    icon: 'photo',
    title: 'Your photos',
    body: 'Add photos of your products, your menu or your place, from your phone or a computer.',
    Show: ShowPhotos,
  },
  {
    icon: 'key',
    title: 'An admin for your staff',
    body: 'Orders, bookings and members on one page, behind a PIN or a staff sign-in, with the owner able to do more.',
    Show: ShowAdmin,
  },
  {
    icon: 'globe',
    title: 'Its own web address',
    body: 'It opens on any phone or computer, and people can add it to their home screen to open like an app.',
    Show: ShowAddress,
  },
];

/** The planner's ideas for an example dairy, as it offers them: apps RAK can make, to tap. */
const IDEAS = [
  { label: 'Daily milk orders', hint: 'Customers order tomorrow’s milk on their phone, no calls', on: true },
  { label: 'Monthly bills', hint: 'Each with a UPI QR for the amount, marked paid by you', on: true },
  { label: 'Deliveries your staff tick off', hint: 'Today’s homes, in order, done or not' },
  { label: 'A page for new customers', hint: 'Your milk, your prices, and how to start' },
];

/** Where "Start from what you have" goes: sign in, then a new project begun from it. */
export const START_FROM_WHAT_YOU_HAVE = `/signin?next=${encodeURIComponent('/projects?start=have')}`;

function Ideas() {
  return (
    <figure className="ideas" aria-labelledby="ideas-caption">
      <div className="ideas-stage">
        <div className="d-row d-you">
          <p>My family has a dairy in Nashik.</p>
        </div>
        <div className="d-row d-planner">
          <span className="d-avatar" aria-hidden="true">
            R
          </span>
          <p>A few ideas for you. I’d start with daily orders: it saves you the most calls.</p>
        </div>
        <div className="ideas-card">
          <p className="d-card-q">
            Which would help? <span>Pick any</span>
          </p>
          <ul className="ideas-list">
            {IDEAS.map((idea) => (
              <li key={idea.label} className={`idea${idea.on ? ' is-on' : ''}`}>
                <span className="d-check" aria-hidden="true" />
                <span className="idea-words">
                  <b>{idea.label}</b>
                  <span>{idea.hint}</span>
                </span>
              </li>
            ))}
          </ul>
        </div>
      </div>
      <figcaption id="ideas-caption" className="ideas-caption">
        <span className="demo-example">Example</span>
        <span>The planner’s ideas for a dairy</span>
      </figcaption>
    </figure>
  );
}

const FAQ = [
  {
    q: 'Do I need to know how to code?',
    a: 'No. You describe what you need in a chat, tap your answers and pick a look. RAK writes your app and runs it for you.',
  },
  {
    q: 'Can I change it later?',
    a: 'Yes. Ask for the change in the chat. The planner writes it up for you to accept, and your app stays live while it’s made.',
  },
  {
    q: 'Where does my app live?',
    a: 'At its own web address, which opens on phones and computers. People can add it to their home screen and open it like an app. It isn’t in the App Store or Google Play.',
  },
  {
    q: 'What can’t it do yet?',
    a: 'Card payments and online checkout: orders are paid on collection or delivery, and the confirmation can show a UPI QR code for the amount. Sending email, or text messages other than sign-in codes: new orders wait on your admin page, and customers can call you or message you on WhatsApp from the app.',
  },
  {
    q: 'How long does it take?',
    a: 'The first version is usually live in about 20 minutes. RAK then makes the steps after it one by one, and your app stays live meanwhile.',
  },
];

/** The steps light up, one bulb each, as they come into view. Their words are always there. */
function HowSteps() {
  const list = useRef(null);

  useEffect(() => {
    const el = list.current;
    if (!el) return undefined;
    const items = [...el.querySelectorAll('.how-step')];
    if (typeof IntersectionObserver === 'undefined') {
      items.forEach((li) => li.classList.add('is-lit'));
      return undefined;
    }
    el.classList.add('is-waiting');
    const io = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          entry.target.classList.add('is-lit');
          io.unobserve(entry.target);
        }
      },
      { rootMargin: '0px 0px -18% 0px', threshold: 0.4 },
    );
    items.forEach((li) => io.observe(li));
    return () => io.disconnect();
  }, []);

  return (
    <ol ref={list} className="how-steps" aria-labelledby="how-title">
      {STEPS.map((step, i) => (
        <li key={step.title} className="how-step" style={{ '--i': i }}>
          <span className="how-bulb" aria-hidden="true" />
          <span className="how-n" aria-hidden="true">
            {i + 1}
          </span>
          <div className="how-words">
            <h3>{step.title}</h3>
            <p>{step.body}</p>
          </div>
        </li>
      ))}
    </ol>
  );
}

export default function Landing() {
  useEffect(() => {
    document.title = 'RAK: the app you need, built for you';
  }, []);

  return (
    <Page className="landing">
      <section className="hero" aria-labelledby="hero-title">
        <Lights className="hero-lights" />
        <div className="hero-inner">
          <div className="hero-copy">
            <h1 id="hero-title" className="hero-title">
              The app you need, <em>built for you.</em>
            </h1>
            <p className="lede">
              For your shop, salon, clinic, club, school or idea. Tell RAK what you need and pick a look; your app is
              made step by step and goes live at its own address.
            </p>
            <SignInOptions next="/projects" />
            <p className="fineprint">No code to write, and nothing to set up.</p>
            <a className="hero-unsure" href="#ideas">
              <span className="hero-unsure-q">Not sure what to build?</span>{' '}
              <span className="hero-unsure-go">
                Start from what you have
                <Icon name="arrowRight" size={16} />
              </span>
            </a>
          </div>
          <FlowDemo />
        </div>
      </section>

      <section className="band band-examples" id="examples" aria-labelledby="examples-title">
        <div className="band-head">
          <h2 id="examples-title" className="band-title">
            What RAK can make
          </h2>
          <p className="band-lede">
            Each app is made from its owner’s conversation, in a look they pick. These six are examples, to show the range.
          </p>
        </div>
        <Examples />
      </section>

      <section className="band band-ideas" id="ideas" aria-labelledby="ideas-title">
        <div className="ideas-words">
          <h2 id="ideas-title" className="band-title">
            Not sure what to build?
          </h2>
          <p className="band-lede">
            Tell RAK what you have: a tuition class, a dairy, a temple trust, a shop. Its planner asks how your days run,
            then suggests apps that would help. Tap the ones you like, and it plans from there.
          </p>
          <Link to={START_FROM_WHAT_YOU_HAVE} className="btn btn-secondary btn-lg ideas-start">
            <span>Start from what you have</span>
            <Icon name="arrowRight" size={18} />
          </Link>
        </div>
        <Ideas />
      </section>

      <section className="band band-how" id="how" aria-labelledby="how-title">
        <div className="band-head">
          <h2 id="how-title" className="band-title">
            How it works
          </h2>
        </div>
        <HowSteps />
      </section>

      <section className="band band-every" aria-labelledby="every-title">
        <div className="band-head">
          <h2 id="every-title" className="band-title">
            In every app
          </h2>
          <p className="band-lede">Whatever it does, each app RAK makes comes with these.</p>
        </div>
        <ul className="every">
          {EVERY.map(({ icon, title, body, Show }) => (
            <li key={title} className="every-item">
              <Icon name={icon} size={22} className="every-icon" />
              <div className="every-words">
                <h3>{title}</h3>
                <p>{body}</p>
              </div>
              <span className="every-show" aria-hidden="true">
                <Show />
              </span>
            </li>
          ))}
        </ul>
      </section>

      <section className="band band-faq" id="questions" aria-labelledby="faq-title">
        <div className="band-head">
          <h2 id="faq-title" className="band-title">
            Questions
          </h2>
        </div>
        <div className="faq">
          {FAQ.map((item) => (
            <details key={item.q} className="faq-item">
              <summary>
                <span>{item.q}</span>
                <Icon name="plus" size={18} className="faq-mark" />
              </summary>
              <p className="faq-a">{item.a}</p>
            </details>
          ))}
        </div>
      </section>

      <section className="closing" aria-labelledby="closing-title">
        <Lights className="closing-lights" salt={4} sag={0.8} />
        <h2 id="closing-title" className="closing-title">
          Open for business.
        </h2>
        <p className="closing-lede">Tell RAK about your business, and see the first step of your app go live at its own address.</p>
        <SignInOptions next="/projects" />
      </section>

      <footer className="site-footer">
        <div className="footer-brand">
          <Logo />
          <p>Apps for shops, salons, clinics, clubs, schools and ideas, made and run by RAK.</p>
        </div>
        <nav className="footer-nav" aria-label="On this page">
          <a href="#examples">What RAK can make</a>
          <a href="#how">How it works</a>
          <a href="#questions">Questions</a>
          <Link to="/signin">Sign in</Link>
        </nav>
        <p className="footer-note">Built on Inframan.</p>
      </footer>
    </Page>
  );
}
