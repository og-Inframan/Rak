import { useEffect } from 'react';
import { Page } from '../components/Layout.jsx';
import Icon from '../components/Icon.jsx';
import SignInOptions from './SignInOptions.jsx';

const STEPS = [
  {
    icon: 'chat',
    title: 'Tell us what you need',
    body: 'Chat with RAK’s planner about your business: who your customers are, what they should be able to do, what you want to keep track of.',
  },
  {
    icon: 'doc',
    title: 'We write a plan you approve',
    body: 'The planner turns the conversation into a plan in plain words. Change anything you like, then pick a palette and a design. Nothing is built until you choose your design.',
  },
  {
    icon: 'rocket',
    title: 'Your app is live',
    body: 'RAK builds the app, tests it and puts it live at its own address, usually in about 20 minutes. Ask for changes any time.',
  },
];

function Preview() {
  return (
    <div className="preview" aria-hidden="true">
      <div className="preview-bar">
        <span />
        <span />
        <span />
      </div>
      <div className="preview-body">
        <div className="bubble bubble-user">We’re a bakery. I want people to order cakes online and pick a collection time.</div>
        <div className="bubble bubble-planner">
          Got it. Should customers pay when they order, or when they collect? And how many days’ notice do you need for a cake?
        </div>
        <div className="preview-spec">
          <div className="preview-spec-head">
            <Icon name="doc" size={14} />
            <span>Plan v1 · Cake orders</span>
          </div>
          <span className="preview-line" />
          <span className="preview-line short" />
          <span className="preview-build">Pick a palette</span>
        </div>
      </div>
    </div>
  );
}

export default function Landing() {
  useEffect(() => {
    document.title = 'RAK — the app you need, built for you';
  }, []);

  return (
    <Page className="landing">
      <section className="hero" aria-labelledby="hero-title">
        <div className="hero-copy">
          <p className="eyebrow">Apps for your business, club or idea</p>
          <h1 id="hero-title">The app you need, built for you.</h1>
          <p className="lede">
            Describe it in a conversation. RAK writes the plan, builds a real app with its own database, and puts it live at its
            own address.
          </p>
          <SignInOptions next="/projects" />
          <p className="fineprint">No code, no hosting to set up.</p>
        </div>
        <Preview />
      </section>

      <section className="steps" aria-labelledby="how-title">
        <h2 id="how-title" className="section-title">
          How it works
        </h2>
        <ol className="steps-list">
          {STEPS.map((step, i) => (
            <li key={step.title} className="step-card">
              <span className="step-num" aria-hidden="true">
                {i + 1}
              </span>
              <span className="step-icon">
                <Icon name={step.icon} size={20} />
              </span>
              <h3>{step.title}</h3>
              <p>{step.body}</p>
            </li>
          ))}
        </ol>
      </section>

      <footer className="site-footer">
        <span>RAK</span>
        <span className="muted">Built on Inframan.</span>
      </footer>
    </Page>
  );
}
