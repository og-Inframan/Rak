import { useCallback, useEffect, useRef, useState } from 'react';
import { getGallery } from '../../api/rak.js';

/**
 * RAK's gallery, read as the page opens (GET /api/showcase): its first page,
 * `limit` apps (24 unset), and the pages after it as Load more asks.
 *
 * `apps` is null until the first page is in; `error` is the first page's,
 * `moreError` a later page's, which keeps the apps already shown.
 */
export default function useGallery({ limit } = {}) {
  const [apps, setApps] = useState(null);
  const [next, setNext] = useState(null);
  const [error, setError] = useState(null);
  const [more, setMore] = useState({ busy: false, error: null });
  const alive = useRef(true);
  const seq = useRef(0);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const reload = useCallback(async () => {
    const mine = ++seq.current;
    setError(null);
    setApps(null);
    setMore({ busy: false, error: null });
    try {
      const page = await getGallery({ limit });
      if (!alive.current || mine !== seq.current) return;
      setApps(page.apps);
      setNext(page.next);
    } catch (err) {
      if (alive.current && mine === seq.current) setError(err);
    }
  }, [limit]);

  useEffect(() => {
    reload();
  }, [reload]);

  const loadMore = useCallback(async () => {
    if (!next || more.busy) return;
    const mine = seq.current;
    setMore({ busy: true, error: null });
    try {
      const page = await getGallery({ cursor: next, limit });
      if (!alive.current || mine !== seq.current) return;
      setApps((shown) => {
        const seen = new Set((shown ?? []).map((a) => a.slug));
        return [...(shown ?? []), ...page.apps.filter((a) => !seen.has(a.slug))];
      });
      setNext(page.next);
      setMore({ busy: false, error: null });
    } catch (err) {
      if (alive.current && mine === seq.current) setMore({ busy: false, error: err });
    }
  }, [next, more.busy, limit]);

  return { apps, next, error, reload, loadMore, loadingMore: more.busy, moreError: more.error };
}
