import { useEffect, useRef } from 'react';

// Six example apps, each a lit card holding a small screen of that app in a
// look of its own: the range of what RAK makes. The businesses are made up and
// each card says it is an example; a screen is a picture of the app, so a
// screen reader reads the card's caption instead.

/** A QR code's look: its three corner squares and a steady scatter. It is drawn, not encoded. */
function qrPath(size = 25) {
  const on = new Set();
  const finder = (ox, oy) => {
    for (let y = 0; y < 7; y++) {
      for (let x = 0; x < 7; x++) {
        const edge = x === 0 || y === 0 || x === 6 || y === 6;
        const core = x >= 2 && x <= 4 && y >= 2 && y <= 4;
        if (edge || core) on.add(`${ox + x},${oy + y}`);
      }
    }
  };
  finder(0, 0);
  finder(size - 7, 0);
  finder(0, size - 7);
  const inFinder = (x, y) => (x < 8 && y < 8) || (x >= size - 8 && y < 8) || (x < 8 && y >= size - 8);
  let seed = 7;
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      if (inFinder(x, y)) continue;
      if (y === 6 || x === 6) {
        if ((x + y) % 2 === 0) on.add(`${x},${y}`);
        continue;
      }
      seed = (seed * 9301 + 49297) % 233280;
      if (seed / 233280 > 0.52) on.add(`${x},${y}`);
    }
  }
  return [...on].map((k) => {
    const [x, y] = k.split(',');
    return `M${x} ${y}h1v1h-1z`;
  }).join('');
}

const QR = qrPath();

function Bakery() {
  return (
    <div className="ex-screen ex-bakery">
      <span className="ex-small">Koregaon Park, Pune</span>
      <span className="ex-title">Mehta’s Bakery</span>
      <span className="ex-rows">
        <span className="ex-row">
          <span>Chocolate truffle, 1 kg</span>
          <b>₹1,150</b>
        </span>
        <span className="ex-row">
          <span>Mango cheesecake, ½ kg</span>
          <b>₹780</b>
        </span>
      </span>
      <span className="ex-label">Pickup today</span>
      <span className="ex-slots">
        <span>4:00</span>
        <span className="is-on">5:30</span>
        <span>7:00</span>
      </span>
      <span className="ex-cta">Order a cake</span>
    </div>
  );
}

function Salon() {
  return (
    <div className="ex-screen ex-salon">
      <span className="ex-title">Studio Noor</span>
      <span className="ex-who">
        <span className="ex-face" />
        Book with Sana
      </span>
      <span className="ex-days">
        <span>
          Mon<b>14</b>
        </span>
        <span className="is-on">
          Tue<b>15</b>
        </span>
        <span>
          Wed<b>16</b>
        </span>
        <span>
          Thu<b>17</b>
        </span>
      </span>
      <span className="ex-times">
        <span>10:30</span>
        <span className="is-gone">11:00</span>
        <span className="is-on">11:30</span>
        <span>12:00</span>
        <span>2:30</span>
        <span className="is-gone">3:00</span>
      </span>
      <span className="ex-cta">Book 11:30 on Tuesday</span>
    </div>
  );
}

function Clinic() {
  return (
    <div className="ex-screen ex-clinic">
      <span className="ex-title">Rao Family Clinic</span>
      <span className="ex-queue">
        <span className="ex-small">Now seeing</span>
        <b>14</b>
        <span className="ex-small">Your token is 17, about 25 min</span>
      </span>
      <span className="ex-rows">
        <span className="ex-doc">
          <b>Dr. Anita Rao</b>
          <span>General · today 6 to 9 pm</span>
        </span>
        <span className="ex-doc">
          <b>Dr. Vikram Rao</b>
          <span>Children · Saturday 10 to 1</span>
        </span>
      </span>
      <span className="ex-cta">Book a visit</span>
    </div>
  );
}

