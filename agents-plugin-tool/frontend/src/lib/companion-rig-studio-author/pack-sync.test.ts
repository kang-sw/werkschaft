import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { runInNewContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import { convertV1Clip, createNewV2Clip } from "./pack-sync.ts";
import type { ClipMutationContext } from "./pack-sync.ts";
import { mountStudioDrawer } from "./drawer.ts";
import { mountStudioWorkspace } from "./workspace.ts";
import type { StudioAsset } from "./asset.ts";
import type { DrawerMode, StudioBridge, StudioItem } from "./bridge.ts";

class Element {
  children: Element[] = [];
  parent: Element | null = null;
  hidden = false;
  textContent = "";
  value = "";
  checked = false;
  className = "";
  disabled = false;
  dataset: Record<string, string> = {};
  style = { bottom: "", left: "", setProperty() {} };
  classList = {
    set: new Set<string>(),
    toggle(name: string, force?: boolean) {
      if (force === undefined) {
        if (this.set.has(name)) this.set.delete(name);
        else this.set.add(name);
      } else if (force) this.set.add(name);
      else this.set.delete(name);
    },
    add(name: string) { this.set.add(name); },
    remove(name: string) { this.set.delete(name); },
    contains(name: string) { return this.set.has(name); },
  };
  listeners = new Map<string, (event: unknown) => void>();
  contentWindow = { postMessage() {} };
  append(...nodes: Element[]) {
    for (const n of nodes) { n.parent = this; this.children.push(n); }
  }
  replaceChildren(...nodes: Element[]) {
    for (const c of this.children) c.parent = null;
    this.children = [];
    this.append(...nodes);
  }
  querySelectorAll() { return []; }
  setAttribute() {}
  removeAttribute() {}
  addEventListener(name: string, fn: (event: unknown) => void) { this.listeners.set(name, fn); }
  contains(node: unknown): boolean {
    if (node === this) return true;
    return this.children.some(c => c.contains(node));
  }
  click() { this.listeners.get("click")?.({ target: this, stopPropagation() {} }); }
}

class Events {
  listeners = new Map<string, (event: { data: string }) => void>();
  addEventListener(name: string, fn: (event: { data: string }) => void) { this.listeners.set(name, fn); }
  close() {}
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

async function asset(key = "hips"): Promise<StudioAsset> {
  const raw = JSON.stringify({
    schema: "ws-companion-clip/v2",
    key,
    dur: 2,
    loop: [0, 2],
    steps: [["at", 0], ["mark", "start"], ["expr", "neutral", 0]],
  });
  const closure = await engine.loadClipClosure(key, async () => raw);
  return { engine, document: engine.validateClipV2(raw).document, program: engine.compileClosure(closure), duration: 2, loop: [0, 2000] };
}

function setupDOM() {
  const nodes = new Map<string, Element>();
  const node = (id: string) => {
    if (!nodes.has(id)) nodes.set(id, new Element());
    return nodes.get(id)!;
  };
  // Mirror companion-rig-studio.tmpl drawer hierarchy for F3 visibility assertions.
  const drawerV2Body = node("drawerV2Body");
  const v1ConvertWarnBox = node("v1ConvertWarnBox");
  const v1ConvertWarnings = node("v1ConvertWarnings");
  const v1ConvertWarnDismiss = node("v1ConvertWarnDismiss");
  v1ConvertWarnBox.hidden = true;
  v1ConvertWarnings.hidden = true;
  v1ConvertWarnBox.append(v1ConvertWarnings, v1ConvertWarnDismiss);
  drawerV2Body.append(v1ConvertWarnBox, node("inspBody"));
  const drawerV1Body = node("drawerV1Body");
  drawerV1Body.hidden = true;

  const doc = {
    getElementById: node,
    createElement: () => new Element(),
    querySelectorAll: () => [],
    addEventListener() {},
  };
  const win = {
    addEventListener() {},
    setTimeout: (fn: () => void) => { void fn; return 1; },
    WsCompanion: {
      rigStudio: {
        SENTINEL_STD_SEED: {
          idle: "std:pose/idle-relaxed",
          laptop_work: "std:motion/laptop_work",
        },
      },
    },
  };
  Object.assign(globalThis, {
    document: doc,
    window: win,
    location: { origin: "http://studio.test", hash: "" },
    EventSource: Events,
    clearTimeout() {},
    requestAnimationFrame: (fn: FrameRequestCallback) => { fn(0); return 0; },
  });
  return { nodes, node };
}

type History = StudioBridge["history"] & { cloneItemSlice(item: StudioItem): StudioItem };

async function workspaceFixture() {
  const { nodes } = setupDOM();
  const first = await asset("hips");
  const state: StudioBridge["state"] = {
    packInfo: { id: "pack-a", renderer: "vrm" },
    manifest: {},
    rev: "rev-a0",
    revEpoch: 0,
    items: new Map(),
    selectedKey: "hips",
    selectedKfIdx: 0,
    drawerMode: "timeline-v1",
    playTime: 0,
    v2Total: 0,
    playing: false,
    saving: false,
    calibrationDirty: false,
    boot: { stdRefs: [] },
  };
  state.items.set("hips", { key: "hips", kind: "clip-v2", clip: first.document, v2Asset: first, saved: true });
  state.items.set("laptop_work", { key: "laptop_work", kind: "builtin", isSentinel: true, saved: false, clip: null, v2Asset: null });
  state.items.set("idle", { key: "idle", kind: "builtin", isSentinel: true, saved: false, clip: null, v2Asset: null });

  const C = {} as { rigStudioHistory: { createHistoryManager(options: unknown): History; cloneItemSlice(item: StudioItem): StudioItem } };
  runInNewContext(
    readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js", import.meta.url), "utf8"),
    { window: { WsCompanion: C }, setTimeout, clearTimeout },
  );
  const history = C.rigStudioHistory.createHistoryManager({
    getItems: () => state.items,
    getCalibration: () => ({}),
    getSelection: () => ({ selectedKey: state.selectedKey }),
  });
  history.cloneItemSlice = C.rigStudioHistory.cloneItemSlice;

  const banners: string[] = [];
  const selected: string[] = [];
  let broadcasts = 0;
  const S = {
    state,
    history,
    ui: { inspBody: nodes.get("inspBody")!, inspHead: new Element(), lane: new Element(), railScroll: new Element() },
    isPackAuthorable: () => ({ ok: true }),
    getSelectedItem: () => state.items.get(state.selectedKey) ?? null,
    showBanner: (msg: string) => { banners.push(msg); },
    showToast() {},
    syncTopBar() {},
    renderRail() {},
    renderTimeline() {},
    renderInspector() {},
    renderExpoStrip() {},
    evaluateCurrentPose() {},
    updateTimelineTimeReadout() {},
    setPlaying() {},
    notifyBroadcast: () => { broadcasts++; },
    async selectClip(key: string) { selected.push(key); state.selectedKey = key; },
    async loadPackAndBoot() {},
    stage: { setAuthorGizmo() {}, getAuthorBasis: () => undefined, getAuthorEdit: () => undefined },
    saveDirtyBatch: async () => {},
  } as unknown as StudioBridge;

  let unpackResponse: (body: Record<string, unknown>) => Record<string, unknown> = () => ({
    unpacked: ["laptop_work"],
    skipped: [],
    pack: { id: "pack-a", rev: "rev-a1" },
  });
  let manifestBody: Record<string, unknown> = {
    clips_v2: {
      actions: [{ key: "hips" }],
      sentinels: { laptop_work: { file: "clips-v2/laptop_work.clip2.json" } },
    },
  };
  const unpackCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
  Object.assign(globalThis, {
    fetch: async (url: string, options?: { body?: string }) => {
      if (url === "/api/companion/packs") return { ok: true, json: async () => ({ packs: [{ id: state.packInfo!.id, rev: state.rev }] }) };
      if (url.endsWith("/session")) return { ok: true, json: async () => ({ frame_url: "/s/session?studio=1" }) };
      if (url.endsWith("/clips-v2/unpack")) {
        const parsed = JSON.parse(options!.body!) as Record<string, unknown>;
        unpackCalls.push({ url, body: parsed });
        return { ok: true, json: async () => unpackResponse(parsed) };
      }
      return { ok: true, json: async () => manifestBody };
    },
  });

  const workspace = mountStudioWorkspace(S, { open: async (_pack, key) => asset(key) });
  S.author = workspace;
  await workspace.pack();
  return {
    S,
    workspace,
    state,
    nodes,
    banners,
    selected,
    unpackCalls,
    getBroadcasts: () => broadcasts,
    setUnpackResponse: (fn: typeof unpackResponse) => { unpackResponse = fn; },
    setManifest: (next: Record<string, unknown>) => { manifestBody = next; },
  };
}

test("F1: seedSentinelFromStd sends sentinel key and selects upgraded override on success", async () => {
  const f = await workspaceFixture();
  const seed = (f.S as unknown as { seedSentinelFromStd: (item: StudioItem) => Promise<boolean> }).seedSentinelFromStd;
  const ok = await seed(f.state.items.get("laptop_work")!);

  assert.equal(ok, true);
  assert.equal(f.unpackCalls.length, 1);
  assert.equal(f.unpackCalls[0]!.url, "/api/companion/packs/pack-a/clips-v2/unpack");
  assert.deepEqual(f.unpackCalls[0]!.body, {
    refs: ["std:motion/laptop_work"],
    sentinel: "laptop_work",
    overwrite: false,
  });
  assert.equal(f.state.rev, "rev-a1");
  assert.equal(f.state.items.get("laptop_work")?.kind, "clip-v2");
  assert.deepEqual(f.selected, ["laptop_work"]);
  assert.equal(f.state.drawerMode, "timeline-v2");
  assert.equal(f.banners.length, 0);
  assert.equal(f.getBroadcasts(), 1);
});

test("F1: seedSentinelFromStd surfaces skipped reason and never opens an empty v2 editor", async () => {
  const f = await workspaceFixture();
  f.state.selectedKey = "laptop_work";
  f.state.drawerMode = "timeline-v1";
  f.setUnpackResponse(() => ({
    unpacked: [],
    skipped: [{ ref: "std:motion/laptop_work", key: "laptop_work", reason: "a v2 action already uses this key" }],
    pack: { id: "pack-a", rev: "rev-a0" },
  }));

  const seed = (f.S as unknown as { seedSentinelFromStd: (item: StudioItem) => Promise<boolean> }).seedSentinelFromStd;
  const ok = await seed(f.state.items.get("laptop_work")!);

  assert.equal(ok, false);
  assert.equal(f.banners.length, 1);
  assert.match(f.banners[0]!, /a v2 action already uses this key/);
  assert.deepEqual(f.selected, [], "skipped sentinel seed must not select clip");
  assert.equal(f.state.drawerMode, "timeline-v1", "drawer must not switch to empty v2 editor on skipped seed");
  assert.equal(f.state.items.get("laptop_work")?.kind, "builtin");
  assert.equal(f.getBroadcasts(), 0);
});

test("F2: convertV1Clip aborts before POST if pack changes during flush and discards stale POST response", async () => {
  setupDOM();
  let generation = 1;
  const state: StudioBridge["state"] = {
    packInfo: { id: "pack-a", renderer: "vrm" },
    manifest: {},
    rev: "rev-a0",
    revEpoch: 0,
    items: new Map(),
    selectedKey: "hello",
    selectedKfIdx: 0,
    drawerMode: "timeline-v1",
    playTime: 0,
    v2Total: 0,
    playing: false,
    saving: false,
    calibrationDirty: false,
    boot: {},
  };
  let broadcasts = 0;
  const selected: string[] = [];
  const toasts: string[] = [];
  const modes: DrawerMode[] = [];
  const warningsSeen: string[][] = [];
  const S = {
    state,
    notifyBroadcast: () => { broadcasts++; },
    showToast: (m: string) => { toasts.push(m); },
    selectClip: async (k: string) => { selected.push(k); state.selectedKey = k; },
  } as unknown as StudioBridge;

  // Part 1: pack switches A -> B while flush("v2") is pending -> zero POSTs sent.
  const flushGate = deferred<void>();
  const requests: Array<{ url: string; headers?: Record<string, string> }> = [];
  Object.assign(globalThis, {
    fetch: async (url: string, init?: { headers?: Record<string, string> }) => {
      requests.push({ url, headers: init?.headers });
      return { ok: true, json: async () => ({ pack: { rev: "rev-a1" }, warnings: [] }) };
    },
  });
  const ctx: ClipMutationContext = {
    S,
    editable: () => true,
    packURL: () => "/api/companion/packs/" + encodeURIComponent(state.packInfo!.id),
    getGeneration: () => generation,
    flush: () => flushGate.promise,
    reconcile: async () => {},
    setDrawerMode: m => { modes.push(m); state.drawerMode = m; },
    setConvertWarnings: w => { warningsSeen.push(w); },
    flashItem: () => {},
  };

  const pendingFlush = convertV1Clip(ctx, "hello");
  state.packInfo = { id: "pack-b", renderer: "vrm" };
  state.rev = "rev-b0";
  generation++;
  flushGate.resolve();
  await pendingFlush;

  assert.equal(requests.length, 0, "must not POST convert-v1 after pack switched during flush");
  assert.equal(state.rev, "rev-b0");
  assert.equal(broadcasts, 0);
  assert.deepEqual(selected, []);

  // Part 2: pack switches B -> C while convert-v1 POST is in flight -> stale response discarded.
  const postGate = deferred<{ ok: boolean; json: () => Promise<Record<string, unknown>> }>();
  Object.assign(globalThis, {
    fetch: (url: string, init?: { headers?: Record<string, string> }) => {
      requests.push({ url, headers: init?.headers });
      return postGate.promise;
    },
  });
  ctx.flush = async () => {};
  const pendingPost = convertV1Clip(ctx, "hello");
  await Promise.resolve();
  assert.equal(requests.length, 1);
  assert.equal(requests[0]!.url, "/api/companion/packs/pack-b/clips-v2/hello/convert-v1");
  assert.equal(requests[0]!.headers?.["If-Match"], '"rev-b0"');

  state.packInfo = { id: "pack-c", renderer: "vrm" };
  state.rev = "rev-c0";
  state.selectedKey = "other";
  generation++;
  postGate.resolve({ ok: true, json: async () => ({ pack: { rev: "rev-b1" }, warnings: ["stale warning"] }) });
  await pendingPost;

  assert.equal(state.rev, "rev-c0", "stale convert response must not overwrite pack C rev");
  assert.equal(state.selectedKey, "other");
  assert.deepEqual(modes, []);
  assert.deepEqual(warningsSeen, []);
  assert.deepEqual(toasts, []);
  assert.equal(broadcasts, 0);
});

test("F2: createNewV2Clip aborts before PUT on pack switch during flush and discards stale PUT response", async () => {
  setupDOM();
  let generation = 1;
  const state: StudioBridge["state"] = {
    packInfo: { id: "pack-a", renderer: "vrm" },
    manifest: {},
    rev: "rev-a0",
    revEpoch: 0,
    items: new Map(),
    selectedKey: "hips",
    selectedKfIdx: 0,
    drawerMode: "timeline-v2",
    playTime: 0,
    v2Total: 0,
    playing: false,
    saving: false,
    calibrationDirty: false,
    boot: {},
  };
  let broadcasts = 0;
  const selected: string[] = [];
  const S = {
    state,
    notifyBroadcast: () => { broadcasts++; },
    showToast() {},
    selectClip: async (k: string) => { selected.push(k); state.selectedKey = k; },
  } as unknown as StudioBridge;

  const flushGate = deferred<void>();
  const requests: string[] = [];
  Object.assign(globalThis, {
    fetch: async (url: string) => {
      requests.push(url);
      return { ok: true, json: async () => ({ pack: { rev: "rev-a1" } }) };
    },
  });
  const ctx: ClipMutationContext = {
    S,
    editable: () => true,
    packURL: () => "/api/companion/packs/" + encodeURIComponent(state.packInfo!.id),
    getGeneration: () => generation,
    flush: () => flushGate.promise,
    reconcile: async () => {},
    setDrawerMode: () => {},
    setConvertWarnings: () => {},
    flashItem: () => {},
  };

  const duringFlush = createNewV2Clip(ctx, "custom_1");
  state.packInfo = { id: "pack-b", renderer: "vrm" };
  state.rev = "rev-b0";
  generation++;
  flushGate.resolve();
  await duringFlush;
  assert.equal(requests.length, 0, "must not PUT new clip after pack switch during flush");

  const putGate = deferred<{ ok: boolean; status: number; json: () => Promise<Record<string, unknown>> }>();
  Object.assign(globalThis, {
    fetch: (url: string) => { requests.push(url); return putGate.promise; },
  });
  ctx.flush = async () => {};
  const duringPut = createNewV2Clip(ctx, "custom_1");
  await Promise.resolve();
  assert.deepEqual(requests, ["/api/companion/packs/pack-b/clips-v2/custom_1"]);
  state.packInfo = { id: "pack-c", renderer: "vrm" };
  state.rev = "rev-c0";
  generation++;
  putGate.resolve({ ok: true, status: 200, json: async () => ({ pack: { rev: "rev-b1" } }) });
  await duringPut;

  assert.equal(state.rev, "rev-c0", "stale PUT response must not overwrite pack C rev");
  assert.deepEqual(selected, []);
  assert.equal(broadcasts, 0);
});

test("F3: conversion warnings render visibly inside #drawerV2Body after timeline-v2 switch and clear on dismiss or clip change", async () => {
  const { nodes } = setupDOM();
  const v2 = await asset("legacy_wave");
  const state: StudioBridge["state"] = {
    packInfo: { id: "pack-a", renderer: "vrm" },
    manifest: {},
    rev: "rev-a0",
    revEpoch: 0,
    items: new Map<string, StudioItem>([
      ["legacy_wave", { key: "legacy_wave", kind: "clip", clip: null, v2Asset: null, saved: true }],
      ["other_v2", { key: "other_v2", kind: "clip-v2", clip: v2.document, v2Asset: v2, saved: true }],
    ]),
    selectedKey: "legacy_wave",
    selectedKfIdx: 0,
    drawerMode: "timeline-v1",
    playTime: 0,
    v2Total: 0,
    playing: false,
    saving: false,
    calibrationDirty: false,
    boot: {},
  };
  const S = {
    state,
    notifyBroadcast() {},
    showToast() {},
    selectClip: async (k: string) => { state.selectedKey = k; },
  } as unknown as StudioBridge;

  const drawer = mountStudioDrawer(S, {
    editable: () => true,
    current: () => state.items.get(state.selectedKey) ?? null,
    getSimStatus: () => "builtin",
    setDrawerMode: mode => { state.drawerMode = mode; drawer.sync(); },
    updateMetadata() {},
    applySource: async () => {},
    convertV1: async () => {},
    toggleRows() {},
    onError() {},
  });

  Object.assign(globalThis, {
    fetch: async () => ({
      ok: true,
      json: async () => ({
        pack: { rev: "rev-a1" },
        warnings: [
          "kf 1: rightHand finger curl omitted (no v2 channel)",
          "kf 2: leftArm elbow hint approximated",
        ],
      }),
    }),
  });

  const ctx: ClipMutationContext = {
    S,
    editable: () => true,
    packURL: () => "/api/companion/packs/pack-a",
    getGeneration: () => 1,
    flush: async () => {},
    reconcile: async () => {
      state.items.set("legacy_wave", { key: "legacy_wave", kind: "clip-v2", clip: v2.document, v2Asset: v2, saved: true });
    },
    setDrawerMode: mode => { state.drawerMode = mode; drawer.sync(); },
    setConvertWarnings: (warnings, key) => drawer.setConvertWarnings(warnings, key),
    flashItem: () => {},
  };

  await convertV1Clip(ctx, "legacy_wave");

  const drawerV1Body = nodes.get("drawerV1Body")!;
  const drawerV2Body = nodes.get("drawerV2Body")!;
  const warnBox = nodes.get("v1ConvertWarnBox")!;
  const warnList = nodes.get("v1ConvertWarnings")!;
  assert.equal(state.drawerMode, "timeline-v2");
  assert.equal(drawerV1Body.hidden, true, "#drawerV1Body is hidden after v2 switch");
  assert.equal(drawerV2Body.hidden, false, "#drawerV2Body is visible after v2 switch");
  assert.equal(drawerV2Body.contains(warnBox), true, "warning box lives inside visible #drawerV2Body");
  assert.equal(drawerV1Body.contains(warnList), false, "warning list must not live inside hidden #drawerV1Body");
  assert.equal(warnBox.hidden, false, "warning box is visible");
  assert.equal(warnList.hidden, false, "warning list is visible");
  assert.deepEqual(
    warnList.children.map(li => li.textContent),
    [
      "kf 1: rightHand finger curl omitted (no v2 channel)",
      "kf 2: leftArm elbow hint approximated",
    ],
  );

  // Sync on the same clip preserves warnings.
  drawer.sync();
  assert.equal(warnBox.hidden, false);
  assert.equal(warnList.children.length, 2);

  // Selecting another clip clears conversion warnings.
  state.selectedKey = "other_v2";
  drawer.sync();
  assert.equal(warnBox.hidden, true);
  assert.equal(warnList.hidden, true);
  assert.equal(warnList.children.length, 0);

  // Re-setting warnings and clicking dismiss hides and clears them.
  drawer.setConvertWarnings(["approx channel"], "other_v2");
  assert.equal(warnBox.hidden, false);
  nodes.get("v1ConvertWarnDismiss")!.click();
  assert.equal(warnBox.hidden, true);
  assert.equal(warnList.hidden, true);
  assert.equal(warnList.children.length, 0);
});

test("Q5: new v2 PUT conflicts preserve revision fencing and request reload", async () => {
  const f = await workspaceFixture();
  const requests: Array<{ url: string; init: RequestInit }> = [];
  const ctx: ClipMutationContext = {
    S: f.S, editable: () => true, packURL: () => "/api/companion/packs/pack-a",
    getGeneration: () => 1, flush: async () => {}, reconcile: async () => { assert.fail("conflict must not reconcile"); },
    setDrawerMode() { assert.fail("conflict must not change mode"); }, setConvertWarnings() {}, flashItem() {},
  };
  for (const status of [409, 412]) {
    Object.assign(globalThis, { fetch: async (url: string, init: RequestInit) => {
      requests.push({ url, init });
      return { ok: false, status, json: async () => ({ error: "revision conflict" }) };
    } });
    await assert.rejects(createNewV2Clip(ctx, "new_clip"), { message: "revision conflict", reload: true });
    const request = requests.at(-1)!;
    assert.equal(request.init.method, "PUT");
    assert.equal((request.init.headers as Record<string, string>)["If-Match"], '"rev-a0"');
    assert.equal(JSON.parse(request.init.body as string).clip.key, "new_clip");
    assert.equal(f.state.rev, "rev-a0");
    assert.deepEqual(f.selected, []);
    assert.equal(f.getBroadcasts(), 0);
  }
});
