"use client";

import { useState } from "react";
import type { Table } from "../api/query/route";
import { BarList, TimeChart, per, type Kind } from "../charts";
import { Segmented, card, label } from "../controls";
import { measureName, parseBuilt } from "./query";

const MAX_SERIES = 6; // --chart-1 to --chart-6 in globals.css
const MAX_BARS = 15;
const KINDS = [
  ["line", "Line"],
  ["area", "Area"],
  ["bars", "Bars"],
  ["stacked", "Stacked"],
] as const;

const num = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });
const big = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 });
const gcd = (a: number, b: number): number => (b ? gcd(b, a % b) : a);
const when = (ms: number) =>
  new Date(ms).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
// A row without the by field lands in the "" group.
const groupName = (v: string) => (v === "" ? "(none)" : v);
const rowName = (cells: string[], nBy: number) => cells.slice(0, nBy).map(groupName).join(", ");

function Heading({ title, sub }: { title: string; sub?: string }) {
  return (
    <h3 className="mb-3 flex items-baseline gap-2">
      <span className="font-mono text-[13px] font-semibold text-fg">{title}</span>
      {sub && <span className="text-[12px] text-muted">{sub}</span>}
    </h3>
  );
}

// No by, no every: one number per measure.
function Tiles({ table: { aggs, rows } }: { table: Table }) {
  return (
    <section aria-label="Result" className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
      {aggs.map((agg, a) => {
        const v = Number(rows[0].cells[a]);
        return (
          <div key={agg} className={`${card} px-5 py-4`}>
            <div className={label}>{agg}</div>
            <div title={rows[0].cells[a]} className={`mt-3 text-[40px] leading-none font-semibold tracking-tight ${Number.isFinite(v) ? "text-fg" : "text-muted"}`}>
              {!Number.isFinite(v) ? "–" : Math.abs(v) >= 1e6 ? big.format(v) : num.format(v)}
            </div>
          </div>
        );
      })}
    </section>
  );
}

// by without every: a ranked bar per group, per measure. A query that sorts keeps its order.
function Ranked({ table: { by, aggs, rows }, sorted }: { table: Table; sorted: boolean }) {
  const rank = (v: number) => (Number.isFinite(v) ? v : -Infinity);
  return (
    <section aria-label="By group" className={`grid gap-4 ${aggs.length > 1 ? "xl:grid-cols-2" : ""}`}>
      {aggs.map((agg, a) => {
        const items = rows.map((r) => ({ label: rowName(r.cells, by.length), value: Number(r.cells[by.length + a]) }));
        if (!sorted) items.sort((x, y) => rank(y.value) - rank(x.value) || 0);
        return (
          <div key={agg} className={`${card} px-4 py-3`}>
            <Heading title={agg} sub={`by ${by.join(", ")}`} />
            <BarList items={items.slice(0, MAX_BARS)} />
            {items.length > MAX_BARS && <p className="mt-2 px-1.5 text-[12px] text-muted">{items.length - MAX_BARS} more in the table</p>}
          </div>
        );
      })}
    </section>
  );
}

