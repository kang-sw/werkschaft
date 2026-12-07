// Metadata-only live frontend inputs. Browser bindings supply structural
// facts here; DOM nodes, prose and opaque transport IDs never enter events.
import { count, sanitizeEvent } from "./dto.ts";
import { UPDATE_EVENTS_MAX } from "./types.ts";
import type { RouteKind, StateMachineEvent } from "./types.ts";
import { toWindowMode } from "../../companion-stage/window-geometry.ts";

type Rec = Record<string, unknown>;
const record = (v: unknown): Rec => v && typeof v === "object" && !Array.isArray(v) ? v as Rec : {};
const member = <T extends string>(v: unknown, allowed: readonly T[], fallback: T): T =>
  typeof v === "string" && allowed.includes(v as T) ? v as T : fallback;
const unit = (v: unknown): number => typeof v === "number" && Number.isFinite(v) ? Math.max(0, Math.min(1, v)) : 0;

export const LIVE_SCENES = ["cloud", "ocean", "midwater", "meadow", "city", "forest", "earth", "colosseum", "moraine", "unknown"] as const;
export const LIVE_WEATHER = ["clear", "partly_cloudy", "overcast", "fog", "rain", "thunderstorm", "snow", "unknown"] as const;
export const LIVE_TIME_PRESETS = ["auto", "day", "golden", "blue", "unknown"] as const;
const ROUTE_KINDS = ["board", "convo", "overview", "settings", "studio", "other"] as const;
const HOVER = ["none", "stage", "rail", "composer", "whiteboard"] as const;
const SURFACES = ["main-composer", "companion-messenger", "whiteboard", "none"] as const;
const STD_MOTION_PREFIX = "std:motion/";

export function normalizeMarkClipId(raw: unknown): unknown {
  if (typeof raw !== "string") return raw;
  return raw.startsWith(STD_MOTION_PREFIX) ? raw.slice(STD_MOTION_PREFIX.length) : raw;
}

export function normalizeWindowMode(raw: unknown) { return toWindowMode(raw); }

export function normalizeRouteKind(raw: unknown): RouteKind {
  const r = record(raw);
  const path = typeof r.pathname === "string" ? r.pathname : "";
  if (r.mode === "rig-studio" || path === "/companion/studio" || path.startsWith("/companion/studio/")) return "studio";
  if (path === "/settings" || r.settingsOpen === true) return "settings";
  if (r.overview === true) return "overview";
  if (r.tab === "board" || r.tab === "convo") return r.tab;
  return "other";
}

export function adaptWeatherMetadata(adapted: unknown) {
  const r = record(adapted);
  return {
    weatherKind: member(r.weather, LIVE_WEATHER, "unknown"),
    cloudCover: unit(r.coverage),
    precipitation: unit(r.precipIntensity),
  };
}

export function normalizeScenery(raw: unknown) {
  const r = record(raw);
  return {
    sceneKind: member(r.sceneKind, LIVE_SCENES, "unknown"),
    weatherKind: member(r.weatherKind, LIVE_WEATHER, "unknown"),
    cloudCover: unit(r.cloudCover),
    precipitation: unit(r.precipitation),
    timeOfDayPreset: member(r.timeOfDayPreset, LIVE_TIME_PRESETS, "unknown"),
  };
}

/** Called inside the alert controller, before its list leaves that module. */
export function summarizeLiveAlerts(alerts: readonly { urgency?: unknown }[], lastUrgency: unknown = "normal") {
  return {
    activeCount: count(alerts.length),
    activeAlarmCount: count(alerts.filter(a => a.urgency === "alarm").length),
    urgentActive: alerts.some(a => a.urgency === "alarm"),
    lastUrgency: member(lastUrgency, ["normal", "alarm"], "normal"),
  };
}

export function scrollVelocityBucket(raw: unknown): number {
  if (typeof raw !== "number" || !Number.isFinite(raw)) return 0;
  // Integer buckets keep small wheel/touch jitter out of the 20 Hz stream.
  return Math.round(Math.max(-100, Math.min(100, raw)));
}

