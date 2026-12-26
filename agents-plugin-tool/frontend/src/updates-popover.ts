// Unified Updates popover (bottom bar `#upbtn` → `#upop`). Two live sections:
// the Desktop Shell updater, filled client-side from the Electron bridge (and
// omitted in plain browsers), and the harness CLIs, read from the daemon's
// local-only /api/updates routes. The header count covers only updates that
// are actually available. Fetches: once after load (deferred to idle), on
// every open, and on becoming visible when the last fetch is over an hour
// old; no polling (the daemon owns the 24h remote cache). Harness stop and
// update run only from explicit clicks against the dry-run plan shown, and
// nothing retries a mutation on its own.

import { layoutSchedulerFor } from "./lib/layout-scheduler.ts";
import { createUpdatesClient, type FetchLike, type UpdatesClient } from "./lib/updates-api.ts";
import { desktopApiOf, mountDesktopBridge, type DesktopBridge, type ToastApi } from "./lib/updates-desktop.ts";
import {
  classifyFailure,
  desktopView,
  fetchIsStale,
  harnessRowKind,
  planMatches,
  updateCount,
  type HarnessUpdate,
  type UpdatesPayload,
} from "./lib/updates-model.ts";
import { renderPopover, type HarnessUi, type Translate } from "./lib/updates-view.ts";

const OWNER = "updates-popover";
const COPIED_MS = 2000;
const NARROW_PX = 600;

// Window.wsT is declared globally (settings-transfer.ts); it may still be
// missing at runtime on a page that loaded no i18n table.
interface UpdatesWindow extends Window {
  WsToast?: ToastApi;
  werkschaftDesktop?: { update?: unknown };
  wsUpdatesPopoverMounted?: boolean;
}

