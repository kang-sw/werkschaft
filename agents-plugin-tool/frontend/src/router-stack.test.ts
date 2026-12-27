import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

import { mount, validSnapshot, type FrameHost, type HandoffRef } from "./router-stack.ts";

class FakeClassList {
  private readonly set = new Set<string>();
  add(...names: string[]) { for (const n of names) if (n) this.set.add(n); }
  remove(...names: string[]) { for (const n of names) this.set.delete(n); }
  toggle(name: string, force?: boolean) {
    const on = force === undefined ? !this.set.has(name) : !!force;
    if (on) this.set.add(name);
    else this.set.delete(name);
    return on;
  }
  contains(name: string) { return this.set.has(name); }
}

class FakeStyle {
  private readonly props = new Map<string, string>();
  paddingBottom = "";
  setProperty(name: string, value: string) { this.props.set(name, value); }
  removeProperty(name: string) { this.props.delete(name); }
  getPropertyValue(name: string) { return this.props.get(name) ?? ""; }
}

class FakeElement {
  readonly tagName: string;
  id = "";
  className = "";
  textContent = "";
  title = "";
  type = "";
  hidden = false;
  scrollTop = 0;
  readonly dataset: Record<string, string> = {};
  readonly classList = new FakeClassList();
  readonly style = new FakeStyle();
  readonly attributes = new Map<string, string>();
  readonly children: FakeElement[] = [];
  parentNode: FakeElement | null = null;
  private readonly listeners = new Map<string, Array<(e: unknown) => void>>();

  constructor(tag: string) {
    this.tagName = tag.toUpperCase();
  }

  get isConnected() { return true; }
  get firstElementChild(): FakeElement | null { return this.children[0] ?? null; }
  get nextElementSibling(): FakeElement | null {
    if (!this.parentNode) return null;
    const idx = this.parentNode.children.indexOf(this);
    return idx >= 0 ? this.parentNode.children[idx + 1] ?? null : null;
  }
  setAttribute(name: string, value: string) {
    this.attributes.set(name, value);
    if (name === "class") this.className = value;
  }
  getAttribute(name: string) { return this.attributes.get(name) ?? null; }
  hasAttribute(name: string) { return this.attributes.has(name); }
  append(...nodes: FakeElement[]) {
    for (const node of nodes) {
      if (node.parentNode) node.remove();
      node.parentNode = this;
      this.children.push(node);
    }
  }
  insertBefore(node: FakeElement, ref: FakeElement | null) {
    if (node.parentNode) node.remove();
    node.parentNode = this;
    const idx = ref ? this.children.indexOf(ref) : -1;
    if (idx < 0) this.children.push(node);
    else this.children.splice(idx, 0, node);
    return node;
  }
  remove() {
    if (!this.parentNode) return;
    const idx = this.parentNode.children.indexOf(this);
    if (idx >= 0) this.parentNode.children.splice(idx, 1);
    this.parentNode = null;
  }
  replaceChildren(...nodes: FakeElement[]) {
    for (const c of this.children.splice(0)) c.parentNode = null;
    this.append(...nodes);
  }
  replaceWith(node: FakeElement) {
    if (!this.parentNode) return;
    const parent = this.parentNode;
    const idx = parent.children.indexOf(this);
    if (idx >= 0) {
      if (node.parentNode) node.remove();
      node.parentNode = parent;
      parent.children[idx] = node;
      this.parentNode = null;
    }
  }
  contains(node: unknown): boolean {
    if (node === this) return true;
    return this.children.some(c => c.contains(node));
  }
  focus() {}
  scrollIntoView() {}
  addEventListener(type: string, fn: (e: unknown) => void, opts?: { signal?: AbortSignal }) {
    if (opts?.signal?.aborted) return;
    const list = this.listeners.get(type) ?? [];
    list.push(fn);
    this.listeners.set(type, list);
    opts?.signal?.addEventListener("abort", () => {
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    });
  }
  dispatch(type: string, event: Record<string, unknown>) {
    for (const fn of [...(this.listeners.get(type) ?? [])]) fn(event);
  }
  matchesSelector(sel: string): boolean {
    if (sel.includes(",")) return sel.split(",").some(s => this.matchesSelector(s.trim()));
    if (sel === "button") return this.tagName === "BUTTON";
    if (sel === "[data-filter]") return "filter" in this.dataset;
    if (sel === "[data-act]") return "act" in this.dataset;
    if (sel === "[data-act=routing-cancel]") return this.dataset.act === "routing-cancel";
    if (sel === "[data-hact=focus]") return this.dataset.hact === "focus";
    if (sel === "[data-hact=restore]") return this.dataset.hact === "restore";
    if (sel.startsWith(".")) {
      const cls = sel.slice(1);
      return this.className.split(/\s+/).includes(cls) || this.classList.contains(cls);
    }
    return false;
  }
  closest(sel: string): FakeElement | null {
    let cur: FakeElement | null = this;
    while (cur) {
      if (cur.matchesSelector(sel)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }
  querySelector(sel: string): FakeElement | null {
    for (const child of this.children) {
      if (child.matchesSelector(sel)) return child;
      const found = child.querySelector(sel);
      if (found) return found;
    }
    return null;
  }
  querySelectorAll(sel: string): FakeElement[] {
    const out: FakeElement[] = [];
    for (const child of this.children) {
      if (child.matchesSelector(sel)) out.push(child);
      out.push(...child.querySelectorAll(sel));
    }
    return out;
  }
}

type WarnRecord = {
  message: string;
  options?: { onClick?: () => void; actions?: Array<{ label: string; run(): void }> };
};

function setupRouterHarness(fetchImpl: (url: string, init?: RequestInit) => Promise<Response>, frames?: FrameHost) {
  const prev = {
    window: globalThis.window,
    document: globalThis.document,
    Element: globalThis.Element,
    ResizeObserver: globalThis.ResizeObserver,
    fetch: globalThis.fetch,
    location: globalThis.location,
  };
  const ids = new Map<string, FakeElement>();
  const makeEl = (id: string, tag = "div") => {
    const node = new FakeElement(tag);
    node.id = id;
    ids.set(id, node);
    return node;
  };
  const dock = makeEl("erouter-dock");
  const scroll = makeEl("erouter-scroll");
  dock.append(scroll);
  makeEl("scbadge", "button");
  const pop = makeEl("sidecar-hist-pop");
  for (const f of ["all", "explore", "sidecar"]) {
    const tab = new FakeElement("button");
    tab.dataset.filter = f;
    const cnt = new FakeElement("span");
    cnt.className = "cnt";
    tab.append(cnt);
    pop.append(tab);
  }
  makeEl("spop-list");
  makeEl("spop-close", "button");
  makeEl("scbadge-cnt");
  makeEl("stack-active-cnt");
  makeEl("spop-stats");
  makeEl("convo");
  makeEl("convo-shell");
  makeEl("composer");
  makeEl("ctext", "textarea");

  const docListeners = new Map<string, Array<(e: unknown) => void>>();
  const winListeners = new Map<string, Array<(e: unknown) => void>>();
  const addListener = (map: Map<string, Array<(e: unknown) => void>>, type: string, fn: (e: unknown) => void, opts?: { signal?: AbortSignal }) => {
    if (opts?.signal?.aborted) return;
    const list = map.get(type) ?? [];
    list.push(fn);
    map.set(type, list);
    opts?.signal?.addEventListener("abort", () => {
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    });
  };
  const pendingWrites: Array<{ owner: string; key: string; fn: () => void }> = [];
  const scheduler = {
    readPhase() {},
    writePhase(fn: () => void, meta?: { owner?: string; key?: string }) {
      const owner = meta?.owner ?? "";
      const key = meta?.key ?? "";
      const existing = pendingWrites.findIndex(w => w.owner === owner && w.key === key);
      if (existing >= 0) pendingWrites[existing] = { owner, key, fn };
      else pendingWrites.push({ owner, key, fn });
    },
    cancelOwner(owner: string) {
      for (let i = pendingWrites.length - 1; i >= 0; i--) {
        if (pendingWrites[i]!.owner === owner) pendingWrites.splice(i, 1);
      }
    },
  };
  class FakeResizeObserver {
    observe() {}
    disconnect() {}
  }
  const fakeDoc = {
    body: new FakeElement("body"),
    activeElement: null as FakeElement | null,
    getElementById: (id: string) => ids.get(id) ?? null,
    createElement: (tag: string) => new FakeElement(tag),
    createElementNS: (_ns: string, tag: string) => new FakeElement(tag),
    addEventListener: (type: string, fn: (e: unknown) => void, opts?: { signal?: AbortSignal }) => addListener(docListeners, type, fn, opts),
  };
  const fakeLocation = { href: "http://localhost:8080/s/lead1", origin: "http://localhost:8080" };
  const fakeWin = {
    wsLayoutScheduler: scheduler,
    ResizeObserver: FakeResizeObserver,
    AbortController,
    WebSocket: function WebSocketStub() {},
    fetch: fetchImpl,
    location: fakeLocation,
    addEventListener: (type: string, fn: (e: unknown) => void, opts?: { signal?: AbortSignal }) => addListener(winListeners, type, fn, opts),
  };

  Object.assign(globalThis, {
    window: fakeWin,
    document: fakeDoc,
    Element: FakeElement,
    ResizeObserver: FakeResizeObserver,
    fetch: fetchImpl,
    location: fakeLocation,
  });

  const warns: WarnRecord[] = [];
  const openedSettings: string[] = [];
  let prefillOk = true;
  const prefills: string[] = [];
  const bridge: Parameters<typeof mount>[0] = {
    rid: "lead1",
    hidden: () => false,
    t: (key, ...args) => (args.length ? `${key}:${args.join(",")}` : key),
    pin: () => {},
    warn: (message, options) => { warns.push({ message, options }); },
    openSettings: href => { openedSettings.push(href); },
    prefill: text => { prefills.push(text); return prefillOk; },
    frames,
  };
  const ctl = mount(bridge);
  assert.ok(ctl, "mount should succeed with required DOM elements");

  const flush = async () => {
    for (let i = 0; i < 8; i++) {
      while (pendingWrites.length) {
        const next = pendingWrites.shift()!;
        next.fn();
      }
      await Promise.resolve();
      await Promise.resolve();
    }
  };

  const cleanup = () => {
    ctl.dispose();
    Object.assign(globalThis, prev);
  };

  return {
    ctl,
    scroll,
    dock,
    byId: (id: string) => ids.get(id)!,
    warns,
    openedSettings,
    bridge,
    prefills,
    setPrefillOk: (ok: boolean) => { prefillOk = ok; },
    emitDoc: (type: string) => { for (const fn of [...(docListeners.get(type) ?? [])]) fn({ type }); },
    flush,
    cleanup,
  };
}

function card(id: string, status: "running" | "done" | "failed" | "interrupted", extra: Record<string, unknown> = {}) {
  return {
    id,
    route: "explore_new",
    agent: "explore-a",
    query: "q-" + id,
    sent_at: 1700000000000,
    status,
    ...extra,
  };
}

test("validSnapshot accepts absent, legacy, and valid bounded runtime_failure sub_reason and rejects malformed shapes", () => {
  assert.equal(validSnapshot({ generation: "g1", revision: 0, cards: [] }), true);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "rf-1", reason: "classifier_execute_failed" },
  }), true);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "rf-1", reason: "explore_spec_failed", sub_reason: undefined },
  }), true);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "rf-1", reason: "explore_spec_failed", sub_reason: "tier_resolution" },
  }), true);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "rf-1", reason: "board_spec_failed", sub_reason: "parent_permission_ceiling" },
  }), true);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "a".repeat(256), reason: "r".repeat(128), sub_reason: "s".repeat(128) },
  }), true);
  assert.equal(validSnapshot({ generation: "g1", revision: 1, cards: [], runtime_failure: null }), false);
  assert.equal(validSnapshot({ generation: "g1", revision: 1, cards: [], runtime_failure: [] }), false);
  assert.equal(validSnapshot({ generation: "g1", revision: 1, cards: [], runtime_failure: { id: "", reason: "x" } }), false);
  assert.equal(validSnapshot({ generation: "g1", revision: 1, cards: [], runtime_failure: { id: "x", reason: "" } }), false);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "a".repeat(257), reason: "x" },
  }), false);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "x", reason: "r".repeat(129) },
  }), false);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "x", reason: "explore_spec_failed", sub_reason: "" },
  }), false);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "x", reason: "explore_spec_failed", sub_reason: "s".repeat(129) },
  }), false);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "x", reason: "explore_spec_failed", sub_reason: null },
  }), false);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "x", reason: "explore_spec_failed", sub_reason: 42 },
  }), false);
  assert.equal(validSnapshot({
    generation: "g1", revision: 1, cards: [],
    runtime_failure: { id: "x", reason: "explore_spec_failed", sub_reason: ["tier_resolution"] },
  }), false);
});

