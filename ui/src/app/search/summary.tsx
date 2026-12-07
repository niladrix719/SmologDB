"use client";

import { useState } from "react";
import type { QueryResult } from "../api/query/route";
import { HitsTable, QueryPlan, TimeChart, per } from "../charts";
import { card, ring } from "../controls";

function Toggle({ on, onClick, className = "", children }: { on: boolean; onClick: () => void; className?: string; children: React.ReactNode }) {
  return (
    <button
      type="button"
      aria-expanded={on}
      onClick={onClick}
      className={`rounded-lg border px-2.5 py-1 ${ring} ${on ? "border-line bg-raised text-fg" : "border-transparent hover:bg-raised hover:text-fg"} ${className}`}
    >
      {children}
    </button>
  );
}

function Figure({ value, children }: { value: string; children: React.ReactNode }) {
  return (
    <span>
      <span className="font-mono text-[13px] font-semibold text-fg tabular-nums">{value}</span> {children}
    </span>
  );
}

type Props = { result: QueryResult; fieldsOpen: boolean; onFields: () => void };

export function Summary({ result, fieldsOpen, onFields }: Props) {
  const [panel, setPanel] = useState<"plan" | "table" | null>(null);
  const { matched, rows, table, hist, stats, nodesQueried, nodesFailed, tookMs } = result;
  const toggle = (p: "plan" | "table") => setPanel(panel === p ? null : p);
  const count = table ? table.rows.length : (matched ?? rows.length);
  const what = table ? (count === 1 ? "row" : "rows") : matched === null ? "newest rows" : "matched";
  const times = hist ? hist.counts.map((_, i) => hist.start + i * hist.step) : [];

  return (
    <section aria-label="Overview" className="space-y-3">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 px-1 text-[12px] text-muted">
        <Figure value={count.toLocaleString()}>{what}</Figure>
        {matched !== null && matched > rows.length && <span>showing the newest {rows.length.toLocaleString()}</span>}
        {nodesQueried !== null && <Figure value={String(nodesQueried)}>{nodesQueried === 1 ? "node" : "nodes"}</Figure>}
        <Figure value={String(tookMs)}>ms</Figure>
        {nodesFailed > 0 && (
          <span role="status" className="font-medium text-warn">
            Partial: {nodesFailed} {nodesFailed === 1 ? "node" : "nodes"} didn&apos;t answer
          </span>
        )}
        <span className="ml-auto flex gap-1">
          {rows.length > 0 && (
            <Toggle className="lg:hidden" on={fieldsOpen} onClick={onFields}>
              Fields
            </Toggle>
          )}
          {stats && (
            <Toggle on={panel === "plan"} onClick={() => toggle("plan")}>
              How it ran
            </Toggle>
          )}
          {hist && matched ? (
            <Toggle on={panel === "table"} onClick={() => toggle("table")}>
              Table
            </Toggle>
          ) : null}
        </span>
      </div>
      {hist && matched ? (
        <div className={`${card} px-4 pt-3 pb-1`}>
          <h3 className="mb-3 flex items-baseline gap-2">
            <span className="font-mono text-[13px] font-semibold text-fg">matches</span>
            <span className="text-[12px] text-muted">per {per(hist.step)}</span>
          </h3>
          <TimeChart
            label={`Matches per ${per(hist.step)}`}
            kind="bars"
            times={times}
            step={hist.step}
            series={[{ name: "matches", color: "var(--chart-1)", points: new Map(times.map((t, i) => [t, hist.counts[i]])) }]}
            className="h-28"
          />
        </div>
      ) : null}
      {panel === "plan" && stats && (
        <div className={`${card} p-4`}>
          <QueryPlan stats={stats} />
        </div>
      )}
      {panel === "table" && hist && (
        <div className={`${card} p-4`}>
          <HitsTable hist={hist} />
        </div>
      )}
    </section>
  );
}