function Club() {
  return (
    <div className="ex-screen ex-club">
      <span className="ex-title">Koramangala Runners</span>
      <span className="ex-event">
        <span className="ex-small">Sunday, 6:00 am</span>
        <b>Cubbon Park 10K</b>
        <span className="ex-going">
          <span className="ex-faces">
            <span />
            <span />
            <span />
          </span>
          28 going
        </span>
      </span>
      <span className="ex-cta">I’m in</span>
      <span className="ex-member">
        <span className="ex-small">Members’ area</span>
        <span>Your runs, your pace, the next meet</span>
      </span>
    </div>
  );
}

function School() {
  return (
    <div className="ex-screen ex-school">
      <span className="ex-title">Sunrise Public School</span>
      <span className="ex-tabs">
        <span className="is-on">Class 5B</span>
        <span>Whole school</span>
      </span>
      <span className="ex-notices">
        <span className="ex-notice">
          <b>Sports day on Friday</b>
          <span>White shoes, please. Parents welcome from 9.</span>
          <i>New</i>
        </span>
        <span className="ex-notice">
          <b>Parent-teacher meeting</b>
          <span>Saturday, 10 am, in the hall.</span>
        </span>
        <span className="ex-notice">
          <b>Library books due Monday</b>
          <span>Bring them back to Ms. Iyer.</span>
        </span>
      </span>
      <span className="ex-cta">Add to my calendar</span>
    </div>
  );
}

function Shop() {
  return (
    <div className="ex-screen ex-shop">
      <span className="ex-title">Sharma General Store</span>
      <span className="ex-rows">
        <span className="ex-row">
          <span>Atta, 5 kg</span>
          <b>₹265</b>
        </span>
        <span className="ex-row">
          <span>Toor dal, 1 kg</span>
          <b>₹165</b>
        </span>
      </span>
      <span className="ex-pay">
        <span className="ex-qr">
          <svg viewBox="-2 -2 29 29" focusable="false">
            <path d={QR} />
          </svg>
        </span>
        <span className="ex-pay-words">
          <b>Pay ₹430 by UPI</b>
          <span>Scan with any UPI app. The shop marks it paid.</span>
        </span>
      </span>
      <span className="ex-cta">I’ve paid</span>
    </div>
  );
}

export const EXAMPLES = [
  { key: 'bakery', name: 'Mehta’s Bakery', what: 'Cake orders, with a pickup slot for each one.', Screen: Bakery },
  { key: 'salon', name: 'Studio Noor', what: 'Bookings by stylist and time, never double-booked.', Screen: Salon },
  { key: 'clinic', name: 'Rao Family Clinic', what: 'Appointments, and a queue that updates itself.', Screen: Clinic },
  { key: 'club', name: 'Koramangala Runners', what: 'Members, events and sign-ups for the next run.', Screen: Club },
  { key: 'school', name: 'Sunrise Public School', what: 'Notices for parents, with dates to add to a calendar.', Screen: School },
  { key: 'shop', name: 'Sharma General Store', what: 'Orders paid with a UPI QR code for the amount.', Screen: Shop },
];

/** Each card's bulb comes on as the card comes into view. The cards are always there. */
function useLampsComeOn(list) {
  useEffect(() => {
    const el = list.current;
    if (!el || typeof IntersectionObserver === 'undefined') return undefined;
    el.classList.add('is-waiting');
    const io = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          entry.target.classList.add('is-lit');
          io.unobserve(entry.target);
        }
      },
      { threshold: 0.35 },
    );
    el.querySelectorAll('.example').forEach((li) => io.observe(li));
    return () => io.disconnect();
  }, [list]);
}

export default function Examples() {
  const list = useRef(null);
  useLampsComeOn(list);
  return (
    <div className="examples-scroll" role="region" aria-label="Example apps" tabIndex={0}>
      <ul ref={list} className="examples">
        {EXAMPLES.map(({ key, name, what, Screen }, i) => (
          <li key={key} className={`example is-${key}`} style={{ '--i': i % 3 }}>
            <figure className="example-card">
              <div className="example-lamp" aria-hidden="true">
                <Screen />
              </div>
              <figcaption className="example-caption">
                <span className="example-tag">Example</span>
                <h3 className="example-name">{name}</h3>
                <p className="example-what">{what}</p>
              </figcaption>
            </figure>
          </li>
        ))}
      </ul>
    </div>
  );
}
