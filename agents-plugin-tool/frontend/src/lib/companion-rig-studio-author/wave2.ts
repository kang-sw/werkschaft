import type { StudioBridge, StudioItem } from "./bridge.ts";
import type { StudioAsset } from "./asset.ts";
import type { CompiledClip } from "../companion-clip-v2/compile.ts";
import type { GizmoSlot } from "./gizmo.ts";
import type { StudioSelection } from "./selection-controller.ts";
import { mountOnionControl } from "./onion-control.ts";
import { activeAt, cueFocus } from "./active-now.ts";
import type { ActiveFocus } from "./active-now.ts";
import { mountActiveNowPanel } from "./active-now-panel.ts";
import { isSnapFps, snapTime, stepFrame } from "./frame-snap.ts";
import { projectLanes, stepSourceOf } from "./lanes.ts";
import { studioText } from "./inspector.ts";
import { mountWave2Timeline } from "./wave2-timeline.ts";

export interface StudioWave2Deps {
  seek(atS: number): void;
  selectCue(step: number, slot?: GizmoSlot): void;
  selectBone(bone: string): void;
  simulatorActive(): boolean;
  getSelection(): StudioSelection;
  getPreviewAsset(item: StudioItem): StudioAsset | undefined;
  getLockedKeyframesSummary(): readonly { key_id: string; at_s: number }[];
}

