// The admin: who is asking (/api/me) and the app as they may use it
// (/api/_schema), then the screen the path names. It knows no app.

import { useCallback, useEffect, useState } from 'react';
import { api, getPIN, onSignedOut, setPIN } from './api';
import { applyBrand } from './brand';
import { Ctx, useApp, type AppCtx } from './ctx';
import { setLocale } from './format';
import { collection, idOf, isStaff, rowEditable } from './model';
import { forget } from './refs';
import { match, useLocation } from './router';
import type { CollectionDoc, MeDoc, Row, SchemaDoc } from './schema';
import { Shell } from './Shell';
import { Empty, ErrorBox, Icon, PageSkeleton, Toasts } from './ui';
import { Home } from './pages/Home';
import { ListPage } from './pages/List';
import { RowPage, RowView } from './pages/RowPage';
import { FormPage, RowForm } from './pages/FormPage';
import { ReportPage } from './pages/Report';
import { ExportPage } from './pages/Export';
import { SignIn } from './pages/SignIn';

type Boot =
  | { phase: 'loading' }
  | { phase: 'error'; error: unknown }
  | { phase: 'out'; name: string; auth?: SchemaDoc['auth'] }
  | { phase: 'in'; schema: SchemaDoc; me: MeDoc; name: string };

/** The person, from /api/me where it answers, else the schema's me. */
function personOf(schema: SchemaDoc, me: MeDoc | null): MeDoc {
  const m = me && typeof me === 'object' ? me : ({} as MeDoc);
  return {
    ...schema.me,
    ...m,
    signed_in: m.signed_in ?? schema.me.signed_in,
    roles: m.roles || schema.me.roles || [],
    scope: m.scope || schema.me.scope || {},
    name: m.name || m.user?.name || schema.me.name || '',
    phone: m.phone || m.user?.phone || '',
    email: m.email || m.user?.email || '',
  };
}

/** In: signed in, or the admin PIN opened the admin as its staff. */
function isIn(me: MeDoc): boolean {
  return me.signed_in || Boolean((me.pin || getPIN()) && me.roles.some((r) => r !== 'anyone'));
}

