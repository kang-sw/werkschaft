export interface HoldClock {
  now(): number;
  schedule(callback: () => void, delay: number): unknown;
  cancel(handle: unknown): void;
}
const clock: HoldClock = {
  now: () => performance.now(), schedule: (fn, delay) => globalThis.setTimeout(fn, delay),
  cancel: (handle) => globalThis.clearTimeout(handle as number),
};

export function createHoldState(onConfirm: () => void, options: {
  clock?: HoldClock; reducedMotion?: () => boolean; confirm?: () => boolean; onHolding?: (active: boolean) => void;
} = {}): { begin(): void; cancel(): void; readonly holding: boolean } {
  const timer = options.clock ?? clock;
  let start: number | undefined;
  let job: unknown;
  function cancel(): void {
    if (job !== undefined) timer.cancel(job);
    job = undefined; start = undefined; options.onHolding?.(false);
  }
  function finish(): void {
    if (start === undefined) return;
    const remaining = 1500 - (timer.now() - start);
    if (remaining > 0) { job = timer.schedule(finish, remaining); return; }
    cancel(); onConfirm();
  }
  return {
    get holding() { return start !== undefined; }, cancel,
    begin() {
      if (start !== undefined) return;
      if (options.reducedMotion?.()) { if (options.confirm?.()) onConfirm(); return; }
      start = timer.now(); options.onHolding?.(true); job = timer.schedule(finish, 1500);
    },
  };
}

export function attachHoldConfirm(btn: HTMLButtonElement, onConfirm: () => void, options: { clock?: HoldClock } = {}): () => void {
  const doc = btn.ownerDocument;
  const win = doc.defaultView;
  const state = createHoldState(onConfirm, {
    clock: options.clock,
    reducedMotion: () => win?.matchMedia("(prefers-reduced-motion: reduce)").matches ?? false,
    confirm: () => win?.confirm(btn.getAttribute("aria-label") ?? btn.textContent ?? "") ?? false,
    onHolding: (active) => btn.classList.toggle("rc-holding", active),
  });
  const controller = new AbortController();
  const signal = controller.signal;
  btn.addEventListener("pointerdown", (event) => { if (event.button === 0 && !btn.disabled) { event.preventDefault(); btn.focus(); state.begin(); } }, { signal });
  for (const type of ["pointerup", "pointerleave", "pointercancel", "blur"]) btn.addEventListener(type, state.cancel, { signal });
  btn.addEventListener("keydown", (event) => {
    if ((event.key === " " || event.key === "Enter") && !event.repeat && !btn.disabled) { event.preventDefault(); state.begin(); }
    if (event.key === "Escape") state.cancel();
  }, { signal });
  btn.addEventListener("keyup", (event) => { if (event.key === " " || event.key === "Enter") { event.preventDefault(); state.cancel(); } }, { signal });
  doc.addEventListener("visibilitychange", () => { if (doc.hidden) state.cancel(); }, { signal });
  return () => { state.cancel(); controller.abort(); };
}
