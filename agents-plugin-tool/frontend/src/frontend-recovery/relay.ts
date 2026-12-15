import { hidden, type Capture, type RecoveryWindow } from "./capture.ts";
import type { Journal } from "./journal.ts";
import { bytes, cleanEntry, flatRecord, MAX_BYTES, sanitize, validBatch, type Batch } from "./wire.ts";

const channel = "ws:frontend:breadcrumbs";

// The iframe src attribute may still name a previous session after replaceState.
// Read the current document on both sides of the asynchronous message boundary.
function sessionId(source: Window, origin: string): string {
  const url = new URL(source.location.href);
  const root = source.document.documentElement;
  const rid = root.getAttribute("data-rid") || "";
  if (url.origin !== origin || url.username || url.password ||
      !/^[a-z0-9]{1,64}$/.test(rid) || url.pathname !== "/s/" + rid ||
      !/^\?frame=1(?:&anchor=[^&]*|&copy=archive)?$/.test(url.search) ||
      root.getAttribute("data-frame") !== "1" || root.hasAttribute("data-compact")) return "";
  return rid;
}

export function createRelay(w: RecoveryWindow, log: Capture, journal: Journal) {
  const top = w === w.top;
  const origin = w.location.origin;
  const cursors = new WeakMap<Document, number>();
  const documentId = Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
  log.documentId = documentId;
  let timer: number | undefined;
  let paused = false, fatal = false, lastFatal = -Infinity;
  let session = "";

  function enabled() {
    try {
      return top && typeof w.werkschaftFrontendLog?.mirror === "function";
    } catch { return false; }
  }

  function canSend() {
    if (top) return enabled();
    try {
      const host = w.parent as RecoveryWindow;
      return !!session && host === w.top && host.location.origin === origin &&
        host.WsFrontendLog?.relayEnabled?.() && host.WsFrontendLog.sessionFor?.(w) === session;
    } catch { return false; }
  }

  function receive(event: MessageEvent) {
    try {
      if (paused || event.origin !== origin || !event.source || event.data?.type !== channel || !enabled()) return;
      const source = event.source as RecoveryWindow;
      const rid = log.sessionFor?.(source);
      if (!rid || source.parent !== w || sessionId(source, origin) !== rid) return;
      const data: unknown = event.data;
      if (!flatRecord(data, ["type", "documentId", "entries", "fatal"]) ||
          typeof data.documentId !== "string" || !/^[\w-]{1,80}$/.test(data.documentId) ||
          data.documentId !== source.WsFrontendLog?.documentId) return;
      const { type, documentId, ...batch } = data;
      const doc = source.document;
      if (!validBatch(batch, cursors.get(doc)) || bytes(JSON.stringify(data)) > MAX_BYTES ||
          !batch.entries.every(e => e.session === sanitize(rid, 128))) return;
      cursors.set(doc, batch.entries.at(-1)!.seq);
      for (const entry of batch.entries) journal.add(cleanEntry(entry));
      schedule(batch.fatal);
    } catch { /* navigation can revoke same-origin access at any step */ }
  }

  function cancel() {
    if (timer !== undefined) w.clearTimeout(timer);
    timer = undefined;
  }

  function flush() {
    cancel();
    if (paused || !journal.pending() || (hidden(w.document) && !fatal)) return;
    try {
      const envelope = top ? {} : { type: channel, documentId };
      if (!canSend() || (!top && sessionId(w, origin) !== session)) return;
      const batch: Batch = { entries: [] };
      if (fatal) batch.fatal = true;
      batch.entries = journal.take(fatal, bytes(JSON.stringify({ ...envelope, ...batch })));
      if (fatal) lastFatal = Date.now();
      fatal = false;
      if (top) w.werkschaftFrontendLog?.mirror(batch);
      else w.parent.postMessage({ ...envelope, ...batch }, origin);
      schedule();
    } catch { /* a detached frame or an unavailable bridge is best effort */ }
  }

  function schedule(urgent = false) {
    fatal ||= urgent;
    if (paused || !journal.pending() || (hidden(w.document) && !fatal)) return;
    if ((!fatal && timer !== undefined) || !canSend()) return;
    if (fatal && Date.now() - lastFatal >= 10_000) flush();
    else if (!hidden(w.document) && timer === undefined) timer = w.setTimeout(flush, 100);
  }

  if (top) {
    log.relayEnabled = enabled;
    w.addEventListener("message", receive);
  } else {
    log.resumeRelay = () => schedule();
  }
  return {
    syncSession() {
      if (top) return;
      const rid = sessionId(w, origin);
      if (rid === session) return;
      // A same-document switch keeps the cursor but drops unsent old deltas.
      journal.discard();
      session = rid;
      fatal = false;
    },
    schedule, cancel,
    pause() { paused = true; cancel(); },
    resume() { paused = false; schedule(); },
    dispose() {
      paused = true;
      cancel();
      w.removeEventListener("message", receive);
      delete log.documentId;
      delete log.relayEnabled;
      delete log.resumeRelay;
    },
  };
}
