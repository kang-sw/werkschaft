import type { AdapterTimers } from "./adapters.ts";

export function watchConnectionRecovery(doc: Pick<Document, "visibilityState" | "addEventListener" | "removeEventListener">,
  win: Pick<Window, "addEventListener" | "removeEventListener"> | null, recover: () => void,
  timers: AdapterTimers = { setTimeout: (fn, ms) => setTimeout(fn, ms), clearTimeout: (id) => clearTimeout(id as number) }) {
  let timer: unknown;
  const request = () => {
    if (timer !== undefined) timers.clearTimeout(timer);
    timer = timers.setTimeout(() => { timer = undefined; recover(); }, 300);
  };
  const visible = () => { if (doc.visibilityState === "visible") request(); };
  doc.addEventListener("visibilitychange", visible);
  for (const event of ["pageshow", "online", "focus"]) win?.addEventListener?.(event, request);
  return () => {
    if (timer !== undefined) timers.clearTimeout(timer);
    doc.removeEventListener("visibilitychange", visible);
    for (const event of ["pageshow", "online", "focus"]) win?.removeEventListener?.(event, request);
  };
}
