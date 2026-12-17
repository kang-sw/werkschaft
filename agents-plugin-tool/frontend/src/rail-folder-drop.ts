// Session rail OS folder drag-and-drop module.
// Runs in forwarder mode inside framed session documents and in drop-zone host
// mode in top-level documents that hold #rail and pass Desktop capability gates.

import { installRailClose } from "./lib/rail-close.ts";
import { mountLabelFolders } from "./lib/rail-label-view.ts";

export const MAX_DROP_PATHS = 100;
export const DROP_REQUEST_TIMEOUT_MS = 20_000;
export const REVEAL_TIMEOUT_MS = 15_000;
export const FRAME_ACTIVE_TTL_MS = 1_000;
export const FRAME_NATIVE_TTL_MS = 30_000;
export const FRAME_DRAGOVER_THROTTLE_MS = 250;
export const FOLDER_DROP_CAP = "folder-drop.v1";
export const DROP_ENDPOINT = "/rail/workspaces/drop";
export const OVERLAY_ID = "rail-drop-overlay";

const SVG_NS = "http://www.w3.org/2000/svg";
const MAX_TOAST_DETAIL_LINES = 6;

export type Translate = (key: string, ...args: (string | number)[]) => string;

export interface Clock {
  now: () => number;
  setTimeout: (fn: () => void, ms: number) => unknown;
  clearTimeout: (handle: unknown) => void;
}

export interface WorkspaceDropItem {
  path: string;
  ok: boolean;
  result: string;
  root: string;
  repo: boolean;
  worktree: string;
  admitted: boolean;
  pooled: boolean;
  refusal: string;
  message: string;
}

export interface WorkspaceDropReveal {
  root: string;
  worktree: string;
}

export interface WorkspaceDropReply {
  items: WorkspaceDropItem[];
  summary: string;
  reveal?: WorkspaceDropReveal;
}

export interface RailDropHostUnframed {
  framed: false;
  openDrawer: () => void;
  isWide: () => boolean;
  isIdeCollapsed: () => boolean;
  expandIdeRail: () => void;
  showToast: (lines: string[], ok: boolean) => void;
  onAfterSwap: (fn: ((railRegion: Element) => void) | null) => void;
  revealRow: (el: Element) => void;
}

export interface RailDropHostFramed {
  framed: true;
  postFrameDrag: (active: boolean, native: boolean) => void;
}

export type RailDropHost = RailDropHostUnframed | RailDropHostFramed;

export interface RailFolderDropBridge {
  onFrameDrag: (active: boolean, native: boolean) => void;
  onFrameReset: () => void;
}

export interface FilesDndLike {
  nativePaths?: () => string[] | null;
  onNativeChange?: (fn: (active: boolean) => void) => () => void;
}

export interface DesktopCapsLike {
  has?: (feature: string) => boolean;
}

export interface FolderDropPreloadLike {
  pathFor?: (file: File) => string;
}

export interface DragTransferItemLike {
  kind: string;
  type: string;
  getAsFile?: () => File | null;
}

export interface DragTransferLike {
  types?: ArrayLike<string> | null;
  items?: ArrayLike<DragTransferItemLike> | null;
  files?: ArrayLike<File> | null;
  dropEffect?: string;
}

export interface CollectedDropPaths {
  paths: string[];
  skipped: number;
}

export interface PendingRevealTarget {
  root: string;
  worktree: string;
}

export interface PendingRevealController {
  set: (target: PendingRevealTarget) => void;
  clear: () => void;
  current: () => PendingRevealTarget | null;
  tryReveal: (railRoot: ParentNode | null, revealRow: (el: Element) => void) => boolean;
  dispose: () => void;
}

export interface FrameDragState {
  onFrameDrag: (active: boolean, native: boolean) => void;
  onFrameReset: () => void;
  clearActive: () => void;
  isActive: () => boolean;
  isNative: () => boolean;
  dispose: () => void;
}

export interface MountOptions {
  clock?: Clock;
  fetch?: typeof globalThis.fetch;
  t?: Translate;
}

