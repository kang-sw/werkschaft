"use strict";
// Drive Home and the shared installer through the same classic scripts as the
// dashboard. All requests, clipboard writes and time stay inside this fixture.
const test = require("node:test");
const assert = require("node:assert/strict");
const { flush } = require("./onboarding-fake-dom.cjs");
const { open, NS, q, qa, reads, chapter } = require("./onboarding-test-helpers.cjs");

const AUTH = "/api/account/harness-auth/";
const STATUS = AUTH + "status";
const RESCAN = "/api/account/harness-binary/rescan";
const INSTALL = "/api/harness/codex/install";
const preview = { host_os: "darwin", shell: "sh", command: "example-installer", can_run: true };
const card = (p, id) => q(p, `.wob-card[data-harness=${id}]`);
const opener = (p, id = "codex") => q(p, `[data-harness-install=${id}]`);
const dialog = p => q(p, "dialog.ws-install-dialog");
const writes = p => p.log.filter(c => c.method !== "GET").map(c => [c.method, c.url, c.body]);

function attempt(state, reason = "", id = "1") {
  return { attempt: id, state, reason, elapsed_ms: 1000, log_tail: "fixture output" };
}
function provider(harness, extra = {}) {
  return { harness, available: true, probed: false, sign_in: { state: "idle" },
    install: { ...preview, can_run: false }, ...extra };
}
async function tick(p) {
  p.clock.advance(900);
  await flush();
}
async function remote(t, snapshot, routes = {}) {
  const copied = [];
  const p = open({
    local: false, search: "?onboarding=1", navigator: { clipboard: { writeText: text => copied.push(text) } },
    routes: { [STATUS]: () => snapshot, ...routes }
  });
  t.after(() => {
    NS(p).unmount();
    assert.equal(p.clock.count(), 0);
    for (const { method, url } of p.log) {
      if (method === "GET") assert.equal(url, STATUS);
      else {
        assert.equal(method, "POST");
        assert.ok([RESCAN, AUTH + "start", AUTH + "complete", AUTH + "cancel", AUTH + "reverify"].includes(url), url);
      }
    }
  });
  await flush();
  assert.equal(chapter(p), "harness");
  assert.equal(reads(p, STATUS), 1);
  return { p, copied };
}

for (const harness of ["claude", "agy"]) {
  test(`remote ${harness} sign-in uses copy-only and completes from projected status`, async t => {
    const item = provider(harness, { auth_required: harness === "agy" });
    const ref = { harness, attempt: "a1" };
    const sign = { ...ref, mode: "browser", state: "waiting", authorize_url: "https://example.invalid/login",
      stdin_ready: harness === "claude", callback_ready: harness === "agy" };
    const { p } = await remote(t, { providers: [item] }, {
      ["POST " + AUTH + "start"]: { status: 202, body: sign },
      ["POST " + AUTH + "complete"]: { status: 202, body: sign }
    });
    assert.equal(card(p, harness).dataset.state, harness === "agy" ? "signin" : "unknown");
    card(p, harness).querySelector(".wob-primary").click();
    await flush();
    assert.equal(q(p, "[data-onboarding-attempt] a").href, sign.authorize_url);
    const form = q(p, ".wob-paste");
    form.querySelector("input").value = " fixture-code ";
    form.dispatchEvent({ type: "submit" });
    await flush();
    item.sign_in = { ...ref, state: "succeeded" };
    await tick(p);
    assert.match(card(p, harness).querySelector(".wob-feedback").text(), /signin_done/);
    assert.equal(p.clock.count(), 0);
    assert.deepEqual(writes(p), [
      ["POST", AUTH + "start", { harness, copy_only: true }],
      ["POST", AUTH + "complete", { ...ref, input: "fixture-code" }]
    ]);
  });
}

