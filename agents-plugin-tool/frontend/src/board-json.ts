import {
  assembleBoard as assembleBoardHTML,
  assembleNode,
  assembleTopic as assembleTopicHTML,
  validateTh,
} from "./board-json/assemble.ts";
import {
  appendHTML,
  insertBeforeHTML,
  replaceChildrenHTML,
  replaceNodeHTML,
  type HydrateFn,
} from "./board-json/insert.ts";
import {
  boardOrderSlots,
  panelVersions,
  virtualTopicHeader,
  patchTopicDOM,
  type ConflictInfo,
  type PatchResult,
  type PatchStatus,
  type ReplaceSlotFn,
} from "./board-json/patch.ts";
import { patchBoardShell } from "./board-json/shell.ts";
import {
  CONFLICT_CLASS,
  CONFLICT_DISMISS_CLASS,
  createCompositionTracker,
  defaultIsProtected,
  type CompositionTracker,
  type ConflictKind,
  type IsProtectedFn,
  type TranslateFn,
} from "./board-json/protect.ts";
import {
  boardUpdateFacts,
  createBoardJsonState,
  DEFAULT_UNPROTECTED_MAX_BYTES,
  DEFAULT_UNPROTECTED_MAX_ENTRIES,
  type ApplyDeltaResult,
  type ApplySnapshotResult,
  type BoardJsonCaps,
  type BoardJsonStats,
} from "./board-json/state.ts";
import type {
  BoardJsonDelta,
  BoardJsonSnapshot,
  BoardShellState,
  TopicProjection,
} from "./board-json/types.ts";

export {
  boardUpdateFacts,
  boardOrderSlots,
  panelVersions,
  patchBoardShell,
  assembleNode,
  validateTh,
  appendHTML,
  insertBeforeHTML,
  replaceChildrenHTML,
  replaceNodeHTML,
  CONFLICT_CLASS,
  CONFLICT_DISMISS_CLASS,
  createCompositionTracker,
  defaultIsProtected,
  DEFAULT_UNPROTECTED_MAX_BYTES,
  DEFAULT_UNPROTECTED_MAX_ENTRIES,
};

export type {
  ApplyDeltaResult,
  ApplySnapshotResult,
  BoardJsonCaps,
  BoardJsonDelta,
  BoardJsonSnapshot,
  BoardJsonStats,
  BoardShellState,
  CompositionTracker,
  ConflictInfo,
  ConflictKind,
  HydrateFn,
  IsProtectedFn,
  PatchResult,
  PatchStatus,
  ReplaceSlotFn,
  TopicProjection,
  TranslateFn,
};

/** Bridge for draft owners outside a projected card (popup editors and notes).
 * Read at action time. Only release the exact owner whose draft was copied or
 * explicitly discarded. A changed draft or stale owner must veto release.
 */
export interface BoardDraftOwner {
  text(card: Element): string | null;
  release(card: Element, expected: string | null): boolean;
}

export interface BoardJsonOptions {
  readonly draftOwner?: BoardDraftOwner;
  readonly hydrate?: HydrateFn;
  readonly isProtected?: IsProtectedFn;
  readonly composing?: () => boolean;
  readonly wsT: TranslateFn;
  readonly replaceSlot?: ReplaceSlotFn;
  readonly replacePanelFrame?: (old: Element, incoming: Element) => void;
  readonly caps?: BoardJsonCaps;
  readonly onConflictDismissed?: (topicName: string, key: string, result: PatchResult) => void;
}

export interface BoardJsonController {
  applySnapshot(snapshot: BoardJsonSnapshot): ApplySnapshotResult;
  applyDelta(delta: BoardJsonDelta): ApplyDeltaResult;
  rev(): string | null;
  shell(): BoardShellState | null;
  order(): readonly string[];
  topic(name: string): TopicProjection | undefined;
  applied(name: string): TopicProjection | undefined;
  assembleBoard(): string;
  assembleShell(): string;
  captureTopic(name: string): (() => string) | null;
  assembleTopic(name: string): string | null;
  virtualHeader(section: Element, prev: TopicProjection): Element | null;
  adopt(section: Element): boolean;
  patchTopic(section: Element, name: string): PatchResult;
  forgetApplied(name: string): boolean;
  retryDeferred(sections?: ReadonlyMap<string, Element>): Record<string, PatchResult>;
  stats(): BoardJsonStats;
}

