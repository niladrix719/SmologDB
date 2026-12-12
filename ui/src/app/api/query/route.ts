import { guard } from "@/lib/guard";
import { analysis, byFields } from "../../search/query";

export type Field = { Name: string; Value: string };
export type Row = { ts: string; ms: number; fields: Field[] };
export type Histogram = { start: number; step: number; counts: number[] };
// The router's SearchStats, summed over every storage node. Rows held in memory aren't counted.
export type Stats = {
  PartitionsTotal: number;
  PartitionsOpened: number;
  PartsTotal: number;
  PartsOpened: number;
  BlocksTotal: number;
  BlocksSkippedByTime: number;
  BlocksSkippedByBloom: number;
  BlocksScanned: number;
  RowsScanned: number;
  RowsMatched: number;
  BytesReadFromDisk: number;
  NodesQueried: number;
  NodesFailed: number;
};
// The answer to a "|" query: one row per group (per time bucket and group with "every"). cells
// holds the by fields, then the aggregations; ms is the bucket start, or 0 without "every".
export type Table = { by: string[]; aggs: string[]; timed: boolean; rows: { ms: number; cells: string[] }[] };
// matched, hist, stats and nodesQueried come from the router's /hits. They're null when it
// doesn't answer, and for a "|" query, which /hits can't draw. table is set only for a "|" query.
export type QueryResult = {
  rows: Row[];
  table: Table | null;
  matched: number | null;
  hist: Histogram | null;
  stats: Stats | null;
  nodesQueried: number | null;
  nodesFailed: number;
  tookMs: number;
  router: string;
};

// What the UI gets instead when a search fails. kind says whose fault it is: the query's (a typo
// in the search box), or the router's (not running, or answering with an error).
export type QueryError = { error: string; kind?: "bad-query" | "router-down" | "router-error"; router?: string };
const fail = (status: number, body: QueryError) => Response.json(body, { status });

// The range picker's values as the router's `since`, a Go duration. Go has no "d", and
// "all" sends no since at all.
const SINCE: Record<string, string> = { "5m": "5m", "15m": "15m", "1h": "1h", "6h": "6h", "24h": "24h", "7d": "168h", all: "" };

const NS_PER_MS = BigInt(1_000_000);

// "2026-11-22T14:10:58.448123456Z" as Unix milliseconds, plus the exact nanoseconds as a string
// (Date keeps only milliseconds).
function parseTime(s: string): [number, string] {
  const m = /^(.*?)(?:\.(\d{1,9}))?Z$/.exec(s);
  const secMs = Date.parse(`${m?.[1] ?? s}Z`);
  if (!Number.isFinite(secMs)) return [0, "0"];
  const frac = (m?.[2] ?? "").padEnd(9, "0");
  return [secMs + Math.floor(Number(frac) / 1e6), (BigInt(secMs) * NS_PER_MS + BigInt(frac)).toString()];
}

// /select answers one JSON object per row: "_time" plus every field.
function parseRows(ndjson: string): Row[] {
  return ndjson
    .split("\n")
    .filter(Boolean)
    .map((line) => {
      const obj = JSON.parse(line) as Record<string, string>;
      const [ms, ts] = parseTime(obj._time ?? "");
      const fields = Object.entries(obj)
        .filter(([name]) => name !== "_time")
        .map(([Name, Value]) => ({ Name, Value }));
      return { ts, ms, fields };
    });
}

// A "|" query's lines. JSON objects don't say which keys are by fields, so those come from the query.
function parseTable(ndjson: string, by: string[]): Table {
  const lines = ndjson.split("\n").filter(Boolean).map((line) => JSON.parse(line) as Record<string, string>);
  const aggs = Object.keys(lines[0] ?? {}).filter((k) => k !== "_time" && !by.includes(k));
  return {
    by,
    aggs,
    timed: lines.length > 0 && "_time" in lines[0],
    rows: lines.map((obj) => ({ ms: parseTime(obj._time ?? "")[0], cells: [...by, ...aggs].map((c) => obj[c] ?? "") })),
  };
}

