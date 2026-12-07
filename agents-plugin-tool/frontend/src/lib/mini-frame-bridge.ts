import type { CommandKey, CommandMode } from "./command-shortcut.ts";

export const MINI_FRAME_PROTOCOL = "wsMiniFrame" as const;
export const MINI_FRAME_KINDS = [
  "ready",
  "state",
  "turn-settled",
  "digest-sent",
  "shortcut",
  "escape",
] as const;
export const MINI_FRAME_CONTROL_KINDS = [
  "ping-state",
  "focus-scroll",
  "sync-theme",
] as const;
export const MINI_FRAME_THEMES = ["light", "dark"] as const;
export const MINI_FRAME_CM_THEMES = [
  "default",
  "butter",
  "skyline",
  "channel",
  "mint",
  "forest",
] as const;

export type MiniFrameKind = (typeof MINI_FRAME_KINDS)[number];
export type MiniFrameControlKind = (typeof MINI_FRAME_CONTROL_KINDS)[number];
export type MiniFrameTheme = (typeof MINI_FRAME_THEMES)[number];
export type MiniFrameCmTheme = (typeof MINI_FRAME_CM_THEMES)[number];
export type EscapeResolution = "overlay" | "picker" | "modal" | "none";

export type MiniFrameStateSnapshot = {
  active: boolean;
  running: boolean;
  connected: boolean;
  reconnecting: boolean;
  phase?: string;
  status?: string;
  process?: boolean;
  turnStartedAt?: string;
  contextPct?: number | null;
  contextLabel?: string;
  contextTone?: string;
  contextTip?: string;
  contextKnown?: boolean;
  error?: string;
};

export type MiniFrameReadyMessage = MiniFrameStateSnapshot & {
  wsMiniFrame: "ready";
  rid: string;
};

export type MiniFrameStateMessage = MiniFrameStateSnapshot & {
  wsMiniFrame: "state";
  rid: string;
};

export type MiniFrameTurnSettledMessage = {
  wsMiniFrame: "turn-settled";
  rid: string;
  turnKey: string;
  entryKey: string;
  failed: boolean;
  error?: string;
};

export type MiniFrameDigestSentMessage = {
  wsMiniFrame: "digest-sent";
  rid: string;
  entryKey: string;
  to: string;
  preview: string;
  at: string;
  ok?: boolean;
  error?: string;
};

export type MiniFrameShortcutMessage = {
  wsMiniFrame: "shortcut";
  rid: string;
  mode: CommandMode;
  key: CommandKey;
};

export type MiniFrameEscapeMessage = {
  wsMiniFrame: "escape";
  rid: string;
};

export type MiniFrameMessage =
  | MiniFrameReadyMessage
  | MiniFrameStateMessage
  | MiniFrameTurnSettledMessage
  | MiniFrameDigestSentMessage
  | MiniFrameShortcutMessage
  | MiniFrameEscapeMessage;

export type MiniFramePingStateControl = {
  wsMiniFrame: "ping-state";
  rid: string;
};

export type MiniFrameFocusScrollControl = {
  wsMiniFrame: "focus-scroll";
  rid: string;
  toBottom?: boolean;
};

export type MiniFrameSyncThemeControl = {
  wsMiniFrame: "sync-theme";
  rid: string;
  theme: MiniFrameTheme;
  cmTheme?: MiniFrameCmTheme;
};

export type MiniFrameControlMessage =
  | MiniFramePingStateControl
  | MiniFrameFocusScrollControl
  | MiniFrameSyncThemeControl;

export type MiniFrameControlInput =
  | { wsMiniFrame: "ping-state" }
  | { wsMiniFrame: "focus-scroll"; toBottom?: boolean }
  | { wsMiniFrame: "sync-theme"; theme: MiniFrameTheme; cmTheme?: MiniFrameCmTheme };

export type MiniOverlayBroker = {
  registerFrame?(frame: HTMLIFrameElement): void;
  unregisterFrame?(frame: HTMLIFrameElement): void;
  closeTop?(): boolean;
};

export type CommandModalEscapeDeps = {
  broker?: MiniOverlayBroker | null;
  closePicker?(): boolean;
  closeModal?(): void;
};

