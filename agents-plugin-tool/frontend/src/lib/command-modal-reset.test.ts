import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import { installCommandModal } from "../command-modal.ts";
import { createModalShell } from "./command-modal-render.ts";

class FakeElement {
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

  dispatchEvent(ev: { type: string; target?: unknown; key?: string; preventDefault?: () => void; stopPropagation?: () => void }): boolean {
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
    this.dispatchEvent({ type: "click", target: this });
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

class FakeDocument {
  documentElement: FakeElement;
  body: FakeElement;
  activeElement: FakeElement | null = null;

  constructor(leadRid: string) {
    this.documentElement = new FakeElement(this, "html");
    this.documentElement.setAttribute("data-rid", leadRid);
    this.body = new FakeElement(this, "body");
    this.documentElement.append(this.body);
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

function jsonResp(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flushMicrotasks(turns = 6): Promise<void> {
  for (let i = 0; i < turns; i++) {
    await Promise.resolve();
  }
  await new Promise((r) => setTimeout(r, 0));
}

function setupModalHarness(opts: {
  leadRid?: string;
  fetchImpl: (url: string, init?: RequestInit) => Promise<Response>;
}) {
  const leadRid = opts.leadRid ?? "lead-a";
  const doc = new FakeDocument(leadRid);
  const storageMap = new Map<string, string>();
  const bridgeEvents = { destroyed: 0, created: [] as string[], currentRid: "" };
  let composerState = { running: false, sendDisabled: false, selection: {} as Record<string, unknown> };
  let taEl: FakeElement | null = null;
  let onSubmitCb: (() => void) | undefined;
  let onChangeCb: (() => void) | undefined;

  const win: Record<string, unknown> = {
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
      create(d: FakeDocument, cOpts?: { onPick?: (kind: string) => void }) {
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
          setRunning(running: boolean) { composerState.running = running; },
          setSelection(sel: Record<string, unknown>) { composerState.selection = sel; },
          setSendDisabled(disabled: boolean) { composerState.sendDisabled = disabled; },
          setPickerOpen() {},
          grow() {},
          destroy() {},
        };
      },
    },
    WsInput: {
      attach(ta: FakeElement, attachOpts: { onChange?: () => void; onSubmit?: () => void }) {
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
      createMiniFrameBridge(cfg: { miniRid: string }) {
        bridgeEvents.created.push(cfg.miniRid);
        bridgeEvents.currentRid = cfg.miniRid;
        return {
          getMiniRid: () => bridgeEvents.currentRid,
          setMiniRid: (next: string) => { bridgeEvents.currentRid = next; return true; },
          syncTheme: () => true,
          destroy: () => {
            bridgeEvents.destroyed++;
            bridgeEvents.currentRid = "";
          },
        };
      },
      handleCommandModalEscape: () => "none",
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
    getInput: () => taEl!,
    typeText: (text: string) => {
      taEl!.value = text;
      onChangeCb?.();
    },
    submitInput: () => {
      onSubmitCb?.();
    },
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

test("reset button renders localized SVG immediately left of close in footer and CSS matches close footprint", () => {
  const doc = new FakeDocument("lead-a");
  const els = createModalShell(doc as unknown as Document, (k) => (k === "js.cq.reset" ? "초기화" : k));
  const headRight = els.closeBtn.parentElement as unknown as FakeElement;
  const kids = headRight.children;
  const resetIdx = kids.indexOf(els.resetBtn as unknown as FakeElement);
  const closeIdx = kids.indexOf(els.closeBtn as unknown as FakeElement);
  assert.equal(resetIdx, closeIdx - 1, "reset button placed immediately left of close button");
  assert.equal(els.resetBtn.type, "button");
  assert.equal(els.resetBtn.title, "초기화");
  assert.equal(els.resetBtn.getAttribute("aria-label"), "초기화");
  assert.equal(els.resetBtn.disabled, true);
  assert.equal(els.resetBtn.classList.contains("cq-head-btn"), true);
  assert.equal(els.resetBtn.classList.contains("cq-reset"), true);
  const svg = (els.resetBtn as unknown as FakeElement).children[0];
  assert.equal(svg?.tagName, "SVG");
  assert.equal(svg?.getAttribute("aria-hidden"), "true");
  assert.equal(svg?.children[0]?.tagName, "PATH");
  assert.equal((els.closeBtn as unknown as FakeElement).closest(".cq-foot")?.tagName, "FOOTER");

  const css = fs.readFileSync(
    new URL("../../../internal/wsdashboard/assets/dashboard-command-modal.css", import.meta.url),
    "utf8",
  );
  assert.match(css, /\.cq-reset,\s*\.cq-close\s*\{\s*width:\s*26px;\s*padding:\s*0;/);
  assert.match(css, /\.cq-head-btn:disabled\s*\{/);
});

test("reset click posts adapter, prevents duplicates, clears bridge/draft/error/pending, focuses input, and keeps modal open", async () => {
  const calls: string[] = [];
  const resetGate = deferred<Response>();
  let stateMode: "active" | "reset" = "active";

  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      calls.push(`${method} ${url}`);
      if (url.endsWith("/mini-chat") && method === "GET") {
        return jsonResp(
          stateMode === "active"
            ? { lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false }
            : { lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false },
        );
      }
      if (url.endsWith("/mini-chat/reset") && method === "POST") {
        return resetGate.promise;
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();

  const resetBtn = env.getResetBtn();
  assert.equal(resetBtn.disabled, false, "enabled when mini_reply_id exists");
  assert.equal(env.bridgeEvents.created[0], "mini-1");
  env.typeText("unsent follow up");
  assert.equal(env.storageMap.get("ws.command_modal.draft.lead-a"), "unsent follow up");

  // Trigger two clicks; second must be prevented while pending.
  resetBtn.click();
  assert.equal(resetBtn.disabled, true, "disabled while reset pending");
  assert.equal(resetBtn.getAttribute("aria-busy"), "true");
  resetBtn.click();
  assert.equal(calls.filter((c) => c.endsWith("/mini-chat/reset")).length, 1, "duplicate POST prevented");

  stateMode = "reset";
  resetGate.resolve(
    jsonResp({
      lead_reply_id: "lead-a",
      mini_reply_id: "",
      iframe_url: "",
      active: false,
      running: false,
      explicit: { harness: "" },
    }),
  );
  await flushMicrotasks();

  assert.equal(env.api.isOpen(), true, "modal stays open after reset");
  assert.equal(env.getBackdrop().hidden, false);
  assert.equal(env.bridgeEvents.destroyed, 1, "bridge destroyed on reset");
  assert.equal(env.getInput().value, "", "visible input cleared");
  assert.equal(env.storageMap.has("ws.command_modal.draft.lead-a"), false, "persisted draft cleared");
  assert.equal(env.getWelcome().hidden, false, "welcome restored");
  assert.equal(env.getFrameHost().hidden, true, "frame host hidden");
  assert.equal(env.getDigestBtn().hidden, true, "digest button hidden");
  assert.equal(env.doc.activeElement, env.getInput(), "input focused after reset");
  assert.equal(env.getStatusLive().textContent, "Chat reset");
  assert.equal(resetBtn.disabled, true, "disabled when nothing left to reset");
  assert.equal(resetBtn.getAttribute("aria-busy"), null);
});

test("reset remains disabled for draft-only/error-only/clean/unsupported states and ignores /clear", async () => {
  const calls: string[] = [];
  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      calls.push(`${init?.method ?? "GET"} ${url}`);
      if (url.endsWith("/mini-chat")) {
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false });
      }
      if (url.endsWith("/mini-chat/send")) {
        return jsonResp({ error: "error-only without session" }, 400);
      }
      if (url.includes("/fs/find")) {
        return jsonResp({ items: [] });
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, true, "disabled when clean");

  // Draft-only and /clear must keep reset disabled and never call /mini-chat/reset.
  env.typeText("/clear");
  assert.equal(env.getResetBtn().disabled, true, "draft-only does not enable reset");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(calls.some((c) => c.endsWith("/mini-chat/reset")), false, "/clear never triggers reset");

  // Failed ensure without session leaves error + draft only -> reset stays disabled.
  env.typeText("failing prompt");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(env.getUnavailableHost().hidden, false, "error banner shown");
  assert.equal(env.getResetBtn().disabled, true, "error-only/draft-only does not enable reset");
  assert.equal(calls.some((c) => c.endsWith("/mini-chat/reset")), false);
});

test("stale in-flight ensure, send, harness, and refresh responses are discarded after reset and digest is guarded during reset", async () => {
  const ensureGate = deferred<Response>();
  const sendGate = deferred<Response>();
  const harnessGate = deferred<Response>();
  const refreshGate = deferred<Response>();
  let getCount = 0;

  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat") && method === "GET") {
        getCount++;
        if (getCount === 1) {
          return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false });
        }
        return refreshGate.promise;
      }
      if (url.endsWith("/mini-chat/ensure")) return ensureGate.promise;
      if (url.endsWith("/mini-chat/send")) return sendGate.promise;
      if (url.endsWith("/mini-chat/harness")) return harnessGate.promise;
      if (url.endsWith("/mini-chat/reset")) {
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false });
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();

  // Start in-flight ensure -> enabled via pending op -> reset before ensure resolves.
  env.typeText("prompt during ensure");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, false, "pending ensure enables reset");

  env.getResetBtn().click();
  await flushMicrotasks();
  ensureGate.resolve(jsonResp({
    lead_reply_id: "lead-a",
    mini_reply_id: "mini-stale-ensure",
    iframe_url: "/s/mini-stale-ensure",
    active: true,
    running: true,
  }));
  await flushMicrotasks();
  assert.equal(env.bridgeEvents.created.length, 0, "stale ensure never mounts bridge");
  assert.equal(env.getInput().value, "", "stale ensure never restores draft");
  assert.equal(env.getUnavailableHost().hidden, true, "stale ensure never shows banner");

  // Active session: in-flight send, harness, and refresh + pending reset guards digest.
  const thirdGet = deferred<Response>();
  const holdReset = deferred<Response>();
  const digestCalls: string[] = [];
  getCount = 0;
  const env2 = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat/history") || url.endsWith("/mini-chat/digest")) {
        digestCalls.push(`${method} ${url}`);
      }
      if (url.endsWith("/mini-chat") && method === "GET") {
        getCount++;
        if (getCount === 1) {
          return jsonResp({
            lead_reply_id: "lead-a",
            mini_reply_id: "mini-active",
            iframe_url: "/s/mini-active",
            active: false,
            running: false,
            available_harnesses: ["claude", "codex"],
            resolved: { harness: "claude" },
          });
        }
        return thirdGet.promise;
      }
      if (url.endsWith("/mini-chat/send")) return sendGate.promise;
      if (url.endsWith("/mini-chat/harness")) return harnessGate.promise;
      if (url.endsWith("/mini-chat/reset")) return holdReset.promise;
      return jsonResp({}, 404);
    },
  });

