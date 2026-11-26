import { Link } from 'react-router-dom';
import Icon from '../../components/Icon.jsx';
import GalleryShelf from '../gallery/GalleryCards.jsx';
import { GALLERY_PATH } from '../gallery/GalleryNotice.jsx';
import useGallery from '../gallery/useGallery.js';

/** The newest six apps RAK has built, live now, and the way to all of them. */
export default function GalleryBand() {
  const gallery = useGallery({ limit: 6 });
  return (
    <section className="band band-gallery" id="built-with-rak" aria-labelledby="gallery-title">
      <div className="band-head">
        <h2 id="gallery-title" className="band-title">
          Built with RAK
        </h2>
        <p className="band-lede">Real apps, live now, made by people on RAK’s Free plan. These are the newest.</p>
      </div>
      <GalleryShelf gallery={gallery} label="The newest apps built with RAK" />
      {gallery.apps?.length ? (
        <p className="band-more">
          <Link to={GALLERY_PATH}>
            See everything RAK has built
            <Icon name="arrowRight" size={16} />
          </Link>
        </p>
      ) : null}
    </section>
  );
}
