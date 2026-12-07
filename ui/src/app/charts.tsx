"use client";

import { useState } from "react";
import type { Histogram as Hist, Stats } from "./api/query/route";

const nf = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });

function bytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function per(stepMs: number) {
  const s = stepMs / 1000;
  const [n, unit] =
    s % 86400 === 0 ? [s / 86400, "day"] : s % 3600 === 0 ? [s / 3600, "hour"] : s % 60 === 0 ? [s / 60, "minute"] : [s, "second"];
  return n === 1 ? unit : `${n} ${unit}s`;
}

function at(ms: number, stepMs: number) {
  const d = new Date(ms);
  if (stepMs >= 30 * 60_000) {
    return d.toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  }
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: stepMs < 60_000 ? "2-digit" : undefined, hourCycle: "h23" });
}

export function HitsTable({ hist }: { hist: Hist }) {
  const { start, step, counts } = hist;
  return (
    <div className="max-h-56 overflow-auto">
      <table className="text-[12px] tabular-nums">
        <caption className="sr-only">Matches per {per(step)}</caption>
        <thead>
          <tr className="text-left text-muted">
            <th className="pr-8 font-normal">From</th>
            <th className="text-right font-normal">Matches</th>
          </tr>
        </thead>
        <tbody>
          {counts.map(
            (c, i) =>
              c > 0 && (
                <tr key={i}>
                  <td className="pr-8 text-muted">{at(start + i * step, step)}</td>
                  <td className="text-right text-fg">{nf.format(c)}</td>
                </tr>
              ),
          )}
        </tbody>
      </table>
    </div>
  );
}

export type Kind = "line" | "area" | "bars" | "stacked";
export type Series = { name: string; color: string; points: Map<number, number> };

const DAY = 86_400_000;
const TICK_STEPS = [1, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200].map((s) => s * 1000).concat([1, 2, 7, 30].map((d) => d * DAY));

// About max round times inside [start, end], on the viewer's own clock (whole local hours, midnights).
function timeTicks(start: number, end: number, max: number) {
  const every = TICK_STEPS.find((s) => (end - start) / s <= max) ?? 30 * DAY;
  const off = -new Date(start).getTimezoneOffset() * 60_000;
  const ticks: number[] = [];
  for (let t = Math.ceil((start + off) / every) * every - off; t <= end; t += every) ticks.push(t);
  return { ticks, every };
}

function tickLabel(t: number, every: number) {
  const d = new Date(t);
  if (every >= DAY || (every >= 3_600_000 && d.getHours() === 0 && d.getMinutes() === 0)) return d.toLocaleDateString([], { month: "short", day: "numeric" });
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: every < 60_000 ? "2-digit" : undefined, hourCycle: "h23" });
}

// The value axis: about four round steps from lo to hi; whole steps when every value is whole.
function valueTicks(lo: number, hi: number, whole: boolean) {
  if (hi === lo) hi = lo + 1;
  const raw = (hi - lo) / 4;
  const p = 10 ** Math.floor(Math.log10(raw));
  const step = Math.max(whole ? 1 : 0, (whole && p <= 1 ? [1, 2, 5, 10] : [1, 2, 2.5, 5, 10]).map((m) => m * p).find((s) => s >= raw)!);
  const bottom = Math.floor(lo / step) * step;
  const top = Math.ceil(hi / step) * step;
  const ticks: number[] = [];
  for (let v = bottom; v <= top + step / 1e6; v += step) ticks.push(Number(v.toPrecision(12)));
  return { bottom, top, ticks };
}

const stroke = { vectorEffect: "non-scaling-stroke", fill: "none", strokeLinecap: "round", strokeLinejoin: "round" } as const;

type ChartProps = { label: string; times: number[]; step: number; series: Series[]; kind: Kind; className?: string };