export async function POST(request: Request) {
  const denied = guard(request, true);
  if (denied) return denied;
  const ROUTER = process.env.SMOLOGDB_ROUTER ?? "http://127.0.0.1:9000";
  const input = await request.json().catch(() => null);
  if (!input || typeof input !== "object") {
    return Response.json({ error: "bad request body" }, { status: 400 });
  }
  const q = typeof input.q === "string" ? input.q : "";
  const since = SINCE[input.range] ?? SINCE["15m"];
  const limit = Math.min(Math.max(Number(input.limit) || 200, 1), 5000);
  // Minutes ahead of UTC (the negative of the browser's getTimezoneOffset), so histogram and
  // "every" buckets start on the viewer's local hours.
  const tz = Number(input.tz);
  const offset = Number.isFinite(tz) && Math.abs(tz) <= 14 * 60 ? `${Math.round(tz)}m` : "0m";
  const stats = analysis(q);

  // The UI's own login, for a router or `smologdb auth` proxy that asks for one. Point
  // SMOLOGDB_ROUTER at the proxy and give the UI a user that may call /select and /hits.
  const user = process.env.SMOLOGDB_UI_USERNAME;
  const headers: HeadersInit = user
    ? { Authorization: "Basic " + Buffer.from(`${user}:${process.env.SMOLOGDB_UI_PASSWORD ?? ""}`).toString("base64") }
    : {};
  const url = (path: string, extra: Record<string, string>) =>
    `${ROUTER}${path}?${new URLSearchParams({ q, ...(since && { since }), ...extra })}`;
  const started = Date.now();
  // /hits refuses a "|" query: there's no histogram of groups.
  const hitsPending = stats === null ? fetch(url("/hits", { offset }), { headers, signal: AbortSignal.timeout(30_000) }).catch(() => null) : null;
  let rowsRes: Response;
  try {
    rowsRes = await fetch(url("/select", { limit: String(limit), offset }), { headers, signal: AbortSignal.timeout(30_000) });
  } catch (err) {
    // fetch only says "fetch failed"; the reason (refused, untrusted certificate, ...) is in cause.
    const why = (err as Error & { cause?: Error }).cause?.message || (err as Error).message;
    return fail(502, { error: `can't reach the router at ${ROUTER}: ${why}`, kind: "router-down", router: ROUTER });
  }
  if (!rowsRes.ok) {
    const text = (await rowsRes.text()).trim();
    if (rowsRes.status === 401) {
      return fail(502, {
        error: user
          ? "the router rejected the UI's login: check SMOLOGDB_UI_USERNAME and SMOLOGDB_UI_PASSWORD"
          : "the router wants a login: start the UI with SMOLOGDB_UI_USERNAME and SMOLOGDB_UI_PASSWORD set",
        kind: "router-error",
        router: ROUTER,
      });
    }
    // A 400 is the query's fault (say, an unclosed quote); anything else is the cluster's.
    return rowsRes.status === 400
      ? fail(400, { error: text, kind: "bad-query" })
      : fail(502, { error: `router answered ${rowsRes.status}: ${text}`, kind: "router-error", router: ROUTER });
  }
  const ndjson = await rowsRes.text();
  const table = stats === null ? null : parseTable(ndjson, byFields(stats));
  const rows = table ? [] : parseRows(ndjson);

  // /hits is optional: without it the rows still show. A router with no /hits route hands the
  // request to its GET / handler, which answers 400 rather than 404, so any failure counts.
  // Expected answer: {"start": unix ms, "step": ms, "counts": [...], "stats": SearchStats}.
  let hits: (Histogram & { stats: Stats | null }) | null = null;
  const hitsRes = await hitsPending;
  if (hitsRes?.ok) {
    const body = await hitsRes.json().catch(() => null);
    if (Array.isArray(body?.counts)) hits = body;
  }

  const result: QueryResult = {
    rows,
    table,
    matched: hits ? hits.counts.reduce((sum, n) => sum + n, 0) : null,
    hist: hits && { start: hits.start, step: hits.step, counts: hits.counts },
    stats: hits?.stats ?? null,
    nodesQueried: hits?.stats?.NodesQueried ?? null,
    nodesFailed: hits?.stats?.NodesFailed ?? (Number(rowsRes.headers.get("x-nodes-failed")) || 0),
    tookMs: Date.now() - started,
    router: ROUTER,
  };
  return Response.json(result);
}