  env2.api.open();
  await flushMicrotasks();
  assert.equal(env2.bridgeEvents.created.length, 1);

  // Trigger in-flight send, harness selection, and refresh GET before clicking reset.
  env2.typeText("in-flight message");
  env2.submitInput();
  const harnessBtn = env2.doc.body.querySelectorAll("*").find((n) => n === (env2.getInput().parentNode?.children[2] ?? null));
  harnessBtn?.click();
  const pickOpt = env2.doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-hpick-opt"));
  assert.ok(pickOpt, "harness picker option mounted");
  pickOpt.click();
  env2.api.close();
  env2.api.open();
  await flushMicrotasks(2);

  env2.getResetBtn().click();
  // While reset is pending, clicking digest trigger must not open digest preview or fetch history.
  env2.getDigestBtn().click();
  await flushMicrotasks();
  assert.equal(digestCalls.length, 0, "digest blocked while reset pending");

  holdReset.resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();

  thirdGet.resolve(jsonResp({
    lead_reply_id: "lead-a",
    mini_reply_id: "mini-stale-refresh",
    iframe_url: "/s/mini-stale-refresh",
    active: true,
    running: true,
  }));
  sendGate.resolve(jsonResp({ error: "stale send err" }, 400));
  harnessGate.resolve(jsonResp({
    lead_reply_id: "lead-a",
    mini_reply_id: "mini-stale-harness",
    iframe_url: "/s/mini-stale-harness",
    active: false,
    running: false,
  }));
  await flushMicrotasks();

