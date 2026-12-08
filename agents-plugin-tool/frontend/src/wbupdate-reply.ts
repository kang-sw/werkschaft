// Chat whiteboard reply rows (.wbupdate-reply) clamp their prose to five lines
// in CSS whether or not this module loads. The module only decides whether that
// clamp hides anything, and owns the expand/collapse toggle:
//
// - ResizeObserver callbacks run after layout, so every scrollHeight read below
//   lands on a clean tree (no forced layout). All reads of one callback finish
//   before its writes, and a write happens only when the state changed.
// - A collapsed prose box is min(content, clamp), so resize, font load, toggle
//   and inserted rows all reach the observer; nothing polls or idles a frame.
// - Inserted rows (live updates, paged history, refresh) are picked up through
//   a live HTMLCollection when the document gains or loses nodes.
// - The toggle button is excluded by the conversation jump delegation
//   (dashboard-conv-navigation.js), so expanding never navigates; the footer
//   #eN link stays the only jump.

export const CLAMP_LINES = 5;

// overflowing reports whether a prose box needs the expander. Collapsed boxes
// compare content against their clamped client height; an open box compares
// against the clamp it would return to. One pixel absorbs integer rounding of
// fractional line heights.
export function overflowing(open: boolean, scrollHeight: number, clientHeight: number, lineHeight: number): boolean {
  if (!open) return scrollHeight > clientHeight + 1;
  if (!(lineHeight > 0)) return true;
  return scrollHeight > lineHeight * CLAMP_LINES + 1;
}

export interface ReplyState {
  prose: Element;
  more: boolean;
}

// moreButton finds the toggle that belongs to one prose box.
export function moreButton(prose: Element): HTMLButtonElement | null {
  return prose.closest(".wbupdate-reply")?.querySelector<HTMLButtonElement>("button.wbupdate-reply-more") || null;
}

// applyState writes one measured state, touching only attributes that differ.
// It returns the number of DOM writes it made.
export function applyState(state: ReplyState): number {
  let writes = 0;
  if (state.prose.hasAttribute("data-more") !== state.more) {
    state.prose.toggleAttribute("data-more", state.more);
    writes++;
  }
  const button = moreButton(state.prose);
  if (button && button.hidden === state.more) {
    button.hidden = !state.more;
    writes++;
  }
  return writes;
}

// toggle flips one reply between clamped and open. Writes only.
export function toggle(button: Element): boolean {
  const prose = button.closest(".wbupdate-reply")?.querySelector(".wbupdate-reply-prose");
  if (!prose) return false;
  const open = button.getAttribute("aria-expanded") !== "true";
  button.setAttribute("aria-expanded", open ? "true" : "false");
  prose.toggleAttribute("data-open", open);
  return open;
}

const mounted = new WeakMap<Document, () => void>();

export function mount(doc: Document, win: Window): () => void {
  const existing = mounted.get(doc);
  if (existing) return existing;
  const click = (e: Event): void => {
    const button = (e.target as Element | null)?.closest?.("button.wbupdate-reply-more");
    if (button) toggle(button);
  };
  doc.addEventListener("click", click);
  if (typeof ResizeObserver === "undefined" || typeof MutationObserver === "undefined") {
    const destroy = (): void => { doc.removeEventListener("click", click); mounted.delete(doc); };
    mounted.set(doc, destroy);
    return destroy;
  }
  const live = doc.getElementsByClassName("wbupdate-reply-prose");
  const tracked = new Set<Element>();
  const sizes = new ResizeObserver(entries => {
    let lineHeight = 0;
    const states: ReplyState[] = [];
    for (const entry of entries) {
      const prose = entry.target;
      if (!prose.isConnected) continue;
      const open = prose.hasAttribute("data-open");
      if (open && !lineHeight) lineHeight = parseFloat(win.getComputedStyle(prose).lineHeight) || -1;
      states.push({ prose, more: overflowing(open, prose.scrollHeight, prose.clientHeight, lineHeight) });
    }
    for (const state of states) applyState(state);
  });
  const scan = (): void => {
    for (let i = 0; i < live.length; i++) {
      const prose = live[i];
      if (prose && !tracked.has(prose)) { tracked.add(prose); sizes.observe(prose); }
    }
    if (tracked.size > live.length) {
      for (const prose of tracked) if (!prose.isConnected) { tracked.delete(prose); sizes.unobserve(prose); }
    }
  };
  const nodes = new MutationObserver(records => {
    for (const record of records) if (record.addedNodes.length || record.removedNodes.length) { scan(); return; }
  });
  nodes.observe(doc.documentElement, { childList: true, subtree: true });
  scan();
  const destroy = (): void => {
    doc.removeEventListener("click", click);
    nodes.disconnect(); sizes.disconnect(); tracked.clear(); mounted.delete(doc);
  };
  mounted.set(doc, destroy);
  return destroy;
}

if (typeof document !== "undefined") mount(document, window);
