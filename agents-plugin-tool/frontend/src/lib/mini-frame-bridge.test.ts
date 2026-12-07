import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import vm from "node:vm";
import {
  MINI_FRAME_PROTOCOL,
  createMiniFrameBridge,
  handleCommandModalEscape,
  isMiniFrameVisible,
  isValidMiniRid,
  miniFrameURL,
  parseMiniFrameMessage,
  validateMiniFrameEvent,
  type MiniFrameMessage,
  type MiniFrameWindowLike,
  type MiniOverlayBroker,
} from "./mini-frame-bridge.ts";

type FakeIframe = {
  tagName: string;
  className: string;
  title: string;
  src: string;
  hidden: boolean;
  inert: boolean;
  rectsVisible: boolean;
  readonly isConnected: boolean;
  contentWindow: object;
  parentNode: FakeHost | null;
  attrs: Map<string, string>;
  setAttribute(name: string, value: string): void;
  getAttribute(name: string): string | null;
  getClientRects(): { length: number };
};

type FakeHost = {
  hidden: boolean;
  inert: boolean;
  attrs: Map<string, string>;
  children: FakeIframe[];
  ownerDocument: {
    defaultView: FakeWindow;
    createElement(tag: string): FakeIframe;
  };
  getAttribute(name: string): string | null;
  setAttribute(name: string, value: string): void;
  appendChild(child: FakeIframe): FakeIframe;
  removeChild(child: FakeIframe): FakeIframe;
};

type FakeWindow = MiniFrameWindowLike & {
  listeners: Set<(event: MessageEvent) => void>;
  dispatchMessage(origin: string, source: unknown, data: unknown): void;
};

function makeFakeEnv(origin = "http://127.0.0.1:8787", broker?: MiniOverlayBroker) {
  const listeners = new Set<(event: MessageEvent) => void>();
  const win: FakeWindow = {
    location: { origin },
    WsOverlayBroker: broker,
    listeners,
    addEventListener(type, listener, options) {
      if (type !== "message") return;
      if (typeof options === "object" && options?.signal?.aborted) return;
      listeners.add(listener);
      if (typeof options === "object" && options?.signal) {
        options.signal.addEventListener("abort", () => listeners.delete(listener), { once: true });
      }
    },
    removeEventListener(type, listener) {
      if (type !== "message") return;
      listeners.delete(listener);
    },
    dispatchMessage(msgOrigin, source, data) {
      const ev = { origin: msgOrigin, source, data } as MessageEvent;
      for (const fn of [...listeners]) {
        fn(ev);
      }
    },
  };
  const createdIframes: FakeIframe[] = [];
  const host: FakeHost = {
    hidden: false,
    inert: false,
    attrs: new Map(),
    children: [],
    getAttribute(name) {
      return this.attrs.get(name) ?? null;
    },
    setAttribute(name, value) {
      this.attrs.set(name, String(value));
    },
    ownerDocument: {
      defaultView: win,
      createElement(tag: string) {
        const frame: FakeIframe = {
          tagName: tag.toUpperCase(),
          className: "",
          title: "",
          src: "",
          hidden: false,
          inert: false,
          rectsVisible: true,
          get isConnected() {
            return this.parentNode !== null;
          },
          contentWindow: { frameIndex: createdIframes.length },
          parentNode: null,
          attrs: new Map(),
          setAttribute(name, value) {
            this.attrs.set(name, String(value));
          },
          getAttribute(name) {
            return this.attrs.get(name) ?? null;
          },
          getClientRects() {
            return { length: this.rectsVisible && !this.hidden && !this.parentNode?.hidden ? 1 : 0 };
          },
        };
        createdIframes.push(frame);
        return frame;
      },
    },
    appendChild(child) {
      child.parentNode = host;
      this.children.push(child);
      return child;
    },
    removeChild(child) {
      const idx = this.children.indexOf(child);
      if (idx >= 0) this.children.splice(idx, 1);
      child.parentNode = null;
      return child;
    },
  };
  return { win, host, createdIframes };
}

function statePayload(kind: "ready" | "state", rid = "miniprivate0001") {
  return {
    wsMiniFrame: kind,
    rid,
    active: true,
    running: false,
    connected: true,
    reconnecting: false,
    phase: "idle",
    status: "idle",
    process: true,
    turnStartedAt: "",
    contextPct: 42,
    contextLabel: "42% · 84k",
    contextTone: "warn",
    contextTip: "42% (84k / 200k)",
    contextKnown: true,
  };
}