  assert.equal(env2.bridgeEvents.created.length, 1, "stale refresh/send/harness never mount new bridge");
  assert.equal(env2.bridgeEvents.destroyed, 1, "existing bridge destroyed by reset");
  assert.equal(env2.getUnavailableHost().hidden, true, "stale send error never surfaces after reset");
  assert.equal(env2.getInput().value, "", "stale send failure never restores old prompt");
  assert.equal(env2.getResetBtn().disabled, true, "reset state stays clean");
});

test("reset failure keeps modal open, surfaces error, preserves bridge, and re-enables reset", async () => {
  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      if (url.endsWith("/mini-chat") && (init?.method ?? "GET") === "GET") {
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false });
      }
      if (url.endsWith("/mini-chat/reset")) {
        return jsonResp({ error: "daemon busy" }, 500);
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();
  env.getResetBtn().click();
  await flushMicrotasks();

  assert.equal(env.api.isOpen(), true);
  assert.equal(env.bridgeEvents.destroyed, 0, "bridge preserved when reset fails");
  assert.equal(env.getUnavailableHost().hidden, false, "error banner shown");
  assert.equal(env.getResetBtn().disabled, false, "reset button re-enabled after failure");
  assert.equal(env.doc.activeElement, env.getInput(), "input stays focused");
});

