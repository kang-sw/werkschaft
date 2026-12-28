"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");

const assetsDir = path.join(__dirname, "..", "assets");
const statusSrc = readAssetSource("wsdashboard", "dashboard-composer-status.js");
const inputSrc = fs.readFileSync(path.join(assetsDir, "dashboard-composer-input.js"), "utf8");
const actionsSrc = fs.readFileSync(path.join(assetsDir, "dashboard-actions.js"), "utf8");
const convoCss = readAssetSource("wsdashboard", "dashboard-composer.css");
const tmplSrc = fs.readFileSync(path.join(assetsDir, "dashboard.tmpl"), "utf8");

function extractSteerAllSection(src) {
  const start = src.indexOf("  function steerHeld(btn) {");
  const end = src.indexOf("\n  // applySent marks each board item", start);
  assert.ok(start >= 0 && end > start, "dashboard-composer-status.js steer section not found");
  return src.slice(start, end);
}

function createHarness(opts) {
  const options = opts || {};
  const posts = [];
  const warnNotes = [];
  let mutationCb = null;
  let heldNodes = [];
  let layoutReads = 0;

  const lbl = {
    textContent: "전부 즉시 보내기",
  };
  const kbd = { textContent: "" };
  const attrs = {};
  const steerAllBtn = {
    id: "convo-steer-all-btn",
    hidden: true,
    disabled: false,
    querySelector(sel) { return sel === ".d-convo-steer-all-lbl" ? lbl : kbd; },
    setAttribute(key, value) { attrs[key] = value; },
    get offsetHeight() { layoutReads++; return 28; },
    getBoundingClientRect() { layoutReads++; return { width: 120, height: 28 }; },
  };
  const convlive = { id: "r-convlive" };

  const i18n = options.table || {
    "js.steer_all": "전부 즉시 보내기",
    "js.steer_all.count": "전부 즉시 보내기 ({0})",
    "js.steer_all.fail": "전부 전환하지 못함: {0}",
  };
  function wsT(key) {
    const s = Object.prototype.hasOwnProperty.call(i18n, key) ? i18n[key] : key;
    const a = arguments;
    return s.replace(/\{(\d+)\}/g, function (m, i) {
      return Number(i) + 1 < a.length ? String(a[Number(i) + 1]) : m;
    });
  }

  function FakeMutationObserver(cb) {
    mutationCb = cb;
    return { observe() {} };
  }

  const sandbox = {
    outbox: [], outboxSync() {}, outboxDrop() {}, outboxAdoptSteered() {},
    isMacPlatform: options.isMacPlatform || false,
    liveMode: options.liveMode !== false,
    $: (id) => (id === "convo-steer-all-btn" ? steerAllBtn : id === "r-convlive" ? convlive : null),
    doc: {
      querySelector: () => ({ getAttribute: () => options.canSteer }),
      querySelectorAll(sel) {
        if (sel === "#r-convlive [data-steer]") return heldNodes.slice();
        return [];
      },
    },
    MutationObserver: FakeMutationObserver,
    wsT,
    post(route, body, done) {
      posts.push({ route, body, done });
    },
    noteWarn(msg) { warnNotes.push(msg); },
    Array,
    String,
  };
  sandbox.globalThis = sandbox;

  const section = extractSteerAllSection(statusSrc);
  const trailer = ";globalThis.__api = { syncSteerAll, steerAllHeld };";
  vm.runInNewContext(section + trailer, sandbox, { filename: "dashboard-steer-all.js" });

  return {
    api: sandbox.__api,
    btn: steerAllBtn,
    lbl,
    kbd,
    attrs,
    posts,
    warnNotes,
    setHeldButtons(arr) { heldNodes = arr; },
    triggerMutation() { if (mutationCb) mutationCb([]); },
    get layoutReads() { return layoutReads; },
  };
}

