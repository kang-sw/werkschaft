// Mode C: Pack Prop & CI Badge Calibration Strip (#calibrationStrip).
// Zero disk I/O during slider drags; updates state.calibration + stage live
// and commits a single history transaction on release.

import { studioButton, studioNode, studioText } from "./inspector.ts";
import type { CalibrationProp, StudioBridge, StudioCalibration } from "./bridge.ts";

export interface CalibrationStrip {
  render(): void;
  sync(): void;
  selectTarget(target: string): void;
}

interface BadgeAPI {
  LIMITS: { offset: [number, number]; scale: [number, number] };
  normalizeBadgeCalibration(cal: StudioCalibration | undefined): { enabled: boolean; offset: [number, number, number]; scale: number };
  writeBadgeCalibration(cal: StudioCalibration, next: { enabled: boolean; offset: [number, number, number]; scale: number }): void;
  resetBadgeCalibration(cal: StudioCalibration): void;
}

const DEFAULT_BADGE_LIMITS = { offset: [-0.2, 0.2] as [number, number], scale: [0.6, 1.6] as [number, number] };

function badgeAPI(): BadgeAPI {
  const c = (globalThis as { window?: { WsCompanion?: { vrmBadge?: BadgeAPI } } }).window?.WsCompanion?.vrmBadge;
  if (c) return c;
  return {
    LIMITS: DEFAULT_BADGE_LIMITS,
    normalizeBadgeCalibration(cal) {
      const b = (cal?.badge ?? {}) as { enabled?: boolean; offset?: number[]; scale?: number };
      const off = Array.isArray(b.offset) && b.offset.length === 3 ? b.offset : [0, 0, 0];
      return {
        enabled: b.enabled !== false,
        offset: [Number(off[0]) || 0, Number(off[1]) || 0, Number(off[2]) || 0],
        scale: Number.isFinite(Number(b.scale)) ? Number(b.scale) : 1,
      };
    },
    writeBadgeCalibration(cal, next) {
      cal.badge = { enabled: !!next.enabled, offset: [...next.offset], scale: next.scale };
    },
    resetBadgeCalibration(cal) {
      delete cal.badge;
    },
  };
}

function defaultProp(): Required<CalibrationProp> {
  return { offset: [0, 0, 0], rotation_deg: [0, 0, 0], scale: 1 };
}

function readProp(cal: StudioCalibration | undefined, id: string): Required<CalibrationProp> {
  const p = cal?.props?.[id];
  const off = Array.isArray(p?.offset) && p.offset.length === 3 ? p.offset : [0, 0, 0];
  const rot = Array.isArray(p?.rotation_deg) && p.rotation_deg.length === 3 ? p.rotation_deg : [0, 0, 0];
  return {
    offset: [Number(off[0]) || 0, Number(off[1]) || 0, Number(off[2]) || 0],
    rotation_deg: [Number(rot[0]) || 0, Number(rot[1]) || 0, Number(rot[2]) || 0],
    scale: Number.isFinite(Number(p?.scale)) ? Number(p!.scale) : 1,
  };
}

function ensureProp(cal: StudioCalibration, id: string): Required<CalibrationProp> {
  cal.props = cal.props || {};
  if (!cal.props[id]) cal.props[id] = defaultProp();
  const entry = cal.props[id]!;
  if (!Array.isArray(entry.offset) || entry.offset.length !== 3) entry.offset = [0, 0, 0];
  if (!Array.isArray(entry.rotation_deg) || entry.rotation_deg.length !== 3) entry.rotation_deg = [0, 0, 0];
  if (!Number.isFinite(Number(entry.scale))) entry.scale = 1;
  return entry as Required<CalibrationProp>;
}

function targetLabel(id: string): string {
  if (id === "laptop") return studioText("js.companion.rig_studio.prop.laptop");
  if (id === "smartphone") return studioText("js.companion.rig_studio.prop.smartphone");
  if (id === "ci_badge") return studioText("js.companion.rig_studio.cal.ci_badge");
  return id;
}