function setupDeferredResetEnv(opts: { miniReplyId?: string; harnesses?: string[]; historyPreview?: string }) {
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
  const harness = makeQueue();
  const reset = makeQueue();
  const digest = makeQueue();
  const pending = {
    ensure: [] as Gate[],
    send: [] as Gate[],
    harness: [] as Gate[],
    reset: [] as Gate[],
    digest: [] as Gate[],
  };
  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat") && method === "GET") {
        return jsonResp({
          lead_reply_id: "lead-a",
          mini_reply_id: opts.miniReplyId ?? "",
          iframe_url: opts.miniReplyId ? `/s/${opts.miniReplyId}` : "",
          active: false,
          running: false,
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
    calls: {
      ensure: () => ensure.calls(),
      send: () => send.calls(),
      harness: () => harness.calls(),
      reset: () => reset.calls(),
      digest: () => digest.calls(),
    },
    gate: {
      ensure: (i = 0) => pending.ensure[i]!,
      send: (i = 0) => pending.send[i]!,
      harness: (i = 0) => pending.harness[i]!,
      reset: (i = 0) => pending.reset[i]!,
      digest: (i = 0) => pending.digest[i]!,
    },
  };
}

test("failed reset holds pending digest settled before reset fails, then applies ok/error and clears sending", async () => {
  const ctx = setupDeferredResetEnv({ miniReplyId: "mini-1", historyPreview: "draft 1" });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getDigestBtn().click();
  await flushMicrotasks();
  assert.equal(env.getDigestInput()?.value, "draft 1");
  env.getDigestSendBtn()!.click();
  assert.equal(env.getDigestSendBtn()?.disabled, true);
  assert.equal(env.getDigestSendBtn()?.textContent, "js.cq.digest.sending");

  env.getResetBtn().click();
  assert.equal(env.getResetBtn().disabled, true);
  assert.equal(env.getDigestBtn().disabled, true);

  ctx.gate.digest(0).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:00:00Z" }));
  await flushMicrotasks();
  assert.equal(env.getDigestHost().hidden, false, "digest outcome held while reset pending");
  assert.equal(env.getDigestSendBtn()?.disabled, true);
  assert.equal(env.getDigestConfirmHost().hidden, true);

  ctx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(env.getResetBtn().disabled, false);
  assert.equal(env.getDigestBtn().disabled, false);
  assert.equal(env.getDigestHost().hidden, true, "digest preview closes after reset fails and ok applies");
  assert.equal(env.getDigestConfirmHost().hidden, false, "digest confirmation renders after reset fails");

  // Digest error settled while reset is pending -> held until reset fails, then retryable (not stuck sending).
  env.getDigestBtn().click();
  await flushMicrotasks();
  env.getDigestInput()!.value = "draft 2";
  env.getDigestSendBtn()!.click();
  env.getResetBtn().click();

  ctx.gate.digest(1).resolve(jsonResp({ error: "digest failed" }, 500));
  await flushMicrotasks();
  assert.equal(env.getDigestErr(), undefined, "digest error held while reset pending");
  assert.equal(env.getDigestSendBtn()?.disabled, true);

  ctx.gate.reset(1).resolve(jsonResp({ error: "daemon busy 2" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy 2");
  assert.equal(env.getDigestErr()?.textContent, "digest failed");
  assert.equal(env.getDigestSendBtn()?.disabled, false, "digest send button re-enabled after failure");
  assert.equal(env.getDigestSendBtn()?.textContent, "js.cq.digest.retry");
  assert.equal(env.getDigestCancelBtn()?.disabled, false);

  env.getDigestSendBtn()!.click();
  ctx.gate.digest(2).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:01:00Z" }));
  await flushMicrotasks();
  assert.equal(env.getDigestHost().hidden, true);
  assert.equal(env.getDigestConfirmHost().hidden, false);
});

test("failed reset applies pending digest settled after reset fails and clears sending", async () => {
  const ctx = setupDeferredResetEnv({ miniReplyId: "mini-1", historyPreview: "after reset" });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getDigestBtn().click();
  await flushMicrotasks();
  env.getDigestSendBtn()!.click();
  env.getResetBtn().click();

  ctx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(env.getResetBtn().disabled, false);
  assert.equal(env.getDigestHost().hidden, false);
  assert.equal(env.getDigestSendBtn()?.disabled, true, "digest still sending while request in flight");

  ctx.gate.digest(0).resolve(jsonResp({ error: "digest failed" }, 500));
  await flushMicrotasks();
  assert.equal(env.getDigestErr()?.textContent, "digest failed");
  assert.equal(env.getDigestSendBtn()?.disabled, false, "digest sending cleared after reset failure");
  assert.equal(env.getDigestSendBtn()?.textContent, "js.cq.digest.retry");

  env.getDigestSendBtn()!.click();
  env.getResetBtn().click();
  ctx.gate.reset(1).resolve(jsonResp({ error: "daemon busy 2" }, 500));
  await flushMicrotasks();
  ctx.gate.digest(1).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:02:00Z" }));
  await flushMicrotasks();
  assert.equal(env.getDigestHost().hidden, true);
  assert.equal(env.getDigestConfirmHost().hidden, false);
});

test("failed reset holds first ensure settled before reset fails, preserves pending count, and continues send", async () => {
  const ctx = setupDeferredResetEnv({ harnesses: ["claude", "codex"] });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getInput().parentNode!.children[2]!.click();
  env.doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-hpick-opt"))!.click();
  env.typeText("hello first");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(ctx.calls.ensure(), 1);
  assert.equal(ctx.calls.send(), 0);
  assert.equal(env.getResetBtn().disabled, false);

  env.getResetBtn().click();
  assert.equal(env.getResetBtn().disabled, true);
  assert.equal(env.composerState.sendDisabled, true);
  env.typeText("blocked send");
  env.submitInput();
  env.getResetBtn().click();
  assert.equal(ctx.calls.ensure(), 1, "new send blocked while reset pending");
  assert.equal(ctx.calls.reset(), 1, "duplicate reset blocked while reset pending");

  ctx.gate.ensure(0).resolve(jsonResp({ error: "ensure boom" }, 500));
  await flushMicrotasks();
  assert.equal(env.getUnavailableHost().hidden, true, "ensure error held while reset pending");

  ctx.gate.reset(0).resolve(jsonResp({ error: "reset boom" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "ensure boom");
  assert.equal(env.getInput().value, "blocked send", "user typing preserved on failure");
  assert.equal(env.getResetBtn().disabled, false, "pending harness op keeps reset enabled (count 2 -> 1)");

  ctx.gate.harness(0).resolve(jsonResp({ error: "harness boom" }, 503));
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, true, "exact pending count drops 1 -> 0 with no session");

  // First ensure succeeding before reset fails -> continues to send only after reset fails.
  const ctx2 = setupDeferredResetEnv({});
  ctx2.env.api.open();
  await flushMicrotasks();
  ctx2.env.typeText("hello ok");
  ctx2.env.submitInput();
  await flushMicrotasks();

  ctx2.env.getResetBtn().click();
  ctx2.gate.ensure(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx2.env.bridgeEvents.created.length, 0, "ensure success held while reset pending");
  assert.equal(ctx2.calls.send(), 0, "send does not start while reset pending");

  ctx2.gate.reset(0).resolve(jsonResp({ error: "reset failed" }, 500));
  await flushMicrotasks();
  assert.deepEqual(ctx2.env.bridgeEvents.created, ["mini-1"], "ensure state applied after reset fails");
  assert.equal(ctx2.calls.send(), 1, "send continues after reset fails");

  ctx2.gate.send(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true }));
  await flushMicrotasks();
  assert.equal(ctx2.env.storageMap.has("ws.command_modal.draft.lead-a"), false);
  assert.equal(ctx2.env.getUnavailableHost().hidden, true);
});

test("failed reset preserves first ensure settled after reset fails and keeps exact pending count", async () => {
  const ctx = setupDeferredResetEnv({ harnesses: ["claude", "codex"] });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getInput().parentNode!.children[2]!.click();
  env.doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-hpick-opt"))!.click();
  env.typeText("late ensure");
  env.submitInput();
  await flushMicrotasks();

  env.getResetBtn().click();
  ctx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(env.getResetBtn().disabled, false, "reset stays enabled while ops remain pending");
  assert.equal(env.composerState.sendDisabled, false);

  ctx.gate.harness(0).resolve(jsonResp({ error: "harness err" }, 503));
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, false, "exact count preserves remaining ensure op (2 -> 1)");

  ctx.gate.ensure(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-2", iframe_url: "/s/mini-2", active: false, running: false }));
  await flushMicrotasks();
  assert.deepEqual(env.bridgeEvents.created, ["mini-2"]);
  assert.equal(ctx.calls.send(), 1, "ensure continues to send after reset fails");

  ctx.gate.send(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-2", iframe_url: "/s/mini-2", active: true, running: true }));
  await flushMicrotasks();
  assert.equal(env.getUnavailableHost().hidden, true);
  assert.equal(env.storageMap.has("ws.command_modal.draft.lead-a"), false);
});

test("successful reset suppresses held first ensure without continuing send and suppresses held/late digest", async () => {
  const ctx1 = setupDeferredResetEnv({});
  ctx1.env.api.open();
  await flushMicrotasks();
  ctx1.env.typeText("abort before send");
  ctx1.env.submitInput();
  await flushMicrotasks();
  ctx1.env.getResetBtn().click();

  ctx1.gate.ensure(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-stale", iframe_url: "/s/mini-stale", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx1.calls.send(), 0, "send blocked while reset pending");
  assert.equal(ctx1.env.bridgeEvents.created.length, 0);

  ctx1.gate.reset(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx1.calls.send(), 0, "successful reset prevents first ensure from continuing to send");
  assert.equal(ctx1.env.bridgeEvents.created.length, 0);
  assert.equal(ctx1.env.getInput().value, "");
  assert.equal(ctx1.env.storageMap.has("ws.command_modal.draft.lead-a"), false);
  assert.equal(ctx1.env.getResetBtn().disabled, true);

  const ctx2 = setupDeferredResetEnv({ miniReplyId: "mini-1", historyPreview: "digest text" });
  ctx2.env.api.open();
  await flushMicrotasks();
  ctx2.env.getDigestBtn().click();
  await flushMicrotasks();
  ctx2.env.getDigestSendBtn()!.click();
  ctx2.env.getResetBtn().click();

  ctx2.gate.digest(0).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:00:00Z" }));
  await flushMicrotasks();
  assert.equal(ctx2.env.getDigestConfirmHost().hidden, true);

  ctx2.gate.reset(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx2.env.getDigestConfirmHost().hidden, true, "held digest confirmation suppressed on reset success");
  assert.equal(ctx2.env.getDigestHost().hidden, true);
  assert.equal(ctx2.env.getDigestBtn().hidden, true);
  assert.equal(ctx2.env.getResetBtn().disabled, true);

  ctx2.env.api.close();
  ctx2.env.api.open();
  await flushMicrotasks();
  ctx2.env.getDigestBtn().click();
  await flushMicrotasks();
  ctx2.env.getDigestSendBtn()!.click();
  ctx2.env.getResetBtn().click();

  ctx2.gate.reset(1).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();
  ctx2.gate.digest(1).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:01:00Z" }));
  await flushMicrotasks();
  assert.equal(ctx2.env.getDigestConfirmHost().hidden, true, "late digest confirmation suppressed after reset success");
  assert.equal(ctx2.env.getDigestHost().hidden, true);
  assert.equal(ctx2.env.getResetBtn().disabled, true);
});
