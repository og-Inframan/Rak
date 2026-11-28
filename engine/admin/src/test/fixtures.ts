// Sidhpura's SchemaDoc for its owner, a shopkeeper, a customer and someone
// not signed in: the reads agent's golden JSON (engine/core/testdata), which
// the engine's own tests hold it to. The tests and the mock server
// (scripts/mock-server.ts) render from these.

import owner from '../../../core/testdata/schema_owner.json' with { type: 'json' };
import shopkeeper from '../../../core/testdata/schema_shopkeeper.json' with { type: 'json' };
import customer from '../../../core/testdata/schema_customer.json' with { type: 'json' };
import anyone from '../../../core/testdata/schema_anyone.json' with { type: 'json' };
import type { SchemaDoc } from '../schema';

export type Who = 'owner' | 'shopkeeper' | 'customer';

const DOCS: Record<Who | 'anyone', SchemaDoc> = {
  owner: owner as SchemaDoc,
  shopkeeper: shopkeeper as SchemaDoc,
  customer: customer as SchemaDoc,
  anyone: anyone as SchemaDoc,
};

/** Sidhpura's SchemaDoc as who sees it (a copy: a test may change it). */
export function schemaFor(who: Who | null): SchemaDoc {
  return structuredClone(DOCS[who || 'anyone']);
}

/** The people of the goldens, with what RAK Kit's sign-in knows of them. */
export const PEOPLE: Record<Who, { name: string; phone: string; email: string; profile: string }> = {
  owner: { name: owner.me.name, phone: '+919811100000', email: 'owner@example.com', profile: owner.me.profile },
  shopkeeper: { name: shopkeeper.me.name, phone: '+919876543210', email: '', profile: shopkeeper.me.profile },
  customer: { name: customer.me.name, phone: '+919812345678', email: 'ramesh@example.com', profile: customer.me.profile },
};

/** The shopkeeper's shop, as the goldens' scope names it. */
export const KEEPERS_SHOP = shopkeeper.me.scope.shop;
