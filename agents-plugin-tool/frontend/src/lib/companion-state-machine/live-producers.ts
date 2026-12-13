// Browser DOM/event producer binder for the companion state machine.
// Reduces every DOM, route, focus, pointer, scroll, away and scenery input to
// bounded metadata enums/counts/booleans with zero new timers.
import {
  adaptWeatherMetadata, normalizeRouteKind, normalizeWindowMode,
} from "./live-signals.ts";
import { layoutSchedulerFor } from "../layout-scheduler.ts";
import type { LayoutScheduler } from "../layout-scheduler.ts";
import type { HoverZone, RouteKind } from "./types.ts";

export interface LiveProducerCompanion {
  stateMachine?: {
    reportMetadata?: (patch: Record<string, unknown>) => void;
    reportSignal?: (kind: string, payload?: unknown) => boolean;
    syncVisibility?: (S: unknown) => void;
  };
  focus?: {
    away?: () => boolean;
    subscribe?: (fn: (away: boolean) => void) => () => void;
  };
}

export interface LiveProducerStage {
  doc?: Document | null;
  root?: HTMLElement | null;
  rail?: HTMLElement | null;
  node?: HTMLElement | null;
  frameElement?: HTMLIFrameElement | null;
  state?: { routeKind?: string } | null;
  currentConfig?: { windowMode?: string; stageScene?: string; stageSceneTod?: string } | null;
  companionHover?: boolean;
  userAway?: boolean;
  unreadCount?: number;
}

export interface LiveProducerEnv {
  document?: Document | null;
  window?: Window | null;
  now?: () => number;
  MutationObserver?: typeof MutationObserver;
}

type ClosestTarget = {
  closest?: (selector: string) => unknown;
  contains?: (other: unknown) => boolean;
  tagName?: string;
};

let nextProducerOwner = 0;

const STAGE_SEL = ".ws-companion, #rail-companion-slot, .rail-companion-window";
const COMPOSER_SEL = "#composer, #companion-messenger, .ws-cm-popup, .cbox";
const WHITEBOARD_SEL = "#r-board, #bcol, #bgal, .board, [data-board], [data-whiteboard]";
const RAIL_SEL = "#rail, .rail, #rlist";
const SCROLL_VELOCITY_MAX_DT_MS = 500;
// 4,000 px/s maps to the +/-100 scrollVelocity saturation limit.
const SCROLL_PX_PER_SEC_SCALE = 40;

function safeFrameDocument(frame: HTMLIFrameElement | null | undefined): Document | null {
  if (!frame) return null;
  try {
    return frame.contentDocument || null;
  } catch {
    return null;
  }
}

function closestMatch(target: ClosestTarget, selector: string): boolean {
  if (typeof target.closest !== "function") return false;
  try {
    return Boolean(target.closest(selector));
  } catch {
    return false;
  }
}

function nodeContains(parent: unknown, child: unknown): boolean {
  if (!parent || !child) return false;
  if (parent === child) return true;
  const p = parent as ClosestTarget;
  return typeof p.contains === "function" && Boolean(p.contains(child));
}

export function classifyHoverZone(target: unknown, S?: LiveProducerStage | null): HoverZone {
  if (!target || typeof target !== "object") return "none";
  const el = target as ClosestTarget;
  if (nodeContains(S?.node, el) || closestMatch(el, STAGE_SEL)) return "stage";
  if (closestMatch(el, COMPOSER_SEL)) return "composer";
  if (closestMatch(el, WHITEBOARD_SEL)) return "whiteboard";
  if (nodeContains(S?.rail, el) || closestMatch(el, RAIL_SEL)) return "rail";
  return "none";
}