declare global {
  interface Window {
    wsT: (key: string, ...args: (string | number)[]) => string;
    WsRailDropHost?: RailDropHost;
    WsRailFolderDrop?: RailFolderDropBridge;
    WsDesktopCaps?: DesktopCapsLike;
    werkschaftFolderDrop?: FolderDropPreloadLike;
    WsFilesDnd?: FilesDndLike;
  }
}

function defaultClock(): Clock {
  return {
    now: () => Date.now(),
    setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
    clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
  };
}

function defaultTranslate(win: Window): Translate {
  return (key, ...args) => {
    if (typeof win.wsT === "function") return win.wsT(key, ...args);
    return key;
  };
}

export function isEligibleFolderDrag(
  dt: DragTransferLike | null | undefined,
  nativeActive: boolean,
): boolean {
  if (nativeActive || !dt || !dt.types) return false;
  if (!Array.from(dt.types).includes("Files")) return false;
  const items = dt.items;
  if (!items || items.length === 0) return false;
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (item && item.kind === "file" && item.type === "") return true;
  }
  return false;
}

export function collectDropPaths(
  dt: DragTransferLike | null | undefined,
  pathFor: (file: File) => string,
  maxPaths: number = MAX_DROP_PATHS,
): CollectedDropPaths {
  if (!dt) return { paths: [], skipped: 0 };
  const files: File[] = [];
  if (dt.items && dt.items.length > 0) {
    for (let i = 0; i < dt.items.length; i++) {
      const item = dt.items[i];
      if (!item || item.kind !== "file") continue;
      const file = typeof item.getAsFile === "function" ? item.getAsFile() : null;
      if (file) files.push(file);
    }
  }
  if (files.length === 0 && dt.files && dt.files.length > 0) {
    for (let i = 0; i < dt.files.length; i++) {
      const file = dt.files[i];
      if (file) files.push(file);
    }
  }
  const limit = Math.max(0, maxPaths);
  const paths: string[] = [];
  let skipped = 0;
  for (const file of files) {
    let resolved = "";
    try {
      const raw = pathFor(file);
      if (typeof raw === "string") resolved = raw;
    } catch {
      resolved = "";
    }
    if (!resolved) continue;
    if (paths.length < limit) {
      paths.push(resolved);
    } else {
      skipped++;
    }
  }
  return { paths, skipped };
}

export function normalizeRailPath(raw: string): string {
  let normalized = raw.replace(/\\/g, "/");
  while (normalized.length > 1 && normalized.endsWith("/")) {
    if (/^[a-zA-Z]:\/$/.test(normalized)) break;
    normalized = normalized.slice(0, -1);
  }
  return normalized.toLowerCase();
}

export function matchRailPath(
  candidate: string | null | undefined,
  target: string,
): "exact" | "normalized" | null {
  if (!candidate || !target) return null;
  if (candidate === target) return "exact";
  if (normalizeRailPath(candidate) === normalizeRailPath(target)) return "normalized";
  return null;
}

function findMatchingElement(
  elements: Iterable<Element>,
  attr: string,
  target: string,
  predicate?: (el: Element) => boolean,
): Element | null {
  if (!target) return null;
  let fallback: Element | null = null;
  for (const el of elements) {
    if (predicate && !predicate(el)) continue;
    const kind = matchRailPath(el.getAttribute(attr), target);
    if (kind === "exact") return el;
    if (kind === "normalized" && !fallback) fallback = el;
  }
  return fallback;
}

function isAdmittedWorktreeRow(el: Element): boolean {
  const admission = el.getAttribute("data-admission");
  if (admission !== null && admission !== "") return false;
  if (el.classList && el.classList.contains("d-pend")) return false;
  return true;
}

