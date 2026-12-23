const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [login, shotsDir, mockupHtmlPath] = process.argv.slice(2);
const origin = new URL(login).origin;
const { homeFrame, toc, applyDefaultTimeouts } = require("./onboarding-browser-helpers.cjs")(origin, shotsDir);
const settingsFrameSel = "#workflow-settings[open] #workflow-settings-card > iframe";

function initialState() {
  return {
    codexInstalled: false,
    overrides: {
      claude: "",
      codex: "",
      agy: "/opt/old/bin/agy",
    },
    discovered: {
      claude: [
        { path: "/Users/demo/.local/bin/claude", source: "heuristic", version: "1.0.34", recommended: true },
        { path: "/opt/homebrew/bin/claude", source: "path", version: "1.0.30", recommended: false },
      ],
      codex: [],
      agy: [
        { path: "/Users/demo/.local/bin/agy", source: "heuristic", version: "0.4.2", recommended: true },
      ],
    },
    slots: {
      claude: [
        { id: "default", label: "Default", kind: "default", active: true, signed_in: true, config_dir: "/Users/demo/.claude" },
      ],
    },
    requests: [],
    errors: [],
    consoleErrors: [],
  };
}

function resolveHarnessEntry(state, harness, label, extra = {}) {
  const override = state.overrides[harness] || "";
  const list = state.discovered[harness] || [];
  if (override) {
    if (override.includes("/old/") || override.includes("missing")) {
      return {
        harness, label, available: false,
        configured_override: override, binary_path: "", binary_source: "missing_override", version: "",
        discovered_binaries: list, ...extra,
      };
    }
    const found = list.find(c => c.path === override);
    return {
      harness, label, available: true,
      configured_override: override, binary_path: override, binary_source: "explicit",
      version: found ? found.version : "custom",
      discovered_binaries: list, ...extra,
    };
  }
  const top = list[0];
  if (top) {
    return {
      harness, label, available: true,
      configured_override: "", binary_path: top.path, binary_source: top.source, version: top.version || "",
      discovered_binaries: list, ...extra,
    };
  }
  return {
    harness, label, available: false,
    configured_override: "", binary_path: "", binary_source: "not_found", version: "",
    discovered_binaries: [], ...extra,
  };
}

function buildAccountStatus(state) {
  return {
    loopback_peer: true,
    openrouter: { configured: false },
    openai: null,
    openai_ready: false,
    sign_in: { state: "idle" },
    slot_sign_in: { state: "idle" },
    consent_prompt: 0,
    local_keys: [],
    slots: state.slots,
    slot_login_modes: { claude: ["browser"], codex: ["browser", "device_auth"], agy: ["browser"] },
    harness_auth: [
      resolveHarnessEntry(state, "claude", "Claude Code"),
      resolveHarnessEntry(state, "codex", "Codex CLI"),
      resolveHarnessEntry(state, "agy", "Antigravity", { single_slot: true, probed: false, auth_required: false }),
    ],
    pi_runtime: {
      installed: true,
      binary_path: "/Users/demo/.cache/ws/pi-runtime/node_modules/.bin/pi",
      version: "0.60.0",
    },
  };
}

function buildSupportChoices(state) {
  const status = buildAccountStatus(state);
  return {
    harnesses: status.harness_auth.map(h => ({
      harness: h.harness,
      available: h.available,
      lead: h.harness === "claude" && h.available,
      error: h.available ? "" : (h.binary_source === "missing_override" ? "configured path missing" : h.harness + ": executable not found"),
      models: h.available ? [{ id: "default", display_name: "Default", thinking: true }] : [],
      efforts: ["low", "medium", "high"],
    })),
  };
}

async function applyTheme(page, theme) {
  await Promise.all(page.frames().map(f =>
    f.evaluate(t => { document.documentElement.setAttribute("data-theme", t); }, theme).catch(() => {})
  ));
}

async function openHomeHarnesses(page) {
  const home = await homeFrame(page);
  await toc(home, "harness").waitFor();
  await toc(home, "harness").click();
  await home.locator('.wob-card[data-harness="claude"]').waitFor();
  return home;
}