test("router-stack classifies tier-attributable vs non-tier/absent/card-only failures, partial-target markers, and seen-marker isolation", async () => {
  let nextResponse: () => Promise<Response> = async () => Response.json({ generation: "g1", revision: 0, cards: [] });
  const h = setupRouterHarness(async () => nextResponse());
  try {
    let rev = 1;
    const publish = async (snap: Record<string, unknown>) => {
      nextResponse = async () => Response.json(snap);
      h.ctl.wake("rev-" + rev);
      await h.flush();
      rev++;
    };

    // Baseline cleanly with no failures.
    await publish({ generation: "g1", revision: 1, cards: [] });
    assert.equal(h.warns.length, 0);

    // 1. Actionable Tier routing matrix: classifier acquire/execute and tier_resolution ONLY for explore/board spec.
    const tierCases: Array<{ id: string; reason: string; sub_reason?: string; order: "action-first" | "click-first" }> = [
      { id: "tier-acq", reason: "classifier_acquire_failed", order: "action-first" },
      { id: "tier-exec", reason: "classifier_execute_failed", order: "click-first" },
      { id: "tier-acq-sub", reason: "classifier_acquire_failed", sub_reason: "backend_unavailable", order: "action-first" },
      { id: "tier-explore", reason: "explore_spec_failed", sub_reason: "tier_resolution", order: "action-first" },
      { id: "tier-board", reason: "board_spec_failed", sub_reason: "tier_resolution", order: "click-first" },
    ];
    for (const tc of tierCases) {
      const beforeWarns: number = h.warns.length;
      const beforeOpens: number = h.openedSettings.length;
      const marker = tc.sub_reason ? { id: tc.id, reason: tc.reason, sub_reason: tc.sub_reason } : { id: tc.id, reason: tc.reason };
      await publish({ generation: "g1", revision: rev, cards: [], runtime_failure: marker });
      assert.equal(h.warns.length, beforeWarns + 1, tc.id);
      const w = h.warns.at(-1)!;
      assert.equal(w.message, "js.router.failure_toast", tc.id);
      assert.equal(w.options?.actions?.length, 1, tc.id);
      assert.equal(w.options?.actions?.[0]?.label, "js.router.open_tier_routing", tc.id);
      assert.equal(typeof w.options?.onClick, "function", tc.id);

      // Clicking both action and bubbled onClick opens Tier routing only once per toast.
      if (tc.order === "action-first") {
        w.options!.actions![0]!.run();
        w.options!.onClick!();
      } else {
        w.options!.onClick!();
        w.options!.actions![0]!.run();
      }
      assert.equal(h.openedSettings.length, beforeOpens + 1, tc.id + " click-once");
      assert.equal(h.openedSettings.at(-1), "/settings?section=tier_routing", tc.id + " href");

      // Same-marker dedup across subsequent revision.
      await publish({ generation: "g1", revision: rev, cards: [], runtime_failure: marker });
      assert.equal(h.warns.length, beforeWarns + 1, tc.id + " same-marker dedup");
    }

    // 2. Non-tier / absent sub_reason / non-spec with tier_resolution -> general failure toast without action or onClick.
    const nonTierCases: Array<{ id: string; reason: string; sub_reason?: string }> = [
      { id: "nt-exp-legacy", reason: "explore_spec_failed" },
      { id: "nt-brd-legacy", reason: "board_spec_failed" },
      { id: "nt-exp-ceil", reason: "explore_spec_failed", sub_reason: "parent_permission_ceiling" },
      { id: "nt-exp-silent", reason: "explore_spec_failed", sub_reason: "silent_launch_unsupported" },
      { id: "nt-exp-worker", reason: "explore_spec_failed", sub_reason: "worker_unavailable" },
      { id: "nt-exp-backend", reason: "explore_spec_failed", sub_reason: "backend_unavailable" },
      { id: "nt-exp-cross", reason: "explore_spec_failed", sub_reason: "cross_harness_refused" },
      { id: "nt-brd-ceil", reason: "board_spec_failed", sub_reason: "parent_permission_ceiling" },
      { id: "nt-brd-cross", reason: "board_spec_failed", sub_reason: "cross_harness_refused" },
      { id: "nt-admit-plain", reason: "board_admission_failed" },
      { id: "nt-reserve-plain", reason: "board_reserve_failed" },
      { id: "nt-admit-tr", reason: "board_admission_failed", sub_reason: "tier_resolution" },
      { id: "nt-reserve-tr", reason: "board_reserve_failed", sub_reason: "tier_resolution" },
      { id: "nt-unknown-tr", reason: "unknown_future_reason", sub_reason: "tier_resolution" },
    ];
    for (const tc of nonTierCases) {
      const beforeWarns: number = h.warns.length;
      const marker = tc.sub_reason ? { id: tc.id, reason: tc.reason, sub_reason: tc.sub_reason } : { id: tc.id, reason: tc.reason };
      await publish({ generation: "g1", revision: rev, cards: [], runtime_failure: marker });
      assert.equal(h.warns.length, beforeWarns + 1, tc.id);
      const w = h.warns.at(-1)!;
      assert.equal(w.message, "js.router.runtime_failure_toast", tc.id);
      assert.equal(w.options, undefined, tc.id + " must have no action or onClick");

      // Same-marker dedup across subsequent revision.
      await publish({ generation: "g1", revision: rev, cards: [], runtime_failure: marker });
      assert.equal(h.warns.length, beforeWarns + 1, tc.id + " same-marker dedup");
    }

    // 3. Card-only failures (no runtime_failure marker) emit general toast with no action/onClick.
    const cards: Array<Record<string, unknown>> = [card("card-only-run", "running")];
    const warnsBeforeCardOnly = h.warns.length;
    await publish({ generation: "g1", revision: rev, cards: [...cards] });
    assert.equal(h.warns.length, warnsBeforeCardOnly);

    cards[0] = card("card-only-run", "failed", { answer: "launch error" });
    await publish({ generation: "g1", revision: rev, cards: [...cards] });
    assert.equal(h.warns.length, warnsBeforeCardOnly + 1);
    assert.equal(h.warns.at(-1)!.message, "js.router.runtime_failure_toast");
    assert.equal(h.warns.at(-1)!.options, undefined);

    cards.push(card("card-only-first-seen", "failed", { answer: "immediate failure" }));
    await publish({ generation: "g1", revision: rev, cards: [...cards] });
    assert.equal(h.warns.length, warnsBeforeCardOnly + 2);
    assert.equal(h.warns.at(-1)!.message, "js.router.runtime_failure_toast");
    assert.equal(h.warns.at(-1)!.options, undefined);

    // 4. Previously seen tier marker cannot misclassify a subsequent failed card.
    const seenTierMarker = { id: "seen-tier-marker", reason: "explore_spec_failed", sub_reason: "tier_resolution" };
    await publish({ generation: "g1", revision: rev, cards: [...cards], runtime_failure: seenTierMarker });
    assert.equal(h.warns.length, warnsBeforeCardOnly + 3);
    assert.equal(h.warns.at(-1)!.message, "js.router.failure_toast");
    assert.equal(h.warns.at(-1)!.options?.actions?.[0]?.label, "js.router.open_tier_routing");

    cards.push(card("card-after-seen-tier", "failed", { answer: "unrelated card fail" }));
    await publish({ generation: "g1", revision: rev, cards: [...cards], runtime_failure: seenTierMarker });
    assert.equal(h.warns.length, warnsBeforeCardOnly + 4);
    assert.equal(h.warns.at(-1)!.message, "js.router.runtime_failure_toast");
    assert.equal(h.warns.at(-1)!.options, undefined);

    // 5. Partial-target marker with a surviving target card (both non-tier and tier variants), plus same-marker dedup on settlement.
    const survivingBoardNonTier = card("survive-board-1", "running", {
      route: "sidecar-direct",
      agent: "whiteboard-executor",
    });
    cards.push(survivingBoardNonTier);
    const partialNonTierMarker = { id: "partial-nt", reason: "explore_spec_failed", sub_reason: "parent_permission_ceiling" };
    const warnsBeforePartial = h.warns.length;
    await publish({ generation: "g1", revision: rev, cards: [...cards], runtime_failure: partialNonTierMarker });
    assert.equal(h.warns.length, warnsBeforePartial + 1);
    assert.equal(h.warns.at(-1)!.message, "js.router.runtime_failure_toast");
    assert.equal(h.warns.at(-1)!.options, undefined);

    cards[cards.length - 1] = card("survive-board-1", "done", {
      route: "sidecar-direct",
      agent: "whiteboard-executor",
      answer: "board succeeded",
    });
    await publish({ generation: "g1", revision: rev, cards: [...cards], runtime_failure: partialNonTierMarker });
    assert.equal(h.warns.length, warnsBeforePartial + 1, "same partial non-tier marker dedups as surviving target settles");

    const survivingBoardTier = card("survive-board-2", "running", {
      route: "sidecar-direct",
      agent: "whiteboard-executor",
    });
    cards.push(survivingBoardTier);
    const partialTierMarker = { id: "partial-tier", reason: "explore_spec_failed", sub_reason: "tier_resolution" };
    const opensBeforePartialTier = h.openedSettings.length;
    await publish({ generation: "g1", revision: rev, cards: [...cards], runtime_failure: partialTierMarker });
    assert.equal(h.warns.length, warnsBeforePartial + 2);
    assert.equal(h.warns.at(-1)!.message, "js.router.failure_toast");
    assert.equal(h.warns.at(-1)!.options?.actions?.[0]?.label, "js.router.open_tier_routing");
    h.warns.at(-1)!.options!.actions![0]!.run();
    h.warns.at(-1)!.options!.onClick!();
    assert.equal(h.openedSettings.length, opensBeforePartialTier + 1);

    cards[cards.length - 1] = card("survive-board-2", "done", {
      route: "sidecar-direct",
      agent: "whiteboard-executor",
      answer: "board succeeded too",
    });
    await publish({ generation: "g1", revision: rev, cards: [...cards], runtime_failure: partialTierMarker });
    assert.equal(h.warns.length, warnsBeforePartial + 2, "same partial tier marker dedups as surviving target settles");
  } finally {
    h.cleanup();
  }
});

