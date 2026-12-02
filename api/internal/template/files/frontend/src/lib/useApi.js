import { useLoad } from '../components/States.jsx';
import { api } from './api.js';

// useApi loads path from the API as the component shows, and again on
// reload(): useLoad's { status, data, error, loading, reload, reloading }
// (components/States.jsx), which Loaded shows. A path of null loads nothing.
//
//   const orders = useApi('/orders');
//   <Loaded state={orders} skeleton="list">{(list) => …}</Loaded>
export function useApi(path, options) {
  const admin = options?.admin ?? false;
  // Loaded again when the path or admin changes.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return useLoad(path == null ? null : (signal) => api(path, { admin, signal }), [path, admin]);
}
