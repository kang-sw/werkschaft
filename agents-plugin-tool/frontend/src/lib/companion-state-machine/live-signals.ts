// Metadata-only live frontend inputs. Browser bindings supply structural
// facts here; DOM nodes, prose and opaque transport IDs never enter events.
import { count, sanitizeEvent } from "./dto.ts";
import type { StateMachineEvent } from "./types.ts";
import { toWindowMode } from "../../companion-stage/window-geometry.ts";

type Rec = Record<string, unknown>;
const record = (v: unknown): Rec => v && typeof v === "object" && !Array.isArray(v) ? v as Rec : {};
const member = <T extends string>(v: unknown, allowed: readonly T[], fallback: T): T =>
  typeof v === "string" && allowed.includes(v as T) ? v as T : fallback;
const unit = (v: unknown): number => typeof v === "number" && Number.isFinite(v) ? Math.max(0, Math.min(1, v)) : 0;

export const LIVE_SCENES = ["cloud", "ocean", "midwater", "meadow", "city", "forest", "earth", "colosseum", "moraine", "unknown"] as const;
export const LIVE_WEATHER = ["clear", "partly_cloudy", "overcast", "fog", "rain", "thunderstorm", "snow", "unknown"] as const;
export const LIVE_TIME_PRESETS = ["auto", "day", "golden", "blue", "unknown"] as const;
const HOVER = ["none", "stage", "rail", "composer", "whiteboard"] as const;
const SURFACES = ["main-composer", "companion-messenger", "whiteboard", "none"] as const;

export function normalizeWindowMode(raw: unknown) { return toWindowMode(raw); }

export function normalizeRouteKind(raw: unknown): "studio" | "settings" | "overview" | "board" | "convo" | "other" {
  const r = record(raw);
  if (r.mode === "rig-studio" || r.pathname === "/companion/studio") return "studio";
  if (r.pathname === "/settings") return "settings";
  if (r.overview === true) return "overview";
  if (r.tab === "board" || r.tab === "convo") return r.tab;
  return "other";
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

  function report(topic: string, raw: unknown): void {
    const r = record(raw);
    if (topic === "ui") {
      const prev = ui;
      ui = {
        windowMode: r.windowMode === undefined ? prev.windowMode : normalizeWindowMode(r.windowMode),
        routeKind: r.routeKind === undefined ? prev.routeKind :
          member(r.routeKind, ["board", "convo", "overview", "settings", "studio", "other"], "other"),
        focused: r.focused === undefined ? prev.focused : r.focused === true,
        visible: r.visible === undefined ? prev.visible : r.visible === true,
        away: r.away === undefined ? prev.away : r.away === true,
        hover: r.hover === undefined ? prev.hover : member(r.hover, HOVER, "none"),
        scrollVelocity: r.scrollVelocity === undefined ? prev.scrollVelocity : scrollVelocityBucket(r.scrollVelocity),
      };
      if (prev.windowMode !== ui.windowMode) event("ui:window_mode", { windowMode: ui.windowMode });
      if (prev.routeKind !== ui.routeKind) event("ui:route_change", { routeKind: ui.routeKind });
      if (prev.focused !== ui.focused) event("ui:focus_change", { focused: ui.focused });
      if (prev.hover !== ui.hover) event("ui:pointer", { hover: ui.hover, action: "hover" });
      if (prev.scrollVelocity !== ui.scrollVelocity) event("ui:scroll", { scrollVelocity: ui.scrollVelocity });
    } else if (topic === "messenger") {
      const prev = messenger;
      messenger = {
        open: r.open === undefined ? prev.open : r.open === true,
        unreadCount: r.unreadCount === undefined ? prev.unreadCount : count(r.unreadCount),
      };
      if (prev.open !== messenger.open) event(messenger.open ? "messenger:open" : "messenger:close");
      if (prev.unreadCount !== messenger.unreadCount)
        event(messenger.unreadCount < prev.unreadCount ? "messenger:read" : "messenger:unread", { unreadCount: messenger.unreadCount });
    } else if (topic === "alerts") {
      alerts = {
        activeCount: count(r.activeCount), activeAlarmCount: count(r.activeAlarmCount),
        urgentActive: r.urgentActive === true, lastUrgency: member(r.lastUrgency, ["normal", "alarm"], "normal"),
      };
      if (r.edge === "fired") event("alert:fired", { urgency: alerts.lastUrgency, activeCount: alerts.activeCount });
      else if (r.edge === "dismissed") event("alert:dismissed", { activeCount: alerts.activeCount });
    } else if (topic === "alarms") {
      const next = count(r.armedCount);
      if (next !== armedCount) { armedCount = next; event("alarm:state", { armedCount: next }); }
    } else if (topic === "scenery") {
      scenery = normalizeScenery({ ...scenery, ...r });
    } else if (topic === "pointer") {
      const hover = member(r.hover, HOVER, "stage");
      const action = member(r.action, ["click", "poke"], "click");
      event("ui:pointer", { hover, action });
    } else if (topic === "user:message_send") {
      event(topic, { surface: member(r.surface, SURFACES, "none") });
    } else if (topic === "brain:state") {
      event(topic, { state: member(r.state, ["work_start", "subagent", "idle"], "idle") });
    } else if (topic === "session:switch") {
      event(topic, { changed: r.changed === true });
    } else if (topic === "daemon:reloaded") {
      event(topic);
    }
  }

  return {
    report, event,
    context() {
      return { alerts: { ...alerts }, messenger: { ...messenger }, ui: { ...ui }, scenery: { ...scenery } };
    },
    clipMark(raw: unknown, frame: unknown): boolean {
      const r = record(raw);
      const at = now();
      const clean = sanitizeEvent({ kind: "clip:mark", atMs: at, payload: { clip: r.clip, mark: r.mark, timeSec: r.timeSec } });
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
