// Live user-input protection, IME composition tracking, and conflict indicator
// helpers. Performs pure DOM state checks with zero layout reads.

import type { BoardDraftOwner } from "../board-json.ts";

export type IsProtectedFn = (el: Element) => boolean;
export type TranslateFn = (key: string, ...args: (string | number)[]) => string;
export type ConflictKind = "changed" | "settled" | "deleted";

export const CONFLICT_CLASS = "wb-csr-conflict";
const CONFLICT_COPY_CLASS = "wb-csr-conflict-copy";
export const CONFLICT_DISMISS_CLASS = "wb-csr-conflict-dismiss";
export const CONFLICT_KEY_ATTR = "data-wb-csr-conflict-key";
export const CONFLICT_KIND_ATTR = "data-wb-csr-conflict-kind";

export const CHOICE_SELECTOR = ".opt[data-opt], .btn[data-v], button.no-toggle";
const PRESSED_CHOICE_SELECTOR =
  '.opt[data-opt][aria-pressed="true"], .btn[data-v][aria-pressed="true"], button.no-toggle[aria-pressed="true"]';
const PRESSED_DRAFT_SELECTOR = `${PRESSED_CHOICE_SELECTOR}, [data-no]`;
const OPEN_TRIGGER_SELECTOR = 'button[data-bpc-trigger][aria-expanded="true"]';
const PENDING_PILL_SELECTOR = ".bpc-pill-slot .bpc-pending-pill";
const ACTIVE_TREPLY_SELECTOR =
  '.wb-treply[data-treply-open="1"], .wb-treply[data-treply-has-draft="1"]';
const TRANSIENT_SELECTOR = [OPEN_TRIGGER_SELECTOR, PENDING_PILL_SELECTOR, ACTIVE_TREPLY_SELECTOR].join(", ");

export interface CompositionTracker {
  isComposing(within?: Element): boolean;
  dispose(): void;
}

/** Track IME composition state on a document or root via capture listeners. */
export function createCompositionTracker(target?: EventTarget | null): CompositionTracker {
  let active: WeakRef<Node> | undefined;
  const onStart = (event: Event): void => {
    if (event.target) active = new WeakRef(event.target as Node);
  };
  const onEnd = (): void => {
    active = undefined;
  };
  if (target) {
    target.addEventListener("compositionstart", onStart, true);
    target.addEventListener("compositionend", onEnd, true);
  }
  return {
    isComposing: (within) => {
      const node = active?.deref();
      return !!node && (!within || within.contains(node));
    },
    dispose(): void {
      if (!target) return;
      target.removeEventListener("compositionstart", onStart, true);
      target.removeEventListener("compositionend", onEnd, true);
      target = null;
      onEnd();
    },
  };
}

function isDirtyFormControl(el: Element): boolean {
  if (el.tagName === "TEXTAREA") {
    const ta = el as HTMLTextAreaElement;
    return ta.value !== ta.defaultValue;
  }
  if (el.tagName === "INPUT") {
    const inp = el as HTMLInputElement;
    if (inp.disabled) return false;
    const type = (inp.type || "text").toLowerCase();
    if (type === "checkbox" || type === "radio") {
      return inp.checked !== inp.defaultChecked;
    }
    return inp.value !== inp.defaultValue;
  }
  return false;
}

/** A pressed choice is client state, not an unsaved text/control draft. */
export function hasPressedChoice(card: Element): boolean {
  return card.hasAttribute("data-no") || card.querySelector(PRESSED_DRAFT_SELECTOR) !== null;
}

/** Dirty native controls remain protected even when a card also has a choice. */
export function hasDirtyFormControl(card: Element): boolean {
  if (isDirtyFormControl(card)) return true;
  for (const control of card.querySelectorAll("textarea, input")) {
    if (isDirtyFormControl(control)) return true;
  }
  return false;
}

/** Focus can move before compositionend. The tracker understands a root,
 * while legacy zero-argument predicates describe only the active control. */
