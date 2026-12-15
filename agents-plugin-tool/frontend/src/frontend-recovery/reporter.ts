import { breadcrumb, hidden, type RawEntry, type RecoveryWindow } from "./capture.ts";
import { createReports, endpoint } from "./http.ts";
import { createJournal } from "./journal.ts";
import { installPostmortem } from "./postmortem.ts";
import { createRelay } from "./relay.ts";
import { isKind } from "./wire.ts";

export function installReporter(w: RecoveryWindow) {
  const log = w.WsFrontendLog;
  if (!log?.subscribe || log.documentId) return;
  const doc = w.document;
  const journal = createJournal();
  const reports = createReports(w, journal);
  const relay = createRelay(w, log, journal);
  let booted = false, checked = false, paused = false, disposed = false, busy = false;
  const errors: number[] = [];

  function isResizeObserverLoopWarning(raw: RawEntry): boolean {
    if (raw.kind !== "error" || raw.stack?.trim()) return false;
    const msg = raw.msg ?? "";
    return (
      msg === "ResizeObserver loop completed with undelivered notifications." ||
      msg === "ResizeObserver loop completed with undelivered notifications" ||
      msg === "ResizeObserver loop limit exceeded"
    );
  }

  function fatal(raw: RawEntry) {
    if (raw.kind === "boot") return true;
    if (raw.kind !== "error" && raw.kind !== "unhandledrejection") return false;
    if (isResizeObserverLoopWarning(raw)) return false;
    while (errors.length && raw.t - errors[0]! > 5000) errors.shift();
    errors.push(raw.t);
    if (errors.length < 3) return false;
    errors.length = 0;
    return true;
  }

  function record(raw: RawEntry) {
    if (busy || paused || disposed || !isKind(raw.kind)) return;
    // A blocked diagnostics fetch may itself produce a CSP event.
    if (raw.blocked?.includes(endpoint) || raw.url?.includes(endpoint)) return;
    busy = true;
    try {
      const urgent = fatal(raw);
      if (urgent) {
        try { w.WsFrontendRecoveryBanner?.show(); } catch { /* broken DOM */ }
      }
      relay.syncSession();
      const entry = journal.add(breadcrumb(doc, raw));
      if (!raw.name?.endsWith("contextrestored")) reports.report(entry, raw.stack, urgent);
      relay.schedule(urgent);
    } catch { /* capture remains usable even during partial boot */ }
    finally { busy = false; }
  }

  log.bootComplete = () => { booted = true; };
  function checkBoot() {
    if (checked || disposed) return;
    checked = true;
    if (!booted) log!.incident("boot", "Dashboard initialization did not complete");
  }

  const unsubscribe = log.subscribe(record);
  for (const raw of log.snapshot().entries) record(raw);
  const browser = installPostmortem(w, log);

  function visibility() {
    if (paused || disposed) return;
    if (hidden(doc)) {
      browser?.suspend();
      relay.cancel();
    } else {
      browser?.resume();
      relay.resume();
      reports.resume();
    }
  }
  function hide(event: PageTransitionEvent) {
    browser?.clear();
    if (!event.persisted) { dispose(); return; }
    paused = true;
    browser?.suspend();
    relay.pause();
    reports.pause();
  }
  function show(event: PageTransitionEvent) {
    if (!event.persisted || disposed) return;
    paused = false;
    browser?.arm();
    relay.resume();
    reports.resume();
    browser?.resume();
  }
  function dispose() {
    if (disposed) return;
    disposed = true;
    unsubscribe();
    browser?.dispose();
    relay.dispose();
    reports.dispose();
    journal.clear();
    delete log!.bootComplete;
    doc.removeEventListener("DOMContentLoaded", checkBoot);
    doc.removeEventListener("visibilitychange", visibility);
    doc.removeEventListener("ws-page-visibility", visibility);
    w.removeEventListener("pagehide", hide);
    w.removeEventListener("pageshow", show);
  }
  doc.addEventListener("visibilitychange", visibility);
  doc.addEventListener("ws-page-visibility", visibility);
  w.addEventListener("pagehide", hide);
  w.addEventListener("pageshow", show);
  if (doc.readyState === "complete") checkBoot();
  else doc.addEventListener("DOMContentLoaded", checkBoot, { once: true });
  return dispose;
}
