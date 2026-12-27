import { layoutSchedulerFor } from "./layout-scheduler.ts";

type OpenTip = { el: HTMLElement; hide(): void };
const active = new WeakMap<Document, OpenTip>();
let sequence = 0;

function dismiss(scope: Node): boolean {
  const doc = scope.ownerDocument ?? scope as Document;
  const tip = active.get(doc);
  if (!tip || (scope !== doc && !scope.contains(tip.el))) return false;
  tip.hide();
  return true;
}

// The model picker entry runs in both Dashboard and Settings. Classic and TS
// callers use window.WsInfoTip.create(document, text, accessibleButtonLabel).
// Append .el beside the control, never inside a button. The fixed tooltip stays
// in that subtree for popover hit testing. Call .set(text) on redraw and
// .hide() or WsInfoTip.dismiss(container) before hiding/removing its host.
function create(doc: Document, text: string, label: string) {
  const el = doc.createElement("span");
  el.className = "lmenu-tip";
  const q = el.appendChild(doc.createElement("button"));
  q.type = "button";
  q.className = "lmenu-q";
  q.textContent = "?";
  q.setAttribute("aria-label", label);
  const tip = el.appendChild(doc.createElement("span"));
  tip.className = "lmenu-tooltip";
  tip.id = "ws-info-" + ++sequence;
  tip.setAttribute("role", "tooltip");
  tip.textContent = text;
  tip.hidden = true;
  q.setAttribute("aria-describedby", tip.id);

  const win = doc.defaultView;
  const scheduler = layoutSchedulerFor(win);
  const job = { owner: "ws-info-tip", key: "place" };
  let events: AbortController | undefined;
  let movement: IntersectionObserver | undefined;
  let pinned = false;
  function hide() {
    if (!events) return;
    movement?.disconnect();
    movement = undefined;
    events.abort();
    events = undefined;
    active.delete(doc);
    scheduler?.cancelOwner(job.owner);
    tip.hidden = true;
    pinned = false;
  }
  function place() {
    if (!win || !scheduler) return;
    scheduler.readPhase(() => {
      const a = q.getBoundingClientRect();
      const b = tip.getBoundingClientRect();
      const width = doc.documentElement.clientWidth, height = win.innerHeight;
      const x = Math.max(8, Math.min(a.left - 12, width - b.width - 8));
      // Track only the active trigger. A scroll or live redraw can move it
      // without changing the viewport or resizing the trigger itself.
      const rootMargin = [a.top, width - a.right, height - a.bottom, a.left]
        .map(inset => -Math.floor(inset) + "px").join(" ");
      const above = a.top - b.height - 6;
      const y = Math.max(8, Math.min(above >= 8 ? above : a.bottom + 6, height - b.height - 8));
      scheduler.writePhase(() => {
        if (!events) return;
        movement?.disconnect();
        movement = new win.IntersectionObserver(entries => {
          const entry = entries.at(-1);
          if (!entry || !events) return;
          const box = entry.boundingClientRect;
          if (!entry.isIntersecting || Math.abs(a.top - box.top) > .5 || Math.abs(a.left - box.left) > .5) hide();
        }, { rootMargin, threshold: [0, 1] });
        movement.observe(q);
        tip.style.left = Math.round(x) + "px";
        tip.style.top = Math.round(y) + "px";
        tip.style.visibility = "";
      }, job);
    }, job);
  }
  function show() {
    if (!win || events) return;
    dismiss(doc);
    events = new win.AbortController();
    const opts = { capture: true, signal: events.signal };
    active.set(doc, { el, hide });
    win.addEventListener("keydown", e => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      hide();
    }, opts);
    win.addEventListener("pointerdown", e => { if (!el.contains(e.target as Node)) hide(); }, opts);
    win.addEventListener("resize", hide, opts);
    win.addEventListener("pagehide", hide, opts);
    doc.addEventListener("visibilitychange", hide, opts);
    tip.style.visibility = "hidden";
    tip.hidden = false;
    place();
  }
  q.addEventListener("pointerenter", e => { if (e.pointerType !== "touch") show(); });
  q.addEventListener("pointerleave", () => { if (!pinned && !q.matches(":focus-visible")) hide(); });
  q.addEventListener("focus", () => { if (q.matches(":focus-visible")) show(); });
  q.addEventListener("blur", hide);
  q.addEventListener("click", () => {
    if (pinned) return hide();
    show();
    pinned = true;
  });
  return { el, q, hide, set(value: string) {
    if (tip.textContent === value) return;
    tip.textContent = value;
    if (events) place();
  } };
}

export const infoTip = { create, dismiss };
declare global {
  interface Window { WsInfoTip: typeof infoTip }
}
