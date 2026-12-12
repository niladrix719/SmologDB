import assert from "node:assert/strict";
import { test } from "node:test";
import { runQuery } from "./run.ts";

// The limit runQuery sends to the router's /select, which answers with nothing.
async function selectLimit(q: string, limit: number) {
  const asked: URL[] = [];
  await runQuery({ q, range: "24h", limit }, "http://router", async (url) => {
    asked.push(new URL(url));
    return new Response("");
  });
  return asked.find((u) => u.pathname === "/select")?.searchParams.get("limit");
}

test("the Rows setting limits log lines, not the groups of a | query", async () => {
  assert.equal(await selectLimit("ERROR", 200), "200");
  assert.equal(await selectLimit("ERROR | count() by service every auto", 200), "10000");
});
