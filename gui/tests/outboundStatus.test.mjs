import assert from "node:assert/strict";
import test from "node:test";
import { applyObservation } from "../src/assets/js/outboundStatus.mjs";

test("only the current least-ping group can select a live member", () => {
  const rows = [1, 2].map(id => ({ which: { id, _type: "server", outbound: "hk" }, info: {} }));
  const body = { outboundName: "hk", outboundStatus: rows.map((r, i) => ({
    which: r.which, alive: !!i, delay: 10 + i
  })) };
  applyObservation(rows, "hk", "leastping", body);
  assert.deepEqual(rows.map(r => r.selected), [false, true]);
  for (const strategy of ["roundRobin", "random"]) {
    applyObservation(rows, "hk", strategy, body);
    assert.ok(rows.every(r => !r.selected && r.info.delay === null));
  }
  applyObservation(rows, "hk", "leastping", { ...body, outboundName: "other" });
  assert.ok(rows.every(r => !r.selected));
});
