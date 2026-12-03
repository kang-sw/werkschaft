// Run by TestExtensionSandboxedPanelBrowser against a live wsdashboard.Daemon
// in headless Chromium to verify Phase 4 sandboxed iframe security boundaries,
// postMessage capabilities, zero secret leakage, and clean teardown.
const assert = require("node:assert/strict");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, cookieVal, secretAPI, secretPEM, secretSession, secretWebhook] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"]
  });
  const diagLogs = [];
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
    page.on("console", m => diagLogs.push(`[console.${m.type()}] ${m.text()}`));
    page.on("response", resp => {
      if (resp.status() >= 400) {
        diagLogs.push(`[http ${resp.status()}] ${resp.url()}`);
      }
    });

    const frameSelector = "#workflow-settings[open] #workflow-settings-card > iframe";
    await page.goto(base + "/settings?section=extensions");
    await page.locator("#workflow-settings[open]").waitFor({ timeout: 15000 });
    const sframe = page.frameLocator(frameSelector);
    const card = sframe.locator('[data-ext-card="panel-ext"]');
    await card.waitFor({ timeout: 15000 });

    // Open the sandboxed UI panel.
    await card.locator('[data-ext-panel-toggle="panel-ext:status"]').click();
    const panelIframe = card.locator('[data-ext-panel-frame="panel-ext:status"]');
    await panelIframe.waitFor({ timeout: 15000 });

    // 1. Verify strict iframe DOM sandbox attributes.
    assert.equal(await panelIframe.getAttribute("sandbox"), "allow-scripts", "iframe sandbox must be strictly allow-scripts");
    assert.equal(await panelIframe.getAttribute("referrerpolicy"), "no-referrer");
    const frameSrc = await panelIframe.getAttribute("src");
    assert.ok(frameSrc && frameSrc.startsWith("/api/ext-panel/"), `unexpected panel src: ${frameSrc}`);

    // 2. Wait for the in-iframe security probes to complete and read results.
    const innerFrame = sframe.frameLocator('[data-ext-panel-frame="panel-ext:status"]');
    const probeEl = innerFrame.locator('#probe-out[data-done="1"]');
    try {
      await probeEl.waitFor({ timeout: 10000 });
    } catch (waitErr) {
      try {
        diagLogs.push("[probe-out text] " + await innerFrame.locator("#probe-out").textContent({ timeout: 2000 }));
      } catch (e2) {
        diagLogs.push("[probe-out missing] " + e2.message);
      }
      throw waitErr;
    }
    const probe = JSON.parse(await probeEl.textContent());

    assert.equal(probe.origin, "null", "sandboxed iframe must have opaque origin 'null'");
    assert.equal(probe.cookieBlocked, true, "reading document.cookie must throw SecurityError without allow-same-origin");
    assert.equal(probe.parentDocBlocked, true, "parent DOM access must throw SecurityError");
    assert.equal(probe.fetchRelBlocked, true, "relative fetch() must be blocked by CSP connect-src 'none'");
    assert.equal(probe.fetchAbsBlocked, true, "daemon-origin fetch() must be blocked by CSP connect-src 'none'");

    // 3. Zero secret leakage into iframe init or get_context.
    assert.deepEqual(probe.initConfig, { endpoint: "https://api.example.org", workspace: "ws-alpha" });
    for (const secret of [secretAPI, secretPEM, secretSession, secretWebhook, "config_secrets", "runtime_session", "webhook_secret", "oauth_callback_url"]) {
      assert.ok(!probe.initRaw.includes(secret), `init payload leaked ${secret}`);
      assert.ok(!probe.ctxRaw.includes(secret), `get_context payload leaked ${secret}`);
    }

    // 4. Capability boundary checks.
    assert.equal(probe.secretSave.ok, false, "saving secret key from iframe must be denied");
    assert.equal(probe.secretSave.error, "secret_or_undeclared_key_denied");
    assert.equal(probe.unknownCap.ok, false, "unknown capability must be denied");
    assert.equal(probe.unknownCap.error, "unsupported_capability");

    assert.equal(probe.nonSecretSave.ok, true, "saving declared non-secret key must succeed");
    assert.equal(probe.nonSecretSave.result.config.workspace, "ws-from-panel");
    assert.ok(!JSON.stringify(probe.nonSecretSave).includes(secretAPI), "save_config reply must never leak secrets");
    assert.equal(await card.locator('[data-ext-config-field="workspace"]').inputValue(), "ws-from-panel", "host input patched in place");

    assert.equal(probe.heightReply.result.height, 410);
    assert.equal(probe.heightClamp.result.height, 800, "height clamped to max 800px");
    assert.equal(await panelIframe.evaluate(el => el.style.height), "800px");

    assert.equal(probe.notifyReply.ok, true);
    assert.equal(await sframe.locator("[data-ext-notice]").textContent(), "Panel probe ok");

    // 5. Section switch (warm swap / unmount) tears down iframe cleanly and revokes its capability URL.
    await sframe.locator('[data-settings-section="workflow"]').click();
    await page.waitForFunction(
      () => {
        const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
        const doc = iframe && iframe.contentDocument;
        return doc && doc.querySelectorAll("[data-ext-panel-frame]").length === 0;
      },
      null,
      { timeout: 10000 }
    );

    // Wait briefly for the best-effort revoke POST to settle, then verify old capability URL returns 404.
    let revokedStatus = 0;
    for (let i = 0; i < 20; i++) {
      const resp = await fetch(base + frameSrc);
      revokedStatus = resp.status;
      if (revokedStatus === 404) break;
      await new Promise(r => setTimeout(r, 100));
    }
    assert.equal(revokedStatus, 404, `revoked panel capability URL should return 404, got ${revokedStatus}`);

    // 6. Zero horizontal overflow & zero uncaught page errors.
    const overflow = await page.evaluate(() => {
      const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
      const doc = iframe && iframe.contentDocument;
      return doc ? doc.documentElement.scrollWidth - doc.documentElement.clientWidth : 0;
    });
    assert.ok(overflow <= 1, `unexpected horizontal overflow: ${overflow}px`);
    assert.deepEqual(pageErrors, [], `unexpected page errors: ${pageErrors.join("; ")}`);

    console.log("EXTENSION_SANDBOXED_PANEL_BROWSER_OK");
  } catch (err) {
    if (typeof diagLogs !== "undefined" && diagLogs.length) {
      console.error("DIAG:", diagLogs.join("\n"));
    }
    throw err;
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
