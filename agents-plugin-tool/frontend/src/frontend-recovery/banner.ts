/* Early non-intrusive recovery banner for fatal boot failures and uncaught-error
   bursts. Built as a standalone classic IIFE (recovery-banner-classic.mjs) and
   appended synchronously after dashboard-frontend-capture.js in CaptureScript so
   it can render controls even when the core bundle, stylesheets, or i18n fail
   to initialize. */

interface RecoveryDumpResult {
  via?: string;
  path?: string;
  name?: string;
  bytes?: number;
}

interface RecoveryBannerOptions {
  reason?: string;
}

interface RecoveryBannerAPI {
  show: (opts?: RecoveryBannerOptions) => void;
  dismiss: () => void;
  isVisible: () => boolean;
}

interface RecoveryWindow extends Window {
  WsFrontendRecoveryBanner?: RecoveryBannerAPI;
  WsFrontendLog?: {
    beforeReload?: () => void;
  };
  WsRecoveryDump?: {
    run?: () => Promise<RecoveryDumpResult | null>;
  };
  frontendDumpTrigger?: () => Promise<RecoveryDumpResult | null>;
}

interface RecoveryI18nHost {
  wsI18n?: {
    lang?: string;
    t?: Record<string, string>;
  };
  wsT?: (key: string, ...args: string[]) => string;
}

