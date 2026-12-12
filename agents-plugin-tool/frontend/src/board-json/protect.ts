// Live user-input protection, IME composition tracking, and conflict indicator
// helpers. Performs pure DOM state checks with zero layout reads.

export type IsProtectedFn = (el: Element) => boolean;
export type TranslateFn = (key: string) => string;
export type ConflictKind = "settled" | "deleted";

export const CONFLICT_CLASS = "wb-csr-conflict";
export const CONFLICT_DISMISS_CLASS = "wb-csr-conflict-dismiss";
export const CONFLICT_KEY_ATTR = "data-wb-csr-conflict-key";
export const CONFLICT_KIND_ATTR = "data-wb-csr-conflict-kind";

const PRESSED_DRAFT_SELECTOR =
  '.opt[data-opt][aria-pressed="true"], .btn[data-v][aria-pressed="true"], button.no-toggle[aria-pressed="true"], [data-no]';
const OPEN_TRIGGER_SELECTOR = 'button[data-bpc-trigger][aria-expanded="true"]';
const PENDING_PILL_SELECTOR = ".bpc-pill-slot .bpc-pending-pill";
const ACTIVE_TREPLY_SELECTOR =
  '.wb-treply[data-treply-open="1"], .wb-treply[data-treply-has-draft="1"]';

export interface CompositionTracker {
  isComposing(): boolean;
  dispose(): void;
}

/** Track IME composition state on a document or root via capture listeners. */
export function createCompositionTracker(target?: EventTarget | null): CompositionTracker {
  let active = false;
  const onStart = (): void => {
    active = true;
  };
  const onEnd = (): void => {
    active = false;
  };
  if (target) {
    target.addEventListener("compositionstart", onStart, true);
    target.addEventListener("compositionend", onEnd, true);
  }
  return {
    isComposing: () => active,
    dispose(): void {
      if (!target) return;
      target.removeEventListener("compositionstart", onStart, true);
      target.removeEventListener("compositionend", onEnd, true);
      active = false;
    },
  };
}

function isEditableElement(node: Node | null): node is Element {
  if (!node || node.nodeType !== 1) return false;
  const el = node as Element;
  const tag = el.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  if ("isContentEditable" in el && Boolean((el as HTMLElement).isContentEditable)) return true;
  const ce = el.getAttribute("contenteditable");
  return ce !== null && ce !== "false";
}

function closestEditableWithin(node: Node | null, root: Element): Element | null {
  let cur: Node | null = node;
  while (cur && cur !== root.parentNode) {
    if (isEditableElement(cur) && root.contains(cur)) return cur;
    cur = cur.parentNode;
  }
  return null;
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

/**
 * Default protection predicate: true when el owns an active edit, IME
 * composition, selection inside an editable, dirty note/checkbox input,
 * pressed draft option, open override/note pen, or pending note pill.
 */
export function defaultIsProtected(el: Element, composing?: () => boolean): boolean {
  const doc = el.ownerDocument;
  const active = doc?.activeElement ?? null;
  if (active && el.contains(active)) {
    if (isEditableElement(active)) return true;
    if (composing?.()) return true;
  }

  const sel = doc?.defaultView?.getSelection?.();
  if (sel && sel.rangeCount > 0) {
    if (
      closestEditableWithin(sel.anchorNode, el) !== null ||
      closestEditableWithin(sel.focusNode, el) !== null
    ) {
      return true;
    }
  }

  if (isDirtyFormControl(el)) return true;
  const controls = el.querySelectorAll("textarea, input");
  for (let i = 0; i < controls.length; i++) {
    const ctrl = controls[i];
    if (ctrl && isDirtyFormControl(ctrl)) return true;
  }

  if (
    el.matches(PRESSED_DRAFT_SELECTOR) ||
    el.querySelector(PRESSED_DRAFT_SELECTOR) !== null
  ) {
    return true;
  }

  if (
    el.matches(OPEN_TRIGGER_SELECTOR) ||
    el.querySelector(OPEN_TRIGGER_SELECTOR) !== null
  ) {
    return true;
  }

  if (el.querySelector(PENDING_PILL_SELECTOR) !== null) {
    return true;
  }

  if (
    el.matches(ACTIVE_TREPLY_SELECTOR) ||
    el.querySelector(ACTIVE_TREPLY_SELECTOR) !== null
  ) {
    return true;
  }

  return false;
}

export function conflictTextKey(kind: ConflictKind): "wb.csr.conflict_settled" | "wb.csr.conflict_deleted" {
  return kind === "settled" ? "wb.csr.conflict_settled" : "wb.csr.conflict_deleted";
}

/**
 * Attach or update a single conflict indicator inside a protected card element.
 * Returns true if the DOM was mutated.
 */
export function ensureConflictIndicator(
  host: Element,
  key: string,
  kind: ConflictKind,
  wsT: TranslateFn,
  onDismiss: () => void,
): { element: Element; mutated: boolean } {
  const message = wsT(conflictTextKey(kind));
  const dismissLabel = wsT("wb.csr.conflict_dismiss");
  const existing = host.querySelector(`:scope > .${CONFLICT_CLASS}`);
  if (existing) {
    let mutated = false;
    if (existing.getAttribute(CONFLICT_KEY_ATTR) !== key) {
      existing.setAttribute(CONFLICT_KEY_ATTR, key);
      mutated = true;
    }
    if (existing.getAttribute(CONFLICT_KIND_ATTR) !== kind) {
      existing.setAttribute(CONFLICT_KIND_ATTR, kind);
      mutated = true;
    }
    const textEl = existing.querySelector(".wb-csr-conflict-text");
    if (textEl && textEl.textContent !== message) {
      textEl.textContent = message;
      mutated = true;
    }
    const btnEl = existing.querySelector(`.${CONFLICT_DISMISS_CLASS}`);
    if (btnEl && btnEl.textContent !== dismissLabel) {
      btnEl.textContent = dismissLabel;
      btnEl.setAttribute("aria-label", dismissLabel);
      mutated = true;
    }
    return { element: existing, mutated };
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

  const btn = doc.createElement("button");
  btn.type = "button";
  btn.className = CONFLICT_DISMISS_CLASS;
  btn.textContent = dismissLabel;
  btn.setAttribute("aria-label", dismissLabel);
  btn.addEventListener("click", (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    onDismiss();
  });
  bar.appendChild(btn);

  host.appendChild(bar);
  return { element: bar, mutated: true };
}

export function removeConflictIndicator(host: Element): boolean {
  const existing = host.querySelector(`:scope > .${CONFLICT_CLASS}`);
  if (!existing) return false;
  existing.remove();
  return true;
}
