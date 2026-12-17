import { installCommandModal } from "../command-modal.ts";
import type {
  CommandModalEscapeDeps,
  MiniFrameBridgeOptions,
  MiniFrameDigestSentMessage,
  MiniFrameStateMessage,
  MiniFrameTurnSettledMessage,
} from "./mini-frame-bridge.ts";

export class FakeElement {
  tagName: string;
  namespaceURI: string | null = null;
  id = "";
  className = "";
  textContent = "";
  value = "";
  type = "";
  title = "";
  hidden = false;
  disabled = false;
  tabIndex = 0;
  rows = 0;
  placeholder = "";
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  children: FakeElement[] = [];
  parentNode: FakeElement | null = null;
  ownerDocument: FakeDocument;
  listeners = new Map<string, Array<(ev: unknown) => void>>();
  focusedCount = 0;
  classList: {
    add: (...names: string[]) => void;
    remove: (...names: string[]) => void;
    toggle: (name: string, force?: boolean) => boolean;
    contains: (name: string) => boolean;
  };

  constructor(doc: FakeDocument, tag: string, ns: string | null = null) {
    this.ownerDocument = doc;
    this.tagName = tag.toUpperCase();
    this.namespaceURI = ns;
    this.classList = {
      add: (...names) => {
        const cur = new Set(this.className.split(/\s+/).filter(Boolean));
        for (const n of names) cur.add(n);
        this.className = [...cur].join(" ");
      },
      remove: (...names) => {
        const cur = new Set(this.className.split(/\s+/).filter(Boolean));
        for (const n of names) cur.delete(n);
        this.className = [...cur].join(" ");
      },
      toggle: (name, force) => {
        const cur = new Set(this.className.split(/\s+/).filter(Boolean));
        const next = force === undefined ? !cur.has(name) : force;
        if (next) cur.add(name);
        else cur.delete(name);
        this.className = [...cur].join(" ");
        return next;
      },
      contains: (name) => this.className.split(/\s+/).filter(Boolean).includes(name),
    };
  }

  get parentElement(): FakeElement | null {
    return this.parentNode;
  }