export function createPendingRevealController(options: {
  clock?: Clock;
  timeoutMs?: number;
} = {}): PendingRevealController {
  const clock = options.clock ?? defaultClock();
  const timeoutMs = options.timeoutMs ?? REVEAL_TIMEOUT_MS;
  let pending: (PendingRevealTarget & { expiresAt: number }) | null = null;
  let timer: unknown = null;

  const clearTimer = (): void => {
    if (timer !== null) {
      clock.clearTimeout(timer);
      timer = null;
    }
  };

  const clear = (): void => {
    clearTimer();
    pending = null;
  };

  const set = (target: PendingRevealTarget): void => {
    clear();
    if (!target.root) return;
    pending = {
      root: target.root,
      worktree: target.worktree || "",
      expiresAt: clock.now() + timeoutMs,
    };
    timer = clock.setTimeout(() => {
      timer = null;
      pending = null;
    }, timeoutMs);
  };

  const current = (): PendingRevealTarget | null => {
    if (!pending) return null;
    if (clock.now() >= pending.expiresAt) {
      clear();
      return null;
    }
    return { root: pending.root, worktree: pending.worktree };
  };

  const tryReveal = (
    railRoot: ParentNode | null,
    revealRow: (el: Element) => void,
  ): boolean => {
    if (!pending || !railRoot) return false;
    if (clock.now() >= pending.expiresAt) {
      clear();
      return false;
    }
    const wsRows = Array.from(railRoot.querySelectorAll(".rws[data-ws]"));
    const wsEl = findMatchingElement(wsRows, "data-ws", pending.root);

    if (pending.worktree) {
      let wtEl: Element | null = null;
      if (wsEl) {
        const scopedRows = Array.from(wsEl.querySelectorAll(".rwt[data-g]"));
        wtEl = findMatchingElement(scopedRows, "data-g", pending.worktree, isAdmittedWorktreeRow);
      }
      if (!wtEl) {
        const allWtRows = Array.from(railRoot.querySelectorAll(".rwt[data-g]"));
        wtEl = findMatchingElement(allWtRows, "data-g", pending.worktree, isAdmittedWorktreeRow);
      }
      if (!wtEl) return false;
      clear();
      revealRow(wtEl);
      return true;
    }

    if (!wsEl) return false;
    clear();
    revealRow(wsEl);
    return true;
  };

  return { set, clear, current, tryReveal, dispose: clear };
}

export function createFrameDragState(options: {
  clock?: Clock;
  activeTtlMs?: number;
  nativeTtlMs?: number;
  onChange?: () => void;
} = {}): FrameDragState {
  const clock = options.clock ?? defaultClock();
  const activeTtlMs = options.activeTtlMs ?? FRAME_ACTIVE_TTL_MS;
  const nativeTtlMs = options.nativeTtlMs ?? FRAME_NATIVE_TTL_MS;
  const onChange = options.onChange;

  let active = false;
  let native = false;
  let activeTimer: unknown = null;
  let nativeTimer: unknown = null;

  const clearActiveTimer = (): void => {
    if (activeTimer !== null) {
      clock.clearTimeout(activeTimer);
      activeTimer = null;
    }
  };

  const clearNativeTimer = (): void => {
    if (nativeTimer !== null) {
      clock.clearTimeout(nativeTimer);
      nativeTimer = null;
    }
  };

  const onFrameDrag = (nextActive: boolean, nextNative: boolean): void => {
    const prevVisible = active && !native;
    const prevNative = native;

    clearActiveTimer();
    active = Boolean(nextActive);
    if (active) {
      activeTimer = clock.setTimeout(() => {
        activeTimer = null;
        if (!active) return;
        active = false;
        onChange?.();
      }, activeTtlMs);
    }

    clearNativeTimer();
    native = Boolean(nextNative);
    if (native) {
      nativeTimer = clock.setTimeout(() => {
        nativeTimer = null;
        if (!native) return;
        native = false;
        onChange?.();
      }, nativeTtlMs);
    }

    const nextVisible = active && !native;
    if (prevVisible !== nextVisible || prevNative !== native) {
      onChange?.();
    }
  };

  const clearActive = (): void => {
    const prevVisible = active && !native;
    clearActiveTimer();
    active = false;
    if (prevVisible) onChange?.();
  };

  const onFrameReset = (): void => {
    const changed = active || native;
    clearActiveTimer();
    clearNativeTimer();
    active = false;
    native = false;
    if (changed) onChange?.();
  };

  const dispose = (): void => {
    clearActiveTimer();
    clearNativeTimer();
    active = false;
    native = false;
  };

  return {
    onFrameDrag,
    onFrameReset,
    clearActive,
    isActive: () => active && !native,
    isNative: () => native,
    dispose,
  };
}

