import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import vue from "@vitejs/plugin-vue2";
import { chromium } from "playwright-core";
import { build } from "vite";

test("custom input in Chromium", async (t) => {
  const [{ output }] = await build({
    configFile: false,
    logLevel: "error",
    plugins: [vue()],
    define: { "process.env.NODE_ENV": JSON.stringify("production") },
    build: {
      write: false,
      lib: {
        entry: fileURLToPath(new URL("input.fixture.js", import.meta.url)),
        formats: ["iife"],
        name: "fixture",
      },
    },
  });
  const browser = await chromium.launch({
    executablePath: process.env.BROWSER_PATH,
  });
  t.after(() => browser.close());

  async function mount(t, props = {}, attrs = {}) {
    const page = await browser.newPage();
    t.after(() => page.close());
    page.setDefaultTimeout(5000);
    await page.addStyleTag({
      path: fileURLToPath(import.meta.resolve("buefy/dist/buefy.css")),
    });
    await page.addScriptTag({ content: output[0].code });
    await page.evaluate(
      ([props, attrs]) => {
        window.field = window.fixture.mount(props, attrs);
      },
      [props, attrs]
    );
    return page;
  }

  await t.test(
    "renders a text input and passes native attributes through",
    async (t) => {
      const page = await mount(t, {}, { placeholder: "Test", readonly: true });
      const input = page.locator(".control.is-clearfix > input.input");
      assert.equal(await input.getAttribute("type"), "text");
      assert.equal(await input.getAttribute("placeholder"), "Test");
      assert.equal(await input.isEditable(), false);
      assert.equal(
        await page.evaluate(() => window.field.$children[0].$options.name),
        "CusBInput"
      );
    }
  );

  await t.test(
    "supports textarea, icons, expanded and loading states",
    async (t) => {
      const page = await mount(t, {
        type: "textarea",
        icon: "magnify",
        expanded: true,
        loading: true,
      });
      const root = page.locator(".control.is-expanded.is-loading");
      assert.equal(await root.locator("textarea.textarea").count(), 1);
      assert.equal(await root.locator(".icon.is-left .mdi-magnify").count(), 1);
    }
  );

  await t.test(
    "emits edits, preserves them on blur and updates the counter",
    async (t) => {
      const page = await mount(t, {
        value: "foo",
        maxlength: 100,
        hasCounter: true,
      });
      const input = page.locator("input");
      const counter = page.locator("small.counter");
      assert.equal(
        await counter.textContent().then((s) => s.trim()),
        "3 / 100"
      );
      await input.fill("edited");
      await input.blur();
      assert.equal(await input.inputValue(), "edited");
      assert.equal(
        await page.evaluate(() => window.field.changes.at(-1)),
        "edited"
      );
      assert.equal(
        await counter.textContent().then((s) => s.trim()),
        "6 / 100"
      );
      await page.evaluate(() => {
        window.field.props.hasCounter = false;
      });
      assert.equal(await counter.count(), 0);
    }
  );

  await t.test(
    "updates the model and toggles password visibility without losing focus",
    async (t) => {
      const page = await mount(t, {
        type: "password",
        value: "one",
        passwordReveal: true,
      });
      const input = page.locator("input");
      assert.equal(await input.getAttribute("type"), "password");
      await page.evaluate(() => {
        window.field.props.value = "two";
      });
      for (const type of ["text", "password"]) {
        await page.locator(".icon.is-clickable").click();
        assert.equal(await input.getAttribute("type"), type);
        assert.equal(await input.inputValue(), "two");
        assert.equal(
          await input.evaluate((el) => document.activeElement === el),
          true
        );
      }
    }
  );

  await t.test("tracks the validation status of its field", async (t) => {
    const page = await mount(t);
    for (const [status, icon] of Object.entries({
      success: "check",
      danger: "alert-circle-outline",
      info: "information",
      warning: "alert",
    })) {
      await page.evaluate((status) => {
        window.field.newType = "is-" + status;
      }, status);
      assert.equal(
        await page.locator(".icon.is-right .mdi-" + icon).count(),
        1
      );
    }
  });
});
