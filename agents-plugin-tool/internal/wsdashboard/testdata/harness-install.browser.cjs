"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const ko = require("../../wsi18n/tables/ko.json");

const { login, previews, shots } = JSON.parse(fs.readFileSync(0, "utf8"));
const origin = new URL(login).origin;
const { applyDefaultTimeouts, homeFrame, stubRoutes, toc } = require("./onboarding-browser-helpers.cjs")(origin);
const label = key => ko["js.harness_install." + key];
const open = (frame, name) => frame.locator('[data-harness-install="' + name + '"]');
const dialog = frame => frame.locator("dialog.ws-install-dialog[open]");
const action = (modal, key) => modal.getByRole("button", { name: label(key), exact: true });
const auth = "/api/account/harness-auth/";
const rescan = "/api/account/harness-binary/rescan";
const install = "/api/harness/claude/install";

async function capture(target, name) {
  if (!shots) return;
  await target.evaluate(() => document.fonts.ready);
  await target.screenshot({ animations: "disabled", path: path.join(shots, "actual-" + name + ".png") });
}

function running(id, preview) {
  return { attempt: String(id), state: "running", reason: "", elapsed_ms: 0, log_tail: "PS> " + preview.command };
}

// Each page has its own in-memory daemon responses. Drive changes through the
// next real status poll or rescan, without calling into the installed scripts.
async function fixture(context, remote = false) {
  const page = await context.newPage();
  applyDefaultTimeouts(page);
  const problems = [], writes = [];
  page.on("pageerror", error => problems.push(error.name));
  const providers = Object.entries(previews).map(([harness, preview]) => ({
    harness, available: false, binary_source: "not_found", probed: false,
    install: { ...preview, can_run: !remote }, sign_in: { state: "idle" },
  }));
  const provider = name => providers.find(p => p.harness === name);
  const claude = provider("claude"), codex = provider("codex");
  const state = { nextStart: 202, signIn: { state: "idle" } };
  const account = () => ({
    loopback_peer: true, harness_auth: providers, pi_runtime: { installed: true, version: "0.73.1" },
    slots: {}, slot_sign_in: { state: "idle" }, sign_in: { state: "idle" },
    local_keys: [], openrouter: { configured: false },
  });
  const projected = () => ({ providers, sign_in: state.signIn });

  // Serve the same index without loopback capabilities for the remote view.
  // Server-side authorization and projection have separate HTTP tests.
  await page.route("**/*", async route => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== origin) return route.abort();
    if (remote && request.resourceType() === "document" && !url.pathname.startsWith("/api/")) {
      const response = await route.fetch();
      const body = (await response.text()).replace(/ data-(sysopen|can-control)="1"/g, "");
      return route.fulfill({ response, body });
    }
    const endpoint = url.pathname;
    if (endpoint === "/support/choices") {
      return route.fulfill({ json: { harnesses: providers.map(({ harness, available }) => ({ harness, available })) } });
    }
    if (!/^\/api\/(account|harness)\//.test(endpoint)) return route.fallback();
    if (request.method() === "GET") {
      if (!remote && endpoint === "/api/account/status") return route.fulfill({ json: account() });
      if (endpoint === auth + "status") return route.fulfill({ json: projected() });
    } else if (request.method() === "POST") {
      const body = request.postDataJSON();
      writes.push([endpoint, body]);
      if (endpoint === rescan) return route.fulfill({ json: remote ? projected() : account() });
      if (endpoint === auth + "start") {
        state.signIn = { harness: body.harness, attempt: "1", state: "waiting", mode: body.mode || "browser" };
        if (remote) Object.assign(state.signIn, { verify_url: "https://example.invalid/device", user_code: "TEST-CODE" });
        provider(body.harness).sign_in = state.signIn;
        return route.fulfill({ status: 202, json: state.signIn });
      }
      if (!remote && (endpoint === install || endpoint === install + "/cancel")) {
        if (endpoint === install && state.nextStart === 409) {
          codex.install_attempt = running(2, previews.codex);
          return route.fulfill({ status: 409, json: { ok: false, error: { code: "install_in_progress" } } });
        }
        if (endpoint === install && state.nextStart === 404) return route.fulfill({ status: 404 });
        if (endpoint === install) claude.install_attempt = running(writes.length, previews.claude);
        else claude.install_attempt.state = "cancelling";
        return route.fulfill({ status: 202, json: { ok: true, data: { install_attempt: claude.install_attempt } } });
      }
    }
    problems.push(request.method() + " " + endpoint);
    return route.fulfill({ status: 403 });
  });
  async function finish() {
    await page.close();
    assert.deepEqual(problems, [], "unexpected account calls or uncaught page exceptions");
  }
  return { page, claude, codex, state, writes, finish };
}