test("miniFrameURL builds exact Mount Contract 3 URL and rejects invalid reply ids", () => {
  assert.equal(miniFrameURL("miniprivate0001"), "/s/miniprivate0001?frame=1&compact=1&hide_composer=1");
  assert.equal(isValidMiniRid("mini_chat-01.a"), true);
  assert.equal(isValidMiniRid(""), false);
  assert.equal(isValidMiniRid(".."), false);
  assert.equal(isValidMiniRid("a/b"), false);
  assert.equal(isValidMiniRid("a?x=1"), false);
  assert.throws(() => miniFrameURL("../escape"));
  assert.throws(() => miniFrameURL(""));
});

test("parseMiniFrameMessage accepts all 6 read-only packet kinds and minimal state fields", () => {
  const ready = parseMiniFrameMessage({ ...statePayload("ready"), extraUntrusted: "drop-me" });
  assert.deepEqual(ready, statePayload("ready"));
  if (!ready) assert.fail("expected ready message");
  assert.equal("extraUntrusted" in ready, false);

  // Minimal required state fields only
  const minState = parseMiniFrameMessage({
    wsMiniFrame: "state",
    rid: "miniprivate0001",
    active: true,
    running: true,
    connected: false,
    reconnecting: true,
    error: "stream disconnected",
  });
  assert.deepEqual(minState, {
    wsMiniFrame: "state",
    rid: "miniprivate0001",
    active: true,
    running: true,
    connected: false,
    reconnecting: true,
    error: "stream disconnected",
  });

  const settled = parseMiniFrameMessage({
    wsMiniFrame: "turn-settled",
    rid: "miniprivate0001",
    turnKey: "turn-7",
    entryKey: "entry-42",
    failed: true,
    error: "tool failed",
  });
  assert.deepEqual(settled, {
    wsMiniFrame: "turn-settled",
    rid: "miniprivate0001",
    turnKey: "turn-7",
    entryKey: "entry-42",
    failed: true,
    error: "tool failed",
  });

  const digest = parseMiniFrameMessage({
    wsMiniFrame: "digest-sent",
    rid: "miniprivate0001",
    entryKey: "mail-9",
    to: "minileadowner01",
    preview: "Summary of findings",
    at: "2026-12-07T02:00:00Z",
    ok: true,
  });
  if (!digest || digest.wsMiniFrame !== "digest-sent") {
    assert.fail("expected digest-sent message");
  }
  assert.equal(digest.to, "minileadowner01");
  assert.equal(digest.ok, true);

  assert.deepEqual(
    parseMiniFrameMessage({ wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "toggle", key: "ctrl-space" }),
    { wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "toggle", key: "ctrl-space" },
  );
  assert.deepEqual(
    parseMiniFrameMessage({ wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "toggle", key: "cmd-k" }),
    { wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "toggle", key: "cmd-k" },
  );
  assert.deepEqual(
    parseMiniFrameMessage({ wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "open", key: "slash" }),
    { wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "open", key: "slash" },
  );
  assert.deepEqual(
    parseMiniFrameMessage({ wsMiniFrame: "escape", rid: "miniprivate0001" }),
    { wsMiniFrame: "escape", rid: "miniprivate0001" },
  );
});

test("parseMiniFrameMessage rejects mutation packets, missing booleans, and malformed payloads", () => {
  for (const forbidden of ["send", "stop", "interrupt", "harness", "set-harness", "digest", "close", "mutate"]) {
    assert.equal(
      parseMiniFrameMessage({ [MINI_FRAME_PROTOCOL]: forbidden, rid: "miniprivate0001", prompt: "hi" }),
      null,
      `kind ${forbidden} must be rejected`,
    );
  }
  assert.equal(parseMiniFrameMessage({ wsMiniFrame: 1, type: "escape", rid: "miniprivate0001" }), null);
  assert.equal(parseMiniFrameMessage({ wsMiniFrame: "state", rid: "miniprivate0001", active: true, running: false }), null);
  assert.equal(parseMiniFrameMessage({ wsMiniFrame: "escape", rid: "../bad" }), null);
  assert.equal(parseMiniFrameMessage({ wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "open", key: "ctrl-space" }), null);
  assert.equal(parseMiniFrameMessage({ wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "toggle", key: "slash" }), null);
  assert.equal(parseMiniFrameMessage({ ...statePayload("state"), contextPct: Number.NaN }), null);
  assert.equal(parseMiniFrameMessage(null), null);
  assert.equal(parseMiniFrameMessage([]), null);
});

