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
  clearLocalDraft,
  createCompositionTracker,
  defaultIsProtected,
  hasDirtyFormControl,
  removeConflictIndicator,
  selectionIn,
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

export { patchEntryDerived, type EntryPatchOptions } from "./board-json/patch-parts.ts";
export { appliedItemsChanged, historyOrderChanged } from "./board-json/projection.ts";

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
  isCurrent?(card: Element): boolean;
  revision?(card: Element): number | undefined;
  text(card: Element): string | null;
  release(card: Element, expected: string | null): boolean;
}

export interface BoardJsonOptions {
  readonly draftOwner?: BoardDraftOwner;
  readonly hydrate?: HydrateFn;
  readonly isProtected?: IsProtectedFn;
  readonly composing?: CompositionTracker["isComposing"];
  readonly wsT: TranslateFn;
  /** Called after a changed item supersedes a local choice without a draft. */
  readonly onChoiceReset?: (card: Element) => void;
  readonly replaceSlot?: ReplaceSlotFn;
  readonly replacePanelFrame?: (old: Element, incoming: Element) => void;
  readonly keepHistoricalOpen?: (oldPanel: Element, priorArticle: Element) => boolean;
  readonly onHistoricalOpen?: (historyPanel: Element, priorArticle: Element) => void;
  readonly evictedEntries?: (history: Element) => Iterable<string>;
  readonly labelFold?: (fold: Element, from: string, to: string) => void;
  readonly caps?: BoardJsonCaps;
  readonly onConflictDismissed?: (topicName: string, key: string, result: PatchResult) => void;
}

export interface BoardJsonController {
  resetProjection(): void;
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
  topicShell(name: string): string | null;
  virtualHeader(section: Element, prev: TopicProjection): Element | null;
  adopt(section: Element): boolean;
  patchTopic(section: Element, name: string): PatchResult;
  forgetApplied(name: string): boolean;
  retryDeferred(sections?: ReadonlyMap<string, Element>): Record<string, PatchResult>;
  stats(): BoardJsonStats;
}

export function createBoardJson(options: BoardJsonOptions): BoardJsonController {
  let state = createBoardJsonState(options.caps);
  let generation = 0;
  const isProtected: IsProtectedFn =
    (el) => defaultIsProtected(el, options.composing) || !!options.isProtected?.(el);

  // Projection retries stop on removal or fallback. A connected section can
  // still own explicit actions while legacy staging holds its live controls.
  const deferredSections = new Map<string, WeakRef<Element>>();
  const notices = new WeakMap<Element, WeakRef<Element>>();

  function conflictActions(name: string, owner: WeakRef<Element>) {
    function isCurrent(card: Element): boolean {
      const section = owner.deref();
      return !!section?.isConnected && section.getAttribute("data-topic") === name &&
        section.contains(card) && notices.get(section) === owner &&
        (deferredSections.get(name) === owner || !state.applied(name)) &&
        options.draftOwner?.isCurrent?.(card) !== false &&
        !options.composing?.(card) && !selectionIn(card);
    }
    return {
      generation: () => generation,
      isCurrent,
      onDismissConflict(key: string, card: Element) {
        const section = owner.deref();
        if (!section || !isCurrent(card)) return;
        let result = runPatch(section, name, new Set([key]));
        if (result.status === "fallback" && section.contains(card)) {
          clearLocalDraft(card);
          if (removeConflictIndicator(card)) result = { ...result, mutations: result.mutations + 1 };
          if (!section.querySelector("." + CONFLICT_CLASS)) notices.delete(section);
        }
        options.onConflictDismissed?.(name, key, result);
      },
    };
  }

  function runPatch(section: Element, name: string, forceKeys?: ReadonlySet<string>): PatchResult {
    const next = state.topic(name);
    const applied = state.applied(name);
    const partial = deferredSections.get(name);
    const prev = applied && (!partial || partial.deref() === section) &&
      section.getAttribute("data-th") === applied.th ? applied : undefined;
    if (!next || section.getAttribute("data-topic") !== name) {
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

    // A failed resync can leave a live notice after its applied projection
    // has been retired. Its explicit actions still own this exact section.
    const tracked = deferredSections.get(name) ?? notices.get(section);
    const owner = tracked?.deref() === section ? tracked : new WeakRef(section);
    const res = patchTopicDOM(section, prev, next, state.dict(), {
      hydrate: options.hydrate,
      evictedEntries: options.evictedEntries,
      labelFold: options.labelFold,
      isProtected,
      wsT: options.wsT,
      onChoiceReset: options.onChoiceReset,
      replaceSlot: options.replaceSlot,
      replacePanelFrame: options.replacePanelFrame,
      keepHistoricalOpen: options.keepHistoricalOpen,
      onHistoricalOpen: options.onHistoricalOpen,
      isPanelProtected(panel) {
        // The note editor lives on document.body. Its pen and pending pill
        // follow the panel key, and the sheet controls move with the shell.
        const active = panel.ownerDocument.activeElement;
        if (active && active.tagName !== "IFRAME" && panel.contains(active) &&
            !active.closest(".d-min, .d-max, .ppin, .sheet-width, .pfmention, .bpc-pending-pill")) return true;
        return selectionIn(panel) || !!options.isProtected?.(panel) || !!options.composing?.(panel) ||
          hasDirtyFormControl(panel) || !!panel.querySelector('.wb-treply[data-treply-open="1"], .wb-treply[data-treply-has-draft="1"]');
      },
      forceKeys,
      draftOwner: options.draftOwner,
      ...conflictActions(name, owner),
    });

    if (res.status === "patched") {
      notices.delete(section);
      deferredSections.delete(name);
      if (res.appliedProjection) {
        state.markApplied(name, res.appliedProjection);
      }
    } else if (res.status === "deferred") {
      deferredSections.set(name, owner);
      if (res.conflicts.length) notices.set(section, owner);
      else notices.delete(section);
      if (res.appliedProjection) {
        state.markApplied(name, res.appliedProjection);
      }
    } else {
      deferredSections.delete(name);
      // A failed locate can leave a notice in the live section. Retire the
      // synthetic projection so its unresolved keys cannot recreate the bar.
      if (section.querySelector("." + CONFLICT_CLASS)) {
        notices.set(section, owner);
        state.forgetApplied(name);
      }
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
    resetProjection() {
      // Transport downgrade in this session. A new session creates a new controller.
      if (state.rev() === null) return;
      generation++;
      deferredSections.clear();
      state = createBoardJsonState(options.caps);
    },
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

    // The topic's own shell fragment, its descendants still markers: enough to
    // read the section's attributes without assembling its history.
    topicShell(name: string): string | null {
      const t = state.topic(name);
      const ref = t?.nodes[t.root]?.ref;
      return ref === undefined ? null : state.dict().get(ref)?.html ?? null;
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
      if (deferredSections.get(name)?.deref() === section || notices.has(section)) return false;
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
