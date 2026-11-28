import { useEffect } from 'react';
import { Page } from '../components/Layout.jsx';
import Icon from '../components/Icon.jsx';
import PlanCards from './pricing/PlanCards.jsx';
import usePlans from './pricing/usePlans.js';

/** The questions people ask about plans and credits, from what the plans say. */
export function pricingFAQ(data) {
  const free = data?.plans?.find((p) => p.id === 'free');
  const numbers = free?.test_numbers || 10;
  const gallery = free ? free.gallery : true;
  return [
    {
      q: 'What is a credit?',
      a: 'Credits are how RAK counts the AI work it does for you. Each turn of the planning chat, each build of your app, and each sign-in code sent by SMS spends some. A chat turn usually spends a small part of one credit, and a build spends more. Your account shows what each one spent.',
    },
    {
      q: 'How much of my app gets built?',
      a: 'All of it, on every plan. RAK builds your plan step by step, and every change you accept, each step live as soon as it’s made, as far as your credits go. A step that needs more credits than are left waits, and is built once credits come: your next month’s, or a plan with more.',
    },
    {
      q: 'Do unused credits carry over?',
      a: 'No. Each month your plan gives its credits again, and they take the place of whatever was left from the month before.',
    },
    {
      q: 'What does it mean that a Free app sleeps?',
      a: 'When nobody has visited for a while, a Free app stops running. The next visit wakes it: that first visit takes a little longer, then the app is as quick as ever. Go Live and Pro apps are always on.',
    },
    {
      q: 'What are test phone numbers?',
      a: `On Free, your app doesn’t send sign-in codes by text message. To try phone sign-in, add up to ${numbers} test numbers on your project’s page, each with its own code: signing in with one takes that code, and no message is sent. Go Live and Pro send real codes by SMS, and test numbers work there too.`,
    },
    ...(gallery
      ? [
          {
            q: 'Will other people see my app?',
            a: 'On Free, yes. Every live Free app appears in RAK’s gallery of what it has built, with a picture of its home screen and a link to it. Go Live or Go Pro to keep yours out.',
          },
        ]
      : []),
  ];
}

export default function Pricing() {
  const plans = usePlans();

  useEffect(() => {
    document.title = 'Pricing · RAK';
  }, []);

  return (
    <Page className="pricing-page">
      <div className="page-head">
        <div>
          <h1>Pricing</h1>
          <p className="muted">Start free with one app. Every plan builds your whole plan, as far as its credits go. Pay for more credits, the best AI, or an app that’s always on.</p>
        </div>
      </div>
      <PlanCards plans={plans} />
      <section className="pricing-faq" aria-labelledby="pricing-faq-title">
        <h2 id="pricing-faq-title" className="pricing-faq-title">
          Questions
        </h2>
        <div className="faq">
          {pricingFAQ(plans.data).map((item) => (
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
    </Page>
  );
}