// Values over time. times are the bucket starts, oldest first, step apart or a whole number of
// steps apart. A bucket with no value breaks a line; a point with no neighbour is drawn as a dot.
// Hover for every series in one bucket; each chart has a table with the same numbers.
export function TimeChart({ label, times, step, series, kind, className = "h-52" }: ChartProps) {
  const [hover, setHover] = useState<number | null>(null);
  const start = times[0];
  const end = times[times.length - 1] + step;
  const pos = (t: number) => ((t - start) / (end - start)) * 100; // where a bucket starts
  const mid = (t: number) => pos(t + step / 2);
  const bars = kind === "bars" || kind === "stacked";

  const values =
    kind === "stacked"
      ? times.map((t) => series.reduce((sum, s) => sum + Math.max(0, s.points.get(t) ?? 0), 0))
      : series.flatMap((s) => [...s.points.values()]);
  const { bottom, top, ticks } = valueTicks(Math.min(0, ...values), Math.max(0, ...values), values.every(Number.isInteger));
  const y = (v: number) => ((top - v) / (top - bottom)) * 100;
  const axis = new Intl.NumberFormat(undefined, Math.max(top, -bottom) >= 10_000 ? { notation: "compact", maximumFractionDigits: 1 } : { maximumFractionDigits: 2 });
  const xt = timeTicks(start, end, 6);

  // A dot is an HTML circle, not an SVG mark: the SVG stretches with the chart, and Safari
  // stretches round caps with it, so an SVG dot comes out as a wide ellipse.
  const paths = series.map(({ points }) => {
    let line = "";
    let area = "";
    const dots: [number, number][] = [];
    let run: [number, number][] = [];
    let prev = -Infinity;
    const close = () => {
      if (run.length === 1) dots.push(run[0]);
      if (run.length > 1) {
        const d = run.map(([px, py]) => `${px.toFixed(3)} ${py.toFixed(3)}`).join("L");
        line += `M${d}`;
        area += `M${run[0][0].toFixed(3)} ${y(0)}L${d}L${run[run.length - 1][0].toFixed(3)} ${y(0)}Z`;
      }
      run = [];
    };
    for (const t of times) {
      const v = points.get(t);
      if (v === undefined || t - prev !== step) close();
      if (v === undefined) continue;
      run.push([mid(t), y(v)]);
      prev = t;
    }
    close();
    return { line, area, dots };
  });

  const onMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const at = start + ((e.clientX - r.left) / r.width) * (end - start) - step / 2;
    setHover(times.reduce((best, t) => (Math.abs(t - at) < Math.abs(best - at) ? t : best)));
  };
  const left = hover === null ? 0 : mid(hover);
  const total = hover === null ? 0 : series.reduce((sum, s) => sum + (s.points.get(hover) ?? 0), 0);

  return (
    <figure aria-label={label} className="pr-3">
      <div aria-hidden className={`relative mb-6 ml-11 ${className}`} onPointerMove={onMove} onPointerLeave={() => setHover(null)}>
        {ticks.map((v) => (
          <span key={v} className="absolute right-full -translate-y-1/2 pr-2 font-mono text-[10.5px] text-muted tabular-nums" style={{ top: `${y(v)}%` }}>
            {axis.format(v)}
          </span>
        ))}
        {xt.ticks.map((t) => (
          <span key={t} className="absolute top-full mt-1.5 -translate-x-1/2 font-mono text-[10.5px] whitespace-nowrap text-muted tabular-nums" style={{ left: `${pos(t)}%` }}>
            {tickLabel(t, xt.every)}
          </span>
        ))}
        {hover !== null && bars && <div className="absolute inset-y-0 rounded-sm bg-fg/[0.05]" style={{ left: `${pos(hover)}%`, width: `${pos(start + step)}%` }} />}

        <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="absolute inset-0 size-full overflow-visible">
          {ticks.map((v) => (
            <line key={v} x1="0" x2="100" y1={y(v)} y2={y(v)} stroke="var(--line)" vectorEffect="non-scaling-stroke" />
          ))}
          {!bars &&
            series.map((s, i) => (
              <g key={s.name}>
                {kind === "area" && <path d={paths[i].area} fill={s.color} fillOpacity={0.14} />}
                <path d={paths[i].line} stroke={s.color} strokeWidth={2} {...stroke} />
              </g>
            ))}
        </svg>
        {!bars &&
          series.map((s, i) =>
            paths[i].dots.map(([dx, dy]) => (
              <span key={`${s.name} ${dx}`} className="absolute size-2 -translate-1/2 rounded-full" style={{ left: `${dx}%`, top: `${dy}%`, background: s.color }} />
            )),
          )}

        {bars &&
          times.map((t) => {
            let sum = 0;
            const stack = series.flatMap((s) => {
              const v = s.points.get(t) ?? 0;
              return v > 0 ? [{ s, lo: sum, hi: (sum += v) }] : [];
            });
            return (
              <div key={t} className="absolute inset-y-0 flex justify-center gap-px px-px" style={{ left: `${pos(t)}%`, width: `${pos(start + step)}%` }}>
                {kind === "stacked" ? (
                  <div className="relative h-full max-w-6 min-w-0 flex-1">
                    {stack.map(({ s, lo, hi }, i) => (
                      <div
                        key={s.name}
                        className={`absolute inset-x-0 ${i === stack.length - 1 ? "rounded-t-[4px]" : ""}`}
                        // a 2px gap in the card's color between one series and the next
                        style={{ top: `${y(hi)}%`, height: `${y(lo) - y(hi)}%`, background: s.color, boxShadow: i < stack.length - 1 ? "inset 0 2px 0 var(--surface)" : undefined }}
                      />
                    ))}
                  </div>
                ) : (
                  series.map((s) => {
                    const v = s.points.get(t) ?? 0;
                    return (
                      <div key={s.name} className="relative h-full max-w-6 min-w-0 flex-1">
                        {v !== 0 && (
                          <div
                            className={`absolute inset-x-0 ${v > 0 ? "rounded-t-[4px]" : "rounded-b-[4px]"}`}
                            style={{ top: `${y(Math.max(v, 0))}%`, height: `max(1px, ${Math.abs(y(v) - y(0))}%)`, background: s.color }}
                          />
                        )}
                      </div>
                    );
                  })
                )}
              </div>
            );
          })}

        {hover !== null && (
          <>
            {!bars && (
              <>
                <div className="pointer-events-none absolute inset-y-0 w-px bg-faint" style={{ left: `${left}%` }} />
                {series.map(
                  (s) =>
                    s.points.has(hover) && (
                      <span
                        key={s.name}
                        className="pointer-events-none absolute size-3 -translate-1/2 rounded-full border-2 border-surface"
                        style={{ left: `${left}%`, top: `${y(s.points.get(hover)!)}%`, background: s.color }}
                      />
                    ),
                )}
              </>
            )}
            <div
              className="pointer-events-none absolute top-0 z-10 min-w-36 rounded-lg border border-line bg-surface/95 px-2.5 py-1.5 text-[12px] whitespace-nowrap shadow-lg backdrop-blur"
              style={left < 50 ? { left: `calc(${left}% + 14px)` } : { right: `calc(${100 - left}% + 14px)` }}
            >
              <div className="mb-1 font-mono text-[11px] text-muted tabular-nums">
                {at(hover, step)} – {at(hover + step, step)}
              </div>
              {series.map((s) => (
                <div key={s.name} className="flex items-center gap-2">
                  <span className="h-0.5 w-2.5 shrink-0 rounded-full" style={{ background: s.color }} />
                  <span className="font-mono font-semibold text-fg tabular-nums">{s.points.has(hover) ? nf.format(s.points.get(hover)!) : "–"}</span>
                  {series.length > 1 && <span className="text-muted">{s.name}</span>}
                </div>
              ))}
              {kind === "stacked" && series.length > 1 && (
                <div className="mt-1 border-t border-line pt-1 text-muted">
                  <span className="font-mono font-semibold text-fg tabular-nums">{nf.format(total)}</span> total
                </div>
              )}
            </div>
          </>
        )}
      </div>
    </figure>
  );
}