(function () {
  "use strict";

  const w = typeof window !== "undefined" ? (window as RecoveryWindow) : undefined;
  if (!w || w.WsFrontendRecoveryBanner) return;

  const doc = w.document;
  if (!doc) return;

  const STYLE_ID = "ws-recovery-banner-style";
  const HOST_ID = "ws-recovery-banner-host";
  const BANNER_ID = "ws-recovery-banner";
  const DASH_BANNER_ID = "dash-banner";

  const CSS_TEXT = [
    ':where(#dash-banner[data-ws-recovery="1"]){display:flex;justify-content:center;position:relative;z-index:40;margin:8px 12px;pointer-events:auto}',
    ':where(#dash-banner[data-ws-recovery="1"][hidden]){display:none}',
    '#dash-banner[data-ws-recovery="1"]{background:transparent;color:inherit;box-shadow:none;padding:0;border-radius:0;font-weight:400;text-align:start}',
    ".ws-rb-host{position:fixed;top:10px;left:12px;right:12px;z-index:2147483647;display:flex;justify-content:center;pointer-events:none}",
    ":root[data-dash-banner] .ws-rb-host{top:calc(var(--toph,36px) + var(--topgap,0px) + var(--account-banner-space,0px) + var(--daemon-confirm-space,0px) + var(--dash-banner-height,36px) + 10px)}",
    ".ws-rb-host[hidden]{display:none}",
    ".ws-rb{--ws-rb-bg:var(--wb-card,#1e2024);--ws-rb-fg:var(--wb-fg,#e7e7e4);--ws-rb-muted:var(--wb-muted,#2b2d32);--ws-rb-muted-fg:var(--wb-muted-fg,#a2a6ad);--ws-rb-primary:var(--wb-primary,#7aa2ff);--ws-rb-primary-fg:var(--wb-primary-fg,#0c1424);--ws-rb-fail:var(--wb-fail,#f0797e);--ws-rb-ok:var(--wb-ok,#6cc39a);--ws-rb-shadow:var(--wb-shadow-hi,0 2px 4px rgb(0 0 0 / .55),0 8px 22px rgb(0 0 0 / .4));--ws-rb-sans:var(--wb-sans,system-ui,-apple-system,\"Segoe UI\",Roboto,sans-serif);box-sizing:border-box;pointer-events:auto;display:flex;flex-wrap:wrap;align-items:center;gap:8px 12px;max-width:min(100%,760px);padding:8px 12px 8px 14px;border-radius:var(--wb-radius,12px);background:color-mix(in srgb,var(--ws-rb-fail) 10%,var(--ws-rb-bg));color:var(--ws-rb-fg);box-shadow:inset 3px 0 0 var(--ws-rb-fail),var(--ws-rb-shadow);font:500 13px/1.35 var(--ws-rb-sans);text-align:start}",
    ':root[data-theme="light"] .ws-rb{--ws-rb-bg:var(--wb-card,#ffffff);--ws-rb-fg:var(--wb-fg,#1b1d21);--ws-rb-muted:var(--wb-muted,#e9e8e3);--ws-rb-muted-fg:var(--wb-muted-fg,#5f646b);--ws-rb-primary:var(--wb-primary,#2b62d9);--ws-rb-primary-fg:var(--wb-primary-fg,#ffffff);--ws-rb-fail:var(--wb-fail,#c0262d);--ws-rb-ok:var(--wb-ok,#1d7348);--ws-rb-shadow:var(--wb-shadow-hi,0 2px 4px rgb(0 0 0 / .16),0 6px 18px rgb(0 0 0 / .10))}',
    ".ws-rb-copy{display:flex;flex-wrap:wrap;align-items:baseline;gap:4px 10px;min-width:0;flex:1 1 220px}",
    ".ws-rb-msg{font-weight:600;color:var(--ws-rb-fg)}",
    ".ws-rb-status{font-size:12px;color:var(--ws-rb-muted-fg);overflow-wrap:anywhere}",
    '.ws-rb-status[data-tone="ok"]{color:var(--ws-rb-ok)}',
    '.ws-rb-status[data-tone="error"]{color:var(--ws-rb-fail)}',
    ".ws-rb-status[hidden]{display:none}",
    ".ws-rb-actions{display:inline-flex;flex-wrap:wrap;align-items:center;gap:6px;flex:none;margin-left:auto}",
    ".ws-rb-btn{appearance:none;border:0;border-radius:7px;min-height:26px;padding:0 10px;background:var(--ws-rb-muted);color:var(--ws-rb-fg);font:600 12px/1 var(--ws-rb-sans);cursor:pointer;display:inline-flex;align-items:center;justify-content:center;white-space:nowrap}",
    ".ws-rb-btn[hidden]{display:none}",
    ".ws-rb-btn:hover:not(:disabled){background:color-mix(in srgb,var(--ws-rb-fg) 12%,var(--ws-rb-muted))}",
    ".ws-rb-btn:focus-visible{outline:2px solid var(--ws-rb-primary);outline-offset:2px}",
    ".ws-rb-btn:disabled{opacity:.55;cursor:not-allowed}",
    ".ws-rb-btn-primary{background:var(--ws-rb-primary);color:var(--ws-rb-primary-fg)}",
    ".ws-rb-btn-primary:hover:not(:disabled){background:color-mix(in srgb,var(--ws-rb-primary) 88%,var(--ws-rb-fg))}",
    ".ws-rb-btn-ghost{background:transparent;color:var(--ws-rb-muted-fg)}",
    ".ws-rb-btn-ghost:hover:not(:disabled){background:color-mix(in srgb,var(--ws-rb-fg) 8%,transparent);color:var(--ws-rb-fg)}",
  ].join("\n");

  let visible = false;
  let pendingShow = false;
  let waitingForDOM = false;
  let resizeObserver: ResizeObserver | null = null;
  let dashMutationObserver: MutationObserver | null = null;
  let mountedDashBanner: HTMLElement | null = null;
  let mountedFallbackHost: HTMLElement | null = null;
  let bannerCard: HTMLElement | null = null;
  let dumpButton: HTMLButtonElement | null = null;
  let statusNode: HTMLElement | null = null;
  let dumpInFlight: Promise<void> | null = null;
  let dumpScriptPromise: Promise<void> | null = null;

  function fill(template: string, args: string[]): string {
    if (args.length === 0) return template;
    return template.replace(/\{(\d+)\}/g, (match, indexStr: string) => {
      const idx = Number(indexStr);
      return idx >= 0 && idx < args.length ? (args[idx] ?? match) : match;
    });
  }

  // Only call window.wsT when the key exists in the loaded client table; on
  // pre-i18n boot failures (or subset pages without recovery keys) fall back
  // directly to plain English rather than showing raw key identifiers.
  function t(key: string, fallback: string, ...args: string[]): string {
    try {
      const host = w as RecoveryI18nHost | undefined;
      const table = host?.wsI18n?.t;
      if (typeof host?.wsT === "function" && table && Object.prototype.hasOwnProperty.call(table, key)) {
        return host.wsT(key, ...args);
      }
    } catch {
      // ignore i18n lookup errors during broken boot
    }
    return fill(fallback, args);
  }

  function tailPath(p: string): string {
    return p.length > 56 ? "…" + p.slice(-55) : p;
  }

  function briefError(err: unknown): string {
    const raw = err instanceof Error ? err.message : String(err ?? "");
    const trimmed = raw.trim();
    if (!trimmed) return "unknown error";
    return trimmed.length > 48 ? trimmed.slice(0, 47) + "…" : trimmed;
  }

  function isTopWindow(): boolean {
    try {
      return w === w?.top;
    } catch {
      return false;
    }
  }

  function canDump(): boolean {
    if (!isTopWindow()) return false;
    const root = doc.documentElement;
    return !!root && root.hasAttribute("data-sysopen");
  }

  function ensureStyle(): void {
    if (doc.getElementById(STYLE_ID)) return;
    if (typeof doc.createElement !== "function") return;
    const parent = doc.head || doc.documentElement;
    if (!parent || typeof parent.appendChild !== "function") return;
    const style = doc.createElement("style");
    style.id = STYLE_ID;
    style.textContent = CSS_TEXT;
    parent.appendChild(style);
  }

  function setStatus(text: string, tone: "info" | "ok" | "error"): void {
    if (!statusNode) return;
    statusNode.textContent = text;
    if (!text) {
      statusNode.hidden = true;
      statusNode.removeAttribute("data-tone");
      statusNode.setAttribute("role", "status");
      statusNode.setAttribute("aria-live", "polite");
      return;
    }
    statusNode.hidden = false;
    if (tone === "error") {
      statusNode.setAttribute("data-tone", "error");
      statusNode.setAttribute("role", "alert");
      statusNode.removeAttribute("aria-live");
    } else {
      if (tone === "ok") statusNode.setAttribute("data-tone", "ok");
      else statusNode.removeAttribute("data-tone");
      statusNode.setAttribute("role", "status");
      statusNode.setAttribute("aria-live", "polite");
    }
  }

  function loadRecoveryDumpScript(): Promise<void> {
    if (typeof w?.WsRecoveryDump?.run === "function") {
      return Promise.resolve();
    }
    const root = doc.documentElement;
    const dumpUrl = root?.getAttribute("data-recovery-dump")?.trim() ?? "";
    if (!dumpUrl || !dumpUrl.startsWith("/s/")) {
      return Promise.reject(new Error("unavailable"));
    }
    if (dumpScriptPromise) return dumpScriptPromise;
    const host = doc.head || doc.body || root;
    if (!host || typeof doc.createElement !== "function") {
      return Promise.reject(new Error("DOM unavailable"));
    }
    dumpScriptPromise = new Promise<void>((resolve, reject) => {
      const script = doc.createElement("script");
      script.async = true;
      script.setAttribute("data-ws-recovery-dump-loader", "1");
      script.onload = () => {
        if (typeof w?.WsRecoveryDump?.run === "function") {
          resolve();
        } else {
          dumpScriptPromise = null;
          script.remove();
          reject(new Error("unavailable"));
        }
      };
      script.onerror = () => {
        dumpScriptPromise = null;
        script.remove();
        reject(new Error("script load failed"));
      };
      script.src = dumpUrl;
      host.appendChild(script);
    });
    return dumpScriptPromise;
  }

  function setDumpBusy(busy: boolean): void {
    if (!dumpButton) return;
    dumpButton.disabled = busy;
    if (busy) dumpButton.setAttribute("aria-busy", "true");
    else dumpButton.removeAttribute("aria-busy");
  }

  function handleDumpClick(): Promise<void> {
    if (dumpInFlight) return dumpInFlight;
    if (!canDump()) {
      if (dumpButton) {
        dumpButton.hidden = true;
        dumpButton.disabled = true;
      }
      setStatus(
        t("js.recovery.banner.dump_denied", "Diagnostics dump is only available on a local top-level window."),
        "error",
      );
      return Promise.resolve();
    }

    setDumpBusy(true);
    setStatus(t("js.recovery.banner.dump_busy", "Preparing diagnostics dump…"), "info");

    const runDump = async (): Promise<void> => {
      let result: RecoveryDumpResult | null = null;
      if (typeof w?.frontendDumpTrigger === "function") {
        result = await w.frontendDumpTrigger();
        if (!canDump()) {
          throw new Error("denied");
        }
        if (!result) {
          throw new Error("failed");
        }
      } else {
        await loadRecoveryDumpScript();
        if (!canDump()) {
          throw new Error("denied");
        }
        const runFn = w?.WsRecoveryDump?.run;
        if (typeof runFn !== "function") {
          throw new Error("unavailable");
        }
        result = await runFn();
      }

      if (result && result.via === "disk" && result.path) {
        setStatus(t("js.recovery.banner.dump_saved_path", "Saved: {0}", tailPath(result.path)), "ok");
      } else if (result && result.via === "blob") {
        setStatus(t("js.recovery.banner.dump_saved", "Saved to Downloads"), "ok");
      } else if (result && result.via) {
        setStatus(t("js.recovery.banner.dump_started", "Download started"), "ok");
      } else {
        throw new Error("unavailable");
      }
    };

    const task = runDump()
      .catch((err: unknown) => {
        setStatus(t("js.recovery.banner.dump_failed", "Dump failed: {0}", briefError(err)), "error");
      })
      .finally(() => {
        if (dumpInFlight === task) {
          dumpInFlight = null;
        }
        setDumpBusy(false);
      });

    dumpInFlight = task;
    return task;
  }

  function handleReloadClick(): void {
    try {
      w?.WsFrontendLog?.beforeReload?.();
    } catch {
      // intentional reload hook is best-effort
    }
    w?.location?.reload?.();
  }

  function clearDashObservers(): void {
    if (resizeObserver) {
      resizeObserver.disconnect();
      resizeObserver = null;
    }
    if (dashMutationObserver) {
      dashMutationObserver.disconnect();
      dashMutationObserver = null;
    }
  }

  // The stream can take over synchronously, before the mutation observer runs.
  function ownsDashBanner(dash: HTMLElement, card: HTMLElement): boolean {
    return mountedDashBanner === dash && bannerCard === card &&
      doc.getElementById(DASH_BANNER_ID) === dash && dash.getAttribute("data-ws-recovery") === "1" &&
      dash.firstChild === card && dash.lastChild === card;
  }

  function releaseDashBannerOwnership(): void {
    clearDashObservers();
    const dash = mountedDashBanner;
    if (!dash) return;
    const owned = bannerCard && ownsDashBanner(dash, bannerCard);
    mountedDashBanner = null;
    if (dash.getAttribute("data-ws-recovery") === "1") dash.removeAttribute("data-ws-recovery");
    if (bannerCard?.parentNode === dash) bannerCard.remove();
    if (!owned) return;
    dash.hidden = true;
    const root = doc.documentElement;
    root?.removeAttribute("data-dash-banner");
    root?.style?.removeProperty("--dash-banner-height");
  }

  function dismiss(): void {
    pendingShow = false;
    visible = false;
    releaseDashBannerOwnership();
    if (mountedFallbackHost) {
      mountedFallbackHost.hidden = true;
      mountedFallbackHost.remove();
      mountedFallbackHost = null;
    }
    bannerCard = null;
    dumpButton = null;
    statusNode = null;
  }

  function buildCard(): HTMLElement {
    const card = doc.createElement("div");
    card.id = BANNER_ID;
    card.className = "ws-rb";
    card.setAttribute("role", "region");
    card.setAttribute("aria-label", t("js.recovery.banner.aria_label", "Dashboard recovery"));

    const copy = doc.createElement("div");
    copy.className = "ws-rb-copy";

    const msg = doc.createElement("span");
    msg.className = "ws-rb-msg";
    msg.textContent = t("js.recovery.banner.title", "A display error interrupted the page.");
    copy.appendChild(msg);

    const status = doc.createElement("span");
    status.className = "ws-rb-status";
    status.setAttribute("data-ws-recovery-status", "");
    status.setAttribute("role", "status");
    status.setAttribute("aria-live", "polite");
    status.hidden = true;
    copy.appendChild(status);
    statusNode = status;

    const actions = doc.createElement("div");
    actions.className = "ws-rb-actions";

    if (canDump()) {
      const dump = doc.createElement("button");
      dump.type = "button";
      dump.className = "ws-rb-btn ws-rb-btn-primary";
      dump.setAttribute("data-ws-recovery-action", "dump");
      dump.textContent = t("js.recovery.banner.dump", "Dump");
      dump.addEventListener("click", () => {
        void handleDumpClick();
      });
      actions.appendChild(dump);
      dumpButton = dump;
    } else {
      dumpButton = null;
    }

    const reload = doc.createElement("button");
    reload.type = "button";
    reload.className = "ws-rb-btn";
    reload.setAttribute("data-ws-recovery-action", "reload");
    reload.textContent = t("js.recovery.banner.reload", "Reload");
    reload.addEventListener("click", handleReloadClick);
    actions.appendChild(reload);

    const dismissBtn = doc.createElement("button");
    dismissBtn.type = "button";
    dismissBtn.className = "ws-rb-btn ws-rb-btn-ghost";
    dismissBtn.setAttribute("data-ws-recovery-action", "dismiss");
    dismissBtn.setAttribute("aria-label", t("js.recovery.banner.dismiss", "Dismiss"));
    dismissBtn.textContent = t("js.recovery.banner.dismiss", "Dismiss");
    dismissBtn.addEventListener("click", dismiss);
    actions.appendChild(dismissBtn);

    card.appendChild(copy);
    card.appendChild(actions);
    return card;
  }

  function observeDashBanner(dash: HTMLElement, card: HTMLElement): void {
    clearDashObservers();
    const root = doc.documentElement;
    if (root) {
      root.setAttribute("data-dash-banner", "");
    }
    if (typeof ResizeObserver === "function" && root?.style) {
      resizeObserver = new ResizeObserver((entries) => {
        const entry = entries[0];
        if (!entry || dash.hidden || !ownsDashBanner(dash, card)) return;
        const blockSize = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height;
        if (blockSize > 0) {
          root.style.setProperty("--dash-banner-height", Math.ceil(blockSize) + "px");
        }
      });
      resizeObserver.observe(dash, { box: "border-box" });
    }
    if (typeof MutationObserver === "function") {
      dashMutationObserver = new MutationObserver(() => {
        if (mountedDashBanner !== dash || bannerCard !== card) return;
        if (!ownsDashBanner(dash, card)) dismiss();
      });
      dashMutationObserver.observe(dash, { childList: true });
    }
  }

  function mountNow(): void {
    pendingShow = false;
    if (visible && bannerCard && bannerCard.isConnected) {
      return;
    }
    if (typeof doc.createElement !== "function") return;
    ensureStyle();
    releaseDashBannerOwnership();

    const card = buildCard();
    bannerCard = card;

    const dash = doc.getElementById(DASH_BANNER_ID);
    if (dash && !dash.firstChild) {
      if (mountedFallbackHost) {
        mountedFallbackHost.remove();
        mountedFallbackHost = null;
      }
      dash.setAttribute("data-ws-recovery", "1");
      dash.appendChild(card);
      dash.hidden = false;
      mountedDashBanner = dash;
      observeDashBanner(dash, card);
      visible = true;
      return;
    }

    let host = doc.getElementById(HOST_ID);
    if (!host) {
      host = doc.createElement("div");
      host.id = HOST_ID;
      host.className = "ws-rb-host";
      const parent = doc.body || doc.documentElement;
      if (!parent) return;
      if (typeof parent.prepend === "function") parent.prepend(host);
      else parent.appendChild(host);
    }
    host.textContent = "";
    host.appendChild(card);
    host.hidden = false;
    mountedFallbackHost = host;
    visible = true;
  }

  function flushPending(): void {
    waitingForDOM = false;
    if (!pendingShow) return;
    mountNow();
  }

  function show(_opts?: RecoveryBannerOptions): void {
    if (visible && bannerCard && bannerCard.isConnected) {
      return;
    }
    pendingShow = true;
    if (doc.readyState === "loading" && !doc.getElementById(DASH_BANNER_ID)) {
      if (!waitingForDOM && typeof doc.addEventListener === "function") {
        waitingForDOM = true;
        doc.addEventListener("DOMContentLoaded", flushPending, { once: true });
        w?.addEventListener?.("load", flushPending, { once: true });
      }
      return;
    }
    mountNow();
  }

  function isVisible(): boolean {
    if (!visible || !bannerCard || !bannerCard.isConnected) return false;
    if (mountedDashBanner) return !mountedDashBanner.hidden;
    if (mountedFallbackHost) return !mountedFallbackHost.hidden;
    return true;
  }

  w.WsFrontendRecoveryBanner = {
    show,
    dismiss,
    isVisible,
  };
})();