test("validateMiniFrameEvent enforces exact origin, iframe source, and rid", () => {
  const src = { id: "frame" };
  const otherSrc = { id: "other" };
  const raw = { wsMiniFrame: "escape", rid: "miniprivate0001" };

  assert.ok(validateMiniFrameEvent({ origin: "http://127.0.0.1:8787", source: src, data: raw }, "http://127.0.0.1:8787", src, "miniprivate0001"));
  assert.equal(validateMiniFrameEvent({ origin: "https://evil.example", source: src, data: raw }, "http://127.0.0.1:8787", src, "miniprivate0001"), null);
  assert.equal(validateMiniFrameEvent({ origin: "http://127.0.0.1:8787", source: otherSrc, data: raw }, "http://127.0.0.1:8787", src, "miniprivate0001"), null);
  assert.equal(validateMiniFrameEvent({ origin: "http://127.0.0.1:8787", source: src, data: raw }, "http://127.0.0.1:8787", src, "miniprivate0002"), null);
});

test("createMiniFrameBridge mounts exact URL, registers/unregisters with WsOverlayBroker, enforces 3-step Escape, and tears down cleanly", () => {
  const registered: unknown[] = [];
  const unregistered: unknown[] = [];
  let overlayOpen = false;
  let pickerOpen = false;
  const broker: MiniOverlayBroker = {
    registerFrame(frame) { registered.push(frame); },
    unregisterFrame(frame) { unregistered.push(frame); },
    closeTop() {
      if (!overlayOpen) return false;
      overlayOpen = false;
      return true;
    },
  };
  const { win, host } = makeFakeEnv("http://127.0.0.1:8787", broker);
  const received: MiniFrameMessage[] = [];
  let modalCloses = 0;

  const ac = new AbortController();
  const bridge = createMiniFrameBridge({
    host: host as unknown as HTMLElement,
    miniRid: "miniprivate0001",
    signal: ac.signal,
    closePicker: () => {
      if (!pickerOpen) return false;
      pickerOpen = false;
      return true;
    },
    onEscape: () => { modalCloses += 1; },
    onMessage: (msg) => { received.push(msg); },
  });

  assert.equal(host.children.length, 1);
  const frame = host.children[0]!;
  assert.equal(frame.src, "/s/miniprivate0001?frame=1&compact=1&hide_composer=1");
  assert.equal(frame.getAttribute("data-ws-overlay-child"), "1");
  assert.equal(frame.getAttribute("data-mini-rid"), "miniprivate0001");
  assert.equal(registered.length, 1);
  assert.equal(registered[0], frame);
  assert.equal(win.listeners.size, 1);

  // Cross-origin, wrong-source, wrong-rid, and mutation messages are ignored.
  win.dispatchMessage("https://evil.example", frame.contentWindow, statePayload("ready"));
  win.dispatchMessage("http://127.0.0.1:8787", { bogus: true }, statePayload("ready"));
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, statePayload("ready", "miniprivate0002"));
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, { wsMiniFrame: "send", rid: "miniprivate0001", text: "nope" });
  assert.equal(received.length, 0);
  assert.equal(bridge.isReady(), false);

  // Valid ready + state messages update handle snapshot.
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, statePayload("ready"));
  assert.equal(bridge.isReady(), true);
  assert.equal(bridge.getLastState()?.active, true);
  assert.equal(bridge.getLastState()?.connected, true);
  assert.equal(bridge.getLastState()?.contextPct, 42);

  // 3-step Escape precedence: 1) broken-out broker overlay, 2) intermediate picker, 3) command modal.
  overlayOpen = true;
  pickerOpen = true;
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, { wsMiniFrame: "escape", rid: "miniprivate0001" });
  assert.equal(overlayOpen, false);
  assert.equal(pickerOpen, true);
  assert.equal(modalCloses, 0);

  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, { wsMiniFrame: "escape", rid: "miniprivate0001" });
  assert.equal(pickerOpen, false);
  assert.equal(modalCloses, 0);

  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, { wsMiniFrame: "escape", rid: "miniprivate0001" });
  assert.equal(modalCloses, 1);

  // Rebinding to a new lead's mini session revokes old broker registration, resets ready, and ignores stale rid.
  assert.equal(bridge.setMiniRid("miniprivate0002"), true);
  assert.equal(unregistered.length, 1);
  assert.equal(registered.length, 2);
  assert.equal(bridge.isReady(), false);
  assert.equal(bridge.getLastState(), null);
  assert.equal(frame.src, "/s/miniprivate0002?frame=1&compact=1&hide_composer=1");

  const countBeforeStale = received.length;
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, statePayload("state", "miniprivate0001"));
  assert.equal(received.length, countBeforeStale);

  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, statePayload("ready", "miniprivate0002"));
  assert.equal(bridge.isReady(), true);

  // AbortController teardown removes listeners, unregisters broker frame, and removes iframe.
  ac.abort();
  assert.equal(win.listeners.size, 0);
  assert.equal(unregistered.length, 2);
  assert.equal(host.children.length, 0);

  // Post-destroy messages are ignored and destroy() is idempotent.
  const countAtDestroy = received.length;
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, { wsMiniFrame: "escape", rid: "miniprivate0002" });
  assert.equal(received.length, countAtDestroy);
  bridge.destroy();
  assert.equal(unregistered.length, 2);
});