// One measure per group, largest first: a bar per group on one baseline, the value at its end.
export function BarList({ items, color = "var(--chart-1)" }: { items: { label: string; value: number }[]; color?: string }) {
  const max = Math.max(0, ...items.map((it) => it.value).filter(Number.isFinite)) || 1;
  return (
    <ol className="space-y-0.5">
      {items.map((it, i) => (
        <li key={i} className="grid grid-cols-[minmax(4rem,12rem)_minmax(0,1fr)_5rem] items-center gap-3 rounded-md px-1.5 text-[12px] hover:bg-raised">
          <span title={it.label} className="truncate font-mono text-fg">
            {it.label}
          </span>
          <span className="flex h-7 items-center">
            {it.value > 0 && <span className="h-2.5 rounded-r-[4px]" style={{ width: `max(2px, ${(it.value / max) * 100}%)`, background: color }} />}
          </span>
          <span className={`text-right font-mono tabular-nums ${Number.isFinite(it.value) ? "text-fg" : "text-muted"}`}>{Number.isFinite(it.value) ? nf.format(it.value) : "–"}</span>
        </li>
      ))}
    </ol>
  );
}

// Where each block on disk went, in the order the storage node checks them.
const BLOCKS = [
  ["BlocksSkippedByTime", "Skipped by time range", "bg-(--chart-1)"],
  ["BlocksSkippedByBloom", "Skipped by bloom filter", "bg-(--chart-2)"],
  ["BlocksScanned", "Scanned", "bg-(--chart-3)"],
] as const;