export function defaultIsProtected(el: Element, composing?: (within?: Element) => boolean): boolean {
  const doc = el.ownerDocument;
  const active = doc.activeElement;
  // A doc frame stays focused after a selection collapses. Its host reports
  // actual selection lifetime through the external protection hook.
  if (active && active !== doc.body && active !== doc.documentElement &&
      active.tagName !== "IFRAME" && el.contains(active)) {
    const focusedChoice = active.matches(CHOICE_SELECTOR) ||
      (active.closest?.(CHOICE_SELECTOR) ?? null) !== null;
    if (!focusedChoice) return true;
  }
  if (composing && composing.length && composing(el)) return true;

  if (selectionIn(el) || hasDirtyFormControl(el)) return true;
  return el.matches(TRANSIENT_SELECTOR) || el.querySelector(TRANSIENT_SELECTOR) !== null;
}

export function selectionIn(el: Node): boolean {
  const selection = el.ownerDocument?.defaultView?.getSelection?.();
  if (!selection || selection.isCollapsed) return false;
  for (let i = 0; i < selection.rangeCount; i++) {
    const range = selection.getRangeAt(i);
    if (!range.collapsed && range.intersectsNode(el)) return true;
  }
  return false;
}

/** Only unsent answers count here. An expanded pen, a focused field and
 * a selection protect their owners but have no draft to resolve. */
export function localDraftText(card: Element): string | null {
  const parts: string[] = [];
  const choice = card.querySelector(PRESSED_DRAFT_SELECTOR);
  if (card.hasAttribute("data-no") || choice?.matches("button.no-toggle, [data-no]")) {
    parts.push("no");
  } else if (choice) {
    parts.push(choice.getAttribute("data-opt") || choice.getAttribute("data-v") || "");
  }
  for (const field of card.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("textarea, input")) {
    if (!isDirtyFormControl(field)) continue;
    if (field.type === "checkbox" || field.type === "radio") {
      if ((field as HTMLInputElement).checked) parts.push(field.getAttribute("value") || "ok");
      else parts.push("no");
    } else {
      parts.push(field.value);
    }
  }
  return parts.length ? parts.join("\n") : null;
}

// A retained section can outlive its keyed projection. Clear only the draft
// fields read by localDraftText, before legacy staging captures live answers.
export function clearLocalDraft(card: Element): void {
  card.removeAttribute("data-no");
  for (const choice of card.querySelectorAll(PRESSED_DRAFT_SELECTOR)) {
    choice.removeAttribute("data-no");
    if (choice.hasAttribute("aria-pressed")) choice.setAttribute("aria-pressed", "false");
  }
  for (const field of card.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("textarea, input")) {
    if (!isDirtyFormControl(field)) continue;
    if (field.type === "checkbox" || field.type === "radio") {
      const box = field as HTMLInputElement;
      box.checked = box.defaultChecked;
    } else {
      field.value = field.defaultValue;
    }
  }
}

export function conflictTextKey(kind: ConflictKind): string {
  if (kind === "changed") return "js.wb.diff.modified";
  return kind === "settled" ? "wb.csr.conflict_settled" : "wb.csr.conflict_deleted";
}

export interface ConflictActions {
  readonly generation?: () => number;
  readonly draftOwner?: BoardDraftOwner;
  readonly isCurrent?: (card: Element) => boolean;
  readonly onDismissConflict?: (key: string, card: Element) => void;
}

interface ConflictState {
  readonly host: WeakRef<Element>;
  actions: ConflictActions;
  version: number;
  invalidate(): void;
}

const indicators = new WeakMap<Element, ConflictState>();

function currentCard(bar: Element, state: ConflictState): Element | null {
  const card = bar.parentElement;
  if (!card?.isConnected || card !== state.host.deref() || indicators.get(bar) !== state ||
      state.actions.isCurrent?.(card) === false) return null;
  return card;
}

function resolveConflict(bar: Element, state: ConflictState, card: Element, expected: string | null): void {
  const { draftOwner, onDismissConflict } = state.actions;
  if (draftOwner && !draftOwner.release(card, expected)) return;
  onDismissConflict?.(bar.getAttribute(CONFLICT_KEY_ATTR)!, card);
}

