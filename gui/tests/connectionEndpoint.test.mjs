import assert from "node:assert/strict";
import test from "node:test";
import { connectionQuery } from "../src/assets/js/connectionEndpoint.mjs";

test("HTTP access logs include the entire URL while SOCKS logs use host:port", () => {
  for (const [dest, network, port] of [
    ["http://video.example/path?q=123", "http", "80"],
    ["https://video.example:8443/path", "https", "8443"],
    ["tcp:video.example:443", "tcp", "443"],
  ]) {
    const q = connectionQuery({dest, source: "tcp:192.0.2.8:32000", network});
    assert.equal(q.domain, "video.example");
    assert.equal(q.port, port);
    assert.equal(q.network, "tcp");
    assert.equal(q.sourceIP, "192.0.2.8");
  }
});

test("single IPv4 and IPv6 destinations retain their family for exact CIDRs", () => {
  const v6 = connectionQuery({dest: "udp:[2001:db8::5]:53", source: "[::1]:54002", network: "udp"});
  assert.equal(v6.domain, "2001:db8::5");
  assert.equal(v6.ipBits, 128);
  assert.equal(v6.sourceIP, "::1");
  assert.equal(v6.port, "53");
  const v4 = connectionQuery({dest: "http://192.0.2.1:80/", network: "http"});
  assert.equal(v4.domain, "192.0.2.1");
  assert.equal(v4.ipBits, 32);
});

test("invalid or absent connection fields are not offered as rule conditions", () => {
  for (const dest of ["", "udp:[::1]:65536", "tcp:192.0.2.1:0", "unix:/run/socket", "tcp:127.1:53"]) {
    const q = connectionQuery({dest, source: "unknown", network: "unexpected"});
    assert.equal(q.domain, "");
    assert.equal(q.sourceIP, "");
    assert.equal(q.network, "");
  }
});