export function QueryPlan({ stats: s }: { stats: Stats }) {
  const total = s.BlocksTotal;
  const pct = (n: number) => Math.round((n / total) * 100);
  const tiles = [
    ["Blocks scanned", total > 0 ? `${nf.format(s.BlocksScanned)} of ${nf.format(total)}` : "none on disk"],
    ["Partitions searched", `${s.PartitionsOpened} of ${s.PartitionsTotal}`],
    ["Parts searched", `${s.PartsOpened} of ${s.PartsTotal}`],
    ["Rows scanned on disk", nf.format(s.RowsScanned)],
    ["Rows matched on disk", nf.format(s.RowsMatched)],
    ["Read from disk", bytes(s.BytesReadFromDisk)],
  ];

  return (
    <div className="text-[12px] text-muted">
      {total > 0 && (
        <>
          <div
            role="img"
            aria-label={BLOCKS.map(([k, name]) => `${name}: ${s[k]} blocks`).join(", ")}
            className="flex h-6 max-w-3xl gap-[2px] text-[11px] font-medium text-white"
          >
            {BLOCKS.map(
              ([k, name, bg]) =>
                s[k] > 0 && (
                  <div key={k} title={`${name}: ${nf.format(s[k])} blocks (${pct(s[k])}%)`} className={`flex min-w-0 items-center rounded-[3px] px-1.5 ${bg}`} style={{ flex: `${s[k]} 1 0` }}>
                    {pct(s[k]) >= 12 && `${pct(s[k])}%`}
                  </div>
                ),
            )}
          </div>
          <ul className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
            {BLOCKS.map(([k, name, bg]) => (
              <li key={k} className="flex items-center gap-1.5">
                <span aria-hidden className={`size-2.5 rounded-sm ${bg}`} />
                {name}
                <span className="text-fg tabular-nums">{nf.format(s[k])}</span>
              </li>
            ))}
          </ul>
        </>
      )}
      <dl className="mt-3 grid max-w-3xl grid-cols-2 gap-x-6 gap-y-2 sm:grid-cols-3">
        {tiles.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd className="text-[13px] font-medium text-fg tabular-nums">{value}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
