import { useEffect } from 'react';
import { Page } from '../components/Layout.jsx';
import GalleryShelf from './gallery/GalleryCards.jsx';
import useGallery from './gallery/useGallery.js';

/** Every app RAK has built on its Free plan that is live now, newest first, 24 at a time. */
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
            Apps RAK has built for people on its Free plan, newest first. Each one is live: open it and try it.
          </p>
        </div>
      </div>
      <p className="muted small gallery-sleeps">A Free app sleeps when nobody visits, so it can take a few seconds to open.</p>
      <GalleryShelf gallery={gallery} skeletons={8} more />
    </Page>
  );
}
