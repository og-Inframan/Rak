import { chatLink } from '../../api/whatsapp.js';
import Icon from '../../components/Icon.jsx';
import { ButtonLink } from '../../components/ui.jsx';
import useWhatsAppConfig from '../../components/useWhatsAppConfig.js';
import '../../styles/whatsapp.css';

const POINTS = [
  { title: 'Message RAK', body: 'Say what your business needs, in your own words. The planner asks a few questions.' },
  { title: 'Tap Build it', body: 'Read the plan in the chat, and tap Build it when it is right. Your credits work as on the web.' },
  { title: 'Hear when it is live', body: 'RAK tells you on WhatsApp as each part goes live, with the address to open and share.' },
];

/** A WhatsApp chat, in small: a picture, not a control. */
function ChatPicture() {
  return (
    <div className="wa-chat" aria-hidden="true">
      <div className="wa-chat-head">
        <span className="wa-chat-avatar">R</span>
        <span className="wa-chat-name">
          RAK
          <span>online</span>
        </span>
      </div>
      <div className="wa-chat-body">
        <p className="wa-msg wa-you">Hi RAK, I want a website for my bakery in Pune 🎂</p>
        <p className="wa-msg wa-rak">Lovely! Should people order cakes for pickup, or see the menu and call you?</p>
        <p className="wa-msg wa-you">Order cakes for pickup</p>
        <div className="wa-msg wa-rak">
          <p>Here is your plan, in three steps: the menu, ordering, and your orders page.</p>
          <span className="wa-button">Build it</span>
        </div>
        <p className="wa-msg wa-rak">Rosie’s Bakery is live 🎉 Open it here: rosies-bakery…inframan.live</p>
      </div>
    </div>
  );
}

/**
 * The landing's "build on WhatsApp": shown once RAK is on WhatsApp, with the
 * chat's link and RAK's number.
 */
export default function WhatsAppBand() {
  const wa = useWhatsAppConfig();
  if (!wa) return null;
  return (
    <section className="band band-whatsapp" id="whatsapp" aria-labelledby="whatsapp-title">
      <div className="wa-band">
        <div className="wa-band-words">
          <span className="wa-kicker">
            <Icon name="chat" size={14} />
            New: RAK on WhatsApp
          </span>
          <h2 id="whatsapp-title" className="band-title">
            Build your app right from WhatsApp
          </h2>
          <p className="band-lede">
            Nothing to download and no form to fill. Chat with RAK where you already chat, and get your app live at its own
            address.
          </p>
          <ol className="wa-points">
            {POINTS.map((p, i) => (
              <li key={p.title}>
                <span className="wa-point-n">{i + 1}</span>
                <span>
                  <strong>{p.title}</strong> {p.body}
                </span>
              </li>
            ))}
          </ol>
          <div className="wa-cta">
            <ButtonLink
              variant="primary"
              size="lg"
              icon="chat"
              href={chatLink(wa.chatURL)}
              target="_blank"
              rel="noopener noreferrer"
            >
              Message RAK on WhatsApp
            </ButtonLink>
            {wa.number ? <span className="wa-cta-number whatsapp-number">{wa.number}</span> : null}
          </div>
          <p className="fineprint">Already on the web? Connect your number on your account page, and your apps are there too.</p>
        </div>
        <ChatPicture />
      </div>
    </section>
  );
}

/** The hero's line under its sign-in: start on WhatsApp instead. */
export function WhatsAppHeroLink() {
  const wa = useWhatsAppConfig();
  if (!wa) return null;
  return (
    <a className="hero-whatsapp" href={chatLink(wa.chatURL)} target="_blank" rel="noopener noreferrer">
      <Icon name="chat" size={16} />
      <span>Or build it on WhatsApp</span>
      <Icon name="arrowRight" size={16} />
    </a>
  );
}

/** The footer's link to the band, where it is shown. */
export function WhatsAppFooterLink() {
  const wa = useWhatsAppConfig();
  if (!wa) return null;
  return <a href="#whatsapp">Build on WhatsApp</a>;
}