test("syncSteerAll toggles visibility, count label, and ignores exec notices / already-steered", () => {
  const h = createHarness();

  // 0 un-steered user held messages (e.g. only exec-notice or already-steered .steertag).
  h.setHeldButtons([]);
  h.api.syncSteerAll();
  assert.equal(h.btn.hidden, true);
  assert.equal(h.btn.disabled, false);

  // 1 held message: shown without count suffix.
  const b1 = { disabled: false, getAttribute: () => "e1" };
  h.setHeldButtons([b1]);
  h.triggerMutation();
  assert.equal(h.btn.hidden, false);
  assert.equal(h.lbl.textContent, "전부 즉시 보내기");

  // 3 held messages (including optimistic bubbles inserted into #r-convlive): shows count.
  const b2 = { disabled: false, getAttribute: () => "e2" };
  const b3 = { disabled: false, getAttribute: () => "e3" };
  h.setHeldButtons([b1, b2, b3]);
  h.triggerMutation();
  assert.equal(h.btn.hidden, false);
  assert.equal(h.lbl.textContent, "전부 즉시 보내기 (3)");

  // Back to 0: hidden again.
  h.setHeldButtons([]);
  h.triggerMutation();
  assert.equal(h.btn.hidden, true);
  assert.equal(h.layoutReads, 0, "syncSteerAll must never force layout reads");
});

test("steerAllHeld disables buttons, posts steer-all, handles silent success, idempotent 0, and failure", () => {
  const h = createHarness();
  const b1 = { disabled: false };
  const b2 = { disabled: false };
  h.setHeldButtons([b1, b2]);
  h.api.syncSteerAll();

  // Click -> disables steer-all and all per-message [data-steer] buttons.
  h.api.steerAllHeld(h.btn);
  assert.equal(h.btn.disabled, true);
  assert.equal(b1.disabled, true);
  assert.equal(b2.disabled, true);
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].route, "steer-all");

  // Failure -> re-enables all buttons and warns.
  h.posts[0].done(false, "board-replaced");
  assert.equal(h.btn.disabled, false);
  assert.equal(b1.disabled, false);
  assert.equal(b2.disabled, false);
  assert.deepEqual(h.warnNotes, ["전부 전환하지 못함: board-replaced"]);

  // Success with count > 0 -> no success toast.
  h.api.steerAllHeld(h.btn);
  assert.equal(h.posts.length, 2);
  h.setHeldButtons([]);
  h.posts[1].done(true, { ok: true, count: 2 });
  assert.equal(h.btn.hidden, true);
  assert.equal(h.btn.disabled, false);

  // Success with count === 0 (idempotent race) -> no duplicate ok toast.
  h.setHeldButtons([b1]);
  h.api.syncSteerAll();
  h.api.steerAllHeld(h.btn);
  h.setHeldButtons([]);
  h.posts[2].done(true, { ok: true, count: 0 });
  assert.equal(h.btn.hidden, true);
});

test("CSS, template, input, and delegated action contracts for #convo-steer-all-btn", () => {
  assert.match(tmplSrc, /id="convo-bottom-btn"[\s\S]*?<button type="button" id="convo-steer-all-btn" class="d-convo-steer-all"[^>]*hidden>/);
  assert.match(convoCss, /\.dgrid \.convo-shell\s*>\s*\.d-convo-steer-all\s*\{[^}]*grid-area:\s*convo;[^}]*align-self:\s*end;[^}]*justify-self:\s*start;[^}]*margin:\s*0 0 18px 10px;/);
  assert.match(convoCss, /\.dgrid \.convo-shell\s*>\s*\.d-convo-steer-all\[hidden\]\s*\{\s*display:\s*none\s*!important;\s*\}/);
  assert.match(convoCss, /\.dgrid\[data-tab="board"\] \.convo-shell\s*>\s*\.d-convo-steer-all/);
  assert.match(convoCss, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.d-convo-steer-all/);
  assert.match(inputSrc, /route === "steer" \|\| route === "steer-all"/);
  assert.match(actionsSrc, /t\.closest\("#convo-steer-all-btn"\)[\s\S]*steerAllHeld\(u\)/);
});