test("remote Codex redraws for each device field independently and never offers paste", async t => {
  const ref = { harness: "codex", attempt: "a2" };
  const sign = { ...ref, state: "waiting", mode: "device_auth", stdin_ready: true, callback_ready: true };
  const snapshot = { providers: [provider("codex"), provider("agy")] };
  const { p } = await remote(t, snapshot, {
    ["POST " + AUTH + "start"]: { status: 202, body: sign },
    ["POST " + AUTH + "cancel"]: { status: 202, body: { ...ref, state: "cancelling" } }
  });
  assert.equal(card(p, "codex").dataset.state, "unknown");
  card(p, "codex").querySelector(".wob-primary").click();
  await flush();
  assert.equal(q(p, "[data-onboarding-reverify]").disabled, true);
  assert.equal(q(p, ".wob-paste, .wob-device-code, .wob-attempt a"), null);
  snapshot.sign_in = { ...sign, verify_url: "https://example.invalid/device" };
  await tick(p);
  assert.equal(q(p, ".wob-attempt a").href, snapshot.sign_in.verify_url);
  assert.equal(q(p, ".wob-paste, .wob-device-code"), null);
  snapshot.sign_in.user_code = "TEST-CODE";
  await tick(p);
  assert.equal(q(p, ".wob-device-code").text(), snapshot.sign_in.user_code);
  assert.equal(q(p, ".wob-paste"), null);
  q(p, ".wob-cancel").click();
  await flush();
  assert.equal(p.clock.count(), 0);
  assert.deepEqual(writes(p), [
    ["POST", AUTH + "start", { harness: "codex", mode: "device_auth", copy_only: true }],
    ["POST", AUTH + "cancel", ref]
  ]);
});

test("only remote agy can reverify, replacing one provider and polling until probed", async t => {
  const snapshot = { providers: ["claude", "codex", "agy"].map(id => provider(id)) };
  const { p } = await remote(t, snapshot, {
    ["POST " + AUTH + "reverify"]: { status: 202, body: provider("agy", { probing: true }) }
  });
  assert.deepEqual(qa(p, "[data-onboarding-reverify]").map(n => n.dataset.onboardingReverify), ["agy"]);
  q(p, "[data-onboarding-reverify]").click();
  await flush();
  assert.equal(q(p, "[data-onboarding-reverify]").disabled, true);
  assert.equal(qa(p, ".wob-card").length, 3);
  snapshot.providers[2] = provider("agy", { probed: true, auth_required: true });
  await tick(p);
  assert.equal(card(p, "agy").dataset.state, "signin");
  assert.equal(q(p, "[data-onboarding-reverify]").disabled, false);
  assert.equal(p.clock.count(), 0);
  assert.deepEqual(writes(p), [["POST", AUTH + "reverify", { harness: "agy" }]]);
});

test("remote Home ignores local privileges, paths and logs even in misleading snapshots", async t => {
  const fields = { available: false, install: preview, install_attempt: attempt("running"),
    configured_override: "host-only", binary_path: "host-only", auth_required: true };
  const missing = provider("codex", fields);
  const broken = provider("agy", { ...fields, binary_source: "missing_override" });
  const ready = provider("claude", { ...fields, available: true, probed: true, auth_required: false });
  const { p, copied } = await remote(t, { providers: [missing, broken, ready], pi_runtime: { installed: true } }, {
    ["POST " + RESCAN]: { providers: [provider("codex"), broken, ready] }
  });
  const checkBoundary = () => {
    assert.equal(q(p, "[data-harness-install], .ws-install-chip, .ws-install-log, dialog, [data-onboarding-open-account], [data-onboarding-tier-toggle], .wob-pi, .wob a"), null);
    assert.doesNotMatch(q(p, ".wob").text(), /host-only|fixture output|open_account/);
    assert.match(card(p, "agy").text(), /js\.harness_install\.remote_override/);
    assert.equal(card(p, "agy").querySelector(".wob-primary, [data-onboarding-reverify]"), null);
    assert.equal(p.clock.count(), 0);
  };
  checkBoundary();
  assert.equal(card(p, "codex").querySelector(".wob-primary"), null);
  assert.equal(qa(p, ".ws-install-actions button").length, 1, "copy is the only installer action");
  const copy = card(p, "codex").querySelector(".ws-install-actions button");
  assert.match(copy.text(), /copy_host\|macOS/);
  copy.click();
  await flush();
  assert.deepEqual(copied, [preview.command]);
  q(p, "[data-onboarding-rescan=agy]").click();
  await flush();
  checkBoundary();
  assert.equal(card(p, "codex").dataset.state, "unknown");
  assert.equal(reads(p, STATUS), 1, "rescan supplies its own projected status");
  assert.deepEqual(writes(p), [["POST", RESCAN, {}]]);
});

const localItem = (extra = {}) => provider("codex", { available: false, install: preview, ...extra });
const accepted = view => ({ status: 202, body: { ok: true, data: { install_attempt: view } } });
async function local(t, providers, routes = {}) {
  const p = open({ routes: {
    "/support/choices": { harnesses: providers.map(({ harness, available }) => ({ harness, available })) },
    "/api/account/status": { harness_auth: providers },
    [STATUS]: () => ({ providers }),
    ...routes
  } });
  t.after(() => NS(p).unmount());
  await flush();
  assert.equal(chapter(p), "harness");
  return p;
}
function action(p, key) {
  const control = qa(p, ".ws-install-row button").find(b => b.text() === "js.harness_install." + key);
  assert.ok(control, "missing dialog button " + key);
  return control;
}