export function mountCalibrationStrip(S: StudioBridge): CalibrationStrip {
  const { state, history } = S;
  const root = document.getElementById("calibrationStrip");
  let renderedTarget = "";
  let renderedReadOnly = true;
  let renderedTargetsKey = "";
  let txActive = false;

  const sliders = new Map<string, { input: HTMLInputElement; readout: HTMLElement; fmt: (v: number) => string }>();
  let badgeCheck: HTMLInputElement | null = null;
  let badgeNote: HTMLElement | null = null;

  function beginCalTx() {
    if (txActive) return;
    txActive = true;
    history.beginTx({ kind: "calibration" });
  }

  function endCalTx() {
    if (!txActive) return;
    txActive = false;
    history.commitTx();
    S.syncTopBar();
  }

  function applyLive() {
    history.syncCalibrationDirty?.();
    if (state.calibration) S.stage?.setCalibration?.(state.calibration);
    S.syncTopBar();
  }

  function listTargets(): string[] {
    const base = ["laptop", "smartphone", "ci_badge"];
    for (const key of Object.keys(state.calibration?.props ?? {})) {
      if (!base.includes(key)) base.push(key);
    }
    return base;
  }

  function selectTarget(target: string): void {
    state.calibrationTarget = target;
    S.stage?.setCalibrationProp?.(target);
    if (target === "ci_badge") {
      // Badge uses offset/scale controls only — no 3D TransformControls gizmo.
      S.syncStageMode?.();
    } else {
      if (target === "laptop" || target === "smartphone") {
        if (state.propId !== target && state.propId !== "both") S.setPropMode?.(target);
      } else if (state.propId === "none") {
        S.setPropMode?.("both");
      }
      S.setGizmoMode?.("prop");
    }
    render();
  }

  function makeSliderRow(opts: {
    id: string; label: string; min: number; max: number; step: number;
    value: number; disabled: boolean; fmt: (v: number) => string;
    onInput: (v: number) => void;
  }): HTMLElement {
    const row = studioNode("label", "rsa-cal-row");
    const lbl = studioNode("span", "", opts.label);
    const input = studioNode("input");
    input.type = "range";
    input.min = String(opts.min);
    input.max = String(opts.max);
    input.step = String(opts.step);
    input.value = String(opts.value);
    input.disabled = opts.disabled;
    const readout = studioNode("span", "rsa-cal-val", opts.fmt(opts.value));

    input.addEventListener("pointerdown", () => { if (!opts.disabled) beginCalTx(); });
    input.addEventListener("keydown", () => { if (!opts.disabled) beginCalTx(); });
    input.addEventListener("input", () => {
      if (opts.disabled) return;
      beginCalTx();
      const n = Number(input.value);
      if (!Number.isFinite(n)) return;
      opts.onInput(n);
      readout.textContent = opts.fmt(n);
      applyLive();
    });
    input.addEventListener("change", endCalTx);
    input.addEventListener("pointerup", endCalTx);
    input.addEventListener("blur", endCalTx);

    sliders.set(opts.id, { input, readout, fmt: opts.fmt });
    row.append(lbl, input, readout);
    return row;
  }

  function render(): void {
    if (!root) return;
    const target = state.calibrationTarget || "laptop";
    const readOnly = !S.isPackAuthorable(state.packInfo).ok;
    const targets = listTargets();
    renderedTarget = target;
    renderedReadOnly = readOnly;
    renderedTargetsKey = targets.join("|");
    sliders.clear();
    badgeCheck = null;
    badgeNote = null;

    const head = studioNode("div", "rsa-cal-head");
    const pills = studioNode("div", "rsa-cal-targets");
    for (const id of targets) {
      const btn = studioButton(targetLabel(id), () => selectTarget(id), "rsa-cal-pill" + (id === target ? " rsa-active" : ""));
      btn.dataset.calTarget = id;
      pills.append(btn);
    }
    const reset = studioButton(studioText("js.companion.rig_studio.cal.reset"), () => {
      if (readOnly) return;
      state.calibration = state.calibration || { props: {} };
      history.runTx({ kind: "calibration" }, () => {
        if (target === "ci_badge") {
          badgeAPI().resetBadgeCalibration(state.calibration!);
        } else {
          state.calibration!.props = state.calibration!.props || {};
          state.calibration!.props[target] = defaultProp();
        }
      });
      applyLive();
      sync();
    }, "rs-tbtn");
    reset.disabled = readOnly;
    reset.dataset.calAction = "reset";
    head.append(pills, reset);

    const grid = studioNode("div", "rsa-cal-grid");

    if (target === "ci_badge") {
      const api = badgeAPI();
      const b = api.normalizeBadgeCalibration(state.calibration);
      const minMm = Math.round(api.LIMITS.offset[0] * 1000);
      const maxMm = Math.round(api.LIMITS.offset[1] * 1000);

      const toggleGroup = studioNode("div", "rsa-cal-group");
      toggleGroup.append(studioNode("div", "rsa-cal-group-h", studioText("js.companion.rig_studio.cal.ci_badge")));
      const lbl = studioNode("label", "rsa-cal-toggle");
      const chk = studioNode("input");
      chk.type = "checkbox";
      chk.checked = b.enabled;
      chk.disabled = readOnly;
      chk.addEventListener("change", () => {
        if (readOnly) return;
        state.calibration = state.calibration || { props: {} };
        const cur = api.normalizeBadgeCalibration(state.calibration);
        history.runTx({ kind: "calibration" }, () => {
          api.writeBadgeCalibration(state.calibration!, { ...cur, enabled: chk.checked });
        });
        applyLive();
      });
      badgeCheck = chk;
      lbl.append(chk, studioNode("span", "", studioText("js.companion.rig_studio.cal.badge_enabled")));
      const note = studioNode("p", "rsa-cal-note", badgeStatusText());
      badgeNote = note;
      toggleGroup.append(lbl, note);

      const posGroup = studioNode("div", "rsa-cal-group");
      posGroup.append(studioNode("div", "rsa-cal-group-h", studioText("js.companion.rig_studio.cal.position_mm")));
      (["X", "Y", "Z"] as const).forEach((axis, idx) => {
        posGroup.append(makeSliderRow({
          id: "badge.off." + idx,
          label: axis,
          min: minMm,
          max: maxMm,
          step: 1,
          value: Math.round(b.offset[idx]! * 1000),
          disabled: readOnly,
          fmt: v => `${Math.round(v)}mm`,
          onInput: mm => {
            state.calibration = state.calibration || { props: {} };
            const cur = api.normalizeBadgeCalibration(state.calibration);
            const nextOff: [number, number, number] = [...cur.offset];
            nextOff[idx] = Number((mm / 1000).toFixed(4));
            api.writeBadgeCalibration(state.calibration, { ...cur, offset: nextOff });
          },
        }));
      });

      const scaleGroup = studioNode("div", "rsa-cal-group");
      scaleGroup.append(studioNode("div", "rsa-cal-group-h", studioText("js.companion.rig_studio.cal.scale")));
      scaleGroup.append(makeSliderRow({
        id: "badge.scale",
        label: studioText("js.companion.rig_studio.cal.scale"),
        min: api.LIMITS.scale[0],
        max: api.LIMITS.scale[1],
        step: 0.01,
        value: b.scale,
        disabled: readOnly,
        fmt: v => v.toFixed(2) + "×",
        onInput: sc => {
          state.calibration = state.calibration || { props: {} };
          const cur = api.normalizeBadgeCalibration(state.calibration);
          api.writeBadgeCalibration(state.calibration, { ...cur, scale: Number(sc.toFixed(3)) });
        },
      }));
      grid.append(toggleGroup, posGroup, scaleGroup);
    } else {
      const p = readProp(state.calibration, target);
      const posGroup = studioNode("div", "rsa-cal-group");
      posGroup.append(studioNode("div", "rsa-cal-group-h", studioText("js.companion.rig_studio.cal.position")));
      (["X", "Y", "Z"] as const).forEach((axis, idx) => {
        posGroup.append(makeSliderRow({
          id: "prop.off." + idx,
          label: axis,
          min: -0.5,
          max: 0.5,
          step: 0.005,
          value: p.offset[idx]!,
          disabled: readOnly,
          fmt: v => v.toFixed(3),
          onInput: val => {
            state.calibration = state.calibration || { props: {} };
            ensureProp(state.calibration, target).offset[idx] = Number(val.toFixed(4));
          },
        }));
      });

      const rotGroup = studioNode("div", "rsa-cal-group");
      rotGroup.append(studioNode("div", "rsa-cal-group-h", studioText("js.companion.rig_studio.cal.rotation")));
      (["X", "Y", "Z"] as const).forEach((axis, idx) => {
        rotGroup.append(makeSliderRow({
          id: "prop.rot." + idx,
          label: axis,
          min: -180,
          max: 180,
          step: 1,
          value: p.rotation_deg[idx]!,
          disabled: readOnly,
          fmt: v => `${Math.round(v)}°`,
          onInput: deg => {
            state.calibration = state.calibration || { props: {} };
            ensureProp(state.calibration, target).rotation_deg[idx] = Math.round(deg);
          },
        }));
      });

      const scaleGroup = studioNode("div", "rsa-cal-group");
      scaleGroup.append(studioNode("div", "rsa-cal-group-h", studioText("js.companion.rig_studio.cal.scale")));
      scaleGroup.append(makeSliderRow({
        id: "prop.scale",
        label: studioText("js.companion.rig_studio.cal.scale"),
        min: 0.5,
        max: 1.8,
        step: 0.01,
        value: p.scale,
        disabled: readOnly,
        fmt: v => v.toFixed(2) + "×",
        onInput: sc => {
          state.calibration = state.calibration || { props: {} };
          ensureProp(state.calibration, target).scale = Number(sc.toFixed(3));
        },
      }));
      scaleGroup.append(studioNode("p", "rsa-cal-note", studioText("js.companion.rig_studio.cal.gizmo_hint")));
      grid.append(posGroup, rotGroup, scaleGroup);
    }

    root.replaceChildren(head, grid);
  }

  function badgeStatusText(): string {
    const dbg = S.stage?.getDebugState?.()?.badge;
    if (!dbg) return studioText("js.companion.rig_studio.cal.badge_note");
    if (dbg.fallback) return studioText("js.companion.rig_studio.cal.badge_fallback");
    return studioText("js.companion.rig_studio.cal.badge_attached");
  }

  function sync(): void {
    if (!root) return;
    const target = state.calibrationTarget || "laptop";
    const readOnly = !S.isPackAuthorable(state.packInfo).ok;
    const targetsKey = listTargets().join("|");
    if (renderedTarget !== target || renderedReadOnly !== readOnly || renderedTargetsKey !== targetsKey) {
      render();
      return;
    }
    const setSlider = (id: string, val: number) => {
      const s = sliders.get(id);
      if (!s) return;
      s.input.value = String(val);
      s.readout.textContent = s.fmt(val);
    };
    if (target === "ci_badge") {
      const b = badgeAPI().normalizeBadgeCalibration(state.calibration);
      if (badgeCheck) badgeCheck.checked = b.enabled;
      if (badgeNote) badgeNote.textContent = badgeStatusText();
      setSlider("badge.off.0", Math.round(b.offset[0] * 1000));
      setSlider("badge.off.1", Math.round(b.offset[1] * 1000));
      setSlider("badge.off.2", Math.round(b.offset[2] * 1000));
      setSlider("badge.scale", b.scale);
    } else {
      const p = readProp(state.calibration, target);
      setSlider("prop.off.0", p.offset[0]);
      setSlider("prop.off.1", p.offset[1]);
      setSlider("prop.off.2", p.offset[2]);
      setSlider("prop.rot.0", p.rotation_deg[0]);
      setSlider("prop.rot.1", p.rotation_deg[1]);
      setSlider("prop.rot.2", p.rotation_deg[2]);
      setSlider("prop.scale", p.scale);
    }
  }

  return { render, sync, selectTarget };
}