export function mountUpdatesPopover(win: UpdatesWindow, fetchImpl: FetchLike): void {
  if (win.top !== win || win.wsUpdatesPopoverMounted) return;
  const doc = win.document;
  const btn = doc.getElementById("upbtn") as HTMLButtonElement | null;
  const cnt = doc.getElementById("upcnt");
  const pop = doc.getElementById("upop");
  win.wsUpdatesPopoverMounted = true;
  const t: Translate = (key, ...args) => (typeof win.wsT === "function" ? win.wsT(key, ...args) : key);
  const local = doc.documentElement.hasAttribute("data-sysopen") && !!btn;
  const client: UpdatesClient = createUpdatesClient(fetchImpl);

  let payload: UpdatesPayload | null = null;
  let loadFailed = false;
  let checking = false;
  let lastFetchAt = 0;
  // Payload answers apply in request order: a slower, older answer never
  // replaces a newer one (or a harness merged from an update answer).
  let payloadSeq = 0;
  let appliedSeq = 0;
  let opSeq = 0;
  let canaryOpen = false;
  let bridge: DesktopBridge | null = null;
  let placeGen = 0;
  const uiMap = new Map<string, HarnessUi & { op: number; copyTimer: number }>();
  const ui = (name: string): HarnessUi & { op: number; copyTimer: number } => {
    let u = uiMap.get(name);
    if (!u) {
      u = { stage: "idle", plan: null, failure: null, copied: false, stale: false, op: 0, copyTimer: 0 };
      uiMap.set(name, u);
    }
    return u;
  };
  const harness = (name: string): HarnessUpdate | undefined => payload?.harnesses.find(h => h.name === name);
  const isOpen = (): boolean => !!pop && !pop.hidden;

  function syncButton(): void {
    if (!btn) return;
    btn.hidden = !(local || bridge);
    const n = updateCount(payload, bridge ? bridge.state().phase : null);
    if (cnt) {
      cnt.hidden = n === 0;
      cnt.textContent = n ? String(n) : "";
    }
    // The icon-only bar shows the count as a dot, so the tooltip names it too.
    const name = n ? t("js.updates.count", n) : t("js.updates.title");
    btn.setAttribute("aria-label", name);
    btn.title = name;
  }

  function render(): void {
    syncButton();
    if (!pop || !isOpen()) return;
    const focused = doc.activeElement instanceof HTMLElement && pop.contains(doc.activeElement) ? doc.activeElement : null;
    const fa = focused?.dataset.a || "", fn = focused?.dataset.n || "";
    const ds = bridge ? bridge.state() : null;
    const frag = renderPopover(doc, {
      now: Date.now(),
      checking,
      local,
      payload,
      loadFailed,
      desktop: ds ? { running: ds.running, view: desktopView({ phase: ds.phase, state: ds.state, running: ds.running, runningCanary: ds.runningCanary, caps: ds.caps, canaryOpen }) } : null,
      ui,
    }, t);
    pop.replaceChildren(frag);
    if (fa) {
      const sel = "[data-a=\"" + CSS.escape(fa) + "\"]" + (fn ? "[data-n=\"" + CSS.escape(fn) + "\"]" : "");
      const again = pop.querySelector<HTMLElement>(sel);
      (again && !(again as HTMLButtonElement).disabled ? again : pop).focus({ preventScroll: true });
    }
    schedulePlace();
  }

  function schedulePlace(): void {
    if (!pop || !btn) return;
    const s = layoutSchedulerFor(win);
    if (!s) return;
    const gen = ++placeGen;
    s.readPhase(() => {
      if (gen !== placeGen || !isOpen()) return;
      const r = btn.getBoundingClientRect();
      const vw = doc.documentElement.clientWidth || win.innerWidth;
      const vh = doc.documentElement.clientHeight || win.innerHeight;
      const w = pop.offsetWidth;
      const m = 8, gap = 6;
      const narrow = vw <= NARROW_PX;
      const left = narrow ? m : Math.max(m, Math.min(Math.round(r.left - 4), vw - w - m));
      const bottom = Math.round(vh - r.top + gap);
      const maxH = Math.max(160, Math.floor(r.top - gap - m));
      s.writePhase(() => {
        if (gen !== placeGen || !isOpen()) return;
        pop.style.left = left + "px";
        pop.style.right = narrow ? m + "px" : "";
        pop.style.bottom = bottom + "px";
        pop.style.maxHeight = maxH + "px";
        pop.toggleAttribute("data-narrow", narrow);
        pop.setAttribute("data-placed", "");
      }, { owner: OWNER, key: "place", gen });
    }, { owner: OWNER, key: "place", gen });
  }

  function applyPayload(p: UpdatesPayload): void {
    payload = p;
    loadFailed = false;
    for (const [name, u] of uiMap) {
      if (u.stage === "plan" && !planMatches(u.plan, harness(name))) {
        u.stage = "idle";
        u.plan = null;
        u.stale = true;
      }
    }
  }

  async function fetchStatus(): Promise<void> {
    if (!local) return;
    const seq = ++payloadSeq;
    lastFetchAt = Date.now();
    const r = await client.status();
    if (seq <= appliedSeq) return;
    appliedSeq = seq;
    if (r.ok) applyPayload(r.data);
    else if (!payload) loadFailed = true;
    render();
  }

  async function checkNow(): Promise<void> {
    if (!local || checking) return;
    checking = true;
    render();
    const seq = ++payloadSeq;
    lastFetchAt = Date.now();
    const r = await client.check();
    checking = false;
    if (seq > appliedSeq) {
      appliedSeq = seq;
      if (r.ok) applyPayload(r.data);
      else if (!payload) loadFailed = true;
    }
    render();
  }

  async function openPlan(name: string): Promise<void> {
    const h = harness(name);
    if (!h) return;
    const u = ui(name);
    const op = ++opSeq;
    Object.assign(u, { op, stage: "planning", plan: null, failure: null, stale: false });
    render();
    const r = await client.plan(h);
    if (u.op !== op) return;
    if (r.ok) Object.assign(u, { stage: "plan", plan: r.data });
    else Object.assign(u, { stage: "idle", failure: classifyFailure(r.error) });
    render();
  }

  async function confirmPlan(name: string): Promise<void> {
    const u = ui(name), h = harness(name), plan = u.plan;
    if (u.stage !== "plan" || !h || !planMatches(plan, h)) {
      Object.assign(u, { stage: "idle", plan: null, stale: true });
      render();
      return;
    }
    const auto = harnessRowKind(h, payload ? payload.platform : "") === "auto";
    const op = ++opSeq;
    Object.assign(u, { op, stage: "stopping", plan: null, failure: null, stale: false });
    render();
    const stopped = await client.stop(plan);
    if (u.op !== op) return;
    if (!stopped.ok) {
      Object.assign(u, { stage: "idle", failure: classifyFailure(stopped.error) });
      render();
      return;
    }
    if (!auto) {
      u.stage = "stopped";
      render();
      return;
    }
    u.stage = "updating";
    render();
    const updated = await client.update(name);
    if (u.op !== op) return;
    if (!updated.ok) {
      Object.assign(u, { stage: "idle", failure: classifyFailure(updated.error) });
      render();
      return;
    }
    u.stage = "idle";
    if (payload) {
      // The update answer is the freshest view of this harness: drop older
      // in-flight reads, then rescan for the rest.
      appliedSeq = ++payloadSeq;
      payload = { ...payload, harnesses: payload.harnesses.map(x => (x.name === name ? updated.data : x)) };
    }
    render();
    void fetchStatus();
  }

  function copyCommand(name: string): void {
    const h = harness(name), u = ui(name);
    const cmd = u.failure?.kind === "manual" && u.failure.detail ? u.failure.detail : h?.cmd || "";
    if (!cmd) return;
    const done = (): void => {
      u.copied = true;
      win.clearTimeout(u.copyTimer);
      u.copyTimer = win.setTimeout(() => { u.copied = false; render(); }, COPIED_MS);
      render();
    };
    const clip = win.navigator.clipboard;
    if (clip && typeof clip.writeText === "function") clip.writeText(cmd).then(done, () => {});
  }

  function onAction(a: string, n: string): void {
    const api = bridge ? bridge.api : null;
    // Desktop commands run synchronously inside this click: the preload drops
    // them without transient user activation.
    switch (a) {
      case "check":
        if (api && typeof api.check === "function") api.check();
        void checkNow();
        return;
      case "d-check": if (api && typeof api.check === "function") api.check(); return;
      case "d-download": if (api && typeof api.download === "function") api.download(); return;
      case "d-restart": if (api && typeof api.restart === "function") api.restart(); return;
      case "d-stable": if (api && typeof api.backToStable === "function") api.backToStable(); return;
      case "c-open": canaryOpen = true; render(); return;
      case "c-cancel": canaryOpen = false; render(); return;
      case "c-check":
        canaryOpen = false;
        if (api && typeof api.checkCanary === "function") api.checkCanary();
        render();
        return;
      case "h-plan": void openPlan(n); return;
      case "h-cancel": Object.assign(ui(n), { stage: "idle", plan: null }); render(); return;
      case "h-go": void confirmPlan(n); return;
      case "h-copy": copyCommand(n); return;
    }
  }

  function open(): void {
    if (!pop || !btn) return;
    pop.removeAttribute("data-placed");
    pop.hidden = false;
    btn.setAttribute("aria-expanded", "true");
    render();
    void fetchStatus();
  }

  function close(focusButton: boolean): void {
    if (!pop || !btn || !isOpen()) return;
    pop.hidden = true;
    btn.setAttribute("aria-expanded", "false");
    canaryOpen = false;
    if (focusButton) btn.focus({ preventScroll: true });
  }

  function mountDesktop(): void {
    if (bridge) return;
    const api = desktopApiOf(win, win);
    if (!api) return;
    bridge = mountDesktopBridge(api, win.WsToast || null, t, render, url => { win.open(url, "_blank", "noopener"); });
    const card = doc.querySelector("#gmenu .gmenu");
    if (card && btn && !card.querySelector(".up-gnote")) {
      const note = doc.createElement("span");
      note.className = "up-gnote";
      note.textContent = t("js.updates.gmenu.note");
      card.insertBefore(note, card.querySelector(":scope > .gn"));
    }
    render();
  }

  win.addEventListener("werkschaft-update-ready", mountDesktop);
  mountDesktop();
  syncButton();
  if (!btn || !pop) return;

  btn.addEventListener("click", () => { if (isOpen()) close(false); else open(); });
  pop.addEventListener("click", e => {
    const target = e.target instanceof Element ? e.target.closest<HTMLElement>("[data-a]") : null;
    if (!target || !pop.contains(target) || (target as HTMLButtonElement).disabled) return;
    onAction(target.dataset.a || "", target.dataset.n || "");
  });
  doc.addEventListener("click", e => {
    if (!isOpen()) return;
    const target = e.target instanceof Node ? e.target : null;
    if (target && (pop.contains(target) || btn.contains(target))) return;
    close(false);
  }, true);
  doc.addEventListener("keydown", e => {
    if (e.key === "Escape" && isOpen()) close(true);
  });
  // A click inside a framed panel never reaches this document; the window
  // loses focus to the frame instead.
  win.addEventListener("blur", () => {
    win.setTimeout(() => { if (doc.activeElement instanceof HTMLIFrameElement) close(false); }, 0);
  });
  win.addEventListener("resize", () => { if (isOpen()) schedulePlace(); });
  doc.addEventListener("visibilitychange", () => {
    if (doc.visibilityState === "visible" && fetchIsStale(Date.now(), lastFetchAt)) void fetchStatus();
  });
  if (local) {
    const idle = (): void => {
      const ric = (win as { requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number }).requestIdleCallback;
      if (typeof ric === "function") ric.call(win, () => { void fetchStatus(); }, { timeout: 5000 });
      else win.setTimeout(() => { void fetchStatus(); }, 0);
    };
    if (doc.readyState === "complete") idle();
    else win.addEventListener("load", idle, { once: true });
  }
}

mountUpdatesPopover(window as UpdatesWindow, (input, init) => window.fetch(input, init));
