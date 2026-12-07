import { guard } from "@/lib/guard";
import { runQuery } from "./run";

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

// The asking and shaping is in run.ts, which the hosted demo runs in the page.
export async function POST(request: Request) {
  const denied = guard(request, true);
  if (denied) return denied;
  const input = await request.json().catch(() => null);
  return runQuery(input, process.env.SMOLOGDB_ROUTER ?? "http://127.0.0.1:9000", (url) => fetch(url, { signal: AbortSignal.timeout(30_000) }));
}