function folderBasename(rawPath: string): string {
  const cleaned = rawPath.replace(/\\/g, "/").replace(/\/+$/, "");
  if (!cleaned) return "";
  const idx = cleaned.lastIndexOf("/");
  return idx >= 0 ? cleaned.slice(idx + 1) : cleaned;
}

export function buildDropToast(
  reply: WorkspaceDropReply,
  skipped: number,
  t: Translate,
): { lines: string[]; ok: boolean } {
  const lines: string[] = [];
  if (reply.summary) lines.push(reply.summary);
  if (skipped > 0) lines.push(t("js.rail.drop.skipped", skipped));

  const items = Array.isArray(reply.items) ? reply.items : [];
  const multi = items.length > 1;
  const seenDetails = new Set<string>();
  let detailCount = 0;

  for (const item of items) {
    const noteworthy = !item.ok || item.pooled || Boolean(item.worktree);
    if (!noteworthy || !item.message) continue;
    let line = item.message;
    if (multi && item.path) {
      const base = folderBasename(item.path);
      if (base && !line.includes(base)) {
        line = `${base}: ${line}`;
      }
    }
    if (seenDetails.has(line)) continue;
    seenDetails.add(line);
    if (detailCount < MAX_TOAST_DETAIL_LINES) {
      lines.push(line);
      detailCount++;
    }
  }

  const anyRefusedOrFailed = items.some(
    (item) => !item.ok || (Boolean(item.worktree) && !item.admitted && !item.pooled),
  );
  const anySucceeded = items.some((item) => item.ok);
  const ok = anySucceeded && !anyRefusedOrFailed && skipped === 0;
  return { lines, ok };
}

function createDropOverlay(doc: Document, labelText: string): HTMLDivElement {
  const overlay = doc.createElement("div");
  overlay.id = OVERLAY_ID;
  overlay.className = "rail-drop-overlay";
  overlay.setAttribute("role", "presentation");
  overlay.setAttribute("aria-hidden", "true");
  overlay.hidden = true;

  const card = doc.createElement("div");
  card.className = "rail-drop-card";

  const iconWrap = doc.createElement("span");
  iconWrap.className = "rail-drop-icon";
  iconWrap.setAttribute("aria-hidden", "true");

  if (typeof doc.createElementNS === "function") {
    const svg = doc.createElementNS(SVG_NS, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.8");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    svg.setAttribute("aria-hidden", "true");
    for (const d of [
      "M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z",
      "M12 10v6",
      "m9.5 13.5 2.5 2.5 2.5-2.5",
    ]) {
      const pathEl = doc.createElementNS(SVG_NS, "path");
      pathEl.setAttribute("d", d);
      svg.appendChild(pathEl);
    }
    iconWrap.appendChild(svg);
  }

  const label = doc.createElement("span");
  label.className = "rail-drop-label";
  label.textContent = labelText;

  card.appendChild(iconWrap);
  card.appendChild(label);
  overlay.appendChild(card);
  return overlay;
}

function mountForwarder(
  doc: Document,
  win: Window,
  host: RailDropHostFramed,
  clock: Clock,
): () => void {
  const isLocalNative = (): boolean => Boolean(win.WsFilesDnd?.nativePaths?.());

  let localNative = isLocalNative();
  let active = false;
  let dragDepth = 0;
  let lastPostAt = 0;

  const post = (nextActive: boolean, force: boolean): void => {
    const now = clock.now();
    if (
      force ||
      nextActive !== active ||
      (nextActive && now - lastPostAt >= FRAME_DRAGOVER_THROTTLE_MS)
    ) {
      active = nextActive;
      lastPostAt = now;
      host.postFrameDrag(active, localNative);
    }
  };

  const unsubNative =
    typeof win.WsFilesDnd?.onNativeChange === "function"
      ? win.WsFilesDnd.onNativeChange((nativeNow) => {
          localNative = Boolean(nativeNow);
          if (localNative) {
            dragDepth = 0;
            active = false;
          }
          lastPostAt = clock.now();
          host.postFrameDrag(active, localNative);
        })
      : () => {};

  const onDragEnter = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (isEligibleFolderDrag(de.dataTransfer, localNative)) {
      dragDepth++;
      post(true, !active);
    } else if (active) {
      dragDepth = 0;
      post(false, true);
    }
  };

  const onDragOver = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (isEligibleFolderDrag(de.dataTransfer, localNative)) {
      if (dragDepth === 0) dragDepth = 1;
      post(true, !active);
    } else if (active) {
      dragDepth = 0;
      post(false, true);
    }
  };

  const onDragLeave = (e: Event): void => {
    const de = e as DragEvent;
    if (dragDepth > 0) dragDepth--;
    const related = de.relatedTarget as Node | null | undefined;
    const leftDoc =
      related == null ||
      !doc.documentElement ||
      (typeof doc.documentElement.contains === "function" && !doc.documentElement.contains(related)) ||
      dragDepth <= 0;
    if (leftDoc) {
      dragDepth = 0;
      if (active) post(false, true);
    }
  };

  const onEnd = (): void => {
    dragDepth = 0;
    if (active) post(false, true);
  };

  doc.addEventListener("dragenter", onDragEnter);
  doc.addEventListener("dragover", onDragOver);
  doc.addEventListener("dragleave", onDragLeave);
  doc.addEventListener("drop", onEnd);
  doc.addEventListener("dragend", onEnd);
  win.addEventListener("blur", onEnd);

  return () => {
    unsubNative();
    doc.removeEventListener("dragenter", onDragEnter);
    doc.removeEventListener("dragover", onDragOver);
    doc.removeEventListener("dragleave", onDragLeave);
    doc.removeEventListener("drop", onEnd);
    doc.removeEventListener("dragend", onEnd);
    win.removeEventListener("blur", onEnd);
  };
}

