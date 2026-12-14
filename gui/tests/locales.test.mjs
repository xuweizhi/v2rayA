import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { join } from "node:path";
import test from "node:test";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const dir = join(src, "locales");

async function load(file) {
  const data = readFileSync(join(dir, file)).toString("base64");
  const { default: dictionary } = await import(
    "data:text/javascript;base64," + data
  );
  return dictionary;
}

// Include array elements and dynamic keys that a scan of $t() cannot see.
function shape(value, key = "", result = {}) {
  if (typeof value === "string") {
    result[key] = (value.match(/\{[\w.-]+\}/g) || []).sort();
  } else {
    result[key] = Array.isArray(value) ? "array" : "object";
    for (const [name, item] of Object.entries(value)) {
      shape(item, key ? key + "." + name : name, result);
    }
  }
  return result;
}

const reference = shape(await load("en.js"));
for (const file of readdirSync(dir)) {
  if (!file.endsWith(".js") || ["index.js", "en.js"].includes(file)) continue;
  test(file + " has the same keys and placeholders as English", async () => {
    assert.deepEqual(shape(await load(file)), reference);
  });
}

test("literal translation keys used in the UI exist", () => {
  const calls = /(?:\$t|i18n\.t)\(\s*(['"])([\w.-]+)\1\s*(?=[),])/g;
  for (const file of readdirSync(src, { recursive: true })) {
    if (!/\.(?:[mc]?js|vue)$/.test(file)) continue;
    const text = readFileSync(join(src, file), "utf8");
    for (const [, , key] of text.matchAll(calls)) {
      assert.ok(Object.hasOwn(reference, key), file + " uses " + key);
    }
  }
});
