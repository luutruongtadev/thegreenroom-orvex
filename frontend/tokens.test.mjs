import test from "node:test";
import assert from "node:assert/strict";
import { aggregate } from "./types.ts";

test("counts every token including multiple tokens at the same node", () => {
  assert.deepEqual(aggregate([]), []);
  assert.deepEqual(
    aggregate([
      { ID: "1", NodeID: "Manager", Status: "human" },
      { ID: "2", NodeID: "Payment", Status: "job" },
      { ID: "3", NodeID: "Payment", Status: "incident" },
    ]),
    [
      { NodeID: "Manager", Active: 1, Incidents: 0 },
      { NodeID: "Payment", Active: 2, Incidents: 1 },
    ],
  );
});