async function captureMockup(context, dir) {
  const page = await context.newPage();
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(pathToFileURL(mockupHtmlPath).href, { waitUntil: "networkidle" });
  await page.locator(".acc-prov").first().waitFor();

  // Settings Option A — dark & light
  await page.locator('[data-view="settings"]').click();
  await page.locator('[data-layout="A"]').click();
  await page.locator('#seg-theme [data-theme="dark"]').click();
  await page.locator(".acc-grp").screenshot({ path: path.join(dir, "mockup-settings-dark.png") });
  await page.locator('#seg-theme [data-theme="light"]').click();
  await page.locator(".acc-grp").screenshot({ path: path.join(dir, "mockup-settings-light.png") });

  // Onboarding — dark & light
  await page.locator('[data-view="onboarding"]').click();
  await page.locator(".wob-cards").waitFor();
  await page.locator('#seg-theme [data-theme="dark"]').click();
  await page.locator(".wob").screenshot({ path: path.join(dir, "mockup-onboarding-dark.png") });
  await page.locator('#seg-theme [data-theme="light"]').click();
  await page.locator(".wob").screenshot({ path: path.join(dir, "mockup-onboarding-light.png") });
  await page.close();
}

(async () => {
  if (shotsDir) await fs.mkdir(shotsDir, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });

  try {
    if (shotsDir && mockupHtmlPath) {
      await captureMockup(context, shotsDir);
    }

    const state = initialState();
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    page.on("pageerror", err => state.errors.push(err.message));
    page.on("console", msg => {
      if (msg.type() === "error" && !/status of 422/.test(msg.text())) {
        state.consoleErrors.push(msg.text());
      }
    });

    await context.route(/\/tracker\/stores(?:\?|$)/, r => r.fulfill({ status: 200, json: { rev: 1, stores: [] } }));
    await context.route(/\/rail\/usage(?:\?|$)/, r => r.fulfill({ status: 200, json: { entries: [], warnPercent: 80, critPercent: 95 } }));
    await context.route(/\/api\/locks(?:\?|$)/, r => r.fulfill({ status: 200, json: { pool: { active: 0, limit: 0 }, running: [], queued: [], history: [] } }));
    await context.route(/\/api\/alerts\/history(?:\?|$)/, r => r.fulfill({ status: 200, json: { entries: [] } }));
    await context.route(/\/support\/choices(?:\?|$)/, r => r.fulfill({ status: 200, json: buildSupportChoices(state) }));
    await context.route(/\/api\/config\/snapshot(?:\?|$)/, async route => {
      const resp = await route.fetch();
      const data = await resp.json();
      for (const h of ["claude", "codex", "agy"]) {
        const key = "dashboard.harness_binary_" + h;
        const entry = Array.isArray(data.entries) && data.entries.find(e => e.key === key);
        if (entry) {
          entry.value = state.overrides[h];
          entry.source_scope = state.overrides[h] ? "global" : "builtin";
          if (Array.isArray(entry.layers)) {
            const g = entry.layers.find(l => l.scope === "global");
            if (g) {
              g.present = !!state.overrides[h];
              g.value = state.overrides[h] || undefined;
              g.selected = state.overrides[h] ? state.overrides[h] : undefined;
            }
          }
        }
      }
      await route.fulfill({ status: 200, json: data });
    });
    await context.route(/\/api\/config\/(set|reset)(?:\?|$)/, async route => {
      const body = JSON.parse(route.request().postData() || "{}");
      const m = /^dashboard\.harness_binary_(claude|codex|agy)$/.exec(body.key || "");
      if (m) {
        state.overrides[m[1]] = route.request().url().includes("/reset") ? "" : String(body.value || "").trim();
        state.requests.push({ url: new URL(route.request().url()).pathname, body });
      }
      const resp = await route.fetch();
      await route.fulfill({ response: resp });
    });
    await context.route(/\/api\/account\/status(?:\?|$)/, r => r.fulfill({ status: 200, json: buildAccountStatus(state) }));
    await context.route(/\/api\/account\/harness-binary\/select(?:\?|$)/, async route => {
      const body = JSON.parse(route.request().postData() || "{}");
      state.requests.push({ url: "/api/account/harness-binary/select", body });
      if (body.path && body.path.includes("missing")) {
        await route.fulfill({ status: 422, json: { error: "binary_path_invalid", message: "executable not found" } });
        return;
      }
      state.overrides[body.harness] = body.path || "";
      await route.fulfill({ status: 200, json: buildAccountStatus(state) });
    });
    await context.route(/\/api\/account\/harness-binary\/rescan(?:\?|$)/, async route => {
      state.requests.push({ url: "/api/account/harness-binary/rescan", body: {} });
      state.codexInstalled = true;
      state.discovered.codex = [
        { path: "/opt/homebrew/bin/codex", source: "path", version: "0.91.0", recommended: true },
      ];
      await route.fulfill({ status: 200, json: buildAccountStatus(state) });
    });

    // 1. Load Home (Onboarding Step 1: Harnesses) and capture dark & light
    await page.goto(login, { waitUntil: "domcontentloaded" });
    let home = await openHomeHarnesses(page);
    await home.locator('.wob-card[data-harness="codex"][data-state="missing"]').waitFor();
    await home.locator('.wob-card[data-harness="agy"][data-state="missing_override"]').waitFor();

    // Verify Onboarding ready binary info & missing_override distinct badge/note
    const claudeFound = await home.locator('.wob-card[data-harness="claude"] .wob-found').textContent();
    assert.match(claudeFound, /\/Users\/demo\/\.local\/bin\/claude/);
    assert.match(claudeFound, /1\.0\.34/);
    const agyCardText = await home.locator('.wob-card[data-harness="agy"]').textContent();
    assert.match(agyCardText, /\/opt\/old\/bin\/agy/);
    assert.equal(await home.locator('.wob-card[data-harness="agy"] .wob-chip').getAttribute("data-tone"), "warn");

    if (shotsDir) {
      // Collapse inline tier drawer so screenshot focuses on the 3 harness cards + Pi row like the mockup
      const tierToggle = home.locator('[data-onboarding-tier-toggle="claude"]');
      if (await tierToggle.isVisible() && (await tierToggle.getAttribute("aria-expanded")) === "true") {
        await tierToggle.click();
      }
      await applyTheme(page, "dark");
      await home.locator(".wob").screenshot({ path: path.join(shotsDir, "live-onboarding-dark.png") });
      await applyTheme(page, "light");
      await home.locator(".wob").screenshot({ path: path.join(shotsDir, "live-onboarding-light.png") });
      await applyTheme(page, "dark");
    }

    // 2. Open Settings -> Account directly via Onboarding missing_override link!
    await home.locator('[data-onboarding-open-account="agy"]').click();
    const frame = page.frameLocator(settingsFrameSel);
    await frame.locator('[data-account-row="slots-claude"]').waitFor();
    await frame.locator('[data-account-row="slots-codex"]').waitFor();
    await frame.locator('[data-account-row="slots-agy"]').waitFor();

    // Capture Settings -> Account Option A dark & light BEFORE mutating state
    if (shotsDir) {
      await applyTheme(page, "dark");
      await frame.locator('[data-account-group="harness"]').screenshot({ path: path.join(shotsDir, "live-settings-dark.png") });
      await applyTheme(page, "light");
      await frame.locator('[data-account-group="harness"]').screenshot({ path: path.join(shotsDir, "live-settings-light.png") });
      await applyTheme(page, "dark");
    }

    // 3. Flow B: Option A dropdown switching persists & updates resolved path/source/version
    const claudeOptions = await frame.locator('[data-binary-select="claude"] option').allTextContents();
    assert.equal(claudeOptions.length, 4);
    assert.match(claudeOptions[1], /Recommended/);
    assert.doesNotMatch(claudeOptions[2], /Recommended/);

    await frame.locator('[data-binary-select="claude"]').selectOption("/opt/homebrew/bin/claude");
    await frame.locator('[data-binary-picker="claude"][data-binary-state="explicit"]').waitFor();
    assert.match(await frame.locator('[data-binary-picker="claude"]').textContent(), /\/opt\/homebrew\/bin\/claude/);

    // Verify Account -> Settings catalog sync (Adapters -> Dashboard -> CLI Binaries)
    await frame.locator('[data-settings-section="adapters"]').click();
    await frame.locator('.subtab').nth(2).click();
    const claudeCatalogInput = frame.locator('[data-config-key="dashboard.harness_binary_claude"] input');
    await claudeCatalogInput.waitFor();
    assert.equal(await claudeCatalogInput.inputValue(), "/opt/homebrew/bin/claude");
    await frame.locator('[data-settings-section="account"]').click();
    await frame.locator('[data-binary-picker="claude"][data-binary-state="explicit"]').waitFor();

    // 4. Flow C: Missing override shows amber warning with no silent fallback, Restore Auto restores Auto
    assert.ok(await frame.locator('[data-binary-picker="agy"].is-broken').isVisible());
    assert.ok(await frame.locator('[data-binary-missing-warn="agy"]').isVisible());
    await frame.locator('[data-binary-restore-auto="agy"]').click();
    await frame.locator('[data-binary-picker="agy"][data-binary-state="auto"]').waitFor();
    assert.match(await frame.locator('[data-binary-picker="agy"]').textContent(), /\/Users\/demo\/\.local\/bin\/agy/);

    // 5. Flow D: Custom path relative & server-422 inline errors without saving, valid absolute saves
    await frame.locator('[data-binary-custom-toggle="codex"]').click();
    await frame.locator('[data-binary-custom-input="codex"]').fill("relative/codex");
    await frame.locator('[data-binary-custom-apply="codex"]').click();
    await frame.locator('[data-binary-error="codex"]').waitFor();
    assert.match(await frame.locator('[data-binary-error="codex"]').textContent(), /absolute/i);

    await frame.locator('[data-binary-custom-input="codex"]').fill("/bad/missing/codex");
    await frame.locator('[data-binary-custom-apply="codex"]').click();
    await frame.locator('[data-binary-error="codex"]').waitFor();
    assert.match(await frame.locator('[data-binary-error="codex"]').textContent(), /executable not found/);

    await frame.locator('[data-binary-custom-input="codex"]').fill("/usr/local/bin/codex");
    await frame.locator('[data-binary-custom-apply="codex"]').click();
    await frame.locator('[data-binary-picker="codex"][data-binary-state="explicit"]').waitFor();
    assert.match(await frame.locator('[data-binary-picker="codex"]').textContent(), /\/usr\/local\/bin\/codex/);

    // Reset Codex back to Auto (still not_found before rescan) and test Rescan in Settings
    await frame.locator('[data-binary-select="codex"]').selectOption("");
    await frame.locator('[data-binary-picker="codex"][data-binary-state="not_found"]').waitFor();
    await frame.locator('[data-binary-rescan="codex"]').click();
    await frame.locator('[data-binary-picker="codex"][data-binary-state="auto"]').waitFor();
    assert.match(await frame.locator('[data-binary-picker="codex"]').textContent(), /\/opt\/homebrew\/bin\/codex/);

    // 6. Close settings modal, reset Codex to not_found, test Onboarding Rescan!
    await frame.locator("[data-settings-close]").click();
    state.codexInstalled = false;
    state.discovered.codex = [];
    state.overrides.codex = "";
    await page.goto(origin + "/", { waitUntil: "domcontentloaded" });
    home = await openHomeHarnesses(page);
    await home.locator('.wob-card[data-harness="codex"][data-state="missing"]').waitFor();
    await home.locator('[data-onboarding-rescan="codex"]').click();
    await home.locator('.wob-card[data-harness="codex"][data-state="ready"]').waitFor();
    assert.match(await home.locator('.wob-card[data-harness="codex"] .wob-found').textContent(), /\/opt\/homebrew\/bin\/codex/);
    await home.locator('[data-onboarding-rescan-status="ok"]').waitFor();

    assert.deepEqual(state.errors, [], "no uncaught page errors");
    assert.deepEqual(state.consoleErrors, [], "no console errors");
    console.log("PASS: harness binary picker Chromium E2E + captures complete");
  } finally {
    await browser.close();
  }
})();
