import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import * as engine from "../../companion-clip-v2.ts";
import type { holdConfirm } from "../hold-confirm.ts";
import { mountStudioWorkspace } from "./workspace.ts";
import type { StudioAsset } from "./asset.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";

export class Element {
  children: Element[] = []; parentNode: Element | null = null;
  hidden = false; textContent = ""; value = ""; className = ""; disabled = false; src = "";
  id = ""; type = ""; checked = false; min = ""; max = ""; step = ""; htmlFor = ""; title = "";
  tagName: string; attributes = new Map<string, string>();
  dataset: Record<string, string> = {};
  style = { setProperty() {} };
  classList = {
    contains: (name: string) => this.className.split(/\s+/).includes(name),
    add: (...names: string[]) => { this.className = [...new Set([...this.className.split(/\s+/).filter(Boolean), ...names])].join(" "); },
    remove: (...names: string[]) => { this.className = this.className.split(/\s+/).filter(name => !names.includes(name)).join(" "); },
    toggle: (name: string, force?: boolean) => {
      const on = force ?? !this.classList.contains(name);
      if (on) this.classList.add(name); else this.classList.remove(name);
      return on;
    },
  };
  listeners = new Map<string, (event: unknown) => void>();
  private handlers = new Map<string, Set<(event: unknown) => void>>();
  contentWindow = { postMessage: (data: unknown) => { this.messages.push(data); } }; messages: unknown[] = [];
  constructor(tag = "div") { this.tagName = tag.toUpperCase(); }
  get ownerDocument() { return document; }
  clientWidth = 600;
  getBoundingClientRect() { return { left: 0, top: 0, width: this.clientWidth, height: 17 }; }
  get valueAsNumber() { return this.value.trim() ? Number(this.value) : NaN; }
  get firstChild(): Element | null { return this.children[0] ?? null; }
  get nextSibling(): Element | null { return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1] ?? null; }
  get parentElement() { return this.parentNode; }
  matches(selector: string): boolean {
    return selector.split(",").some(part => {
      const value = part.trim(), simple = value.replace(/\[[^\]]*\]/g, "");
      const tag = /^[a-z][a-z0-9-]*/i.exec(simple)?.[0];
      if (tag && tag.toUpperCase() !== this.tagName) return false;
      const id = /#([\w-]+)/.exec(simple)?.[1];
      if (id && this.id !== id) return false;
      for (const match of simple.matchAll(/\.([\w-]+)/g)) if (!this.classList.contains(match[1]!)) return false;
      for (const match of value.matchAll(/\[([\w-]+)(?:=["']?([^\]"']+)["']?)?\]/g)) {
        const actual = this.getAttribute(match[1]!);
        if (actual === null || (match[2] !== undefined && actual !== match[2])) return false;
      }
      return true;
    });
  }
  querySelectorAll(selector = "*"): Element[] {
    const parts = selector.trim().split(/\s+/);
    const matches = (node: Element, index: number): boolean => {
      if (!node.matches(parts[index]!)) return false;
      if (!index) return true;
      for (let parent = node.parentNode; parent && parent !== this; parent = parent.parentNode) {
        if (matches(parent, index - 1)) return true;
      }
      return false;
    };
    return this.children.flatMap(child => [child, ...child.querySelectorAll("*")]).filter(child => matches(child, parts.length - 1));
  }
  querySelector(selector: string): Element | null { return this.querySelectorAll(selector)[0] ?? null; }
  closest(selector: string): Element | null {
    for (let current: Element | null = this; current; current = current.parentNode) if (current.matches(selector)) return current;
    return null;
  }
  append(...nodes: Element[]) { for (const node of nodes) this.insertBefore(node, null); }
  prepend(...nodes: Element[]) { const next = this.firstChild; for (const node of nodes) this.insertBefore(node, next); }
  insertBefore(node: Element, next: Element | null) {
    if (node === next) return node;
    node.remove();
    this.children.splice(next ? this.children.indexOf(next) : this.children.length, 0, node); node.parentNode = this;
    return node;
  }
  before(...nodes: Element[]) { for (const node of nodes) this.parentNode?.insertBefore(node, this); }
  after(...nodes: Element[]) { const next = this.nextSibling; for (const node of nodes) this.parentNode?.insertBefore(node, next); }
  remove() {
    if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(child => child !== this);
    this.parentNode = null;
  }
  replaceChildren(...nodes: Element[]) { for (const child of [...this.children]) child.remove(); this.append(...nodes); }
  setAttribute(name: string, value: string) {
    this.attributes.set(name, value);
    if (name === "id") this.id = value;
    if (name === "class") this.className = value;
    if (name.startsWith("data-")) this.dataset[name.slice(5).replace(/-([a-z])/g, (_, letter: string) => letter.toUpperCase())] = value;
  }
  getAttribute(name: string): string | null {
    if (name === "id") return this.id || null;
    if (name === "class") return this.className || null;
    if (name.startsWith("data-")) return this.dataset[name.slice(5).replace(/-([a-z])/g, (_, letter: string) => letter.toUpperCase())] ?? null;
    return this.attributes.get(name) ?? null;
  }
  removeAttribute(name: string) { this.attributes.delete(name); if (name === "src") this.src = ""; }
  // Like a browser, a detached capture target receives no lostpointercapture of its own.
  setPointerCapture() {} releasePointerCapture() {}
  inside(root: Element) { for (let node: Element | null = this; node; node = node.parentNode) if (node === root) return true; return false; }
  addEventListener(name: string, fn: (event: unknown) => void) {
    if (!this.handlers.has(name)) this.handlers.set(name, new Set());
    this.handlers.get(name)!.add(fn);
    this.listeners.set(name, event => this.handlers.get(name)?.forEach(handler => handler(event)));
  }
  removeEventListener(name: string, fn: (event: unknown) => void) {
    this.handlers.get(name)?.delete(fn);
    if (!this.handlers.get(name)?.size) this.listeners.delete(name);
  }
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
export async function fixture(WsHoldConfirm?: ReturnType<typeof holdConfirm>) {
  const nodes = new Map<string, Element>(), messages = new Map<string, (event: unknown) => void>();
  const allNodes = () => [...new Set([...nodes.values()].flatMap(root => [root, ...root.querySelectorAll("*")]))];
  const node = (id: string) => {
    const existing = allNodes().find(element => element.id === id);
    if (existing) { nodes.set(id, existing); return existing; }
    if (!nodes.has(id)) { const element = new Element(); element.id = id;
      if (id === "btnLaneScope" || id === "btnCompact") element.setAttribute("aria-pressed", "false");
      nodes.set(id, element); }
    return nodes.get(id)!;
  };
  const timers = new Map<number, () => void>(); let timer = 0;
  const stored = new Map<string, string>();
  const doc = { body: new Element("body"), activeElement: null as Element | null, getElementById: node, createElement: (tag: string) => new Element(tag),
    createElementNS: (_ns: string, tag: string) => new Element(tag),
    querySelectorAll: (selector: string) => allNodes().filter(element => element.matches(selector)),
    querySelector: (selector: string) => allNodes().find(element => element.matches(selector)) ?? null,
    addEventListener() {}, removeEventListener() {} };
  Object.assign(globalThis, { requestAnimationFrame: (fn: FrameRequestCallback) => { fn(0); return 0; }, document: doc, location: { origin: "http://studio.test" }, EventSource: Events,
    sessionStorage: { getItem: (key: string) => stored.get(key) ?? null, setItem: (key: string, value: string) => stored.set(key, value) },
    CSS: { escape: (value: string) => value.replace(/[^a-zA-Z0-9_-]/g, char => "\\" + char.codePointAt(0)!.toString(16) + " ") },
    clearTimeout: (id: number) => timers.delete(id),
    window: { WsHoldConfirm, addEventListener: (name: string, fn: (event: unknown) => void) => messages.set(name, fn), setTimeout: (fn: () => void) => { timers.set(++timer, fn); return timer; } } });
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
