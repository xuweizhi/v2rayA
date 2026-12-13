// Buefy otherwise reuses a pressed button or checkbox for a different node
// between pointerdown and click. Keep the DOM key out of API payloads.
export function prepareNodeRows(touch, fallbackRevision) {
  const revision = touch.revision || fallbackRevision;
  const keyRows = (rows, source) => {
    for (const row of rows) {
      Object.defineProperty(row, "rowKey", {
        configurable: true,
        value: `${revision}/${row._type}/${source ?? 0}/${row.id}`,
      });
      if (source !== undefined) row.connected = false;
    }
  };
  keyRows(touch.servers, 0);
  keyRows(touch.subscriptions);
  for (const sub of touch.subscriptions) keyRows(sub.servers, sub.sourceID || sub.id);
}
