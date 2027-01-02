// Overflow-only bottom fade gating for conversation whiteboard panel previews
// (.wbupdate-panel-body). Strictly follows Read -> Compute -> Write through
// LayoutScheduler: MutationObserver and ResizeObserver callbacks only enqueue
// dirty elements, readPhase alone reads scrollHeight/clientHeight (with a 1px
// subpixel rounding tolerance), and writePhase alone toggles data-overflow="1".
// Zero work runs while document.hidden is true, and detached nodes are
// unobserved and dropped immediately.

import { getDocumentMutationHub } from "./document-mutation-hub.ts";
import type { DocumentMutationHub } from "./document-mutation-hub.ts";
import { layoutSchedulerFor } from "./layout-scheduler.ts";
import type { LayoutScheduler } from "./layout-scheduler.ts";

export const OWNER = "wbupdate-preview-overflow";
export const READ_KEY = "measure";
export const WRITE_KEY = "apply";
export const BODY_SELECTOR = ".wbupdate-panel-body";
export const OVERFLOW_ATTR = "data-overflow";
export const OVERFLOW_TOLERANCE_PX = 1;

export interface ResizeObserverEntryLike {
  readonly target: Element;
}

export interface ResizeObserverLike {
  observe(target: Element): void;
  unobserve(target: Element): void;
  disconnect(): void;
}

export type ResizeObserverCtor = new (
  callback: (entries: readonly ResizeObserverEntryLike[]) => void,
) => ResizeObserverLike;

export interface MountOptions {
  readonly window?: Window | null;
  readonly scheduler?: LayoutScheduler | null;
  readonly mutationHub?: DocumentMutationHub | null;
  readonly ResizeObserver?: ResizeObserverCtor | null;
  readonly root?: Element | null;
}

const ELEMENT_NODE = 1;

/** True when rendered content exceeds the clamped height beyond subpixel rounding. */
export function isOverflowing(scrollHeight: number, clientHeight: number): boolean {
  return scrollHeight > clientHeight + OVERFLOW_TOLERANCE_PX;
}

function isElementNode(node: Node | null | undefined): node is HTMLElement {
  return Boolean(node && node.nodeType === ELEMENT_NODE);
}

function isPreviewBody(node: Node): node is HTMLElement {
  if (!isElementNode(node)) return false;
  return typeof node.matches === "function" && node.matches(BODY_SELECTOR);
}

function collectPreviewBodies(node: Node | null | undefined): HTMLElement[] {
  if (!isElementNode(node)) return [];
  const out: HTMLElement[] = [];
  if (typeof node.matches === "function" && node.matches(BODY_SELECTOR)) out.push(node);
  if (typeof node.querySelectorAll === "function") {
    const found = node.querySelectorAll<HTMLElement>(BODY_SELECTOR);
    for (let i = 0; i < found.length; i++) {
      const el = found[i];
      if (el) out.push(el);
    }
  }
  return out;
}

function closestPreviewBody(node: Node | null | undefined): HTMLElement | null {
  if (!node) return null;
  const el = isElementNode(node)
    ? node
    : ((node as { parentElement?: HTMLElement | null }).parentElement ?? null);
  if (!el || typeof el.closest !== "function") return null;
  return el.closest<HTMLElement>(BODY_SELECTOR);
}

function resolveRoot(doc: Document, override: Element | null | undefined): Element | null {
  if (override !== undefined) return override;
  if (typeof doc.getElementById !== "function") return null;
  return doc.getElementById("r-entries") ?? doc.getElementById("convo") ?? null;
}

function resolveResizeObserverCtor(
  win: Window | null,
  override: ResizeObserverCtor | null | undefined,
): ResizeObserverCtor | null {
  if (override !== undefined) return override;
  const fromWin = win ? (win as unknown as { ResizeObserver?: unknown }).ResizeObserver : undefined;
  if (typeof fromWin === "function") return fromWin as ResizeObserverCtor;
  return typeof ResizeObserver === "function" ? ResizeObserver : null;
}

const mounted = new WeakMap<Document, () => void>();

/**
 * Mount overflow-only fade gating on `doc` and return a teardown handle.
 * Re-mounting the same document reuses the existing handle.
 */
