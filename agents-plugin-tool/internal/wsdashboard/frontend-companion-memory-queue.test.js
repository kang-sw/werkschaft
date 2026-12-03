const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

// Minimal harness: the queue module only needs the shared state/fetch helpers,
// so stub WsSettingsCompanionShared and drive render/retry/approve directly.
function harness(handler) {
  const state = {
    pendingItems: null, pendingLoading: false, pendingFailed: false, pendingDrafts: new Map(),
    pendingBusyId: 0, memoryFeedback: null, soulData: { soulId: "s1", pendingCount: 0 }
  };
  const calls = [];
  const win = {
    WsSettingsCompanionShared: {
      state,
      fetchJson: async (url, init) => {
        calls.push({ url, init });
        const out = await handler(url, init);
        return { ok: out.status >= 200 && out.status < 300, status: out.status, data: out.body };
      },
      extractErrorMessage: (_res, fallback) => fallback,
      attachHoldConfirm: (_ctx, btn, opts) => { btn.holdConfirm = opts.onConfirm; }
    }
  };
  vm.runInContext(
    fs.readFileSync(path.join(__dirname, "assets", "dashboard-settings-companion-memory-queue.js"), "utf8"),
    vm.createContext({ window: win })
  );
  return { mq: win.WsSettingsCompanionMemoryQueue, state, calls };
}

function node(tag, cls, text) {
  const n = {
    tag, className: cls || "", textContent: text === undefined ? "" : String(text),
    dataset: {}, attrs: {}, children: [], listeners: {}, disabled: false,
    setAttribute(k, v) { this.attrs[k] = String(v); },
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); },
    append(...k) { this.children.push(...k.filter(Boolean)); },
    all() { return this.children.flatMap(c => [c, ...c.all()]); },
    text() { return this.textContent + this.children.map(c => c.text()).join(""); }
  };
  return n;
}

function makeCtx(over = {}) {
  const ctx = {
    tr: (k) => k, el: node,
    button: (cls, text, onClick) => { const b = node("button", cls, text); if (onClick) b.addEventListener("click", onClick); return b; },
    rerender: () => { ctx.rerenders++; }, rerenders: 0,
    onAttentionChange: () => { ctx.attention++; }, attention: 0,
    ...over
  };
  return ctx;
}
const tick = () => new Promise(r => setImmediate(r));
const find = (root, key) => root.all().filter(n => Object.hasOwn(n.dataset, key));

test("approvals tab renders an error with a retry button after a failed fetch, and retry reloads", async () => {
  let fail = true;
  const h = harness(async () => fail
    ? { status: 500, body: { error: "boom" } }
    : { status: 200, body: { items: [{ id: 4, content: "ok", target: "profile.md" }] } });
  const ctx = makeCtx();
  h.mq.loadPendingItems(ctx.rerender, false, ctx.onAttentionChange);
  await tick(); await tick();
  assert.equal(h.state.pendingFailed, true);

  const pane = h.mq.renderMemoryApprovalsTab(ctx, true, "k");
  const err = find(pane, "companionPendingError");
  assert.equal(err.length, 1, "error box rendered");
  assert.equal(err[0].attrs.role, "alert");
  assert.match(err[0].text(), /js\.settings\.companion\.memory\.load_failed/);
  assert.equal(find(pane, "companionPendingList").length, 0);
  assert.equal(pane.text().includes("approvals_empty"), false, "no misleading empty state");

  fail = false;
  const before = h.calls.length;
  const retry = find(pane, "companionPendingRetry")[0];
  retry.listeners.click[0]();
  await tick(); await tick();
  assert.equal(h.calls.length, before + 1, "retry refetches despite pendingFailed");
  assert.equal(h.state.pendingFailed, false);
  assert.equal(h.state.pendingItems.length, 1);
  assert.equal(find(h.mq.renderMemoryApprovalsTab(ctx, true, "k"), "companionPendingList").length, 1);
});

test("approve and discard reload pending items and notify attention", async () => {
  const h = harness(async (url) => {
    if (url.endsWith("/approve") || url.endsWith("/discard")) return { status: 200, body: {} };
    return { status: 200, body: { items: [] } };
  });
  h.state.pendingItems = [{ id: 1, content: "a", target: "profile.md" }, { id: 2, content: "b", target: "profile.md" }];
  const ctx = makeCtx();
  const pane = h.mq.renderMemoryApprovalsTab(ctx, true, "k");
  const base = ctx.attention;
  await find(pane, "companionPendingApprove")[0].listeners.click[0]();
  await tick(); await tick();
  assert.ok(ctx.attention > base, "approve notifies attention via the pending reload");
  const afterApprove = ctx.attention;
  await find(pane, "companionPendingDiscard")[1].holdConfirm();
  await tick(); await tick();
  assert.ok(ctx.attention > afterApprove, "discard notifies attention via the pending reload");
});