export function translateUpdateClassic(kind: string, atMs: number, input: unknown): StateMachineEvent | null {
  const data = record(input);
  const mapping: Record<string, string> = {
    "session.compacted": "session:compacted", "session.streaming": "session:streaming",
    "mail.send": "mail:sent", "daemon.reloaded": "daemon:reloaded",
  };
  if (kind === "user.typing") return sanitizeEvent({ kind: "user:typing_activity", atMs, payload: record(data.typing) });
  const target = mapping[kind];
  return target ? sanitizeEvent({ kind: target, atMs, payload: {} }) : null;
}

function isPointerHoverEvent(ev: StateMachineEvent): boolean {
  if (ev.kind !== "ui:pointer") return false;
  const action = ev.payload.action;
  return action === undefined || action === "hover";
}

/**
 * Enqueues an event into one 20 Hz update batch, keeping only the latest
 * ui:pointer hover change and the latest ui:scroll within the batch while
 * preserving discrete click/poke impulses and capping at `max` (oldest dropped).
 */
export function coalesceUpdateEvents(
  queue: StateMachineEvent[],
  next: StateMachineEvent,
  max: number = UPDATE_EVENTS_MAX,
): { dropped: number } {
  const limit = Math.max(1, Math.floor(max));
  if (next.kind === "ui:scroll") {
    for (let i = queue.length - 1; i >= 0; i--) {
      if (queue[i]!.kind === "ui:scroll") queue.splice(i, 1);
    }
  } else if (isPointerHoverEvent(next)) {
    for (let i = queue.length - 1; i >= 0; i--) {
      if (isPointerHoverEvent(queue[i]!)) queue.splice(i, 1);
    }
  }
  queue.push(next);
  let dropped = 0;
  while (queue.length > limit) {
    queue.shift();
    dropped++;
  }
  return { dropped };
}

export type LiveSignalReportOptions = { silent?: boolean };