test("handleCommandModalEscape enforces overlay -> picker -> modal precedence", () => {
  let overlayOpen = true;
  let pickerOpen = true;
  let modalClosed = 0;
  const broker: MiniOverlayBroker = {
    closeTop() {
      if (!overlayOpen) return false;
      overlayOpen = false;
      return true;
    },
  };
  const closePicker = () => {
    if (!pickerOpen) return false;
    pickerOpen = false;
    return true;
  };
  const closeModal = () => { modalClosed += 1; };

  assert.equal(handleCommandModalEscape({ broker, closePicker, closeModal }), "overlay");
  assert.equal(pickerOpen, true);
  assert.equal(modalClosed, 0);

  assert.equal(handleCommandModalEscape({ broker, closePicker, closeModal }), "picker");
  assert.equal(pickerOpen, false);
  assert.equal(modalClosed, 0);

  assert.equal(handleCommandModalEscape({ broker, closePicker, closeModal }), "modal");
  assert.equal(modalClosed, 1);

  assert.equal(handleCommandModalEscape({}), "none");
});

test("createMiniFrameBridge drops shortcut/escape from hidden or inactive frames while still accepting ready/state", () => {
  const { win, host } = makeFakeEnv("http://127.0.0.1:8787");
  let active = true;
  let shortcuts = 0;
  let escapes = 0;
  let states = 0;

  const bridge = createMiniFrameBridge({
    host: host as unknown as HTMLElement,
    miniRid: "miniprivate0001",
    isActive: () => active,
    onState: () => { states += 1; },
    onShortcut: () => { shortcuts += 1; },
    onEscape: () => { escapes += 1; },
  });
  const frame = host.children[0]!;
  const sendKeyRelays = () => {
    win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, { wsMiniFrame: "shortcut", rid: "miniprivate0001", mode: "toggle", key: "ctrl-space" });
    win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, { wsMiniFrame: "escape", rid: "miniprivate0001" });
  };

  // Hidden iframe blocks keyboard relays, but ready/state still flows.
  frame.hidden = true;
  assert.equal(isMiniFrameVisible(frame as unknown as HTMLIFrameElement, win), false);
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, statePayload("ready"));
  win.dispatchMessage("http://127.0.0.1:8787", frame.contentWindow, statePayload("state"));
  sendKeyRelays();
  assert.equal(bridge.isReady(), true);
  assert.equal(states, 1);
  assert.equal(shortcuts, 0);
  assert.equal(escapes, 0);
  frame.hidden = false;

  // Hidden ancestor blocks keyboard relays.
  host.hidden = true;
  sendKeyRelays();
  assert.equal(shortcuts, 0);
  assert.equal(escapes, 0);
  host.hidden = false;

  // aria-hidden ancestor blocks keyboard relays.
  host.setAttribute("aria-hidden", "true");
  sendKeyRelays();
  assert.equal(shortcuts, 0);
  assert.equal(escapes, 0);
  host.attrs.delete("aria-hidden");

  // Zero client rects (e.g., CSS display:none) blocks keyboard relays.
  frame.rectsVisible = false;
  sendKeyRelays();
  assert.equal(shortcuts, 0);
  assert.equal(escapes, 0);
  frame.rectsVisible = true;

  // Caller isActive() returning false blocks keyboard relays.
  active = false;
  sendKeyRelays();
  assert.equal(shortcuts, 0);
  assert.equal(escapes, 0);
  active = true;

  // Visible + active frame accepts both shortcut and escape.
  assert.equal(isMiniFrameVisible(frame as unknown as HTMLIFrameElement, win), true);
  sendKeyRelays();
  assert.equal(shortcuts, 1);
  assert.equal(escapes, 1);

  bridge.destroy();
});

