import assert from "node:assert/strict";
import test from "node:test";
import {
  editRule,
  entries,
  firstProblem,
  moveTo,
  removeField,
  revealField,
  serialize,
  summarize,
  undoRemoval,
  validationTarget,
  visibleFields,
} from "../src/assets/js/routingRuleEditor.mjs";

const t = (key, data) =>
  key === "routingRules.more" ? "+" + data.count : key.split(".").at(-1);

test("old rules round-trip without view state or enabling network-only matches", () => {
  for (const raw of [
    { outbound: "direct", network: "tcp" },
    { outbound: "direct", network: "tcp", enabled: true },
    {
      outbound: "old-group",
      inboundTag: ["retired"],
      network: "UDP,tcp",
      enabled: false,
    },
    {
      outbound: "block",
      domain: ["foo,bar", "regexp:^a{2,4}$", "dotless:a,b", "keyword:x,y"],
      ip: ["geoip:!cn", "!203.0.113.1"],
      port: "1,3-7",
    },
  ]) {
    const draft = editRule(raw, 1);
    assert.equal(draft.expanded, false);
    draft.expanded = draft.showAll = true;
    assert.equal(visibleFields(draft).length, 6);
    assert.deepEqual(serialize(draft), raw);
    draft.showAll = false;
    assert.deepEqual(serialize(draft), raw);
  }
  const legacy = editRule({ network: "udp", outbound: "direct" }, 2);
  assert.equal(legacy.enabled, false);
  legacy.port = "443";
  assert.equal(serialize(legacy).enabled, false);
  legacy.port = "";
  legacy.enabled = true;
  assert.equal(serialize(legacy).enabled, true);
});

test("domain expressions stay intact, summaries agree with serialization", () => {
  const draft = editRule({ outbound: "proxy" }, 1, true);
  draft.domainText = "full:a.test, full:b.test";
  draft.ipText = "!192.0.2.0/24";
  draft.network = "tcp";
  assert.equal(
    summarize(draft, t),
    "targetDomain (full:a.test or full:b.test) and targetIP !192.0.2.0/24 and network TCP"
  );
  draft.domainText = "regexp:^x{1,3}$\nkeyword:a,b\ndotless:b,c\ngeosite:cn";
  assert.deepEqual(serialize(draft).domain, [
    "regexp:^x{1,3}$",
    "keyword:a,b",
    "dotless:b,c",
    "geosite:cn",
  ]);
  assert.match(summarize(draft, t), /regexp:\^x\{1,3\}\$ \+3/);
  draft.domainText = "full:" + "a".repeat(5000);
  assert.ok(summarize(draft, t).length < 150);
  assert.equal(serialize(draft).domain[0].length, 5005);
  assert.deepEqual(entries("one, two\nthree"), ["one", "two", "three"]);
});

test("new conditions are unique, removable, and recoverable without overwriting new input", () => {
  const draft = editRule({ outbound: "proxy" }, 1, true);
  assert.deepEqual(visibleFields(draft), []);
  revealField(draft, "inboundTag");
  revealField(draft, "inboundTag");
  assert.equal(visibleFields(draft).length, 1);
  draft.inboundTag = ["socks", "old-inbound"];
  removeField(draft, "inboundTag");
  assert.ok(!serialize(draft).inboundTag);
  undoRemoval(draft, "inboundTag");
  assert.deepEqual(serialize(draft).inboundTag, ["socks", "old-inbound"]);
  draft.domainText = "x.test";
  removeField(draft, "domainText");
  draft.domainText = "new.test";
  undoRemoval(draft, "domainText");
  assert.equal(serialize(draft).domain[0], "new.test");
});

test("moving uses a final one-based position and leaves the same draft object in focus", () => {
  const rules = ["A", "B", "C", "D"].map((key) => editRule({}, key));
  const order = () => rules.map((r) => r.key).join("");
  const moved = rules[1];
  moved.expanded = true;
  for (const raw of [
    "",
    " ",
    "2x",
    "+2",
    "2.1",
    "2e0",
    "0",
    "-2",
    5,
    null,
    Infinity,
  ]) {
    assert.equal(moveTo(rules, 1, raw), false);
    assert.equal(order(), "ABCD");
  }
  assert.ok(moveTo(rules, 1, "4"));
  assert.equal(order(), "ACDB");
  assert.equal(rules[3], moved);
  assert.ok(moveTo(rules, 3, 1));
  assert.equal(order(), "BACD");
  assert.ok(moveTo(rules, 0, 1));
  assert.equal(order(), "BACD");
  assert.equal(rules[0].expanded, true);
});

test("validation points to the first invalid rule including disabled rules", () => {
  const complete = { domain: ["demo.test"], outbound: "proxy" };
  assert.equal(firstProblem([complete]), null);
  assert.deepEqual(
    firstProblem([complete, { enabled: false, outbound: "direct" }]),
    { index: 1, field: "add" }
  );
  assert.deepEqual(firstProblem([{ port: "80", outbound: "" }, complete]), {
    index: 0,
    field: "outbound",
  });
  assert.deepEqual(validationTarget('routing rule 3: invalid source "1"'), {
    index: 2,
    field: "sourceText",
  });
  assert.deepEqual(
    validationTarget('routing rule 2: unknown outbound "removed"'),
    { index: 1, field: "outbound" }
  );
  assert.equal(validationTarget("unrelated error"), null);
});
