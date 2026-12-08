// Chat whiteboard reply rows (.wbupdate-reply) clamp their prose to five lines
// in CSS whether or not this module loads. The module only decides whether that
// clamp hides anything, and owns the expand/collapse toggle:
//
// - ResizeObserver callbacks run after layout, so every scrollHeight read below
//   lands on a clean tree (no forced layout). All reads of one callback finish
//   before its writes, and a write happens only when the state changed.
// - A collapsed prose box is min(content, clamp), so resize, font load, toggle
//   and inserted rows all reach the observer; nothing polls or idles a frame.
// - Inserted rows (live updates, paged history, refresh) are picked up from the
//   added/removed subtrees of each mutation only. An unrelated mutation (a
//   streaming bubble, the composer) costs one class check per changed element
//   and never sweeps or touches the existing replies.
// - The toggle button is excluded by the conversation jump delegation
//   (dashboard-conv-navigation.js), so expanding never navigates; the footer
//   #eN link stays the only jump.

export const CLAMP_LINES = 5;
const PROSE = "wbupdate-reply-prose";

// prosesIn lists the reply prose boxes inside one changed node (itself
// included). Work is bounded by that node's own subtree, never by the number
// of replies already on the page.
export function prosesIn(node: Node): Element[] {
  if (node.nodeType !== 1) return [];
  const el = node as Element, out: Element[] = [];
  if (el.classList.contains(PROSE)) out.push(el);
  if (el.firstElementChild) for (const prose of Array.from(el.getElementsByClassName(PROSE))) out.push(prose);
  return out;
}

export interface SizeWatch {
  observe(target: Element): void;
  unobserve(target: Element): void;
}

export interface NodeChange {
  addedNodes: ArrayLike<Node>;
  removedNodes: ArrayLike<Node>;
}

// applyChanges registers reply prose from added subtrees and releases prose
// from removed subtrees that left the document. Removals run first so a node
// moved within one batch stays registered. Returns the prose boxes touched.
export function applyChanges(records: ArrayLike<NodeChange>, tracked: Set<Element>, sizes: SizeWatch): number {
  let touched = 0;
  for (let i = 0; i < records.length; i++) {
    const removed = records[i]!.removedNodes;
    for (let j = 0; j < removed.length; j++) {
      for (const prose of prosesIn(removed[j]!)) {
        if (!prose.isConnected && tracked.delete(prose)) { sizes.unobserve(prose); touched++; }
      }
    }
  }
  for (let i = 0; i < records.length; i++) {
    const added = records[i]!.addedNodes;
    for (let j = 0; j < added.length; j++) {
      for (const prose of prosesIn(added[j]!)) {
        if (prose.isConnected && !tracked.has(prose)) { tracked.add(prose); sizes.observe(prose); touched++; }
      }
    }
  }
  return touched;
}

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
  const nodes = new MutationObserver(records => { applyChanges(records, tracked, sizes); });
  nodes.observe(doc.documentElement, { childList: true, subtree: true });
  applyChanges([{ addedNodes: [doc.documentElement], removedNodes: [] }], tracked, sizes);
  const destroy = (): void => {
    doc.removeEventListener("click", click);
    nodes.disconnect(); sizes.disconnect(); tracked.clear(); mounted.delete(doc);
  };
  mounted.set(doc, destroy);
  return destroy;
}

if (typeof document !== "undefined") mount(document, window);
