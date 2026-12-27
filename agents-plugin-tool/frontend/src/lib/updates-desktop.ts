// Desktop Shell updater bridge for the Updates popover. The Electron preload
// exposes `window.werkschaftDesktop.update` (main frame only, possibly after
// page load, announced by `werkschaft-update-ready`). Its `onStatus` keeps a
// single overwritten listener, so this module is the sole subscriber: it
// mounts once, keeps the last phase/status for the popover, and raises the
// same WsToast notifications the settings menu used to. Every command is
// called synchronously from the click that asked for it (the preload drops
// commands without transient user activation), never chained after a status.

import { parsePhase, type DesktopCaps, type DesktopPhase } from "./updates-model.ts";

export interface DesktopStatus {
  state?: unknown;
  version?: unknown;
  current?: unknown;
  message?: unknown;
  skipped?: unknown;
  action?: unknown;
  limited?: unknown;
  downloadPage?: unknown;
  phase?: unknown;
}

export interface DesktopUpdateApi {
  check?: () => unknown;
  checkCanary?: () => unknown;
  backToStable?: () => unknown;
  download?: () => unknown;
  skip?: (version: string) => unknown;
  restart?: () => unknown;
  channel?: () => unknown;
  onStatus?: (cb: (s: DesktopStatus) => void) => unknown;
}

export interface ToastAction { label: string; run: () => void }
export interface ToastOptions { sticky?: boolean; dismiss?: string; actions?: ToastAction[]; kind?: string }
export interface ToastHandle { close(): void }
export interface ToastApi { show(text: string, opts?: ToastOptions): ToastHandle | null | undefined }

export type Translate = (key: string, ...args: Array<string | number>) => string;

export interface DesktopState {
  phase: DesktopPhase | null;
  state: string;
  running: string;
  runningCanary: boolean;
  caps: DesktopCaps;
}

export function capsOf(api: DesktopUpdateApi): DesktopCaps {
  return {
    canary: typeof api.checkCanary === "function",
    stable: typeof api.backToStable === "function" && typeof api.channel === "function",
  };
}

/** The bridge when it is usable from this window, else null (plain browsers, frames, older shapes). */
export function desktopApiOf(win: { werkschaftDesktop?: { update?: unknown } | undefined; top?: unknown }, self: unknown): DesktopUpdateApi | null {
  if (win.top !== self) return null;
  let api: unknown;
  try { api = win.werkschaftDesktop && win.werkschaftDesktop.update; } catch { return null; }
  if (!api || typeof api !== "object") return null;
  const u = api as DesktopUpdateApi;
  return typeof u.onStatus === "function" ? u : null;
}

/** Read `update.channel()`; current shells answer synchronously, older wrappers with a promise. */
export function readChannel(api: DesktopUpdateApi, apply: (c: { version: string; canary: boolean }) => void): void {
  if (typeof api.channel !== "function") return;
  const take = (c: unknown): void => {
    if (!c || typeof c !== "object") return;
    const r = c as { version?: unknown; canary?: unknown };
    apply({ version: typeof r.version === "string" ? r.version : "", canary: r.canary === true });
  };
  let got: unknown;
  try { got = api.channel(); } catch { return; }
  if (got && typeof (got as { then?: unknown }).then === "function") {
    (got as Promise<unknown>).then(take, () => {});
  } else take(got);
}

export interface DesktopBridge {
  readonly api: DesktopUpdateApi;
  state(): DesktopState;
}

/**
 * Subscribe once to `api.onStatus`. `changed` runs after every status (the
 * popover re-renders and recounts); the toast mapping mirrors the settings
 * menu it replaces, including Skip, download page, and stable-return copy.
 */
export function mountDesktopBridge(api: DesktopUpdateApi, toastApi: ToastApi | null, t: Translate, changed: () => void, safeUrl: (u: string) => void): DesktopBridge {
  const st: DesktopState = { phase: null, state: "", running: "", runningCanary: false, caps: capsOf(api) };
  readChannel(api, c => { st.running = c.version; st.runningCanary = c.canary; changed(); });
  let open: ToastHandle | null | undefined = null;
  const toast = (text: string, opts?: ToastOptions): void => {
    if (!toastApi) return;
    if (open) open.close();
    open = toastApi.show(text, opts);
  };
  const close = t("js.card.close");
  const call = (fn: (() => unknown) | undefined): void => { if (typeof fn === "function") fn.call(api); };
  if (typeof api.onStatus !== "function") return { api, state: () => st };
  api.onStatus(s => {
    if (!s || typeof s.state !== "string") return;
    const phase = s.phase ? parsePhase(s.phase) : null;
    if (phase) st.phase = phase;
    st.state = s.state;
    const v = String(s.version || ""), m = String(s.message || "");
    const page = typeof s.downloadPage === "string" && /^https:\/\//.test(s.downloadPage) ? s.downloadPage : "";
    const pageAct: ToastAction[] = page ? [{ label: t("js.update.downloadpage"), run: () => safeUrl(page) }] : [];
    // action names a manual channel selection (canary | stable-return); an
    // older shell never sends it, so those statuses read as before.
    const back = s.action === "stable-return", canaryAct = s.action === "canary";
    if (s.state === "available" && back) {
      // An explicit downgrade: name the stable target and the running canary
      // before anything installs. No skip: it is a one-off choice.
      toast(t("js.update.stable.available", v, String(s.current || st.running || "")), { sticky: true, dismiss: close, actions:
        page ? pageAct : [{ label: t("js.update.stable.install", v), run: () => call(api.download) }] });
    } else if (s.state === "available") {
      toast(t(canaryAct ? "js.update.canary.available" : "js.update.available", v) + (s.skipped ? " " + t("js.update.skipped") : ""), { sticky: true, dismiss: close, actions:
        (page ? pageAct : [{ label: t("js.update.install"), run: () => call(api.download) }]).concat(
          [{ label: t("js.update.skip"), run: () => { if (typeof api.skip === "function") api.skip(v); } }]) });
    } else if (s.state === "downloading") toast(t("js.update.downloading", v), { sticky: true });
    else if (s.state === "ready") {
      toast(t(back ? "js.update.stable.ready" : "js.update.ready", v), { sticky: true, dismiss: close, actions: [
        { label: t("js.update.restart"), run: () => call(api.restart) }] });
    } else if (s.state === "current" && canaryAct) toast(t(s.limited ? "js.update.canary.limited" : "js.update.canary.none"));
    else if (s.state === "current" && back) toast(t("js.update.stable.current"));
    else if (s.state === "current") toast(t("js.update.current", v));
    else if (s.state === "error") toast(m ? t(canaryAct ? "js.update.canary.failed_detail" : back ? "js.update.stable.failed_detail" : "js.update.failed_detail", m) : t(canaryAct ? "js.update.canary.failed" : back ? "js.update.stable.failed" : "js.update.failed"), { kind: "warn" });
    else if (s.state === "download-error") toast(t("js.update.downloadfailed", m), { kind: "warn", sticky: true, dismiss: close, actions: pageAct });
    else if (s.state === "apply-error") toast(t("js.update.applyfailed", m), { kind: "warn", sticky: true, dismiss: close, actions: pageAct });
    changed();
  });
  return { api, state: () => st };
}