test("local Home needs explicit can_run and keeps the old hint without a preview", async t => {
  const p = await local(t, [
    localItem({ install: undefined }),
    provider("agy", { available: false, install_attempt: attempt("running") }),
    provider("claude", { available: false, install: { ...preview, can_run: "true" }, install_attempt: attempt("running") })
  ]);
  assert.match(card(p, "codex").text(), /missing_hint/);
  assert.ok(q(p, "[data-onboarding-rescan=codex]"));
  assert.equal(q(p, "[data-harness-install], .ws-install-chip, .ws-install-log"), null);
  await tick(p);
  assert.equal(reads(p, STATUS), 0);
  assert.deepEqual(writes(p), []);
});

test("an older daemon's install 404 leaves manual commands and rescan without another start", async t => {
  const p = await local(t, [localItem()], { ["POST " + INSTALL]: { status: 404, body: "not found" } });
  opener(p).click();
  assert.equal(q(p, ".ws-install-command code").text(), preview.command);
  assert.match(q(p, ".ws-install-shell").text(), /macOS/);
  action(p, "start").click();
  await flush();
  assert.match(dialog(p).text(), /js\.harness_install\.unsupported/);
  assert.equal(q(p, ".ws-install-command code").text(), preview.command);
  assert.equal(q(p, ".ws-install-primary"), null);
  action(p, "close").click();
  assert.equal(opener(p), null);
  assert.match(card(p, "codex").text(), /js\.harness_install\.manual/);
  assert.ok(q(p, "[data-onboarding-rescan=codex]"));
  await tick(p);
  assert.equal(reads(p, STATUS), 0);
  assert.deepEqual(writes(p), [["POST", INSTALL, {}]]);
});

for (const reason of ["prompt_required", "timeout", "install_failed"]) {
  test(`restored ${reason} shows the matching reason and permits retry`, async t => {
    const p = await local(t, [localItem({ install_attempt: attempt("failed", reason) })]);
    opener(p).click();
    assert.equal(q(p, ".ws-install-fail span").text(), "js.harness_install." + reason);
    assert.equal(action(p, "retry").disabled, false);
    assert.deepEqual(writes(p), []);
  });
}

test("409 reconciles the global lock, then retry and cancel send only empty objects", async t => {
  const codex = localItem({ install_attempt: attempt("failed", "network") });
  const other = provider("claude", { available: false, install: preview });
  const providers = [codex, other];
  let reconcile;
  const firstStatus = new Promise(resolve => { reconcile = resolve; });
  let starts = 0, polls = 0;
  const p = await local(t, providers, {
    [STATUS]: () => ++polls === 1 ? firstStatus : { providers },
    ["POST " + INSTALL]: () => {
      if (++starts === 1) {
        other.install_attempt = attempt("running", "", "2");
        return { status: 409, body: { ok: false, error: { code: "install_in_progress" } } };
      }
      return accepted(attempt("starting", "", "3"));
    },
    ["POST " + INSTALL + "/cancel"]: accepted(attempt("cancelling", "", "3"))
  });
  opener(p).click();
  assert.match(q(p, ".ws-install-fail").text(), /js\.harness_install\.network/);
  action(p, "retry").click();
  await flush();
  assert.match(dialog(p).text(), /js\.harness_install\.busy/);
  assert.equal(action(p, "retry").disabled, true);
  action(p, "retry").click();
  assert.equal(starts, 1);
  assert.equal(polls, 1);
  reconcile({ providers });
  await flush();
  assert.equal(action(p, "retry").disabled, true);
  assert.equal(opener(p, "claude").disabled, false, "progress stays accessible for the active install");
  other.install_attempt = attempt("failed", "timeout", "2");
  await tick(p);
  assert.equal(action(p, "retry").disabled, false);
  action(p, "retry").click();
  await flush();
  assert.equal(opener(p, "claude").disabled, true);
  action(p, "cancel").click();
  await flush();
  assert.equal(action(p, "cancel").disabled, true);
  codex.install_attempt = attempt("cancelled", "cancelled", "3");
  await tick(p);
  assert.match(q(p, ".ws-install-warning").text(), /js\.harness_install\.cancelled/);
  assert.equal(action(p, "retry").disabled, false);
  assert.equal(opener(p, "claude").disabled, false);
  assert.deepEqual(writes(p), [["POST", INSTALL, {}], ["POST", INSTALL, {}], ["POST", INSTALL + "/cancel", {}]]);
});