test("router-stack baselines silently on mount, generation change, and same-gen reconnect; dedups card and marker failures", async () => {
  let nextResponse: () => Promise<Response> = async () => Response.json({ generation: "g1", revision: 0, cards: [] });
  let reads = 0;
  const h = setupRouterHarness(async () => {
    reads++;
    return nextResponse();
  });
  try {
    // Initial mount baseline with pre-existing failed card + runtime_failure stays silent.
    nextResponse = async () => Response.json({
      generation: "g1", revision: 1,
      cards: [card("c0", "failed")],
      runtime_failure: { id: "rf0", reason: "classifier_acquire_failed" },
    });
    h.ctl.wake("rev-1");
    await h.flush();
    assert.equal(reads, 1);
    assert.equal(h.warns.length, 0);

    // Card running -> failed after baseline with a stale marker emits one plain general toast, deduped on refresh.
    nextResponse = async () => Response.json({
      generation: "g1", revision: 2,
      cards: [card("c0", "failed"), card("c1", "running")],
      runtime_failure: { id: "rf0", reason: "classifier_acquire_failed" },
    });
    h.ctl.wake("rev-2");
    await h.flush();
    assert.equal(h.warns.length, 0);

    nextResponse = async () => Response.json({
      generation: "g1", revision: 3,
      cards: [card("c0", "failed"), card("c1", "failed", { answer: "boom" })],
      runtime_failure: { id: "rf0", reason: "classifier_acquire_failed" },
    });
    h.ctl.wake("rev-3");
    await h.flush();
    assert.equal(h.warns.length, 1);
    assert.equal(h.warns[0]!.message, "js.router.runtime_failure_toast");
    assert.equal(h.warns[0]!.options, undefined);

    // Failed-first-seen card after baseline toasts once and dedups on dismiss/refresh.
    nextResponse = async () => Response.json({
      generation: "g1", revision: 4,
      cards: [card("c0", "failed"), card("c1", "failed"), card("c2", "failed")],
      runtime_failure: { id: "rf0", reason: "classifier_acquire_failed" },
    });
    h.ctl.wake("rev-4");
    await h.flush();
    assert.equal(h.warns.length, 2);

    nextResponse = async () => Response.json({
      generation: "g1", revision: 5,
      cards: [card("c0", "failed"), card("c1", "failed"), card("c2", "failed", { dismissed: true })],
      runtime_failure: { id: "rf0", reason: "classifier_acquire_failed" },
    });
    h.ctl.wake("rev-5");
    await h.flush();
    assert.equal(h.warns.length, 2);

    // New tier runtime_failure marker emits one actionable toast with click-once navigation; unchanged marker stays silent.
    nextResponse = async () => Response.json({
      generation: "g1", revision: 6,
      cards: [card("c0", "failed"), card("c1", "failed"), card("c2", "failed", { dismissed: true })],
      runtime_failure: { id: "rf1", reason: "explore_spec_failed", sub_reason: "tier_resolution" },
    });
    h.ctl.wake("rev-6");
    await h.flush();
    assert.equal(h.warns.length, 3);
    assert.equal(h.warns[2]!.message, "js.router.failure_toast");
    assert.equal(h.warns[2]!.options?.actions?.[0]?.label, "js.router.open_tier_routing");

    // Clicking both action and bubbled onClick opens Tier routing only once.
    h.warns[2]!.options?.actions?.[0]?.run();
    h.warns[2]!.options?.onClick?.();
    assert.deepEqual(h.openedSettings, ["/settings?section=tier_routing"]);

    nextResponse = async () => Response.json({
      generation: "g1", revision: 7,
      cards: [card("c0", "failed"), card("c1", "failed"), card("c2", "failed", { dismissed: true }), card("c3", "done")],
      runtime_failure: { id: "rf1", reason: "explore_spec_failed", sub_reason: "tier_resolution" },
    });
    h.ctl.wake("rev-7");
    await h.flush();
    assert.equal(h.warns.length, 3);

    // Stream reconnect with unchanged rev does not fetch and still toasts later failures.
    const readsBefore = reads;
    h.ctl.reconnect();
    h.ctl.wake("rev-7");
    await h.flush();
    assert.equal(reads, readsBefore);

    nextResponse = async () => Response.json({
      generation: "g1", revision: 8,
      cards: [card("c0", "failed"), card("c1", "failed"), card("c2", "failed", { dismissed: true }), card("c3", "done")],
      runtime_failure: { id: "rf2", reason: "board_spec_failed" },
    });
    h.ctl.wake("rev-8");
    await h.flush();
    assert.equal(h.warns.length, 4);
    assert.equal(h.warns[3]!.message, "js.router.runtime_failure_toast");
    assert.equal(h.warns[3]!.options, undefined);

    // Stream reconnect with CHANGED rev in the SAME generation baselines silently.
    h.ctl.reconnect();
    nextResponse = async () => Response.json({
      generation: "g1", revision: 9,
      cards: [card("c0", "failed"), card("c1", "failed"), card("c2", "failed", { dismissed: true }), card("c3", "done"), card("c4", "failed")],
      runtime_failure: { id: "rf3", reason: "classifier_execute_failed" },
    });
    h.ctl.wake("rev-9");
    await h.flush();
    assert.equal(h.warns.length, 4, "same-generation reconnect baseline must not toast");

    // New failure after reconnect baseline DOES toast.
    nextResponse = async () => Response.json({
      generation: "g1", revision: 10,
      cards: [card("c0", "failed"), card("c1", "failed"), card("c2", "failed", { dismissed: true }), card("c3", "done"), card("c4", "failed")],
      runtime_failure: { id: "rf4", reason: "board_admission_failed" },
    });
    h.ctl.wake("rev-10");
    await h.flush();
    assert.equal(h.warns.length, 5);
    assert.equal(h.warns[4]!.message, "js.router.runtime_failure_toast");
    assert.equal(h.warns[4]!.options, undefined);

    // Generation change baselines silently.
    nextResponse = async () => Response.json({
      generation: "g2", revision: 1,
      cards: [card("g2-c1", "failed")],
      runtime_failure: { id: "g2-rf1", reason: "classifier_acquire_failed" },
    });
    h.ctl.wake("rev-g2-1");
    await h.flush();
    assert.equal(h.warns.length, 5, "generation change baseline must not toast");

    // Draft warning remains plain without action/click options.
    nextResponse = async () => Response.json({
      generation: "g2", revision: 2,
      cards: [card("g2-c1", "failed"), card("g2-c2", "done", { answer: "ok" })],
    });
    h.ctl.wake("rev-g2-2");
    await h.flush();
    h.setPrefillOk(false);
    const handoffBtn = h.scroll.querySelector("[data-act]")?.closest(".ecard")?.querySelector(".lead-handoff-btn");
    assert.ok(handoffBtn, "newest active card should render handoff button");
    h.scroll.dispatch("click", { target: handoffBtn });
    assert.equal(h.warns.length, 6);
    assert.equal(h.warns[5]!.message, "js.router.draft");
    assert.equal(h.warns[5]!.options, undefined);
    // Legacy bridge without handoff: the localized gist prefill, never an @lead prefix.
    assert.equal(h.prefills.length, 1);
    assert.doesNotMatch(h.prefills[0]!, /@lead/);
    assert.match(h.prefills[0]!, /^js\.router\.prompt:.*ok $/);

    // Capsule bridge: the card id travels structurally with a compact label.
    const refs: HandoffRef[] = [];
    let handoffOk = true;
    h.bridge.handoff = ref => { refs.push(ref); return handoffOk; };
    h.scroll.dispatch("click", { target: handoffBtn });
    assert.equal(refs.length, 1);
    assert.equal(refs[0]!.id, "g2-c2");
    assert.doesNotMatch(refs[0]!.label + refs[0]!.title + refs[0]!.gist, /@lead/);
    assert.ok(refs[0]!.label.includes(" · "), "label names the card and a short query");
    assert.ok(refs[0]!.label.length < 80, "label stays compact");
    assert.equal(refs[0]!.gist, refs[0]!.title + " ");
    assert.equal(h.prefills.length, 1, "a capsule handoff never prefills text");
    assert.equal(h.warns.length, 6);
    handoffOk = false;
    h.scroll.dispatch("click", { target: handoffBtn });
    assert.equal(h.warns.length, 7);
    assert.equal(h.warns[6]!.message, "js.router.draft");
  } finally {
    h.cleanup();
  }
});

