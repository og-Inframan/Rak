import { useEffect } from 'react';
import { Link } from 'react-router-dom';
import { useAuth } from '../auth/AuthContext.jsx';
import { Logo, Page } from '../components/Layout.jsx';
import Icon from '../components/Icon.jsx';
import Lights from '../components/Lights.jsx';
import useWhatsAppConfig from '../components/useWhatsAppConfig.js';
import { RAK_EMAIL, numberWord, priceWords, writeToUs } from '../lib/plans.js';
import { CUSTOM_DOMAINS, FROM_ROCKET_PATH, OFFER, ROCKET } from './fromRocket.js';
import usePlans, { productsOf } from './pricing/usePlans.js';
import SignInOptions from './SignInOptions.jsx';
import '../styles/from-rocket.css';

export const TITLE = 'Rocket.new is shutting down: move your app to RAK';
export const DESCRIPTION =
  'Rocket.new closes on 31 December 2026, and the apps it hosts go offline. RAK, a Rocket.new alternative, reads your app, builds it again with you in a chat and keeps it live.';

/**
 * The page's title, description and Open Graph tags while it is open; what
 * was there before comes back as it closes. A crawler that runs the page reads
 * them; a link preview, which reads index.html alone, does not.
 */
function usePageMeta({ title, description, path }) {
  useEffect(() => {
    const before = document.title;
    document.title = title;
    const restores = [];
    const set = (attr, key, value) => {
      let el = document.head.querySelector(`meta[${attr}="${key}"]`);
      if (el) {
        const old = el.getAttribute('content');
        restores.push(() => el.setAttribute('content', old));
      } else {
        el = document.createElement('meta');
        el.setAttribute(attr, key);
        document.head.appendChild(el);
        const made = el;
        restores.push(() => made.remove());
      }
      el.setAttribute('content', value);
    };
    set('name', 'description', description);
    set('property', 'og:type', 'website');
    set('property', 'og:title', title);
    set('property', 'og:description', description);
    set('property', 'og:url', `${window.location.origin}${path}`);
    set('name', 'twitter:card', 'summary');
    return () => {
      document.title = before;
      restores.reverse().forEach((undo) => undo());
    };
  }, [title, description, path]);
}

/** "Saturday 5 December 2026", as RAK says a date. */
function dateWords(iso, { weekday = false } = {}) {
  const d = new Date(`${iso}T12:00:00+05:30`);
  return new Intl.DateTimeFormat('en-IN', {
    weekday: weekday ? 'long' : undefined,
    day: 'numeric',
    month: 'long',
    year: 'numeric',
    timeZone: 'Asia/Kolkata',
  })
    .format(d)
    .replace(',', '')
    .replace(/(\d+) /, '$1\u00a0');
}

/** A date's day of the month and its month's short name: ["5", "Dec"]. */
function dayAndMonth(iso) {
  const d = new Date(`${iso}T12:00:00+05:30`);
  const day = new Intl.DateTimeFormat('en-IN', { day: 'numeric', timeZone: 'Asia/Kolkata' }).format(d);
  const month = new Intl.DateTimeFormat('en-IN', { month: 'short', timeZone: 'Asia/Kolkata' }).format(d);
  return [day, month];
}

/** How many apps Pro holds, in words: "up to three apps"; "more than one app" before the plans are read. */
export function proAppsWords(plans) {
  const n = plans?.plans?.find((p) => p.id === 'pro')?.max_apps;
  return Number.isInteger(n) && n > 1 ? `up to ${numberWord(n)} apps` : 'more than one app';
}

/** The answer to "What does it cost?", from the plans the api gives (or none, before they are read). */
export function costAnswer(plans) {
  const products = productsOf(plans?.products);
  const goLive = products.goLiveMonth ? ` (${priceWords(products.goLiveMonth)})` : '';
  const pro = products.proMonth ? ` (${priceWords(products.proMonth)})` : '';
  const free = plans?.plans?.find((p) => p.id === 'free');
  const gallery = (free ? free.gallery : true) ? ', and is shown in RAK’s gallery of what it has built' : '';
  return (
    `You can start free, with one app. Hosting is included on every plan: a Free app sleeps when nobody visits and wakes on the next visit${gallery}. ` +
    `Go Live${goLive} keeps one app always on, and Pro${pro} holds ${proAppsWords(plans)} and builds with the best AI. ` +
    'Building spends credits, and a big app can need more than a month of Free’s. Your account shows what each step spends, and a step that needs more credits than are left waits until more come.'
  );
}

/** The CTA: Google sign-in for someone new, their projects for someone signed in. */
function MoveCTA() {
  const auth = useAuth();
  if (auth.status === 'signed_in') {
    return (
      <div className="signin-options signin-start">
        <Link to="/projects" className="btn btn-primary btn-lg">
          <span>Start a project</span>
          <Icon name="arrowRight" size={18} />
        </Link>
      </div>
    );
  }
  return <SignInOptions next="/projects" />;
}

