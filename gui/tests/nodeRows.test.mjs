import assert from "node:assert/strict";
import test from "node:test";
import { prepareNodeRows } from "../src/assets/js/nodeRows.mjs";

function overview(revision, request = 1) {
  const touch = {
    revision,
    servers: [{ id: 1, _type: "server" }],
    subscriptions: [1, 2].map(id => ({
      id, sourceID: id + 3, _type: "subscription",
      servers: [{ id: 1, _type: "subscriptionServer" }],
    })),
  };
  prepareNodeRows(touch, request);
  return touch;
}

test("a refreshed row cannot inherit a pending click from a different list or source", () => {
  const keys = t => [...t.servers, ...t.subscriptions, ...t.subscriptions.flatMap(s => s.servers)]
    .map(row => row.rowKey);
  const before = keys(overview("first"));
  assert.equal(new Set(before).size, 5);
  assert.deepEqual(keys(overview("first", 2)), before);
  assert.ok(keys(overview("reordered")).every(key => !before.includes(key)));
  assert.notDeepEqual(keys(overview("", 1)), keys(overview("", 2)));
});

test("DOM keys stay out of edit payloads, and only server rows have connection flags", () => {
  const touch = overview("first");
  assert.equal(touch.servers[0].connected, false);
  assert.equal(touch.subscriptions[0].servers[0].connected, false);
  assert.ok(!("connected" in touch.subscriptions[0]));
  assert.ok(!("rowKey" in { ...touch.subscriptions[0] }));
  assert.ok(!JSON.stringify(touch).includes("rowKey"));
});