export default function App() {
  const [boot, setBoot] = useState<Boot>({ phase: 'loading' });

  const load = useCallback(async () => {
    try {
      const [schema, me] = await Promise.all([api.schema(), api.me().catch(() => null)]);
      setLocale(schema.timezone, schema.currency);
      const name = applyBrand(schema.brand, schema.app);
      document.title = `${name} · Admin`;
      const person = personOf(schema, me);
      forget();
      if (!isIn(person)) setBoot({ phase: 'out', name, auth: schema.auth });
      else setBoot({ phase: 'in', schema, me: person, name });
    } catch (e) {
      setBoot({ phase: 'error', error: e });
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);
  useEffect(() => onSignedOut(() => load()), [load]);

  if (boot.phase === 'loading') {
    return (
      <div className="gate">
        <div className="card gate__card">
          <PageSkeleton label="Opening the admin…" />
        </div>
      </div>
    );
  }
  if (boot.phase === 'error') {
    return (
      <div className="gate">
        <div className="card gate__card">
          <ErrorBox error={boot.error} onRetry={load} title="The admin didn't open." />
        </div>
      </div>
    );
  }
  if (boot.phase === 'out') {
    return (
      <Toasts>
        <SignIn name={boot.name} onSignedIn={load} auth={boot.auth} />
      </Toasts>
    );
  }

  const ctx: AppCtx = {
    schema: boot.schema,
    me: boot.me,
    name: boot.name,
    reload: load,
    signOut: async () => {
      const pinned = Boolean(getPIN());
      setPIN('');
      if (boot.me.signed_in || !pinned) await api.signOut();
      await load();
    },
  };

  return (
    <Ctx.Provider value={ctx}>
      <Toasts>
        {isStaff(boot.schema) ? (
          <Shell>
            <Routes />
          </Shell>
        ) : (
          <NotStaff />
        )}
      </Toasts>
    </Ctx.Provider>
  );
}

function NotStaff() {
  const { name, signOut, me } = useApp();
  return (
    <div className="gate">
      <section className="card gate__card">
        <Empty title={`This page is for the people who run ${name}.`} icon="user">
          You are signed in as {me.name || me.phone || me.email || 'someone'}, who has nothing to keep here.
        </Empty>
        <a className="btn btn--primary btn--big" href="/">
          Go to {name}
        </a>
        <button type="button" className="btn btn--big" onClick={() => signOut().catch(() => {})}>
          <Icon name="out" /> Sign out and use another account
        </button>
      </section>
    </div>
  );
}

function Routes() {
  const { schema } = useApp();
  const { path } = useLocation();
  let m: Record<string, string> | null;

  if (path === '/') return <Home />;
  if ((m = match('/r/:name', path))) {
    const r = schema.reports.find((x) => x.name === m!.name);
    return r ? <ReportPage report={r} /> : <Missing what="report" />;
  }
  if ((m = match('/x/:name', path))) {
    const x = schema.exports.find((e) => e.name === m!.name);
    return x ? <ExportPage exp={x} /> : <Missing what="download" />;
  }
  const collOf = (name: string) => collection(schema, name);
  if ((m = match('/c/:coll', path))) {
    const c = collOf(m.coll);
    if (!c) return <Missing what="list" />;
    if (c.singleton) return <SingletonPage coll={c} />;
    if (!c.can.list && c.can.get) return <ProfilePage coll={c} />;
    return <ListPage key={c.name} coll={c} />;
  }
  if ((m = match('/c/:coll/new', path))) {
    const c = collOf(m.coll);
    return c && c.can.create ? <FormPage key={`${c.name}-new`} coll={c} /> : <Missing what="form" />;
  }
  if ((m = match('/c/:coll/:id/edit', path))) {
    const c = collOf(m.coll);
    return c && c.can.update ? <FormPage key={`${c.name}-${m.id}-edit`} coll={c} id={m.id} /> : <Missing what="form" />;
  }
  if ((m = match('/c/:coll/:id', path))) {
    const c = collOf(m.coll);
    return c && (c.can.get || c.can.list) ? <RowPage key={`${c.name}-${m.id}`} coll={c} id={m.id} /> : <Missing what="row" />;
  }
  return <Missing what="page" />;
}

function Missing({ what }: { what: string }) {
  return (
    <Empty title={`There is no such ${what} here.`} icon="search">
      It may have gone, or it is not yours to see.
    </Empty>
  );
}

/** A collection of one row (the business's details): that row, and its form. */
function SingletonPage({ coll }: { coll: CollectionDoc }) {
  const [row, setRow] = useState<Row | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [editing, setEditing] = useState(false);
  const loadRow = useCallback(async () => {
    try {
      setError(null);
      const page = await api.list(coll.name, { limit: 1 });
      const first = (page as { items?: Row[] }).items?.[0] ?? (page as unknown as Row);
      setRow(first && typeof first === 'object' ? first : {});
    } catch (e) {
      setError(e);
    }
  }, [coll.name]);
  useEffect(() => {
    loadRow();
  }, [loadRow]);

  if (error) return <ErrorBox error={error} onRetry={loadRow} title={`${coll.label} didn't load.`} />;
  if (!row) return <PageSkeleton />;
  if (editing && idOf(row)) {
    return (
      <RowForm
        coll={coll}
        row={row}
        onSaved={(r) => {
          setRow({ ...row, ...r });
          setEditing(false);
        }}
      />
    );
  }
  return (
    <>
      <div className="head">
        <h1>{coll.label}</h1>
        {rowEditable(coll, row) && idOf(row) ? (
          <div className="head__actions">
            <button type="button" className="btn btn--primary" onClick={() => setEditing(true)}>
              <Icon name="edit" /> Edit
            </button>
          </div>
        ) : null}
      </div>
      <RowView coll={coll} row={row} onRow={setRow} reload={loadRow} head={false} edit={false} />
    </>
  );
}

/** A profile: the person's own row, by their profile's id. */
function ProfilePage({ coll }: { coll: CollectionDoc }) {
  const { me } = useApp();
  if (!me.profile) return <Missing what="profile" />;
  return <RowPage coll={coll} id={me.profile} back={false} />;
}

