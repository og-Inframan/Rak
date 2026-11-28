import { useEffect, useState } from 'react';
import { getPlans } from '../../api/rak.js';
import { PLANS } from './AccountDialogs.jsx';
import { AdminHead } from './AdminBits.jsx';
import AdminGallery from './AdminGallery.jsx';

/** The gallery's admin, as it was: every live app, hidden from the gallery or shown again. */
export default function AdminGalleryPage() {
  const [plans, setPlans] = useState(PLANS);
  useEffect(() => {
    document.title = 'Gallery · RAK admin';
    getPlans()
      .then((d) => {
        if (d?.plans?.length) setPlans(d.plans);
      })
      .catch(() => {});
  }, []);
  return (
    <>
      <AdminHead title="Gallery" lede="What “Built with RAK” shows. Hiding or showing an app is kept in the audit log." />
      <AdminGallery plans={plans} />
    </>
  );
}
