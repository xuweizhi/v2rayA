import assert from "node:assert/strict";
import test from "node:test";
import {
  changedSettings,
  readSettingsForm,
} from "../src/assets/js/settingChanges.mjs";

test("browser appearance and fields owned by other editors do not submit proxy settings", () => {
  const form = { mux: 8, routeOnly: false, fontPreset: "system", fontSize: 14 };
  const initial = readSettingsForm(form);
  Object.assign(form, {
    fontPreset: "serif",
    fontSize: 16,
    theme: "dark",
    dnsCacheSize: 2048,
  });
  assert.deepEqual(changedSettings(initial, readSettingsForm(form)), {});
});

test("numeric form strings and reverted edits are unchanged", () => {
  const form = {
    mux: 8,
    pacAutoUpdateIntervalHour: 24,
    subscriptionAutoUpdateIntervalHour: 6,
  };
  const initial = readSettingsForm(form);
  Object.assign(form, {
    mux: "16",
    pacAutoUpdateIntervalHour: "24",
    subscriptionAutoUpdateIntervalHour: "6",
  });
  assert.deepEqual(changedSettings(initial, readSettingsForm(form)), {
    mux: 16,
  });
  form.mux = "8";
  assert.deepEqual(changedSettings(initial, readSettingsForm(form)), {});
});

test("late interface discovery does not count as a bypass edit", () => {
  const form = { tunBypassInterfacesComputed: "veth*,eth0,eth0" };
  const initial = readSettingsForm(form);
  form.tunBypassInterfacesComputed = "eth0, veth*";
  assert.deepEqual(changedSettings(initial, readSettingsForm(form)), {});
  form.tunBypassInterfacesComputed = "";
  assert.deepEqual(changedSettings(initial, readSettingsForm(form)), {
    tunBypassInterfaces: "",
  });
});

test("only intentional edits override a fresh response from another settings tab", () => {
  const form = { novice: true, routeOnly: false, logLevel: "info" };
  const initial = readSettingsForm(form);
  form.novice = false;
  const changes = changedSettings(initial, readSettingsForm(form));
  const latest = {
    novice: true,
    routeOnly: true,
    logLevel: "warning",
    dnsCacheSize: 4096,
  };
  assert.deepEqual({ ...latest, ...changes }, { ...latest, novice: false });
});