// A permission prompt may outlive the entire board. Hold only weak references
// to the notice and its callbacks across the clipboard promise.
async function finishCopy(
  write: Promise<void>,
  notice: WeakRef<Element>,
  version: number,
  generation: number | undefined,
  revision: number | undefined,
  local: string | null,
  external: string | null,
  failure: string,
): Promise<void> {
  const success = await write.then(() => true, () => false);
  const bar = notice.deref();
  const state = bar && indicators.get(bar);
  if (!bar || !state || state.version !== version || state.actions.generation?.() !== generation) return;
  const card = currentCard(bar, state);
  if (!card) return;
  if (!success) {
    bar.querySelector(".wb-csr-conflict-error")!.textContent = failure;
    return;
  }
  if (local !== localDraftText(card) || external !== (state.actions.draftOwner?.text(card) ?? null) ||
      revision !== state.actions.draftOwner?.revision?.(card)) return;
  resolveConflict(bar, state, card, external);
}

function addActions(bar: Element, state: ConflictState, wsT: TranslateFn): void {
  const error = bar.ownerDocument.createElement("span");
  error.className = "wb-csr-conflict-error";
  for (const copy of [true, false]) {
    const button = bar.ownerDocument.createElement("button");
    button.type = "button";
    button.className = copy ? CONFLICT_COPY_CLASS : CONFLICT_DISMISS_CLASS;
    button.textContent = copy ? wsT("js.wb.copy") : wsT("js.delivery.discard");
    button.addEventListener("click", event => {
      event.preventDefault();
      event.stopPropagation();
      const card = currentCard(bar, state);
      if (!card) return;
      const version = ++state.version;
      const external = state.actions.draftOwner?.text(card) ?? null;
      if (!copy) {
        resolveConflict(bar, state, card, external);
        return;
      }
      const local = localDraftText(card);
      const text = [local, external].filter(Boolean).join("\n");
      const failure = wsT("js.xhud.pk.copyfail");
      error.textContent = "";
      try {
        const generation = state.actions.generation?.();
        const revision = state.actions.draftOwner?.revision?.(card);
        const write = text && card.ownerDocument.defaultView?.navigator.clipboard?.writeText(text);
        if (write) void finishCopy(write, new WeakRef(bar), version, generation, revision, local, external, failure);
        else error.textContent = failure;
      } catch {
        error.textContent = failure;
      }
    });
    bar.appendChild(button);
  }
  bar.appendChild(error);
}

/** One live notice per item. Never capture a patch's projection or DOM index. */
export function ensureConflictIndicator(
  host: Element,
  key: string,
  kind: ConflictKind,
  wsT: TranslateFn,
  actions: ConflictActions,
): boolean {
  const message = wsT(conflictTextKey(kind));
  const existing = host.querySelector(`:scope > .${CONFLICT_CLASS}`);
  if (existing) {
    const state = indicators.get(existing);
    if (state && existing.getAttribute(CONFLICT_KEY_ATTR) === key) {
      if (state.actions.isCurrent?.(host) === false) state.invalidate();
      state.actions = actions;
      if (existing.getAttribute(CONFLICT_KIND_ATTR) === kind) return false;
      existing.setAttribute(CONFLICT_KIND_ATTR, kind);
      existing.querySelector(".wb-csr-conflict-text")!.textContent = message;
      return true;
    }
    removeConflictIndicator(host);
  }

  const doc = host.ownerDocument;
  const bar = doc.createElement("div");
  bar.className = CONFLICT_CLASS;
  bar.setAttribute("role", "status");
  bar.setAttribute(CONFLICT_KEY_ATTR, key);
  bar.setAttribute(CONFLICT_KIND_ATTR, kind);
  const text = doc.createElement("span");
  text.className = "wb-csr-conflict-text";
  text.textContent = message;
  bar.appendChild(text);

  const state: ConflictState = { host: new WeakRef(host), actions, version: 0, invalidate() { state.version++; } };
  indicators.set(bar, state);
  for (const event of EDIT_EVENTS) host.addEventListener(event, state.invalidate, true);
  addActions(bar, state, wsT);
  host.appendChild(bar);
  return true;
}

const EDIT_EVENTS = ["input", "change", "compositionstart", "click", "keydown"];

export function removeConflictIndicator(host: Element): boolean {
  const existing = host.querySelector(`:scope > .${CONFLICT_CLASS}`);
  if (!existing) return false;
  const state = indicators.get(existing);
  if (state) {
    for (const event of EDIT_EVENTS) host.removeEventListener(event, state.invalidate, true);
    indicators.delete(existing);
  }
  existing.remove();
  return true;
}