export function computeScrollVelocity(
  prevTop: number,
  prevAt: number,
  nextTop: number,
  nextAt: number,
): number {
  const dt = nextAt - prevAt;
  if (!Number.isFinite(dt) || dt <= 0 || dt >= SCROLL_VELOCITY_MAX_DT_MS) return 0;
  const delta = nextTop - prevTop;
  if (!Number.isFinite(delta) || delta === 0) return 0;
  const pxPerSec = (delta * 1000) / dt;
  return pxPerSec / SCROLL_PX_PER_SEC_SCALE;
}

export function readLiveRoute(
  doc: Document | null | undefined,
  win: Window | null | undefined,
  S?: LiveProducerStage | null,
): RouteKind {
  const root = doc?.documentElement;
  const mode = root?.getAttribute?.("data-mode") || "";
  let pathname = "";
  try {
    pathname = typeof win?.location?.pathname === "string" ? win.location.pathname : "";
  } catch {
    pathname = "";
  }
  const settingsEl = doc?.getElementById?.("workflow-settings") as (HTMLElement & { open?: boolean }) | null;
  const settingsOpen = Boolean(
    settingsEl?.open || settingsEl?.hasAttribute?.("open") || S?.state?.routeKind === "settings",
  );
  const frameDoc = safeFrameDocument(S?.frameElement);
  const overview = Boolean(
    frameDoc?.documentElement?.hasAttribute?.("data-overview") ||
    root?.hasAttribute?.("data-overview"),
  );
  const grid = frameDoc?.getElementById?.("grid") || doc?.getElementById?.("grid");
  const tab = grid?.getAttribute?.("data-tab") || "";
  return normalizeRouteKind({ mode, pathname, settingsOpen, overview, tab });
}

export function readLiveUiSnapshot(
  doc: Document | null | undefined,
  win: Window | null | undefined,
  S?: LiveProducerStage | null,
) {
  const visible = doc ? !doc.hidden : true;
  const focused = visible && (doc && typeof doc.hasFocus === "function" ? Boolean(doc.hasFocus()) : visible);
  const railMode = S?.rail?.dataset?.companionWindowMode ?? S?.rail?.getAttribute?.("data-companion-window-mode");
  const windowMode = normalizeWindowMode(railMode ?? S?.currentConfig?.windowMode);
  return {
    windowMode,
    routeKind: readLiveRoute(doc, win, S),
    focused,
    visible,
    away: Boolean(S?.userAway),
    hover: (S?.companionHover ? "stage" : "none") as HoverZone,
  };
}

function readWeatherAdapted(win: Window | null | undefined): unknown {
  const feed = (win as unknown as { WsWeatherFeed?: { getSnapshot?: () => { adapted?: unknown } | null } } | null)?.WsWeatherFeed;
  try {
    return feed?.getSnapshot?.()?.adapted ?? null;
  } catch {
    return null;
  }
}

function readMessengerOpen(win: Window | null | undefined): boolean | undefined {
  const messenger = (win as unknown as { WsCompanionMessenger?: { isOpen?: () => boolean } } | null)?.WsCompanionMessenger;
  if (typeof messenger?.isOpen !== "function") return undefined;
  try {
    return Boolean(messenger.isOpen());
  } catch {
    return undefined;
  }
}

