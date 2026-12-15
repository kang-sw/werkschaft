import { getDocumentMutationHub } from "./lib/document-mutation-hub.ts";

export interface ReferencePreview {
  title: string;
  summary: string;
  status: string;
}

const text = (el: Element | null): string => (el?.textContent || "").replace(/\s+/g, " ").trim().slice(0, 480);

// Only materialized targets count as DOM hits. Stubs and lazy history use the
// daemon's already loaded reference snapshot rather than fetching whole topics.
export function previewFromDOM(doc: Document, target: string): ReferencePreview | null {
  const node = doc.getElementById(target);
  if (!node || node.hasAttribute("data-wb-stub")) return null;
  const topic = node.closest("section.topic");
  const title = text(node.querySelector(".tname, .title, .wb-hmain b, .stext b, .entry-recap")) || target;
  const summary = text(node.querySelector(target.startsWith("topic-") ? ".rtext, .doc-body" : ".ctx, .why, .entry-recap, .entry-text, .stext")) || (title === target ? "" : title);
  return summary ? { title, summary, status: topic?.classList.contains("closed") ? "closed" : (node.getAttribute("data-state") || "") } : null;
}

export function popoverPosition(anchor: DOMRect, pop: DOMRect, width: number, height: number): { left: number; top: number } {
  const below = anchor.bottom + 8;
  const top = below + pop.height > height - 10 ? anchor.top - pop.height - 8 : below;
  return { left: Math.max(10, Math.min(anchor.left, width - pop.width - 10)), top: Math.max(10, Math.min(top, height - pop.height - 10)) };
}

const mounted = new WeakMap<Document, () => void>();

