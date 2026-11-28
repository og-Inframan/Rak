import { useEffect, useRef, useState } from 'react';
import { Link, NavLink, useLocation } from 'react-router-dom';
import { useAccount } from '../account/AccountContext.jsx';
import { useAuth } from '../auth/AuthContext.jsx';
import { creditsLabel } from '../lib/plans.js';
import ThemeToggle from './ThemeToggle.jsx';
import Icon from './Icon.jsx';

export function Logo() {
  return (
    <span className="logo">
      <span className="logo-mark" aria-hidden="true">
        R
      </span>
      <span className="logo-word">RAK</span>
    </span>
  );
}

function initials(user) {
  const source = user?.name || user?.email || '?';
  const parts = source.split(/[\s@.]+/).filter(Boolean);
  return ((parts[0]?.[0] ?? '?') + (parts[1]?.[0] ?? '')).toUpperCase();
}

/**
 * What the customer has left to spend, always in view: it opens their
 * account, and changes as the chat's turns are charged.
 */
export function CreditsChip() {
  const { account } = useAccount();
  const words = account?.period?.balance_words;
  if (!words) return null;
  const out = Number(account.period.balance) <= 0;
  return (
    <Link
      to="/account"
      className={`credits-chip${out ? ' is-out' : ''}`}
      aria-label={`${creditsLabel(words)} left. Your account`}
    >
      <span className="credits-chip-bulb" aria-hidden="true" />
      <span className="credits-chip-words">{creditsLabel(words)}</span>
    </Link>
  );
}

function AccountMenu({ user, onSignOut }) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const box = useRef(null);
  const { account } = useAccount();
  const location = useLocation();

  // A page opened from the menu closes it.
  useEffect(() => setOpen(false), [location.pathname]);

  useEffect(() => {
    if (!open) return undefined;
    const close = (e) => {
      if (!box.current?.contains(e.target)) setOpen(false);
    };
    const esc = (e) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', close);
    document.addEventListener('keydown', esc);
    return () => {
      document.removeEventListener('mousedown', close);
      document.removeEventListener('keydown', esc);
    };
  }, [open]);

  return (
    <div className="account" ref={box}>
      <button
        type="button"
        className="avatar-btn"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={`Account: ${user.name || user.email || 'signed in'}`}
        onClick={() => setOpen((o) => !o)}
      >
        <span className="avatar" aria-hidden="true">
          {initials(user)}
        </span>
      </button>
      {open ? (
        <div className="menu" role="menu">
          <div className="menu-who">
            <strong>{user.name || 'Signed in'}</strong>
            {/* An account made on WhatsApp has no email. */}
            <span>{user.email || 'On WhatsApp'}</span>
          </div>
          <Link to="/projects" role="menuitem" className="menu-item menu-item-phone">
            Projects
          </Link>
          <Link to="/account" role="menuitem" className="menu-item">
            Your plan and credits
          </Link>
          <Link to="/pricing" role="menuitem" className="menu-item menu-item-phone">
            Pricing
          </Link>
          {account?.admin ? (
            <Link to="/admin" role="menuitem" className="menu-item">
              Accounts
            </Link>
          ) : null}
          <button
            type="button"
            role="menuitem"
            className="menu-item"
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              await onSignOut();
            }}
          >
            Sign out
          </button>
        </div>
      ) : null}
    </div>
  );
}

export function Header() {
  const auth = useAuth();
  return (
    <header className="site-header">
      <div className="site-header-inner">
        <Link to={auth.status === 'signed_in' ? '/projects' : '/'} className="logo-link" aria-label="RAK home">
          <Logo />
        </Link>
        <nav className={`site-nav${auth.status === 'signed_in' ? ' is-signed-in' : ''}`} aria-label="Main">
          {auth.status === 'signed_in' ? (
            <NavLink to="/projects" end className="nav-link">
              Projects
            </NavLink>
          ) : null}
          <NavLink to="/pricing" className="nav-link">
            Pricing
          </NavLink>
        </nav>
        <div className="site-header-end">
          {auth.status === 'signed_in' ? <CreditsChip /> : null}
          <ThemeToggle />
          {auth.status === 'signed_in' && auth.user ? (
            <AccountMenu user={auth.user} onSignOut={auth.signOut} />
          ) : auth.status === 'signed_out' ? (
            <Link to="/signin" className="btn btn-secondary btn-sm">
              <span>Sign in</span>
            </Link>
          ) : null}
        </div>
      </div>
    </header>
  );
}

export function Page({ children, wide = false, className = '' }) {
  return <main className={`page${wide ? ' page-wide' : ''} ${className}`}>{children}</main>;
}

export function BackLink({ to, children }) {
  return (
    <Link to={to} className="back-link">
      <Icon name="arrowLeft" size={16} />
      <span>{children}</span>
    </Link>
  );
}