test("router-stack keeps full plain-text reasons on Explore and Board badges, captions and history", async () => {
  const reason = '<img src=x onerror="boom()"> ' + "검토".repeat(44);
  const board = "This is a structured board reply.";
  const cards = [
    card("old", "done"),
    card("blank", "done", { route_reason: "  " }),
    card("board", "running", { route: "sidecar-pre", agent: "sidecar", route_reason: board }),
    card("explore", "done", { route_reason: reason }),
  ];
  const snap = { generation: "g1", revision: 1, cards };
  assert.equal(validSnapshot(snap), true);
  assert.equal(validSnapshot({ ...snap, cards: [card("bad", "done", { route_reason: {} })] }), false);
  const h = setupRouterHarness(async () => Response.json(snap));
  try {
    h.ctl.wake("rev-1");
    await h.flush();
    if (h.byId("sidecar-hist-pop").hidden) h.byId("scbadge").dispatch("click", {});
    for (const list of [h.scroll, h.byId("spop-list")]) {
      const row = (id: string) => list.children.find(n => n.dataset.id === id)!;
      for (const id of ["old", "blank"]) {
        assert.equal(row(id).querySelector(".route-reason"), null);
        assert.equal(row(id).querySelector(".route-badge")!.title, "explore-a · explore_new");
      }
      for (const [id, value] of [["explore", reason], ["board", board]] as const) {
        const caption = row(id).querySelector(".route-reason")!;
        assert.equal(caption.textContent, h.bridge.t("js.router.reason", value));
        assert.equal(caption.children.length, 0);
        assert.equal(caption.title, caption.textContent);
        assert.ok(row(id).querySelector(".route-badge")!.title.includes(caption.textContent));
      }
    }
    const explore = h.scroll.children.find(n => n.dataset.id === "explore")!;
    const badge = explore.querySelector(".route-badge")!;
    assert.equal(explore.classList.contains("is-collapsed"), false);
    h.scroll.dispatch("click", { target: badge });
    assert.equal(explore.classList.contains("is-collapsed"), true);
    assert.ok(badge.title.includes(reason));
    assert.equal(explore.querySelector(".ecard-bar")!.querySelector(".route-reason"), null);
  } finally {
    h.cleanup();
  }
});

test("router-stack mounts rich answer frames once per settled render and releases them on collapse, change, eviction, generation and dispose", async () => {
  const mounted: FakeElement[] = [];
  const released: FakeElement[] = [];
  const frames: FrameHost = {
    mount: scope => { mounted.push(scope as unknown as FakeElement); },
    release: scope => { released.push(scope as unknown as FakeElement); },
  };
  let next: unknown = { generation: "g1", revision: 0, cards: [] };
  const h = setupRouterHarness(async () => Response.json(next), frames);
  const publish = async (snap: unknown, rev: string) => { next = snap; h.ctl.wake(rev); await h.flush(); };
  const answer = 'Opening prose <ws:view key="k"><v:tabs state="tab"></v:tabs></ws:view>   closing prose';
  const html1 = '<p>Opening prose</p><div class="doc-frame" data-srcdoc="one"></div>';
  const html2 = '<p>Opening prose</p><div class="doc-frame" data-srcdoc="two"></div>';
  const rich = (html: string, extra: Record<string, unknown> = {}) => card("r1", "done", { answer, answer_html: html, ...extra });
  const cardNode = (id: string) => h.scroll.children.find(n => n.dataset.id === id);
  const answerNode = (id: string) => cardNode(id)?.querySelector(".ecard-answer") ?? null;
  const act = (id: string, name: string) => cardNode(id)!.querySelectorAll("button").find(b => b.dataset.act === name)!;
  try {
    await publish({ generation: "g1", revision: 1, cards: [card("r1", "running")] }, "rev-1");
    assert.equal(mounted.length, 0, "a running card has no frames");
    await publish({ generation: "g1", revision: 2, cards: [rich(html1)] }, "rev-2");
    const first = answerNode("r1")!;
    assert.ok(first.classList.contains("is-rich") || first.className.includes("is-rich"));
    assert.equal((first as unknown as { innerHTML: string }).innerHTML, html1);
    assert.deepEqual(mounted, [first], "settle mounts the answer scope once");
    const gistNode = cardNode("r1")!.querySelector(".ecard-gist")!;
    assert.equal(gistNode.textContent, "Opening prose closing prose", "view DSL never reaches the summary");

    // Same render on later revisions and stream reconnects: no remount, no rebuild.
    const toggle = act("r1", "toggle");
    await publish({ generation: "g1", revision: 3, cards: [rich(html1, { citations: [], route_reason: "read-only" })] }, "rev-3");
    h.ctl.reconnect();
    h.ctl.wake("rev-3");
    await h.flush();
    assert.equal(answerNode("r1"), first, "an unchanged render keeps its body");
    assert.equal(act("r1", "toggle"), toggle);
    assert.ok(cardNode("r1")!.querySelector(".route-reason")!.title.includes("read-only"));
    assert.equal(mounted.length, 1);
    assert.equal(released.length, 0);

    // Handoff text is the localized prose gist, without view DSL.
    const refs: HandoffRef[] = [];
    h.bridge.handoff = ref => { refs.push(ref); return true; };
    h.scroll.dispatch("click", { target: act("r1", "handoff") });
    assert.equal(refs.length, 1);
    assert.equal(refs[0]!.id, "r1");
    assert.doesNotMatch(refs[0]!.gist, /ws:view|v:tabs|@lead|read-only/);
    assert.match(refs[0]!.gist, /Opening prose closing prose/);

    // Collapse releases; expanding again mounts a fresh scope.
    h.scroll.dispatch("click", { target: act("r1", "toggle") });
    assert.deepEqual(released, [first], "collapse releases the mounted scope");
    assert.equal(answerNode("r1"), null);
    h.scroll.dispatch("click", { target: act("r1", "toggle") });
    const second = answerNode("r1")!;
    assert.notEqual(second, first);
    assert.deepEqual(mounted, [first, second]);

    // A changed render releases the old scope before refilling.
    await publish({ generation: "g1", revision: 4, cards: [rich(html2)] }, "rev-4");
    assert.equal(cardNode("r1")!.querySelector(".route-reason"), null);
    assert.equal(cardNode("r1")!.querySelector(".route-badge")!.title, "explore-a · explore_new");
    const third = answerNode("r1")!;
    assert.equal((third as unknown as { innerHTML: string }).innerHTML, html2);
    assert.deepEqual(released, [first, second]);
    assert.deepEqual(mounted, [first, second, third]);

    // A newer card collapses r1 (release); re-expanding then dismissing evicts it (release).
    await publish({ generation: "g1", revision: 5, cards: [rich(html2), card("p2", "done", { answer: "plain" })] }, "rev-5");
    assert.deepEqual(released, [first, second, third]);
    assert.equal(mounted.length, 3, "a card without answer_html mounts nothing");
    assert.equal(answerNode("p2")!.textContent, "plain");
    h.scroll.dispatch("click", { target: act("r1", "toggle") });
    const fourth = answerNode("r1")!;
    await publish({ generation: "g1", revision: 6, cards: [rich(html2, { dismissed: true }), card("p2", "done", { answer: "plain" })] }, "rev-6");
    assert.deepEqual(released, [first, second, third, fourth], "eviction releases the expanded scope");

    // Hide/show rehydrates expanded scopes through the idempotent host mount.
    await publish({ generation: "g1", revision: 7, cards: [card("r3", "done", { answer, answer_html: html1 })] }, "rev-7");
    const fifth = answerNode("r3")!;
    assert.equal(mounted.at(-1), fifth);
    const count = mounted.length;
    h.emitDoc("visibilitychange");
    assert.equal(mounted.length, count + 1);
    assert.equal(mounted.at(-1), fifth, "resume re-offers only the live expanded scope");

    // A generation change clears every row through the same release path dispose uses.
    await publish({ generation: "g2", revision: 1, cards: [card("g2r", "done", { answer, answer_html: html1 })] }, "rev-g2");
    assert.ok(released.includes(fifth), "generation change releases mounted scopes");
    const sixth = answerNode("g2r")!;
    assert.equal(mounted.at(-1), sixth);
    const before = released.length;
    h.ctl.dispose();
    assert.equal(released.length, before + 1);
    assert.equal(released.at(-1), sixth, "dispose releases mounted scopes");
  } finally {
    h.cleanup();
  }
});

