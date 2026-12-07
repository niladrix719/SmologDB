import type { Field } from "../api/query/route";

// The search syntax is storage.ParseFilters on the router; this is the little the UI needs to know.

export function tokens(s: string): Set<string> {
  return new Set(s.split(/[^\p{L}\p{N}]+/u).filter(Boolean));
}

// Words to highlight in each message: the plain terms on the default column. A term with "-" or
// "field:" in front says nothing about which words the message contains.
export function highlightWords(q: string): Set<string> {
  const words = new Set<string>();
  for (const term of q.match(/-?(?:[^\s":]+:=?)?(?:"[^"]*"|\S+)/g) ?? []) {
    if (term.startsWith("-") || /^[^\s":]+:/.test(term)) continue;
    tokens(term.replace(/\*$/, "")).forEach((w) => words.add(w));
  }
  return words;
}

// The term for "this field is exactly this value". The syntax can't escape a quote, so a value
// containing one is searched as a phrase of its words instead.
export function fieldTerm(name: string, value: string): string {
  return value.includes('"') ? `${name}:"${[...tokens(value)].join(" ")}"` : `${name}:="${value}"`;
}

const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

// Puts a term, or its negation, into the query, replacing either form if it's already there, so
// clicking "exclude" after "filter" flips the term instead of adding a contradiction.
export function withTerm(q: string, term: string, exclude: boolean): string {
  const rest = q.replace(new RegExp(`(^|\\s)-?${escapeRegExp(term)}(?=\\s|$)`, "g"), " ").replace(/\s+/g, " ").trim();
  return `${rest} ${exclude ? "-" : ""}${term}`.trim();
}

// What follows the first | outside quotes ("ERROR | count() by service" -> " count() by service"),
// as storage.splitPipe finds it. null for a plain search.
export function analysis(q: string): string | null {
  let quoted = false;
  for (let i = 0; i < q.length; i++) {
    if (q[i] === '"') quoted = !quoted;
    else if (q[i] === "|" && !quoted) return q.slice(i + 1);
  }
  return null;
}

// Words split as in storage.lex.
const lex = (a: string) => a.match(/"[^"]*"|[(),|]|[^ \t(),|"]+/g) ?? [];
const unquote = (t: string) => (t.startsWith('"') ? t.slice(1, -1) : t);
// A name as the query must spell it: quoted if it holds a space or punctuation.
const quoteName = (s: string) => (s === "" || /^[^ \t(),|"]+$/.test(s) ? s : `"${s}"`);

// The names after "by" in an analysis: "count() by service, level every 1m" -> ["service", "level"].
// A "by" inside parentheses or after "as" is a name, not the clause.
export function byFields(a: string): string[] {
  const toks = lex(a);
  let depth = 0;
  for (let i = 0; i < toks.length; i++) {
    if (toks[i] === "(") depth++;
    else if (toks[i] === ")") depth--;
    else if (depth === 0 && toks[i].toLowerCase() === "by" && toks[i - 1]?.toLowerCase() !== "as") {
      const names: string[] = [];
      for (let j = i + 1; j < toks.length; j += 2) {
        names.push(unquote(toks[j]));
        if (toks[j + 1] !== ",") break;
      }
      return names;
    }
  }
  return [];
}

// The builder's form. Strings are kept as typed (by is "service, level"), so a half-typed field
// survives the round trip through the query text.
export const FUNCS = ["count", "avg", "sum", "min", "max"] as const;
export type Measure = { fn: string; field: string; as: string };
export type Built = { search: string; measures: Measure[]; by: string; every: string; sort: string; desc: boolean; top: string };

// The column a measure answers in: its "as" name, else what storage.parseAgg calls it.
export const measureName = (m: Measure) => m.as || (m.fn === "count" ? "count" : `${m.fn}_${m.field}`);

export function buildQuery(b: Built): string {
  if (b.measures.length === 0) return b.search;
  const aggs = b.measures.map((m) => `${m.fn}(${m.fn === "count" ? "" : quoteName(m.field)})${m.as ? ` as ${quoteName(m.as)}` : ""}`);
  return [
    b.search.trim(),
    "|",
    aggs.join(", "),
    b.by.trim() && `by ${b.by.trim()}`,
    b.every && `every ${b.every}`,
    b.sort && `sort ${quoteName(b.sort)}${b.desc ? " desc" : ""}`,
    b.top.trim() && `top ${b.top.trim()}`,
  ]
    .filter(Boolean)
    .join(" ");
}

// The form for a query, or null when it uses something the form can't show (a function it
// doesn't list, a clause it doesn't know); the router's error will say what's wrong.
export function parseBuilt(q: string): Built | null {
  const a = analysis(q);
  const b: Built = { search: q, measures: [], by: "", every: "", sort: "", desc: false, top: "" };
  if (a === null) return b;
  b.search = q.slice(0, q.length - a.length - 1).trim();
  const toks = lex(a);
  let i = 0;
  const word = () => toks[i]?.toLowerCase();
  for (;;) {
    const fn = word();
    if (!(FUNCS as readonly string[]).includes(fn) || toks[i + 1] !== "(") return null;
    i += 2;
    const field = toks[i] !== ")" && toks[i] !== undefined ? unquote(toks[i++]) : "";
    if (toks[i++] !== ")") return null;
    let as = "";
    if (word() === "as") {
      if (toks[i + 1] === undefined) return null;
      as = unquote(toks[i + 1]);
      i += 2;
    }
    b.measures.push({ fn, field, as });
    if (toks[i] !== ",") break;
    i++;
  }
  while (i < toks.length) {
    const kw = word();
    const arg = toks[++i];
    if (arg === undefined) return null;
    if (kw === "by") {
      const names = [toks[i++]];
      while (toks[i] === "," && toks[i + 1] !== undefined) names.push(toks[(i += 2) - 1]);
      b.by = names.join(", ");
    } else if (kw === "every" || kw === "top") {
      b[kw] = toks[i++];
    } else if (kw === "sort") {
      b.sort = unquote(toks[i++]);
      if (word() === "asc" || word() === "desc") b.desc = toks[i++].toLowerCase() === "desc";
    } else {
      return null;
    }
  }
  return b;
}

export type Level = "error" | "warn" | "info" | "debug";

// A row's level: a level or severity field if it has one, else an upper-case level word near the
// start of the message, which is where tailed log lines usually carry it.
export function levelOf(fields: Field[]): { level: Level; fromField: string | null } | null {
  for (const f of fields) {
    if (!/^(level|severity|lvl)$/i.test(f.Name)) continue;
    const level = classify(f.Value);
    if (level) return { level, fromField: f.Name };
  }
  const msg = fields.find((f) => f.Name === "_msg")?.Value.slice(0, 80) ?? "";
  const word = /\b(FATAL|PANIC|CRITICAL|ERROR|ERR|WARNING|WARN|INFO|DEBUG|TRACE)\b/.exec(msg)?.[1];
  const level = word ? classify(word) : null;
  return level ? { level, fromField: null } : null;
}

function classify(value: string): Level | null {
  const v = value.toLowerCase();
  if (/^(fatal|panic|crit|critical|emerg|alert|err|error)/.test(v)) return "error";
  if (v.startsWith("warn")) return "warn";
  if (v === "info" || v === "notice") return "info";
  if (v === "debug" || v === "trace") return "debug";
  return null;
}
