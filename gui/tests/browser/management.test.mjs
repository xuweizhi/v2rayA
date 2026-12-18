import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { createServer as createHTTPServer } from "node:http";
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

    const buttons = (scope, name) =>
      scope.getByRole("button", { name, exact: true });
    const routes = async (page) => {
      await tools(page);
      await page.getByText("路由规则", { exact: true }).click();
      const editor = page.locator(".routing-editor");
      await editor.locator(".modal-card-body[aria-busy=false]").waitFor();
      return editor;
    };
    const setRules = async (rules) =>
      api(
        "routingRules",
        {
          revision: (await api("routingRules")).revision,
          rules,
        },
        "PUT"
      );

    await t.test(
      "routing drafts keep expressions and final position, with local-only editing on a narrow screen",
      async (t) => {
        const original = [
          {
            outbound: "proxy",
            domain: ["regexp:^ab{1,2}$", "keyword:foo,bar"],
            enabled: true,
          },
          {
            outbound: "direct",
            domain: ["full:alpha.test", "full:beta.test"],
            port: "443",
          },
          { outbound: "block", network: "tcp" },
          { outbound: "direct", ip: ["192.0.2.0/24"], enabled: false },
        ];
        await setRules(original);
        const page = await open(t);
        const editor = await routes(page);
        const cards = editor.locator(".rr-card");
        assert.equal(await cards.count(), 4);
        const second = cards.nth(1);
        await second.getByText(/alpha.test 或 full:beta.test/).waitFor();
        await cards
          .nth(2)
          .getByText(/旧版本中未生效/)
          .waitFor();
        const unexpected = [];
        page.on("request", (req) => {
          if (
            /\/api\/(detectRule|ruleDetect|dns|routingRules)/i.test(req.url())
          )
            unexpected.push(req.url());
        });
        await buttons(second, "展开").click();
        assert.equal(await second.locator(".rr-field").count(), 2);
        await buttons(second, "显示全部").click();
        assert.equal(await second.locator(".rr-field").count(), 6);
        await buttons(second, "隐藏空条件").click();
        await buttons(second, "移至…").click();
        const position = second.locator(".rr-move input");
        await position.fill("5");
        await position.press("Enter");
        await second.getByRole("alert").waitFor();
        await position.fill("4");
        await position.press("Enter");
        const moved = cards.nth(3);
        await moved.getByText(/alpha.test 或 full:beta.test/).waitFor();
        assert.equal(
          await moved.locator(".rr-toggle").getAttribute("aria-expanded"),
          "true"
        );
        assert.ok(
          await moved.evaluate((el) => el.contains(document.activeElement))
        );
        await buttons(moved, "置顶").click();
        await cards
          .first()
          .getByText(/alpha.test 或 full:beta.test/)
          .waitFor();
        await buttons(cards.first(), "下移").click();
        await buttons(second, "移除端口").click();
        await buttons(second, "恢复端口").click();
        assert.equal(
          await second.locator('[data-field="port"] input').inputValue(),
          "443"
        );
        const add = second.getByLabel("添加条件");
        await add.selectOption("ipText");
        const ip = second.locator('[data-field="ipText"] textarea');
        assert.ok(await ip.evaluate((el) => el === document.activeElement));
        await ip.fill("!192.0.2.4");
        await second.getByText(/同时匹配/).waitFor();
        await add.selectOption("ipText");
        assert.equal(await ip.count(), 1);
        await buttons(second, "移除目标 IP").click();
        await buttons(second, "折叠").click();
        await page.setViewportSize({ width: 360, height: 740 });
        await editor
          .locator("button")
          .filter({ hasText: "添加规则" })
          .last()
          .click();
        const fresh = cards.last();
        assert.equal(await fresh.locator(".rr-field").count(), 0);
        await buttons(fresh, "折叠").click();
        await buttons(editor, "保存并应用").click();
        await editor.getByText(/请至少添加/).waitFor();
        const selector = fresh.getByLabel("添加条件");
        assert.ok(
          await selector.evaluate((el) => el === document.activeElement)
        );
        await selector.selectOption("domainText");
        const domain = fresh.locator("textarea");
        await domain.fill("full:" + "a".repeat(700) + ".test");
        assert.ok(
          await editor
            .locator(".modal-card-body")
            .evaluate((el) => el.scrollWidth <= el.clientWidth + 1)
        );
        await domain.fill("regexp:^t{1,3}$\ndotless:x,y");
        await editor.getByRole("alert").waitFor({ state: "hidden" });
        assert.equal(
          await editor.locator("..").locator(".modal-close:visible").count(),
          0
        );
        await buttons(fresh, "移至…").click();
        await fresh.locator(".rr-move input").fill("2");
        await buttons(fresh, "移动").click();
        await second
          .getByText(/regexp:/)
          .first()
          .waitFor();
        assert.deepEqual(unexpected, []);
        const submitResult = await submit(
          page,
          buttons(editor, "保存并应用"),
          "PUT",
          "routingRules"
        );
        assert.equal(submitResult.code, "SUCCESS", submitResult.message);
        const stored = (await api("routingRules")).rules;
        assert.deepEqual(stored, [
          original[0],
          { outbound: "proxy", domain: ["regexp:^t{1,3}$", "dotless:x,y"] },
          ...original.slice(1),
        ]);
      }
    );

    await t.test(
      "a pending rule save freezes edits and dismissal until the server replies",
      async (t) => {
        await setRules([{ outbound: "direct", port: "80" }]);
        const page = await open(t);
        const editor = await routes(page);
        await buttons(editor, "展开").click();
        const port = editor.locator('[data-field="port"] input');
        const save = buttons(editor, "保存并应用");
        const path = "**/api/routingRules";
        for (const value of ["70000", "443"]) {
          await port.fill(value);
          let release;
          const hold = new Promise((resolve) => {
            release = resolve;
          });
          await page.route(path, async (route) => {
            if (route.request().method() === "PUT") await hold;
            await route.continue();
          });
          const request = page.waitForRequest(
            (r) => r.method() === "PUT" && r.url().endsWith("/api/routingRules")
          );
          const response = submit(page, save, "PUT", "routingRules");
          try {
            assert.equal((await request).postDataJSON().rules[0].port, value);
            assert.equal(await port.isEditable(), false);
            assert.ok(
              await editor.locator(".modal-card-head .delete").isDisabled()
            );
            assert.ok(await buttons(editor, "取消").isDisabled());
            assert.ok(await editor.locator(".rr-delete").isDisabled());
            await page.keyboard.press("Escape");
            await page.mouse.click(4, 4);
            assert.ok(await editor.isVisible());
          } finally {
            release();
          }
          const { code } = await response;
          await page.unroute(path);
          if (value === "70000") {
            assert.equal(code, "FAIL");
            await editor.getByRole("alert").waitFor();
            assert.ok(await port.isEditable());
            assert.equal(await port.inputValue(), value);
          } else {
            assert.equal(code, "SUCCESS");
            await editor.waitFor({ state: "hidden" });
            assert.equal((await api("routingRules")).rules[0].port, value);
          }
        }
        await setRules([]);
      }
    );

    await t.test(
      "server validation focuses the bad field and a conflicting save keeps the draft until confirmed reload",
      async (t) => {
        await setRules([{ outbound: "direct", port: "443" }]);
        const page = await open(t);
        const editor = await routes(page);
        const card = editor.locator(".rr-card").first();
        await buttons(card, "展开").click();
        const port = card.locator('[data-field="port"] input');
        await port.fill("70000");
        await buttons(card, "折叠").click();
        assert.equal(
          (
            await submit(
              page,
              buttons(editor, "保存并应用"),
              "PUT",
              "routingRules"
            )
          ).code,
          "FAIL"
        );
        await editor.getByRole("alert").waitFor();
        assert.ok(await port.evaluate((el) => el === document.activeElement));
        await port.fill("80");
        await editor.getByRole("alert").waitFor({ state: "hidden" });
        await setRules([{ outbound: "block", port: "8080" }]);
        await buttons(editor, "保存并应用").click();
        await editor.getByText(/另一页面已更新/).waitFor();
        assert.equal(await port.inputValue(), "80");
        assert.equal((await api("routingRules")).rules[0].port, "8080");
        await buttons(editor, "载入最新规则").click();
        await buttons(page.locator(".dialog"), "取消").click();
        assert.equal(await port.inputValue(), "80");
        await buttons(editor, "载入最新规则").click();
        const path = "**/api/routingRules";
        let release;
        const hold = new Promise((resolve) => {
          release = resolve;
        });
        await page.route(path, async (route) => {
          await hold;
          await route.continue();
        });
        try {
          await Promise.all([
            page.waitForRequest(path),
            buttons(page.locator(".dialog"), "载入最新规则").click(),
          ]);
          assert.equal(await port.isEditable(), false);
          assert.ok(await buttons(editor, "取消").isDisabled());
        } finally {
          release();
        }
        await card.getByText(/端口 8080/).waitFor();
        await page.unroute(path);
        await setRules([]);
      }
    );

    await t.test(
      "Persian routing rules fit a 360px viewport with left-to-right code inputs",
      async (t) => {
        await setRules([
          { outbound: "proxy", domain: ["regexp:^example{1,2}$"], port: "443" },
        ]);
        try {
          const page = await open(t);
          await page.evaluate(() => {
            localStorage._lang = "fa";
          });
          await page.reload();
          await page.getByText("تنظیمات", { exact: true }).first().click();
          await page.getByText("ابزارها و درگاه‌ها", { exact: true }).click();
          await page.getByText("قوانین مسیریابی", { exact: true }).click();
          const editor = page.locator(".routing-editor");
          await editor.locator(".rr-toggle").click();
          await page.setViewportSize({ width: 360, height: 760 });
          await editor.locator(".rr-editor").waitFor();
          assert.ok(
            (await editor.locator(".rr-summary").textContent()).includes(
              "\u2066regexp:^example{1,2}$\u2069"
            )
          );
          assert.equal(
            await editor.evaluate((el) => getComputedStyle(el).direction),
            "rtl"
          );
          assert.equal(
            await editor
              .locator("textarea")
              .evaluate((el) => getComputedStyle(el).direction),
            "ltr"
          );
          for (const selector of [
            ".modal-card-body",
            ".modal-card-foot",
            ".rr-card",
          ]) {
            const area = editor.locator(selector);
            assert.ok(
              await area.evaluate((el) => el.scrollWidth <= el.clientWidth + 2),
              selector
            );
          }
          const saved = await submit(
            page,
            buttons(editor, "ذخیره و اعمال شود"),
            "PUT",
            "routingRules"
          );
          assert.equal(saved.code, "SUCCESS", saved.message);
        } finally {
          await setRules([]);
        }
      }
    );

    await t.test(
      "connection shortcuts use address-family and member aliases and survive one explicit reload",
      async (t) => {
        const { novice } = (await api("setting")).setting;
        await api("setting", { novice: false }, "PATCH");
        try {
          await setRules([{ outbound: "direct", port: "80" }]);
          const page = await open(t);
          await page.route("**/api/connections?*", (route) =>
            route.fulfill({
              json: {
                code: "SUCCESS",
                data: {
                  connections: [
                    {
                      time: Date.now(),
                      source: "tcp:192.0.2.9:39791",
                      dest: "tcp:[2001:db8::77]:443",
                      network: "tcp",
                      inbound: "socks_ipv6",
                      outbound: "old-member",
                    },
                  ],
                },
              },
            })
          );
          await page.route("**/api/routingRules", async (route) => {
            if (route.request().method() !== "GET") return route.continue();
            const response = await route.fetch();
            const json = await response.json();
            json.data.inboundAliases = { socks_ipv6: "socks" };
            json.data.outboundAliases = { "old-member": "proxy" };
            await route.fulfill({ response, json });
          });
          await page
            .locator(".toolsdropdown button.navbar-dropdown-trigger")
            .click();
          await page.getByText("连接监控", { exact: true }).click();
          await buttons(page, "创建分流规则").click();
          const editor = page.locator(".routing-editor");
          const shortcuts = editor.locator(".rr-shortcuts");
          await shortcuts.getByText("socks", { exact: true }).waitFor();
          const flags = shortcuts.locator("input");
          assert.equal(await flags.count(), 4);
          for (const flag of await flags.all()) await flag.check();
          const incoming = { outbound: "block", network: "udp" };
          await setRules([incoming]);
          await buttons(editor, "保存并应用").click();
          await editor.getByText(/另一页面已更新/).waitFor();
          await buttons(editor, "载入最新规则").click();
          await buttons(page.locator(".dialog"), "载入最新规则").click();
          await editor.locator(".rr-card").first().getByText(/UDP/).waitFor();
          assert.equal(await shortcuts.count(), 1);
          assert.equal(await editor.locator(".rr-card").count(), 2);
          assert.equal(await shortcuts.locator("input:checked").count(), 4);
          const result = await submit(
            page,
            buttons(editor, "保存并应用"),
            "PUT",
            "routingRules"
          );
          assert.equal(result.code, "SUCCESS", result.message);
          assert.deepEqual((await api("routingRules")).rules, [
            incoming,
            {
              outbound: "proxy",
              ip: ["2001:db8::77/128"],
              source: ["192.0.2.9"],
              inboundTag: ["socks"],
              port: "443",
              network: "tcp",
            },
          ]);
        } finally {
          await setRules([]);
          await api("setting", { novice }, "PATCH");
        }
      }
    );

    await t.test(
      "transparent controls respect global off and PATCH only edited policies",
      async (t) => {
        const before = (await api("setting")).setting;
        const baseline = {
          novice: false,
          transparent: "pac",
          transparentType: "redirect",
          inboundSniffing: "disable",
          transparentRouteOnly: "inherit",
          preserveResolvConf: false,
        };
        await api("setting", baseline, "PATCH");
        try {
          const page = await open(t);
          // Use the Linux advanced form while keeping the test daemon in lite mode.
          await page.evaluate(() => {
            localStorage.lite = "0";
          });
          await page.getByText("设置", { exact: true }).click();
          const dialog = page.locator(".modal-setting");
          await dialog.getByText("分流与网络", { exact: true }).click();
          const policy = dialog.getByLabel("透明代理嗅探目标");
          await policy.waitFor();
          assert.ok(await policy.isDisabled());
          await dialog.getByText(/全局嗅探已关闭/).waitFor();
          await dialog
            .locator("select")
            .filter({ has: page.locator("option[value='http,tls']") })
            .selectOption("http,tls");
          await policy.selectOption("routeOnly");
          await dialog.getByText(/保留原目标 IP/).waitFor();
          await dialog
            .getByText("保留系统 resolv.conf", { exact: true })
            .click();
          await dialog.getByText(/仍可转发本机/).waitFor();
          // A failed release keeps the draft open and provides a
          // localized warning. Retry against the real settings endpoint.
          await page.route(
            "**/api/setting",
            (route) =>
              route.fulfill({
                json: {
                  code: "FAIL",
                  message: "release failed",
                  data: {
                    systemResolverStatus: "recoveryFailed",
                    running: true,
                    coreState: "running",
                    preserveResolvConf: false,
                  },
                },
              }),
            { times: 1 }
          );
          assert.equal(
            (
              await submit(
                page,
                buttons(dialog, "保存并应用"),
                "PATCH",
                "setting"
              )
            ).code,
            "FAIL"
          );
          await dialog
            .getByRole("status")
            .filter({
              hasText: /还原 resolv.conf 失败.*保留选项仍为关闭.*代理在运行/,
            })
            .waitFor();
          assert.equal(await policy.inputValue(), "routeOnly");
          assert.equal(
            (await api("setting")).setting.preserveResolvConf,
            false
          );
          const patch = page.waitForRequest(
            (req) =>
              req.method() === "PATCH" && req.url().endsWith("/api/setting")
          );
          assert.equal(
            (
              await submit(
                page,
                buttons(dialog, "保存并应用"),
                "PATCH",
                "setting"
              )
            ).code,
            "SUCCESS"
          );
          assert.deepEqual((await patch).postDataJSON(), {
            inboundSniffing: "http,tls",
            transparentRouteOnly: "routeOnly",
            preserveResolvConf: true,
          });
          const saved = (await api("setting")).setting;
          assert.ok(saved.preserveResolvConf);
          assert.equal(saved.transparentRouteOnly, "routeOnly");
        } finally {
          await api(
            "setting",
            Object.fromEntries(
              Object.keys(baseline).map((k) => [k, before[k]])
            ),
            "PATCH"
          );
        }
      }
    );

    await t.test(
      "subscription history warns about unfinished recovery even when collapsed",
      async (t) => {
        const page = await open(t);
        const job = {
          jobID: "example",
          startedAt: 1,
          state: "failed",
          reloadCount: 0,
          sources: [
            {
              sourceID: 13,
              state: "failed",
              reason: "publish_failed",
              failedAt: "preflight",
              action: "replace",
              dataState: "unchanged",
              coreState: "unchanged",
            },
            {
              sourceID: 19,
              state: "failed",
              reason: "publish_failed",
              failedAt: "rollback",
              action: "replace",
              dataState: "restored",
              coreState: "stopped",
            },
            { sourceID: 23, state: "failed", reason: "publish_failed" },
          ],
        };
        await page.route("**/api/subscriptionUpdates", (route) =>
          route.fulfill({ json: { code: "SUCCESS", data: { jobs: [job] } } })
        );
        await page.reload();
        const panel = page.locator(".subscription-progress");
        await panel
          .getByRole("alert")
          .filter({ hasText: /未能确认恢复完成/ })
          .waitFor();
        assert.equal(await panel.locator(".progress-source").count(), 0);
        await panel.locator(".progress-summary button").first().click();
        const rows = panel.locator(".progress-source");
        await rows
          .first()
          .getByText(/配置检查未通过.*订阅未更新.*原代理仍在运行/)
          .waitFor();
        await rows
          .nth(1)
          .getByText(/恢复未完成.*已恢复原订阅.*代理已停止/)
          .waitFor();
        await rows.last().getByText("保存或重载失败").waitFor();
      }
    );

    await t.test(
      "a reconnected page retries only the failed provider and shows the saved state",
      async (t) => {
        const requests = [0, 0];
        const marker = "test-private-marker";
        const provider = createHTTPServer((req, res) => {
          const i = req.url.startsWith("/first") ? 0 : 1;
          requests[i]++;
          if (i === 1 && requests[i] === 2) {
            res.writeHead(503).end(marker);
            return;
          }
          res.end(nodeLink("provider" + i + "-" + requests[i]));
        }).listen(0, "127.0.0.1");
        await once(provider, "listening");
        t.after(() => {
          provider.close();
          provider.closeAllConnections();
        });
        const origin = "http://127.0.0.1:" + provider.address().port;
        for (const name of ["first", "second"])
          await api("import", { url: origin + "/" + name + "?key=" + marker });
        const sources = (await api("touch")).touch.subscriptions.slice(-2);
        const subscriptionIDs = sources.map((s) => s.sourceID);
        assert.equal(subscriptionIDs.length, 2);
        const job = await api("subscriptionUpdates", {
          subscriptionIDs,
          requestKey: randomBytes(12).toString("hex"),
        });
        const page = await open(t);
        const panel = page.locator(".subscription-progress");
        await panel.getByText(/部分完成.*2\/2/).waitFor();
        await page.reload();
        await panel.locator(".progress-summary button").first().click();
        await panel.getByText("HTTP 503").waitFor();
        await panel.getByText("已保存，无需切换核心").waitFor();
        assert.ok(!(await panel.innerText()).includes(marker));
        const original = await api("subscriptionUpdates/" + job.jobID);
        assert.equal(original.reloadCount, 0);
        assert.ok(!JSON.stringify(original).includes(marker));
        const retry = await submit(
          page,
          panel.getByRole("button", { name: "仅重试此订阅" }),
          "POST",
          "subscriptionUpdates"
        );
        assert.equal(retry.code, "SUCCESS");
        assert.deepEqual(
          retry.data.sources.map((s) => s.sourceID),
          [subscriptionIDs[1]]
        );
        await panel.getByText(/成功.*1\/1/).waitFor();
        await panel.getByText("已保存，无需切换核心").waitFor();
        await panel.getByText("核心重载 0 次").waitFor();
        assert.deepEqual(requests, [2, 3]);
        assert.equal(await panel.locator(".progress-source").count(), 1);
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
