import test from "node:test";
import assert from "node:assert/strict";
import {
  entries,
  members,
  operators,
  references,
  diagnose,
  typesFor,
  sampleFor,
  compileProblem,
} from "./expression.ts";

const scope = {
  vars: [
    { Path: "amount", Type: "int", Status: "available", Sources: ["Process"] },
    {
      Path: "customer",
      Type: "object",
      Status: "available",
      Sources: ["Process"],
    },
    {
      Path: "customer.id",
      Type: "string",
      Status: "available",
      Sources: ["Process"],
    },
    {
      Path: "customer.score",
      Type: "int",
      Status: "available",
      Sources: ["Check"],
    },
    {
      Path: "payment",
      Type: "object",
      Status: "available",
      Sources: ["Process"],
    },
    {
      Path: "payment.status",
      Type: "string",
      Status: "later",
      Sources: ["Pay"],
    },
    { Path: "discount", Type: "int", Status: "partial", Sources: ["Discount"] },
  ],
  sample: { amount: 25000000, customer: { id: "C1", name: "An" }, extra: true },
  simulated: { customer: { score: 92 } },
  labels: { Check: "CheckCustomer", Pay: "Payment" },
};
const all = entries(scope);

test("lists variables and object members by availability", () => {
  assert.deepEqual(
    members(all, "").map((e) => e.path),
    ["amount", "customer", "payment", "extra", "discount"],
  );
  assert.deepEqual(
    members(all, "customer").map((e) => [e.path, e.source]),
    [
      ["customer.id", "Process"],
      ["customer.score", "CheckCustomer"],
      ["customer.name", "Process Input"],
    ],
  );
});

test("suggests operators by type and language", () => {
  assert.equal(operators("int", "cel").length, 6);
  assert.deepEqual(
    operators("int", "feel").map((o) => o.label),
    [">", ">=", "<", "<=", "=", "!="],
  );
  for (const type of ["string", "bool"])
    assert.deepEqual(
      operators(type, "feel").map((o) => o.label),
      ["=", "!="],
    );
  assert.ok(operators("string", "cel").some((o) => o.label === "startsWith"));
});

test("finds references outside strings, methods and macros", () => {
  assert.deepEqual(
    references(
      'customer.id.startsWith("amount") && items.all(x, x > 0) && amount >= 1',
    ).map((r) => r.path),
    ["customer.id", "items", "amount"],
  );
});

test("diagnoses availability at the selected step", () => {
  const msg = (src, mode = "condition") =>
    diagnose(src, mode, all, [["tier", "string"]]).map(
      (p) => p.severity + " " + p.message,
    );
  assert.deepEqual(msg("amount > 10000000 && customer.score > 50"), []);
  assert.match(
    msg("payment.status == 'ok'")[0],
    /^error .*Payment, which has not run/,
  );
  assert.match(
    msg("customer.unknown == ''")[0],
    /^warning customer.unknown is not declared/,
  );
  assert.match(msg("amount.x > 1")[0], /^error amount is int, not an object/);
  assert.match(
    msg("discount > 0")[0],
    /^warning discount is only set on some paths/,
  );
  assert.match(msg("nothing > 0")[0], /^error nothing is not declared/);
  assert.match(
    msg("extra")[0],
    /^warning extra exists only in Input variables/,
  );
  assert.deepEqual(msg("= customer.id", "path"), []);
  assert.deepEqual(msg("= ", "path"), []);
  assert.match(msg("customer..id", "path")[0], /Expected a variable path/);
  assert.match(msg("= amount", "assignee")[0], /Assignee must be a string/);
  assert.deepEqual(msg("alice", "assignee"), []);
  assert.deepEqual(msg("tier", "result"), []);
  assert.match(msg("rating", "result")[0], /not a declared result/);
  assert.match(msg("extra", "target")[0], /Declare extra/);
});

test("builds evaluation input from sample and simulated values", () => {
  assert.deepEqual(typesFor(all), {
    amount: "int",
    customer: "object",
    payment: "object",
    discount: "int",
    extra: "bool",
  });
  const { vars, rows } = sampleFor(
    scope,
    "amount > 1 && customer.score > 2 && discount > 0",
  );
  assert.deepEqual(vars.customer, { id: "C1", name: "An", score: 92 });
  assert.deepEqual(
    rows.map((r) => [r.path, r.value, r.source]),
    [
      ["amount", 25000000, "Process Input"],
      ["customer.score", 92, "Simulated · CheckCustomer"],
      ["discount", undefined, "No sample value"],
    ],
  );
});

test("maps CEL compile positions", () => {
  assert.deepEqual(
    compileProblem(
      "a > 1 &&\n  missing > 2",
      "ERROR: <input>:2:3: undeclared reference to 'missing'\n | ...",
    ),
    {
      from: 11,
      to: 18,
      severity: "error",
      message: "undeclared reference to 'missing'",
    },
  );
});

test("checks FEEL expressions in mappings and decimal operators", () => {
  assert.deepEqual(diagnose("= amount * 2 + customer.score", "path", all), []);
  assert.deepEqual(
    diagnose('= if payment.status = "ok" then amount else 0', "path", all).map(
      (p) => p.severity,
    ),
    ["error"],
  );
  assert.deepEqual(
    diagnose("= for amount in list return amount.x", "path", all),
    [],
  );
  assert.deepEqual(
    diagnose('= date and time("2026-01-01T00:00:00Z")', "path", all),
    [],
  );
  assert.ok(diagnose("= amount.", "path", all).length <= 1);
  assert.equal(operators("number", "feel").length, 6);
});
