// Only translate bounded server states. Older versions report just a reason.
const stages = [
  "build",
  "preflight",
  "commit",
  "start",
  "ready",
  "stop",
  "rollback",
];
const states = {
  data: ["unchanged", "committed", "restored", "unknown"],
  core: ["unchanged", "running", "restored", "stopped", "paused", "unknown"],
};

export function needsReview(source) {
  return (
    ["rollback", "stop"].includes(source.failedAt) ||
    source.dataState === "unknown" ||
    source.coreState === "unknown"
  );
}

export function publicationKeys(source) {
  const keys = [];
  if (source.state === "succeeded") {
    if (["save", "replace", "start", "stop"].includes(source.action))
      keys.push("action_" + source.action);
    return keys;
  }
  if (!stages.includes(source.failedAt)) return keys;
  keys.push("stage_" + source.failedAt);
  for (const [type, values] of Object.entries(states)) {
    const value = source[type + "State"];
    if (values.includes(value)) keys.push(type + "_" + value);
  }
  return keys;
}
