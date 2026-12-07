// Run by TestExtensionSettingsBrowser against a live wsdashboard.Daemon and
// live Python 3 ws-ext/v1 adapter in headless Chromium.
const assert = require("node:assert/strict");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, cookieVal, sourceURL] = process.argv.slice(2);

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
    const apiBodies = [];
    page.on("pageerror", e => pageErrors.push(e.message));
    page.on("response", async resp => {
      if (resp.url().includes("/api/extensions")) {
        const ct = resp.headers()["content-type"] || "";
        if (ct.includes("application/json")) {
          try { apiBodies.push(await resp.text()); } catch (_e) {}
        }
      }
    });

    // Open Dashboard Settings directly to Extensions section inside the shell modal.
    const frameSelector = "#workflow-settings[open] #workflow-settings-card > iframe";
    await page.goto(base + "/settings?section=extensions");
    await page.locator("#workflow-settings[open]").waitFor({ timeout: 15000 });
    const sframe = page.frameLocator(frameSelector);
    const panel = sframe.locator("[data-ext-panel]");
    await panel.waitFor({ timeout: 15000 });

    // 1. Empty sources state shows "Add source" prompt (no embedded official catalog).
    await panel.locator("[data-ext-sources-card] .ext-empty").waitFor();
    assert.equal(await panel.locator("[data-ext-source-row]").count(), 0, "no pre-bundled sources");

    // 2. Add the test marketplace source and browse it.
    await panel.locator("[data-ext-source-input]").fill(sourceURL);
    await panel.locator("[data-ext-source-add]").click();
    await panel.locator(`[data-ext-source-row="${sourceURL}"]`).waitFor({ timeout: 10000 });

    await panel.locator(`[data-ext-source-browse="${sourceURL}"]`).click();
    await panel.locator(`[data-ext-listing-item="hook-ext"]`).waitFor({ timeout: 10000 });

    // 3. Install with explicit trust consent dialog.
    await panel.locator(`[data-ext-install-btn="hook-ext"]`).click();
    const consent = panel.locator(`[data-ext-consent-dialog="hook-ext"]`);
    await consent.waitFor();
    const consentText = await consent.textContent();
    assert.ok(consentText.includes("hook-ext"), "consent dialog displays extension id");
    assert.ok(consentText.includes("python"), "consent dialog displays runtime");
    assert.ok(consentText.includes("adapter.py"), "consent dialog displays entrypoint");
    await panel.locator(`[data-ext-consent-confirm="hook-ext"]`).click();

    const card = panel.locator(`[data-ext-card="hook-ext"]`);
    await card.waitFor({ timeout: 15000 });

    // 4. Enable / disable: process count follows (0 -> running -> 0 -> running).
    assert.equal(await card.locator("[data-ext-running]").getAttribute("data-ext-running"), "false");
    await card.locator(`[data-ext-enable="hook-ext"]`).click();
    await page.waitForFunction(
      () => {
        const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
        const doc = iframe && iframe.contentDocument;
        const badge = doc && doc.querySelector('[data-ext-card="hook-ext"] [data-ext-running]');
        return badge && badge.getAttribute("data-ext-running") === "true";
      },
      null,
      { timeout: 15000 }
    );
    await card.locator(`[data-ext-enable="hook-ext"]`).click();
    await page.waitForFunction(
      () => {
        const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
        const doc = iframe && iframe.contentDocument;
        const badge = doc && doc.querySelector('[data-ext-card="hook-ext"] [data-ext-running]');
        return badge && badge.getAttribute("data-ext-running") === "false";
      },
      null,
      { timeout: 15000 }
    );

    // Re-enable for remaining tests.
    await card.locator(`[data-ext-enable="hook-ext"]`).click();
    await page.waitForFunction(
      () => {
        const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
        const doc = iframe && iframe.contentDocument;
        const badge = doc && doc.querySelector('[data-ext-card="hook-ext"] [data-ext-running]');
        return badge && badge.getAttribute("data-ext-running") === "true";
      },
      null,
      { timeout: 15000 }
    );

    // 5. Run mode toggle (background -> on-demand).
    const onDemandBtn = card.locator('[data-ext-runmode="on-demand"]');
    await onDemandBtn.click();
    await page.waitForFunction(
      () => {
        const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
        const doc = iframe && iframe.contentDocument;
        const btn = doc && doc.querySelector('[data-ext-card="hook-ext"] [data-ext-runmode="on-demand"]');
        return btn && btn.getAttribute("aria-pressed") === "true";
      },
      null,
      { timeout: 10000 }
    );

    // 6. Declarative config_schema save: secrets masked & NEVER returned to the page.
    const secretVal = "sk-browser-super-secret-value-777";
    const pemVal = "-----BEGIN TEST-----\nBROWSER_PEM_SECRET\n-----END TEST-----";
    await card.locator('[data-ext-config-field="endpoint"]').fill("https://api.example.org");
    await card.locator('[data-ext-config-field="workspace"]').fill("ws-alpha");

    // Height regression: .ext-field is a flex column, so the flex-basis on
    // .ext-input/.ext-textarea used to apply to the vertical axis and inflate
    // every single-line config input to ~220px+. They must render compact;
    // the multiline_secret textarea keeps a reasonable editable height.
    for (const key of ["endpoint", "workspace"]) {
      const box = await card.locator(`[data-ext-config-field="${key}"]`).boundingBox();
      assert.ok(box && box.height > 0 && box.height < 44,
        `config input "${key}" height should be compact, got ${box && box.height}px`);
    }
    const pemBox = await card.locator('[data-ext-config-field="private_pem"]').boundingBox();
    assert.ok(pemBox && pemBox.height >= 44 && pemBox.height < 200,
      `multiline_secret textarea height out of reasonable range, got ${pemBox && pemBox.height}px`);

    await card.locator('[data-ext-config-field="api_key"]').fill(secretVal);
    await card.locator('[data-ext-config-field="private_pem"]').fill(pemVal);
    await card.locator('[data-ext-config-save="hook-ext"]').click();

    await card.locator('[data-ext-secret-badge="api_key"]').waitFor({ timeout: 10000 });
    await card.locator('[data-ext-secret-badge="private_pem"]').waitFor({ timeout: 10000 });
    assert.equal(await card.locator('[data-ext-config-field="api_key"]').inputValue(), "", "secret input cleared after save");
    assert.equal(await card.locator('[data-ext-config-field="private_pem"]').inputValue(), "", "multiline_secret cleared after save");
    assert.equal(await card.locator('[data-ext-config-field="endpoint"]').inputValue(), "https://api.example.org");

    const pageHTML = await sframe.locator("body").innerHTML();
    assert.ok(!pageHTML.includes(secretVal), "raw secret must never appear in page DOM");
    assert.ok(!pageHTML.includes("BROWSER_PEM_SECRET"), "raw multiline secret must never appear in page DOM");
    for (const raw of apiBodies) {
      assert.ok(!raw.includes(secretVal), "raw secret must never appear in API responses");
      assert.ok(!raw.includes("BROWSER_PEM_SECRET"), "raw multiline secret must never appear in API responses");
    }

    // Config feedback survives refresh and offers working inline lifecycle actions.
    await panel.locator(".ext-banner").filter({hasText: "restarted automatically"}).waitFor();
    for (const action of ["restart_required", "retry_recommended"]) {
      await card.locator('[data-ext-config-field="workspace"]').fill("config-" + action);
      await card.locator('[data-ext-config-save="hook-ext"]').click();
      const banner = card.locator('[data-ext-config-apply="' + action + '"]');
      await banner.waitFor();
      await banner.locator("button").click();
      await banner.waitFor({state: "detached"});
    }

    // 7. Test connection -> reauth_required status badge + challenge_asset_blob_id image renders!
    await card.locator('[data-ext-test="hook-ext"]').click();
    const reauthBox = card.locator('[data-ext-reauth="hook-ext"]');
    await reauthBox.waitFor({ timeout: 15000 });
    const badgeClass = await card.locator('[data-ext-status-badge="hook-ext"]').getAttribute("class");
    assert.ok(badgeClass.includes("reauth_required"), `expected reauth_required badge class, got ${badgeClass}`);

    const challengeImg = reauthBox.locator("[data-ext-reauth-img]");
    await challengeImg.waitFor();
    await page.waitForFunction(
      () => {
        const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
        const doc = iframe && iframe.contentDocument;
        const img = doc && doc.querySelector("[data-ext-reauth-img]");
        return img && img.complete && img.naturalWidth > 0 && img.naturalHeight > 0;
      },
      null,
      { timeout: 10000 }
    );
    const qrText = await reauthBox.locator("[data-ext-reauth-qr]").textContent();
    assert.equal(qrText, "ws-test-qr://phase3");

    // 8. Submit interactive re-auth code -> clears challenge prompt.
    await reauthBox.locator('[data-ext-reauth-field="otp"]').fill("654321");
    await reauthBox.locator('[data-ext-reauth-submit="hook-ext"]').click();
    await page.waitForFunction(
      () => {
        const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
        const doc = iframe && iframe.contentDocument;
        return doc && !doc.querySelector('[data-ext-reauth="hook-ext"]');
      },
      null,
      { timeout: 15000 }
    );

    // 9. Zero horizontal overflow & zero page errors.
    const overflow = await page.evaluate(() => {
      const iframe = document.querySelector("#workflow-settings[open] #workflow-settings-card > iframe");
      const doc = iframe && iframe.contentDocument;
      return doc ? doc.documentElement.scrollWidth - doc.documentElement.clientWidth : 0;
    });
    assert.ok(overflow <= 1, `unexpected horizontal overflow: ${overflow}px`);
    assert.deepEqual(pageErrors, [], `unexpected page errors: ${pageErrors.join("; ")}`);

    console.log("EXTENSION_SETTINGS_BROWSER_OK");
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
