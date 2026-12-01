import { useCallback, useEffect, useState } from 'react';
import { DOMAIN_STATES, forgetDomain, getAdminDomains } from '../../api/domains.js';
import Icon from '../../components/Icon.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { safeHref } from '../../lib/format.js';
import { when } from './adminWords.js';

/**
 * A project's own domains, for an admin: every one its owner added, with its
 * state and what went wrong, and those taken off its app that Inframan still
 * holds. Inframan lets a person alone take a domain off it, so an admin does,
 * in Inframan's console, then forgets it here, so another may add it.
 */
export default function AdminDomains({ projectId }) {
  const [domains, setDomains] = useState(null);
  const [loadError, setLoadError] = useState(null);
  const [busy, setBusy] = useState('');
  const [forgetError, setForgetError] = useState(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      setDomains(await getAdminDomains(projectId));
    } catch (err) {
      setLoadError(err);
    }
  }, [projectId]);

  useEffect(() => {
    setDomains(null);
    load();
  }, [load]);

  const forget = async (d) => {
    setBusy(d.id);
    setForgetError(null);
    try {
      await forgetDomain(d.id);
      setDomains((list) => (list ?? []).filter((x) => x.id !== d.id));
    } catch (err) {
      setForgetError(err);
    } finally {
      setBusy('');
    }
  };

  if (loadError) {
    // Said quietly: an api from before own domains has no such route.
    return (
      <Card aria-label="Own domains">
        <h2 className="card-title">Own domains</h2>
        <p className="muted small">
          The project’s domains didn’t load. {loadError.message}{' '}
          <Button variant="ghost" size="sm" onClick={load}>
            Try again
          </Button>
        </p>
      </Card>
    );
  }
  if (!domains) {
    return (
      <Card aria-label="Own domains">
        <h2 className="card-title">Own domains</h2>
        <Skeleton width="70%" height={14} />
      </Card>
    );
  }
  if (!domains.length) return null;
  return (
    <Card aria-label="Own domains">
      <h2 className="card-title">Own domains</h2>
      <ul className="admin-domains" aria-label="The project's domains">
        {domains.map((d) => {
          const state = DOMAIN_STATES[d.state] ?? DOMAIN_STATES.dns;
          const href = d.state === 'live' ? safeHref(d.url) : null;
          return (
            <li key={d.id} className="admin-domain">
              <div className="admin-domain-head">
                {href ? (
                  <a href={href} target="_blank" rel="noopener noreferrer">
                    {d.domain} <Icon name="external" size={12} />
                  </a>
                ) : (
                  <span>{d.domain}</span>
                )}
                <Badge tone={state.tone}>{state.label}</Badge>
              </div>
              <span className="small muted">
                {d.app ? `The ${d.app} app` : 'The main app'} · added on {when(d.createdAt)}
                {d.checkedAt ? ` · last looked at on ${when(d.checkedAt)}` : ''}
              </span>
              {d.error ? <p className="small muted">{d.error}</p> : null}
              {d.state === 'detached' ? (
                <div className="admin-domain-detached">
                  <p className="small">
                    Out of its app. Remove {d.domain} in Inframan’s console (Settings → Domains of Prod), then forget it
                    here, so another project may add it.
                  </p>
                  <Button variant="secondary" size="sm" busy={busy === d.id} disabled={busy !== '' && busy !== d.id} onClick={() => forget(d)}>
                    Forget
                  </Button>
                </div>
              ) : null}
            </li>
          );
        })}
      </ul>
      <ErrorNote error={forgetError} compact />
    </Card>
  );
}