/** A conversation of the move, in small: a labelled example, not a control. */
function MoveChat() {
  return (
    <figure className="mover-chat-figure">
      <div className="mover-chat" aria-hidden="true">
        <div className="mover-chat-head">
          <span className="mover-chat-avatar">R</span>
          <span className="mover-chat-name">
            RAK
            <span>Rosie’s Bakery</span>
          </span>
        </div>
        <div className="mover-chat-body">
          <p className="mover-msg mover-you" lang="hi">
            मेरी बेकरी का ऐप Rocket पर बना था। अब इसे RAK पर चलाना है।
          </p>
          <p className="mover-msg mover-you mover-file">
            <span className="mover-file-icon">
              <Icon name="paperclip" size={15} />
            </span>
            <span>
              <strong>rosies-bakery</strong>
              <span>Uploaded as rosies-bakery.zip</span>
            </span>
          </p>
          <p className="mover-msg mover-rak" lang="hi">
            आपका ऐप पढ़ लिया। इसमें केक का मेन्यू, ऑर्डर देना और आपके ऑर्डर का पेज है। पहले मेन्यू और ऑर्डर बनाऊँ?
          </p>
          <p className="mover-msg mover-rak mover-live">
            <span className="mover-live-dot" />
            <span>
              <strong>Step 1 is live</strong>
              <span className="mover-url">web-rosies-bakery.prod-1a2b3c4d.inframan.live</span>
            </span>
          </p>
        </div>
      </div>
      <figcaption>An example, in Hindi. English works the same way.</figcaption>
    </figure>
  );
}

/** Rocket's dates, and what happens on each. */
function Deadlines() {
  const stops = dayAndMonth(ROCKET.buildingStops);
  const closes = dayAndMonth(ROCKET.closes);
  return (
    <section className="band band-mover-dates" id="dates" aria-labelledby="dates-title">
      <div className="band-head">
        <h2 id="dates-title" className="band-title">
          What Rocket’s closing means
        </h2>
        <p className="band-lede">Rocket told its users on 28 November 2026 that it is shutting down. Two dates matter.</p>
      </div>
      <ol className="mover-dates">
        <li className="mover-date">
          <time className="mover-date-day" dateTime={ROCKET.buildingStops}>
            <b>{stops[0]}</b>
            <span>{stops[1]}</span>
          </time>
          <div className="mover-date-words">
            <h3>Building stops</h3>
            <p>
              {dateWords(ROCKET.buildingStops, { weekday: true })} is the last day you can make or change an app on Rocket.
            </p>
          </div>
        </li>
        <li className="mover-date">
          <time className="mover-date-day" dateTime={ROCKET.closes}>
            <b>{closes[0]}</b>
            <span>{closes[1]}</span>
          </time>
          <div className="mover-date-words">
            <h3>Apps go offline</h3>
            <p>
              On {dateWords(ROCKET.closes)} Rocket closes for good. The apps it hosts go offline, custom domains included, and
              accounts and projects can no longer be opened.
            </p>
          </div>
        </li>
      </ol>
      <p className="mover-dates-note">
        Until it closes, Rocket still lets you download your app’s code, so do that first. Rocket says paid users get their
        unused time refunded.
      </p>
      <p className="mover-source">
        From what Rocket told its users,{' '}
        <a href={ROCKET.source} target="_blank" rel="noopener noreferrer">
          as reported by TechCrunch
        </a>
        . RAK isn’t connected with Rocket.
      </p>
    </section>
  );
}

const STEPS = [
  {
    title: 'Download your app from Rocket',
    body: 'In Rocket, open your project’s code in a web browser and download it as a .zip. If it’s on GitHub, its address will do instead.',
  },
  {
    title: 'Attach it in RAK',
    body: 'Sign in and start a project. In its chat, tap the paperclip beside the message box to attach an app, then choose your .zip, or paste its GitHub address.',
  },
  {
    title: 'RAK builds it, and keeps it live',
    body: 'RAK’s planner reads how your app works and writes a plan with you. Pick a look, press Build, and RAK makes your app step by step, live at its own address. Then ask for changes in the chat.',
  },
];

