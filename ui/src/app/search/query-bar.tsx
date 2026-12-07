"use client";

import { useEffect, useRef, useState } from "react";
import { Logo, Segmented, Select, card, label, ring } from "../controls";
import { DEMO } from "../demo";
import { Builder } from "./builder";
import { analysis } from "./query";
import { LIMITS, LIVE_EVERY_MS, RANGES, type Query } from "./use-search";

const EXAMPLES = [
  ["Errors per minute", "ERROR | count() every 1m"],
  ["Logs by service", "| count() by service"],
  ["Slowest services", "| avg(duration), max(duration) by service sort avg_duration desc"],
  ["Errors by service, over time", "ERROR | count() by service every auto"],
] as const;

type Props = {
  draft: Query;
  onDraft: (q: Query) => void;
  onSearch: (q: Query) => void;
  live: boolean;
  onLive: (on: boolean) => void;
  loading: boolean;
  error: string | null; // the router's word on a query it can't run
  fields: string[]; // field names seen so far, offered in the builder
};

export function QueryBar({ draft, onDraft, onSearch, live, onLive, loading, error, fields }: Props) {
  const form = useRef<HTMLFormElement>(null);
  const [mode, setMode] = useState<"query" | "builder">("query");

  // "/" jumps to the search from anywhere on the page, as in most log tools.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing = e.target instanceof HTMLElement && e.target.closest("input, textarea, select");
      if (e.key === "/" && !typing && !e.metaKey && !e.ctrlKey && !e.altKey) {
        e.preventDefault();
        const first = form.current?.querySelector("input");
        first?.focus();
        first?.select();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  return (
    <>
      <header className="sticky top-0 z-30 border-b border-line bg-canvas/80 backdrop-blur-md">
        <div className="flex h-14 items-center gap-2 px-4">
          <Logo />
          <span className="font-mono text-[14px] font-semibold tracking-tight text-fg">smologdb</span>
          {DEMO && (
            <span title="A day of made-up logs, searched by smologdb's real engine compiled to WebAssembly. Nothing leaves this tab." className="ml-1 hidden rounded-md border border-line px-1.5 py-0.5 text-[11px] text-muted sm:inline">
              Demo · runs in your browser
            </span>
          )}
          <span className="mr-auto" />
          {DEMO && (
            <a href="https://github.com/niladrix719/SmologDB" className={`mr-1 rounded-lg px-2 py-1 text-[13px] text-muted hover:text-fg ${ring}`}>
              GitHub
            </a>
          )}
          {/* These two apply at once: they change what's on screen, not what's being typed. */}
          <Select label="Time range" value={draft.range} onChange={(range) => onSearch({ ...draft, range })}>
            {RANGES.map(([v, text]) => (
              <option key={v} value={v}>
                {text}
              </option>
            ))}
          </Select>
          <button
            type="button"
            aria-pressed={live}
            onClick={() => onLive(!live)}
            title={`Re-run the search every ${LIVE_EVERY_MS / 1000} seconds`}
            className={`inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-[13px] ${ring} ${live ? "border-accent/50 text-accent" : "border-line text-muted hover:text-fg"}`}
          >
            <span aria-hidden className={`size-1.5 rounded-full ${live ? "bg-accent motion-safe:animate-pulse" : "bg-faint"}`} />
            Live
          </button>
        </div>
        <div aria-hidden className={`absolute inset-x-0 -bottom-px h-0.5 bg-accent-fill transition-opacity ${loading ? "opacity-100 motion-safe:animate-pulse" : "opacity-0"}`} />
      </header>

      <form
        ref={form}
        role="search"
        className="px-4 pt-4"
        onSubmit={(e) => {
          e.preventDefault();
          onSearch(draft);
        }}
      >
        <div className={card}>
          <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2">
            <Segmented
              label="Write the search as"
              value={mode}
              options={[
                ["query", "Query"],
                ["builder", "Builder"],
              ]}
              onChange={setMode}
            />
            <span className="mr-auto" />
            {/* A "|" query shows every group, so rows only apply to log lines. */}
            {analysis(draft.q) === null && (
              <Select label="Rows to show" value={draft.limit} onChange={(v) => onDraft({ ...draft, limit: Number(v) })}>
                {LIMITS.map((n) => (
                  <option key={n} value={n}>
                    {n} rows
                  </option>
                ))}
              </Select>
            )}
            <button type="submit" className={`h-8 rounded-lg bg-accent-fill px-4 text-[13px] font-semibold text-on-accent hover:brightness-95 ${ring}`}>
              Run
            </button>
          </div>

          {mode === "query" ? (
            <div className="flex items-center gap-2 px-3">
              <span aria-hidden className="font-mono text-[16px] font-semibold text-accent">›</span>
              <input
                aria-label="Search logs"
                spellCheck={false}
                autoComplete="off"
                value={draft.q}
                onChange={(e) => onDraft({ ...draft, q: e.target.value })}
                onKeyDown={(e) => e.key === "Escape" && e.currentTarget.blur()}
                placeholder="ERROR service:checkout | count() by level every 1m"
                className="h-12 min-w-0 flex-1 bg-transparent font-mono text-[14px] text-fg outline-none placeholder:text-muted"
              />
              <kbd className="rounded border border-line px-1.5 font-mono text-[11px] leading-5 text-muted">/</kbd>
            </div>
          ) : (
            <Builder q={draft.q} onChange={(q) => onDraft({ ...draft, q })} onQueryMode={() => setMode("query")} fields={fields} />
          )}

          {error && (
            <p role="alert" className="border-t border-line px-3 py-2 font-mono text-[12px] text-error">
              {error}
            </p>
          )}
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5 rounded-b-xl border-t border-line bg-canvas/40 px-3 py-2 text-[12px]">
            {mode === "query" ? (
              <>
                <span className={`${label} mr-1`}>Try</span>
                {EXAMPLES.map(([name, q]) => (
                  <button key={name} type="button" title={q} onClick={() => onSearch({ ...draft, q })} className={`rounded-md border border-line px-2 py-0.5 text-muted hover:border-faint hover:text-fg ${ring}`}>
                    {name}
                  </button>
                ))}
              </>
            ) : (
              <>
                <span className={`${label} mr-1`}>Query</span>
                <code className="min-w-0 truncate font-mono text-fg">{draft.q || "every log line"}</code>
              </>
            )}
          </div>
        </div>
      </form>
    </>
  );
}