const deliverySrc = readAssetSource("wsdashboard", "dashboard-composer-delivery.js");
function flushHarness() {
  const calls = [], warnings = [], resets = [];
  const ctx = {
    rid: "one", liveMode: true, outbox: [], ctext: { value: "" }, cmdSel: null,
    bselections: [], bmentions: [], closeRequests: [], stagedActions: [], validStagedActions: x => x || [], wpicks: [], wconsoles: [], voiceInput: false, imgs: [],
    textRefs: [], textFiles: [], binFiles: [], chipList: () => [], topicNotes: () => [],
    held: 0, heldButton: {}, doc: { querySelector: () => null, querySelectorAll() { return Array(ctx.held).fill(ctx.heldButton); } },
    steerAllBtn: {}, steerAllHeld(btn, done) { calls.push("steer-all"); if (done) done(true); },
    onSessionReset(fn) { resets.push(fn); },
    outboxUnsent() { return ctx.outbox.some(m => !m.acked); },
    sendMessage(done, opts) {
      calls.push({ kind: "message", steer: !!(opts && opts.steer) });
      ctx.completeSend = (accepted = true, steered = false) => {
        if (accepted) {
          const entry = { acked: false, steered: false };
          ctx.outbox.push(entry);
          ctx.finishOutbox = (okSteered = steered) => {
            entry.acked = true;
            entry.steered = !!okSteered;
            if (ctx.composerFlush && opts && opts.steer) {
              if (okSteered) ctx.composerFlush.steerSent = true;
              else ctx.composerFlush.steerFallback = true;
            }
          };
        }
        if (done) done(accepted);
      };
    },
    noteWarn(s) { warnings.push(s); },
  };
  Object.assign(ctx, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; }
  });
  vm.createContext(ctx);
  vm.runInContext(statusSrc.slice(statusSrc.indexOf("  function composerCanSteer("), statusSrc.indexOf("  var steerAllBtn")), ctx);
  vm.runInContext(deliverySrc.slice(deliverySrc.indexOf("  var composerFlush"), deliverySrc.indexOf("  var studioSendPending")), ctx);
  const messageCount = () => calls.filter(c => c.kind === "message").length;
  return { ctx, calls, messageCount, warnings, reset() { resets.forEach(fn => fn()); } };
}
test("sendAndSteerAll with draft sends steer:true in 1 HTTP call when no other un-steered bubbles exist", () => {
  const { ctx, calls } = flushHarness();
  ctx.ctext.value = "ship now";
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, [{ kind: "message", steer: true }]);
  ctx.completeSend(true);
  ctx.finishOutbox(true);
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, [{ kind: "message", steer: true }]);
});
test("sendAndSteerAll with draft also steers remaining un-steered bubbles when present", () => {
  const { ctx, calls } = flushHarness();
  ctx.held = 1;
  ctx.ctext.value = "ship now";
  ctx.sendAndSteerAll();
  ctx.completeSend(true);
  ctx.finishOutbox(true);
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true }]);
});
test("sendAndSteerAll with draft falls back to steer-all when old daemon omits steered:true", () => {
  const { ctx, calls } = flushHarness();
  ctx.ctext.value = "ship now";
  ctx.sendAndSteerAll();
  ctx.completeSend(true);
  ctx.finishOutbox(false);
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, [{ kind: "message", steer: true }, "steer-all"]);
});
test("flush waits for every message acknowledgement even before any SSE held nodes", () => {
  const { ctx, calls } = flushHarness();
  ctx.ctext.value = "draft";
  ctx.outbox.push({ acked: false });
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, []);
  ctx.outbox[0].acked = true;
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true }]);
  ctx.completeSend();
  assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true }]);
  ctx.outbox[1].acked = true;
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true }, "steer-all"]);
});
test("real outboxAcked sets steerFallback when an un-steered in-flight entry acks without a DOM bubble before a steered draft", () => {
  const calls = [];
  const ctx = {
    rid: "one", liveMode: true, outbox: [], ctext: { value: "" }, cmdSel: null,
    bselections: [], bmentions: [], closeRequests: [], stagedActions: [], validStagedActions: x => x || [], wpicks: [], wconsoles: [], voiceInput: false, imgs: [],
    textRefs: [], textFiles: [], binFiles: [], chipList: () => [], topicNotes: () => [],
    imgSeq: 0, txtSeq: 0, binSeq: 0, imgTrash: {}, OUTBOX_LINGER: 30000, Date, Array, setTimeout: () => 1, clearTimeout() {},
    doc: { querySelector: () => null, querySelectorAll: () => [] },
    steerAllBtn: {}, steerAllHeld(btn, done) { calls.push("steer-all"); if (done) done(true); },
    onSessionReset() {}, outboxUnrow() {}, outboxSync() {}, followConvo() {},
    saveDraft() {}, release() {}, boardFlushViewed() {}, lastUserEntry: () => "u1",
    outboxBubble: () => ({ parentNode: null }),
    outboxUnsent() { return ctx.outbox.some(m => !m.acked); },
    sendMessage(done, opts) {
      calls.push({ kind: "message", steer: !!(opts && opts.steer) });
      const entry = { acked: false, body: { text: "M2", steer: !!(opts && opts.steer) }, pics: [], user: "u1" };
      ctx.outbox.push(entry);
      if (done) done(true);
    },
  };
  Object.assign(ctx, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; }
  });
  vm.createContext(ctx);
  vm.runInContext(statusSrc.slice(statusSrc.indexOf("  function composerCanSteer("), statusSrc.indexOf("  var steerAllBtn")), ctx);
  vm.runInContext(deliverySrc.slice(deliverySrc.indexOf("  var composerFlush"), deliverySrc.indexOf("  var studioSendPending")), ctx);
  vm.runInContext(deliverySrc.slice(deliverySrc.indexOf("  function outboxAcked("), deliverySrc.indexOf("  function outboxFail(")), ctx);

  // Case A: un-steered in-flight entry M1 (e.g. command dropped on ack -> zero [data-steer] DOM nodes)
  // acks during composerFlush before steered draft M2 acks with steered:true.
  const m1 = { acked: false, body: { command: "/status" }, pics: [], user: "u1" };
  ctx.outbox.push(m1);
  ctx.ctext.value = "M2";
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, []);
  ctx.outboxAcked(m1, "id-m1", false);
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true }]);
  const m2 = ctx.outbox[ctx.outbox.length - 1];
  ctx.outboxAcked(m2, "id-m2", true);
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true }]);

  // Case B: direct steered draft alone (no pre-existing un-steered in-flight entry) still uses 1 HTTP call.
  calls.length = 0;
  ctx.outbox.length = 0;
  ctx.ctext.value = "solo";
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, [{ kind: "message", steer: true }]);
  ctx.outboxAcked(ctx.outbox[0], "id-solo", true);
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, [{ kind: "message", steer: true }]);
});
test("pre-draft promotion waits for completion and failure leaves the draft retryable", () => {
  const { ctx, calls } = flushHarness();
  let settle;
  ctx.steerAllHeld = (btn, done) => { calls.push("steer-all"); settle = done; };
  ctx.held = 2;
  ctx.ctext.value = "third";
  ctx.sendAndSteerAll();
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all"]);
  settle(false);
  assert.equal(ctx.composerFlush, null);
  assert.equal(ctx.ctext.value, "third");
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, ["steer-all", "steer-all"]);
  settle(true);
  assert.deepEqual(calls, ["steer-all", "steer-all", { kind: "message", steer: true }]);
  ctx.completeSend();
  ctx.finishOutbox(true);
  ctx.pumpComposerFlush();
  assert.equal(ctx.composerFlush, null);
});
function useSendWrapper(ctx, calls) {
  ctx.deliverySequence = 0;
  ctx.sendMessageNow = opts => {
    if (!ctx.ctext.value) return;
    calls.push({ kind: "message", steer: !!(opts && opts.steer), text: ctx.ctext.value });
    ctx.ctext.value = "";
    ctx.deliverySequence++;
    const entry = { acked: false, body: { steer: !!(opts && opts.steer) } };
    ctx.outbox.push(entry);
    ctx.finishOutbox = () => {
      entry.acked = true;
      if (ctx.composerFlush) {
        if (entry.body.steer) ctx.composerFlush.steerSent = true;
        else ctx.composerFlush.steerFallback = true;
      }
      ctx.pumpComposerFlush();
    };
  };
  vm.runInContext(deliverySrc.slice(deliverySrc.indexOf("  var studioSendPending"), deliverySrc.indexOf("  function sendMessageNow(")), ctx);
}
for (const ok of [true, false]) {
  test("ordinary send cannot steal the draft during promotion, success=" + ok, () => {
    const { ctx, calls } = flushHarness();
    useSendWrapper(ctx, calls);
    let settle, accepted;
    ctx.steerAllHeld = (btn, done) => { calls.push("steer-all"); settle = done; };
    ctx.held = 2;
    ctx.ctext.value = "third";
    ctx.sendAndSteerAll();
    ctx.sendMessage(value => { accepted = value; });
    assert.equal(accepted, false);
    assert.equal(ctx.ctext.value, "third");
    assert.deepEqual(calls, ["steer-all"]);
    settle(ok);
    if (ok) {
      assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true, text: "third" }]);
      ctx.finishOutbox();
      assert.equal(ctx.composerFlush, null);
      ctx.pumpComposerFlush();
      assert.equal(calls.length, 2);
    } else {
      assert.equal(ctx.composerFlush, null);
      assert.equal(ctx.ctext.value, "third");
      ctx.sendMessage();
      ctx.finishOutbox();
      assert.deepEqual(calls, ["steer-all", { kind: "message", steer: false, text: "third" }]);
    }
  });
}
test("ordinary send remains available during a flush without a reserved draft", () => {
  const { ctx, calls } = flushHarness();
  useSendWrapper(ctx, calls);
  const earlier = { acked: false };
  ctx.outbox.push(earlier);
  ctx.sendAndSteerAll();
  ctx.ctext.value = "later";
  ctx.sendMessage();
  assert.deepEqual(calls, [{ kind: "message", steer: false, text: "later" }]);
  earlier.acked = true;
  ctx.finishOutbox();
  assert.deepEqual(calls, [{ kind: "message", steer: false, text: "later" }, "steer-all"]);
  assert.equal(ctx.composerFlush, null);
});
test("new held bubble during draft send triggers post-send promotion", () => {
  const { ctx, calls } = flushHarness();
  ctx.held = 1;
  ctx.ctext.value = "draft";
  ctx.sendAndSteerAll();
  ctx.completeSend();
  ctx.heldButton = {};
  ctx.finishOutbox(true);
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", { kind: "message", steer: true }, "steer-all"]);
});
test("steerAllHeld reports completion for success, error, and skipped requests", () => {
  const h = createHarness(), outcomes = [];
  const done = ok => outcomes.push(ok);
  h.api.steerAllHeld(null, done);
  h.api.steerAllHeld(h.btn, done);
  h.api.steerAllHeld(h.btn, done);
  h.posts[0].done(false, "network");
  h.api.steerAllHeld(h.btn, done);
  h.posts[1].done(true, { count: 0 });
  assert.deepEqual(outcomes, [false, false, false, true]);
});
test("empty flush is silent, steers held directly, and waits for client outbox", () => {
  const { ctx, calls, warnings } = flushHarness();
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, []);
  ctx.held = 2;
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, ["steer-all"]);
  ctx.outbox.push({ acked: false });
  ctx.sendAndSteerAll();
  assert.equal(calls.length, 1);
  ctx.outbox[0].acked = true;
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", "steer-all"]);
  assert.deepEqual(warnings, []);
});
test("routed flush skips steer-all without held, promotes un-pre-steered held once, and never double-promotes", () => {
  const { ctx, calls } = flushHarness();
  ctx.outbox.push({ acked: false });
  ctx.sendAndSteerAll();
  ctx.composerFlush.routed = true;
  ctx.outbox[0].acked = true;
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, []);

  ctx.held = 1;
  ctx.outbox.push({ acked: false });
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, []);
  ctx.composerFlush.routed = true;
  ctx.outbox[1].acked = true;
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all"]);

  ctx.ctext.value = "draft";
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, ["steer-all", "steer-all", { kind: "message", steer: true }]);
  ctx.composerFlush.routed = true;
  ctx.completeSend();
  ctx.outbox[2].acked = true;
  ctx.pumpComposerFlush();
  assert.deepEqual(calls, ["steer-all", "steer-all", { kind: "message", steer: true }]);
});
for (const cancel of ["reset", "rid", "failure", "paused"]) {
  test("flush cancels on " + cancel, () => {
    const { ctx, calls, reset } = flushHarness();
    ctx.ctext.value = "draft";
    ctx.sendAndSteerAll();
    if (cancel === "reset") reset();
    if (cancel === "rid") ctx.rid = "two";
    ctx.completeSend(cancel !== "failure");
    if (cancel === "paused") ctx.outbox[0].paused = true;
    ctx.pumpComposerFlush();
    ctx.outbox.forEach(m => { m.acked = true; m.paused = false; });
    ctx.pumpComposerFlush();
    assert.deepEqual(calls, [{ kind: "message", steer: true }]);
  });
}
test("non-live flush sends only a draft", () => {
  const { ctx, calls } = flushHarness();
  ctx.liveMode = false;
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, []);
  ctx.ctext.value = "!echo hello";
  ctx.sendAndSteerAll();
  assert.deepEqual(calls, [{ kind: "message", steer: false }]);
});
for (const field of ["bselections", "bmentions", "closeRequests", "stagedActions", "wpicks", "wconsoles", "imgs", "textRefs", "textFiles"]) {
  test("flush recognizes draft " + field, () => {
    const { ctx, calls } = flushHarness();
    ctx[field].push({});
    ctx.sendAndSteerAll();
    assert.deepEqual(calls, [{ kind: "message", steer: true }]);
  });
}