export type MiniFrameEventLike = {
  origin: string;
  source: unknown;
  data: unknown;
};

export type MiniFrameWindowLike = {
  location: { origin: string };
  addEventListener(
    type: "message",
    listener: (event: MessageEvent) => void,
    options?: AddEventListenerOptions | boolean,
  ): void;
  removeEventListener(
    type: "message",
    listener: (event: MessageEvent) => void,
    options?: EventListenerOptions | boolean,
  ): void;
  getComputedStyle?(elt: Element): Pick<CSSStyleDeclaration, "display" | "visibility">;
  WsOverlayBroker?: MiniOverlayBroker;
};

export type MiniFrameBridgeOptions = {
  host: HTMLElement;
  miniRid: string;
  iframe?: HTMLIFrameElement;
  win?: MiniFrameWindowLike;
  broker?: MiniOverlayBroker | null;
  isActive?(): boolean;
  closePicker?(): boolean;
  signal?: AbortSignal;
  className?: string;
  title?: string;
  keepIframeOnDestroy?: boolean;
  onReady?(msg: MiniFrameReadyMessage): void;
  onState?(msg: MiniFrameStateMessage): void;
  onTurnSettled?(msg: MiniFrameTurnSettledMessage): void;
  onDigestSent?(msg: MiniFrameDigestSentMessage): void;
  onShortcut?(msg: MiniFrameShortcutMessage): void;
  onEscape?(msg: MiniFrameEscapeMessage): void;
  onMessage?(msg: MiniFrameMessage): void;
};

export type MiniFrameBridgeHandle = {
  readonly iframe: HTMLIFrameElement;
  getMiniRid(): string;
  isReady(): boolean;
  getLastState(): MiniFrameStateSnapshot | null;
  setMiniRid(nextRid: string): boolean;
  postControl(control: MiniFrameControlInput): boolean;
  pingState(): boolean;
  focusScroll(options?: { toBottom?: boolean }): boolean;
  syncTheme(theme: MiniFrameTheme, cmTheme?: MiniFrameCmTheme): boolean;
  handleEscape(
    closeModalOrDeps?: (() => void) | { closePicker?(): boolean; closeModal?(): void },
  ): EscapeResolution;
  destroy(): void;
};

const VALID_RID = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

export function isValidMiniRid(rid: unknown): rid is string {
  return typeof rid === "string" && VALID_RID.test(rid) && rid !== "." && rid !== "..";
}

export function miniFrameURL(miniRid: string): string {
  if (!isValidMiniRid(miniRid)) {
    throw new Error("Invalid mini assistant reply id");
  }
  return `/s/${encodeURIComponent(miniRid)}?frame=1&compact=1&hide_composer=1`;
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const proto = Object.getPrototypeOf(value);
  return proto === null || Object.getPrototypeOf(proto) === null;
}

function own(obj: Record<string, unknown>, key: string): unknown {
  return Object.prototype.hasOwnProperty.call(obj, key) ? obj[key] : undefined;
}

function parseOptionalString(m: Record<string, unknown>, key: string): { ok: true; value?: string } | { ok: false } {
  const v = own(m, key);
  if (v === undefined) return { ok: true };
  if (typeof v !== "string") return { ok: false };
  return { ok: true, value: v };
}

function parseOptionalBool(m: Record<string, unknown>, key: string): { ok: true; value?: boolean } | { ok: false } {
  const v = own(m, key);
  if (v === undefined) return { ok: true };
  if (typeof v !== "boolean") return { ok: false };
  return { ok: true, value: v };
}

