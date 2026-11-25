import { useCallback, useEffect, useState } from 'react';
import { getPlans } from '../../api/rak.js';

/** GET /api/plans, read as the page opens: {data, error, reload}. */
export default function usePlans() {
  const [data, setData] = useState(null);
  const [error, setError] = useState(null);

  const reload = useCallback(async () => {
    setError(null);
    try {
      setData(await getPlans());
    } catch (err) {
      setError(err);
    }
  }, []);

  useEffect(() => {
    reload();
  }, [reload]);

  return { data, error, reload };
}

/** The products of a plan, for its card: its month, its year, and Done for you. */
export function productsOf(products = []) {
  const find = (fn) => products.find(fn) ?? null;
  return {
    goLiveMonth: find((p) => p.plan === 'go_live' && !p.one_time && p.months === 1),
    goLiveYear: find((p) => p.plan === 'go_live' && !p.one_time && p.months === 12),
    proMonth: find((p) => p.plan === 'pro' && !p.one_time && p.months === 1),
    doneForYou: find((p) => p.one_time),
  };
}
