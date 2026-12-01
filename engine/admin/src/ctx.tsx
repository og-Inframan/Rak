import { createContext, useContext } from 'react';
import type { MeDoc, SchemaDoc } from './schema';

export interface AppCtx {
  schema: SchemaDoc;
  me: MeDoc;
  /** The app's name, as the brand gives it or its own made into words. */
  name: string;
  reload: () => Promise<void>;
  signOut: () => Promise<void>;
}

export const Ctx = createContext<AppCtx | null>(null);

export function useApp(): AppCtx {
  const c = useContext(Ctx);
  if (!c) throw new Error('useApp is for what App shows');
  return c;
}