async function checkModal(modal) {
  const box = await modal.evaluate(node => {
    const r = node.getBoundingClientRect();
    return { modal: node.matches(":modal"), width: r.width, height: r.height,
      dx: Math.abs(r.left + r.right - innerWidth), dy: Math.abs(r.top + r.bottom - innerHeight),
      overflow: node.scrollWidth > node.clientWidth || node.scrollHeight > node.clientHeight };
  });
  assert.ok(box.modal && box.width >= 480 && box.width <= 540 && box.height < 400, JSON.stringify(box));
  assert.ok(box.dx < 3 && box.dy < 3 && !box.overflow, JSON.stringify(box));
}

async function homeFlow(context) {
  const { page, claude, codex, state, writes, finish } = await fixture(context);
  await page.goto(origin, { waitUntil: "domcontentloaded" });
  const home = await homeFrame(page);
  await toc(home, "harness").click();
  const panel = home.locator(".wob-harness");
  const trigger = open(home, "claude"), modal = dialog(home);
  const primary = modal.locator(".ws-install-primary");
  await trigger.waitFor();
  await capture(panel, "home");
  await home.evaluate(() => document.fonts.ready);
  const cards = panel.locator(".wob-cards");
  const before = await cards.boundingBox();
  await trigger.click();
  await checkModal(modal);
  assert.deepEqual(await cards.boundingBox(), before, "confirm must not displace the cards");
  assert.deepEqual(writes, [], "the command preview needs explicit confirmation");
  assert.equal(await modal.locator(".ws-install-command code").textContent(), previews.claude.command);
  assert.match(await modal.locator(".ws-install-shell").textContent(), /Windows.*PowerShell/);
  await capture(modal, "confirm");

  await primary.click();
  await modal.locator(".ws-install-output").filter({ hasText: previews.claude.command }).waitFor();
  await checkModal(modal);
  await capture(modal, "running");
  await page.keyboard.press("Escape");
  await modal.waitFor({ state: "detached" });
  assert.equal(await trigger.evaluate(button => button === document.activeElement), true);
  assert.equal(await open(home, "codex").isDisabled(), true);
  assert.equal(await open(home, "agy").isDisabled(), true);
  const activeCard = cards.locator('[data-harness="claude"]');
  assert.equal(await activeCard.locator('.wob-card-head .ws-install-chip[data-tone="active"]').innerText(), label("installing"));
  assert.equal(await activeCard.locator(".wob-chip, .wob-card-acts .ws-install-chip").count(), 0);
  assert.deepEqual(await cards.boundingBox(), before, "background installation must not displace the cards");
  await capture(panel, "background");
  await trigger.click();
  await modal.locator(".ws-install-link").click();
  await trigger.click();
  assert.deepEqual(writes, [[install, {}]], "closing or re-entering must not cancel or start again");

  Object.assign(claude.install_attempt, { elapsed_ms: 4200, log_tail: "<b>설치 중</b>" });
  await modal.locator("time").filter({ hasText: "00:04" }).waitFor();
  assert.equal(await modal.locator(".ws-install-output").innerText(), "<b>설치 중</b>");
  Object.assign(claude.install_attempt, { state: "failed", reason: "install_failed" });
  await modal.locator(".ws-install-fail").filter({ hasText: label("install_failed") }).waitFor();

  // A second viewer won the race between displaying Retry and submitting it.
  state.nextStart = 409;
  await action(modal, "retry").click();
  await modal.getByText(label("busy"), { exact: true }).waitFor();
  await panel.locator('[data-harness="codex"] .ws-install-chip[data-tone="active"]').waitFor();
  assert.equal(await action(modal, "retry").isDisabled(), true);
  state.nextStart = 202;
  codex.install_attempt.state = "cancelled";
  await action(modal, "retry").click();
  await action(modal, "cancel").click();
  await modal.locator(".ws-install-run").filter({ hasText: label("cancelling") }).waitFor();
  assert.deepEqual(writes.at(-1), [install + "/cancel", {}]);
  Object.assign(claude.install_attempt, { state: "cancelled", reason: "cancelled" });
  await modal.locator(".ws-install-warning").filter({ hasText: label("cancelled") }).waitFor();

  await action(modal, "retry").click();
  await modal.locator(".ws-install-run").waitFor();
  claude.install_attempt.state = "succeeded";
  const warning = modal.locator(".ws-install-warning");
  await warning.filter({ hasText: label("undetected") }).waitFor();
  Object.assign(claude, { binary_source: "missing_override", configured_override: "/old/claude" });
  await action(modal, "rescan").click();
  await warning.filter({ hasText: label("override") }).waitFor();
  assert.equal(await modal.locator("a.ws-install-link").getAttribute("href"), "/settings?section=account");
  Object.assign(claude, { binary_source: "path", configured_override: "", available: true, version: "1.2.3" });
  await action(modal, "rescan").click();
  await modal.locator(".ws-install-success").filter({ hasText: "1.2.3" }).waitFor();
  await modal.locator(".ws-install-close").click();
  await trigger.filter({ hasText: label("result") }).click();
  await action(modal, "sign_in").click();
  await home.locator('[data-onboarding-attempt="claude"]').waitFor();
  assert.deepEqual(writes.at(-1), [auth + "start", { harness: "claude" }]);
  await finish();
}