function HowMoving() {
  return (
    <section className="band band-how" id="how" aria-labelledby="how-title">
      <div className="band-head">
        <h2 id="how-title" className="band-title">
          How moving works
        </h2>
        <p className="band-lede">Three steps, and no code to write. Start well before 31 December, so you have time to try your app.</p>
      </div>
      <ol className="how-steps" aria-labelledby="how-title">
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
      <div className="mover-reads card">
        <h3>What RAK can read</h3>
        <p>
          A website or web app reads best: React, Next.js, Vue, plain HTML and the like. RAK reads a Flutter app’s code too.
          Built with something else?{' '}
          <a href={writeToUs('Moving my app from Rocket')}>Write to us first</a>, and we’ll tell you.
        </p>
        <p>
          A .zip can be 20 MB at most: leave out folders like node_modules and builds. A GitHub repository can be public, or
          private with a read-only token that RAK shows you how to make.
        </p>
        <p>
          RAK doesn’t run Rocket’s code. It reads it to learn your app’s pages, what people do on them and what it keeps, and
          builds your app again. Nothing is built until you press Build.
        </p>
      </div>
    </section>
  );
}

/** The three people the page is for, each with what moving does for them. */
export function WhoFor({ whatsapp = false, plans = null }) {
  const cards = [
    {
      key: 'live',
      title: 'Your app is live',
      body: 'A shop, a booking page, a site your customers use: on 31\u00a0December it goes offline with Rocket. Attach it to RAK now, and RAK builds it again and keeps it running at its own address.',
    },
    {
      key: 'building',
      title: 'You were still building',
      body: `Building on Rocket stops after 5\u00a0December. Bring what you have, tell the planner what is still to come, and carry on in RAK’s chat, in Hindi or English${
        whatsapp ? ', or on WhatsApp' : ''
      }.`,
    },
    {
      key: 'clients',
      title: 'You build for clients',
      body: `Move each client’s app as a project of its own. One account on Pro holds ${proAppsWords(plans)}, and a client can also sign up with an account of their own.`,
    },
  ];
  return (
    <section className="band band-mover-who" id="who" aria-labelledby="who-title">
      <div className="band-head">
        <h2 id="who-title" className="band-title">
          Live, half-built, or a client’s
        </h2>
      </div>
      <ul className="mover-who">
        {cards.map((c) => (
          <li key={c.key} className="mover-who-card card">
            <h3>{c.title}</h3>
            <p>{c.body}</p>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** What RAK gives an app, only what it does today; the domain line once CUSTOM_DOMAINS is on. */
export function WhatYouGet({ customDomains = CUSTOM_DOMAINS, whatsapp = false }) {
  const items = [
    {
      key: 'hosting',
      icon: 'globe',
      title: 'Hosting included',
      body: 'Your app runs on RAK’s servers at its own address, on every plan, with nothing to set up. A Free app sleeps when nobody visits; Go Live and Pro apps are always on.',
    },
    customDomains
      ? {
          key: 'domain',
          icon: 'globe',
          title: 'Your own domain',
          body: 'Point your own domain at your app on RAK, and your customers find it where they always did.',
        }
      : null,
    {
      key: 'chat',
      icon: 'chat',
      title: 'Changes by chat, in Hindi or English',
      body: 'Ask for a change as you would ask a person. The planner writes it up for you to accept, and your app stays live while it’s made.',
    },
    whatsapp
      ? {
          key: 'whatsapp',
          icon: 'chat',
          title: 'On WhatsApp too',
          body: 'Connect your number, and make and change your apps by chatting with RAK on WhatsApp. RAK tells you there when they go live.',
        }
      : null,
    {
      key: 'android',
      icon: 'phone',
      title: 'An Android app',
      body: 'On Go Live and Pro, an Android app of your app, to install on phones or publish on Google Play from your own developer account.',
    },
    {
      key: 'every',
      icon: 'person',
      title: 'What every RAK app has',
      body: 'Sign-in for your customers with Google or an Indian mobile number, your photos, and an admin page for your staff.',
    },
  ].filter(Boolean);
  return (
    <section className="band band-mover-gives" id="what-you-get" aria-labelledby="gives-title">
      <div className="band-head">
        <h2 id="gives-title" className="band-title">
          What RAK gives your app
        </h2>
      </div>
      <ul className="mover-gives">
        {items.map((item) => (
          <li key={item.key} className="mover-give">
            <Icon name={item.icon} size={22} className="mover-give-icon" />
            <div>
              <h3>{item.title}</h3>
              <p>{item.body}</p>
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** The questions someone moving asks, answered as RAK is today. */
export function moverFAQ({ plans = null, customDomains = CUSTOM_DOMAINS } = {}) {
  return [
    {
      q: 'Does my data come too?',
      a: `Yes, once your new app is live, from files you export. The code you download doesn’t hold your records (your customers, orders, bookings, products): a Rocket app keeps them in a Supabase project, which you can open at supabase.com. Before 31 December, open each table in Supabase’s Table Editor and export it as CSV. When your app on RAK is live, open its project and use Bring your data: upload the CSV files (or a .zip of them), check where each column goes, and RAK brings them in. You can undo an import if it isn’t right. Passwords don’t come across: your customers sign in again with a code sent to their phone, or with Google, using the same number or email, and find their orders there. Photos and other files aren’t moved yet. Stuck, or your data is somewhere else? Write to us at ${RAK_EMAIL}.`,
    },
    {
      q: 'What does it cost?',
      a: costAnswer(plans),
    },
    {
      q: 'How long does it take?',
      a: 'Reading your app takes seconds. Then a few minutes with the planner and a look to pick, and once you press Build the first step is usually live in about 20 minutes. The rest of your plan follows step by step, as far as your credits go, and your app stays live meanwhile.',
    },
    {
      q: 'Will it be the same app?',
      a: 'It does what yours does: the same pages, the same things for your customers to do, with your business’s name and words. It is built again rather than copied, and you pick its look as you go. If you liked how it looked on Rocket, tell the planner.',
    },
    {
      q: 'My Rocket app is a mobile app. Can RAK take it?',
      a: 'Yes, if you have its code: RAK reads a Flutter app’s code too. What RAK makes is a web app that opens on any phone and can be added to the home screen, and on Go Live and Pro an Android app of it for Google Play. An iPhone app for the App Store it can’t make yet.',
    },
    {
      q: 'Will everything my app does work on RAK?',
      a: 'Most of what a shop, booking or service app does: pages, orders, bookings, members, photos, sign-in and an admin page. A few things RAK can’t make yet: card payments and online checkout (an order can show a UPI QR code for its amount instead), sending email or text messages other than sign-in codes, and passwords. When the planner reads your app, it says which parts it would leave out, before anything is built.',
    },
    {
      q: 'Can I keep my own domain?',
      a: customDomains
        ? 'Yes. Point your domain at your app on RAK, and your customers find it where they always did.'
        : 'Not yet. Your app is live at its own address on RAK, which you can share, and which people can add to their home screen.',
    },
    {
      q: 'Is RAK part of Rocket?',
      a: 'No. RAK isn’t connected with Rocket or the company behind it. This page is for people whose apps are there; what it says of Rocket’s closing is from what Rocket told its users.',
    },
  ];
}

export default function FromRocket({ customDomains = CUSTOM_DOMAINS, offer = OFFER }) {
  usePageMeta({ title: TITLE, description: DESCRIPTION, path: FROM_ROCKET_PATH });
  const plans = usePlans();
  const wa = useWhatsAppConfig();

  return (
    <Page className="landing from-rocket">
      <section className="hero" aria-labelledby="hero-title">
        <Lights className="hero-lights" salt={2} />
        <div className="hero-inner">
          <div className="hero-copy">
            <span className="mover-kicker">Moving from Rocket?</span>
            <h1 id="hero-title" className="hero-title">
              Rocket is closing. <em>Keep your app online.</em>
            </h1>
            <p className="lede">
              Rocket.new stops building after {dateWords(ROCKET.buildingStops, { weekday: true })} and closes on{' '}
              {dateWords(ROCKET.closes)}, when the apps it hosts go offline. RAK reads your app, builds it again with you in a
              chat, in Hindi or English, and keeps it running.
            </p>
            <MoveCTA />
            {offer ? <p className="mover-offer">{offer}</p> : null}
            <p className="fineprint">Free to start, with one app. RAK isn’t connected with Rocket.</p>
            <a className="hero-unsure" href="#how">
              <span className="hero-unsure-q">Three steps:</span>{' '}
              <span className="hero-unsure-go">
                How moving works
                <Icon name="arrowRight" size={16} />
              </span>
            </a>
          </div>
          <MoveChat />
        </div>
      </section>

      <Deadlines />

      <HowMoving />

      <WhoFor whatsapp={Boolean(wa)} plans={plans.data} />

      <WhatYouGet customDomains={customDomains} whatsapp={Boolean(wa)} />

      <section className="band band-faq" id="questions" aria-labelledby="faq-title">
        <div className="band-head">
          <h2 id="faq-title" className="band-title">
            Questions
          </h2>
        </div>
        <div className="faq">
          {moverFAQ({ plans: plans.data, customDomains }).map((item) => (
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
        <Lights className="closing-lights" salt={5} sag={0.8} />
        <h2 id="closing-title" className="closing-title">
          Don’t wait for the 31st.
        </h2>
        <p className="closing-lede">Download your app from Rocket today, and start your project on RAK.</p>
        <MoveCTA />
      </section>

      <footer className="site-footer">
        <div className="footer-brand">
          <Logo />
          <p>Apps for shops, salons, clinics, clubs, schools and ideas, made and run by RAK.</p>
        </div>
        <nav className="footer-nav" aria-label="More from RAK">
          <Link to="/">Home</Link>
          <Link to="/pricing">Pricing</Link>
          <Link to="/built-with-rak">Built with RAK</Link>
          <Link to="/signin">Sign in</Link>
        </nav>
        <p className="footer-note">RAK isn’t connected with Rocket. Built on Inframan.</p>
      </footer>
    </Page>
  );
}