for (const outcome of ["saved", "abort", "switch", "exec"]) {
  test("Studio flush completion: " + outcome, async () => {
    let resolveSave, rejectSave, sent = 0, accepted;
    const save = new Promise((resolve, reject) => { resolveSave = resolve; rejectSave = reject; });
    const ctx = {
      rid: "one", composerInputEpoch: 0, deliverySequence: 0,
      location: { search: "?studio=1" },
      setTimeout, clearTimeout,
      author: { requestStudioBeforeSend: () => save },
      sendMessageNow() { sent++; if (outcome !== "exec") ctx.deliverySequence++; },
      noteWarn() {}, window: {},
    };
    Object.assign(ctx, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; }
  });
  vm.createContext(ctx);
  vm.runInContext(statusSrc.slice(statusSrc.indexOf("  function composerCanSteer("), statusSrc.indexOf("  var steerAllBtn")), ctx);
    const wrapper = deliverySrc.slice(deliverySrc.indexOf("  var studioSendPending"), deliverySrc.indexOf("  function sendMessageNow("))
      .replace('import("/s/companion-rig-studio-author.mjs")', 'Promise.resolve(author)');
    vm.runInContext(wrapper, ctx);
    ctx.sendMessage(value => { accepted = value; });
    await Promise.resolve();
    if (outcome === "switch") { ctx.rid = "two"; ctx.composerInputEpoch++; }
    if (outcome === "abort") rejectSave(new Error("cancelled"));
    else resolveSave();
    // Wait on the same save/race microtasks, without elapsed-time assumptions.
    for (let i = 0; i < 12; i++) await Promise.resolve();
    assert.equal(sent, outcome === "abort" || outcome === "switch" ? 0 : 1);
    if (outcome !== "switch") assert.equal(accepted, outcome === "saved");
  });
}