export function createBoardJson(options: BoardJsonOptions): BoardJsonController {
  const state = createBoardJsonState(options.caps);
  const isProtected: IsProtectedFn =
    (el) => defaultIsProtected(el, options.composing) || !!options.isProtected?.(el);

  // The weak handle doubles as an ownership token. Forgetting or replacing a
  // section invalidates even a clipboard operation still awaiting permission.
  const deferredSections = new Map<string, WeakRef<Element>>();

  function conflictActions(name: string, owner: WeakRef<Element>) {
    return {
      isCurrent: (card: Element) =>
        deferredSections.get(name) === owner && !!owner.deref()?.contains(card),
      onDismissConflict(key: string) {
        const section = owner.deref();
        if (!section || deferredSections.get(name) !== owner) return;
        const result = runPatch(section, name, new Set([key]));
        options.onConflictDismissed?.(name, key, result);
      },
    };
  }

  function runPatch(section: Element, name: string, forceKeys?: ReadonlySet<string>): PatchResult {
    const next = state.topic(name);
    const prev = state.applied(name);
    if (!next || !prev) {
      deferredSections.delete(name);
      if (!next) state.forgetApplied(name);
      return { status: "fallback", deferred: [], conflicts: [], inserted: [], mutations: 0 };
    }
    if (
      !deferredSections.has(name) &&
      !forceKeys?.size &&
      prev === next &&
      section.getAttribute("data-th") === next.th
    ) {
      return { status: "patched", deferred: [], conflicts: [], inserted: [], mutations: 0 };
    }

    const tracked = deferredSections.get(name);
    const owner = tracked?.deref() === section ? tracked : new WeakRef(section);
    const res = patchTopicDOM(section, prev, next, state.dict(), {
      hydrate: options.hydrate,
      isProtected,
      wsT: options.wsT,
      replaceSlot: options.replaceSlot,
      replacePanelFrame: options.replacePanelFrame,
      isPanelProtected(entry) {
        // The focused sheet controls move connected with their panel. Check
        // every other protection source, including selections and external notes.
        const doc = entry.ownerDocument, active = doc.activeElement;
        if (!active || !entry.contains(active) || !active.matches(".d-min, .d-max, .sheet-width")) {
          return isProtected(entry);
        }
        const selection = doc.defaultView?.getSelection();
        if (selection && !selection.isCollapsed) return true;
        return !!options.isProtected?.(entry) || Array.from(entry.querySelectorAll(
          "input, textarea, .bpc-pending-pill, [data-bpc-trigger], [data-opt], [data-v]",
        )).some(isProtected);
      },
      forceKeys,
      draftOwner: options.draftOwner,
      ...conflictActions(name, owner),
    });

    if (res.status === "patched") {
      deferredSections.delete(name);
      if (res.appliedProjection) {
        state.markApplied(name, res.appliedProjection);
      }
    } else if (res.status === "deferred") {
      deferredSections.set(name, owner);
      if (res.appliedProjection) {
        state.markApplied(name, res.appliedProjection);
      }
    } else {
      deferredSections.delete(name);
    }

    return {
      status: res.status,
      deferred: res.deferred,
      conflicts: res.conflicts,
      inserted: res.inserted,
      mutations: res.mutations,
    };
  }

  return {
    applySnapshot(snapshot) {
      const result = state.applySnapshot(snapshot);
      if (result.ok) {
        for (const name of deferredSections.keys()) {
          if (!state.topic(name)) deferredSections.delete(name);
        }
      }
      return result;
    },
    applyDelta(delta) {
      const result = state.applyDelta(delta);
      if (result.ok) {
        for (const name of delta.topic_removes ?? []) deferredSections.delete(name);
      }
      return result;
    },
    rev: () => state.rev(),
    shell: () => state.shell(),
    order: () => state.order(),
    topic: (name) => state.topic(name),
    applied: (name) => state.applied(name),

    assembleBoard(): string {
      const sh = state.shell();
      if (!sh) {
        throw new Error("cannot assemble board before snapshot");
      }
      return assembleBoardHTML(
        { order: state.order(), topics: state.topics(), shell: sh },
        state.dict(),
      );
    },

    assembleShell(): string {
      const shell = state.shell();
      return shell ? state.dict().get(shell.ref)?.html ?? "" : "";
    },

    // A canonical transport input can outlive subsequent deltas and dictionary
    // eviction. Retain only this topic's immutable active references, and defer
    // string assembly until a legacy staging/restore reader requests the bytes.
    captureTopic(name: string): (() => string) | null {
      const topic = state.topic(name);
      if (!topic) return null;
      const refs = new Map<string, import("./board-json/types.ts").RenderedFragment>();
      for (const node of Object.values(topic.nodes)) {
        for (const ref of [node.ref, ...(node.slots ?? [])]) {
          const fragment = state.dict().get(ref);
          if (fragment) refs.set(ref, fragment);
        }
      }
      let html: string | undefined;
      return () => {
        if (html === undefined) { html = assembleTopicHTML(topic, refs); refs.clear(); }
        return html;
      };
    },

    assembleTopic(name: string): string | null {
      const t = state.topic(name);
      if (!t) return null;
      return assembleTopicHTML(t, state.dict());
    },

    virtualHeader(section, prev) {
      const next = state.topic(prev.name);
      return next ? virtualTopicHeader(section, prev, next, state.dict()) : null;
    },

    adopt(section: Element): boolean {
      const name = section.getAttribute("data-topic");
      const th = section.getAttribute("data-th");
      if (!name || !th) return false;
      const canonical = state.topic(name);
      if (!canonical || canonical.th !== th) return false;
      // A partial section still carries its last complete hash, even when a
      // subsequent revision undoes the change that originally caused the hold.
      if (deferredSections.get(name)?.deref() === section) return false;
      deferredSections.delete(name);
      state.markApplied(name, canonical);
      return true;
    },

    patchTopic(section: Element, name: string): PatchResult {
      return runPatch(section, name);
    },

    forgetApplied(name: string): boolean {
      deferredSections.delete(name);
      return state.forgetApplied(name);
    },

    retryDeferred(sections?: ReadonlyMap<string, Element>): Record<string, PatchResult> {
      const results: Record<string, PatchResult> = {};
      const entries = Array.from(deferredSections.entries());
      for (const [name, tracked] of entries) {
        const section = sections?.get(name) ?? tracked.deref();
        if (!section || !section.isConnected) {
          state.forgetApplied(name);
          deferredSections.delete(name);
          continue;
        }
        if (!state.topic(name)) {
          // Topic was removed while deferred; caller reconciles board order.
          state.forgetApplied(name);
          deferredSections.delete(name);
          continue;
        }
        results[name] = runPatch(section, name);
      }
      return results;
    },

    stats: () => state.stats(),
  };
}
