import type { StudioBridge } from "./bridge.ts";
import { HUMANOID_BONES } from "./bone-gizmo.ts";
import { studioText } from "./inspector.ts";

export interface AuthoringPanelState {
  bone: string | null;
  bones: readonly string[];
  /** Euler rotation in degrees; hips translation in meters. */
  rotation: readonly number[];
  position?: readonly number[];
  dirty: boolean;
  autoKey: boolean;
  locked: boolean;
  /** Lock at the exact playhead; selected key may be an earlier locked key. */
  poseLocked?: boolean;
  selectedKeyId: string | null;
  easing: string;
  readOnly: boolean;
  /** Selected key time, or current playhead when no key is selected. */
  atS: number;
  duration?: number;
}
export interface AuthoringPanelActions {
  state(): AuthoringPanelState;
  selectBone(name: string | null): void;
  rotation(axis: 0 | 1 | 2, value: number): void;
  position(axis: 0 | 1 | 2, value: number): void;
  autoKey(on: boolean): void;
  key(): void;
  lock(): void;
  duplicate(): void;
  delete(): void;
  retime(atS: number): void;
  previous(): void;
  next(): void;
  easing(value: string): void;
  seam(): void;
  restoreLocks?(): void;
}

/** Literal IDs also register messages used by the authoring controller. */
export const AUTHORING_TEXT = {
  bone: "js.companion.rig_studio.authoring.bone",
  full_pose: "js.companion.rig_studio.authoring.full_pose",
  rotation: "js.companion.rig_studio.authoring.rotation",
  position: "js.companion.rig_studio.authoring.position",
  auto_key: "js.companion.rig_studio.authoring.auto_key",
  dirty: "js.companion.rig_studio.authoring.dirty",
  key: "js.companion.rig_studio.authoring.key",
  lock: "js.companion.rig_studio.authoring.lock",
  unlock: "js.companion.rig_studio.authoring.unlock",
  duplicate: "js.companion.rig_studio.authoring.duplicate",
  delete: "js.companion.rig_studio.authoring.delete",
  retime: "js.companion.rig_studio.authoring.retime",
  previous: "js.companion.rig_studio.authoring.previous",
  next: "js.companion.rig_studio.authoring.next",
  easing: "js.companion.rig_studio.authoring.easing",
  seam: "js.companion.rig_studio.authoring.seam",
  locked_notice: "js.companion.rig_studio.authoring.locked_notice",
  draft_discarded: "js.companion.rig_studio.authoring.draft_discarded",
  lock_drift: "js.companion.rig_studio.authoring.lock_drift",
  restore_locked: "js.companion.rig_studio.authoring.restore_locked",
  invalid_operation: "js.companion.rig_studio.authoring.invalid_operation",
} as const;
const easingLabels = {
  linear: "js.companion.rig_studio.authoring.easing_linear",
  ease_in: "js.companion.rig_studio.authoring.easing_ease_in",
  ease_out: "js.companion.rig_studio.authoring.easing_ease_out",
  ease_in_out: "js.companion.rig_studio.authoring.easing_ease_in_out",
  ease_out_back: "js.companion.rig_studio.authoring.easing_ease_out_back",
  spring: "js.companion.rig_studio.authoring.easing_spring",
  step: "js.companion.rig_studio.authoring.easing_step",
} as const;
type TextKey = keyof typeof AUTHORING_TEXT;
type Control = HTMLInputElement | HTMLSelectElement | HTMLButtonElement;