test("router-stack dedups transport status failures across error windows and reconnects, and ignores stale races", async () => {
  const queue: Array<(url: string, init?: RequestInit) => Promise<Response>> = [];
  const h = setupRouterHarness(async (url, init) => {
    const fn = queue.shift();
    if (!fn) throw new Error("unexpected fetch");
    return fn(url, init);
  });
  try {
    // 1. Transport failure -> 1 plain warning toast without Tier routing action.
    queue.push(async () => new Response(null, { status: 500 }));
    h.ctl.wake("r1");
    await h.flush();
    assert.equal(h.warns.length, 1);
    assert.equal(h.warns[0]!.message, "js.router.error");
    assert.equal(h.warns[0]!.options, undefined);

    // 2. Repeated status failure in same error window -> no duplicate toast.
    queue.push(async () => new Response(null, { status: 503 }));
    h.ctl.wake("r2");
    await h.flush();
    assert.equal(h.warns.length, 1);

    // 3. Stream reconnect + status failure -> still no duplicate toast.
    h.ctl.reconnect();
    queue.push(async () => new Response(null, { status: 502 }));
    h.ctl.wake("r3");
    await h.flush();
    assert.equal(h.warns.length, 1, "status failures during reconnect must not repeat");

    // 4. Stale in-flight GET aborted by reconnect does not toast or clear rebaselineNext.
    let resolveStale!: (r: Response) => void;
    let staleSignal: AbortSignal | undefined;
    queue.push((_url, init) => new Promise(resolve => {
      staleSignal = init?.signal ?? undefined;
      resolveStale = resolve;
    }));
    h.ctl.wake("r4");
    await h.flush();
    assert.ok(staleSignal && !staleSignal.aborted);

    h.ctl.reconnect();
    assert.equal(staleSignal.aborted, true);
    resolveStale(Response.json({
      generation: "g1", revision: 1,
      cards: [card("stale", "failed")],
      runtime_failure: { id: "rf-stale", reason: "classifier_execute_failed" },
    }));
    await h.flush();
    assert.equal(h.warns.length, 1);

    // 5. Recovery after reconnect baselines silently and closes the transport error window.
    queue.push(async () => Response.json({
      generation: "g1", revision: 2,
      cards: [card("c-during-outage", "failed")],
      runtime_failure: { id: "rf-outage", reason: "classifier_acquire_failed" },
    }));
    h.ctl.wake("r5");
    await h.flush();
    assert.equal(h.warns.length, 1);

    // 6. New transport failure after recovery opens a fresh error window and toasts once without action.
    queue.push(async () => new Response(null, { status: 500 }));
    h.ctl.wake("r6");
    await h.flush();
    assert.equal(h.warns.length, 2);
    assert.equal(h.warns[1]!.message, "js.router.error");
    assert.equal(h.warns[1]!.options, undefined);
  } finally {
    h.cleanup();
  }
});

test("router-stack renders provisional routing cards ahead of server cards, survives snapshot and generation changes, and drops them on clear, reset and dispose", async () => {
  let next: unknown = { generation: "g1", revision: 0, cards: [] };
  const h = setupRouterHarness(async () => Response.json(next));
  const publish = async (snap: unknown, rev: string) => { next = snap; h.ctl.wake(rev); await h.flush(); };
  const pcards = () => h.scroll.children.filter(n => "provisional" in n.dataset);
  const ids = () => h.scroll.children.map(n => n.dataset.provisional ?? n.dataset.id);
  const count = () => h.byId("stack-active-cnt").textContent;
  try {
    h.ctl.clearProvisional("unknown");
    h.ctl.setProvisional({ id: "p1", summary: "hello world", startedAt: 1 });
    assert.equal(h.dock.hidden, false, "a provisional card opens the dock");
    assert.equal(count(), "js.router.count:1");
    const p1 = pcards()[0]!;
    assert.ok(p1.className.includes("is-entering") && p1.className.includes("ecard--provisional"));
    assert.equal(p1.dataset.id, undefined, "provisional cards never carry data-id");
    assert.equal(p1.querySelector(".route-badge")!.textContent, "", "badge text lives in its child span");
    assert.equal(p1.querySelector(".route-badge")!.children[1]!.textContent, "js.router.routing_session");
    assert.equal(p1.querySelector(".ecard-query")!.textContent, "hello world");
    assert.equal(p1.querySelector(".ecard-query")!.title, "hello world");
    assert.equal(p1.querySelectorAll("button").length, 0, "no cancel button without slot.cancel");
    assert.equal(p1.getAttribute("role"), "status");

    // Attachment-only: label only, no query span.
    h.ctl.setProvisional({ id: "p2", summary: "", startedAt: 2 });
    assert.deepEqual(ids(), ["p2", "p1"], "newest provisional first");
    assert.equal(h.scroll.children[0]!.querySelector(".ecard-query"), null);
    assert.equal(count(), "js.router.count:2");
    // Upsert by id replaces in place without duplicating.
    h.ctl.setProvisional({ id: "p1", summary: "hello again", startedAt: 1 });
    assert.deepEqual(ids(), ["p2", "p1"]);
    assert.equal(pcards()[1]!.querySelector(".ecard-query")!.textContent, "hello again");

    // A new revision keeps provisional ahead of server cards; counts stay server-only elsewhere.
    await publish({ generation: "g1", revision: 1, cards: [card("c1", "running")] }, "rev-1");
    assert.deepEqual(ids(), ["p2", "p1", "c1"]);
    assert.equal(count(), "js.router.count:3");
    assert.equal(h.byId("scbadge-cnt").textContent, "1/1");
    // Generation change clears server state but keeps provisional cards and the dock.
    await publish({ generation: "g2", revision: 0, cards: [] }, "rev-g2");
    assert.deepEqual(ids(), ["p2", "p1"]);
    assert.equal(h.dock.hidden, false);
    assert.equal(count(), "js.router.count:2");
    await publish({ generation: "g2", revision: 1, cards: [card("c2", "done", { answer: "a" })] }, "rev-g2-1");
    assert.deepEqual(ids(), ["p2", "p1", "c2"]);

    h.ctl.clearProvisional("p2");
    h.ctl.clearProvisional("p2");
    assert.deepEqual(ids(), ["p1", "c2"]);
    h.ctl.clearProvisional("p1");
    assert.deepEqual(ids(), ["c2"]);
    assert.equal(count(), "js.router.count:1");
    // Dock re-hides once nothing remains.
    await publish({ generation: "g2", revision: 2, cards: [card("c2", "done", { answer: "a", dismissed: true })] }, "rev-g2-2");
    assert.equal(h.dock.hidden, true);
    h.ctl.setProvisional({ id: "p3", summary: "x", startedAt: 3 });
    assert.equal(h.dock.hidden, false);
    h.ctl.clearProvisional("p3");
    assert.equal(h.dock.hidden, true, "clearing the last provisional re-hides the dock");

    // reset() drops every provisional card.
    h.ctl.setProvisional({ id: "p4", summary: "y", startedAt: 4 });
    h.ctl.setProvisional({ id: "p5", summary: "z", startedAt: 5 });
    h.ctl.reset();
    assert.equal(pcards().length, 0);
    assert.equal(h.dock.hidden, true);
    // dispose() drops them too and later sets are ignored.
    h.ctl.setProvisional({ id: "p6", summary: "w", startedAt: 6 });
    assert.equal(pcards().length, 1);
    h.ctl.dispose();
    assert.equal(pcards().length, 0);
    h.ctl.setProvisional({ id: "p7", summary: "late", startedAt: 7 });
    assert.equal(pcards().length, 0, "set after dispose is ignored");
  } finally {
    h.cleanup();
  }
});