for (const locale of ["en", "ko"]) {
  for (const isMacPlatform of [false, true]) {
    test("steer-all shortcut and tooltip: " + locale + " macOS=" + isMacPlatform, () => {
      const table = JSON.parse(fs.readFileSync(path.join(__dirname, "../../wsi18n/tables", locale + ".json"), "utf8"));
      const h = createHarness({ table, isMacPlatform });
      const shortcut = isMacPlatform ? "⌘⇧↵" : "Ctrl+Shift+↵";
      assert.equal(h.kbd.textContent, shortcut);
      assert.equal(h.btn.title, table["js.steer_all.title"] + " (" + shortcut + ")");
      assert.equal(h.attrs["aria-keyshortcuts"], isMacPlatform ? "Meta+Shift+Enter" : "Control+Shift+Enter");
      h.setHeldButtons([{}, {}]);
      h.api.syncSteerAll();
      assert.equal(h.lbl.textContent, table["js.steer_all.count"].replace("{0}", "2"));
      assert.equal(h.kbd.textContent, shortcut, "count updates preserve hint");
      assert.ok(tmplSrc.includes('<kbd class="d-convo-steer-all-kbd" aria-hidden="true">Ctrl+Shift+↵</kbd>'));
      assert.match(convoCss, /d-convo-steer-all-kbd[^}]*--wb-muted-fg/);
    });
  }
}

for (const canSteer of ["0", "1", undefined]) {
  test("bulk visibility and admission honour capability=" + canSteer, () => {
    const h = createHarness({canSteer});
    h.setHeldButtons([{disabled: false}]);
    h.api.syncSteerAll();
    assert.equal(h.btn.hidden, canSteer === "0");
    let accepted;
    h.api.steerAllHeld(h.btn, ok => { accepted = ok; });
    assert.equal(h.posts.length, canSteer === "0" ? 0 : 1);
    if (canSteer === "0") assert.equal(accepted, false);
    else { h.posts[0].done(true, {count: 0}); assert.equal(accepted, true); }
  });
}