/** Owns only its two roots. sync patches controls without replacing focused DOM. */
export function mountAuthoringPanel(S: StudioBridge, actions: AuthoringPanelActions, doc: Document = document) {
  const pane = doc.getElementById("studioInspectorPane"), drawer = doc.getElementById("studioDrawer");
  if (!pane || !drawer) return { sync() {}, notice(_text: string, _restore?: () => void) {}, dispose() {} };
  const text = (key: TextKey) => studioText(AUTHORING_TEXT[key]);
  const node = <K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", value?: string) => {
    const el = doc.createElement(tag); el.className = cls;
    if (value !== undefined) el.textContent = value;
    return el;
  };
  const inspector = node("section", "rsa-authoring"), timeline = node("section", "rsa-authoring rsa-authoring-timeline");
  inspector.id = "studioAuthoringInspector"; timeline.id = "studioAuthoringTimeline";
  const properties = doc.getElementById("studioInspectorProperties");
  if (properties) properties.prepend(inspector);
  else {
    const header = pane.querySelector(".rs-inspector-header");
    if (header) header.after(inspector); else pane.append(inspector);
  }
  drawer.prepend(timeline);
  const disposers: (() => void)[] = [];
  const listen = (el: HTMLElement, event: string, run: () => void) => {
    el.addEventListener(event, run); disposers.push(() => el.removeEventListener(event, run));
  };
  const mutations: Control[] = [], poseMutations: Control[] = [], selectedOnly: Control[] = [], locks: HTMLButtonElement[] = [];
  const badges: HTMLElement[] = [], notices: { root: HTMLElement; message: HTMLElement; restore: HTMLButtonElement }[] = [];
  let restoreAction: (() => void) | undefined;
  const enabled = () => S.getSelectedItem()?.kind === "clip-v2" && S.state.drawerMode === "timeline-v2";
  const invoke = (action: () => void, mutate = true, needsKey = false, atPlayhead = false) => {
    const state = actions.state();
    if (!enabled() || (mutate && state.readOnly) || (needsKey && !state.selectedKeyId)) return;
    if (mutate && (atPlayhead ? state.poseLocked ?? state.locked : state.locked)) { notice(text("locked_notice")); return; }
    try { action(); } catch { notice(text("invalid_operation")); }
    sync();
  };
  const button = (root: HTMLElement, key: TextKey, run: () => void, mutate = true, needsKey = false, atPlayhead = false) => {
    const el = node("button", "rsa-authoring-button", text(key)); el.type = "button"; el.dataset.action = key;
    root.append(el); listen(el, "click", () => invoke(run, mutate, needsKey, atPlayhead));
    if (mutate) (atPlayhead ? poseMutations : mutations).push(el);
    if (needsKey) selectedOnly.push(el);
    return el;
  };
  const label = (root: HTMLElement, key: TextKey, input: HTMLElement) => {
    const el = node("label", "rsa-authoring-field");
    el.append(node("span", "", text(key)), input); root.append(el);
  };
  const bone = node("select"); bone.id = "studioAuthoringBone";
  const fullPose = node("option", "", text("full_pose")); fullPose.value = ""; bone.append(fullPose);
  const boneOptions = HUMANOID_BONES.map(name => {
    const option = node("option", "", name); option.value = name; bone.append(option); return option;
  });
  label(inspector, "bone", bone);
  listen(bone, "change", () => {
    const name = bone.value;
    if (name && !actions.state().bones.includes(name)) { sync(); return; }
    invoke(() => actions.selectBone(name || null), false);
  });
  const fields: { number: HTMLInputElement; range: HTMLInputElement; axis: 0 | 1 | 2; position: boolean }[] = [];
  const vector = (position: boolean) => {
    const group = node("fieldset", "rsa-authoring-vector"); group.append(node("legend", "", text(position ? "position" : "rotation")));
    for (const axis of [0, 1, 2] as const) {
      const row = node("div", "rsa-authoring-axis"), axisLabel = ["X", "Y", "Z"][axis]!;
      const range = node("input"), number = node("input");
      range.type = "range"; number.type = "number";
      const name = position ? "position" : "rotation";
      range.id = `studioAuthoring-${name}-${axis}-range`; number.id = `studioAuthoring-${name}-${axis}`;
      range.min = position ? "-2" : "-180"; range.max = position ? "2" : "180";
      range.step = number.step = position ? "0.001" : "0.1";
      for (const input of [range, number]) {
        input.setAttribute("aria-label", text(name) + " " + axisLabel); poseMutations.push(input);
      }
      const caption = node("label", "", axisLabel); caption.htmlFor = number.id;
      row.append(caption, range, number); group.append(row); fields.push({ number, range, axis, position });
      const editOrigin = () => JSON.stringify([S.state.packInfo?.id, S.state.selectedKey, S.state.playTime, actions.state().bone]);
      let numberOrigin: string | undefined;
      const captureOrigin = () => { numberOrigin = editOrigin(); };
      listen(number, "focus", captureOrigin); listen(number, "pointerdown", captureOrigin);
      listen(number, "blur", () => { numberOrigin = undefined; sync(); });
      const edit = (input: HTMLInputElement) => {
        // Track pointerdown can seek before the focused number emits change on blur.
        if (input === number && numberOrigin !== undefined && numberOrigin !== editOrigin()) return;
        if (!input.value.trim() || !Number.isFinite(input.valueAsNumber)) { notice(text("invalid_operation")); return; }
        const state = actions.state();
        if (!state.bone || !state.bones.includes(state.bone) || (position && state.bone !== "hips")) return;
        const value = input.valueAsNumber;
        invoke(() => position ? actions.position(axis, value) : actions.rotation(axis, value), true, false, true);
      };
      listen(range, "input", () => edit(range)); listen(number, "change", () => edit(number));
    }
    inspector.append(group); return group;
  };
  const rotation = vector(false), position = vector(true);
  const autoKey = node("input"); autoKey.type = "checkbox"; autoKey.checked = false; autoKey.id = "studioAuthoringAutoKey";
  label(inspector, "auto_key", autoKey);
  listen(autoKey, "change", () => {
    if (!actions.state().readOnly) invoke(() => actions.autoKey(autoKey.checked), false);
  });
  const keyAndLock = (root: HTMLElement) => {
    const row = node("div", "rsa-authoring-actions"); root.append(row);
    button(row, "key", () => actions.key(), true, false, true).title = text("key") + " (K)";
    // Lock is independent of Key; the controller commits a dirty draft if needed.
    const lock = node("button", "rsa-authoring-button", text("lock")); lock.type = "button"; lock.dataset.action = "lock";
    row.append(lock); locks.push(lock);
    listen(lock, "click", () => {
      const state = actions.state();
      if (!enabled() || state.readOnly || (!state.selectedKeyId && !state.dirty)) return;
      try { actions.lock(); } catch { notice(text("invalid_operation")); } sync();
    });
    const badge = node("span", "rsa-authoring-dirty", text("dirty")); badge.hidden = true; badges.push(badge); row.append(badge);
  };
  keyAndLock(inspector); keyAndLock(timeline);
  const tools = node("div", "rsa-authoring-actions"); timeline.append(tools);
  button(tools, "previous", () => actions.previous(), false);
  button(tools, "next", () => actions.next(), false);
  button(tools, "duplicate", () => actions.duplicate(), true, true);
  button(tools, "delete", () => actions.delete(), true, true);
  button(tools, "seam", () => actions.seam());
  const timing = node("div", "rsa-authoring-actions"); timeline.append(timing);
  const retime = node("input"); retime.type = "number"; retime.min = "0"; retime.step = "0.001"; retime.id = "studioAuthoringRetime";
  label(timing, "retime", retime); mutations.push(retime); selectedOnly.push(retime);
  listen(retime, "change", () => {
    const value = retime.valueAsNumber, duration = actions.state().duration;
    if (!retime.value.trim() || !Number.isFinite(value) || value < 0 || (duration !== undefined && value > duration)) {
      notice(text("invalid_operation")); return;
    }
    invoke(() => actions.retime(value), true, true);
  });
  const easing = node("select"); easing.id = "studioAuthoringEasing";
  for (const [value, key] of Object.entries(easingLabels)) {
    const option = node("option", "", studioText(key)); option.value = value; easing.append(option);
  }
  label(timing, "easing", easing); mutations.push(easing); selectedOnly.push(easing);
  listen(easing, "change", () => {
    if (Object.hasOwn(easingLabels, easing.value)) invoke(() => actions.easing(easing.value), true, true);
  });
  for (const root of [inspector, timeline]) {
    const box = node("div", "rsa-authoring-notice"), message = node("span"), restore = node("button", "rsa-authoring-button", text("restore_locked"));
    box.hidden = true; box.setAttribute("role", "status"); box.setAttribute("aria-live", "polite");
    restore.type = "button"; restore.hidden = true;
    listen(restore, "click", () => {
      if (actions.state().readOnly || !restoreAction) return;
      try { restoreAction(); notice(""); } catch { notice(text("invalid_operation")); } sync();
    });
    box.append(message, restore); root.append(box); notices.push({ root: box, message, restore });
  }
  const setValue = (input: HTMLInputElement | HTMLSelectElement, value: string) => {
    if (doc.activeElement !== input && input.value !== value) input.value = value;
  };
  function notice(value: string, restore?: () => void) {
    restoreAction = restore;
    for (const box of notices) {
      if (box.message.textContent !== value) box.message.textContent = value;
      box.root.hidden = !value; box.restore.hidden = !restore; box.restore.disabled = actions.state().readOnly;
    }
  }
  function sync() {
    const state = actions.state(), visible = enabled();
    inspector.hidden = timeline.hidden = !visible;
    if (!visible) return;
    const available = new Set(state.bones);
    for (const option of boneOptions) option.disabled = !available.has(option.value);
    setValue(bone, state.bone ?? "");
    const hasBone = state.bone !== null && available.has(state.bone);
    bone.disabled = !state.bones.length;
    rotation.hidden = !hasBone; position.hidden = !hasBone || state.bone !== "hips" || !state.position;
    for (const control of mutations) control.disabled = state.readOnly || state.locked;
    for (const control of poseMutations) control.disabled = state.readOnly || (state.poseLocked ?? state.locked);
    for (const control of selectedOnly) control.disabled ||= !state.selectedKeyId;
    for (const field of fields) {
      const values = field.position ? state.position : state.rotation;
      const value = values?.[field.axis] ?? 0;
      // Set bounds before value, because range inputs clamp on assignment.
      const min = String(Math.min(field.position ? -2 : -180, value)), max = String(Math.max(field.position ? 2 : 180, value));
      if (field.range.min !== min) field.range.min = min;
      if (field.range.max !== max) field.range.max = max;
      for (const input of [field.number, field.range]) {
        input.disabled ||= !hasBone || (field.position && (state.bone !== "hips" || !state.position));
        setValue(input, String(value));
      }
    }
    autoKey.checked = state.autoKey; autoKey.disabled = state.readOnly;
    for (const badge of badges) badge.hidden = !state.dirty;
    for (const lock of locks) {
      lock.disabled = state.readOnly || (!state.selectedKeyId && !state.dirty);
      const caption = text((state.dirty ? state.poseLocked ?? state.locked : state.locked) ? "unlock" : "lock");
      if (lock.textContent !== caption) lock.textContent = caption;
      lock.setAttribute("aria-pressed", String(state.dirty ? state.poseLocked ?? state.locked : state.locked));
    }
    setValue(retime, String(state.atS)); retime.max = state.duration === undefined ? "" : String(state.duration);
    setValue(easing, state.easing);
    for (const box of notices) box.restore.disabled = state.readOnly;
  }
  sync();
  return { sync, notice, dispose() { disposers.forEach(dispose => dispose()); inspector.remove(); timeline.remove(); } };
}
