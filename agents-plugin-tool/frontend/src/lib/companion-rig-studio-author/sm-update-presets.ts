import type { SimPreset } from "./sm-presets.ts";

const preset = (id: string, kind: string, payload: Record<string, unknown>, ctx = {}): SimPreset => ({
  id, label: kind, literalLabel: true, group: kind.startsWith("ui:") ? "ui" : "signals",
  event: { kind: kind as NonNullable<SimPreset["event"]>["kind"], payload }, ctx,
});

/** New metadata signals have the same envelopes as live update scripts. */
export const UPDATE_SIM_PRESETS: readonly SimPreset[] = [
  ...(["knock_startle", "wakeup_jolt", "annoyed_tap"] as const).map(kind =>
    preset("poke_" + kind, "ui:pointer", { hover: "stage", action: "poke", knock: { kind, count: kind === "annoyed_tap" ? 3 : 1 } })),
  preset("alert_fired", "alert:fired", { urgency: "alarm", activeCount: 1 },
    { alerts: { activeCount: 1, activeAlarmCount: 1, urgentActive: true, lastUrgency: "alarm" } }),
  preset("alert_dismissed", "alert:dismissed", { activeCount: 0 },
    { alerts: { activeCount: 0, activeAlarmCount: 0, urgentActive: false } }),
  preset("alarm_state", "alarm:state", { armedCount: 1 }),
  preset("messenger_open", "messenger:open", {}, { messenger: { open: true } }),
  preset("messenger_close", "messenger:close", {}, { messenger: { open: false } }),
  preset("messenger_read", "messenger:read", { unreadCount: 0 }, { messenger: { unreadCount: 0 } }),
  preset("route_change", "ui:route_change", { routeKind: "studio" }, { ui: { routeKind: "studio" } }),
  preset("focus_change", "ui:focus_change", { focused: true }, { ui: { focused: true } }),
  preset("session_compacted", "session:compacted", {}),
  preset("session_streaming", "session:streaming", {}),
  preset("mail_sent", "mail:sent", {}),
  preset("daemon_reloaded", "daemon:reloaded", {}),
  preset("message_send", "user:message_send", { surface: "main-composer" }),
  preset("brain_state", "brain:state", { state: "work_start" }),
  preset("session_switch", "session:switch", { changed: true }, { pendingLaptopSwap: true }),
  preset("clip_mark", "clip:mark", { clip: "laptop_swap", mark: "trough", timeSec: 0.62 }),
];

/** Enum-only controls prevent custom prose from entering metadata fields. */
export const SIM_ENUM_FIELDS: Readonly<Record<string, readonly string[]>> = {
  urgency: ["normal", "alarm"],
  routeKind: ["board", "convo", "overview", "settings", "studio", "other"],
  hover: ["none", "stage", "rail", "composer", "whiteboard"],
  action: ["hover", "click", "poke"],
  windowMode: ["docked", "bottom", "scene-front", "menu-slot", "menu-full", "floating"],
  surface: ["main-composer", "companion-messenger", "whiteboard", "none"],
  state: ["work_start", "subagent", "idle"],
  phase: ["thinking", "tool", "replying", "permission", "error", "idle"],
  toolKind: ["none", "read", "edit", "exec", "search", "mcp", "other"],
  stage: ["idle", "recording", "transcribing", "refining"],
  source: ["browser", "desktop", "none"],
  prev: ["working", "waiting_subagent", "bg_job", "idle"],
  next: ["working", "waiting_subagent", "bg_job", "idle"],
};