export function mount(doc: Document, win: Window): () => void {
  const existing = mounted.get(doc);
  if (existing) return existing;
  const pop = doc.createElement("aside");
  pop.id = "wbref-summary";
  pop.className = "wbref-pop";
  pop.setAttribute("role", "tooltip");
  pop.hidden = true;
  const title = doc.createElement("div"), status = doc.createElement("div"), summary = doc.createElement("div");
  title.className = "wbref-pop-title";
  status.className = "wbref-pop-status";
  summary.className = "wbref-pop-summary";
  const content = doc.createElement("div");
  content.className = "wbref-pop-content";
  content.append(title, status, summary);
  pop.append(content);
  doc.body.append(pop);
  let active: HTMLElement | null = null;
  let activeTarget = "";
  let timer = 0, leaving = 0, generation = 0;
  const cache = new Map<string, { at: number; value: Promise<ReferencePreview | null> }>();
  const session = (): string => doc.documentElement.getAttribute("data-rid") || "";
  const chip = (target: EventTarget | null): HTMLElement | null => {
    const el = target as Element | null;
    return el?.closest?.<HTMLElement>("a.wbref[data-wb-nav]") || null;
  };
  function close(): void {
    win.clearTimeout(timer); win.clearTimeout(leaving);
    generation++;
    if (active?.getAttribute("aria-describedby")?.split(/\s+/).includes(pop.id)) {
      const ids = (active.getAttribute("aria-describedby") || "").split(/\s+/).filter(id => id && id !== pop.id);
      if (ids.length) active.setAttribute("aria-describedby", ids.join(" ")); else active.removeAttribute("aria-describedby");
    }
    active = null;
    if (!pop.hidden) pop.hidden = true;
  }
  // Focusout, Escape and pointer exit can all arrive for one frame reference.
  // Keep one cancellable close so an old signal cannot dismiss the next hover.
  function scheduleClose(): void {
    win.clearTimeout(leaving);
    leaving = win.setTimeout(close, 240);
  }
  async function lookup(target: string, rid: string): Promise<ReferencePreview | null> {
    const local = previewFromDOM(doc, target);
    if (local) return local;
    const key = rid + ":" + target;
    const hit = cache.get(key);
    if (hit && Date.now() - hit.at < 15000) return hit.value;
    if (cache.size >= 256) cache.delete(cache.keys().next().value!);
    const value = win.fetch("/s/" + encodeURIComponent(rid) + "/board/ref?target=" + encodeURIComponent(target), { credentials: "same-origin", cache: "no-store" })
      .then(async response => {
        if (!response.ok) return null;
        const body: unknown = await response.json();
        if (!body || typeof body !== "object") return null;
        const p = body as Partial<ReferencePreview>;
        return typeof p.title === "string" && typeof p.summary === "string" && typeof p.status === "string" ? p as ReferencePreview : null;
      }).catch(() => null);
    cache.set(key, { at: Date.now(), value });
    const result = await value;
    if (!result) cache.delete(key);
    return result;
  }
  function enter(link: HTMLElement, target = link.getAttribute("data-wb-nav") || "", bounds = (): DOMRect => link.getBoundingClientRect()): void {
    win.clearTimeout(leaving);
    if (active === link && activeTarget === target) return;
    close(); active = link; activeTarget = target;
    const mine = generation, rid = session();
    timer = win.setTimeout(() => {
      void lookup(target, rid).then(preview => {
        if (!preview || active !== link || generation !== mine || session() !== rid || !link.isConnected) return;
        title.textContent = preview.title;
        status.textContent = preview.status;
        summary.textContent = preview.summary;
        pop.style.visibility = "hidden";
        pop.hidden = false;
        const anchor = bounds();
        // Fit on one side of the actual reference, including references relayed
        // by a frame. Clamping a taller popup over it steals pointer hover.
        const room = Math.max(anchor.top - 18, win.innerHeight - anchor.bottom - 18);
        if (room <= 0) { close(); return; }
        pop.style.maxHeight = room + "px";
        const at = popoverPosition(anchor, pop.getBoundingClientRect(), win.innerWidth, win.innerHeight);
        pop.dataset.side = at.top >= anchor.bottom ? "bottom" : "top";
        pop.style.left = at.left + "px"; pop.style.top = at.top + "px";
        pop.style.visibility = "";
        link.setAttribute("aria-describedby", ((link.getAttribute("aria-describedby") || "") + " " + pop.id).trim());
      });
    }, 120);
  }
  const over = (ev: Event): void => { const link = chip(ev.target); if (link) enter(link); };
  const out = (ev: Event): void => {
    const next = (ev as MouseEvent).relatedTarget as Node | null;
    if (next && (pop.contains(next) || active?.contains(next))) return;
    if (chip(ev.target)) scheduleClose();
  };
  // Opaque-origin document bodies relay hover just like their navigation.
  // Admit only a live production frame with its matching document identity.
  const message = (ev: MessageEvent): void => {
    const m: unknown = ev.data;
    if (!m || typeof m !== "object") return;
    const v = m as Record<string, unknown>;
    if (v.wbDoc !== "ref-preview" && v.wbDoc !== "ref-hide") return;
    const frame = [...doc.querySelectorAll<HTMLIFrameElement>("iframe[data-doc-key][data-doc]")].find(f => f.contentWindow === ev.source);
    if (!frame || frame.getAttribute("data-doc-key") !== v.docKey || frame.getAttribute("data-doc") !== v.docKey) return;
    if (v.wbDoc === "ref-hide") {
      if (active === frame && (!v.target || v.target === activeTarget)) scheduleClose();
      return;
    }
    const r = v.rect as Record<string, unknown> | undefined;
    if (typeof v.target !== "string" || !/^(?:item-[1-9]\d*|[pe][1-9]\d*|topic-(?:[a-f0-9]{2})+)$/.test(v.target) || !r) return;
    const coords = [r.left, r.top, r.right, r.bottom];
    if (!coords.every(x => typeof x === "number" && Number.isFinite(x) && Math.abs(x) < 100000)) return;
    enter(frame, v.target, () => {
      const host = frame.getBoundingClientRect();
      return { left: host.left + (r.left as number), right: host.left + (r.right as number), top: host.top + (r.top as number), bottom: host.top + (r.bottom as number) } as DOMRect;
    });
  };
  const keep = (): void => win.clearTimeout(leaving);
  const leave = (): void => scheduleClose();
  const key = (ev: KeyboardEvent): void => { if (ev.key === "Escape") close(); };
  const scroll = (ev: Event): void => {
    if (ev.target instanceof Node && pop.contains(ev.target)) return;
    if (ev.target !== doc && ev.target !== win && !(ev.target instanceof Node && active && ev.target.contains(active))) return;
    // Native focus scroll is dispatched after focusin. Its pending preview
    // measures the final bounds; cancelling it would leave keyboard users idle.
    if (pop.hidden && active && active === doc.activeElement) return;
    close();
  };
  const visibility = (): void => { if (doc.hidden) close(); };
  // Stream updates invalidate endpoint previews; observing mutations needs no
  // layout, polling, or file access and ignores this popover's own writes.
  // Drafts and composer decoration are not committed reference content. Walk
  // ancestors because typing commonly mutates a text node inside a pill.
  const transient = (node: Node): boolean => {
    let el = node.nodeType === 1 ? node as Element : node.parentElement;
    for (; el; el = el.parentElement) {
      if (el.matches(".wb-treply, [contenteditable], textarea, input") ||
          [...el.classList].some(name => name.startsWith("bpc-")) ||
          [...el.attributes].some(attr => attr.name.startsWith("data-bpc-"))) return true;
    }
    return false;
  };
  const unsubscribe = getDocumentMutationHub(win).subscribe({
    root: doc.documentElement,
    options: { attributes: true, attributeFilter: ["data-rid", "data-th"], childList: true, subtree: true, characterData: true },
    callback(records) {
      if (active && !active.isConnected) close();
      if (records.some(r => {
        if (r.type === "attributes" && r.target === doc.documentElement) return true;
        if (transient(r.target)) return false;
        const el = r.target.nodeType === 1 ? r.target as Element : r.target.parentElement;
        if (!el?.closest("#r-board, section.topic")) return false;
        // Composer/pill insertion and removal may be reported on the board itself.
        const changed = [...r.addedNodes, ...r.removedNodes];
        return r.type !== "childList" || !changed.length || changed.some(node => !transient(node));
      })) {
        cache.clear();
        if (!active || !active.isConnected) close();
      }
    },
  });
  doc.addEventListener("mouseover", over); doc.addEventListener("mouseout", out);
  doc.addEventListener("focusin", over); doc.addEventListener("focusout", out);
  doc.addEventListener("keydown", key); doc.addEventListener("scroll", scroll, true);
  doc.addEventListener("visibilitychange", visibility);
  win.addEventListener("message", message);
  win.addEventListener("resize", close); win.addEventListener("blur", close);
  pop.addEventListener("mouseenter", keep); pop.addEventListener("mouseleave", leave);
  const destroy = (): void => {
    close(); unsubscribe(); pop.remove(); cache.clear(); mounted.delete(doc);
    doc.removeEventListener("mouseover", over); doc.removeEventListener("mouseout", out);
    doc.removeEventListener("focusin", over); doc.removeEventListener("focusout", out);
    doc.removeEventListener("keydown", key); doc.removeEventListener("scroll", scroll, true);
    doc.removeEventListener("visibilitychange", visibility);
    win.removeEventListener("message", message);
    win.removeEventListener("resize", close); win.removeEventListener("blur", close);
  };
  mounted.set(doc, destroy);
  return destroy;
}

if (typeof document !== "undefined") mount(document, window);