function parseStateSnapshot(m: Record<string, unknown>): MiniFrameStateSnapshot | null {
  const active = own(m, "active");
  const running = own(m, "running");
  const connected = own(m, "connected");
  const reconnecting = own(m, "reconnecting");
  if (
    typeof active !== "boolean" ||
    typeof running !== "boolean" ||
    typeof connected !== "boolean" ||
    typeof reconnecting !== "boolean"
  ) {
    return null;
  }

  const out: MiniFrameStateSnapshot = { active, running, connected, reconnecting };

  const phase = parseOptionalString(m, "phase");
  if (!phase.ok) return null;
  if (phase.value !== undefined) out.phase = phase.value;

  const status = parseOptionalString(m, "status");
  if (!status.ok) return null;
  if (status.value !== undefined) out.status = status.value;

  const process = parseOptionalBool(m, "process");
  if (!process.ok) return null;
  if (process.value !== undefined) out.process = process.value;

  const turnStartedAt = parseOptionalString(m, "turnStartedAt");
  if (!turnStartedAt.ok) return null;
  if (turnStartedAt.value !== undefined) out.turnStartedAt = turnStartedAt.value;

  const contextPct = own(m, "contextPct");
  if (contextPct !== undefined) {
    if (contextPct !== null && (typeof contextPct !== "number" || !Number.isFinite(contextPct))) {
      return null;
    }
    out.contextPct = contextPct;
  }

  const contextLabel = parseOptionalString(m, "contextLabel");
  if (!contextLabel.ok) return null;
  if (contextLabel.value !== undefined) out.contextLabel = contextLabel.value;

  const contextTone = parseOptionalString(m, "contextTone");
  if (!contextTone.ok) return null;
  if (contextTone.value !== undefined) out.contextTone = contextTone.value;

  const contextTip = parseOptionalString(m, "contextTip");
  if (!contextTip.ok) return null;
  if (contextTip.value !== undefined) out.contextTip = contextTip.value;

  const contextKnown = parseOptionalBool(m, "contextKnown");
  if (!contextKnown.ok) return null;
  if (contextKnown.value !== undefined) out.contextKnown = contextKnown.value;

  const error = parseOptionalString(m, "error");
  if (!error.ok) return null;
  if (error.value !== undefined) out.error = error.value;

  return out;
}

function parseShortcutPair(mode: unknown, key: unknown): { mode: CommandMode; key: CommandKey } | null {
  if (mode === "toggle" && (key === "ctrl-space" || key === "cmd-k")) {
    return { mode, key };
  }
  if (mode === "open" && key === "slash") {
    return { mode, key };
  }
  return null;
}

// Strict read-only parser: only the six observation/keyboard relay packets are
// accepted (`wsMiniFrame: "ready" | "state" | "turn-settled" | "digest-sent" |
// "shortcut" | "escape"`). Mutation commands (send, stop, interrupt, harness,
// digest) are rejected.
export function parseMiniFrameMessage(raw: unknown): MiniFrameMessage | null {
  if (!isPlainRecord(raw)) return null;
  const kind = own(raw, MINI_FRAME_PROTOCOL);
  const rid = own(raw, "rid");
  if (!isValidMiniRid(rid)) return null;
  switch (kind) {
    case "ready": {
      const snap = parseStateSnapshot(raw);
      return snap ? { wsMiniFrame: "ready", rid, ...snap } : null;
    }
    case "state": {
      const snap = parseStateSnapshot(raw);
      return snap ? { wsMiniFrame: "state", rid, ...snap } : null;
    }
    case "turn-settled": {
      const turnKey = own(raw, "turnKey");
      const entryKey = own(raw, "entryKey");
      const failed = own(raw, "failed");
      const error = parseOptionalString(raw, "error");
      if (
        typeof turnKey !== "string" ||
        typeof entryKey !== "string" ||
        typeof failed !== "boolean" ||
        !error.ok
      ) {
        return null;
      }
      const msg: MiniFrameTurnSettledMessage = {
        wsMiniFrame: "turn-settled",
        rid,
        turnKey,
        entryKey,
        failed,
      };
      if (error.value !== undefined) msg.error = error.value;
      return msg;
    }
    case "digest-sent": {
      const entryKey = own(raw, "entryKey");
      const to = own(raw, "to");
      const preview = own(raw, "preview");
      const at = own(raw, "at");
      const ok = parseOptionalBool(raw, "ok");
      const error = parseOptionalString(raw, "error");
      if (
        typeof entryKey !== "string" ||
        typeof to !== "string" ||
        typeof preview !== "string" ||
        typeof at !== "string" ||
        !ok.ok ||
        !error.ok
      ) {
        return null;
      }
      const msg: MiniFrameDigestSentMessage = {
        wsMiniFrame: "digest-sent",
        rid,
        entryKey,
        to,
        preview,
        at,
      };
      if (ok.value !== undefined) msg.ok = ok.value;
      if (error.value !== undefined) msg.error = error.value;
      return msg;
    }
    case "shortcut": {
      const pair = parseShortcutPair(own(raw, "mode"), own(raw, "key"));
      if (!pair) return null;
      return { wsMiniFrame: "shortcut", rid, mode: pair.mode, key: pair.key };
    }
    case "escape":
      return { wsMiniFrame: "escape", rid };
    default:
      return null;
  }
}

