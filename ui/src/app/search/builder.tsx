"use client";

import { useState } from "react";
import { Select, field, label, ring } from "../controls";
import { FUNCS, buildQuery, measureName, parseBuilt, type Built, type Measure } from "./query";

// Go durations: the router parses "every" with time.ParseDuration, which has no "d".
const EVERY = [
  ["", "Don't split"],
  ["auto", "Auto"],
  ["10s", "Every 10 s"],
  ["30s", "Every 30 s"],
  ["1m", "Every minute"],
  ["5m", "Every 5 min"],
  ["15m", "Every 15 min"],
  ["1h", "Every hour"],
  ["24h", "Every day"],
] as const;

function Row({ name, children }: { name: string; children: React.ReactNode }) {
  return (
    <>
      <span className={`${label} pt-2`}>{name}</span>
      <div className="min-w-0">{children}</div>
    </>
  );
}

const small = `rounded-md px-2 py-1 text-[12px] text-muted hover:bg-raised hover:text-fg ${ring}`;

type Props = { q: string; onChange: (q: string) => void; onQueryMode: () => void; fields: string[] };

export function Builder({ q, onChange, onQueryMode, fields }: Props) {
  // The form keeps what's typed (a half-typed "service, "), and starts over from the query when
  // the query changes some other way: Back, an example, a click on a field value.
  const [form, setForm] = useState(() => parseBuilt(q));
  const [from, setFrom] = useState(q);
  if (q !== from) {
    setFrom(q);
    setForm(parseBuilt(q));
  }

  if (!form) {
    return (
      <p className="px-3 py-4 text-[13px] text-muted">
        This query uses something the builder can&apos;t show yet.{" "}
        <button type="button" onClick={onQueryMode} className={`text-accent underline-offset-2 hover:underline ${ring}`}>
          Edit it as a query
        </button>
      </p>
    );
  }

  const set = (patch: Partial<Built>) => {
    const next = { ...form, ...patch };
    const nq = buildQuery(next);
    setForm(next);
    setFrom(nq);
    onChange(nq);
  };
  const setMeasure = (i: number, patch: Partial<Measure>) => set({ measures: form.measures.map((m, j) => (j === i ? { ...m, ...patch } : m)) });
  const byNames = form.by.split(",").map((s) => s.trim().replace(/^"(.*)"$/, "$1")).filter(Boolean);
  const columns = [...new Set([...byNames, ...form.measures.map(measureName)])];
  if (form.sort && !columns.includes(form.sort)) columns.push(form.sort);
  const every: readonly (readonly [string, string])[] = EVERY.some(([v]) => v === form.every) ? EVERY : [...EVERY, [form.every, `Every ${form.every}`]];

  return (
    <div className="grid items-start gap-x-4 gap-y-2.5 px-3 py-3 sm:grid-cols-[6.5rem_1fr]">
      <datalist id="known-fields">
        {fields.map((f) => (
          <option key={f} value={f} />
        ))}
      </datalist>
      <Row name="Search">
        <input
          aria-label="Search"
          spellCheck={false}
          autoComplete="off"
          value={form.search}
          onChange={(e) => set({ search: e.target.value })}
          placeholder='ERROR service:checkout -debug "disk full"'
          className={`${field} w-full font-mono`}
        />
      </Row>
      <Row name="Measure">
        <div className="space-y-2">
          {form.measures.map((m, i) => (
            <div key={i} className="flex flex-wrap items-center gap-2">
              <Select label="Function" value={m.fn} onChange={(fn) => setMeasure(i, { fn })} className="w-24">
                {FUNCS.map((f) => (
                  <option key={f}>{f}</option>
                ))}
              </Select>
              {m.fn !== "count" && (
                <input
                  aria-label="Field"
                  list="known-fields"
                  spellCheck={false}
                  value={m.field}
                  onChange={(e) => setMeasure(i, { field: e.target.value })}
                  placeholder="field, like duration"
                  className={`${field} w-44 font-mono`}
                />
              )}
              <input
                aria-label="Column name"
                spellCheck={false}
                value={m.as}
                onChange={(e) => setMeasure(i, { as: e.target.value })}
                placeholder="as (optional)"
                className={`${field} w-36 font-mono`}
              />
              <button type="button" aria-label="Remove this measure" title="Remove" onClick={() => set({ measures: form.measures.filter((_, j) => j !== i) })} className={small}>
                ✕
              </button>
            </div>
          ))}
          <div className="flex items-center gap-3">
            <button type="button" onClick={() => set({ measures: [...form.measures, { fn: "count", field: "", as: "" }] })} className={`${small} border border-dashed border-line`}>
              + Add measure
            </button>
            {form.measures.length === 0 && <span className="text-[12px] text-muted">Without one, the search lists log lines.</span>}
          </div>
        </div>
      </Row>
      {form.measures.length > 0 && (
        <>
          <Row name="Group by">
            <input
              aria-label="Group by"
              spellCheck={false}
              value={form.by}
              onChange={(e) => set({ by: e.target.value })}
              placeholder="service, level"
              className={`${field} w-full max-w-md font-mono`}
            />
          </Row>
          <Row name="Over time">
            <Select label="Split over time" value={form.every} onChange={(v) => set({ every: v })} className="w-44">
              {every.map(([v, text]) => (
                <option key={v} value={v}>
                  {text}
                </option>
              ))}
            </Select>
          </Row>
          <Row name="Sort">
            <div className="flex flex-wrap items-center gap-2">
              <Select label="Sort by" value={form.sort} onChange={(v) => set({ sort: v })} className="w-44">
                <option value="">As found</option>
                {columns.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </Select>
              {form.sort && (
                <Select label="Direction" value={form.desc ? "desc" : "asc"} onChange={(v) => set({ desc: v === "desc" })} className="w-36">
                  <option value="desc">High to low</option>
                  <option value="asc">Low to high</option>
                </Select>
              )}
              <span className={`${label} ml-2`}>Top</span>
              <input
                aria-label="Keep only the top groups"
                type="number"
                min={1}
                value={form.top}
                onChange={(e) => set({ top: e.target.value })}
                placeholder="all"
                className={`${field} w-20 font-mono`}
              />
            </div>
          </Row>
        </>
      )}
    </div>
  );
}
