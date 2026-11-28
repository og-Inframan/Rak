// The admin's frame: a sidebar on a wide screen, a top bar and a menu sheet
// on a phone. The menu is the schema's: what is worked on first (rows with
// flows), then what is kept, then what is only read, then the person's own.

import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useApp } from './ctx';
import { humanize } from './format';
import { navSections } from './model';
import type { SchemaDoc } from './schema';
import { Link, useLocation } from './router';
import type { CollectionDoc } from './schema';
import { Icon, useToast } from './ui';

function iconFor(c: CollectionDoc): string {
  if (c.flows?.length) return 'bag';
  if (c.singleton) return 'gear';
  if (c.fields.some((f) => f.type === 'photo')) return 'box';
  return 'list';
}

/** A profile reads as "Your profile"; the person's other rows by their collection. */
function ownLabel(_schema: SchemaDoc, c: CollectionDoc): string {
  return !c.can.list && c.can.get ? 'Your profile' : c.label;
}

function NavLink({ to, icon, children, onGo }: { to: string; icon: string; children: ReactNode; onGo?: () => void }) {
  const { path } = useLocation();
  const here = to === '/' ? path === '/' : path === to || path.startsWith(`${to}/`);
  return (
    <Link to={to} aria-current={here ? 'page' : undefined} onClick={onGo}>
      <Icon name={icon} className="nav__icon" />
      <span>{children}</span>
    </Link>
  );
}

function Nav({ onGo }: { onGo?: () => void }) {
  const { schema } = useApp();
  const nav = navSections(schema);
  const group = (title: string, cs: CollectionDoc[]) =>
    cs.length ? (
      <>
        <div className="nav__head">{title}</div>
        {cs.map((c) => (
          <NavLink key={c.name} to={`/c/${c.name}`} icon={iconFor(c)} onGo={onGo}>
            {c.label}
          </NavLink>
        ))}
      </>
    ) : null;
  return (
    <nav className="nav" aria-label="Admin">
      <NavLink to="/" icon="home" onGo={onGo}>
        Home
      </NavLink>
      {schema.reports.map((r) => (
        <NavLink key={r.name} to={`/r/${r.name}`} icon="chart" onGo={onGo}>
          {humanize(r.name)}
        </NavLink>
      ))}
      {group('Work', nav.work)}
      {group('Manage', nav.manage)}
      {schema.exports.length ? <div className="nav__head">Downloads</div> : null}
      {schema.exports.map((x) => (
        <NavLink key={x.name} to={`/x/${x.name}`} icon="download" onGo={onGo}>
          {humanize(x.name)} ({x.format.toUpperCase()})
        </NavLink>
      ))}
      {group('Read only', nav.reference)}
      {nav.own.length ? (
        nav.work.length + nav.manage.length ? (
          // The staff's own customer account: there, but out of the way.
          <details className="nav__more">
            <summary className="nav__head">Your own account</summary>
            {nav.own.map((c) => (
              <NavLink key={c.name} to={`/c/${c.name}`} icon="user" onGo={onGo}>
                {ownLabel(schema, c)}
              </NavLink>
            ))}
          </details>
        ) : (
          <>
            <div className="nav__head">Your account</div>
            {nav.own.map((c) => (
              <NavLink key={c.name} to={`/c/${c.name}`} icon="user" onGo={onGo}>
                {ownLabel(schema, c)}
              </NavLink>
            ))}
          </>
        )
      ) : null}
    </nav>
  );
}

function Who() {
  const { me, signOut } = useApp();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const roles = me.roles.filter((r) => r !== 'anyone').map(humanize);
  const initial = (me.name || me.phone || me.email || '?').trim().charAt(0).toUpperCase();
  return (
    <div className="side__foot">
      <div className="who">
        <span className="who__avatar" aria-hidden="true">
          {initial}
        </span>
        <span className="who__text">
          <span className="who__name">{me.name || me.phone || me.email || 'Signed in'}</span>
          {roles.length ? <span className="who__roles">{roles.join(', ')}</span> : null}
        </span>
      </div>
      <button
        type="button"
        className="btn btn--quiet"
        style={{ justifyContent: 'flex-start' }}
        disabled={busy}
        onClick={async () => {
          setBusy(true);
          try {
            await signOut();
          } catch (e) {
            toast((e as Error).message, true);
            setBusy(false);
          }
        }}
      >
        <Icon name="out" /> {busy ? 'Signing out…' : 'Sign out'}
      </button>
    </div>
  );
}

export function Shell({ children }: { children: ReactNode }) {
  const { name } = useApp();
  const [open, setOpen] = useState(false);
  const { full } = useLocation();
  const menuBtn = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  useEffect(() => setOpen(false), [full]);
  useEffect(() => {
    if (!open) return undefined;
    panel.current?.querySelector<HTMLElement>('a, button')?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
        menuBtn.current?.focus();
      }
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [open]);

  const mark = name.trim().charAt(0).toUpperCase() || 'A';

  return (
    <div className="shell">
      <a className="skip" href="#main">
        Skip to content
      </a>
      <header className="topbar">
        <button
          ref={menuBtn}
          type="button"
          className="btn btn--quiet btn--icon"
          aria-label="Menu"
          aria-expanded={open}
          aria-controls="drawer"
          onClick={() => setOpen(true)}
        >
          <Icon name="menu" />
        </button>
        <Link to="/" className="topbar__name">
          {name}
        </Link>
      </header>

      <aside className="side" aria-label="Menu">
        <Link to="/" className="brandline">
          <span className="mark" aria-hidden="true">
            {mark}
          </span>
          <span>
            {name}
            <span className="muted small" style={{ display: 'block', fontWeight: 600 }}>
              Admin
            </span>
          </span>
        </Link>
        <Nav />
        <Who />
      </aside>

      {open ? (
        <div className="drawer" id="drawer">
          <button type="button" className="drawer__backdrop" aria-label="Close the menu" onClick={() => setOpen(false)} tabIndex={-1} />
          <div className="drawer__panel" ref={panel} role="dialog" aria-modal="true" aria-label="Menu">
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <Link to="/" className="brandline" style={{ flex: 1, padding: '6px 8px' }} onClick={() => setOpen(false)}>
                <span className="mark" aria-hidden="true">
                  {mark}
                </span>
                <span>{name}</span>
              </Link>
              <button type="button" className="btn btn--quiet btn--icon" aria-label="Close the menu" onClick={() => setOpen(false)}>
                <Icon name="x" />
              </button>
            </div>
            <Nav onGo={() => setOpen(false)} />
            <Who />
          </div>
        </div>
      ) : null}

      <main id="main" className="main" tabIndex={-1}>
        {children}
      </main>
    </div>
  );
}
