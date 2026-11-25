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

const EVERY = [
  {
    icon: 'person',
    title: 'Sign-in for your customers',
    body: 'Continue with Google, or an Indian mobile number and a 6-digit code. No passwords to forget.',
  },
  {
    icon: 'photo',
    title: 'Your photos',
    body: 'Add photos of your products, your menu or your place, from your phone or a computer.',
  },
  {
    icon: 'key',
    title: 'An admin for your staff',
    body: 'Orders, bookings and members on one page, behind a PIN or a staff sign-in, with the owner able to do more.',
  },
  {
    icon: 'globe',
    title: 'Its own web address',
    body: 'It opens on any phone or computer, and people can add it to their home screen to open like an app.',
  },
];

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
          {EVERY.map((item) => (
            <li key={item.title} className="every-item">
              <Icon name={item.icon} size={22} className="every-icon" />
              <div>
                <h3>{item.title}</h3>
                <p>{item.body}</p>
              </div>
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