export function bindLiveProducers(
  C: LiveProducerCompanion | null | undefined,
  S: LiveProducerStage | null | undefined,
  env?: LiveProducerEnv,
): () => void {
  const doc = env?.document !== undefined ? env.document : (S?.doc ?? (typeof document !== "undefined" ? document : null));
  const win = env?.window !== undefined ? env.window : (doc?.defaultView ?? (typeof window !== "undefined" ? window : null));
  const now = env?.now ?? (() => (typeof performance !== "undefined" && typeof performance.now === "function" ? performance.now() : Date.now()));
  const MO = env?.MutationObserver ?? (typeof MutationObserver === "function" ? MutationObserver : null);

  let disposed = false;
  const cleanups: Array<() => void> = [];
  const scrollOwner = "companion-scroll-" + ++nextProducerOwner;
  const shellScheduler = layoutSchedulerFor(win);
  let frameScheduler: LayoutScheduler | null = null;
  let targetSerial = 0;
  const targetKeys = new WeakMap<object, string>();
  let pendingScroll = new WeakMap<object, { at: number; scroll: boolean; endAt?: number }>();
  const scrollState = new WeakMap<object, { top: number; at: number }>();

  function reportMeta(patch: Record<string, unknown>): void {
    if (disposed) return;
    C?.stateMachine?.reportMetadata?.(patch);
  }

  function syncVis(): void {
    if (disposed) return;
    C?.stateMachine?.syncVisibility?.(S);
  }

  function addListen(
    target: EventTarget | null | undefined,
    type: string,
    handler: (ev: Event) => void,
    options?: AddEventListenerOptions,
    bucket: Array<() => void> = cleanups,
  ): void {
    if (!target || typeof target.addEventListener !== "function") return;
    target.addEventListener(type, handler as EventListener, options);
    bucket.push(() => {
      try {
        target.removeEventListener?.(type, handler as EventListener, options);
      } catch {
        // Ignore torn-down window/document errors.
      }
    });
  }

  function reportRoute(): void {
    reportMeta({ ui: { routeKind: readLiveRoute(doc, win, S) } });
  }

  function reportWindowMode(): void {
    const railMode = S?.rail?.dataset?.companionWindowMode ?? S?.rail?.getAttribute?.("data-companion-window-mode");
    const raw = railMode ?? S?.currentConfig?.windowMode;
    if (raw !== undefined) reportMeta({ ui: { windowMode: normalizeWindowMode(raw) } });
  }

  function scrollTargetOf(ev: Event, ownerDoc: Document | null | undefined): (Element & { scrollTop?: number }) | null {
    const raw = ev.target;
    if (!raw) return null;
    if (raw === ownerDoc) {
      return (ownerDoc?.scrollingElement || ownerDoc?.documentElement || null) as (Element & { scrollTop?: number }) | null;
    }
    return raw as Element & { scrollTop?: number };
  }

  function onScroll(ev: Event, ownerDoc: Document | null | undefined, ended = false): void {
    if (disposed) return;
    const target = scrollTargetOf(ev, ownerDoc);
    if (!target) return;
    if (doc?.hidden || ownerDoc?.hidden) {
      if (ended) {
        pendingScroll.delete(target);
        scrollState.delete(target);
        reportMeta({ ui: { scrollVelocity: 0 } });
      }
      return;
    }
    const scheduler = ownerDoc === doc ? shellScheduler : frameScheduler;
    if (!scheduler) return;
    const at = now();
    // Retain the scroll sample when scrollend arrives before the read flush:
    // publish its velocity first, then reset using the end-event baseline.
    const sample = ended ? (pendingScroll.get(target) ?? { at, scroll: false }) : { at, scroll: true };
    if (ended) sample.endAt = at;
    pendingScroll.set(target, sample);
    let key = targetKeys.get(target);
    if (!key) {
      key = String(++targetSerial);
      targetKeys.set(target, key);
    }
    const owner = scrollOwner + (ownerDoc === doc ? "-shell" : "-frame");
    scheduler.readPhase(() => {
      if (pendingScroll.get(target) !== sample) return;
      pendingScroll.delete(target);
      if (disposed) return;
      if (doc?.hidden || ownerDoc?.hidden) {
        scrollState.delete(target);
        if (sample.endAt !== undefined) reportMeta({ ui: { scrollVelocity: 0 } });
        return;
      }
      const rawTop = target.scrollTop;
      const top = typeof rawTop === "number" && Number.isFinite(rawTop) ? rawTop : 0;
      const prev = scrollState.get(target);
      scrollState.set(target, { top, at: sample.endAt ?? sample.at });
      if (sample.scroll && prev) reportMeta({ ui: { scrollVelocity: computeScrollVelocity(prev.top, prev.at, top, sample.at) } });
      if (sample.endAt !== undefined) reportMeta({ ui: { scrollVelocity: 0 } });
    }, { owner, key });
  }

  // Track the active same-origin session frame (if any) without timers.
  let boundFrameEl: HTMLIFrameElement | null = null;
  let boundFrameDoc: Document | null = null;
  let frameCleanups: Array<() => void> = [];

  function unbindFrame(): void {
    frameScheduler?.cancelOwner(scrollOwner + "-frame");
    frameScheduler = null;
    pendingScroll = new WeakMap();
    for (const fn of frameCleanups) fn();
    frameCleanups = [];
    boundFrameEl = null;
    boundFrameDoc = null;
  }

  function syncFrameBinding(): void {
    if (disposed) return;
    const frameEl = S?.frameElement ?? null;
    const frameDoc = safeFrameDocument(frameEl);
    if (frameEl === boundFrameEl && frameDoc === boundFrameDoc) return;
    unbindFrame();
    boundFrameEl = frameEl;
    boundFrameDoc = frameDoc;
    if (frameEl) {
      addListen(frameEl, "load", () => {
        syncFrameBinding();
        reportRoute();
      }, undefined, frameCleanups);
    }
    if (!frameDoc) return;
    frameScheduler = layoutSchedulerFor(frameDoc.defaultView) ?? shellScheduler;
    addListen(frameDoc, "pointerover", ev => {
      reportMeta({ ui: { hover: classifyHoverZone(ev.target, S) } });
    }, { passive: true }, frameCleanups);
    addListen(frameDoc, "scroll", ev => onScroll(ev, frameDoc), { passive: true, capture: true }, frameCleanups);
    addListen(frameDoc, "scrollend", ev => onScroll(ev, frameDoc, true), { passive: true, capture: true }, frameCleanups);
    if (MO) {
      const frameObs = new MO(() => reportRoute());
      if (frameDoc.documentElement) {
        frameObs.observe(frameDoc.documentElement, { attributes: true, attributeFilter: ["data-overview", "data-mode"] });
      }
      const grid = frameDoc.getElementById?.("grid");
      if (grid) {
        frameObs.observe(grid, { attributes: true, attributeFilter: ["data-tab"] });
      }
      frameCleanups.push(() => frameObs.disconnect());
    }
  }

  // Initial silent hydration so ctx starts with real metadata without spurious events
  // or overwriting values already queued by earlier producers.
  const initialUi = readLiveUiSnapshot(doc, win, S);
  const initialAway = Boolean(C?.focus?.away?.() ?? initialUi.away);
  const hasWindowMode = (S?.rail?.dataset?.companionWindowMode ?? S?.rail?.getAttribute?.("data-companion-window-mode") ?? S?.currentConfig?.windowMode) !== undefined;
  const uiPatch: Record<string, unknown> = {
    routeKind: initialUi.routeKind,
    focused: initialUi.focused,
    visible: initialUi.visible,
    away: initialAway,
    hover: initialUi.hover,
    scrollVelocity: 0,
    silent: true,
  };
  if (hasWindowMode) uiPatch.windowMode = initialUi.windowMode;
  const initialPatch: Record<string, unknown> = { ui: uiPatch };

  const rawWeather = readWeatherAdapted(win);
  const sceneryPatch: Record<string, unknown> = { silent: true };
  if (S?.currentConfig?.stageScene) sceneryPatch.sceneKind = S.currentConfig.stageScene;
  if (S?.currentConfig?.stageSceneTod) sceneryPatch.timeOfDayPreset = S.currentConfig.stageSceneTod;
  if (rawWeather !== null) Object.assign(sceneryPatch, adaptWeatherMetadata(rawWeather));
  if (Object.keys(sceneryPatch).length > 1) initialPatch.scenery = sceneryPatch;

  const messengerOpen = readMessengerOpen(win);
  const messengerPatch: Record<string, unknown> = { silent: true };
  if (messengerOpen !== undefined) messengerPatch.open = messengerOpen;
  if (typeof S?.unreadCount === "number" && Number.isFinite(S.unreadCount)) messengerPatch.unreadCount = S.unreadCount;
  if (Object.keys(messengerPatch).length > 1) initialPatch.messenger = messengerPatch;

  reportMeta(initialPatch);
  syncVis();

  // Window focus & visibility.
  addListen(win, "focus", () => {
    reportMeta({ ui: { focused: !(doc?.hidden) } });
    syncVis();
  });
  addListen(win, "blur", () => {
    const active = doc?.activeElement as ClosestTarget | null | undefined;
    const inFrame = active?.tagName === "IFRAME" && typeof doc?.hasFocus === "function" && Boolean(doc.hasFocus());
    reportMeta({ ui: { focused: inFrame } });
    syncVis();
  });
  addListen(doc, "ws-shell-focus", () => {
    reportMeta({ ui: { focused: !(doc?.hidden) } });
    syncVis();
  });
  addListen(doc, "visibilitychange", () => {
    const visible = doc ? !doc.hidden : true;
    const focused = visible && (doc && typeof doc.hasFocus === "function" ? Boolean(doc.hasFocus()) : visible);
    reportMeta({ ui: { visible, focused } });
    syncVis();
  });

  // Route, overview, settings modal, and tab switches.
  addListen(doc, "ws-shell-route", () => {
    syncFrameBinding();
    reportRoute();
    syncVis();
  });
  addListen(win, "popstate", reportRoute);
  addListen(win, "hashchange", reportRoute);

  // Hover zone & stage click (character poke is reported by knockBody).
  addListen(doc, "pointerover", ev => {
    syncFrameBinding();
    reportMeta({ ui: { hover: classifyHoverZone(ev.target, S) } });
  }, { passive: true });
  addListen(doc?.documentElement, "pointerleave", () => {
    reportMeta({ ui: { hover: "none" } });
  }, { passive: true });
  addListen(S?.node, "click", ev => {
    const target = ev.target as ClosestTarget | null | undefined;
    if (target && closestMatch(target, ".ws-companion-character")) return;
    reportMeta({ pointer: { hover: "stage", action: "click" } });
  });

  // Scroll velocity (event-driven, zero timers).
  addListen(doc, "scroll", ev => onScroll(ev, doc), { passive: true, capture: true });
  addListen(doc, "scrollend", ev => onScroll(ev, doc, true), { passive: true, capture: true });

  // DOM attribute observers for modal/tab/windowMode/visibility state.
  if (MO) {
    const obs = new MO(() => {
      syncFrameBinding();
      reportRoute();
      reportWindowMode();
      syncVis();
    });
    if (doc?.documentElement) {
      obs.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-overview", "data-mode", "data-rail-collapsed"] });
    }
    const settingsEl = doc?.getElementById?.("workflow-settings");
    if (settingsEl) {
      obs.observe(settingsEl, { attributes: true, attributeFilter: ["open"] });
    }
    const localGrid = doc?.getElementById?.("grid");
    if (localGrid) {
      obs.observe(localGrid, { attributes: true, attributeFilter: ["data-tab"] });
    }
    if (S?.rail) {
      obs.observe(S.rail, { attributes: true, attributeFilter: ["data-companion-window-mode", "data-companion-dock"] });
    }
    if (S?.node) {
      obs.observe(S.node, { attributes: true, attributeFilter: ["data-dock"] });
    }
    cleanups.push(() => obs.disconnect());
  }

  // Away reporter subscription.
  const stopAway = C?.focus?.subscribe?.(away => {
    reportMeta({ ui: { away: Boolean(away) } });
    syncVis();
  });
  if (typeof stopAway === "function") cleanups.push(stopAway);

  syncFrameBinding();

  return () => {
    if (disposed) return;
    disposed = true;
    shellScheduler?.cancelOwner(scrollOwner + "-shell");
    unbindFrame();
    for (const fn of cleanups) fn();
    cleanups.length = 0;
  };
}