test("router-stack reset() and dispose() invoke slot.dropped once; clearProvisional and the card cancel click do not", () => {
  const h = setupRouterHarness(async () => Response.json({ generation: "g1", revision: 0, cards: [] }));
  try {
    const dropped: Record<string, number> = {};
    const slot = (id: string, extra: Record<string, unknown> = {}) => ({
      id, summary: id, startedAt: 1, dropped: () => { dropped[id] = (dropped[id] ?? 0) + 1; }, ...extra,
    });
    h.ctl.setProvisional(slot("c1"));
    h.ctl.clearProvisional("c1");
    h.ctl.setProvisional(slot("c2", { cancel: () => {} }));
    const c2 = h.scroll.children.find(n => n.dataset.provisional === "c2")!;
    h.scroll.dispatch("click", { target: c2.querySelectorAll("button")[0] });
    assert.deepEqual({ ...dropped }, {}, "clear and cancel click never notify dropped");

    h.ctl.setProvisional(slot("r1"));
    h.ctl.setProvisional(slot("r2", { dropped: () => { dropped.r2 = (dropped.r2 ?? 0) + 1; throw new Error("x"); } }));
    h.ctl.reset();
    h.ctl.reset();
    assert.deepEqual({ ...dropped }, { r1: 1, r2: 1 }, "reset notifies each slot once; a throwing callback is tolerated");

    h.ctl.setProvisional(slot("d1"));
    h.ctl.dispose();
    h.ctl.dispose();
    assert.equal(dropped.d1, 1);
  } finally {
    h.cleanup();
  }
});

test("router-stack provisional cancel button renders only with slot.cancel, removes the card first, and calls cancel once", () => {
  const h = setupRouterHarness(async () => Response.json({ generation: "g1", revision: 0, cards: [] }));
  try {
    let cancels = 0, presentDuringCancel: boolean | undefined;
    h.ctl.setProvisional({ id: "plain", summary: "no cancel", startedAt: 1 });
    h.ctl.setProvisional({
      id: "cx", summary: "cancellable", startedAt: 2,
      cancel: () => {
        cancels++;
        presentDuringCancel = h.scroll.children.some(n => n.dataset.provisional === "cx");
      },
    });
    const plain = h.scroll.children.find(n => n.dataset.provisional === "plain")!;
    const cx = h.scroll.children.find(n => n.dataset.provisional === "cx")!;
    assert.equal(plain.querySelectorAll("button").length, 0);
    const buttons = cx.querySelectorAll("button");
    assert.equal(buttons.length, 1);
    const btn = buttons[0]!;
    assert.equal(btn.dataset.act, "routing-cancel");
    assert.ok(btn.className.includes("is-routing-cancel"));
    assert.equal(btn.title, "js.router.routing_cancel");
    assert.equal(btn.getAttribute("aria-label"), "js.router.routing_cancel");

    // Clicks elsewhere on a provisional card do nothing.
    h.scroll.dispatch("click", { target: cx.querySelector(".ecard-bar") });
    h.scroll.dispatch("click", { target: plain });
    assert.equal(h.scroll.children.length, 2);
    assert.equal(cancels, 0);

    h.scroll.dispatch("click", { target: btn });
    assert.equal(cancels, 1);
    assert.equal(presentDuringCancel, false, "the slot is removed before cancel runs");
    assert.deepEqual(h.scroll.children.map(n => n.dataset.provisional), ["plain"]);
    h.scroll.dispatch("click", { target: btn });
    assert.equal(cancels, 1, "a stale click cannot cancel twice");

    // A throwing cancel still leaves the card removed.
    h.ctl.setProvisional({ id: "boom", summary: "b", startedAt: 3, cancel: () => { throw new Error("x"); } });
    const boom = h.scroll.children.find(n => n.dataset.provisional === "boom")!;
    h.scroll.dispatch("click", { target: boom.querySelectorAll("button")[0] });
    assert.equal(h.scroll.children.some(n => n.dataset.provisional === "boom"), false);
  } finally {
    h.cleanup();
  }
});

test("router-stack badges escalation states before and after settlement, hides only the sent handoff, and guards a stale handoff click", async () => {
  assert.equal(validSnapshot({ generation: "g1", revision: 1, cards: [card("v", "running", { escalation_state: "queued" })] }), true,
    "an unknown future state is accepted");
  assert.equal(validSnapshot({ generation: "g1", revision: 1, cards: [card("v", "running", { escalation_state: 1 })] }), false);

  let next: unknown = { generation: "g1", revision: 0, cards: [] };
  const h = setupRouterHarness(async () => Response.json(next));
  const publish = async (snap: unknown, rev: string) => { next = snap; h.ctl.wake(rev); await h.flush(); };
  const cardNode = (id: string) => h.scroll.children.find(n => n.dataset.id === id)!;
  const badgeOf = (node: FakeElement) => node.querySelector(".esc-badge");
  const handoffOf = (id: string) => cardNode(id).querySelector(".lead-handoff-btn");
  const refs: HandoffRef[] = [];
  h.bridge.handoff = ref => { refs.push(ref); return true; };
  try {
    await publish({ generation: "g1", revision: 1, cards: [card("c1", "running")] }, "rev-1");
    assert.equal(badgeOf(cardNode("c1")), null, "no escalation, no badge");

    // Sending and sent badge a running card, beside its state in the header.
    await publish({ generation: "g1", revision: 2, cards: [card("c1", "running", { escalation_state: "sending" })] }, "rev-2");
    const bar = cardNode("c1").querySelector(".ecard-bar")!;
    const badge = badgeOf(bar)!;
    assert.equal(badge.className, "esc-badge is-sending");
    assert.equal(badge.title, "js.router.escalation_sending");
    assert.equal(badge.getAttribute("aria-label"), "js.router.escalation_sending");
    assert.equal(badge.children.at(-1)!.textContent, "js.router.escalation_sending");
    assert.equal(badge.children.at(-1)!.className, "esc-label", "compact widths hide only the label");
    assert.equal(badge.children[0]!.className, "spin");
    assert.equal(bar.children.indexOf(badge) + 1, bar.children.indexOf(bar.querySelector(".ecard-state")!));
    await publish({ generation: "g1", revision: 3, cards: [card("c1", "running", { escalation_state: "sent" })] }, "rev-3");
    assert.equal(badgeOf(bar)!.className, "esc-badge is-sent");
    assert.equal(bar.querySelectorAll(".esc-badge").length, 1, "a state change replaces the badge");

    // Settling a sent card keeps the badge and renders the foot without the handoff.
    await publish({ generation: "g1", revision: 4, cards: [card("c1", "done", { answer: "a1", citations: ["x.go"], escalation_state: "sent" })] }, "rev-4");
    assert.equal(badgeOf(bar)!.className, "esc-badge is-sent");
    assert.ok(cardNode("c1").querySelector(".ecard-foot"));
    assert.equal(handoffOf("c1"), null, "sent suppresses the manual handoff");
    assert.ok(cardNode("c1").querySelector(".is-dismiss"), "the dismiss control stays");

    // A failed escalation keeps the handoff working; a later sent removes only that control.
    await publish({ generation: "g1", revision: 5, cards: [
      card("c1", "done", { answer: "a1", escalation_state: "sent" }),
      card("c2", "done", { answer: "a2", citations: ["y.go"], escalation_state: "failed" }),
    ] }, "rev-5");
    assert.equal(badgeOf(cardNode("c2"))!.className, "esc-badge is-failed");
    assert.equal(badgeOf(cardNode("c2"))!.title, "js.router.escalation_failed");
    const glyph = (b: FakeElement) => b.children[0]!.children[0]!.getAttribute("d");
    assert.notEqual(glyph(badgeOf(cardNode("c1"))!), glyph(badgeOf(cardNode("c2"))!), "sent and failed differ by shape, not only color");
    const stale = handoffOf("c2")!;
    h.scroll.dispatch("click", { target: stale });
    assert.equal(refs.length, 1);
    const answer = cardNode("c2").querySelector(".ecard-answer");
    await publish({ generation: "g1", revision: 6, cards: [
      card("c1", "done", { answer: "a1", escalation_state: "sent" }),
      card("c2", "done", { answer: "a2", citations: ["y.go"], escalation_state: "sent" }),
    ] }, "rev-6");
    assert.equal(handoffOf("c2"), null);
    assert.equal(cardNode("c2").querySelector(".ecard-answer"), answer, "the body is patched, not refilled");
    assert.ok(cardNode("c2").querySelector(".cite-chip"), "citations stay");
    // A click already aimed at the pre-escalation control is ignored.
    cardNode("c2").querySelector(".ecard-foot")!.append(stale);
    h.scroll.dispatch("click", { target: stale });
    assert.equal(refs.length, 1, "stale handoff after sent is a no-op");
    stale.remove();

    // Unknown values show no badge and keep the handoff; the collapsed c1 expands without it.
    await publish({ generation: "g1", revision: 7, cards: [
      card("c1", "done", { answer: "a1", escalation_state: "sent" }),
      card("c2", "done", { answer: "a2", escalation_state: "sent" }),
      card("c3", "done", { answer: "a3", escalation_state: "queued" }),
    ] }, "rev-7");
    assert.equal(badgeOf(cardNode("c3")), null);
    assert.ok(handoffOf("c3"));
    h.scroll.dispatch("click", { target: cardNode("c1").querySelector(".ecard-bar") });
    assert.equal(cardNode("c1").classList.contains("is-collapsed"), false);
    assert.equal(handoffOf("c1"), null);

    // History rows badge in their header and follow later state changes.
    const pop = h.byId("sidecar-hist-pop");
    if (pop.hidden) h.byId("scbadge").dispatch("click", {});
    assert.equal(pop.hidden, false);
    const hrow = (id: string) => h.byId("spop-list").children.find(n => n.dataset.id === id)!;
    const top = hrow("c2").querySelector(".hrow-top")!;
    assert.equal(badgeOf(top)!.className, "esc-badge is-sent");
    assert.equal(top.children.indexOf(badgeOf(top)!) + 1, top.children.indexOf(top.querySelector(".hrow-time")!));
    assert.equal(badgeOf(hrow("c3")), null);
    assert.equal(hrow("c2").querySelector(".lead-handoff-btn"), null, "history never offers a handoff");
    await publish({ generation: "g1", revision: 8, cards: [
      card("c1", "done", { answer: "a1", escalation_state: "sent" }),
      card("c2", "done", { answer: "a2", escalation_state: "sent" }),
      card("c3", "done", { answer: "a3", escalation_state: "sending" }),
    ] }, "rev-8");
    assert.equal(badgeOf(hrow("c3").querySelector(".hrow-top")!)!.className, "esc-badge is-sending");
    assert.equal(badgeOf(cardNode("c3"))!.className, "esc-badge is-sending");
    assert.ok(handoffOf("c3"), "sending keeps the manual handoff");
  } finally {
    h.cleanup();
  }
});

