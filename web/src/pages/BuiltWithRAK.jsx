import { useEffect } from 'react';
import { Page } from '../components/Layout.jsx';
import GalleryShelf from './gallery/GalleryCards.jsx';
import useGallery from './gallery/useGallery.js';

/** Every app on the wall that is live now (Free apps and RAK's own showcase apps), featured first, then newest, 24 at a time. */
export default function BuiltWithRAK() {
  const gallery = useGallery();

  useEffect(() => {
    document.title = 'Built with RAK';
  }, []);

  return (
    <Page className="gallery-page">
      <div className="page-head">
        <div>
          <h1>Built with RAK</h1>
          <p className="muted">
            Apps RAK has built, newest first. Each one is live: open it and try it.
          </p>
        </div>
      </div>
      <p className="muted small gallery-sleeps">An app here sleeps while nobody visits, so it can take a few seconds to open.</p>
      <GalleryShelf gallery={gallery} skeletons={8} more />
    </Page>
  );
}
