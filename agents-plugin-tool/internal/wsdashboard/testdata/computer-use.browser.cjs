// Run by TestComputerUseBrowserAcceptance with the real daemon assets/module.
const assert = require("node:assert/strict");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const approvedPath = process.env.WS_COMPUTER_USE_APPROVED_PATH;
function deferred() {
  let resolve;
  const promise = new Promise(done => { resolve = done; });
  return { promise, resolve };
}
(async () => {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 }, locale: "en-US", reducedMotion: "reduce",
  });
  await context.addCookies([{ name: "ws_dashboard_lang", value: "en", url: base }]);
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const errors = [], messages = [], settings = [], moduleResponses = [];
  let pendingRoute = null;
  let barrier = null, rejectNext = false;
  const state = {
    id: "livesession", lead: true, can_control: true, process: false,
    status: "idle", backend: "codex", permission_level: "read-only",
    permission_source: "explicit", computer_use_access: false,
  };
  page.on("pageerror", error => errors.push(error.message));
  page.on("response", response => {
    if (new URL(response.url()).pathname === "/computer-use.mjs") moduleResponses.push(response);
  });
  // Keep the actual state/settings HTTP seam under a controllable response
  // barrier. No script globals or implementation functions are injected.
  await page.route(/\/agents\/(livesession|boardsession)(?:\/settings)?$/, async route => {
    const request = route.request(), child = request.url().includes("/boardsession");
    if (request.method() === "POST") {
      assert.equal(child, false, "child must never reach settings");
      settings.push(request.postDataJSON());
      if (barrier) { pendingRoute = route; barrier.resolve(); return; }
      if (rejectNext) {
        rejectNext = false;
        await route.fulfill({ status: 403, body: "fixture enable denied" });
        return;
      }
      Object.assign(state, request.postDataJSON());
    }
    await route.fulfill({ json: child ? {
      ...state, id: "boardsession", is_child: true, parent_id: "livesession",
    } : state });
  });
  await page.route(/\/s\/(livesession|boardsession)\/message$/, async route => {
    messages.push(route.request().postDataJSON());
    await route.fulfill({ json: { ok: true } });
  });
  await page.route("**/support/choices", route => route.fulfill({ json: {
    harnesses: [{ harness: "codex", lead: true, available: true, models: [{ id: "default" }], efforts: ["medium"] }],
    tiers: [], last: { harness: "codex" },
  } }));
  try {
    async function session(id) {
      await page.goto(base + "/s/" + id);
      const element = await page.locator("iframe.sframe.on").elementHandle();
      return await element.contentFrame();
    }
    let view = await session("livesession");
    await view.locator("#composer").waitFor();
    await view.waitForFunction(() => window.wsComposerCommands && new Promise(resolve => {
      window.wsComposerCommands("computer-use", rows => resolve(rows.some(row => row.name === "computer-use")));
    }));
    let editor = view.locator(".cfield [contenteditable]").first();
    async function fill(text) {
      await editor.fill(text);
      assert.equal(await view.locator("#ctext").inputValue(), text);
    }

    // A held response establishes the negative assertion's boundary.
    barrier = deferred();
    await fill("/computer-use capture the desktop");
    await view.locator("#csend").click();
    await barrier.promise;
    assert.equal(settings.length, 1);
    assert.equal(settings[0].computer_use_access, true);
    assert.equal(messages.length, 0, "no prompt before settings succeeds");
    assert.equal(await view.locator("#ctext").inputValue(), "/computer-use capture the desktop");
    state.computer_use_access = true;
    const sent = page.waitForRequest(request =>
      request.method() === "POST" && new URL(request.url()).pathname.endsWith("/message"));
    const released = pendingRoute;
    pendingRoute = null; barrier = null;
    await released.fulfill({ json: state });
    await sent;
    await view.waitForFunction(() => document.querySelector("#ctext").value === "");
    assert.equal(messages.length, 1);
    assert.equal(messages[0].text, "capture the desktop");
    console.log("PASS: settings response precedes trailing prompt");

    rejectNext = true;
    await fill("/computer-use keep this draft");
    await view.locator("#csend").click();
    await view.waitForFunction(() => document.querySelector("#wstoasts")?.textContent.includes("Computer Use request failed"));
    assert.equal(await view.locator("#ctext").inputValue(), "/computer-use keep this draft");
    assert.equal(messages.length, 1, "failed enable sent nothing");
    console.log("PASS: enable failure preserves input");

    await fill("/computer-use");
    const enabled = page.waitForResponse(response =>
      new URL(response.url()).pathname.endsWith("/settings") && response.request().method() === "POST");
    await view.locator("#csend").click(); await enabled;
    await view.waitForFunction(() => document.querySelector("#ctext").value === "");
    assert.equal(messages.length, 1, "bare command sends no turn");

    // The rendered session menu uses the shared controls console.
    if (!(await page.locator("html").evaluate(el => el.classList.contains("rail-open")))) {
      await page.locator("#railbtn").click();
      await page.waitForFunction(() => document.documentElement.classList.contains("rail-open"));
    }
    await page.locator('.rs[data-rid="livesession"] .rl:visible').first().click({ button: "right" });
    await page.locator('.rmenu .lmenu-open-console').click();
    const railPanel = page.locator('.lmenu-console [data-surface="rail"]');
    const toggle = railPanel.locator('[data-control="computerUse"]');
    await toggle.waitFor({ state: "visible" });
    await page.waitForFunction(() => {
      const el = document.querySelector('.lmenu-console [data-surface="rail"] [data-control="computerUse"]');
      return !!el && !el.disabled;
    });
    assert.equal(await toggle.isEnabled(), true, "read-only toggle stays settable");
    assert.match(await toggle.locator("..").locator(".d-sc-hint").innerText(), /Unavailable under read-only/);
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    await toggle.click();
    await page.waitForFunction(() =>
      document.querySelector(".lmenu-console [data-surface=\"rail\"] [data-control=\"computerUse\"]")?.getAttribute("aria-checked") === "false");
    assert.equal(settings.at(-1).computer_use_access, false);
    console.log("PASS: rendered read-only menu remains settable");

    // The child page is rendered with real parented-session metadata.
    view = await session("boardsession");
    editor = view.locator(".cfield [contenteditable]").first();
    await view.locator("#composer").waitFor();
    assert.equal(await view.locator("html").getAttribute("data-child"), "1");
    await view.waitForFunction(() => typeof window.wsComposerCommands === "function");
    const choices = await view.evaluate(() => new Promise(resolve => window.wsComposerCommands("computer-use", resolve)));
    assert.ok(choices.every(row => row.name !== "computer-use"));
    const before = settings.length;
    await editor.fill("/computer-use forbidden child");
    await view.locator("#csend").click();
    await view.waitForFunction(() => document.querySelector("#wstoasts")?.textContent.includes("top-level hosted lead"));
    assert.equal(settings.length, before);
    assert.equal(messages.length, 1);
    assert.equal(await view.locator("#session-controls-trigger").count(), 0);
    assert.equal(await view.locator("[data-surface=\"rail\"] [data-control=\"computerUse\"]").count(), 0);
    console.log("PASS: rendered child hides and refuses command");

    // Use the actual Settings snapshot, config mutations, installer routes,
    // and TypeScript module loaded by dashboard-settings-rows.js.
    await page.goto(base + "/settings?scope=global&section=execution");
    const frame = page.frameLocator("#workflow-settings[open] #workflow-settings-card > iframe");
    await frame.locator("[data-settings-section=execution]").click();
    const pathRow = frame.locator('[data-config-key="computer_use.gotto_hando_path"]');
    const mirrorRow = frame.locator('[data-config-key="computer_use.gotto_hando_mirror_url"]');
    await pathRow.locator("[data-computer-use-status]").waitFor();
    assert.equal(await pathRow.locator("input").isEnabled(), true);
    assert.equal(await mirrorRow.locator("input").isEnabled(), true);
    try {
      await pathRow.getByText("gotto-hando is unavailable", { exact: true }).waitFor();
    } catch (error) {
      console.log("SETTINGS ROW", await pathRow.evaluate(el => ({html: el.innerHTML, text: el.textContent})));
      throw error;
    }
    const installed = page.waitForResponse(response =>
      new URL(response.url()).pathname === "/api/computer-use/install");
    await pathRow.getByRole("button", { name: "Install gotto-hando", exact: true }).click();
    assert.equal((await installed).status(), 200);
    await pathRow.getByText("Version: 0.2.1", { exact: true }).waitFor();
    await pathRow.getByText("gotto-hando is ready", { exact: true }).waitFor();
    assert.match(await pathRow.innerText(), /fixture\/cache\/gotto-hando/);
    console.log("PASS: Settings install and version use real HTTP/module routes");

    const changed = page.waitForResponse(response =>
      new URL(response.url()).pathname === "/api/config/set" && response.request().method() === "POST");
    await pathRow.locator("input").fill(approvedPath);
    await pathRow.locator("form .save-btn").click();
    assert.equal((await changed).status(), 200);
    await pathRow.getByText("Local path override takes precedence; managed install is disabled.", { exact: false }).waitFor();
    assert.equal(await pathRow.getByRole("button", { name: "Install gotto-hando", exact: true }).isDisabled(), true);
    assert.equal(await pathRow.locator("[data-computer-use-status] code").innerText(), approvedPath);
    assert.equal(await pathRow.getByText("Version: 0.2.1", { exact: true }).count(), 0,
      "managed version must not be attributed to the configured override");
    console.log("PASS: saved local override controls status and installation");

    assert.ok(moduleResponses.length > 0, "browser fetched the generated module");
    for (const response of moduleResponses) {
      assert.equal(response.status(), 200);
      assert.match(response.headers()["content-type"], /javascript/);
    }
    assert.deepEqual(errors, [], "no browser script errors");
    console.log("Computer Use browser acceptance passed");
  } finally {
    if (pendingRoute) await pendingRoute.abort();
    await context.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