test("dashboard-composer-input tracks fixed WsRouterDiagnostics counters, preserves header guards, and resets on session reset and pagehide", () => {
  const source = readFileSync(new URL("../../internal/wsdashboard/assets/dashboard-composer-input.js", import.meta.url), "utf8");
  const resetHooks: Array<() => void> = [];
  const winListeners = new Map<string, Array<() => void>>();
  const fetches: Array<{ url: string; headers: Record<string, string> }> = [];
  let hasDock = true;
  let compactAttr = false;
  let hasTrigger = true;
  let preRouterAttr: string | null = "1";
  let availableCalls = 0;

  const sandbox: Record<string, unknown> = {
    ctext: null,
    chl: null,
    doc: {
      documentElement: { hasAttribute: (name: string) => name === "data-compact" && compactAttr },
      getElementById: (id: string) => {
        if (id === "erouter-dock" && hasDock) return {};
        if (id === "session-controls-trigger" && hasTrigger) {
          return { getAttribute: (name: string) => (name === "data-pre-router" ? preRouterAttr : null) };
        }
        return null;
      },
    },
    root: { hasAttribute: (name: string) => name === "data-compact" && compactAttr },
    rid: "lead1",
    compact: false,
    liveMode: true,
    assetsSkewed: false,
    routerStack: { available: (id: string) => { availableCalls++; return id === "lead1"; } },
    wsT: (k: string) => k,
    onSessionReset: (fn: () => void) => { resetHooks.push(fn); },
    fetch: (url: string, init: { headers: Record<string, string> }) => {
      fetches.push({ url, headers: init.headers });
      return Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve("{}") });
    },
    window: {
      CSS: null,
      fetch: true,
      addEventListener: (type: string, fn: () => void) => {
        const list = winListeners.get(type) ?? [];
        list.push(fn);
        winListeners.set(type, list);
      },
    },
  };
  const ctx = vm.createContext(sandbox);
  vm.runInContext(source + "\nthis.__post = post; this.__eligible = preRouterEligible;", ctx);
  const post = sandbox.__post as (route: string, body: Record<string, unknown>, done: () => void, routerEligible?: boolean) => void;
  const preRouterEligible = sandbox.__eligible as (body: Record<string, unknown>) => boolean;
  const outboxPost = (body: Record<string, unknown>) => {
    const eligible = preRouterEligible(body);
    post("message", body, () => {}, eligible);
    return eligible;
  };
  const diag = (sandbox.window as { WsRouterDiagnostics: { snapshot(): { sent: number; skips: Record<string, number> } } }).WsRouterDiagnostics;
  assert.ok(diag && typeof diag.snapshot === "function");

  // Eligible outbox send attaches X-WS-Router: 1 and counts sent (empty arrays do not disqualify).
  const eligibleBody = {
    text: "hello",
    images: [], refs: [], refNums: [], textFiles: [], textFileRefs: [], files: [], fileRefs: [], picks: [], consoles: [],
  };
  assert.equal(outboxPost(eligibleBody), true);
  assert.equal(availableCalls, 1, "post must reuse precomputed eligibility without a second routerStack.available check");
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], "1");

  // Session pre-router disabled (data-pre-router="0" or missing trigger) omits header even when routerStack.available is true.
  preRouterAttr = "0";
  assert.equal(outboxPost({ text: "disabled" }), false);
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  assert.equal(availableCalls, 1, "disabled session must not invoke routerStack.available");
  hasTrigger = false;
  assert.equal(outboxPost({ text: "no-trigger" }), false);
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  assert.equal(availableCalls, 1);
  hasTrigger = true;
  preRouterAttr = "1";

  // Non-message route attaches no header and increments no counter.
  post("steer", { text: "steer" }, () => {}, true);
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);

  // Direct (non-outbox) callers carrying attachments omit header and still count file_send.
  post("message", { text: "img", files: [{ name: "a.png" }] }, () => {});
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  post("message", { text: "ref", fileRefs: ["id1"] }, () => {});
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  // Outbox attachment-bearing sends and quoted markup now reach the pre-router.
  for (const attBody of [
    { text: "a", images: [{ name: "a.png" }] },
    { text: "a", refs: ["r1"] },
    { text: "a", refNums: [1] },
    { text: "a", textFiles: [{ name: "a.txt" }] },
    { text: "a", textFileRefs: [{ ref: "r1", n: 1 }] },
    { text: "a", picks: [{ selector: "div" }] },
    { text: "a", consoles: [{ lines: ["err"] }] },
    { text: '<textref id="1">x</textref>' },
  ]) {
    assert.equal(outboxPost(attBody), true);
    assert.equal(fetches.at(-1)!.headers["X-WS-Router"], "1");
  }

  // Direct command send (omitted 4th arg), outbox commands, and direct Lead
  // choices (steer, direct_lead, card handoff) omit header and count direct_send.
  post("message", { text: "/cmd" }, () => {});
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  for (const cmdBody of [
    { command: "plan", args: "" },
    { text: "/slash" },
    { text: "!bang" },
    { text: "steer", steer: true },
    { text: "lead", direct_lead: true },
    { text: "card", router_card_id: "card-1", direct_lead: true },
  ]) {
    assert.equal(outboxPost(cmdBody), false);
    assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  }

  // assetsSkewed skip.
  sandbox.assetsSkewed = true;
  assert.equal(outboxPost({ text: "skew" }), false);
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  sandbox.assetsSkewed = false;

  // not_live skip.
  sandbox.liveMode = false;
  assert.equal(outboxPost({ text: "hist" }), false);
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);
  sandbox.liveMode = true;

  // Non-compact frame with NO dock counts router_unavailable, NOT compact_no_dock.
  hasDock = false;
  sandbox.routerStack = null;
  assert.equal(outboxPost({ text: "child-or-no-dock" }), false);
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);

  // Actual compact frame with no dock counts compact_no_dock.
  sandbox.compact = true;
  compactAttr = true;
  assert.equal(outboxPost({ text: "compact-frame" }), false);
  assert.equal(fetches.at(-1)!.headers["X-WS-Router"], undefined);

  // Non-compact frame with routerStack.available(rid) === false counts router_unavailable.
  sandbox.compact = false;
  compactAttr = false;
  hasDock = true;
  sandbox.routerStack = { available: () => false };
  assert.equal(outboxPost({ text: "unavail" }), false);

  const snap = diag.snapshot();
  assert.deepEqual(JSON.parse(JSON.stringify(snap)), {
    sent: 9,
    skips: {
      compact_no_dock: 1,
      assets_skewed: 1,
      not_live: 1,
      router_unavailable: 4,
      file_send: 2,
      direct_send: 7,
    },
  });

  // Returned snapshot is detached (mutating it does not alter internal counters).
  snap.skips.compact_no_dock = 999;
  assert.equal(diag.snapshot().skips.compact_no_dock, 1);

  // onSessionReset clears all counters even when no dock is mounted.
  hasDock = false;
  sandbox.routerStack = null;
  for (const fn of resetHooks) fn();
  assert.deepEqual(JSON.parse(JSON.stringify(diag.snapshot())), {
    sent: 0,
    skips: {
      compact_no_dock: 0,
      assets_skewed: 0,
      not_live: 0,
      router_unavailable: 0,
      file_send: 0,
      direct_send: 0,
    },
  });

  // pagehide teardown clears all counters even when no dock is mounted.
  sandbox.compact = true;
  compactAttr = true;
  assert.equal(outboxPost({ text: "compact-again" }), false);
  assert.equal(diag.snapshot().skips.compact_no_dock, 1);
  for (const fn of winListeners.get("pagehide") ?? []) fn();
  assert.equal(diag.snapshot().skips.compact_no_dock, 0);
});

