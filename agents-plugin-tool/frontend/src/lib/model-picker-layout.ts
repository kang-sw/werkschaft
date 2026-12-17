import type { LayoutScheduler } from "./layout-scheduler.ts";

const margin = 12;

type Size = { width: number; height: number };
type Anchor = Pick<DOMRect, "left" | "top" | "bottom" | "width">;

export function modelPlacement(anchor: Anchor, content: Size, viewport: Size, minWidth = 320) {
  const gap = 4;
  const width = Math.min(Math.max(minWidth, anchor.width, content.width), Math.max(0, viewport.width - margin * 2));
  const left = Math.max(margin, Math.min(anchor.left, viewport.width - width - margin));
  const below = viewport.height - margin - anchor.bottom - gap;
  const above = anchor.top - margin - gap;
  const height = Math.min(360, content.height);
  const up = height > below && above > below;
  const maxHeight = Math.max(0, Math.min(360, up ? above : below));
  const top = up ? anchor.top - gap - Math.min(height, maxHeight) : anchor.bottom + gap;
  return { left, top: Math.max(margin, top), width, maxHeight };
}

export function watchModelLayout(
  scheduler: LayoutScheduler, trigger: HTMLElement, anchor: HTMLElement, popup: HTMLElement,
  list: HTMLElement, minWidth: number, signal: AbortSignal, close: () => void,
) {
  const doc = trigger.ownerDocument;
  const win = doc.defaultView!;
  const job = { owner: list.id, key: "placement" };
  let movement: IntersectionObserver | undefined;
  let lastBounds = "";
  let lastHeight = -1, lastFloor = -1;

  // Restrict the observer to the current anchor box. This also catches
  // movement within a scroll container without a document scroll listener.
  function track(rect: DOMRect, viewport: Size) {
    const rootMargin = [rect.top, viewport.width - rect.right, viewport.height - rect.bottom, rect.left]
      .map(inset => -Math.floor(inset) + "px").join(" ");
    if (rootMargin === lastBounds) return;
    lastBounds = rootMargin;
    movement?.disconnect();
    movement = new win.IntersectionObserver(entries => {
      const entry = entries.at(-1);
      if (!entry || signal.aborted) return;
      const box = entry.boundingClientRect;
      if (Math.abs(rect.top - box.top) > 0.5 || Math.abs(rect.left - box.left) > 0.5) schedule();
      else if (!entry.isIntersecting) close();
    }, { rootMargin, threshold: [0, 1] });
    movement.observe(anchor);
  }

  function schedule() {
    if (signal.aborted || doc.hidden) return;
    scheduler.readPhase(() => {
      const rect = anchor.getBoundingClientRect();
      const viewport = { width: doc.documentElement.clientWidth, height: win.innerHeight };
      if (!trigger.isConnected || !popup.isConnected || !trigger.getClientRects().length
        || win.getComputedStyle(trigger).visibility !== "visible" || trigger.closest("[inert], [hidden], dialog:not([open])")
        || !rect.width || !rect.height || rect.bottom <= 0 || rect.top >= viewport.height
        || rect.right <= 0 || rect.left >= viewport.width) {
        scheduler.writePhase(close, job);
        return;
      }
      // max-content gives the intrinsic width including badges, the check
      // column and scrollbar. Recover the height before any previous clamp.
      const box = popup.getBoundingClientRect();
      const height = box.height + list.scrollHeight - list.clientHeight;
      const place = modelPlacement(rect, { width: box.width, height }, viewport, minWidth);
      scheduler.writePhase(() => {
        if (signal.aborted) return;
        track(rect, viewport);
        const style = popup.style;
        // Classic scrollbars can make the layout viewport narrower than 100vw.
        const cap = Math.max(0, viewport.width - margin * 2) + "px";
        if (style.maxWidth !== cap) style.maxWidth = cap;
        if (style.left !== place.left + "px") style.left = place.left + "px";
        if (style.top !== place.top + "px") style.top = place.top + "px";
        const floor = Math.min(place.width, Math.max(minWidth, rect.width));
        if (lastHeight !== place.maxHeight || lastFloor !== floor) {
          lastHeight = place.maxHeight;
          lastFloor = floor;
          style.maxHeight = place.maxHeight + "px";
          style.minWidth = floor + "px";
          // Initial highlighting can run against the taller, unclamped list.
          const row = list.querySelector<HTMLElement>(".is-active") ??
            list.querySelector<HTMLElement>('[aria-selected="true"]');
          if (row) reveal(row);
        }
        if (!popup.hasAttribute("data-ready")) {
          style.setProperty("--ws-model-from", String(Math.min(1, rect.width / place.width)));
          popup.setAttribute("data-ready", "");
        }
      }, job);
    }, job);
  }

  function reveal(row: HTMLElement) {
    const scroll = { owner: job.owner, key: "reveal" };
    scheduler.readPhase(() => {
      if (!row.isConnected) return;
      const view = list.getBoundingClientRect(), box = row.getBoundingClientRect();
      const delta = box.top < view.top || box.height > view.height
        ? box.top - view.top : Math.max(0, box.bottom - view.bottom);
      if (delta) {
        const top = list.scrollTop + delta;
        scheduler.writePhase(() => { list.scrollTop = top; }, scroll);
      }
    }, scroll);
  }

  const resize = new win.ResizeObserver(schedule);
  resize.observe(anchor);
  resize.observe(popup);
  const changes = new win.MutationObserver(() => {
    if (!trigger.isConnected || !popup.isConnected || trigger.matches(":disabled, input[readonly]")) close();
    else schedule();
  });
  // Only watch this chain while open. Direct child removals detect teardown
  // even if an ancestor was detached before the first layout ran.
  for (let node: HTMLElement | null = trigger; node; node = node.parentElement) {
    changes.observe(node, {
      childList: true, attributeFilter: ["class", "style", "hidden", "inert", "disabled", "readonly", "open"],
    });
  }
  function onMotionEnd(event: Event) {
    if (event.target instanceof win.Element && event.target.contains(anchor)) schedule();
  }
  doc.addEventListener("animationend", onMotionEnd, { signal });
  doc.addEventListener("transitionend", onMotionEnd, { signal });
  win.addEventListener("pagehide", close, { signal });
  win.addEventListener("resize", schedule, { signal });
  doc.addEventListener("visibilitychange", () => { if (doc.hidden) close(); }, { signal });
  signal.addEventListener("abort", () => {
    changes.disconnect();
    resize.disconnect();
    movement?.disconnect();
    scheduler.cancelOwner(job.owner);
  });
  schedule();
  return { schedule, reveal };
}