export function validateMiniFrameEvent(
  event: MiniFrameEventLike,
  expectedOrigin: string,
  expectedSource: unknown,
  expectedRid: string,
): MiniFrameMessage | null {
  if (!expectedOrigin || !expectedSource || !isValidMiniRid(expectedRid)) return null;
  if (event.origin !== expectedOrigin) return null;
  if (event.source !== expectedSource) return null;
  const msg = parseMiniFrameMessage(event.data);
  if (!msg || msg.rid !== expectedRid) return null;
  return msg;
}

function isMiniFrameTheme(v: unknown): v is MiniFrameTheme {
  return v === "light" || v === "dark";
}

function isMiniFrameCmTheme(v: unknown): v is MiniFrameCmTheme {
  return (
    v === "default" ||
    v === "butter" ||
    v === "skyline" ||
    v === "channel" ||
    v === "mint" ||
    v === "forest"
  );
}

// Strict read-only parent->mini control parser: accepts only ping-state,
// focus-scroll, and sync-theme. Rejects mutation commands and unknown shapes.
export function parseMiniFrameControl(raw: unknown): MiniFrameControlMessage | null {
  if (!isPlainRecord(raw)) return null;
  const kind = own(raw, MINI_FRAME_PROTOCOL);
  const rid = own(raw, "rid");
  if (!isValidMiniRid(rid)) return null;
  switch (kind) {
    case "ping-state":
      return { wsMiniFrame: "ping-state", rid };
    case "focus-scroll": {
      const toBottom = own(raw, "toBottom");
      if (toBottom !== undefined && typeof toBottom !== "boolean") return null;
      const out: MiniFrameFocusScrollControl = { wsMiniFrame: "focus-scroll", rid };
      if (toBottom !== undefined) out.toBottom = toBottom;
      return out;
    }
    case "sync-theme": {
      const theme = own(raw, "theme");
      if (!isMiniFrameTheme(theme)) return null;
      const cmTheme = own(raw, "cmTheme");
      if (cmTheme !== undefined && !isMiniFrameCmTheme(cmTheme)) return null;
      const out: MiniFrameSyncThemeControl = { wsMiniFrame: "sync-theme", rid, theme };
      if (cmTheme !== undefined) out.cmTheme = cmTheme;
      return out;
    }
    default:
      return null;
  }
}

export function validateMiniFrameControlEvent(
  event: MiniFrameEventLike,
  expectedOrigin: string,
  expectedParent: unknown,
  expectedRid: string,
): MiniFrameControlMessage | null {
  if (!expectedOrigin || !expectedParent || !isValidMiniRid(expectedRid)) return null;
  if (event.origin !== expectedOrigin) return null;
  if (event.source !== expectedParent) return null;
  const msg = parseMiniFrameControl(event.data);
  if (!msg || msg.rid !== expectedRid) return null;
  return msg;
}

// Overlay-first Escape resolution for the command modal host:
// 1. Close the top broken-out overlay owned by WsOverlayBroker if one is open.
// 2. Otherwise close an open modal picker/popover if closePicker() returns true.
// 3. Otherwise close the command modal itself.
export function handleCommandModalEscape(deps: CommandModalEscapeDeps): EscapeResolution {
  if (deps.broker && typeof deps.broker.closeTop === "function" && deps.broker.closeTop()) {
    return "overlay";
  }
  if (typeof deps.closePicker === "function" && deps.closePicker()) {
    return "picker";
  }
  if (typeof deps.closeModal === "function") {
    deps.closeModal();
    return "modal";
  }
  return "none";
}