test("dashboard-stream routerOpenSettings and routerWarn bridge framed, top-level, and plain draft warnings", () => {
  const source = [
    "dashboard-stream.js",
    "dashboard-stream-patches.js",
    "dashboard-stream-reload.js",
    "dashboard-stream-connect.js",
  ].map(name => readFileSync(new URL("../../internal/wsdashboard/assets/" + name, import.meta.url), "utf8")).join("");
  const start = source.indexOf("  function routerOpenSettings(");
  const end = source.indexOf("  if (window.WsRouterStack && $(\"erouter-dock\"))", start);
  assert.ok(start >= 0 && end > start, "routerOpenSettings/routerWarn helpers must exist in dashboard-stream.js");
  const snippet = source.slice(start, end);

  const runBridge = (opts: { framed: boolean; hasWsOpenSettings: boolean }) => {
    const calls: string[] = [];
    const toasts: Array<{ text: string; opts: unknown }> = [];
    const noteWarns: string[] = [];
    const loc = { origin: "http://localhost:8080", href: "http://localhost:8080/s/lead1" };
    const sandbox: Record<string, unknown> = {
      framed: opts.framed,
      shPost: (kind: string, m: Record<string, unknown>) => calls.push(`shPost:${kind}:${m.href}`),
      noteWarn: (text: string) => noteWarns.push(text),
      window: {
        location: loc,
        WsToast: { show: (text: string, o: unknown) => toasts.push({ text, opts: o }) },
        ...(opts.hasWsOpenSettings ? { wsOpenSettings: (href: string) => calls.push(`wsOpenSettings:${href}`) } : {}),
      },
    };
    const ctx = vm.createContext(sandbox);
    vm.runInContext(snippet + "\nthis.__open = routerOpenSettings; this.__warn = routerWarn;", ctx);
    return {
      open: sandbox.__open as (href: string) => void,
      warn: sandbox.__warn as (text: string, o?: Record<string, unknown>) => void,
      calls,
      toasts,
      noteWarns,
      loc,
    };
  };

  // Framed with window.wsOpenSettings routes through shell settings bridge.
  const framedShell = runBridge({ framed: true, hasWsOpenSettings: true });
  framedShell.open("/settings?section=tier_routing");
  assert.deepEqual(framedShell.calls, ["wsOpenSettings:/settings?section=tier_routing"]);

  // Framed fallback without wsOpenSettings relays nav via shPost.
  const framedPost = runBridge({ framed: true, hasWsOpenSettings: false });
  framedPost.open("/settings?section=tier_routing");
  assert.deepEqual(framedPost.calls, ["shPost:nav:http://localhost:8080/settings?section=tier_routing"]);

  // Top-level with window.wsOpenSettings routes through shell settings bridge.
  const topShell = runBridge({ framed: false, hasWsOpenSettings: true });
  topShell.open("/settings?section=tier_routing");
  assert.deepEqual(topShell.calls, ["wsOpenSettings:/settings?section=tier_routing"]);

  // Top-level fallback sets location.href.
  const topFallback = runBridge({ framed: false, hasWsOpenSettings: false });
  topFallback.open("/settings?section=tier_routing");
  assert.equal(topFallback.loc.href, "/settings?section=tier_routing");

  // Plain draft warning calls noteWarn; failure warning forwards kind/onClick/actions to WsToast.show.
  topShell.warn("draft msg");
  assert.deepEqual(topShell.noteWarns, ["draft msg"]);
  assert.equal(topShell.toasts.length, 0);

  const click = () => {};
  const run = () => {};
  topShell.warn("fail msg", { onClick: click, actions: [{ label: "Tier routing", run }] });
  assert.equal(topShell.toasts.length, 1);
  const shown = topShell.toasts[0] as { text: string; opts: { kind: string; onClick: unknown; actions: Array<{ label: string; run: unknown }> } };
  assert.equal(shown.text, "fail msg");
  assert.equal(shown.opts.kind, "warn");
  assert.equal(shown.opts.onClick, click);
  assert.equal(shown.opts.actions.length, 1);
  assert.equal(shown.opts.actions[0]!.label, "Tier routing");
  assert.equal(shown.opts.actions[0]!.run, run);
});

function setupDensity() {
  let next = { generation: "g1", revision: 0, cards: [] as Array<ReturnType<typeof card>> };
  const writes: unknown[] = [];
  const h = setupRouterHarness(async (_url, init) => {
    if (init?.method === "POST") {
      const body = JSON.parse(init.body as string) as { id: string; dismissed: boolean };
      writes.push(body);
      next = {
        ...next, revision: next.revision + 1,
        cards: next.cards.map(c => c.id === body.id ? { ...c, dismissed: body.dismissed } : c),
      };
    }
    return Response.json(next);
  });
  const publish = async (...cards: Array<ReturnType<typeof card>>) => {
    next = { generation: "g1", revision: next.revision + 1, cards };
    h.ctl.wake("rev-" + next.revision);
    await h.flush();
  };
  const click = async (id: string, action: string) => {
    const node = h.scroll.children.find(n => n.dataset.id === id)!;
    h.scroll.dispatch("click", { target: node.querySelectorAll("button").find(b => b.dataset.act === action)! });
    await h.flush();
  };
  const ids = () => h.scroll.children.map(n => n.dataset.id);
  const expanded = () => h.scroll.children.filter(n => !n.classList.contains("is-collapsed")).map(n => n.dataset.id);
  return { h, writes, publish, click, ids, expanded };
}

const pre = (status: "running" | "done", extra: Record<string, unknown> = {}) =>
  card("pre", status, { route: "sidecar-pre", agent: "whiteboard-executor", ...extra });

test("router-stack keeps an older collapsed card collapsed when a server push dismisses the top card", async () => {
  const d = setupDensity();
  try {
    await d.publish(card("old", "done"));
    await d.publish(card("old", "done"), pre("running"));
    assert.deepEqual(d.expanded(), ["pre"]);
    await d.publish(card("old", "done"), pre("done", { dismissed: true }));
    assert.deepEqual(d.ids(), ["old"]);
    assert.deepEqual(d.expanded(), []);
    assert.deepEqual(d.writes, []);
  } finally {
    d.h.cleanup();
  }
});

test("router-stack auto-expands a genuinely new card delivered by a server push", async () => {
  const d = setupDensity();
  try {
    await d.publish(card("old", "done"), pre("running"));
    await d.publish(card("old", "done"), pre("done", { dismissed: true }), card("new", "running"));
    assert.deepEqual(d.ids(), ["new", "old"]);
    assert.deepEqual(d.expanded(), ["new"]);
  } finally {
    d.h.cleanup();
  }
});

test("router-stack auto-expands the older card when the user dismisses the top card", async () => {
  const d = setupDensity();
  try {
    await d.publish(card("old", "done"));
    await d.publish(card("old", "done"), card("top", "done"));
    assert.deepEqual(d.expanded(), ["top"]);
    await d.click("top", "dismiss");
    assert.equal(d.writes.length, 1);
    assert.deepEqual(d.ids(), ["old"]);
    assert.deepEqual(d.expanded(), ["old"]);
  } finally {
    d.h.cleanup();
  }
});

test("router-stack keeps an already expanded older card expanded when the top card auto-dismisses", async () => {
  const d = setupDensity();
  try {
    await d.publish(card("old", "done"));
    await d.publish(card("old", "done"), pre("running"));
    await d.click("old", "toggle");
    assert.deepEqual(d.expanded(), ["pre", "old"]);
    await d.publish(card("old", "done"), pre("done", { dismissed: true }));
    assert.deepEqual(d.ids(), ["old"]);
    assert.deepEqual(d.expanded(), ["old"]);
  } finally {
    d.h.cleanup();
  }
});
