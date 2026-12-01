import { useEffect, useId, useState } from 'react';
import Dialog from '../../components/Dialog.jsx';
import Icon from '../../components/Icon.jsx';
import QRCode from '../../components/QRCode.jsx';
import { Badge, Button, ButtonLink, Card } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import AndroidApp from './AndroidApp.jsx';
import { adminOf, appKey, projectApps, shareText, whatsAppShareURL } from './apps.js';
import '../../styles/project-apps.css';

/** A Copy button's state: copies text, and says Copied for two seconds. */
function useCopy(text) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return undefined;
    const t = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(t);
  }, [copied]);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };
  return [copied, copy];
}

/** A link's QR code, large, to scan from another phone. */
export function QRDialog({ open, onClose, url, label }) {
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Scan to open ${label}`}
      description="Point a phone’s camera at the code, and it opens the link."
      className="qr-dialog"
      footer={
        <Button variant="ghost" onClick={onClose}>
          Done
        </Button>
      }
    >
      <div className="qr-dialog-body">
        <QRCode value={url} size={248} label={`QR code of ${label}`} />
        <p className="qr-dialog-url">{displayURL(url)}</p>
      </div>
    </Dialog>
  );
}

/**
 * What can be done with a link: Open it (in a new tab), Copy it, Share it on
 * WhatsApp (where `share` is the text to send) and show its QR code (where
 * `qr`). `label` names what the link is of, for the buttons' names ("Partner
 * app", "the admin"); `openText` is the Open button's words. On a phone the
 * buttons beside Open are their icons alone.
 */
export function LinkActions({ url, label, openText = 'Open', openLabel, primary = false, share = null, qr = true, className = '' }) {
  const href = safeHref(url);
  const [copied, copy] = useCopy(href ?? '');
  const [qrOpen, setQrOpen] = useState(false);
  if (!href) return null;
  return (
    <div className={`link-actions ${className}`.trim()}>
      <ButtonLink
        variant={primary ? 'primary' : 'secondary'}
        size="sm"
        className="link-open"
        href={href}
        target="_blank"
        rel="noopener noreferrer"
        iconAfter="external"
        aria-label={openLabel ?? `${openText} ${label}`}
      >
        {openText}
      </ButtonLink>
      {typeof navigator !== 'undefined' && navigator.clipboard ? (
        <Button variant="ghost" size="sm" icon={copied ? 'check' : 'copy'} className="link-more" onClick={copy} aria-label={copied ? 'Copied' : `Copy the link of ${label}`}>
          <span className="link-words">{copied ? 'Copied' : 'Copy'}</span>
        </Button>
      ) : null}
      {share ? (
        <ButtonLink
          variant="ghost"
          size="sm"
          icon="whatsapp"
          className="link-more"
          href={whatsAppShareURL(share)}
          target="_blank"
          rel="noopener noreferrer"
          aria-label={`Share ${label} on WhatsApp`}
        >
          <span className="link-words">WhatsApp</span>
        </ButtonLink>
      ) : null}
      {qr ? (
        <>
          <Button variant="ghost" size="sm" icon="qr" className="link-more" onClick={() => setQrOpen(true)} aria-label={`Show the QR code of ${label}`}>
            <span className="link-words">QR code</span>
          </Button>
          <QRDialog open={qrOpen} onClose={() => setQrOpen(false)} url={href} label={label} />
        </>
      ) : null}
    </div>
  );
}

/** What the admin is, wherever it is shown beside the apps. */
export const ADMIN_WORDS = 'Where you and your staff manage everything your apps keep.';

/** A part of an app's card: its web app, its admin, its Android app. */
function AppPart({ icon, title, className = '', children }) {
  const id = useId();
  return (
    <section className={`app-part ${className}`.trim()} aria-labelledby={id}>
      <h3 id={id} className="app-part-title">
        <Icon name={icon} size={16} />
        {title}
      </h3>
      {children}
    </section>
  );
}

/** An address on its plate; under it, its QR code beside what can be done with it. */
function LinkBlock({ url, label, share = null, primary = false }) {
  const href = safeHref(url);
  return (
    <div className="app-link">
      <a className="app-url" href={href} target="_blank" rel="noopener noreferrer">
        {displayURL(url)}
      </a>
      <QRCode value={href} size={116} label={`QR code of ${label}`} className="app-qr" />
      <LinkActions url={href} label={label} primary={primary} share={share} qr={false} className="app-link-actions" />
    </div>
  );
}

/**
 * One app of the project, its equal of every other: its title and who it is
 * for, its web app (the address to open, copy, share on WhatsApp and scan),
 * the admin where this app serves it, and its Android app. One no release
 * has given an address yet says what comes here once it has one.
 */
function AppCard({ projectId, projectName, app, admin }) {
  const titleId = useId();
  const live = Boolean(app.url);
  return (
    <Card className="app-card" aria-labelledby={titleId} data-app={appKey(app)}>
      <div className="app-card-head">
        <h2 id={titleId} className="card-title app-card-title">
          {app.title}
        </h2>
        {live ? (
          <Badge tone="ok">Live</Badge>
        ) : (
          <Badge tone="neutral">Not live yet</Badge>
        )}
      </div>
      {app.for ? <p className="app-card-for">{app.for}</p> : null}

      <AppPart icon="globe" title="Web app">
        {live ? (
          <LinkBlock url={app.url} label={app.title} share={shareText(app, projectName)} primary />
        ) : (
          <p className="muted small">
            {app.title} goes live with your project’s next release. Its link to share, its QR code and its Android app
            appear here then.
          </p>
        )}
      </AppPart>

      {admin ? (
        <AppPart icon="key" title="Admin">
          <p className="muted small">{ADMIN_WORDS} Open it on your phone, and add it to your home screen to keep it a tap away.</p>
          <LinkBlock url={admin.url} label="the admin" />
        </AppPart>
      ) : null}

      <AppPart icon="phone" title="Android app">
        {live ? (
          <AndroidApp projectId={projectId} app={app.name} title={app.title} />
        ) : (
          <p className="muted small">{app.title} gets an Android app of its own once it is live at its address.</p>
        )}
      </AppPart>
    </Card>
  );
}

/**
 * The Apps section: every app of the project, in its order, each a card of
 * its own (docs/plans/several-apps.md), none above another. Shown once the
 * project is live.
 */
export default function AppsSection({ project, spec = null }) {
  const apps = projectApps(project);
  const admin = adminOf(project, spec);
  return (
    <div className="apps-section">
      <p className="apps-intro muted">
        {apps.length > 1
          ? `Your ${apps.length} apps, each at its own address. Share a link on WhatsApp, show its QR code to scan, or make it an Android app.`
          : 'Share your app’s link on WhatsApp, show its QR code to scan, or make it an Android app.'}
      </p>
      {apps.map((app) => (
        <AppCard
          key={appKey(app)}
          projectId={project.id}
          projectName={project.name}
          app={app}
          admin={admin && admin.app === app.name ? admin : null}
        />
      ))}
    </div>
  );
}