// Visibility guard for keyboard relays (shortcut/escape) from a mounted mini
// iframe. Lifecycle observation messages (ready/state/turn-settled/digest-sent)
// remain allowed while loading or hidden.
export function isMiniFrameVisible(
  iframe: HTMLIFrameElement,
  win?: MiniFrameWindowLike | null,
): boolean {
  if ("isConnected" in iframe && iframe.isConnected === false) return false;
  if (!iframe.parentNode) return false;
  if (iframe.hidden) return false;
  if (typeof iframe.closest === "function") {
    if (iframe.closest('[hidden], [aria-hidden="true"], [inert]')) return false;
  } else {
    let cur: unknown = iframe;
    while (cur && typeof cur === "object") {
      const node = cur as {
        hidden?: boolean;
        inert?: boolean;
        parentNode?: unknown;
        getAttribute?(name: string): string | null;
      };
      if (node.hidden || node.inert) return false;
      if (typeof node.getAttribute === "function") {
        if (node.getAttribute("hidden") !== null) return false;
        if (node.getAttribute("aria-hidden") === "true") return false;
        if (node.getAttribute("inert") !== null) return false;
      }
      cur = node.parentNode ?? null;
    }
  }
  if (win && typeof win.getComputedStyle === "function") {
    const style = win.getComputedStyle(iframe);
    if (style.display === "none" || style.visibility === "hidden" || style.visibility === "collapse") {
      return false;
    }
  }
  if (typeof iframe.getClientRects === "function" && iframe.getClientRects().length === 0) {
    return false;
  }
  return true;
}

function copyStateSnapshot(msg: MiniFrameStateSnapshot): MiniFrameStateSnapshot {
  const out: MiniFrameStateSnapshot = {
    active: msg.active,
    running: msg.running,
    connected: msg.connected,
    reconnecting: msg.reconnecting,
  };
  if (msg.phase !== undefined) out.phase = msg.phase;
  if (msg.status !== undefined) out.status = msg.status;
  if (msg.process !== undefined) out.process = msg.process;
  if (msg.turnStartedAt !== undefined) out.turnStartedAt = msg.turnStartedAt;
  if (msg.contextPct !== undefined) out.contextPct = msg.contextPct;
  if (msg.contextLabel !== undefined) out.contextLabel = msg.contextLabel;
  if (msg.contextTone !== undefined) out.contextTone = msg.contextTone;
  if (msg.contextTip !== undefined) out.contextTip = msg.contextTip;
  if (msg.contextKnown !== undefined) out.contextKnown = msg.contextKnown;
  if (msg.error !== undefined) out.error = msg.error;
  return out;
}

