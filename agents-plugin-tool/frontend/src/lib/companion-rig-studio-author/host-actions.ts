import type { DrawerMode, StudioBridge } from "./bridge.ts";
import type { GizmoSlot } from "./gizmo.ts";
import { stepOptions } from "./ast.ts";
import { groupTimeline } from "./timeline.ts";
import { studioText } from "./inspector.ts";
import { SIM_PRESETS } from "./sm-presets.ts";

export interface HostActionUI {
  previewStd(ref: string): Promise<void>;
  drawer(mode: DrawerMode): void;
  seek(time: number): void;
  cue(step: number, slot: GizmoSlot): void;
  calibration(target: string): void;
  simulator(event?: string, state?: string): void;
  export(): void;
  flash(key: string): void;
}
const record = (v: unknown): Record<string, unknown> => v !== null && typeof v === "object" && !Array.isArray(v) ? v as Record<string, unknown> : {};
const text = (v: unknown): string => typeof v === "string" ? v.trim() : "";
const number = (v: unknown): number => typeof v === "number" || (typeof v === "string" && v.trim() !== "") ? Number(v) : NaN;
const validNumber = (v: unknown) => Number.isFinite(number(v)) && number(v) >= 0;
const gizmos = ["ik", "look", "pole", "prop", "hips"];
const aliases: Record<string, string> = { r_hand: "rightHand", hand_r: "rightHand", l_hand: "leftHand", hand_l: "leftHand" };
const canonical = (v: string) => aliases[v] ?? v;

/** Caller authenticates origin and source. Ack precedes even synchronous dispatch. */
export function createStudioHostActions(S: StudioBridge, ui: HostActionUI) {
  const toast = () => S.showToast(studioText("js.companion.rig_studio.author.action_invalid"));
  const propOK = (v: string) => ["laptop", "smartphone", "ci_badge"].includes(v) || Object.hasOwn(S.state.calibration?.props ?? {}, v);
  const eventOK = (v: unknown) => typeof v === "string" && SIM_PRESETS.some(p => p.id === v);
  async function dispatch(action: string, raw: unknown): Promise<void> {
    const p = record(raw), state = S.state;
    if (action === "studio.clip.focus") {
      const key = text(p.clip);
      if (!key || !(state.items.has(key) || state.boot.stdRefs?.includes(key))) return toast();
      if ((p.t !== undefined && !validNumber(p.t)) || (p.frame !== undefined && !validNumber(p.frame))) return toast();
      if (p.cue !== undefined && !(typeof p.cue === "string" && text(p.cue) || typeof p.cue === "number" && Number.isInteger(p.cue) && p.cue >= 0)) return toast();
      const pack = state.packInfo;
      if (key.startsWith("std:")) await ui.previewStd(key);
      else await S.selectClip(key, { focusTimeline: true });
      if (state.packInfo !== pack || state.selectedKey !== key) return;
      const item = S.getSelectedItem();
      if (!item) return toast();
      let at = p.t !== undefined ? number(p.t) : p.frame !== undefined ? number(p.frame) / 30 : undefined;
      let step: number | undefined;
      if (p.cue !== undefined) {
        if (item.kind !== "clip-v2" || !item.clip) return toast();
        const groups = groupTimeline(item.clip);
        const index = validNumber(p.cue) && Number.isInteger(number(p.cue)) ? number(p.cue) : undefined;
        const group = groups.find(g => index !== undefined ? g.cues.some(c => c.cueIndex === index) : g.marks.some(m => m.name === p.cue));
        if (!group) return toast();
        step = (index !== undefined ? group.cues.find(c => c.cueIndex === index) : group.cues[0])?.stepIndex;
        at = group.atS;
      }
      ui.drawer(item.kind === "clip-v2" ? "timeline-v2" : "timeline-v1");
      const legacy = item as typeof item & { duration_s?: number; vrmaDuration?: number };
      const duration = item.v2Asset?.duration ?? legacy.vrmaDuration ?? Number((item.clip as unknown as { duration_s?: number } | null)?.duration_s ?? legacy.duration_s ?? item.rawEntry?.duration_s ?? 2);
      if (at !== undefined) ui.seek(Math.min(at, Number.isFinite(duration) ? Math.max(0, duration) : 2));
      if (step !== undefined) ui.cue(step, "target");
      ui.flash(key);
    } else if (action === "studio.bone.select") {
      const gizmo = text(p.gizmo), target = text(p.bone ?? p.target);
      if (p.gizmo !== undefined && !gizmos.includes(gizmo)) return toast();
      if (!gizmo && !target) return toast();
      if (target && propOK(target)) {
        ui.drawer("calibration"); ui.calibration(target);
        return;
      }
      const item = S.getSelectedItem();
      const groups = item?.kind === "clip-v2" && item.clip ? groupTimeline(item.clip) : [];
      const matches = groups.flatMap(g => g.cues.map(c => ({ g, c }))).filter(({ c }) => {
        const s = item!.clip!.steps[c.stepIndex]!;
        if (gizmo && (s[0] !== (gizmo === "pole" ? "ik" : gizmo) ||
          gizmo === "pole" && !Object.hasOwn(stepOptions(s)?.value ?? {}, "pole"))) return false;
        if (!target) return true;
        return (typeof s[1] === "string" && canonical(s[1]) === canonical(target)) || s[0] === target || target === "head" && s[0] === "look";
      });
      const match = matches.find(({ g }) => g.atS === state.playTime) ?? matches[0];
      const boneOK = !!match || state.vrmMeta?.bones?.includes(canonical(target));
      if (target && !boneOK) return toast();
      if (match) {
        ui.drawer("timeline-v2"); ui.seek(match.g.atS);
        ui.cue(match.c.stepIndex, gizmo === "pole" ? "pole" : "target");
      }
    } else if (action === "studio.tab.open") {
      const tab = p.tab === "simulator" ? "sm" : p.tab;
      if (!["timeline", "calibration", "sm"].includes(String(tab))) return toast();
      if (p.prop !== undefined && (tab !== "calibration" || !propOK(text(p.prop)))) return toast();
      if (p.event !== undefined && (tab !== "sm" || !eventOK(p.event))) return toast();
      ui.drawer(tab === "timeline" ? S.getSelectedItem()?.kind === "clip-v2" ? "timeline-v2" : "timeline-v1" : tab as DrawerMode);
      if (p.prop !== undefined) ui.calibration(text(p.prop));
      if (p.event !== undefined) ui.simulator(p.event as string);
    } else if (action === "studio.sm.focus") {
      ui.drawer("sm");
      if (p.event !== undefined && !eventOK(p.event) || p.state !== undefined && !text(p.state)) return toast();
      if (p.event !== undefined || p.state !== undefined) ui.simulator(p.event as string | undefined, p.state as string | undefined);
    } else if (action === "studio.export.open") ui.export();
    else toast();
  }
  return (raw: unknown, ack: (value: { wsHostAction: "ack"; requestId: string; handled: boolean }) => void): boolean => {
    const data = record(raw);
    if (data.wsHostAction !== "invoke" || typeof data.requestId !== "string" || !data.requestId.length || typeof data.action !== "string") return false;
    const handled = data.action.startsWith("studio.");
    ack({ wsHostAction: "ack", requestId: data.requestId, handled });
    // Let the frame receive its ack before rendering or opening another asset.
    const action = data.action;
    if (handled) requestAnimationFrame(() => {
      setTimeout(() => { void dispatch(action, data.params).catch(toast); }, 0);
    });
    return true;
  };
}