function mountHost(
  doc: Document,
  win: Window,
  host: RailDropHostUnframed,
  clock: Clock,
  fetchImpl: typeof globalThis.fetch,
  t: Translate,
): () => void {
  if (win.WsDesktopCaps?.has?.(FOLDER_DROP_CAP) !== true) return () => {};
  const pathFor = win.werkschaftFolderDrop?.pathFor;
  if (typeof pathFor !== "function") return () => {};
  if (!doc.documentElement?.hasAttribute("data-sysopen")) return () => {};
  const railEl = doc.getElementById("rail");
  if (!railEl) return () => {};

  const railBtn = doc.getElementById("railbtn");
  const overlay = createDropOverlay(doc, t("js.rail.drop.here"));
  railEl.appendChild(overlay);

  const pendingReveal = createPendingRevealController({ clock });
  host.onAfterSwap((railRegion) => {
    pendingReveal.tryReveal(railRegion, host.revealRow);
  });

  const isLocalNative = (): boolean => Boolean(win.WsFilesDnd?.nativePaths?.());

  let localNative = isLocalNative();
  let localActive = false;
  let localDepth = 0;
  let railDepth = 0;
  let overRail = false;

  const isAnyNativeActive = (): boolean => localNative || isLocalNative() || frameState.isNative();

  const syncOverlay = (): void => {
    const visible = !isAnyNativeActive() && (localActive || frameState.isActive());
    overlay.hidden = !visible;
    if (visible) {
      overlay.setAttribute("data-active", "1");
      if (overRail) overlay.setAttribute("data-over", "1");
      else overlay.removeAttribute("data-over");
    } else {
      overlay.removeAttribute("data-active");
      overlay.removeAttribute("data-over");
    }
  };

  const frameState = createFrameDragState({
    clock,
    onChange: () => {
      if (frameState.isNative()) {
        localActive = false;
        localDepth = 0;
        railDepth = 0;
        overRail = false;
      }
      syncOverlay();
    },
  });

  const bridge: RailFolderDropBridge = {
    onFrameDrag: (active, native) => frameState.onFrameDrag(active, native),
    onFrameReset: () => frameState.onFrameReset(),
  };
  win.WsRailFolderDrop = bridge;

  const unsubNative =
    typeof win.WsFilesDnd?.onNativeChange === "function"
      ? win.WsFilesDnd.onNativeChange((nativeNow) => {
          localNative = Boolean(nativeNow);
          if (localNative) {
            localActive = false;
            localDepth = 0;
            railDepth = 0;
            overRail = false;
          }
          syncOverlay();
        })
      : () => {};

  const resetDragVisuals = (): void => {
    localActive = false;
    localDepth = 0;
    railDepth = 0;
    overRail = false;
    frameState.clearActive();
    syncOverlay();
  };

  const submitDrop = async (paths: string[], skipped: number): Promise<void> => {
    const controller = typeof AbortController === "function" ? new AbortController() : null;
    const timeoutHandle = clock.setTimeout(() => {
      controller?.abort();
    }, DROP_REQUEST_TIMEOUT_MS);

    try {
      const response = await fetchImpl(DROP_ENDPOINT, {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ paths }),
        signal: controller ? controller.signal : undefined,
      });

      const rawText = await response.text();
      let parsed: unknown = null;
      if (rawText) {
        try {
          parsed = JSON.parse(rawText);
        } catch {
          parsed = null;
        }
      }

      if (!response.ok) {
        const errText =
          parsed &&
          typeof parsed === "object" &&
          "error" in parsed &&
          typeof (parsed as { error?: unknown }).error === "string" &&
          (parsed as { error: string }).error
            ? (parsed as { error: string }).error
            : t("js.rail.drop.unreachable");
        const lines = [errText];
        if (skipped > 0) lines.push(t("js.rail.drop.skipped", skipped));
        host.showToast(lines, false);
        return;
      }

      if (!parsed || typeof parsed !== "object") {
        host.showToast([t("js.rail.drop.unreachable")], false);
        return;
      }

      const reply = parsed as WorkspaceDropReply;
      const toast = buildDropToast(reply, skipped, t);
      if (toast.lines.length > 0) {
        host.showToast(toast.lines, toast.ok);
      }

      if (reply.reveal && reply.reveal.root) {
        pendingReveal.set({
          root: reply.reveal.root,
          worktree: reply.reveal.worktree || "",
        });
        const railRegion = doc.getElementById("r-rail");
        if (railRegion) {
          pendingReveal.tryReveal(railRegion, host.revealRow);
        }
      }
    } catch {
      host.showToast([t("js.rail.drop.unreachable")], false);
    } finally {
      clock.clearTimeout(timeoutHandle);
    }
  };

  const onDocDragEnter = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (isEligibleFolderDrag(de.dataTransfer, isAnyNativeActive())) {
      localDepth++;
      localActive = true;
      syncOverlay();
    } else if (localActive) {
      localDepth = 0;
      localActive = false;
      overRail = false;
      syncOverlay();
    }
  };

  const onDocDragOver = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (isEligibleFolderDrag(de.dataTransfer, isAnyNativeActive())) {
      if (!localActive) {
        localDepth = Math.max(1, localDepth);
        localActive = true;
        syncOverlay();
      }
    } else if (localActive) {
      localDepth = 0;
      localActive = false;
      overRail = false;
      syncOverlay();
    }
  };

  const onDocDragLeave = (e: Event): void => {
    const de = e as DragEvent;
    if (localDepth > 0) localDepth--;
    const related = de.relatedTarget as Node | null | undefined;
    const leftDoc =
      related == null ||
      !doc.documentElement ||
      (typeof doc.documentElement.contains === "function" && !doc.documentElement.contains(related)) ||
      localDepth <= 0;
    if (leftDoc) {
      localDepth = 0;
      localActive = false;
      railDepth = 0;
      overRail = false;
      syncOverlay();
    }
  };

  const onRailDragEnter = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (!isEligibleFolderDrag(de.dataTransfer, isAnyNativeActive())) {
      if (overRail) {
        overRail = false;
        syncOverlay();
      }
      return;
    }
    de.preventDefault();
    if (de.dataTransfer) {
      try {
        de.dataTransfer.dropEffect = "copy";
      } catch {
        // Synthetic DataTransfer objects may restrict dropEffect assignment.
      }
    }
    railDepth++;
    overRail = true;
    localActive = true;
    syncOverlay();
  };

  const onRailDragOver = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (!isEligibleFolderDrag(de.dataTransfer, isAnyNativeActive())) {
      if (overRail) {
        overRail = false;
        syncOverlay();
      }
      return;
    }
    de.preventDefault();
    if (de.dataTransfer) {
      try {
        de.dataTransfer.dropEffect = "copy";
      } catch {
        // Synthetic DataTransfer objects may restrict dropEffect assignment.
      }
    }
    if (!overRail || !localActive) {
      overRail = true;
      localActive = true;
      syncOverlay();
    }
  };

  const onRailDragLeave = (e: Event): void => {
    const de = e as DragEvent;
    if (railDepth > 0) railDepth--;
    const related = de.relatedTarget as Node | null | undefined;
    const leftRail =
      related == null ||
      (typeof railEl.contains === "function" && !railEl.contains(related)) ||
      railDepth <= 0;
    if (leftRail) {
      railDepth = 0;
      overRail = false;
      syncOverlay();
    }
  };

  const onRailDrop = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (!isEligibleFolderDrag(de.dataTransfer, isAnyNativeActive())) {
      return;
    }
    de.preventDefault();
    de.stopPropagation();
    resetDragVisuals();

    const { paths, skipped } = collectDropPaths(de.dataTransfer, pathFor, MAX_DROP_PATHS);
    if (paths.length === 0) return;
    void submitDrop(paths, skipped);
  };

  const onRailBtnDrag = (e: Event): void => {
    const de = e as DragEvent;
    localNative = isLocalNative();
    if (!isEligibleFolderDrag(de.dataTransfer, isAnyNativeActive())) return;
    de.preventDefault();
    if (!host.isWide()) {
      host.openDrawer();
    } else if (host.isIdeCollapsed()) {
      host.expandIdeRail();
    }
  };

  doc.addEventListener("dragenter", onDocDragEnter);
  doc.addEventListener("dragover", onDocDragOver);
  doc.addEventListener("dragleave", onDocDragLeave);
  doc.addEventListener("drop", resetDragVisuals);
  doc.addEventListener("dragend", resetDragVisuals);
  win.addEventListener("blur", resetDragVisuals);

  railEl.addEventListener("dragenter", onRailDragEnter);
  railEl.addEventListener("dragover", onRailDragOver);
  railEl.addEventListener("dragleave", onRailDragLeave);
  railEl.addEventListener("drop", onRailDrop);

  if (railBtn) {
    railBtn.addEventListener("dragenter", onRailBtnDrag);
    railBtn.addEventListener("dragover", onRailBtnDrag);
  }

  return () => {
    unsubNative();
    frameState.dispose();
    pendingReveal.dispose();
    host.onAfterSwap(null);
    if (win.WsRailFolderDrop === bridge) {
      delete win.WsRailFolderDrop;
    }
    doc.removeEventListener("dragenter", onDocDragEnter);
    doc.removeEventListener("dragover", onDocDragOver);
    doc.removeEventListener("dragleave", onDocDragLeave);
    doc.removeEventListener("drop", resetDragVisuals);
    doc.removeEventListener("dragend", resetDragVisuals);
    win.removeEventListener("blur", resetDragVisuals);
    railEl.removeEventListener("dragenter", onRailDragEnter);
    railEl.removeEventListener("dragover", onRailDragOver);
    railEl.removeEventListener("dragleave", onRailDragLeave);
    railEl.removeEventListener("drop", onRailDrop);
    if (railBtn) {
      railBtn.removeEventListener("dragenter", onRailBtnDrag);
      railBtn.removeEventListener("dragover", onRailBtnDrag);
    }
    overlay.remove();
  };
}

const mounted = new WeakMap<Document, () => void>();

export function mount(
  doc: Document,
  win: Window,
  options: MountOptions = {},
): () => void {
  const existing = mounted.get(doc);
  if (existing) return existing;

  const host = win.WsRailDropHost;
  if (!host) return () => {};

  const clock = options.clock ?? defaultClock();
  const cleanup = host.framed
    ? mountForwarder(doc, win, host, clock)
    : mountHost(
        doc,
        win,
        host,
        clock,
        options.fetch ?? ((...args) => win.fetch(...args)),
        options.t ?? defaultTranslate(win),
      );

  const destroy = (): void => {
    if (mounted.get(doc) === destroy) {
      mounted.delete(doc);
    }
    cleanup();
  };
  mounted.set(doc, destroy);
  return destroy;
}

if (typeof document !== "undefined" && typeof window !== "undefined") {
  installRailClose(window);
  mountLabelFolders(document, window);
  mount(document, window);
}
