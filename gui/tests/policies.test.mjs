import assert from "node:assert/strict";
import test from "node:test";
import {
  readSettingsForm,
  changedSettings,
  transparentPolicy,
  resolverWarning,
} from "../src/assets/js/settingChanges.mjs";
import {
  needsReview,
  publicationKeys,
} from "../src/assets/js/subscriptionPublication.mjs";

test("old settings and hidden controls do not reset saved policies", () => {
  const form = { transparentRouteOnly: null, preserveResolvConf: null };
  const old = readSettingsForm(form);
  assert.ok(!Object.hasOwn(old, "transparentRouteOnly"));
  assert.ok(!Object.hasOwn(old, "preserveResolvConf"));
  Object.assign(form, {
    transparentRouteOnly: "routeOnly",
    preserveResolvConf: true,
  });
  const initial = readSettingsForm(form);
  form.novice = true;
  assert.deepEqual(changedSettings(initial, readSettingsForm(form)), {
    novice: true,
  });
  Object.assign(form, {
    novice: undefined,
    transparentRouteOnly: "inherit",
    preserveResolvConf: false,
  });
  assert.deepEqual(changedSettings(initial, readSettingsForm(form)), {
    transparentRouteOnly: "inherit",
    preserveResolvConf: false,
  });
});

test("transparent policy reports only the active mode and obeys global off", () => {
  const form = {
    os: "linux",
    transparentType: "redirect",
    transparent: "followRule",
    routeOnly: true,
    inboundSniffing: "http,tls",
    transparentRouteOnly: "inherit",
  };
  for (const mode of ["redirect", "tproxy", "tun"]) {
    const active = { ...form, transparentType: mode, tinytunSupported: true };
    assert.equal(transparentPolicy(active), "routeOnly");
    assert.equal(
      transparentPolicy({ ...active, routeOnly: false }),
      "override"
    );
    assert.equal(
      transparentPolicy({ ...active, transparentRouteOnly: "override" }),
      "override"
    );
    assert.equal(
      transparentPolicy({
        ...active,
        transparentRouteOnly: "override",
        inboundSniffing: "disable",
      }),
      "disabled"
    );
    for (const hidden of [
      { lite: true },
      { novice: true },
      { transparent: "close" },
      { transparentType: "system_proxy" },
      { transparentType: "tun", tinytunSupported: false },
      { transparentRouteOnly: null },
    ])
      assert.equal(transparentPolicy({ ...active, ...hidden }), null);
  }
  assert.ok(resolverWarning("takeoverFailed"));
  assert.ok(resolverWarning("busy"));
  assert.ok(resolverWarning("recoveryFailed"));
  assert.ok(resolverWarning("listenerUnavailable"));
  assert.ok(!resolverWarning("released"));
});

test("publication reports the failed stage and both states without claiming the candidate ran", () => {
  const failure = {
    state: "failed",
    action: "replace",
    failedAt: "preflight",
    dataState: "unchanged",
    coreState: "unchanged",
  };
  assert.deepEqual(publicationKeys(failure), [
    "stage_preflight",
    "data_unchanged",
    "core_unchanged",
  ]);
  assert.ok(!needsReview(failure));
  const rollback = {
    ...failure,
    failedAt: "rollback",
    dataState: "restored",
    coreState: "stopped",
  };
  assert.ok(needsReview(rollback));
  assert.deepEqual(publicationKeys(rollback), [
    "stage_rollback",
    "data_restored",
    "core_stopped",
  ]);
  assert.ok(needsReview({ ...failure, coreState: "unknown" }));
  assert.deepEqual(
    publicationKeys({ state: "failed", reason: "publish_failed" }),
    []
  );
  assert.deepEqual(publicationKeys({ ...failure, failedAt: "unexpected" }), []);
  assert.deepEqual(publicationKeys({ state: "succeeded", action: "save" }), [
    "action_save",
  ]);
});
