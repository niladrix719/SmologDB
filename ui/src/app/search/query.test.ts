import assert from "node:assert/strict";
import { test } from "node:test";
import { analysis, buildQuery, byFields, parseBuilt } from "./query.ts";

test("analysis splits at the first | outside quotes, like storage.splitPipe", () => {
  assert.equal(analysis("ERROR"), null);
  assert.equal(analysis(`service:"x | y"`), null);
  assert.equal(analysis("ERROR | count()"), " count()");
  assert.equal(analysis("| count()"), " count()");
  assert.equal(analysis(`"a|b" | count()`), " count()");
  assert.equal(analysis("foo|bar"), "bar");
});

test("byFields reads the by clause", () => {
  const cases: [string, string[]][] = [
    ["count()", []],
    ["count() by service", ["service"]],
    ["count(), avg(duration) by service, level every 1m", ["service", "level"]],
    ["count() every 1m BY service sort count desc", ["service"]], // clauses in any order, any case
    ["count() by service,level", ["service", "level"]],
    [`count() by "svc name", level`, ["svc name", "level"]],
    ["avg(by) by service", ["service"]], // a field named by, inside the parentheses
    ["count() as by by service", ["service"]], // a column named by
    ["count() by by", ["by"]],
  ];
  for (const [a, want] of cases) assert.deepEqual(byFields(a), want, a);
});

test("the builder reads a query and writes the same query back", () => {
  for (const q of [
    "ERROR",
    "",
    "ERROR | count()",
    "| count()",
    "ERROR service:checkout | count(), avg(duration) as d by service, level every 1m sort count desc top 5",
    `| max("resp time") by "svc name" sort "resp time"`,
    "| sum(bytes) every auto",
  ]) {
    const b = parseBuilt(q);
    assert.ok(b, q);
    assert.equal(buildQuery(b), q);
  }
});

test("the builder's form for a query", () => {
  assert.deepEqual(parseBuilt("ERROR | COUNT(), avg(duration) by service SORT count ASC"), {
    search: "ERROR",
    measures: [
      { fn: "count", field: "", as: "" },
      { fn: "avg", field: "duration", as: "" },
    ],
    by: "service",
    every: "",
    sort: "count",
    desc: false,
    top: "",
  });
  // what the form can't show: the query box keeps it
  for (const q of ["| quantile(0.9, d)", "| count() banana", "| count() by", "foo|bar", "| count(", "| count() as"]) {
    assert.equal(parseBuilt(q), null, q);
  }
});

test("the builder writes a query from the form", () => {
  const b = { search: "ERROR ", measures: [{ fn: "avg", field: "", as: "" }], by: " service, ", every: "1m", sort: "", desc: false, top: "" };
  // a half-typed form still makes a query; the router's error says what's missing
  assert.equal(buildQuery(b), "ERROR | avg() by service, every 1m");
  assert.equal(buildQuery({ ...b, measures: [] }), "ERROR "); // a plain search, as typed
});
