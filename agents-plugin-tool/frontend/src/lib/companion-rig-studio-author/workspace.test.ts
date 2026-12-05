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
  children: Element[] = []; hidden = false; textContent = ""; value = ""; className = ""; disabled = false; src = "";
  dataset = {}; style = { setProperty() {} }; classList = { toggle() {}, add() {}, remove() {}, contains() { return false; } };
  listeners = new Map<string, (event: unknown) => void>();
  contentWindow = { postMessage: (data: unknown) => { this.messages.push(data); } }; messages: unknown[] = [];
  append(...nodes: Element[]) { this.children.push(...nodes); }
  replaceChildren(...nodes: Element[]) { this.children = nodes; }
  setAttribute() {} removeAttribute(name: string) { if (name === "src") this.src = ""; } addEventListener(name: string, fn: (event: unknown) => void) { this.listeners.set(name, fn); }
}
class Events {
  static all: Events[] = [];
  closed = false;
  listeners = new Map<string, (event: { data: string }) => void>();
  constructor() { Events.all.push(this); }
  addEventListener(name: string, fn: (event: { data: string }) => void) { this.listeners.set(name, fn); }
  emit(name: string, data = {}) { this.listeners.get(name)?.({ data: JSON.stringify(data) }); }
  close() { this.closed = true; }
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
  Object.assign(globalThis, { requestAnimationFrame: (fn: FrameRequestCallback) => { fn(0); return 0; }, document: doc, location: { origin: "http://studio.test" }, EventSource: Events,
    clearTimeout: (id: number) => timers.delete(id),
    window: { addEventListener: (name: string, fn: (event: unknown) => void) => messages.set(name, fn), setTimeout: (fn: () => void) => { timers.set(++timer, fn); return timer; } } });
  const first = await asset();
  const state: StudioBridge["state"] = { packInfo: { id: "one", renderer: "vrm" }, manifest: {}, rev: "r0", items: new Map(), selectedKey: "hips", selectedKfIdx: 0,
    playTime: .4, v2Total: 14.4, playing: false, saving: false, calibrationDirty: false, inspectorTab: "clip", boot: { stdRefs: [] } };
  state.items.set("hips", { key: "hips", kind: "clip-v2", clip: first.document, v2Asset: first, saved: true });
  const C = {} as { rigStudioHistory: { createHistoryManager(options: unknown): History; cloneItemSlice(item: StudioItem): StudioItem } };
  runInNewContext(readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js", import.meta.url), "utf8"), { window: { WsCompanion: C }, setTimeout, clearTimeout });
  const history = C.rigStudioHistory.createHistoryManager({ getItems: () => state.items, getCalibration: () => ({}), getSelection: () => ({ selectedKey: state.selectedKey }) });
  history.cloneItemSlice = C.rigStudioHistory.cloneItemSlice;
  const banners: string[] = [], bannerOptions: { error?: boolean; reload?: boolean }[] = [], contexts: Record<string, unknown>[] = [];
  const get = () => state.items.get(state.selectedKey)!;
  let catalog: () => Promise<unknown> = async () => ({ packs: [{ id: state.packInfo!.id, rev: state.rev }] });
  let manifest: () => Promise<unknown> = async () => ({ clips_v2: { actions: [] } });
  const requests: string[] = [];
  Object.assign(globalThis, { fetch: async (url: string, options?: { body?: string }) => {
    requests.push(url);
    if (url === "/api/companion/packs") return { ok: true, json: catalog };
    if (url === "/api/companion/studio/session") return { ok: true, json: async () => ({ reply_id: "session", frame_url: "/s/session?studio=1" }) };
    if (url.startsWith("/agents/")) return { ok: true, json: async () => ({ id: "session", status: "idle", process: !url.endsWith("/stop"), can_control: true, safe_stop: true }) };
    if (url.endsWith("/context")) contexts.push(JSON.parse(options!.body!) as Record<string, unknown>);
    return { ok: true, json: manifest };
  } });
  const S = { state, history, ui: { inspBody: new Element(), inspHead: new Element(), lane: new Element(), railScroll: new Element() },
    isPackAuthorable: () => ({ ok: true }), getSelectedItem: get, showBanner: (text: string, options: { error?: boolean; reload?: boolean }) => { banners.push(text); bannerOptions.push(options); }, showToast() {},
    syncTopBar() {}, renderRail() {}, renderTimeline() {}, renderInspector() {}, renderExpoStrip() {}, evaluateCurrentPose() {}, updateTimelineTimeReadout() {}, setPlaying() {},
    async selectClip(key: string) { state.selectedKey = key; }, async loadPackAndBoot() {},
    stage: { setAuthorGizmo() {}, getAuthorBasis: () => ({ rotation: [0, 0, 0, 1] }), getAuthorEdit: () => ({ kind: "world-delta", delta: [.1, 0, 0] }) },
    saveDirtyBatch: async (scope = "all") => {
      for (const item of state.items.values()) if (scope === "all" || item.kind === "clip-v2") history.recordSavedItem(item);
      if (scope === "all") state.calibrationDirty = false;
    }
  } as unknown as StudioBridge;
  let open: (pack: { id: string }, key: string) => Promise<StudioAsset> = async (_pack, key) => asset(key);
  const workspace = mountStudioWorkspace(S, { open: (pack, key) => open(pack, key) }); S.author = workspace;
  history.recordSavedItem(get());
  await workspace.pack(); workspace.selection();
  return { S, workspace, history, state, get, banners, bannerOptions, contexts, nodes, messages, requests,
    async timers() { const pending = [...timers.values()]; timers.clear(); pending.forEach(fn => fn()); await tick(); },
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

test("a std-seeded sentinel clip replaces the built-in placeholder as a saved v2 override", async () => {
  const f = await fixture();
  f.state.items.set("laptop_work", { key: "laptop_work", kind: "builtin", isSentinel: true, saved: false, clip: null, v2Asset: null });
  const seeded = await asset("laptop_work");
  f.event().emit("clip-v2-updated", { pack_id: "one", key: "laptop_work", source: "unpack", etag: "seeded", clip: seeded.document });
  await tick(); await f.workspace.flush();
  const item = f.state.items.get("laptop_work")!;
  assert.equal(item.kind, "clip-v2");
  assert.equal(item.saved, true);
  assert.equal(item.isSentinel, true);
  assert.ok(item.v2Asset, "the v2 clip is opened for editing");
  assert.equal(JSON.stringify(item.clip), JSON.stringify(seeded.document));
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

test("a gizmo drag keeps writing to the clip it began on, even if the selection changes mid-drag", async () => {
  const f = await fixture();
  const other = await asset("other", 0);
  f.state.items.set("other", { key: "other", kind: "clip-v2", clip: other.document, v2Asset: other, saved: true });
  f.history.recordSavedItem(f.state.items.get("other")!);
  f.workspace.pose();
  const before = JSON.stringify(f.state.items.get("hips")!.clip), otherBefore = JSON.stringify(other.document);
  f.workspace.gizmoState(true);
  f.state.selectedKey = "other";
  f.workspace.gizmoMove();
  f.workspace.gizmoState(false);
  assert.notEqual(JSON.stringify(f.state.items.get("hips")!.clip), before, "the drag edited the clip it started on");
  assert.equal(JSON.stringify(f.state.items.get("other")!.clip), otherBefore, "the newly selected clip is untouched");
});

test("gizmo edits preserve a partial loop in the submitted clip payload", async () => {
  const f = await fixture();
  const item = f.get();
  const doc = { ...item.clip!, dur: 2.74, loop: [.85, 2.2] as [number, number] };
  item.v2Asset = recompileStudioAsset(item.v2Asset!, doc);
  item.clip = item.v2Asset.document;
  f.workspace.pose(); f.workspace.gizmoState(true); f.workspace.gizmoMove(); f.workspace.gizmoState(false);
  const body = f.workspace.buildPayload(item);
  assert.deepEqual(body.clip.loop, [.85, 2.2]);
  assert.equal(body.entry.loop, true);
});

test("toggleLoop remembers partial ranges, clamps them after duration shrink, and falls back without one", async () => {
  const f = await fixture();
  const item = f.get();
  const install = (doc: unknown) => {
    item.v2Asset = recompileStudioAsset(item.v2Asset!, engine.validateClipV2(JSON.stringify(doc)).document);
    item.clip = item.v2Asset.document;
  };
  install({ ...item.clip, dur: 2.74, loop: [.85, 2.2] });
  f.workspace.toggleLoop!();
  assert.equal(item.clip!.loop, false);
  f.workspace.toggleLoop!();
  assert.deepEqual(item.clip!.loop, [.85, 2.2], "OFF -> ON restores the authored partial range");
  install({ ...item.clip, dur: .5, loop: false });
  f.workspace.toggleLoop!();
  assert.deepEqual(item.clip!.loop, [0, .5], "a duration below the remembered start uses the safe fallback");
  await f.workspace.pack();
  install({ ...item.clip, dur: 2.74, loop: false });
  f.workspace.toggleLoop!();
  assert.deepEqual(item.clip!.loop, [0, 2.74], "a cleared remembered range uses the full duration");
});

test("saved OFF -> unchanged catalog reload clears the remembered partial range", async () => {
  const f = await fixture();
  const item = f.get();
  const install = (doc: unknown) => {
    item.v2Asset = recompileStudioAsset(item.v2Asset!, engine.validateClipV2(JSON.stringify(doc)).document);
    item.clip = item.v2Asset.document;
  };
  install({ ...item.clip, dur: 2.74, loop: [.85, 2.2] });
  f.workspace.toggleLoop!();
  f.workspace.toggleLoop!();
  assert.deepEqual(item.clip!.loop, [.85, 2.2], "an unsaved OFF -> ON still restores the partial range");
  f.workspace.toggleLoop!();
  await f.workspace.flush();
  const saved = recompileStudioAsset(await asset("hips"), item.clip!);
  f.open(async () => saved);
  f.manifest(async () => ({ clips_v2: { actions: [{ key: "hips" }] } }));
  f.event().emit("open");
  await f.workspace.flush();
  f.workspace.toggleLoop!();
  assert.deepEqual(item.clip!.loop, [0, 2.74], "unchanged saved loop:false reload uses the full duration");
});

test("keyless pack.json event advances the ETag and adopts agent catalog metadata without touching dirty items", async () => {
  const f = await fixture();
  f.state.items.get("hips")!.rawEntry = { key: "hips", description: "", expose: false };
  const local = await asset("busy", .3);
  f.state.items.set("busy", { key: "busy", kind: "clip-v2", clip: local.document, v2Asset: local, saved: true,
    rawEntry: { key: "busy", description: "mine", expose: false }, description: "mine", expose_to_agent: false });
  f.history.recordSavedItem(f.state.items.get("busy")!);
  f.state.items.get("busy")!.description = "user typing"; f.history.syncItemDirty(f.state.items.get("busy")!);
  f.manifest(async () => ({ clips_v2: { actions: [{ key: "hips", description: "agent", expose: true }, { key: "busy", description: "agent", expose: true }] } }));
  f.event().emit("clip-v2-updated", { pack_id: "one", path: "pack.json", etag: "cat-rev", source: "agent" });
  await f.workspace.flush();
  assert.equal(f.state.rev, "cat-rev", "the pack.json ETag is the next If-Match");
  const hips = f.get();
  assert.equal(hips.description, "agent"); assert.equal(hips.expose_to_agent, true);
  assert.equal(hips.dirty, false, "adopted catalog metadata is the saved baseline");
  assert.equal(f.workspace.buildPayload(hips).entry.expose, true, "a later save cannot revert the agent's expose");
  const busy = f.state.items.get("busy")!;
  assert.equal(busy.description, "user typing"); assert.equal(busy.expose_to_agent, false);
});

test("new agent draft PUT refreshes compiled duration/loop and preserves submitted metadata during later edits", async () => {
  const f = await fixture();
  const draft = { schema: "ws-companion-clip/v2", key: "draft", steps: [["at", .25], ["expr", "happy", .5, { dur: .75 }]] };
  const closure = await engine.loadClipClosure("draft", async () => JSON.stringify(draft));
  const program = engine.compileClosure(closure), info = engine.createPlayback(program).info;
  const opened = { engine, document: engine.validateClipV2(JSON.stringify(draft)).document, program, duration: info.duration / 1000, loop: info.loop };
  f.open(async () => opened);
  f.event().emit("clip-v2-updated", { pack_id: "one", key: "draft", etag: "draft-rev", source: "agent", clip: draft });
  await f.workspace.flush();
  const item = f.state.items.get("draft")!;
  assert.equal(f.workspace.buildPayload(item).entry.duration_s, 1);
  assert.equal(f.workspace.buildPayload(item).entry.loop, false);
  item.rawEntry = { ...item.rawEntry, future: { keep: true }, duration_s: 99, loop: false };
  item.description = "user description"; item.expose_to_agent = true;
  const install = (doc: unknown) => { item.v2Asset = recompileStudioAsset(item.v2Asset!, engine.validateClipV2(JSON.stringify(doc)).document); item.clip = item.v2Asset.document; };
  install({ ...draft, dur: 3, loop: [1, 3] });
  const submitted = f.history.cloneItemSlice(item);
  install({ ...draft, dur: 4, loop: false });
  const body = f.workspace.buildPayload(submitted);
  assert.deepEqual(JSON.parse(JSON.stringify(body.entry)), { key: "draft", description: "user description", expose: true, loop: true, duration_s: 3, future: { keep: true } });
  assert.equal(f.workspace.buildPayload(item).entry.duration_s, 4);
  install({ ...draft, steps: [["at", 0], ["expr", "happy", .5]], dur: .05, loop: false });
  assert.equal("duration_s" in f.workspace.buildPayload(item).entry, false, "legacy catalog cannot encode sub-100ms duration");
  install({ ...draft, loop: [0, 2] });
  assert.equal(f.workspace.buildPayload(item).entry.duration_s, 2, "loop range extends inferred duration");
});

test("v1 restore stays manual; v2 autosave excludes legacy/calibration while before-chat drains all", async () => {
  const f = await fixture();
  const legacy = { key: "legacy", kind: "clip", clip: null, v2Asset: null, dirty: true };
  f.state.items.set("legacy", legacy); f.state.selectedKey = "legacy"; f.state.calibrationDirty = true;
  const scopes: string[] = [], original = f.S.saveDirtyBatch;
  f.S.saveDirtyBatch = async scope => { scopes.push(scope!); await original(scope); };
  f.workspace.restore(); await f.timers();
  assert.deepEqual(scopes, [], "Undo of a v1 edit must not schedule network saves");
  f.state.selectedKey = "hips";
  f.get().clip = (await asset("hips", .3)).document; f.history.syncItemDirty(f.get());
  f.workspace.release(); await f.timers();
  assert.deepEqual(scopes, ["v2"]);
  assert.equal(legacy.dirty, true); assert.equal(f.state.calibrationDirty, true);
  const frame = f.nodes.get("studioChat")!;
  f.messages.get("message")!({ origin: "http://studio.test", source: frame.contentWindow, data: { wsCompanionCompact: "before-send", reqId: "legacy" } });
  await tick();
  assert.deepEqual(scopes, ["v2", "all"]);
  assert.equal(legacy.dirty, false); assert.equal(f.state.calibrationDirty, false);
  assert.ok(f.contexts.length);
  assert.equal((frame.messages.at(-1) as { ok: boolean }).ok, true);
});

test("before-chat promotes an active autosave and preserves conflict reload through error forwarding", async () => {
  const f = await fixture(), ack = deferred<void>(), scopes: string[] = [];
  f.get().clip = (await asset("hips", .2)).document; f.history.syncItemDirty(f.get()); f.state.calibrationDirty = true;
  f.S.saveDirtyBatch = async scope => {
    scopes.push(scope!);
    if (scope === "v2") { await ack.promise; f.history.recordSavedItem(f.get()); }
    else f.state.calibrationDirty = false;
  };
  const auto = f.workspace.flush("v2"); await tick();
  const frame = f.nodes.get("studioChat")!;
  const send = (reqId: string) => f.messages.get("message")!({ origin: "http://studio.test", source: frame.contentWindow, data: { wsCompanionCompact: "before-send", reqId } });
  send("promote"); await tick(); assert.equal(frame.messages.length, 0);
  ack.resolve(); await auto; await tick();
  assert.deepEqual(scopes, ["v2", "all"]); assert.equal((frame.messages.at(-1) as { ok: boolean }).ok, true);
  f.state.calibrationDirty = true;
  f.S.saveDirtyBatch = async () => { throw Object.assign(new Error("conflict"), { reload: true }); };
  send("failure"); await tick();
  assert.equal((frame.messages.at(-1) as { ok: boolean }).ok, false);
  assert.equal(f.bannerOptions.at(-1)!.reload, true);
});

test("state-machine SSE moves the pack revision and drives the simulator: update -> load(new etag) -> smoke -> POST -> stage", async () => {
  const f = await fixture(), base = globalThis.fetch, urls: string[] = [], posted: unknown[] = [];
  class Channel { static sent: unknown[] = []; postMessage(data: unknown) { Channel.sent.push(data); } close() {} }
  Object.assign(globalThis, { BroadcastChannel: Channel, fetch: async (url: string, options?: RequestInit) => {
    if (url.includes("/state-machine?rev=")) { urls.push(url); return new Response("no script", { status: 404 }); }
    if (url === "/api/companion/studio/state-machine-validation") { urls.push(url); posted.push(JSON.parse(String(options!.body))); return new Response(null, { status: 204 }); }
    return base(url as never, options as never);
  } });
  f.event().emit("state-machine-updated", { pack_id: "one", key: "state-machine", path: "state-machine.js", etag: "sm1", source: "agent" });
  assert.equal(f.state.rev, "sm1");
  for (let i = 0; i < 8 && Channel.sent.length === 0; i++) await tick();
  assert.deepEqual(urls, ["/api/companion/packs/one/state-machine?rev=sm1", "/api/companion/studio/state-machine-validation"]);
  assert.deepEqual((posted[0] as { packId: string; etag: string; ok: boolean }), { ...(posted[0] as object), packId: "one", etag: "sm1", ok: true });
  assert.deepEqual(Channel.sent, [{ type: "script", packId: "one", etag: "sm1" }]);
  f.event().emit("state-machine-error", { pack_id: "one", key: "state-machine", etag: "sm2", error: "state-machine.js: syntax error" });
  assert.equal(f.state.rev, "sm2", "a rejected file still moved the revision");
  f.event().emit("state-machine-updated", { pack_id: "other", etag: "x" });
  assert.equal(f.state.rev, "sm2", "another pack's script is ignored");
  await tick();
  assert.equal(urls.length, 2, "an error does not reload the running script");
});

test("Start from built-in matches the pack revision a clip-v2 SSE moved, not the one the simulator opened with", async () => {
  const f = await fixture(), base = globalThis.fetch, puts: RequestInit[] = [];
  Object.assign(globalThis, { fetch: async (url: string, options?: RequestInit) => {
    if (url === "/api/companion/state-machine/reference.js") return new Response("export function onEvent() { return null; }\n");
    if (url === "/api/companion/packs/one/state-machine" && options?.method === "PUT") {
      puts.push(options);
      return new Response(JSON.stringify({ error: "stop here" }), { status: 412 });
    }
    return base(url as never, options as never);
  } });
  f.event().emit("clip-v2-updated", { pack_id: "one", key: "other", etag: "\"c1\"" });
  assert.equal(f.state.rev, "c1");
  const find = (node: Element): Element | undefined =>
    (node.dataset as { simAction?: string }).simAction === "start-builtin" ? node : node.children.map(find).find(Boolean);
  const start = find(f.nodes.get("studioSim")!);
  assert.ok(start, "the simulator panel renders Start from built-in");
  start.listeners.get("click")!({});
  for (let i = 0; i < 8 && puts.length === 0; i++) await tick();
  assert.equal(puts.length, 1);
  assert.equal((puts[0]!.headers as Record<string, string>)["If-Match"], "\"c1\"");
});

test("context always posts for an active pack: none on deselect, VRM and playback state, cleared on pack switch", async () => {
  const f = await fixture();
  f.state.vrmMeta = { name: "Avatar", metaVersion: "1", bones: ["hips", "spine"], expressions: ["happy"] };
  f.state.playing = true;
  await f.timers();
  let last = f.contexts.at(-1)!;
  assert.equal(last.selection_state, "pack"); assert.equal(last.clip_key, "hips");
  assert.equal(last.playing, true); assert.equal(last.duration_s, 2);
  assert.deepEqual(last.vrm, { name: "Avatar", spec_version: "1", bones: ["hips", "spine"], expressions: ["happy"] });
  f.state.items.set("idle", { key: "idle", kind: "builtin", clip: null, v2Asset: null, isSentinel: true });
  f.state.selectedKey = "idle"; f.workspace.selection(); await f.timers();
  last = f.contexts.at(-1)!;
  assert.equal(last.selection_state, "none"); assert.equal(last.clip_key, ""); assert.equal(last.playing, false);
  assert.ok(last.vrm, "a none selection still reports the VRM");
  const before = f.contexts.length;
  f.state.packInfo = { id: "two", renderer: "vrm" }; await f.workspace.pack(); await tick();
  const cleared = f.contexts.slice(before).find(context => context.pack_id === "one");
  assert.equal(cleared?.selection_state, "none", "the unloaded pack's selection is cleared");
});

test("studio-preview commands apply for the own pack only, fresh only, and ack through context", async () => {
  const f = await fixture(), selected: string[] = [], playing: boolean[] = [];
  f.S.selectClip = async key => { selected.push(key); f.state.selectedKey = key; };
  f.S.setPlaying = value => { playing.push(value); f.state.playing = value; };
  const preview = async (command: Record<string, unknown>) => {
    f.event().emit("studio-preview", { pack_id: "one", issued_ms: Date.now(), ...command }); await f.workspace.flush(); await tick();
  };
  await preview({ id: "seek1", action: "seek", time_sec: 1.25 });
  assert.equal(f.contexts.at(-1)!.preview_ack, "seek1"); assert.equal(f.contexts.at(-1)!.playhead_s, 1.25);
  await preview({ id: "seek2", action: "seek", time_sec: 99 });
  assert.equal(f.state.playTime, 2, "seek clamps to the clip duration");
  await preview({ id: "play1", action: "play" });
  assert.equal(playing.at(-1), true); assert.equal(f.contexts.at(-1)!.preview_ack, "play1");
  await preview({ id: "sel1", action: "select", clip_key: "hips" });
  assert.deepEqual(selected, ["hips"]);
  await preview({ id: "bad1", action: "select", clip_key: "missing" });
  assert.equal(f.contexts.at(-1)!.preview_ack, undefined, "a failed command reports context without acking");
  assert.equal(f.contexts.some(context => context.preview_ack === "bad1"), false);
  assert.match(f.banners.at(-1)!, /Unknown clip missing/);
  const count = f.contexts.length;
  await preview({ id: "other", action: "play", pack_id: "two" });
  await preview({ id: "stale", action: "play", issued_ms: Date.now() - 20_000 });
  assert.equal(f.contexts.length, count, "foreign and stale commands are ignored");
});

test("reconcile adopts clips_v2.sentinels metadata and upgrades migrated legacy v1 entries (1994)", async () => {
  const f = await fixture();
  f.state.items.set("idle", { key: "idle", kind: "builtin", isSentinel: true, saved: false, clip: null, v2Asset: null });
  f.state.items.set("wave_v1", { key: "wave_v1", kind: "clip", saved: true, clip: null, v2Asset: null, dirty: false });
  f.manifest(async () => ({
    clips_v2: {
      actions: [{ key: "hips" }, { key: "wave_v1", description: "Converted wave", expose: true }],
      sentinels: { idle: { file: "clips-v2/idle.clip2.json", description: "Relaxed idle", expose: false } },
    },
  }));
  f.event().emit("open");
  await tick();
  await f.workspace.flush();
  const idle = f.state.items.get("idle")!;
  assert.equal(idle.kind, "clip-v2");
  assert.equal(idle.isSentinel, true);
  assert.equal(idle.description, "Relaxed idle");
  assert.equal(idle.dirty, false);
  const wave = f.state.items.get("wave_v1")!;
  assert.equal(wave.kind, "clip-v2", "migrated legacy v1 entry upgrades to clip-v2");
  assert.equal(wave.description, "Converted wave");
  assert.equal(wave.expose_to_agent, true);
  assert.equal(wave.dirty, false);
});

test("reconcile preserves declared legacy sentinels and actions, including after converting another clip", async () => {
  const f = await fixture();
  f.state.items.set("idle", { key: "idle", kind: "clip", isSentinel: true, saved: true, clip: null, v2Asset: null, dirty: false });
  f.state.items.set("greet_v1", { key: "greet_v1", kind: "clip", isSentinel: false, saved: true, clip: null, v2Asset: null, dirty: false });
  f.state.items.set("wave_v1", { key: "wave_v1", kind: "clip", isSentinel: false, saved: true, clip: null, v2Asset: null, dirty: false });
  f.state.items.set("removed_v1", { key: "removed_v1", kind: "clip", isSentinel: false, saved: true, clip: null, v2Asset: null, dirty: false });
  f.manifest(async () => ({
    sentinels: { idle: { file: "clips/idle.clip.json", loop: true } },
    actions: [{ key: "greet_v1", file: "clips/greet_v1.clip.json" }, { key: "wave_v1", file: "clips/wave_v1.clip.json" }],
    clips_v2: { actions: [{ key: "hips" }] },
  }));
  f.event().emit("open");
  await tick();
  await f.workspace.flush();
  assert.equal(f.state.items.get("idle")?.kind, "clip", "legacy sentinel remains available after SSE open reconcile");
  assert.equal(f.state.items.get("greet_v1")?.kind, "clip", "legacy action remains available after SSE open reconcile");
  assert.equal(f.state.items.get("wave_v1")?.kind, "clip");
  assert.equal(f.state.items.has("removed_v1"), false, "undeclared legacy clip is still pruned");
  // Simulate converting wave_v1 to v2 while idle (sentinel) and greet_v1 (action) stay legacy.
  f.manifest(async () => ({
    sentinels: { idle: { file: "clips/idle.clip.json", loop: true } },
    actions: [{ key: "greet_v1", file: "clips/greet_v1.clip.json" }],
    clips_v2: { actions: [{ key: "hips" }, { key: "wave_v1", description: "Converted wave", expose: false }] },
  }));
  f.event().emit("clip-v2-updated", { pack_id: "one", path: "pack.json", etag: "r-converted", source: "user" });
  await tick();
  await f.workspace.flush();
  assert.equal(f.state.items.get("wave_v1")?.kind, "clip-v2", "converted clip upgrades to v2");
  assert.equal(f.state.items.get("idle")?.kind, "clip", "legacy sentinel survives converting a different clip");
  assert.equal(f.state.items.get("idle")?.isSentinel, true);
  assert.equal(f.state.items.get("greet_v1")?.kind, "clip", "other legacy action survives converting a different clip");
});

test("Phase 2A drawer modes, initial tab routing, Mode D pin, and Phase 3A hooks work without error", async () => {
  const f = await fixture();
  f.workspace.setDrawerMode?.("sm");
  assert.equal(f.state.drawerMode, "sm");
  assert.equal(f.nodes.get("studioDrawer")!.hidden, false);
  assert.equal(f.nodes.get("drawerSmBody")!.hidden, false);
  assert.equal(f.nodes.get("drawerV2Body")!.hidden, true);
  // Mode D stays pinned when selection runs while drawerMode === "sm".
  f.workspace.selection();
  assert.equal(f.state.drawerMode, "sm");
  // selectGizmoTarget switches to Mode C calibration for props & ci_badge.
  f.workspace.selectGizmoTarget?.("ci_badge");
  assert.equal(f.state.drawerMode, "calibration");
  assert.equal(f.state.calibrationTarget, "ci_badge");
  assert.equal(f.nodes.get("drawerCalBody")!.hidden, false);
  // focusSmEvent switches to Mode D.
  f.workspace.focusSmEvent?.("approval");
  assert.equal(f.state.drawerMode, "sm");
  assert.equal(f.nodes.get("drawerSmBody")!.hidden, false);
  // focusClip returns to timeline & flashes deck item.
  await f.workspace.focusClip?.("hips");
  assert.equal(f.state.selectedKey, "hips");
});


test("embedded host actions acknowledge immediately and reject untrusted messages silently", async () => {
  const f = await fixture(), frame = f.nodes.get("studioChat")!;
  const send = (action: string, origin = "http://studio.test", source: unknown = frame.contentWindow) => f.messages.get("message")!({ origin, source, data: { wsHostAction: "invoke", requestId: "host-r", action } });
  let selections = 0, toasts = 0;
  f.S.selectClip = async () => { selections++; }; f.S.showToast = () => { toasts++; };
  for (const action of ["studio.clip.focus", "studio.bone.select", "studio.tab.open", "studio.sm.focus", "studio.export.open", "studio.unknown"]) {
    frame.messages.length = 0; send(action);
    assert.deepEqual(frame.messages, [{ wsHostAction: "ack", requestId: "host-r", handled: true }]);
  }
  frame.messages.length = 0; send("other.ping");
  assert.deepEqual(frame.messages, [{ wsHostAction: "ack", requestId: "host-r", handled: false }]);
  frame.messages.length = 0; toasts = 0;
  send("studio.unknown", "https://wrong.test"); send("studio.unknown", "http://studio.test", {});
  send("studio.clip.focus", "https://wrong.test");
  assert.deepEqual(frame.messages, []); assert.equal(toasts, 0); assert.equal(selections, 0);
  await new Promise<void>(resolve => setTimeout(resolve, 0)); await tick();
});


test("host clip navigation seeks and export opens only the checklist request", async () => {
  const f = await fixture(), frame = f.nodes.get("studioChat")!;
  const requests: string[] = [];
  Object.assign(globalThis, { fetch: async (url: string) => { requests.push(url); return { ok: true, json: async () => ({}) }; } });
  const invoke = (action: string, params: unknown = {}) => f.messages.get("message")!({ origin: "http://studio.test", source: frame.contentWindow,
    data: { wsHostAction: "invoke", requestId: "nav", action, params } });
  invoke("studio.clip.focus", { clip: "hips", frame: "30" });
  assert.deepEqual(frame.messages.at(-1), { wsHostAction: "ack", requestId: "nav", handled: true });
  await new Promise<void>(resolve => setTimeout(resolve, 0)); await tick(); assert.equal(f.state.playTime, 1); assert.equal(f.state.drawerMode, "timeline-v2");
  invoke("studio.clip.focus", { clip: "hips", cue: "keep" }); await new Promise<void>(resolve => setTimeout(resolve, 0)); await tick(); assert.equal(f.state.playTime, 0);
  invoke("studio.tab.open", { tab: "simulator", event: "approval" }); await new Promise<void>(resolve => setTimeout(resolve, 0)); assert.equal(f.state.drawerMode, "sm");
  invoke("studio.export.open"); await new Promise<void>(resolve => setTimeout(resolve, 0)); await tick();
  assert.equal(f.nodes.get("exportModal")!.hidden, false);
  assert.deepEqual(requests, ["/api/companion/packs/one/export-check"]);
});

test("Q1: pack refresh preserves standard preview read-only classification", async () => {
  const f = await fixture();
  const preview = { ...f.get(), key: "std:pose/test", stdRef: "std:pose/test", readOnly: true };
  f.state.items.set(preview.key, preview);
  await f.workspace.pack();
  assert.equal(preview.readOnly, true);
  assert.equal(f.get().readOnly, false);

  // Defense-in-depth: flushQueue's dirty predicate must also exclude stdRef items
  // so save.ts never loops against dirtyItems().
  let saveCalls = 0;
  f.S.saveDirtyBatch = async () => { saveCalls++; };
  preview.readOnly = false;
  preview.dirty = true;
  await f.workspace.flush();
  assert.equal(saveCalls, 0);
});

test("Q4: reconciliation and SSE clear sentinel classification and preserve omitted fields", async () => {
  const f = await fixture();
  f.get().isSentinel = true;
  // Same clip bytes and entry metadata: classification alone must trigger refresh.
  f.get().rawEntry = { key: "hips" };
  f.manifest(async () => ({ clips_v2: { actions: [{ key: "hips" }] } }));
  f.event().emit("open");
  await f.workspace.flush();
  assert.equal(f.get().isSentinel, false);

  for (const [payload, expected] of [
    [{ isSentinel: true }, true],
    [{}, true],
    [{ isSentinel: false }, false],
    [{}, false],
  ] as const) {
    f.event().emit("clip-v2-updated", { pack_id: "one", key: "hips", clip: f.get().clip, ...payload });
    await f.workspace.flush();
    assert.equal(f.get().isSentinel, expected);
  }
});

test("Pane 4 binds reply_id, hydrates authority, preserves legacy state, and validates compact origin/source/rid", async () => {
  const f = await fixture(), frame = f.nodes.get("studioChat")!, badge = f.nodes.get("studioAgentStatus")!;
  const send = (data: object, origin = "http://studio.test", source: unknown = frame.contentWindow) =>
    f.messages.get("message")!({ origin, source, data });
  assert.ok(f.requests.includes("/agents/session"));
  assert.equal((badge.dataset as { state: string }).state, "idle");
  assert.equal(f.nodes.get("studioAgentStop")!.hidden, false);
  const running = { wsCompanionCompact: "agent-state", rid: "session", status: "running", running: true, process: true, canControl: false };
  send(running, "https://wrong.test"); send(running, "http://studio.test", {}); send({ ...running, rid: "other" });
  assert.equal((badge.dataset as { state: string }).state, "idle");
  send(running);
  assert.equal((badge.dataset as { state: string }).state, "running");
  assert.equal(f.nodes.get("studioAgentInterrupt")!.hidden, false);
  assert.equal(f.nodes.get("studioAgentStop")!.hidden, true);
  assert.equal(f.nodes.get("studioAgentClose")!.hidden, true);
  send({ ...running, status: "idle", running: false, process: false });
  send({ wsCompanionCompact: "studio-state", busy: true });
  assert.equal((badge.dataset as { state: string }).state, "stopped", "legacy editing never overwrites stopped");
  send({ ...running, status: "handed_off" });
  assert.equal((badge.dataset as { state: string }).state, "handed-off");
  for (const id of ["studioAgentInterrupt", "studioAgentStop", "studioAgentClose"]) assert.equal(f.nodes.get(id)!.hidden, true);
  // An older frame/server that has not supplied agent state still drives the badge.
  const base = globalThis.fetch;
  Object.assign(globalThis, { fetch: (url: string, options?: RequestInit) => url.startsWith("/agents/")
    ? Promise.resolve({ ok: true, json: async () => ({}) }) : base(url, options) });
  await f.workspace.pack();
  send({ wsCompanionCompact: "studio-state", busy: true }); assert.equal((badge.dataset as { state: string }).state, "running");
  send({ wsCompanionCompact: "studio-state", busy: false }); assert.equal((badge.dataset as { state: string }).state, "idle");
});

test("Pane 4 Interrupt, Stop, armed Close, and explicit restart keep the expected chat lifetime", async () => {
  const f = await fixture(), frame = f.nodes.get("studioChat")!, badge = f.nodes.get("studioAgentStatus")!;
  const click = (id: string) => f.nodes.get(id)!.listeners.get("click")!({});
  const send = (data: object) => f.messages.get("message")!({ origin: "http://studio.test", source: frame.contentWindow, data });
  send({ wsCompanionCompact: "agent-state", rid: "session", status: "running", running: true, process: true, canControl: true });
  click("studioAgentInterrupt");
  assert.deepEqual(frame.messages.at(-1), { wsCompanionCompact: "interrupt" });
  assert.equal(f.nodes.get("studioAgentInterrupt")!.disabled, true);
  send({ wsCompanionCompact: "interrupt-result", rid: "session", ok: true });
  assert.equal(f.nodes.get("studioAgentInterrupt")!.disabled, false);
  click("studioAgentStop"); await tick();
  assert.equal(f.requests.at(-1), "/agents/session/stop");
  assert.equal((badge.dataset as { state: string }).state, "stopped");
  assert.equal(frame.src, "/s/session?studio=1"); assert.equal(frame.hidden, false);
  click("studioAgentClose");
  assert.equal(f.nodes.get("studioAgentCloseArmed")!.hidden, false);
  f.messages.get("blur")!({}); assert.equal(f.nodes.get("studioAgentCloseArmed")!.hidden, true);
  click("studioAgentClose"); f.nodes.get("studioAgentClose")!.listeners.get("blur")!({});
  assert.equal(f.nodes.get("studioAgentCloseArmed")!.hidden, true);
  click("studioAgentClose"); await f.timers(); assert.equal(f.nodes.get("studioAgentCloseArmed")!.hidden, true);
  const sessionsBefore = f.requests.filter(url => url === "/api/companion/studio/session").length;
  click("studioAgentClose"); click("studioAgentClose"); await tick();
  assert.equal(frame.src, ""); assert.equal(frame.hidden, true);
  assert.equal(f.nodes.get("studioAgentClosed")!.hidden, false);
  assert.equal((badge.dataset as { state: string }).state, "closed");
  assert.equal(f.requests.filter(url => url === "/api/companion/studio/session").length, sessionsBefore, "close never auto-spawns");
  for (const id of ["studioAgentInterrupt", "studioAgentStop", "studioAgentClose"]) assert.equal(f.nodes.get(id)!.hidden, true);
  click("studioAgentRestart"); await tick();
  assert.equal(f.requests.filter(url => url === "/api/companion/studio/session").length, sessionsBefore + 1);
  assert.equal(f.requests.at(-1), "/agents/session");
  assert.equal(frame.hidden, false); assert.equal(frame.src, "/s/session?studio=1");
  assert.equal(f.nodes.get("studioAgentClosed")!.hidden, true);
});

test("pagehide clears context and closes SSE; persisted and missing-stream pageshow reopen and hydrate without spawning", async () => {
  const f = await fixture();
  for (const persisted of [true, false]) {
    const stream = f.event(), before = Events.all.length, gets = f.requests.filter(url => url === "/agents/session").length;
    f.messages.get("pagehide")!({}); await tick();
    assert.equal(stream.closed, true);
    assert.equal(f.contexts.at(-1)?.selection_state, "none");
    f.messages.get("pageshow")!({ persisted }); await tick();
    assert.equal(Events.all.length, before + 1);
    assert.equal(f.requests.filter(url => url === "/agents/session").length, gets + 1);
  }
  const count = Events.all.length;
  f.messages.get("pageshow")!({ persisted: false });
  assert.equal(Events.all.length, count, "an active stream needs no second subscription");
  const active = f.event(); f.messages.get("pageshow")!({ persisted: true }); await tick();
  assert.equal(active.closed, true); assert.equal(Events.all.length, count + 1, "persisted restore replaces a retained stream");
  assert.equal(f.requests.filter(url => url === "/api/companion/studio/session").length, 1);
  f.messages.get("pagehide")!({}); f.S.isPackAuthorable = () => ({ ok: false });
  f.messages.get("pageshow")!({ persisted: true });
  assert.equal(Events.all.length, count + 1, "read-only packs never reopen streams");
});

test("lifecycle failures preserve the chat and resync; late close responses cannot close a switched pack", async () => {
  const f = await fixture(), base = globalThis.fetch, frame = f.nodes.get("studioChat")!;
  Object.assign(globalThis, { fetch: (url: string, options?: RequestInit) => url.endsWith("/stop")
    ? Promise.resolve(new Response(JSON.stringify({ error: "busy" }), { status: 409 })) : base(url, options) });
  f.nodes.get("studioAgentStop")!.listeners.get("click")!({}); await tick();
  assert.match(f.banners.at(-1)!, /busy/); assert.equal(frame.src, "/s/session?studio=1"); assert.equal(frame.hidden, false);
  assert.equal(f.requests.at(-1), "/agents/session");
  const response = deferred<Response>();
  Object.assign(globalThis, { fetch: (url: string, options?: RequestInit) => url.endsWith("/close") ? response.promise : base(url, options) });
  const close = f.nodes.get("studioAgentClose")!;
  close.listeners.get("click")!({}); close.listeners.get("click")!({});
  f.state.packInfo = { id: "two", renderer: "vrm" }; await f.workspace.pack();
  response.resolve(new Response(JSON.stringify({ id: "session", status: "closed" }))); await tick();
  assert.equal(frame.hidden, false); assert.equal(f.nodes.get("studioAgentClosed")!.hidden, true);
  assert.equal((f.nodes.get("studioAgentStatus")!.dataset as { state: string }).state, "idle");
});

test("agentless boot skips hydration on pack and persisted pageshow", async () => {
  const f = await fixture();
  f.state.boot.agents = false;
  f.requests.length = 0;
  await f.workspace.pack();
  f.messages.get("pageshow")!({ persisted: true }); await tick();
  assert.equal(f.requests.filter(url => url.startsWith("/agents/")).length, 0);
});
