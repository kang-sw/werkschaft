import { hidden, type Capture, type RecoveryWindow } from "./capture.ts";
import { sanitize } from "./wire.ts";

export const MARKER = "ws.dashboard.recovery.pending";

function browserTop(w: RecoveryWindow) {
  try {
    if (w !== w.top || w.document.documentElement.getAttribute("data-frame") === "1" ||
        new URL(w.location.href).searchParams.get("frame") === "1") return false;
    if (/\b(?:Electron|Werkschaft|Tauri)\b/i.test(w.navigator?.userAgent || "")) return false;
    return !["werkschaftSecondary", "werkschaftFrontendLog", "__wsDesktopCaps", "__wsDesktopTitlebar",
      "werkschaftDesktop", "wsDaemonNativeCapture", "wsDaemonNativeBrowser", "werkschaftNotify",
      "werkschaftThemeBridge", "__TAURI__", "__TAURI_INTERNALS__"].some(key => key in w);
  } catch { return false; }
}

interface Intervention {
  type: string;
  body?: { message?: string; sourceFile?: string; id?: string };
  url?: string;
}
interface Observer { observe(): void; disconnect(): void }
interface ObserverHost {
  ReportingObserver?: new (fn: (reports: Intervention[]) => void, options: { types: string[]; buffered: boolean }) => Observer;
}

export function installPostmortem(w: RecoveryWindow, log: Capture) {
  if (!browserTop(w)) return;

  function clear() {
    try { w.sessionStorage.removeItem(MARKER); } catch { /* storage blocked */ }
  }
  function arm() {
    try { w.sessionStorage.setItem(MARKER, "1"); } catch { /* storage blocked */ }
  }
  try {
    if (w.sessionStorage.getItem(MARKER) === "1") {
      clear();
      log.incident("unclean-exit", "Previous dashboard document did not unload cleanly");
    }
  } catch { /* sessionStorage may be unavailable */ }
  arm();
  log.beforeReload = clear;
  w.addEventListener("beforeunload", clear);

  let observer: Observer | undefined;
  let buffered = true;
  function suspend() {
    const previous = observer;
    observer = undefined;
    try { previous?.disconnect(); } catch { /* optional API */ }
  }
  function resume() {
    if (observer || hidden(w.document)) return;
    try {
      const Observe = (w as ObserverHost).ReportingObserver;
      if (!Observe) return;
      const current: Observer = new Observe(reports => {
        if (observer !== current || hidden(w.document)) return;
        for (const report of reports) {
          try {
            if (report.type !== "intervention") continue;
            log.incident("intervention", sanitize(report.body?.message || report.body?.id || "intervention", 1500),
              sanitize(report.body?.sourceFile || report.url || "", 512));
          } catch { /* unsupported report body */ }
        }
      }, { types: ["intervention"], buffered });
      observer = current;
      current.observe();
      buffered = false;
    } catch { suspend(); }
  }
  resume();
  return {
    suspend, resume, arm, clear,
    dispose() {
      suspend();
      w.removeEventListener("beforeunload", clear);
      delete log.beforeReload;
    },
  };
}
