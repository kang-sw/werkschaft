import { hidden, type RecoveryWindow } from "./capture.ts";
import type { Journal } from "./journal.ts";
import { bytes, MAX_BYTES, sanitize, type Breadcrumb, type Kind } from "./wire.ts";

export const endpoint = "/api/frontend-errors";

function localFetch(w: RecoveryWindow) {
  try {
    if (typeof w.wsIsLocalViewer !== "function" || !w.wsIsLocalViewer(w.document)) return;
    const url = new URL(w.location.href);
    if (!["localhost", "127.0.0.1", "[::1]"].includes(url.hostname) ||
        !["http:", "https:"].includes(url.protocol)) return;
    // Capture before the dashboard installs its login/reload fetch wrapper.
    return w.fetch?.bind(w);
  } catch { return; }
}

type Pending = { entry: Breadcrumb; stack?: string; urgent: boolean };

export function createReports(w: RecoveryWindow, journal: Journal) {
  const post = localFetch(w);
  const pending = new Map<Kind, Pending>();
  const last = new Map<Kind, number>();
  let inFlight = 0, keepaliveBytes = 0, remaining = 20, reset = 0;
  let paused = false, disposed = false;

  async function send({ entry, stack }: Pending) {
    let reserved = 0;
    inFlight++;
    try {
      const { kind, message, source, session, tab } = entry;
      const report = { kind, message: message.trim() || kind, source, session, tab, stack, breadcrumbs: [] as Breadcrumb[] };
      report.breadcrumbs = journal.recent(bytes(JSON.stringify(report)));
      const body = JSON.stringify(report);
      const size = bytes(body);
      if (size > MAX_BYTES) return;
      if (keepaliveBytes + size <= MAX_BYTES) {
        reserved = size;
        keepaliveBytes += size;
      }
      await post!(endpoint, {
        method: "POST", credentials: "same-origin", mode: "same-origin", redirect: "error",
        referrerPolicy: "origin", headers: { "Content-Type": "application/json" },
        keepalive: reserved > 0, body,
      });
    } catch { /* no retries, error logging or status-driven UI */ }
    finally {
      keepaliveBytes -= reserved;
      inFlight--;
      drain();
    }
  }

  function drain() {
    if (disposed || paused || !post || inFlight >= 2) return;
    const now = Date.now();
    if (now >= reset) { remaining = 20; reset = now + 60_000; }
    for (const [kind, item] of pending) {
      if (hidden(w.document) && !item.urgent) continue;
      pending.delete(kind);
      if (remaining <= 0 || now - (last.get(kind) ?? -Infinity) < 5000) continue;
      last.set(kind, now);
      remaining--;
      void send(item);
      if (inFlight >= 2) break;
    }
  }

  return {
    report(entry: Breadcrumb, stack: string | undefined, urgent: boolean) {
      if (disposed || !post) return;
      const { kind } = entry;
      if (kind === "console.error" || kind === "console.warn" || kind === "lifecycle") return;
      // Keep one incident per kind. Later noise must not replace a queued fatal or its stack.
      if (urgent || !pending.get(kind)?.urgent) {
        pending.set(kind, { entry, urgent, stack: stack ? sanitize(stack, 4096) : undefined });
      }
      drain();
    },
    pause() { paused = true; },
    resume() { paused = false; drain(); },
    dispose() { disposed = true; pending.clear(); },
  };
}
