// Hold-to-confirm for report deletion, the TypeScript twin of the dashboard's
// WsHoldConfirm (assets/hold-confirm.js): hold the button for HOLD_MS with
// the primary pointer, or Space/Enter, then release on it to confirm. Leaving
// it, a cancelled pointer, Escape, blur, or a hidden document cancel; a plain
// click does nothing. The machine owns no DOM: it reports phases (rendered as
// data-hold-state on the button, which drives the CSS fill) and the confirm.

export const HOLD_MS = 1500;

export type HoldPhase = "holding" | "ready";
export type HoldSource = "pointer" | "key";

export interface Holding {
  id: string;
  phase: HoldPhase;
  source: HoldSource;
  pointerId: number;
  key: string;
}

export interface HoldDeps {
  setTimer(fn: () => void, ms: number): number;
  clearTimer(id: number): void;
  onChange(h: Holding | null): void;
  onConfirm(id: string): void;
}

export interface HoldMachine {
  readonly current: Holding | null;
  start(id: string, source: HoldSource, pointerId?: number, key?: string): void;
  release(inside: boolean): void;
  cancel(): void;
}

export function createHold(deps: HoldDeps, ms = HOLD_MS): HoldMachine {
  let cur: Holding | null = null;
  let timer = 0;

  const clear = (): void => {
    if (timer) deps.clearTimer(timer);
    timer = 0;
  };
  const cancel = (): void => {
    if (!cur) return;
    clear();
    cur = null;
    deps.onChange(null);
  };

  return {
    get current(): Holding | null {
      return cur;
    },
    start(id, source, pointerId = -1, key = ""): void {
      clear();
      const h: Holding = { id, phase: "holding", source, pointerId, key };
      cur = h;
      deps.onChange(h);
      timer = deps.setTimer(() => {
        timer = 0;
        if (cur !== h) return;
        cur = { ...h, phase: "ready" };
        deps.onChange(cur);
      }, ms);
    },
    // release is the pointerup or keyup that ends a hold: on the button after
    // the full hold confirms, anything else cancels.
    release(inside): void {
      const h = cur;
      if (!h) return;
      clear();
      cur = null;
      deps.onChange(null);
      if (inside && h.phase === "ready") deps.onConfirm(h.id);
    },
    cancel,
  };
}

// The DOM side: delegated listeners on the page root for buttons carrying
// data-hold="<id>", window/document listeners for release and cancel.
export function bindHold(root: HTMLElement, win: Window, doc: Document, m: HoldMachine): void {
  const target = (e: Event): HTMLElement | null => {
    const el = (e.target as Element | null)?.closest?.<HTMLElement>("[data-hold]") ?? null;
    return el && root.contains(el) && !(el as HTMLButtonElement).disabled ? el : null;
  };
  const held = (): HTMLElement | null => {
    const id = m.current?.id;
    return id ? root.querySelector<HTMLElement>('[data-hold="' + id + '"]') : null;
  };
  const inside = (el: HTMLElement | null, x: number, y: number): boolean => {
    if (!el || !el.isConnected) return false;
    const r = el.getBoundingClientRect();
    return r.width > 0 && x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
  };

  root.addEventListener("pointerdown", (e) => {
    const el = target(e);
    if (!el || e.button !== 0 || e.isPrimary === false || e.ctrlKey || e.metaKey || e.altKey) return;
    m.start(el.getAttribute("data-hold") ?? "", "pointer", e.pointerId);
  });
  root.addEventListener("keydown", (e) => {
    const el = target(e);
    if (!el || (e.key !== " " && e.key !== "Enter") || e.ctrlKey || e.metaKey || e.altKey) return;
    e.preventDefault();
    if (e.repeat) return;
    m.start(el.getAttribute("data-hold") ?? "", "key", -1, e.key);
  });
  root.addEventListener("click", (e) => {
    const el = (e.target as Element | null)?.closest?.("[data-hold]");
    if (!el) return;
    // The hold decides; a click (or the click after a release) never deletes.
    e.preventDefault();
    e.stopPropagation();
  }, true);

  const forPointer = (e: PointerEvent): boolean => {
    const h = m.current;
    return !!h && h.source === "pointer" && (h.pointerId === -1 || e.pointerId === h.pointerId);
  };
  win.addEventListener("pointermove", (e) => {
    if (forPointer(e) && !inside(held(), e.clientX, e.clientY)) m.cancel();
  }, true);
  win.addEventListener("pointerup", (e) => {
    if (!forPointer(e)) return;
    m.release(inside(held(), e.clientX, e.clientY));
  }, true);
  win.addEventListener("pointercancel", (e) => {
    if (forPointer(e)) m.cancel();
  }, true);
  win.addEventListener("keydown", (e) => {
    if (!m.current || e.key !== "Escape") return;
    e.preventDefault();
    e.stopImmediatePropagation();
    m.cancel();
  }, true);
  win.addEventListener("keyup", (e) => {
    const h = m.current;
    if (!h || h.source !== "key" || e.key !== h.key) return;
    e.preventDefault();
    m.release(!!held()?.isConnected);
  }, true);
  win.addEventListener("blur", () => m.cancel());
  doc.addEventListener("visibilitychange", () => {
    if (doc.hidden) m.cancel();
  });
  doc.addEventListener("blur", (e) => {
    const el = held();
    if (el && e.target === el) m.cancel();
  }, true);
}
