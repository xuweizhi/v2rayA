// Apply one complete snapshot. The same node can belong to several groups.
export function applyObservation(rows, outbound, strategy, body) {
  if (body?.outboundName !== outbound || !Array.isArray(body.outboundStatus)) return;
  const key = w => JSON.stringify([w._type, w.sub, w.id]);
  const byNode = new Map();
  if (strategy === "leastping") {
    for (const status of body.outboundStatus) {
      if (status.which && (!status.which.outbound || status.which.outbound === outbound)) {
        byNode.set(key(status.which), status);
      }
    }
  }
  let best;
  for (const row of rows) {
    const current = byNode.get(key(row.which));
    for (const field of ["alive", "delay", "last_seen_time", "last_try_time", "outbound_tag"]) {
      row.info[field] = current?.[field] ?? null;
    }
    row.selected = false;
    if (current?.alive && current.delay > 0 && current.delay < (best?.info.delay ?? 99999)) {
      best = row;
    }
  }
  if (best) best.selected = true;
}
