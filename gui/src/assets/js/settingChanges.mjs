// Only include controls owned by the main settings dialog. Browser appearance
// and settings managed by separate editors must never be sent from a stale form.
export function readSettingsForm(form) {
  return {
    novice: form.novice,
    proxyModeWhenSubscribe: form.proxyModeWhenSubscribe,
    pacAutoUpdateMode: form.pacAutoUpdateMode,
    pacAutoUpdateIntervalHour:
      parseInt(form.pacAutoUpdateIntervalHour, 10) || 0,
    subscriptionAutoUpdateMode: form.subscriptionAutoUpdateMode,
    subscriptionAutoUpdateIntervalHour:
      parseInt(form.subscriptionAutoUpdateIntervalHour, 10) || 0,
    pacMode: form.pacMode,
    tcpFastOpen: form.tcpFastOpen,
    logLevel: form.logLevel,
    inboundSniffing: form.inboundSniffing,
    muxOn: form.muxOn,
    mux: parseInt(form.mux, 10) || 8,
    transparent: form.transparent,
    transparentType: form.transparentType,
    ipforward: form.ipforward,
    portSharing: form.portSharing,
    routeOnly: form.routeOnly,
    // An older server may not expose either policy.
    ...(form.transparentRouteOnly != null && {
      transparentRouteOnly: form.transparentRouteOnly,
    }),
    ...(typeof form.preserveResolvConf === "boolean" && {
      preserveResolvConf: form.preserveResolvConf,
    }),
    tproxyExcludedInterfaces: form.tproxyExcludedInterfaces,
    tunAutoRoute: form.tunAutoRoute,
    tunBypassInterfaces: form.tunBypassInterfacesComputed,
    tunRouteShellType: form.tunRouteShellType,
    tunRouteShellPath: form.tunRouteShellPath,
    tunSetupScript: form.tunSetupScript,
    tunTeardownScript: form.tunTeardownScript,
    tunProcessBackend: form.tunProcessBackend,
    tunExcludeProcesses: form.tunExcludeProcesses,
  };
}

// Network discovery separates known interfaces from custom patterns and may
// reorder them without a user edit. The list represents a set of bypasses.
function bypassKey(value) {
  const entries = (value || "")
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
  return [...new Set(entries)].sort().join(",");
}

export function changedSettings(initial, current) {
  const changes = {};
  for (const [key, value] of Object.entries(current)) {
    if (value === initial[key]) continue;
    if (
      key === "tunBypassInterfaces" &&
      bypassKey(value) === bypassKey(initial[key])
    )
      continue;
    changes[key] = value;
  }
  return changes;
}

export function transparentPolicy(form) {
  const { transparentType: mode, transparentRouteOnly: choice } = form;
  const supported =
    (form.os === "linux" && ["redirect", "tproxy"].includes(mode)) ||
    (mode === "tun" && form.tinytunSupported);
  if (
    !supported ||
    form.lite ||
    form.novice ||
    form.transparent === "close" ||
    !["inherit", "routeOnly", "override"].includes(choice)
  )
    return null;
  if (form.inboundSniffing === "disable") return "disabled";
  if (choice === "inherit") return form.routeOnly ? "routeOnly" : "override";
  return choice;
}

export function resolverWarning(status) {
  return [
    "recoveryFailed",
    "takeoverFailed",
    "listenerUnavailable",
    "busy",
  ].includes(status);
}
