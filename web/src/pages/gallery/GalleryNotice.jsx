import { Link } from 'react-router-dom';
import '../../styles/gallery.css';

/** Where RAK's gallery of what it has built is. */
export const GALLERY_PATH = '/built-with-rak';

/**
 * What a plan whose apps are shown in RAK's gallery says of it, wherever a
 * person chooses the plan or builds on it (`plan.gallery`, the api's): nothing
 * for a plan without it. `own` says it of the customer's own app, for their
 * account. The sentence alone: the caller gives it its paragraph.
 */
export default function GalleryNotice({ plan, own = false }) {
  if (!plan?.gallery) return null;
  const gallery = <Link to={GALLERY_PATH}>RAK’s gallery</Link>;
  if (own) {
    return (
      <>
        Your live app appears in {gallery} of what it has built. Go Live or Go Pro to keep it out.
      </>
    );
  }
  return (
    <>
      {plan.name || 'Free'} apps appear in {gallery} of what it has built. Go Live or Go Pro to keep yours out.
    </>
  );
}