  get isConnected(): boolean {
    let cur: FakeElement | null = this;
    while (cur) {
      if (cur === this.ownerDocument.body || cur === this.ownerDocument.documentElement) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  setAttribute(name: string, value: string): void {
    const val = String(value);
    this.attrs.set(name, val);
    if (name === "class") this.className = val;
    if (name === "id") this.id = val;
  }

  getAttribute(name: string): string | null {
    if (name === "class") return this.className || null;
    if (name === "id") return this.id || null;
    return this.attrs.get(name) ?? null;
  }

  hasAttribute(name: string): boolean {
    return this.attrs.has(name) || (name === "id" && Boolean(this.id));
  }

  removeAttribute(name: string): void {
    this.attrs.delete(name);
  }

  append(...nodes: FakeElement[]): void {
    for (const node of nodes) {
      if (node.parentNode) {
        const idx = node.parentNode.children.indexOf(node);
        if (idx >= 0) node.parentNode.children.splice(idx, 1);
      }
      node.parentNode = this;
      this.children.push(node);
    }
  }

  replaceChildren(...nodes: FakeElement[]): void {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.append(...nodes);
  }

  addEventListener(type: string, fn: (ev: unknown) => void): void {
    const list = this.listeners.get(type) ?? [];
    list.push(fn);
    this.listeners.set(type, list);
  }

  dispatchEvent(ev: { type: string; target?: unknown; key?: string; detail?: number; preventDefault?: () => void; stopPropagation?: () => void }): boolean {
    const eventObj = {
      preventDefault: () => {},
      stopPropagation: () => {},
      target: ev.target ?? this,
      ...ev,
    };
    for (const fn of this.listeners.get(ev.type) ?? []) {
      fn(eventObj);
    }
    return true;
  }

  click(): void {
    if (this.disabled) return;
    this.dispatchEvent({ type: "click", target: this, detail: 0 });
  }

  focus(): void {
    this.focusedCount++;
    this.ownerDocument.activeElement = this;
  }

  closest(selector: string): FakeElement | null {
    const cls = selector.startsWith(".") ? selector.slice(1) : "";
    let cur: FakeElement | null = this;
    while (cur) {
      if (selector === "[hidden]" && cur.hidden) return cur;
      if (cls && cur.classList.contains(cls)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }

  getClientRects(): { length: number } {
    return { length: this.hidden ? 0 : 1 };
  }

  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    const visit = (node: FakeElement): void => {
      for (const child of node.children) {
        if (matchesSelector(child, selector)) out.push(child);
        visit(child);
      }
    };
    visit(this);
    return out;
  }

  querySelector(selector: string): FakeElement | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }
}

function matchesSelector(el: FakeElement, selector: string): boolean {
  if (selector === "*") return true;
  if (selector === "[data-cq-prefix]") return typeof el.dataset.cqPrefix === "string";
  if (selector === ".cq-digest-input") return el.classList.contains("cq-digest-input");
  if (selector === ".is-sel") return el.classList.contains("is-sel");
  return false;
}

export class FakeDocument {
  documentElement: FakeElement;
  body: FakeElement;
  activeElement: FakeElement | null = null;
  listeners = new Map<string, Array<(ev: unknown) => void>>();

  constructor(leadRid: string) {
    this.documentElement = new FakeElement(this, "html");
    this.documentElement.setAttribute("data-rid", leadRid);
    this.body = new FakeElement(this, "body");
    this.documentElement.append(this.body);
  }

  addEventListener(type: string, fn: (ev: unknown) => void): void {
    const list = this.listeners.get(type) ?? [];
    list.push(fn);
    this.listeners.set(type, list);
  }

  dispatchEvent(ev: Parameters<FakeElement["dispatchEvent"]>[0]): boolean {
    for (const fn of this.listeners.get(ev.type) ?? []) fn({ target: this, ...ev });
    return true;
  }

  createElement(tag: string): FakeElement {
    return new FakeElement(this, tag);
  }

  createElementNS(ns: string, tag: string): FakeElement {
    return new FakeElement(this, tag, ns);
  }

  getElementById(id: string): FakeElement | null {
    return this.documentElement.querySelectorAll("*").find((n) => n.id === id) ?? null;
  }

  querySelector(selector: string): FakeElement | null {
    if (selector === "#frames > iframe.sframe.on") return null;
    if (selector.includes(".snm")) return null;
    return this.documentElement.querySelector(selector);
  }
}

export function jsonResp(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

export function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

export async function flushMicrotasks(turns = 6): Promise<void> {
  for (let i = 0; i < turns; i++) {
    await Promise.resolve();
  }
  await new Promise((r) => setTimeout(r, 0));
}

export interface CapturedBridge {
  readonly initialRid: string;
  getCurrentRid(): string;
  isDestroyed(): boolean;
  readonly options: MiniFrameBridgeOptions;
}

export function makeMiniStateMsg(rid: string, overrides: Partial<MiniFrameStateMessage> = {}): MiniFrameStateMessage {
  return {
    wsMiniFrame: "state",
    rid,
    active: true,
    running: false,
    connected: true,
    reconnecting: false,
    ...overrides,
  };
}

export function makeTurnSettledMsg(rid: string, overrides: Partial<MiniFrameTurnSettledMessage> = {}): MiniFrameTurnSettledMessage {
  return {
    wsMiniFrame: "turn-settled",
    rid,
    turnKey: "turn-1",
    entryKey: "entry-1",
    failed: false,
    ...overrides,
  };
}

export function makeDigestSentMsg(rid: string, overrides: Partial<MiniFrameDigestSentMessage> = {}): MiniFrameDigestSentMessage {
  return {
    wsMiniFrame: "digest-sent",
    rid,
    entryKey: "mail-1",
    to: "id:lead-a",
    preview: "digest summary",
    at: "2026-12-08T00:00:00Z",
    ok: true,
    ...overrides,
  };
}

export function setupModalHarness(opts: {
  leadRid?: string;
  fetchImpl: (url: string, init?: RequestInit) => Promise<Response>;
}) {
  const leadRid = opts.leadRid ?? "lead-a";
  const doc = new FakeDocument(leadRid);
  const storageMap = new Map<string, string>();
  const bridgeEvents = {
    destroyed: 0,
    created: [] as string[],
    currentRid: "",
    captured: [] as CapturedBridge[],
    latest: (): CapturedBridge | undefined => bridgeEvents.captured[bridgeEvents.captured.length - 1],
  };
  const composerState = { running: false, stopTarget: null as string | null | undefined, sendDisabled: false, selection: {} as Record<string, unknown> };
  let taEl: FakeElement | null = null;
  let onSubmitCb: (() => void) | undefined;
  let onChangeCb: (() => void) | undefined;
  let onStopCb: (() => Promise<void>) | undefined;
  let onKeyCb: ((ev: KeyboardEvent) => boolean | void) | undefined;

  const win: Record<string, unknown> = {
    addEventListener: (type: string, fn: (ev: unknown) => void) => doc.documentElement.addEventListener(type, fn),
    document: doc,
    localStorage: {
      getItem: (k: string) => storageMap.get(k) ?? null,
      setItem: (k: string, v: string) => void storageMap.set(k, v),
      removeItem: (k: string) => void storageMap.delete(k),
    },
    wsT: (key: string) => ({
      "js.cq.reset": "Reset chat",
      "js.cq.reset.done": "Chat reset",
      "js.cq.close": "Close",
      "js.cq.error": "Search failed",
    }[key] ?? key),
    fetch: opts.fetchImpl,
    setTimeout,
    clearTimeout,
    WsCompactComposer: {
      create(d: FakeDocument, cOpts?: { onPick?: (kind: string) => void; onStop?: () => Promise<void> }) {
        onStopCb = cOpts?.onStop;
        const root = d.createElement("div");
        root.className = "ccomp";
        const ta = d.createElement("textarea");
        const sendBtn = d.createElement("button");
        const harnessBtn = d.createElement("button");
        harnessBtn.addEventListener("click", () => cOpts?.onPick?.("harness"));
        root.append(ta, sendBtn, harnessBtn);
        taEl = ta;
        return {
          el: root,
          ta,
          sendBtn,
          harnessBtn,
          setRunning(running: boolean, stopTarget?: string | null) {
            composerState.running = running;
            composerState.stopTarget = stopTarget;
          },
          setSelection(sel: Record<string, unknown>) { composerState.selection = sel; },
          setSendDisabled(disabled: boolean) { composerState.sendDisabled = disabled; },
          setPickerOpen() {},
          grow() {},
          destroy() {},
        };
      },
    },
    WsInput: {
      attach(ta: FakeElement, attachOpts: { onChange?: () => void; onSubmit?: () => void; onBeforeKeyDown?: (ev: KeyboardEvent) => boolean | void }) {
        onKeyCb = attachOpts.onBeforeKeyDown;
        onChangeCb = attachOpts.onChange;
        onSubmitCb = attachOpts.onSubmit;
        return {
          getValue: () => ta.value,
          setValue: (v: string) => { ta.value = v; },
          focus: () => ta.focus(),
          destroy: () => {},
        };
      },
    },
    WsMiniFrameBridge: {
      createMiniFrameBridge(cfg: MiniFrameBridgeOptions) {
        let currentRid = cfg.miniRid;
        let destroyed = false;
        const entry: CapturedBridge = {
          initialRid: cfg.miniRid,
          getCurrentRid: () => currentRid,
          isDestroyed: () => destroyed,
          options: cfg,
        };
        bridgeEvents.created.push(cfg.miniRid);
        bridgeEvents.currentRid = cfg.miniRid;
        bridgeEvents.captured.push(entry);
        return {
          getMiniRid: () => currentRid,
          setMiniRid: (next: string) => {
            currentRid = next;
            bridgeEvents.currentRid = next;
            return true;
          },
          syncTheme: () => true,
          destroy: () => {
            if (destroyed) return;
            destroyed = true;
            bridgeEvents.destroyed++;
            if (bridgeEvents.currentRid === currentRid) bridgeEvents.currentRid = "";
          },
        };
      },
      handleCommandModalEscape: (deps?: CommandModalEscapeDeps) => {
        if (deps?.closePicker?.()) return "picker";
        if (deps?.closeModal) {
          deps.closeModal();
          return "modal";
        }
        return "none";
      },
    },
  };

  installCommandModal(win as unknown as Parameters<typeof installCommandModal>[0]);
  const api = win.WsCommandModal as {
    open(): void;
    close(): void;
    isOpen(): boolean;
    activeLeadRid(): string;
  };

  return {
    doc,
    win,
    api,
    storageMap,
    bridgeEvents,
    composerState,
    setLead: (nextRid: string) => {
      doc.documentElement.setAttribute("data-rid", nextRid);
    },
    getInput: () => taEl!,
    typeText: (text: string) => {
      taEl!.value = text;
      onChangeCb?.();
    },
    pressKey: (key: string) => onKeyCb?.({ key, preventDefault() {}, stopPropagation() {} } as KeyboardEvent),
    submitInput: () => {
      onSubmitCb?.();
    },
    // Bridge tests inject an already confirmed action, including stale replies.
    triggerStop: () => onStopCb?.(),
    getPickerHost: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-hpick"))!,
    getResetBtn: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-reset"))!,
    getCloseBtn: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-close"))!,
    getDigestBtn: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-digest-trigger"))!,
    getBackdrop: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-back"))!,
    getWelcome: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-welcome"))!,
    getFrameHost: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-frame-host"))!,
    getStatusLive: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-sr"))!,
    getUnavailableHost: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-banner-slot"))!,
    getBannerMsg: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-banner-msg")),
    getDigestHost: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-digest-slot"))!,
    getDigestConfirmHost: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-confirm-slot"))!,
    getDigestInput: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-digest-input")),
    getDigestSendBtn: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-digest-acts"))?.children[1],
    getDigestCancelBtn: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-digest-acts"))?.children[0],
    getDigestErr: () => doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-digest-err")),
  };
}

export function setupDeferredResetEnv(opts: {
  leadRid?: string;
  miniReplyId?: string;
  active?: boolean;
  running?: boolean;
  harnesses?: string[];
  historyPreview?: string;
  onGetState?: (url: string, callIndex: number) => Response | Promise<Response>;
}) {
  type Gate = ReturnType<typeof deferred<Response>>;
  const makeQueue = () => {
    const queue: Gate[] = [];
    let calls = 0;
    return {
      next() {
        calls++;
        const g = deferred<Response>();
        queue.push(g);
        return g;
      },
      gate: (i = 0) => queue[i]!,
      calls: () => calls,
    };
  };
  const ensure = makeQueue();
  const send = makeQueue();
  const stop = makeQueue();
  const harness = makeQueue();
  const reset = makeQueue();
  const digest = makeQueue();
  const pending = {
    ensure: [] as Gate[],
    send: [] as Gate[],
    stop: [] as Gate[],
    harness: [] as Gate[],
    reset: [] as Gate[],
    digest: [] as Gate[],
  };
  const getStateUrls: string[] = [];
  let getStateCalls = 0;
  const leadRid = opts.leadRid ?? "lead-a";

  const env = setupModalHarness({
    leadRid,
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat") && method === "GET") {
        const idx = getStateCalls++;
        getStateUrls.push(url);
        if (opts.onGetState) return opts.onGetState(url, idx);
        return jsonResp({
          lead_reply_id: leadRid,
          mini_reply_id: opts.miniReplyId ?? "",
          iframe_url: opts.miniReplyId ? `/s/${opts.miniReplyId}` : "",
          active: opts.active ?? false,
          running: opts.running ?? false,
          ...(opts.harnesses ? { available_harnesses: opts.harnesses, resolved: { harness: opts.harnesses[0] } } : {}),
        });
      }
      if (url.endsWith("/mini-chat/history")) {
        return jsonResp({
          mini_reply_id: opts.miniReplyId ?? "mini-1",
          messages: opts.historyPreview ? [{ entry_id: "e1", kind: "reply", preview: opts.historyPreview }] : [],
          has_more: false,
        });
      }
      const route = url.endsWith("/mini-chat/ensure") ? ["ensure", ensure] as const
        : url.endsWith("/mini-chat/send") ? ["send", send] as const
        : url.endsWith("/mini-chat/stop") ? ["stop", stop] as const
        : url.endsWith("/mini-chat/harness") ? ["harness", harness] as const
        : url.endsWith("/mini-chat/reset") ? ["reset", reset] as const
        : url.endsWith("/mini-chat/digest") ? ["digest", digest] as const
        : null;
      if (!route) return jsonResp({}, 404);
      const g = route[1].next();
      pending[route[0]].push(g);
      return g.promise;
    },
  });

  return {
    env,
    getStateUrls,
    calls: {
      getState: () => getStateCalls,
      ensure: () => ensure.calls(),
      send: () => send.calls(),
      stop: () => stop.calls(),
      harness: () => harness.calls(),
      reset: () => reset.calls(),
      digest: () => digest.calls(),
    },
    gate: {
      ensure: (i = 0) => pending.ensure[i]!,
      send: (i = 0) => pending.send[i]!,
      stop: (i = 0) => pending.stop[i]!,
      harness: (i = 0) => pending.harness[i]!,
      reset: (i = 0) => pending.reset[i]!,
      digest: (i = 0) => pending.digest[i]!,
    },
  };
}
