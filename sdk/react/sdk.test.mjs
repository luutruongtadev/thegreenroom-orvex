import { test } from "node:test";
import assert from "node:assert/strict";
import { embedPath } from "./dist/index.js";

test("only supported same-origin URLs", () => {
  const id = "b".repeat(32);
  assert.equal(embedPath("/", "acme", id), "/?tenant=acme&embedded=1&id=" + id);
  assert.throws(() => embedPath("//host", "acme"));
  assert.throws(() => embedPath("/inbox", "acme&other"));
  assert.throws(() => embedPath("/", "acme", "foo"));
});