export function createLiveSignals(emit: (event: StateMachineEvent) => void, now: () => number = Date.now) {
  let alerts = summarizeLiveAlerts([]);
  let messenger = { open: false, unreadCount: 0 };
  let ui = {
    windowMode: normalizeWindowMode(undefined), routeKind: normalizeRouteKind(undefined),
    focused: false, visible: true, away: false, hover: "none" as typeof HOVER[number], scrollVelocity: 0,
  };
  let scenery = normalizeScenery(undefined);
  let armedCount: number | null = null;
  let markFrame: unknown, frameMarks = 0, droppedMarks = 0;
  const markTimes: number[] = [];

  function event(kind: string, payload: unknown = {}, atMs = now()): boolean {
    const clean = sanitizeEvent({ kind, payload, atMs });
    if (!clean) return false;
    emit(clean);
    return true;
  }

  function report(topic: string, raw: unknown, opts?: LiveSignalReportOptions): void {
    const r = record(raw);
    const silent = opts?.silent === true || r.silent === true;
    if (topic === "ui") {
      const prev = ui;
      const nextRouteKind = r.routeKind !== undefined
        ? member(r.routeKind, ROUTE_KINDS, "other")
        : (r.route !== undefined ? normalizeRouteKind(r.route) : prev.routeKind);
      ui = {
        windowMode: r.windowMode === undefined ? prev.windowMode : normalizeWindowMode(r.windowMode),
        routeKind: nextRouteKind,
        focused: r.focused === undefined ? prev.focused : r.focused === true,
        visible: r.visible === undefined ? prev.visible : r.visible === true,
        away: r.away === undefined ? prev.away : r.away === true,
        hover: r.hover === undefined ? prev.hover : member(r.hover, HOVER, "none"),
        scrollVelocity: r.scrollVelocity === undefined ? prev.scrollVelocity : scrollVelocityBucket(r.scrollVelocity),
      };
      if (!silent) {
        if (prev.windowMode !== ui.windowMode) event("ui:window_mode", { windowMode: ui.windowMode });
        if (prev.routeKind !== ui.routeKind) event("ui:route_change", { routeKind: ui.routeKind });
        if (prev.focused !== ui.focused) event("ui:focus_change", { focused: ui.focused });
        if (prev.hover !== ui.hover) event("ui:pointer", { hover: ui.hover, action: "hover" });
        if (prev.scrollVelocity !== ui.scrollVelocity) event("ui:scroll", { scrollVelocity: ui.scrollVelocity });
      }
    } else if (topic === "messenger") {
      const prev = messenger;
      messenger = {
        open: r.open === undefined ? prev.open : r.open === true,
        unreadCount: r.unreadCount === undefined ? prev.unreadCount : count(r.unreadCount),
      };
      if (!silent) {
        if (prev.open !== messenger.open) event(messenger.open ? "messenger:open" : "messenger:close");
        if (prev.unreadCount !== messenger.unreadCount) {
          event(messenger.unreadCount < prev.unreadCount ? "messenger:read" : "messenger:unread", { unreadCount: messenger.unreadCount });
        }
      }
    } else if (topic === "alerts") {
      alerts = {
        activeCount: count(r.activeCount), activeAlarmCount: count(r.activeAlarmCount),
        urgentActive: r.urgentActive === true, lastUrgency: member(r.lastUrgency, ["normal", "alarm"], "normal"),
      };
      if (!silent) {
        if (r.edge === "fired") {
          const urgency = member(r.urgency ?? alerts.lastUrgency, ["normal", "alarm"], "normal");
          event("alert:fired", { urgency, activeCount: alerts.activeCount });
        } else if (r.edge === "dismissed") {
          event("alert:dismissed", { activeCount: alerts.activeCount });
        }
      }
    } else if (topic === "alarms") {
      const next = count(r.armedCount);
      if (next !== armedCount) {
        armedCount = next;
        if (!silent) event("alarm:state", { armedCount: next });
      }
    } else if (topic === "scenery") {
      scenery = normalizeScenery({ ...scenery, ...r });
    } else if (topic === "pointer") {
      if (silent) return;
      const hover = member(r.hover, HOVER, "stage");
      const action = member(r.action, ["click", "poke"], "click");
      event("ui:pointer", { hover, action, knock: r.knock });
    } else if (topic === "user:message_send") {
      if (!silent) event(topic, { surface: member(r.surface, SURFACES, "none") });
    } else if (topic === "brain:state") {
      if (!silent) event(topic, { state: member(r.state, ["work_start", "subagent", "idle"], "idle") });
    } else if (topic === "session:switch") {
      if (!silent) event(topic, { changed: r.changed === true });
    } else if (topic === "daemon:reloaded") {
      if (!silent) event(topic);
    }
  }

  function context() {
    return { alerts: { ...alerts }, messenger: { ...messenger }, ui: { ...ui }, scenery: { ...scenery } };
  }

  return {
    report, event, context, snapshot: context,
    clipMark(raw: unknown, frame: unknown): boolean {
      const r = record(raw);
      const at = now();
      const clip = normalizeMarkClipId(r.clip);
      const clean = sanitizeEvent({ kind: "clip:mark", atMs: at, payload: { clip, mark: r.mark, timeSec: r.timeSec } });
      if (!clean) return false;
      if (frame !== markFrame) { markFrame = frame; frameMarks = 0; }
      while (markTimes.length && at - markTimes[0]! >= 1000) markTimes.shift();
      if (frameMarks >= 4 || markTimes.length >= 16) { droppedMarks++; return false; }
      frameMarks++;
      markTimes.push(at);
      emit(clean);
      return true;
    },
    diagnostics() { return { droppedMarks }; },
  };
}

export {
  bindLiveProducers, classifyHoverZone, computeScrollVelocity, readLiveRoute, readLiveUiSnapshot,
} from "./live-producers.ts";
export type { LiveProducerCompanion, LiveProducerEnv, LiveProducerStage } from "./live-producers.ts";