async function settingsFlow(context) {
  const { page, claude, state, writes, finish } = await fixture(context);
  await page.goto(origin + "/settings?section=account", { waitUntil: "domcontentloaded" });
  const settings = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
  const group = settings.locator('[data-account-group="harness"]');
  const modal = dialog(settings);
  await open(settings, "agy").waitFor();
  assert.equal(await group.locator("[data-binary-select]").count(), 3);
  await capture(group, "settings");

  await settings.locator('[data-binary-custom-toggle="codex"]').click();
  const draft = settings.locator('[data-binary-custom-input="codex"]');
  await draft.fill("/custom/codex");
  await open(settings, "claude").click();
  await checkModal(modal);
  await modal.locator(".ws-install-primary").click();
  await modal.locator(".ws-install-run").waitFor();
  claude.install_attempt.log_tail = "Checking path";
  await modal.locator(".ws-install-output").filter({ hasText: "Checking path" }).waitFor();
  assert.equal(await draft.inputValue(), "/custom/codex");

  // A stale explicit path must leave the candidate list and Auto repair usable.
  const candidate = { path: "/opt/bin/claude", source: "path", version: "2.0.4", recommended: true };
  Object.assign(claude, { binary_source: "missing_override", configured_override: "/old/claude",
    discovered_binaries: [candidate] });
  claude.install_attempt.state = "succeeded";
  await modal.getByText(label("override"), { exact: true }).waitFor();
  await modal.locator(".ws-install-link").click();
  const select = settings.locator('[data-binary-select="claude"]');
  assert.equal(await select.evaluate(node => node === document.activeElement), true);
  assert.equal(await select.inputValue(), "/old/claude");
  assert.equal(await settings.locator('[data-binary-missing-warn="claude"]').isVisible(), true);
  assert.equal(await settings.locator('[data-binary-restore-auto="claude"]').isEnabled(), true);
  const option = await select.locator('option[value="/opt/bin/claude"]').textContent();
  assert.ok(option.includes(candidate.version) && option.includes(ko["js.settings.account.binary_source_path"]));

  // Older daemon: manual copy and rescan survive the first 404.
  state.nextStart = 404;
  await open(settings, "claude").click();
  await action(modal, "retry").click();
  await modal.getByText(label("unsupported"), { exact: true }).waitFor();
  assert.equal(await modal.locator(".ws-install-primary").count(), 0);
  await action(modal, "copy").click();
  assert.equal(await group.evaluate(() => window.copied), previews.claude.command);
  await modal.locator(".ws-install-close").click();
  assert.equal(await group.locator("[data-harness-install]").count(), 0);
  assert.equal(await settings.locator('[data-binary-rescan="codex"]').isEnabled(), true);
  assert.deepEqual(writes, [[install, {}], [install, {}]]);
  await finish();
}

async function remoteFlow(context) {
  const { page, codex, writes, finish } = await fixture(context, true);
  await page.goto(origin, { waitUntil: "domcontentloaded" });
  const home = await homeFrame(page, { allowPage0: true });
  const panel = home.locator(".wob-remote .wob-harness");
  const card = panel.locator('[data-harness="codex"]');
  const copy = card.locator(".ws-install-actions button");
  await copy.waitFor();
  await capture(panel, "remote");
  assert.equal(await home.locator("[data-harness-install], .ws-install-log, .ws-install-dialog, .wob-pi, .wob-toc, [data-onboarding-tier-toggle]").count(), 0);
  assert.match(await copy.innerText(), /Windows/);
  await copy.click();
  assert.equal(await home.evaluate(() => window.copied), previews.codex.command);
  Object.assign(codex, { available: true, binary_source: "path" });
  await card.locator("[data-onboarding-rescan]").click();
  await card.locator(".wob-primary").click();
  await card.locator(".wob-device-code").filter({ hasText: "TEST-CODE" }).waitFor();
  assert.equal(await card.locator(".wob-paste").count(), 0);
  assert.equal(await card.locator(".wob-attempt a").getAttribute("href"), "https://example.invalid/device");
  assert.deepEqual(writes, [[rescan, {}], [auth + "start", { harness: "codex", mode: "device_auth", copy_only: true }]]);
  await finish();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({
      locale: "ko-KR", colorScheme: "dark", reducedMotion: "reduce", viewport: { width: 1440, height: 900 }, serviceWorkers: "block",
    });
    const response = await context.request.get(login, {
      headers: { Accept: "text/html" }, maxRedirects: 0,
    }).catch(() => null);
    assert.equal(response?.status(), 303, "isolated dashboard sign-in");
    await context.addInitScript(() => {
      Object.defineProperty(navigator, "clipboard", { value: { writeText: async text => { window.copied = text; } } });
    });
    await stubRoutes(context);
    for (const flow of [homeFlow, settingsFlow, remoteFlow]) {
      console.log("Checking " + flow.name);
      await flow(context);
    }
  } finally {
    await browser.close();
  }
})();
