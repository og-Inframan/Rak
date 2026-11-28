import { Navigate, Route, Routes } from 'react-router-dom';
import AdminAccount from './admin/AdminAccount.jsx';
import AdminAccounts from './admin/AdminAccounts.jsx';
import AdminAudit from './admin/AdminAudit.jsx';
import AdminBuilds from './admin/AdminBuilds.jsx';
import AdminGalleryPage from './admin/AdminGalleryPage.jsx';
import AdminLayout from './admin/AdminLayout.jsx';
import AdminMoves from './admin/AdminMoves.jsx';
import AdminOverview from './admin/AdminOverview.jsx';
import AdminPayments from './admin/AdminPayments.jsx';
import AdminProject from './admin/AdminProject.jsx';
import AdminProjects from './admin/AdminProjects.jsx';

/**
 * RAK's admin console, under /admin: the business at a glance, every
 * account, project, build and payment, the gallery, the moves of Go apps onto
 * rak-engine, and the audit log of what admins did. To anyone but an admin it is not there (AdminLayout).
 */
export default function Admin() {
  return (
    <Routes>
      <Route element={<AdminLayout />}>
        <Route index element={<AdminOverview />} />
        <Route path="accounts" element={<AdminAccounts />} />
        <Route path="accounts/:userId" element={<AdminAccount />} />
        <Route path="projects" element={<AdminProjects />} />
        <Route path="projects/:projectId" element={<AdminProject />} />
        <Route path="builds" element={<AdminBuilds />} />
        <Route path="payments" element={<AdminPayments />} />
        <Route path="gallery" element={<AdminGalleryPage />} />
        <Route path="migrations" element={<AdminMoves />} />
        <Route path="audit" element={<AdminAudit />} />
        <Route path="*" element={<Navigate to="/admin" replace />} />
      </Route>
    </Routes>
  );
}