// every: a chart per measure, a series per by-group, one legend and one chart type for all.
function OverTime({ table: { by, aggs, rows }, q }: { table: Table; q: string }) {
  const [picked, setPicked] = useState<Kind | null>(null);
  const seen = [...new Set(rows.map((r) => r.ms))].sort((a, b) => a - b);
  if (seen.length < 2) return null; // one bucket: the table says it all
  // The router doesn't say which step "every auto" picked; buckets are a whole number of steps apart.
  const step = seen.slice(1).reduce((g, t, i) => gcd(g, t - seen[i]), 0);
  const times = Array.from({ length: (seen[seen.length - 1] - seen[0]) / step + 1 }, (_, i) => seen[0] + i * step);
  // A bucket with no row has no logs: for a count that's 0, for an avg or a max it's nothing.
  const counts = new Set(parseBuilt(q)?.measures.filter((m) => m.fn === "count").map(measureName));

  const groups = new Map<string, { name: string; total: number; rows: Table["rows"] }>();
  for (const r of rows) {
    const key = JSON.stringify(r.cells.slice(0, by.length));
    let g = groups.get(key);
    if (!g) groups.set(key, (g = { name: rowName(r.cells, by.length), total: 0, rows: [] }));
    g.total += Number(r.cells[by.length]) || 0;
    g.rows.push(r);
  }
  // ponytail: colors go by rank, so a Live refresh that reorders the groups repaints them; keep a name->color map if that bites.
  const shown = [...groups.values()].sort((a, b) => b.total - a.total).slice(0, MAX_SERIES);
  const color = (i: number) => `var(--chart-${i + 1})`;
  const kind = picked ?? (shown.length > 1 ? "line" : "bars");

  return (
    <section aria-label="Over time" className="space-y-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {by.length > 0 && (
          <ul aria-label="Legend" className="flex flex-wrap gap-x-4 gap-y-1 text-[12px] text-muted">
            {shown.map((g, i) => (
              <li key={g.name} className="flex items-center gap-1.5">
                <span aria-hidden className={kind === "line" ? "h-0.5 w-3 rounded-full" : "size-2.5 rounded-[3px]"} style={{ background: color(i) }} />
                <span className="font-mono text-fg">{g.name}</span>
              </li>
            ))}
            {groups.size > shown.length && <li>+{groups.size - shown.length} more in the table</li>}
          </ul>
        )}
        <div className="ml-auto">
          <Segmented label="Chart type" value={kind} options={KINDS} onChange={setPicked} />
        </div>
      </div>
      <div className={`grid gap-4 ${aggs.length > 1 ? "xl:grid-cols-2" : ""}`}>
        {aggs.map((agg, a) => (
          <div key={agg} className={`${card} px-4 pt-3 pb-1`}>
            <Heading title={agg} sub={`per ${per(step)}`} />
            <TimeChart
              label={`${agg} per ${per(step)}`}
              kind={kind}
              times={times}
              step={step}
              series={shown.map((g, i) => ({
                name: by.length ? g.name : agg,
                color: color(i),
                // NaN (a bucket with no numbers) is left out, so the line breaks there.
                points: new Map([
                  ...(counts.has(agg) ? times.map((t) => [t, 0] as const) : []),
                  ...g.rows.map((r) => [r.ms, Number(r.cells[by.length + a])] as const).filter(([, v]) => Number.isFinite(v)),
                ]),
              }))}
            />
          </div>
        ))}
      </div>
    </section>
  );
}

function ResultTable({ table: { by, aggs, timed, rows } }: { table: Table }) {
  const th = `${label} px-4 py-2.5 font-medium`;
  return (
    <section aria-label="Table" className={`${card} overflow-hidden`}>
      <div className="max-h-[32rem] overflow-auto">
        <table className="w-full text-[12.5px]">
          <caption className="sr-only">Query result, one row per {timed ? "time bucket and group" : "group"}</caption>
          <thead className="sticky top-0 bg-surface">
            <tr className="text-left shadow-[inset_0_-1px_0_var(--line)]">
              {timed && <th scope="col" className={th}>Time</th>}
              {by.map((c) => (
                <th key={c} scope="col" className={th}>
                  {c}
                </th>
              ))}
              {aggs.map((c) => (
                <th key={c} scope="col" className={`${th} text-right`}>
                  {c}
                </th>
              ))}
            </tr>
          </thead>
          <tbody className="font-mono tabular-nums">
            {rows.map((r, i) => (
              <tr key={i} className="border-t border-line/60 first:border-t-0 hover:bg-raised/60">
                {timed && (
                  <td className="px-4 py-1.5 whitespace-nowrap text-muted">
                    <time dateTime={new Date(r.ms).toISOString()}>{when(r.ms)}</time>
                  </td>
                )}
                {r.cells.map((v, j) =>
                  j < by.length ? (
                    <td key={j} className={`px-4 py-1.5 ${v === "" ? "text-muted" : "text-fg"}`}>
                      {groupName(v)}
                    </td>
                  ) : (
                    // NaN: the group had no number in that field.
                    <td key={j} title={v} className={`px-4 py-1.5 text-right ${v === "NaN" ? "text-muted" : "text-fg"}`}>
                      {v === "NaN" ? "–" : num.format(Number(v))}
                    </td>
                  ),
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

export function StatsView({ table, q }: { table: Table; q: string }) {
  if (!table.timed && table.by.length === 0 && table.rows.length === 1) return <Tiles table={table} />;
  return (
    <>
      {table.timed ? <OverTime table={table} q={q} /> : <Ranked table={table} sorted={!!parseBuilt(q)?.sort} />}
      <ResultTable table={table} />
    </>
  );
}
