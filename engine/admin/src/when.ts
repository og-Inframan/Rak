// A transition's `when` read against a row, where the schema gives it: the
// small part of CEL the conditions of an admin's buttons are written in
// (fields, literals, ==, !=, <, >, in, !, &&, ||, parentheses). Anything else
// answers undefined, and the button is shown: the server decides each step.

type Tok = { k: 'id' | 'str' | 'num' | 'op' | 'end'; v: string };

function lex(src: string): Tok[] | null {
  const out: Tok[] = [];
  let i = 0;
  while (i < src.length) {
    const c = src[i];
    if (/\s/.test(c)) {
      i++;
      continue;
    }
    const two = src.slice(i, i + 2);
    if (['==', '!=', '<=', '>=', '&&', '||'].includes(two)) {
      out.push({ k: 'op', v: two });
      i += 2;
      continue;
    }
    if ('()[],!<>.'.includes(c)) {
      out.push({ k: 'op', v: c });
      i++;
      continue;
    }
    if (c === "'" || c === '"') {
      let j = i + 1;
      let s = '';
      while (j < src.length && src[j] !== c) {
        if (src[j] === '\\') j++;
        s += src[j];
        j++;
      }
      if (j >= src.length) return null;
      out.push({ k: 'str', v: s });
      i = j + 1;
      continue;
    }
    const num = /^-?\d+(\.\d+)?/.exec(src.slice(i));
    if (num) {
      out.push({ k: 'num', v: num[0] });
      i += num[0].length;
      continue;
    }
    const id = /^[A-Za-z_][A-Za-z0-9_]*/.exec(src.slice(i));
    if (id) {
      out.push({ k: 'id', v: id[0] });
      i += id[0].length;
      continue;
    }
    return null;
  }
  out.push({ k: 'end', v: '' });
  return out;
}

const UNKNOWN = Symbol('unknown');
type V = unknown | typeof UNKNOWN;

class Bail extends Error {}

/** Whether cond holds for row: true, false, or undefined where it cannot tell. */
export function evalWhen(cond: string | undefined, row: Record<string, unknown>): boolean | undefined {
  if (!cond || !cond.trim()) return true;
  const toks = lex(cond);
  if (!toks) return undefined;
  let p = 0;
  const peek = () => toks[p];
  const eat = (v?: string) => {
    const t = toks[p];
    if (v !== undefined && t.v !== v) throw new Bail();
    p++;
    return t;
  };

  const known = (v: V) => v !== UNKNOWN;
  const truth = (v: V): boolean | typeof UNKNOWN => (v === UNKNOWN ? UNKNOWN : Boolean(v));

  function primary(): V {
    const t = peek();
    if (t.k === 'op' && t.v === '(') {
      eat('(');
      const v = or();
      eat(')');
      return v;
    }
    if (t.k === 'op' && t.v === '!') {
      eat('!');
      const v = truth(primary());
      return v === UNKNOWN ? UNKNOWN : !v;
    }
    if (t.k === 'op' && t.v === '[') {
      eat('[');
      const xs: V[] = [];
      while (!(peek().k === 'op' && peek().v === ']')) {
        xs.push(or());
        if (peek().v === ',') eat(',');
        else break;
      }
      eat(']');
      return xs.some((x) => !known(x)) ? UNKNOWN : xs;
    }
    if (t.k === 'str') {
      eat();
      return t.v;
    }
    if (t.k === 'num') {
      eat();
      return Number(t.v);
    }
    if (t.k === 'id') {
      eat();
      if (t.v === 'true') return true;
      if (t.v === 'false') return false;
      if (t.v === 'null') return null;
      if (peek().v === '(') throw new Bail(); // a function: not read here
      if (peek().v === '.') throw new Bail(); // a path (me.scope, shop.name): not read here
      if (!(t.v in row)) return UNKNOWN;
      let v = row[t.v];
      if (v && typeof v === 'object' && !Array.isArray(v)) v = (v as Record<string, unknown>).id ?? UNKNOWN;
      return v === undefined ? null : v;
    }
    throw new Bail();
  }

  function cmp(): V {
    const a = primary();
    const t = peek();
    if (t.k === 'op' && ['==', '!=', '<', '>', '<=', '>='].includes(t.v)) {
      eat();
      const b = primary();
      if (!known(a) || !known(b)) return UNKNOWN;
      switch (t.v) {
        case '==':
          return eq(a, b);
        case '!=':
          return !eq(a, b);
        case '<':
          return (a as number) < (b as number);
        case '>':
          return (a as number) > (b as number);
        case '<=':
          return (a as number) <= (b as number);
        default:
          return (a as number) >= (b as number);
      }
    }
    if (t.k === 'id' && t.v === 'in') {
      eat();
      const b = primary();
      if (!known(a) || !known(b) || !Array.isArray(b)) return UNKNOWN;
      return b.some((x) => eq(a, x));
    }
    return a;
  }

  function and(): V {
    let a = cmp();
    while (peek().v === '&&') {
      eat();
      const b = cmp();
      const ta = truth(a);
      const tb = truth(b);
      if (ta === false || tb === false) a = false;
      else if (ta === UNKNOWN || tb === UNKNOWN) a = UNKNOWN;
      else a = true;
    }
    return a;
  }

  function or(): V {
    let a = and();
    while (peek().v === '||') {
      eat();
      const b = and();
      const ta = truth(a);
      const tb = truth(b);
      if (ta === true || tb === true) a = true;
      else if (ta === UNKNOWN || tb === UNKNOWN) a = UNKNOWN;
      else a = false;
    }
    return a;
  }

  try {
    const v = or();
    if (peek().k !== 'end') return undefined;
    const t = truth(v);
    return t === UNKNOWN ? undefined : t;
  } catch {
    return undefined;
  }
}

function eq(a: unknown, b: unknown): boolean {
  if (a === null || b === null) return a === b || (a === null && b === '') || (b === null && a === '');
  if (typeof a === 'number' || typeof b === 'number') return Number(a) === Number(b);
  return String(a) === String(b);
}
