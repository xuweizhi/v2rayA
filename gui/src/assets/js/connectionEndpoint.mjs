// Access logs use both transport endpoints and full HTTP request URLs.
function endpoint(value) {
  const address = (value || "").trim().replace(/^(?:tcp|udp):(?:\/\/)?/i, "");
  // HTTP inbounds can log the complete request URL, including its path.
  if (/^https?:\/\//i.test(address)) {
    try {
      const url = new URL(address);
      const port = url.port || (url.protocol === "https:" ? "443" : "80");
      return { ...endpoint(url.hostname), port, network: "tcp" };
    } catch {
      return {};
    }
  }
  if (!address || /[\s/@?#\\%]/.test(address)) return {};
  let host = address;
  let port = "";
  if (address.startsWith("[") || address.split(":").length === 2) {
    const parts = /^(\[[^\]]+\]|[^:]+)(?::(\d+))?$/.exec(address);
    if (!parts) return {};
    host = parts[1];
    port = parts[2] || "";
    if (port && (Number(port) < 1 || Number(port) > 65535)) return {};
  }
  const literal = host.includes(":");
  if (literal && !host.startsWith("[")) host = "[" + host + "]";
  try {
    const name = new URL("http://" + host).hostname.replace(/\.$/, "");
    if (!name) return {};
    if (literal) return { ip: name.slice(1, -1), bits: 128, port };
    if (/^\d+\.\d+\.\d+\.\d+$/.test(name)) {
      return name === host ? { ip: name, bits: 32, port } : {};
    }
    return { domain: name, port };
  } catch {
    return {};
  }
}

export function connectionQuery(row) {
  const destination = endpoint(row.dest);
  const source = endpoint(row.source);
  return {
    domain: destination.domain || destination.ip || "",
    ipBits: destination.bits,
    sourceIP: source.ip || "",
    port: destination.port || "",
    network: ["tcp", "udp"].includes(row.network) ? row.network : destination.network || "",
    inbound: row.inbound || "",
    outbound: row.outbound || "",
  };
}