/** Shared mount for drawer, inspector diagnostics, and viewport overlays. All getters read live state. */
export function mountStudioWave2(S: StudioBridge, deps: StudioWave2Deps, doc: Document = document) {
  const el = (id: string) => doc.getElementById(id);
  const root = el("w2Timeline"), drawer = el("studioDrawer"), wrap = el("drawerTrackWrap");
  const scopeButton = el("btnLaneScope"), compactButton = el("btnCompact"), track = el("track");
  const current = () => S.getSelectedItem();
  const asset = () => { const item = current(); return item?.kind === "clip-v2" ? deps.getPreviewAsset(item) ?? item.v2Asset : null; };
  const compiled = () => { const a = asset(); return a?.program.clips.get(a.program.closure.root); };
  const limb = () => S.stage?.getAuthorLimbContext?.();
  const fps = () => { const n = Number(el("w2Snap")?.dataset.fps); return isSnapFps(n) ? n : 0; };
  const scope = () => scopeButton?.getAttribute("aria-pressed") === "true" ? "active" as const : "all" as const;
  const compact = () => compactButton?.getAttribute("aria-pressed") === "true";
  const enabled = () => S.state.drawerMode === "timeline-v2" && current()?.kind === "clip-v2";
  const duration = () => asset()?.duration ?? 0;
  let locks = "", locked = new Set<number>(), previousAsset: StudioAsset | null | undefined, previousClip: CompiledClip | undefined;
  const isLocked = (atS: number) => locked.has(atS);
  const active = (tS = S.state.playTime, withLimb = false) => {
    const clip = compiled(), document = asset()?.document;
    return clip && document && !deps.simulatorActive() ? activeAt({ clip, document, tS,
      readOnly: !!current()?.readOnly, isLocked, ...(withLimb ? { limb: limb() } : {}) }) : null;
  };
  const context = { ...deps, current, asset, compiled, limb, active, isLocked, fps, duration, enabled, locks: () => locks };
  const snap = (tS: number, total: number) => enabled() ? snapTime(tS, fps(), total) : tS;
  function focusAuthored(atS: number, step: number, focus?: ActiveFocus): void {
    deps.seek(atS); // Authored navigation deliberately bypasses the free-movement snap grid.
    if (focus?.kind === "bone") deps.selectBone(focus.bone);
    else if (focus?.kind === "cue") deps.selectCue(step, focus.slot);
    if (focus) { S.evaluateCurrentPose(); S.author?.pose(); }
    time();
  }
  function jump(atS: number, step: number): void {
    // Use the projection's real-handle detection, including FK and prop-detach rules.
    let focus: ActiveFocus | undefined;
    for (const track of compiled()?.tracks.values() ?? []) for (const cue of track) {
      if (stepSourceOf(cue)?.step === step) focus ??= cueFocus(cue, step);
    }
    focusAuthored(atS, step, focus);
  }
  const timeline = root ? mountWave2Timeline(root, jump) : null;
  const panel = mountActiveNowPanel(S, context, focusAuthored, doc);
  const onion = mountOnionControl(S, context, doc);
  function time(): void {
    onion?.time(); panel?.time();
    if (!enabled() || !timeline) return;
    const t = S.state.playing ? snap(S.state.playTime, duration()) : S.state.playTime;
    const selection = deps.getSelection();
    timeline.draw(t, duration(), fps(), active(t), selection.kind === "cue" ? selection.stepIndex : -1,
      deps.simulatorActive() ? "all" : scope());
  }
  function sync(): void {
    const on = enabled();
    if (scopeButton) scopeButton.hidden = !on || compact();
    if (compactButton) compactButton.hidden = !on;
    if (root) root.hidden = !on || compact();
    if (track) track.hidden = on && !compact();
    wrap?.classList.toggle("w2-expanded", on && !compact());
    wrap?.classList.toggle("w2-compact", on && compact());
    if (scopeButton) {
      const label = scope() === "active" ? studioText("js.companion.rig_studio.drawer.lane_scope_active") : studioText("js.companion.rig_studio.drawer.lane_scope_all");
      const text = scopeButton.querySelector(".rs-lbl"); if (text) text.textContent = label;
      scopeButton.title = label; scopeButton.setAttribute("aria-label", label);
    }
    if (compactButton) {
      const label = compact() ? studioText("js.companion.rig_studio.drawer.lanes") : studioText("js.companion.rig_studio.drawer.compact");
      const text = compactButton.querySelector(".rs-lbl"); if (text) text.textContent = label;
      compactButton.title = label; compactButton.setAttribute("aria-label", label);
    }
    const nextAsset = asset(), nextClip = compiled();
    const summary = deps.getLockedKeyframesSummary(), nextLocks = JSON.stringify(summary);
    if (nextAsset !== previousAsset || nextClip !== previousClip || locks !== nextLocks) {
      previousAsset = nextAsset; previousClip = nextClip; locks = nextLocks;
      locked = new Set(summary.map(key => key.at_s));
      timeline?.rebuild(nextClip ? projectLanes(nextClip, isLocked) : [], duration());
    }
    time();
  }
  const toggleCompact = () => {
    compactButton?.setAttribute("aria-pressed", String(!compact())); timeline?.invalidate(); sync();
    if (compact()) S.updateTimelineTimeReadout(duration());
  };
  const toggleScope = () => { scopeButton?.setAttribute("aria-pressed", String(scope() !== "active")); timeline?.invalidate(); sync(); };
  compactButton?.addEventListener("click", toggleCompact); scopeButton?.addEventListener("click", toggleScope);
  for (const b of timeline?.snapButtons ?? []) b.addEventListener("click", () => {
    const segment = el("w2Snap"); if (segment) segment.dataset.fps = b.dataset.fps!;
    time(); // Changing a display preference never moves the authored playhead or selection.
  });
  function scrub(tS: number): void {
    S.state.playTime = S.state.v2Total = snap(tS, duration());
    S.author?.clearPreviewCue?.(); S.setPlaying(false); S.evaluateCurrentPose();
    S.updateTimelineTimeReadout(duration()); S.author?.time(); time();
  }
  let pointer: number | undefined, rect: DOMRect | undefined;
  const move = (event: PointerEvent) => {
    if (rect) scrub(Math.max(0, Math.min(1, (event.clientX - rect.left) / Math.max(1, rect.width))) * duration());
  };
  timeline?.area.addEventListener("pointerdown", event => {
    if (!enabled() || event.button !== 0 || (event.target as HTMLElement).closest("button")) return;
    pointer = event.pointerId; rect = timeline.lanes.getBoundingClientRect();
    timeline.area.setPointerCapture(pointer); move(event);
  });
  timeline?.area.addEventListener("pointermove", event => { if (event.pointerId === pointer) move(event); });
  const stop = (event: PointerEvent) => { if (event.pointerId === pointer) { pointer = undefined; rect = undefined; } };
  timeline?.area.addEventListener("pointerup", stop); timeline?.area.addEventListener("pointercancel", stop);
  timeline?.area.addEventListener("lostpointercapture", stop);
  timeline?.grid.addEventListener("keydown", event => {
    if (!enabled() || event.target !== timeline.grid || event.altKey || event.metaKey || event.ctrlKey) return;
    if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
      event.preventDefault(); event.stopPropagation();
      scrub(stepFrame(S.state.playTime, event.key === "ArrowLeft" ? -1 : 1, fps(), duration()));
    }
  });
  if (el("w2Snap")) el("w2Snap")!.dataset.fps = "0";
  // The simulator badge can remain "active" while mixer playback starts/stops asynchronously.
  // Observe its existing ownership chrome as well as drawer mode, never animated stage DOM.
  const Observer = doc.defaultView?.MutationObserver;
  const simulator = el("studioSim");
  const chromeKey = () => [drawer?.dataset.drawerMode, simulator?.dataset.playback].join(":");
  let chrome = chromeKey();
  const observer = Observer ? new Observer(() => {
    const next = chromeKey();
    if (next !== chrome) { chrome = next; sync(); }
  }) : undefined;
  if (drawer) observer?.observe(drawer, { attributes: true, attributeFilter: ["data-drawer-mode"] });
  if (simulator) observer?.observe(simulator, { attributes: true, attributeFilter: ["data-playback"] });
  sync();
  return { context, sync, time, snapTime: snap, dispose() {
    observer?.disconnect(); timeline?.dispose(); panel?.dispose(); onion?.dispose();
    compactButton?.removeEventListener("click", toggleCompact); scopeButton?.removeEventListener("click", toggleScope);
  } };
}
