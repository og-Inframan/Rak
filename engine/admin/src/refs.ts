// What a ref points at, in words: a row's shop as "Tanya Agency", not 1. The
// rows of a ref's collection are read once (a page of them) and kept a
// minute, shared by every list and form that asks.

import { useEffect, useState } from 'react';
import { api } from './api';
import { refValueOf, collection } from './model';
import { titleOf } from './format';
import type { CollectionDoc, FieldDoc, Row, SchemaDoc } from './schema';

const TTL = 60_000;
const store = new Map<string, { at: number; rows: Promise<Row[]> }>();
const listeners = new Set<() => void>();

/** The first page of coll's rows (up to 200), shared and kept a minute. */
export function rowsOf(coll: string): Promise<Row[]> {
  const hit = store.get(coll);
  if (hit && Date.now() - hit.at < TTL) return hit.rows;
  const rows = api
    .list(coll, { limit: 200 })
    .then((p) => p.items || [])
    .catch((e) => {
      store.delete(coll);
      throw e;
    });
  store.set(coll, { at: Date.now(), rows });
  return rows;
}

/** Forgets coll's rows (after a change to them). */
export function forget(coll?: string) {
  if (coll) store.delete(coll);
  else store.clear();
  listeners.forEach((l) => l());
}

export type Labels = Record<string, Map<string, string>>;

/** For each ref field of coll, its target's rows by what the ref holds → their names. */
export function useRefLabels(schema: SchemaDoc, coll: CollectionDoc | undefined, fields?: FieldDoc[]): Labels {
  const [labels, setLabels] = useState<Labels>({});
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const l = () => setTick((t) => t + 1);
    listeners.add(l);
    return () => {
      listeners.delete(l);
    };
  }, []);
  const refs = (fields || coll?.fields || []).filter((f) => f.type === 'ref' && f.to);
  const key = refs.map((f) => `${f.name}:${f.to}`).join(',');
  useEffect(() => {
    let alive = true;
    const out: Labels = {};
    Promise.all(
      refs.map(async (f) => {
        const target = collection(schema, f.to!);
        if (!target || !target.can.list) return;
        try {
          const rows = await rowsOf(target.name);
          out[f.name] = labelMap(target, rows);
        } catch {
          // The ref shows what it holds.
        }
      }),
    ).then(() => {
      if (alive) setLabels(out);
    });
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, schema, tick]);
  return labels;
}

export function labelMap(target: CollectionDoc, rows: Row[]): Map<string, string> {
  const m = new Map<string, string>();
  for (const r of rows) {
    const name = titleOf(target, r);
    m.set(refValueOf(r, target), name);
    if (r.id !== undefined) m.set(String(r.id), name);
  }
  return m;
}