export function mount(doc: Document, opts?: MountOptions): () => void {
  const existing = mounted.get(doc);
  if (existing) return existing;

  // Scope observation strictly to the conversation entries container (#r-entries,
  // falling back to #convo) so worktree/non-conversation pages pay zero cost.
  const root = resolveRoot(doc, opts?.root);
  if (!root) return () => {};

  const win = opts?.window !== undefined
    ? opts.window
    : (doc.defaultView ?? (typeof window !== "undefined" ? window : null));
  const scheduler = opts?.scheduler !== undefined
    ? opts.scheduler
    : (win ? layoutSchedulerFor(win) : null);
  if (!scheduler) return () => {};

  const hub = opts?.mutationHub !== undefined
    ? opts.mutationHub
    : (win ? getDocumentMutationHub(win) : null);
  const ROCtor = resolveResizeObserverCtor(win, opts?.ResizeObserver);

  const observed = new Set<HTMLElement>();
  const dirty = new Set<HTMLElement>();
  const pendingWrites = new Map<HTMLElement, boolean>();
  let destroyed = false;
  let measureQueued = false;
  let writeQueued = false;
  let needsRescan = false;

  const unobserveBody = (el: HTMLElement): void => {
    if (observed.delete(el)) ro?.unobserve(el);
    dirty.delete(el);
    pendingWrites.delete(el);
  };

  const observeBody = (el: HTMLElement): void => {
    if (!el.isConnected) return;
    if (!observed.has(el)) {
      observed.add(el);
      ro?.observe(el);
    }
    dirty.add(el);
  };

  const runWrite = (): void => {
    writeQueued = false;
    if (destroyed || doc.hidden) return;
    if (pendingWrites.size === 0) return;
    const batch = Array.from(pendingWrites.entries());
    pendingWrites.clear();
    for (const [el, overflow] of batch) {
      if (!el.isConnected) {
        unobserveBody(el);
        continue;
      }
      if (overflow) el.setAttribute(OVERFLOW_ATTR, "1");
      else el.removeAttribute(OVERFLOW_ATTR);
    }
  };

  const scheduleWrite = (): void => {
    if (destroyed || doc.hidden || pendingWrites.size === 0 || writeQueued) return;
    writeQueued = true;
    const ticket = scheduler.writePhase(runWrite, { owner: OWNER, key: WRITE_KEY });
    if (!ticket.queued) writeQueued = false;
  };

  const runRead = (): void => {
    measureQueued = false;
    if (destroyed || doc.hidden) return;
    if (dirty.size === 0) return;
    const batch = Array.from(dirty);
    dirty.clear();
    for (const el of batch) {
      if (!el.isConnected) {
        unobserveBody(el);
        continue;
      }
      const overflow = isOverflowing(el.scrollHeight, el.clientHeight);
      const current = el.getAttribute(OVERFLOW_ATTR) === "1";
      if (overflow !== current) pendingWrites.set(el, overflow);
      else pendingWrites.delete(el);
    }
    scheduleWrite();
  };

  const scheduleMeasure = (): void => {
    if (destroyed || doc.hidden || dirty.size === 0 || measureQueued) return;
    measureQueued = true;
    const ticket = scheduler.readPhase(runRead, { owner: OWNER, key: READ_KEY });
    if (!ticket.queued) measureQueued = false;
  };

  const ro: ResizeObserverLike | null = ROCtor
    ? new ROCtor(entries => {
        if (destroyed) return;
        for (let i = 0; i < entries.length; i++) {
          const entry = entries[i];
          const el = entry?.target as HTMLElement | undefined;
          if (!el) continue;
          if (!el.isConnected) {
            unobserveBody(el);
            continue;
          }
          if (observed.has(el)) dirty.add(el);
        }
        scheduleMeasure();
      })
    : null;

  const reconcile = (): void => {
    const present = new Set<HTMLElement>();
    if (isPreviewBody(root)) present.add(root);
    if (typeof root.querySelectorAll === "function") {
      const found = root.querySelectorAll<HTMLElement>(BODY_SELECTOR);
      for (let i = 0; i < found.length; i++) {
        const el = found[i];
        if (el) present.add(el);
      }
    }
    for (const el of Array.from(observed)) {
      if (!el.isConnected || !present.has(el)) unobserveBody(el);
    }
    for (const el of present) {
      observeBody(el);
    }
  };

  const unsubscribe = hub
    ? hub.subscribe<Node, MutationRecord>({
        root,
        options: { childList: true, subtree: true },
        callback(records) {
          if (destroyed) return;
          if (doc.hidden) {
            needsRescan = true;
            return;
          }
          for (let i = 0; i < records.length; i++) {
            const record = records[i];
            if (!record || record.type !== "childList") continue;
            const removed = record.removedNodes;
            if (removed) {
              for (let j = 0; j < removed.length; j++) {
                const node = removed[j];
                if (!isElementNode(node)) continue;
                for (const el of collectPreviewBodies(node)) {
                  if (!el.isConnected) unobserveBody(el);
                }
              }
            }
            const added = record.addedNodes;
            if (added) {
              for (let j = 0; j < added.length; j++) {
                const node = added[j];
                if (!isElementNode(node)) continue;
                for (const el of collectPreviewBodies(node)) {
                  observeBody(el);
                }
              }
            }
            const host = closestPreviewBody(record.target);
            if (host) observeBody(host);
          }
          scheduleMeasure();
        },
      })
    : () => {};

  const onVisibilityChange = (): void => {
    if (destroyed || doc.hidden) return;
    if (needsRescan) {
      needsRescan = false;
      reconcile();
    }
    scheduleWrite();
    scheduleMeasure();
  };

  const destroy = (): void => {
    if (destroyed) return;
    destroyed = true;
    ro?.disconnect();
    unsubscribe();
    doc.removeEventListener?.("visibilitychange", onVisibilityChange);
    win?.removeEventListener?.("pagehide", destroy);
    scheduler.cancelOwner(OWNER);
    observed.clear();
    dirty.clear();
    pendingWrites.clear();
    measureQueued = false;
    writeQueued = false;
    needsRescan = false;
    mounted.delete(doc);
  };

  doc.addEventListener?.("visibilitychange", onVisibilityChange);
  win?.addEventListener?.("pagehide", destroy);

  // Initial boot scan: register all existing preview bodies inside the scoped
  // root and schedule one coalesced readPhase measurement.
  if (doc.hidden) {
    needsRescan = true;
  } else {
    reconcile();
    scheduleMeasure();
  }

  mounted.set(doc, destroy);
  return destroy;
}
