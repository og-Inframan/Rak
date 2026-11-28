// The admin's first screen: the first report's numbers, the way to every part
// of the app the person keeps, then the report's lists.

import { useApp } from '../ctx';
import { humanize } from '../format';
import { navSections } from '../model';
import { Link } from '../router';
import type { CollectionDoc, ReportDoc } from '../schema';
import { Empty, Icon } from '../ui';
import { ReportLists, ReportValues, useReport } from './Report';

function tileFor(c: CollectionDoc): { icon: string; note: string } {
  if (c.flows?.length) return { icon: 'bag', note: c.filters?.length ? `${humanize(c.filters[0])} first` : 'Work through them' };
  if (c.singleton) return { icon: 'gear', note: 'One set of details' };
  if (c.can.create && c.can.update) return { icon: 'list', note: 'Add and change' };
  if (c.can.create) return { icon: 'list', note: c.can.delete ? 'Add and remove' : 'Add' };
  if (c.can.update) return { icon: 'edit', note: 'Change' };
  return { icon: 'book', note: 'Read' };
}

export function Home() {
  const { schema, me, name } = useApp();
  const first = schema.reports[0];
  const hello = me.name ? `Hello, ${me.name.split(' ')[0]}` : name;
  return (
    <section aria-labelledby="home-title">
      <div className="head">
        <h1 id="home-title">{hello}</h1>
      </div>
      {first ? <WithReport report={first} /> : <Links />}
    </section>
  );
}

function WithReport({ report }: { report: ReportDoc }) {
  const state = useReport(report);
  return (
    <>
      <div className="section__head">
        <h2>{humanize(report.name)}</h2>
        <Link to={`/r/${report.name}`} className="btn btn--quiet">
          Open
        </Link>
      </div>
      <ReportValues report={report} state={state} />
      <Links />
      <ReportLists report={report} state={state} />
    </>
  );
}

function Links() {
  const { schema, name } = useApp();
  const nav = navSections(schema);
  const tiles = [...nav.work, ...nav.manage];
  if (!tiles.length && !schema.exports.length) {
    return schema.reports.length ? null : (
      <Empty title="Nothing to keep here yet." icon="inbox">
        The parts of {name} you may change show here.
      </Empty>
    );
  }
  return (
    <div className="block">
      <h2>What you keep</h2>
      <div className="links">
        {tiles.map((c) => {
          const t = tileFor(c);
          return (
            <Link key={c.name} to={`/c/${c.name}`} className="card linktile">
              <Icon name={t.icon} />
              <strong>{c.label}</strong>
              <span>{t.note}</span>
            </Link>
          );
        })}
        {schema.exports.map((x) => (
          <Link key={x.name} to={`/x/${x.name}`} className="card linktile">
            <Icon name="download" />
            <strong>{humanize(x.name)}</strong>
            <span>Download a {x.format.toUpperCase()}</span>
          </Link>
        ))}
      </div>
    </div>
  );
}
