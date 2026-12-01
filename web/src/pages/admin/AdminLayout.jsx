import { useMemo, useState } from 'react';
import { Link, NavLink, Outlet } from 'react-router-dom';
import { useAccount } from '../../account/AccountContext.jsx';
import { Page } from '../../components/Layout.jsx';
import { Skeleton } from '../../components/ui.jsx';
import { AdminGate } from './AdminBits.jsx';
import '../../styles/admin.css';

/** The console's pages, in the order its nav lists them. */
export const ADMIN_NAV = [
  { to: '/admin', label: 'Overview', end: true },
  { to: '/admin/accounts', label: 'Accounts' },
  { to: '/admin/projects', label: 'Projects' },
  { to: '/admin/builds', label: 'Builds' },
  { to: '/admin/payments', label: 'Payments' },
  { to: '/admin/gallery', label: 'Gallery' },
  { to: '/admin/migrations', label: 'Moves' },
  { to: '/admin/audit', label: 'Audit' },
];

function NothingHere() {
  return (
    <Page>
      <div className="empty card">
        <h1>Nothing here</h1>
        <p className="muted">This page doesn’t exist.</p>
        <Link to="/" className="btn btn-secondary btn-md">
          <span>Go home</span>
        </Link>
      </div>
    </Page>
  );
}

/**
 * RAK's admin console, for the person who runs RAK: its nav (a row that
 * scrolls on a phone, a column from 960px) and the page open. To anyone but
 * an admin it is not there.
 */
export default function AdminLayout() {
  const { account, status } = useAccount();
  const [refused, setRefused] = useState(false);
  const gate = useMemo(() => ({ refuse: () => setRefused(true) }), []);

  if (refused || (account && !account.admin)) return <NothingHere />;
  if (!account && (status === 'idle' || status === 'loading')) {
    return (
      <Page wide className="admin-page">
        <div className="stack" aria-busy="true" aria-label="Loading">
          <Skeleton width={220} height={28} />
          <Skeleton width="60%" height={14} />
        </div>
      </Page>
    );
  }
  return (
    <AdminGate.Provider value={gate}>
      <Page wide className="admin-page">
        <div className="admin-shell">
          <nav className="admin-nav" aria-label="Admin">
            <p className="admin-nav-title">RAK admin</p>
            <ul className="admin-nav-list">
              {ADMIN_NAV.map((item) => (
                <li key={item.to}>
                  <NavLink to={item.to} end={item.end} className="admin-nav-link">
                    {item.label}
                  </NavLink>
                </li>
              ))}
            </ul>
          </nav>
          <div className="admin-main">
            <Outlet />
          </div>
        </div>
      </Page>
    </AdminGate.Provider>
  );
}
