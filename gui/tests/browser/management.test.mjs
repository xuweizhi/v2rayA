import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { chromium } from "playwright-core";

const service = process.env.V2RAYA_TEST_SERVICE;
const core = process.env.V2RAYA_TEST_CORE;
const nodeLink = (name) =>
  "vless://00000000-0000-0000-0000-000000000001@" +
  name +
  ".example:443#" +
  name;

async function start(t) {
  const dir = await mkdtemp(join(tmpdir(), "v2raya-ui-"));
  const listener = createServer().listen(0, "127.0.0.1");
  await once(listener, "listening");
  const address = "127.0.0.1:" + listener.address().port;
  const url = "http://" + address;
  // No real rule lists or network access are needed to edit a stopped service.
  for (const file of ["geoip.dat", "geosite.dat", "LoyalsoldierSite.dat"]) {
    await writeFile(join(dir, file), Buffer.from([0x0a, 0]));
  }
  listener.close();
  await once(listener, "close");
  const proc = spawn(
    service,
    [
      "--lite",
      "--config",
      dir,
      "--address",
      address,
      "--v2ray-assetsdir",
      dir,
      "--v2ray-bin",
      core,
      ...(process.env.V2RAYA_TEST_WEB
        ? ["--webdir", process.env.V2RAYA_TEST_WEB]
        : []),
    ],
    {
      cwd: dir,
      env: { HOME: dir, XDG_RUNTIME_DIR: dir, PATH: process.env.PATH },
      stdio: "ignore",
    }
  );
  t.after(async () => {
    if (proc.exitCode === null && proc.signalCode === null && proc.kill()) {
      const kill = setTimeout(() => proc.kill("SIGKILL"), 5000);
      try {
        await once(proc, "exit");
      } finally {
        clearTimeout(kill);
      }
    }
    await rm(dir, { recursive: true, force: true });
  });
  await once(proc, "spawn");
  const deadline = Date.now() + 15000;
  for (;;) {
    assert.equal(proc.exitCode, null, "test service exited during startup");
    try {
      if ((await fetch(url + "/api/version")).ok) break;
    } catch (error) {
      if (Date.now() >= deadline) throw error;
    }
    assert.ok(Date.now() < deadline, "service failed to start");
    await delay(50);
  }
  return { dir, url };
}

async function submit(page, button, method, path) {
  const [response] = await Promise.all([
    page.waitForResponse(
      (r) => r.request().method() === method && r.url().endsWith("/api/" + path)
    ),
    button.click(),
  ]);
  return response.json();
}