test("dashboard-mini-frame-emitter.js interoperates end-to-end with createMiniFrameBridge", () => {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const emitterPath = path.resolve(here, "..", "..", "..", "internal", "wsdashboard", "assets", "dashboard-mini-frame-emitter.js");
  const emitterSource = fs.readFileSync(emitterPath, "utf8");

  const origin = "http://127.0.0.1:8787";
  const { win: parentWin, host } = makeFakeEnv(origin);
  const events: MiniFrameMessage[] = [];
  const bridge = createMiniFrameBridge({
    host: host as unknown as HTMLElement,
    miniRid: "miniprivate0001",
    onMessage: (msg) => { events.push(msg); },
  });
  const frameWindow = host.children[0]!.contentWindow;

  let phase = "idle";
  let turnAttr = "";
  let ctxPctAttr = "42";
  let ctxLabel = "42% (84k / 200k)";
  let ctxTok = "84k";
  let hasLocalModal = false;
  type MockEntry = {
    attrs: Record<string, string>;
    classes: Set<string>;
    peer?: string;
    preview?: string;
    reason?: string;
  };
  const turns: MockEntry[] = [
    { attrs: { "data-entry": "e-old", "data-turn-key": "t-old" }, classes: new Set(["d-turn"]) },
  ];
  const sentMails: MockEntry[] = [
    { attrs: { "data-entry": "m-old", "data-at": "2026-12-07T01:00:00Z" }, classes: new Set(["mailline", "sent"]), peer: "lead0", preview: "old digest" },
  ];

  const wrapEntry = (e: MockEntry) => ({
    getAttribute: (k: string) => e.attrs[k] ?? null,
    closest: () => null,
    classList: { contains: (c: string) => e.classes.has(c) },
    querySelector: (sel: string) => {
      if (sel === ".mpeer") return { textContent: e.peer ?? "" };
      if (sel === ".mfirst") return { textContent: e.preview ?? "" };
      if (sel === ".d-turn-reason") return e.reason ? { textContent: e.reason } : null;
      return null;
    },
  });

  const keyListeners = new Set<(ev: Record<string, unknown>) => void>();
  const childDoc = {
    addEventListener(type: string, fn: (ev: Record<string, unknown>) => void, opts?: { signal?: AbortSignal }) {
      if (type !== "keydown") return;
      keyListeners.add(fn);
      opts?.signal?.addEventListener("abort", () => keyListeners.delete(fn), { once: true });
    },
    removeEventListener(type: string, fn: (ev: Record<string, unknown>) => void) {
      if (type === "keydown") keyListeners.delete(fn);
    },
    getElementById: () => null,
    querySelector(sel: string) {
      if (sel === "#r-ctx .sb-ctx") {
        return {
          getAttribute: (k: string) => (k === "aria-valuenow" ? ctxPctAttr : k === "aria-label" ? ctxLabel : null),
          classList: { contains: (c: string) => c === "warn" },
          querySelector: (sub: string) => (sub === ".sb-tok" ? { textContent: ctxTok } : null),
        };
      }
      if (sel === "#r-convlive .clive") {
        return {
          getAttribute: (k: string) => (k === "data-phase" ? phase : k === "data-turn" ? turnAttr : null),
        };
      }
      if (sel === "#r-entries .centries") {
        return {
          querySelectorAll: (sub: string) => {
            if (sub.includes(".d-turn")) return turns.map(wrapEntry);
            if (sub.includes(".mailline.sent")) return sentMails.map(wrapEntry);
            return [];
          },
        };
      }
      return null;
    },
    querySelectorAll(sel: string) {
      if (sel.includes("dialog[open]") && hasLocalModal) {
        return [{ closest: () => null }];
      }
      return [];
    },
  };

  const sandboxWindow: Record<string, unknown> = {
    parent: {
      postMessage(data: unknown, targetOrigin: string) {
        assert.equal(targetOrigin, origin);
        parentWin.dispatchMessage(targetOrigin, frameWindow, data);
      },
    },
  };

  const ctx = vm.createContext({
    window: sandboxWindow,
    location: { origin },
    AbortController,
    doc: childDoc,
    root: {},
    rid: "miniprivate0001",
    compact: true,
    hideComposer: true,
    mode: "live",
    sseOn: true,
    shHidden: false,
    lead: { st: { status: "idle", process: true }, gone: false },
    leadWorking: () => phase === "thinking" || phase === "tool",
  });

  vm.runInContext(`(function () {\n${emitterSource}\n  miniFrameInit();\n  window.__setSse = function (v) { sseOn = v; miniFrameStreamSync(v); };\n})();`, ctx);

  // 1. Initial ready packet received; historical turn & sent mail NOT re-emitted.
  assert.equal(bridge.isReady(), true);
  assert.equal(events.length, 1);
  assert.equal(events[0]?.wsMiniFrame, "ready");
  assert.equal(bridge.getLastState()?.active, true);
  assert.equal(bridge.getLastState()?.connected, true);
  assert.equal(bridge.getLastState()?.reconnecting, false);
  assert.equal(bridge.getLastState()?.contextPct, 42);
  assert.equal(bridge.getLastState()?.contextLabel, "42% · 84k");

  // 2. Stream disconnect marks reconnecting=true, reconnect restores connected=true.
  const setSse = sandboxWindow.__setSse as (v: boolean) => void;
  setSse(false);
  assert.equal(bridge.getLastState()?.connected, false);
  assert.equal(bridge.getLastState()?.reconnecting, true);
  setSse(true);
  assert.equal(bridge.getLastState()?.connected, true);
  assert.equal(bridge.getLastState()?.reconnecting, false);

  // 3. Working -> new completed turn + sent digest emits turn-settled once and digest-sent once.
  const emitter = sandboxWindow.WsMiniFrameEmitter as {
    shortcut(m: unknown): boolean;
    notifyRegion(name: string): void;
    destroy(): void;
  };
  phase = "thinking";
  turnAttr = "1765000000000";
  emitter.notifyRegion("convlive");
  assert.equal(bridge.getLastState()?.running, true);

  phase = "idle";
  turnAttr = "";
  turns.push({ attrs: { "data-entry": "e-new", "data-turn-key": "t-new" }, classes: new Set(["d-turn"]) });
  sentMails.push({ attrs: { "data-entry": "m-new", "data-at": "2026-12-07T02:10:00Z" }, classes: new Set(["mailline", "sent"]), peer: "minileadowner01", preview: "Digest summary" });
  emitter.notifyRegion("entries");
  emitter.notifyRegion("convlive");

  const settledEvents = events.filter(
    (e): e is Extract<MiniFrameMessage, { wsMiniFrame: "turn-settled" }> => e.wsMiniFrame === "turn-settled",
  );
  assert.equal(settledEvents.length, 1);
  assert.equal(settledEvents[0]?.turnKey, "t-new");
  assert.equal(settledEvents[0]?.entryKey, "e-new");

  const digestEvents = events.filter(
    (e): e is Extract<MiniFrameMessage, { wsMiniFrame: "digest-sent" }> => e.wsMiniFrame === "digest-sent",
  );
  assert.equal(digestEvents.length, 1);
  assert.equal(digestEvents[0]?.to, "minileadowner01");
  assert.equal(digestEvents[0]?.preview, "Digest summary");

  // 4. Shortcut routing accepts canonical match and rejects invalid matches.
  assert.equal(emitter.shortcut({ mode: "toggle", key: "ctrl-space" }), true);
  assert.equal(emitter.shortcut({ mode: "open", key: "ctrl-space" }), false);
  const shortcutEvents = events.filter(
    (e): e is Extract<MiniFrameMessage, { wsMiniFrame: "shortcut" }> => e.wsMiniFrame === "shortcut",
  );
  assert.equal(shortcutEvents.length, 1);
  assert.equal(shortcutEvents[0]?.key, "ctrl-space");

  // 5. Bubble Escape ignores defaultPrevented and open local overlays, relays when unhandled.
  const fireEsc = (opts: { defaultPrevented?: boolean } = {}) => {
    let prevented = !!opts.defaultPrevented;
    const ev = {
      key: "Escape",
      defaultPrevented: prevented,
      isComposing: false,
      keyCode: 27,
      preventDefault() { prevented = true; },
    };
    for (const fn of [...keyListeners]) fn(ev);
    return prevented;
  };
  hasLocalModal = true;
  fireEsc();
  assert.equal(events.filter((e) => e.wsMiniFrame === "escape").length, 0);

  hasLocalModal = false;
  fireEsc({ defaultPrevented: true });
  assert.equal(events.filter((e) => e.wsMiniFrame === "escape").length, 0);

  assert.equal(fireEsc(), true);
  assert.equal(events.filter((e) => e.wsMiniFrame === "escape").length, 1);

  emitter.destroy();
  assert.equal(keyListeners.size, 0);
  bridge.destroy();
});
