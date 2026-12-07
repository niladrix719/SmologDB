"use client";

import { useState } from "react";
import { card } from "../controls";
import { FieldsSidebar } from "./fields-sidebar";
import { LogList } from "./log-list";
import { fieldTerm, highlightWords, withTerm } from "./query";
import { QueryBar } from "./query-bar";
import { StatsView } from "./stats-view";
import { Failed, NoData, NoMatches, Skeleton } from "./states";
import { Summary } from "./summary";
import { useSearch } from "./use-search";

export function Search() {
  const s = useSearch();
  const [fieldsOpen, setFieldsOpen] = useState(false);
  const { result, failure } = s;
  // A typo keeps the old results on screen and shows the message under the bar; anything
  // else replaces the results with an explanation.
  const blocking = failure && failure.kind !== "bad-query" ? failure : null;
  const logs = result && !result.table && result.rows.length > 0 && !blocking;

  const refine = (name: string, value: string, exclude: boolean) =>
    s.search({ ...s.draft, q: withTerm(s.draft.q, fieldTerm(name, value), exclude) });

  return (
    <>
      <h1 className="sr-only">Search logs</h1>
      <QueryBar
        draft={s.draft}
        onDraft={s.setDraft}
        onSearch={s.search}
        live={s.live}
        onLive={s.setLive}
        loading={s.loading}
        error={failure?.kind === "bad-query" ? failure.message : null}
        fields={s.fields}
      />
      <div className="flex flex-1 items-start gap-4 p-4">
        {logs && (
          // 72px: below the 56px top bar, with the page's 16px of air.
          <FieldsSidebar rows={result.rows} onRefine={refine} className={`${card} sticky top-[72px] hidden max-h-[calc(100vh-88px)] w-64 shrink-0 overflow-y-auto lg:block`} />
        )}
        <main className={`min-w-0 flex-1 space-y-4 transition-opacity ${s.loading && result ? "opacity-60" : ""}`}>
          {blocking ? (
            <div className={card}>
              <Failed failure={blocking} onRetry={() => s.search(s.draft)} />
            </div>
          ) : !result ? (
            <div className={card}>
              <Skeleton />
            </div>
          ) : (
            <>
              <Summary result={result} fieldsOpen={fieldsOpen} onFields={() => setFieldsOpen(!fieldsOpen)} />
              {fieldsOpen && logs && <FieldsSidebar rows={result.rows} onRefine={refine} className={`${card} lg:hidden`} />}
              {result.table && result.table.rows.length > 0 ? (
                <StatsView table={result.table} q={s.ran.q} />
              ) : logs ? (
                <div className={`${card} overflow-hidden`}>
                  <LogList rows={result.rows} highlight={highlightWords(s.ran.q)} onRefine={refine} />
                </div>
              ) : (
                <div className={card}>
                  {!result.table && !s.ran.q && s.ran.range === "all" ? (
                    <NoData router={result.router} onRetry={() => s.search(s.ran)} />
                  ) : (
                    <NoMatches ran={s.ran} onSearch={s.search} />
                  )}
                </div>
              )}
            </>
          )}
        </main>
      </div>
    </>
  );
}