test(
  "management UI with a disposable service and embedded web files",
  {
    skip:
      !service || !core
        ? "set V2RAYA_TEST_SERVICE and V2RAYA_TEST_CORE to run"
        : false,
  },
  async (t) => {
    const { DatabaseSync } = await import("node:sqlite");
    const { dir, url } = await start(t);
    let token = "";
    async function api(path, body, method = body ? "POST" : "GET") {
      const res = await fetch(url + "/api/" + path, {
        method,
        body: JSON.stringify(body),
        headers: { "Content-Type": "application/json", Authorization: token },
      });
      const result = await res.json();
      assert.equal(result.code, "SUCCESS", result.message);
      return result.data;
    }
    token = (
      await api("account", {
        username: "testuser",
        password: randomBytes(12).toString("hex"),
      })
    ).token;
    for (const name of ["unavailable", "alpha", "beta"])
      await api("import", { url: nodeLink(name) });
    const database = new DatabaseSync(join(dir, "v2raya.db"));
    try {
      database.exec(
        "UPDATE servers SET config_json=json_set(config_json,'$.serverObj.protocol','missing-plugin') WHERE type='server' AND sort=0"
      );
    } finally {
      database.close();
    }

    const browser = await chromium.launch({
      executablePath: process.env.BROWSER_PATH,
    });
    t.after(() => browser.close());
    async function open(t) {
      const page = await browser.newPage({
        locale: "zh-CN",
        viewport: { width: 1480, height: 950 },
      });
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      t.after(async () => {
        await page.close();
        assert.deepEqual(errors, []);
      });
      page.setDefaultTimeout(15000);
      await page.addInitScript((token) => {
        localStorage.backendAddress = "";
        localStorage.token = token;
        localStorage._lang ||= "zh";
      }, token);
      await page.goto(url);
      await page.getByText("SERVER", { exact: true }).click();
      await page.getByText("alpha", { exact: true }).waitFor();
      return page;
    }
    const names = async () =>
      (await api("touch")).touch.servers.map((s) => s.name);

    await t.test(
      "editing and deleting after an unavailable row preserve the other rows",
      async (t) => {
        const page = await open(t);
        const row = (name) =>
          page
            .getByRole("row")
            .filter({ has: page.getByText(name, { exact: true }) });
        let release;
        const hold = new Promise((resolve) => {
          release = resolve;
        });
        await page.route("**/api/sharingAddress?*", async (route) => {
          await hold;
          await route.continue();
        });
        await row("beta")
          .locator("button")
          .filter({ has: page.locator(".mdi-pencil-outline") })
          .click();
        const modal = page.locator(".modal-card:visible");
        try {
          await modal.locator("progress").waitFor();
          assert.equal(await modal.locator("input:visible").count(), 0);
        } finally {
          release();
        }
        const name = modal.locator("input:visible").first();
        assert.equal(await name.inputValue(), "beta");
        await name.fill("edited");
        assert.equal(
          (
            await submit(
              page,
              modal.locator("footer button.is-primary"),
              "POST",
              "import"
            )
          ).code,
          "SUCCESS"
        );
        assert.deepEqual(await names(), ["[unavailable]", "alpha", "edited"]);
        await row("edited").locator("label.checkbox").click();
        await page.getByRole("button", { name: "删除" }).click();
        const confirm = page
          .locator(".dialog")
          .getByRole("button", { name: "删除" });
        assert.equal(
          (await submit(page, confirm, "DELETE", "touch")).code,
          "SUCCESS"
        );
        assert.deepEqual(await names(), ["[unavailable]", "alpha"]);
      }
    );

    await t.test(
      "a lost import response can be retried without duplicating nodes",
      async (t) => {
        const page = await open(t);
        const ids = [];
        await page.route("**/api/import", async (route) => {
          ids.push(route.request().headers()["x-v2raya-request-id"]);
          if (ids.length > 1) return route.continue();
          await route.fetch();
          await route.abort("connectionreset");
        });
        await page
          .locator(".node-action-bar button.is-primary")
          .first()
          .click();
        const modal = page.locator(".import-card");
        await modal.locator("textarea").first().fill(nodeLink("retry"));
        const submitButton = modal.locator("button.is-primary");
        await submitButton.click();
        await modal.getByRole("alert").waitFor();
        assert.ok((await names()).includes("retry"));
        assert.equal(
          (await submit(page, submitButton, "POST", "import")).code,
          "SUCCESS"
        );
        assert.equal(
          (await names()).filter((name) => name === "retry").length,
          1
        );
        assert.ok(ids[0]);
        assert.deepEqual(ids, [ids[0], ids[0]]);
      }
    );

    await t.test(
      "a failed editor download leaves the list usable after closing the dialog",
      async (t) => {
        const page = await open(t);
        const create = page
          .locator(".node-action-bar button")
          .filter({ hasText: "创建" })
          .first();
        const error = page
          .getByRole("alert")
          .filter({ hasText: "窗口加载失败" });
        await page.route("**/modalServer-*.js", (route) => route.abort());
        await create.click();
        await error.waitFor();
        await page.keyboard.press("Escape");
        await error.waitFor({ state: "hidden" });
        await page.unroute("**/modalServer-*.js");
        await page.reload();
        await create.click();
        await page
          .locator(".modal-card:visible input:visible")
          .first()
          .waitFor();
      }
    );

    await t.test(
      "a failed language download preserves the saved choice for the next visit",
      async (t) => {
        const page = await open(t);
        const menu = page
          .locator("button.navbar-dropdown-trigger")
          .filter({ hasText: "testuser" });
        const current = page.locator(".lang-menu-item.is-active");
        await page.route("**/ru-*.js", (route) => route.abort());
        await menu.click();
        await page
          .locator(".lang-menu-item")
          .filter({ hasText: "Русский" })
          .click();
        await page.getByText("语言包加载失败").waitFor();
        assert.equal(await page.evaluate(() => localStorage._lang), "zh");
        await page.evaluate(() => {
          localStorage._lang = "ru";
        });
        await page.reload();
        await menu.click();
        await current.filter({ hasText: "English-US" }).waitFor();
        assert.equal(await page.evaluate(() => localStorage._lang), "ru");
        await page.unroute("**/ru-*.js");
        await page.reload();
        await menu.click();
        await current.filter({ hasText: "Русский" }).waitFor();
      }
    );

    async function tools(page) {
      await page.getByText("设置", { exact: true }).click();
      await page.getByText("高级与工具", { exact: true }).click();
    }

    await t.test(
      "rejecting a DNS typo leaves both the form and saved rules intact",
      async (t) => {
        const page = await open(t);
        await tools(page);
        await page.getByText("DNS 设置", { exact: true }).click();
        const modal = page.locator(".dns-setting-modal");
        const input = modal.locator("textarea:visible").nth(1);
        assert.equal(await input.inputValue(), "geosite:cn");
        await input.fill("regexp:[");
        const save = modal.getByRole("button", { name: "保存", exact: true });
        assert.equal(
          (await submit(page, save, "PUT", "dnsRules")).code,
          "FAIL"
        );
        assert.equal((await api("dnsRules")).rules[1].domain, "geosite:cn");
        assert.equal(await input.inputValue(), "regexp:[");
        await input.fill("regexp:^a{1,3}[.]example$");
        assert.equal(
          (await submit(page, save, "PUT", "dnsRules")).code,
          "SUCCESS"
        );
        assert.equal(
          (await api("dnsRules")).rules[1].domain,
          "regexp:^a{1,3}[.]example$"
        );
      }
    );

    await t.test(
      "port help keeps the command line flags formatted",
      async (t) => {
        const page = await open(t);
        await tools(page);
        await page.getByText("地址与端口", { exact: true }).click();
        const code = page.locator(".modal-card code:visible");
        await code.first().waitFor();
        const values = await code.allTextContents();
        assert.deepEqual(
          values,
          (await page.evaluate(() => localStorage.docker === "true"))
            ? ["--network host"]
            : ["V2RAYA_ADDRESS", "--address"]
        );
      }
    );

    await t.test(
      "saving WebDAV cannot reintroduce a concurrently deleted route",
      async (t) => {
        const rule = {
          enabled: true,
          domain: ["full:demo.test"],
          outbound: "direct",
        };
        const previous = await api("routingRules");
        const saved = await api(
          "routingRules",
          { rules: [rule], revision: previous.revision },
          "PUT"
        );
        const page = await open(t);
        await tools(page);
        await page.getByText("备份", { exact: true }).click();
        const button = page.getByRole("button", { name: "保存 WebDAV 配置" });
        const dav = "https://dav.example.invalid/review/";
        await page
          .getByPlaceholder("https://dav.example.com/dav/v2raya")
          .fill(dav);
        await api(
          "routingRules",
          { rules: [], revision: saved.revision },
          "PUT"
        );
        assert.equal(
          (await submit(page, button, "PATCH", "setting")).code,
          "SUCCESS"
        );
        assert.deepEqual((await api("routingRules")).rules, []);
        assert.equal((await api("setting")).setting.webdavUrl, dav);
      }
    );
  }
);
