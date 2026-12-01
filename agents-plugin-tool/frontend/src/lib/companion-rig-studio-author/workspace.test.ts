import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { runInNewContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import { mountStudioWorkspace } from "./workspace.ts";
import { recompileStudioAsset } from "./asset.ts";
import type { StudioAsset } from "./asset.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";

class Element {
  children: Element[] = []; hidden = false; textContent = ""; value = ""; className = ""; disabled = false;
  dataset = {}; style = { setProperty() {} }; classList = { toggle() {}, add() {}, remove() {}, contains() { return false; } };
  listeners = new Map<string, (event: unknown) => void>();
  contentWindow = { postMessage: (data: unknown) => { this.messages.push(data); } }; messages: unknown[] = [];
  append(...nodes: Element[]) { this.children.push(...nodes); }
  replaceChildren(...nodes: Element[]) { this.children = nodes; }
  setAttribute() {} removeAttribute() {} addEventListener(name: string, fn: (event: unknown) => void) { this.listeners.set(name, fn); }
}
class Events {
  static all: Events[] = [];
  listeners = new Map<string, (event: { data: string }) => void>();
  constructor() { Events.all.push(this); }
  addEventListener(name: string, fn: (event: { data: string }) => void) { this.listeners.set(name, fn); }
  emit(name: string, data = {}) { this.listeners.get(name)?.({ data: JSON.stringify(data) }); }
  close() {}
}
const tick = () => new Promise<void>(resolve => setImmediate(resolve));
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done; }); return { promise, resolve }; }
async function asset(key = "hips", amount = 0): Promise<StudioAsset> {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 2, loop: [0, 2],
    steps: [["at", 0], ["mark", "keep"], ["hips", ["pos_of", "hips"], { offset: [amount, 0, 0] }]] });
  const closure = await engine.loadClipClosure(key, async () => raw);
  return { engine, document: engine.validateClipV2(raw).document, program: engine.compileClosure(closure), duration: 2, loop: [0, 2000] };
}
type History = StudioBridge["history"] & { undo(): unknown; redo(): unknown; getDebugState(): { undoCount: number }; cloneItemSlice(item: StudioItem): StudioItem };
async function fixture() {
  const nodes = new Map<string, Element>(), messages = new Map<string, (event: unknown) => void>();
  const node = (id: string) => { if (!nodes.has(id)) nodes.set(id, new Element()); return nodes.get(id)!; };
  const timers = new Map<number, () => void>(); let timer = 0;
  const doc = { getElementById: node, createElement: () => new Element(), querySelectorAll: () => [] };
  Object.assign(globalThis, { document: doc, location: { origin: "http://studio.test" }, EventSource: Events,
    window: { addEventListener: (name: string, fn: (event: unknown) => void) => messages.set(name, fn), setTimeout: (fn: () => void) => { timers.set(++timer, fn); return timer; } } });
  const first = await asset();
  const state: StudioBridge["state"] = { packInfo: { id: "one", renderer: "vrm" }, manifest: {}, rev: "r0", items: new Map(), selectedKey: "hips", selectedKfIdx: 0,
    playTime: .4, v2Total: 14.4, playing: false, saving: false, calibrationDirty: false, inspectorTab: "clip", boot: { stdRefs: [] } };
  state.items.set("hips", { key: "hips", kind: "clip-v2", clip: first.document, v2Asset: first, saved: true });
  const C = {} as { rigStudioHistory: { createHistoryManager(options: unknown): History; cloneItemSlice(item: StudioItem): StudioItem } };
  runInNewContext(readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js", import.meta.url), "utf8"), { window: { WsCompanion: C }, setTimeout, clearTimeout });
  const history = C.rigStudioHistory.createHistoryManager({ getItems: () => state.items, getCalibration: () => ({}), getSelection: () => ({ selectedKey: state.selectedKey }) });
  history.cloneItemSlice = C.rigStudioHistory.cloneItemSlice;
  const banners: string[] = [], contexts: Record<string, unknown>[] = [];
  const get = () => state.items.get(state.selectedKey)!;
  let catalog: () => Promise<unknown> = async () => ({ packs: [{ id: state.packInfo!.id, rev: state.rev }] });
  let manifest: () => Promise<unknown> = async () => ({ clips_v2: { actions: [] } });
  Object.assign(globalThis, { fetch: async (url: string, options?: { body?: string }) => {
    if (url === "/api/companion/packs") return { ok: true, json: catalog };
    if (url.endsWith("/session")) return { ok: true, json: async () => ({ frame_url: "/s/session?studio=1" }) };
    if (url.endsWith("/context")) contexts.push(JSON.parse(options!.body!) as Record<string, unknown>);
    return { ok: true, json: manifest };
  } });
  const S = { state, history, ui: { inspBody: new Element(), inspHead: new Element(), lane: new Element(), railScroll: new Element() },
    isPackAuthorable: () => ({ ok: true }), getSelectedItem: get, showBanner: (text: string) => banners.push(text), showToast() {},
    syncTopBar() {}, renderRail() {}, renderTimeline() {}, renderInspector() {}, renderExpoStrip() {}, evaluateCurrentPose() {}, updateTimelineTimeReadout() {}, setPlaying() {},
    async selectClip(key: string) { state.selectedKey = key; }, async loadPackAndBoot() {},
    stage: { setAuthorGizmo() {}, getAuthorBasis: () => ({ rotation: [0, 0, 0, 1] }), getAuthorEdit: () => ({ kind: "world-delta", delta: [.1, 0, 0] }) },
    saveDirtyBatch: async () => { for (const item of state.items.values()) history.recordSavedItem(item); }
  } as unknown as StudioBridge;
  let open: (pack: { id: string }, key: string) => Promise<StudioAsset> = async (_pack, key) => asset(key);
  const workspace = mountStudioWorkspace(S, { open: (pack, key) => open(pack, key) }); S.author = workspace;
  history.recordSavedItem(get());
  await workspace.pack(); workspace.selection();
  return { S, workspace, history, state, get, banners, contexts, nodes, messages,
    event: () => Events.all.at(-1)!, catalog(fn: typeof catalog) { catalog = fn; }, manifest(fn: typeof manifest) { manifest = fn; }, open(fn: typeof open) { open = fn; } };
}

test("initial stream reconciliation closes the catalog gap, preserves dirty AST, and cannot roll back a fresh SSE revision", async () => {
  const f = await fixture();
  f.manifest(async () => ({ clips_v2: { actions: [{ key: "hips" }, { key: "gap" }] } }));
  const local = await asset("hips", .3); f.get().clip = local.document; f.history.syncItemDirty(f.get());
  f.event().emit("open"); await tick();
  assert.equal(f.state.items.has("gap"), true, "clip written before initial SSE open is reconciled");
  assert.equal(JSON.stringify(f.get().clip), JSON.stringify(local.document), "reconcile preserves current user edits");
  const catalog = deferred<unknown>(); f.catalog(() => catalog.promise);
  f.event().emit("open"); await tick();
  f.event().emit("clip-v2-error", { pack_id: "one", path: "clips-v2/", etag: "fresh", error: "invalid directory" });
  catalog.resolve({ packs: [{ id: "one", rev: "stale" }] }); await f.workspace.flush();
  assert.equal(f.state.rev, "fresh", "catalog snapshot cannot overwrite a later SSE ETag");
  const ackCatalog = deferred<unknown>(); f.catalog(() => ackCatalog.promise);
  f.event().emit("open"); await tick();
  f.state.rev = "ack-fresh";
  ackCatalog.resolve({ packs: [{ id: "one", rev: "before-ack" }] }); await f.workspace.flush();
  assert.equal(f.state.rev, "ack-fresh", "catalog snapshot cannot overwrite a later PUT ACK either");
});

test("SSE owns deep AST snapshots with opaque compile contexts, fresh error ETag, and sibling path errors", async () => {
  const f = await fixture(), first = f.get().v2Asset!;
  const circular = { self: {} }; circular.self = circular;
  Object.assign(first, { circular });
  assert.equal(f.history.cloneItemSlice(f.get()).v2Asset, first);
  const next = await asset("hips", .2);
  f.event().emit("clip-v2-updated", { pack_id: "one", key: "hips", etag: "r1", clip: next.document, source: "agent" });
  await f.workspace.flush();
  assert.notEqual(f.get().v2Asset, first);
  assert.deepEqual(f.get().clip, next.document);
  assert.equal(f.state.playTime, .4); assert.equal(f.state.v2Total, 14.4);
  f.history.undo(); f.workspace.restore();
  assert.equal(JSON.stringify(f.get().clip), JSON.stringify(first.document));
  f.history.redo(); f.workspace.restore();
  f.event().emit("clip-v2-error", { pack_id: "one", key: "hips", etag: "bad-rev", error: "invalid bytes" });
  await f.workspace.flush();
  assert.equal(f.state.rev, "bad-rev"); assert.equal(f.get().diskInvalid, true);
  f.history.undo(); f.workspace.restore();
  assert.equal(f.get().diskInvalid, false); assert.equal(f.get().dirty, true, "undo repairs disk-invalid baseline");
  f.event().emit("clip-v2-error", { pack_id: "one", path: "clips-v2/", etag: "dir-rev", error: "directory rejected" });
  await f.workspace.flush();
  f.workspace.saved("hips");
  assert.match(f.banners.at(-1)!, /clips-v2\/.*directory rejected/);
});

test("initial SSE open reconciles, and a deferred old-pack fetch cannot mutate a switched workspace", async () => {
  const f = await fixture(), catalog = deferred<unknown>();
  f.catalog(() => catalog.promise);
  f.event().emit("open"); await tick();
  f.state.packInfo = { id: "two", renderer: "vrm" }; f.state.rev = "two-rev";
  await f.workspace.pack();
  catalog.resolve({ packs: [{ id: "one", rev: "old-rev" }] });
  await tick(); assert.equal(f.state.rev, "two-rev");
  const oldOpen = deferred<StudioAsset>();
  f.open(() => oldOpen.promise);
  f.event().emit("clip-v2-updated", { pack_id: "two", key: "new", etag: "two-2", clip: (await asset("new")).document });
  await tick();
  f.state.packInfo = { id: "three", renderer: "vrm" }; f.state.rev = "three-rev";
  await f.workspace.pack(); oldOpen.resolve(await asset("new")); await tick();
  assert.equal(f.state.rev, "three-rev"); assert.equal(f.state.items.has("new"), false);
});

test("old ACK cannot drain a new active gesture; release resumes and before-send settles latest context", async () => {
  const f = await fixture(), ack = deferred<void>(); let count = 0;
  f.get().clip = recompileStudioAsset(f.get().v2Asset!, (await asset("hips", .1)).document).document;
  f.history.syncItemDirty(f.get());
  f.S.saveDirtyBatch = async () => {
    count++; const submitted = f.history.cloneItemSlice(f.get());
    if (count === 1) await ack.promise;
    f.history.recordSavedItem(f.get(), submitted);
  };
  const saving = f.workspace.flush(); await tick();
  f.workspace.pose(); f.workspace.gizmoState(true); f.workspace.gizmoMove();
  ack.resolve(); await assert.rejects(saving, /active Studio edit/);
  assert.equal(count, 1, "no second PUT while pointer gesture is active");
  f.workspace.gizmoState(false); await f.workspace.flush(); assert.equal(count, 2);
  const frame = f.nodes.get("studioChat")!;
  f.messages.get("message")!({ origin: "http://studio.test", source: frame.contentWindow, data: { wsCompanionCompact: "before-send", reqId: "now" } });
  await tick();
  assert.ok(f.contexts.length);
  assert.equal(f.contexts.at(-1)!.playhead_s, .4);
  const tweaks = f.contexts.at(-1)!.recent_user_tweaks as { before: number; after: number }[];
  assert.equal(tweaks.length, 1, "a completed gizmo gesture is one context tweak");
  assert.equal(tweaks[0]!.before, .1); assert.equal(tweaks[0]!.after, .2);
  assert.deepEqual(frame.messages.at(-1), { wsCompanionCompact: "before-send-ack", reqId: "now", ok: true, error: undefined });
  assert.equal("root" in f.contexts.at(-1)!, false);
  assert.equal("last_validation_error" in f.contexts.at(-1)!, false);
});
