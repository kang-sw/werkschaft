import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import { mountStudioWorkspace } from "./workspace.ts";
import type { StudioAsset } from "./asset.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";

export class Element {
  children: Element[] = []; hidden = false; textContent = ""; value = ""; className = ""; disabled = false; src = "";
  dataset = {}; style = { setProperty() {} }; classList = { toggle() {}, add() {}, remove() {}, contains() { return false; } };
  listeners = new Map<string, (event: unknown) => void>();
  contentWindow = { postMessage: (data: unknown) => { this.messages.push(data); } }; messages: unknown[] = [];
  querySelectorAll() { return []; }
  append(...nodes: Element[]) { this.children.push(...nodes); }
  replaceChildren(...nodes: Element[]) { this.children = nodes; }
  setAttribute() {} removeAttribute(name: string) { if (name === "src") this.src = ""; } addEventListener(name: string, fn: (event: unknown) => void) { this.listeners.set(name, fn); }
}
export class Events {
  static all: Events[] = [];
  closed = false;
  listeners = new Map<string, (event: { data: string }) => void>();
  constructor() { Events.all.push(this); }
  addEventListener(name: string, fn: (event: { data: string }) => void) { this.listeners.set(name, fn); }
  emit(name: string, data = {}) { this.listeners.get(name)?.({ data: JSON.stringify(data) }); }
  close() { this.closed = true; }
}
export const tick = () => new Promise<void>(resolve => setImmediate(resolve));
export function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done; }); return { promise, resolve }; }
export async function asset(key = "hips", amount = 0): Promise<StudioAsset> {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 2, loop: [0, 2],
    steps: [["at", 0], ["mark", "keep"], ["hips", ["pos_of", "hips"], { offset: [amount, 0, 0] }]] });
  const closure = await engine.loadClipClosure(key, async () => raw);
  return { engine, document: engine.validateClipV2(raw).document, program: engine.compileClosure(closure), duration: 2, loop: [0, 2000] };
}
type History = StudioBridge["history"] & { undo(): unknown; redo(): unknown; getDebugState(): { undoCount: number }; cloneItemSlice(item: StudioItem): StudioItem };
export async function fixture() {
  const nodes = new Map<string, Element>(), messages = new Map<string, (event: unknown) => void>();
  const node = (id: string) => { if (!nodes.has(id)) nodes.set(id, new Element()); return nodes.get(id)!; };
  const timers = new Map<number, () => void>(); let timer = 0;
  const doc = { getElementById: node, createElement: () => new Element(), querySelectorAll: () => [], addEventListener() {} };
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