export function createMiniFrameBridge(options: MiniFrameBridgeOptions): MiniFrameBridgeHandle {
  let currentRid = options.miniRid;
  const initialURL = miniFrameURL(currentRid);
  const doc = options.host.ownerDocument;
  const resolvedWin: MiniFrameWindowLike | undefined =
    options.win ?? (doc?.defaultView as MiniFrameWindowLike | null) ?? (typeof window !== "undefined" ? window : undefined);
  if (!resolvedWin) {
    throw new Error("createMiniFrameBridge requires a browser window");
  }
  const win: MiniFrameWindowLike = resolvedWin;
  const broker = options.broker !== undefined ? options.broker : (win.WsOverlayBroker ?? null);
  const ownsIframe = !options.iframe;
  const iframe = options.iframe ?? doc.createElement("iframe");
  const className = options.className ?? "ws-mini-chat-frame";
  if (ownsIframe && className) {
    iframe.className = className;
  }
  if (options.title !== undefined) {
    iframe.title = options.title;
  } else if (ownsIframe && !iframe.title) {
    iframe.title = "Mini assistant chat";
  }
  iframe.setAttribute("data-ws-overlay-child", "1");
  iframe.setAttribute("data-mini-rid", currentRid);
  iframe.src = initialURL;
  if (iframe.parentNode !== options.host) {
    options.host.appendChild(iframe);
  }
  broker?.registerFrame?.(iframe);

  const controller = new AbortController();
  let destroyed = false;
  let ready = false;
  let lastState: MiniFrameStateSnapshot | null = null;

  const onWindowMessage = (event: MessageEvent): void => {
    if (destroyed) return;
    const msg = validateMiniFrameEvent(event, win.location.origin, iframe.contentWindow, currentRid);
    if (!msg) return;
    if (msg.wsMiniFrame === "shortcut" || msg.wsMiniFrame === "escape") {
      if (options.isActive && !options.isActive()) return;
      if (!isMiniFrameVisible(iframe, win)) return;
    }
    switch (msg.wsMiniFrame) {
      case "ready":
        ready = true;
        lastState = copyStateSnapshot(msg);
        options.onReady?.(msg);
        break;
      case "state":
        lastState = copyStateSnapshot(msg);
        options.onState?.(msg);
        break;
      case "turn-settled":
        options.onTurnSettled?.(msg);
        break;
      case "digest-sent":
        options.onDigestSent?.(msg);
        break;
      case "shortcut":
        options.onShortcut?.(msg);
        break;
      case "escape":
        handleCommandModalEscape({
          broker,
          closePicker: options.closePicker,
          closeModal: options.onEscape ? () => options.onEscape?.(msg) : undefined,
        });
        break;
    }
    options.onMessage?.(msg);
  };

  win.addEventListener("message", onWindowMessage, { signal: controller.signal });

  const onExternalAbort = (): void => {
    destroy();
  };
  if (options.signal) {
    if (options.signal.aborted) {
      destroy();
    } else {
      options.signal.addEventListener("abort", onExternalAbort, { once: true });
    }
  }

  function setMiniRid(nextRid: string): boolean {
    if (destroyed) return false;
    const nextURL = miniFrameURL(nextRid);
    if (nextRid === currentRid && iframe.getAttribute("data-mini-rid") === nextRid) {
      return false;
    }
    // Revoke any broken-out overlay owned by the prior mini frame before navigating.
    broker?.unregisterFrame?.(iframe);
    currentRid = nextRid;
    ready = false;
    lastState = null;
    iframe.setAttribute("data-mini-rid", currentRid);
    iframe.src = nextURL;
    broker?.registerFrame?.(iframe);
    return true;
  }

  function postControl(control: MiniFrameControlInput): boolean {
    if (destroyed) return false;
    const target = iframe.contentWindow;
    if (!target || typeof target.postMessage !== "function") return false;
    const packet = parseMiniFrameControl({ ...control, rid: currentRid });
    if (!packet) return false;
    target.postMessage(packet, win.location.origin);
    return true;
  }

  function pingState(): boolean {
    return postControl({ wsMiniFrame: "ping-state" });
  }

  function focusScroll(opts?: { toBottom?: boolean }): boolean {
    if (opts && opts.toBottom !== undefined) {
      return postControl({ wsMiniFrame: "focus-scroll", toBottom: opts.toBottom });
    }
    return postControl({ wsMiniFrame: "focus-scroll" });
  }

  function syncTheme(theme: MiniFrameTheme, cmTheme?: MiniFrameCmTheme): boolean {
    if (cmTheme !== undefined) {
      return postControl({ wsMiniFrame: "sync-theme", theme, cmTheme });
    }
    return postControl({ wsMiniFrame: "sync-theme", theme });
  }

  function handleEscape(
    closeModalOrDeps?: (() => void) | { closePicker?(): boolean; closeModal?(): void },
  ): EscapeResolution {
    if (typeof closeModalOrDeps === "function") {
      return handleCommandModalEscape({
        broker,
        closePicker: options.closePicker,
        closeModal: closeModalOrDeps,
      });
    }
    return handleCommandModalEscape({
      broker,
      closePicker: closeModalOrDeps?.closePicker ?? options.closePicker,
      closeModal: closeModalOrDeps?.closeModal,
    });
  }

  function destroy(): void {
    if (destroyed) return;
    destroyed = true;
    controller.abort();
    win.removeEventListener("message", onWindowMessage);
    if (options.signal) {
      options.signal.removeEventListener("abort", onExternalAbort);
    }
    broker?.unregisterFrame?.(iframe);
    if (ownsIframe && !options.keepIframeOnDestroy && iframe.parentNode) {
      iframe.parentNode.removeChild(iframe);
    }
  }

  return {
    iframe,
    getMiniRid: () => currentRid,
    isReady: () => ready,
    getLastState: () => (lastState ? copyStateSnapshot(lastState) : null),
    setMiniRid,
    postControl,
    pingState,
    focusScroll,
    syncTheme,
    handleEscape,
    destroy,
  };
}
