import { chatLink } from '../api/whatsapp.js';
import Icon from './Icon.jsx';
import { ButtonLink } from './ui.jsx';
import useWhatsAppConfig from './useWhatsAppConfig.js';
import '../styles/whatsapp.css';

/**
 * The projects page's word on WhatsApp, once RAK is there: build and change
 * apps by chatting, and connect the account's number so they are the same
 * apps.
 */
export default function WhatsAppStrip() {
  const wa = useWhatsAppConfig();
  if (!wa) return null;
  return (
    <aside className="wa-strip" aria-labelledby="wa-strip-title">
      <span className="wa-strip-icon" aria-hidden="true">
        <Icon name="chat" size={20} />
      </span>
      <div className="wa-strip-words">
        <h2 id="wa-strip-title">Build your apps right from WhatsApp</h2>
        <p className="muted small">
          Message RAK{wa.number ? <> at <span className="whatsapp-number">{wa.number}</span></> : null}: plan, tap Build it, and
          hear there when your app goes live. Connect your number so your apps here are the same ones.
        </p>
      </div>
      <div className="wa-strip-actions">
        <ButtonLink variant="primary" icon="chat" href={chatLink(wa.chatURL)} target="_blank" rel="noopener noreferrer">
          Open WhatsApp
        </ButtonLink>
        <ButtonLink variant="ghost" href="/account#whatsapp">
          Connect your number
        </ButtonLink>
      </div>
    </aside>
  );
}