test("undetected success keeps recovery visible through rescan errors and a missing override", async t => {
  const item = localItem({ install_attempt: attempt("succeeded") });
  let response = { status: 500, body: { error: "unavailable" } };
  const p = await local(t, [item], {
    ["POST " + RESCAN]: () => response,
    ["POST " + AUTH + "start"]: { status: 202, body: { state: "starting", harness: "codex", attempt: "a3" } }
  });
  opener(p).click();
  assert.match(q(p, ".ws-install-warning").text(), /js\.harness_install\.undetected/);
  assert.equal(q(p, ".ws-install-run"), null);
  action(p, "rescan").click();
  await flush();
  assert.match(dialog(p).text(), /js\.harness_install\.rescan_error/);
  response = { harness_auth: [{ ...item, binary_source: "missing_override" }] };
  action(p, "rescan").click();
  await flush();
  assert.match(q(p, ".ws-install-warning").text(), /js\.harness_install\.override/);
  assert.equal(q(p, ".ws-install-link").href, "/settings?section=account");
  assert.equal(card(p, "codex").dataset.state, "missing_override");
  response = { harness_auth: [{ ...item, available: true, binary_source: "path", version: "1.2.3" }] };
  action(p, "rescan").click();
  await flush();
  assert.match(q(p, ".ws-install-success").text(), /1\.2\.3/);
  assert.equal(card(p, "codex").dataset.state, "ready");
  action(p, "close").click();
  opener(p).click();
  action(p, "sign_in").click();
  await flush();
  assert.equal(dialog(p), null);
  assert.ok(q(p, "[data-onboarding-attempt=codex]"));
  assert.deepEqual(writes(p), [
    ["POST", RESCAN, {}], ["POST", RESCAN, {}], ["POST", RESCAN, {}], ["POST", AUTH + "start", { harness: "codex" }]
  ]);
});

test("a restored install updates in place, polls while visible and aborts on teardown", async t => {
  const item = localItem({ install_attempt: attempt("running") });
  const providers = [item, provider("agy", { probed: true })];
  let response = { providers };
  const p = await local(t, providers, { [STATUS]: () => response });
  const original = card(p, "codex");
  opener(p).click();
  const log = q(p, ".ws-install-output");
  assert.equal(log.text(), item.install_attempt.log_tail);
  item.install_attempt.elapsed_ms = 4200;
  item.install_attempt.log_tail = "<b>progress</b>";
  p.clock.advance(399);
  assert.equal(reads(p, STATUS), 0);
  p.clock.advance(501);
  await flush();
  assert.equal(reads(p, STATUS), 1);
  assert.equal(card(p, "codex"), original);
  assert.equal(q(p, ".ws-install-output"), log);
  assert.equal(log.text(), item.install_attempt.log_tail);
  assert.equal(q(p, ".ws-install-run time").text(), "00:04");
  action(p, "background").click();
  assert.equal(dialog(p), null);
  await tick(p);
  assert.equal(reads(p, STATUS), 2);
  const hide = hidden => {
    p.doc.hidden = hidden;
    p.doc.visibilityState = hidden ? "hidden" : "visible";
    p.doc.dispatchEvent({ type: "visibilitychange" });
  };
  hide(true);
  await tick(p);
  assert.equal(reads(p, STATUS), 2);
  assert.equal(p.clock.count(), 0);
  response = { status: 503, body: {} };
  hide(false);
  await flush();
  assert.equal(reads(p, STATUS), 3);
  opener(p).click();
  assert.match(dialog(p).text(), /js\.harness_install\.status_error/);
  let resolve;
  response = new Promise(done => { resolve = done; });
  await tick(p);
  assert.equal(reads(p, STATUS), 4);
  const request = p.log.at(-1);
  assert.equal(request.url, STATUS);
  assert.equal(request.opts.signal.aborted, false);
  NS(p).unmount();
  assert.equal(request.opts.signal.aborted, true);
  resolve({ providers });
  await tick(p);
  assert.equal(reads(p, STATUS), 4);
  assert.equal(dialog(p), null);
  assert.equal(p.doc.listenerCount("visibilitychange"), 0);
  assert.equal(p.win.listenerCount("keydown"), 0);
  assert.equal(p.clock.count(), 0);
  assert.deepEqual(writes(p), []);
});
