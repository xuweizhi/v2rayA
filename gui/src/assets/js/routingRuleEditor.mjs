export const fields = [
  {
    key: "domainText",
    wire: "domain",
    label: "routingRules.targetDomain",
    editor: "routingRules.domains",
  },
  {
    key: "ipText",
    wire: "ip",
    label: "routingRules.targetIP",
    editor: "routingRules.ips",
  },
  {
    key: "sourceText",
    wire: "source",
    label: "routingRules.sourceIP",
    editor: "routingRules.sources",
  },
  { key: "inboundTag", wire: "inboundTag", label: "detectRule.inbound" },
  { key: "port", wire: "port", label: "detectRule.port" },
  { key: "network", wire: "network", label: "detectRule.network" },
];

export function entries(text, original = []) {
  if (text === original.join("\n")) return original;
  return text
    .split("\n")
    .flatMap((line) =>
      /^(regexp|dotless|keyword):/.test(line.trim()) ? [line] : line.split(",")
    )
    .map((s) => s.trim())
    .filter(Boolean);
}

function onlyNetwork(r) {
  return (
    !!r.network &&
    !r.port &&
    !r.domain?.length &&
    !r.ip?.length &&
    !r.source?.length &&
    !r.inboundTag?.length
  );
}

export function editRule(r, key, expanded = false) {
  const legacyNetwork = r.enabled == null && onlyNetwork(r);
  return {
    key,
    legacyNetwork,
    enabled: r.enabled ?? !legacyNetwork,
    outbound: r.outbound ?? "proxy",
    domainText: (r.domain || []).join("\n"),
    ipText: (r.ip || []).join("\n"),
    sourceText: (r.source || []).join("\n"),
    inboundTag: [...(r.inboundTag || [])],
    port: r.port || "",
    network: r.network || "",
    originalEnabled: r.enabled,
    originalOutbound: r.outbound,
    originalTags: r.inboundTag || [],
    originalDomains: r.domain || [],
    expanded,
    showAll: false,
    visibleFields: fields
      .filter(({ wire }) => r[wire]?.length)
      .map(({ key }) => key),
    removed: {},
    position: "",
    invalidPosition: false,
  };
}

export function visibleFields(rule) {
  return fields.filter(
    ({ key }) =>
      rule.showAll || rule.visibleFields.includes(key) || rule[key].length
  );
}

export function revealField(rule, key) {
  rule.expanded = true;
  if (!rule.visibleFields.includes(key)) rule.visibleFields.push(key);
}

export function removeField(rule, key) {
  if (rule[key].length) {
    rule.removed = { ...rule.removed, [key]: rule[key] };
    rule[key] = key === "inboundTag" ? [] : "";
  }
  rule.showAll = false;
  rule.visibleFields = rule.visibleFields.filter((k) => k !== key);
}

export function undoRemoval(rule, key) {
  if (rule[key].length || !rule.removed[key]) return;
  const { [key]: previous, ...remaining } = rule.removed;
  rule[key] = previous;
  rule.removed = remaining;
  revealField(rule, key);
}

export function serialize(rule) {
  const item = { outbound: rule.outbound };
  const domain = entries(rule.domainText, rule.originalDomains),
    ip = entries(rule.ipText),
    source = entries(rule.sourceText);
  if (domain.length) item.domain = domain;
  if (ip.length) item.ip = ip;
  if (source.length) item.source = source;
  if (rule.inboundTag.length) item.inboundTag = [...rule.inboundTag];
  if (rule.port.trim()) item.port = rule.port.trim();
  if (rule.network) item.network = rule.network;
  if (
    rule.originalEnabled != null ||
    (!rule.enabled && !(rule.legacyNetwork && onlyNetwork(item))) ||
    (rule.enabled && onlyNetwork(item))
  )
    item.enabled = rule.enabled;
  return item;
}

// A summary describes the draft. Do not call rule detection or resolve names.
export function summarize(rule, t, rtl = false) {
  const item = serialize(rule);
  const parts = [];
  // Isolate code and punctuation from adjacent right-to-left labels.
  const literal = (value) => (rtl ? "\u2066" + value + "\u2069" : value);
  for (const { wire, label } of fields) {
    if (!item[wire]) continue;
    const list = Array.isArray(item[wire]) ? item[wire] : [item[wire]];
    const alternatives =
      wire === "domain" &&
      list.length === 2 &&
      list.every((value) => /^(?:(?:full|domain):)?[^:,\s]+$/.test(value)) &&
      list.join("").length <= 72;
    const first = list[0];
    const preview =
      first.length > 72 ? Array.from(first).slice(0, 69).join("") + "…" : first;
    let value = literal(wire === "network" ? first.toUpperCase() : preview);
    if (alternatives)
      value =
        "(" + list.map(literal).join(" " + t("routingRules.or") + " ") + ")";
    else if (list.length > 1)
      value += " " + t("routingRules.more", { count: list.length - 1 });
    parts.push(t(label) + " " + value);
  }
  return (
    parts.join(" " + t("routingRules.and") + " ") ||
    t("routingRules.noConditions")
  );
}

export function firstProblem(items) {
  for (const [index, item] of items.entries()) {
    if (!item.outbound?.trim()) return { index, field: "outbound" };
    if (!fields.some(({ wire }) => item[wire]?.length))
      return { index, field: "add" };
  }
  return null;
}

// Server validation messages use the final one-based rule number.
export function validationTarget(message) {
  const match = /^routing rule (\d+): (?:invalid |unknown )?(\w+)/.exec(
    message
  );
  if (!match) return null;
  const wire = match[2];
  const field =
    wire === "outbound" ? wire : fields.find((f) => f.wire === wire)?.key;
  return { index: Number(match[1]) - 1, field: field || "add" };
}

export function moveTo(rules, index, raw) {
  const text = String(raw).trim();
  const target = Number(text) - 1;
  if (
    !/^\d+$/.test(text) ||
    target < 0 ||
    target >= rules.length ||
    !rules[index]
  )
    return false;
  if (index !== target) {
    const [item] = rules.splice(index, 1);
    rules.splice(target, 0, item);
  }
  return true;
}
