// Run by TestExtensionLocalDevSettingsBrowser against a live wsdashboard.Daemon and
// live Python 3 ws-ext/v1 adapter in headless Chromium.
const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, cookieVal, localDir] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"]
  });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: "dark" });
    await context.addCookies([{
      name: "ws_dashboard_localhost",
      value: cookieVal,
      url: base,
      httpOnly: true,
      sameSite: "Strict"
    }]);
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error("No service workers in fixture"); };
    });

    const page = await context.newPage();
    const pageErrors = [];

    page.on("pageerror", e => pageErrors.push(e.message));
    await page.goto(base + "/settings?section=extensions");
    const frameSelector = "#workflow-settings[open] #workflow-settings-card > iframe";
    await page.locator(frameSelector).waitFor({ timeout: 15000 });
    const sframe = page.frameLocator(frameSelector);
    const panel = sframe.locator("[data-ext-panel]");
    await panel.waitFor();
    const card = panel.locator('[data-ext-card="local-dev-ext"]');
    const waitRunning = running => page.waitForFunction(value => {
      const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
      const badge = iframe?.contentDocument?.querySelector('[data-ext-card="local-dev-ext"] [data-ext-running]');
      return badge?.getAttribute("data-ext-running") === value;
    }, String(running), { timeout: 15000 });
    const local = panel.locator("[data-ext-local-card]");
    await local.waitFor();
    await local.locator("[data-ext-local-path-input]").fill(localDir);
    await local.locator("[data-ext-local-inspect]").click();
    const consent = panel.locator('[data-ext-local-consent-dialog="local-dev-ext"]');
    await consent.waitFor();
    const text = await consent.textContent();
    for (const value of ["local-dev-ext", fs.realpathSync(localDir), "python", "adapter_v1.py",
      "Unregistering removes only the registration entry and never deletes files in the local directory."]) {
      assert.ok(text.includes(value), "consent displays " + value);
    }
    await consent.locator('[data-ext-local-consent-confirm="local-dev-ext"]').click();
    await card.waitFor();
    await card.locator("[data-ext-local-badge]").waitFor();
    assert.equal(await card.locator('[data-ext-local-dir="local-dev-ext"]').textContent(), fs.realpathSync(localDir));
    assert.equal(await local.locator("[data-ext-local-path-input]").inputValue(), "");
    await card.locator('[data-ext-enable="local-dev-ext"]').click();
    await waitRunning(true);
    const overview = await (await context.request.get(base + "/api/extensions")).json();
    const pid = overview.extensions.find(item => item.id === "local-dev-ext").runtime.pid;
    assert.ok(pid > 0, "live Python adapter PID");
    console.log("LOCAL_DEV_INITIAL_PID=" + pid);

    const manifestPath = path.join(localDir, "ws-extension.json");
    fs.writeFileSync(manifestPath, fs.readFileSync(manifestPath, "utf8").replace("adapter_v1.py", "adapter_v2.py"));
    const refused = page.waitForResponse(r => r.url().endsWith("/api/extensions/local-dev-ext/restart") && r.request().method() === "POST");
    await card.locator('[data-ext-restart="local-dev-ext"]').click();
    const response = await refused;
    assert.equal(response.status(), 403);
    assert.match(await response.text(), /extension plugin lacks valid trust consent/);
    await panel.locator("[data-ext-notice].err").waitFor();
    await waitRunning(false);
    await card.locator("[data-ext-reconsent-banner]").waitFor();
    await card.locator('[data-ext-reconsent-btn="local-dev-ext"]').click();
    const reconsent = card.locator('[data-ext-local-consent-dialog="local-dev-ext"]');
    await reconsent.waitFor();
    assert.ok((await reconsent.textContent()).includes("adapter_v2.py"));
    await reconsent.locator('[data-ext-local-consent-confirm="local-dev-ext"]').click();
    await waitRunning(true);
    await card.locator("[data-ext-reconsent-banner]").waitFor({ state: "detached" });
    const afterReconsent = await (await context.request.get(base + "/api/extensions")).json();
    const pid2 = afterReconsent.extensions.find(item => item.id === "local-dev-ext").runtime.pid;
    assert.ok(pid2 > 0, "live Python adapter PID after re-approval");
    assert.notEqual(pid2, pid, "re-approved adapter launched a fresh process");
    console.log("LOCAL_DEV_RECONSENT_PID=" + pid2);
    await card.locator('[data-ext-unregister="local-dev-ext"]').click();
    await card.locator("[data-ext-unregister-hint]").waitFor();
    await card.locator('[data-ext-unregister-confirm="local-dev-ext"]').click();
    await card.waitFor({ state: "detached" });

    const overflow = await page.evaluate(() => {
      const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
      const docs = [document, iframe.contentDocument];
      return Math.max(...docs.map(doc => doc.documentElement.scrollWidth - doc.documentElement.clientWidth));
    });
    assert.ok(overflow <= 1, "unexpected horizontal overflow: " + overflow);
    assert.deepEqual(pageErrors, []);
    console.log("EXTENSION_LOCAL_DEV_BROWSER_OK");
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
