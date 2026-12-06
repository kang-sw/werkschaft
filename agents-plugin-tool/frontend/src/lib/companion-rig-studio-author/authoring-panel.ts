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
  beginEdit?(): void;
  endEdit?(): void;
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
  sec_bone: "js.companion.rig_studio.authoring.sec_bone",
  sec_keyframe: "js.companion.rig_studio.authoring.sec_keyframe",
  no_key: "js.companion.rig_studio.authoring.no_key",
  lock_open: "js.companion.rig_studio.authoring.lock_open",
  lock_closed: "js.companion.rig_studio.authoring.lock_closed",
} as const;
const SVG_NS = "http://www.w3.org/2000/svg";
const TRASH_PATH = "M2.5 4h9M5.5 4V2.5h3V4M3.8 4l.5 8h5.4l.5-8M6 6v4M8 6v4";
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
interface ButtonOptions { mutate?: boolean; needsKey?: boolean; atPlayhead?: boolean; glyph?: string; cls?: string }

/** Owns the Inspector authoring root and binds the drawer header's sole Key (#btnAddKey)
 * and Lock (#btnLockKey) buttons; the Inspector shows lock state as a read-only badge.
 * sync patches controls without replacing focused DOM. */
export function mountAuthoringPanel(S: StudioBridge, actions: AuthoringPanelActions, doc: Document = document) {
  const pane = doc.getElementById("studioInspectorPane");
  if (!pane) return { sync() {}, notice(_text: string, _restore?: () => void) {}, dispose() {} };
  const text = (key: TextKey) => studioText(AUTHORING_TEXT[key]);
  const node = <K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", value?: string) => {
    const el = doc.createElement(tag); el.className = cls;
    if (value !== undefined) el.textContent = value;
    return el;
  };
  const section = (title: TextKey) => {
    const sec = node("div", "rs-insp-sec"), head = node("div", "rs-insp-sec-h");
    head.append(node("span", "rs-sec-t", text(title))); sec.append(head); inspector.append(sec);
    return { sec, head };
  };
  const inspector = node("section", "rsa-authoring");
  inspector.id = "studioAuthoringInspector";
  const properties = doc.getElementById("studioInspectorProperties");
  if (properties) properties.prepend(inspector);
  else {
    const header = pane.querySelector(".rs-inspector-header");
    if (header) header.after(inspector); else pane.append(inspector);
  }
  const keyButton = doc.getElementById("btnAddKey") as HTMLButtonElement | null;
  const lockButton = doc.getElementById("btnLockKey") as HTMLButtonElement | null;
  const disposers: (() => void)[] = [];
  const listen = (el: HTMLElement, event: string, run: () => void) => {
    el.addEventListener(event, run); disposers.push(() => el.removeEventListener(event, run));
  };
  const mutations: Control[] = [], poseMutations: Control[] = [], selectedOnly: Control[] = [];
  let restoreAction: (() => void) | undefined;
  const enabled = () => S.getSelectedItem()?.kind === "clip-v2" && S.state.drawerMode === "timeline-v2";
  const invoke = (action: () => void, mutate = true, needsKey = false, atPlayhead = false) => {
    const state = actions.state();
    if (!enabled() || (mutate && state.readOnly) || (needsKey && !state.selectedKeyId)) return;
    if (mutate && (atPlayhead ? state.poseLocked ?? state.locked : state.locked)) { notice(text("locked_notice")); return; }
    try { action(); } catch { notice(text("invalid_operation")); }
    sync();
  };
  const bind = (el: HTMLButtonElement, key: TextKey, run: () => void, { mutate = true, needsKey = false, atPlayhead = false }: ButtonOptions) => {
    el.dataset.action = key;
    listen(el, "click", () => invoke(run, mutate, needsKey, atPlayhead));
    if (mutate) (atPlayhead ? poseMutations : mutations).push(el);
    if (needsKey) selectedOnly.push(el);
    return el;
  };
  const button = (root: HTMLElement, key: TextKey, run: () => void, opts: ButtonOptions = {}) => {
    const el = node("button", opts.cls ?? "rsa-authoring-button", opts.glyph ?? text(key)); el.type = "button";
    if (opts.glyph !== undefined) { el.title = text(key); el.setAttribute("aria-label", text(key)); }
    root.append(el);
    return bind(el, key, run, opts);
  };
  const label = (root: HTMLElement, key: TextKey, input: HTMLElement) => {
    const el = node("label", "rsa-authoring-field");
    el.append(node("span", "", text(key)), input); root.append(el);
  };

  // Section: selected bone / prop
  const boneSec = section("sec_bone").sec;
  const bone = node("select"); bone.id = "studioAuthoringBone";
  const fullPose = node("option", "", text("full_pose")); fullPose.value = ""; bone.append(fullPose);
  const boneOptions = HUMANOID_BONES.map(name => {
    const option = node("option", "", name); option.value = name; bone.append(option); return option;
  });
  label(boneSec, "bone", bone);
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
      let rangeEditing = false;
      const endRangeEdit = () => {
        if (!rangeEditing) return;
        rangeEditing = false;
        actions.endEdit?.();
      };
      listen(range, "pointerdown", () => {
        if (rangeEditing || !enabled() || actions.state().readOnly) return;
        rangeEditing = true;
        actions.beginEdit?.();
      });
      listen(range, "input", () => edit(range));
      listen(range, "change", endRangeEdit);
      listen(range, "pointerup", endRangeEdit);
      listen(range, "pointercancel", endRangeEdit);
      listen(range, "blur", endRangeEdit);
      listen(number, "change", () => edit(number));
    }
    boneSec.append(group); return group;
  };
  const rotation = vector(false), position = vector(true);
  const autoRow = node("label", "rs-row-sw"), autoKey = node("button", "rs-switch");
  autoKey.type = "button"; autoKey.id = "studioAuthoringAutoKey";
  autoKey.setAttribute("role", "switch"); autoKey.setAttribute("aria-checked", "false");
  autoRow.htmlFor = autoKey.id; autoRow.append(node("span", "", text("auto_key")), autoKey); boneSec.append(autoRow);
  listen(autoKey, "click", () => {
    const state = actions.state();
    if (!state.readOnly) invoke(() => actions.autoKey(!state.autoKey), false);
  });

  // Section: selected keyframe — lock badge, navigation/time, easing, key CRUD.
  const { sec: keySec, head: keyHead } = section("sec_keyframe");
  const badge = node("span", "rs-lock-badge"); badge.id = "studioLockBadge"; badge.setAttribute("role", "status");
  keyHead.append(badge);
  const empty = node("div", "rs-insp-empty", text("no_key")); keySec.append(empty);
  const nav = node("div", "rsa-kf-nav"); keySec.append(nav);
  button(nav, "previous", () => actions.previous(), { mutate: false, glyph: "‹", cls: "rs-ib" });
  const retime = node("input"); retime.type = "number"; retime.min = "0"; retime.step = "0.001"; retime.id = "studioAuthoringRetime";
  retime.setAttribute("aria-label", text("retime")); retime.title = text("retime");
  nav.append(retime); mutations.push(retime); selectedOnly.push(retime);
  listen(retime, "change", () => {
    const value = retime.valueAsNumber, duration = actions.state().duration;
    if (!retime.value.trim() || !Number.isFinite(value) || value < 0 || (duration !== undefined && value > duration)) {
      notice(text("invalid_operation")); return;
    }
    invoke(() => actions.retime(value), true, true);
  });
  button(nav, "next", () => actions.next(), { mutate: false, glyph: "›", cls: "rs-ib" });
  const easing = node("select"); easing.id = "studioAuthoringEasing";
  for (const [value, key] of Object.entries(easingLabels)) {
    const option = node("option", "", studioText(key)); option.value = value; easing.append(option);
  }
  label(keySec, "easing", easing); mutations.push(easing); selectedOnly.push(easing);
  listen(easing, "change", () => {
    if (Object.hasOwn(easingLabels, easing.value)) invoke(() => actions.easing(easing.value), true, true);
  });
  const tools = node("div", "rsa-kf-acts"); keySec.append(tools);
  button(tools, "duplicate", () => actions.duplicate(), { needsKey: true, cls: "rs-btn" });
  button(tools, "seam", () => actions.seam(), { cls: "rs-btn" });
  const del = button(tools, "delete", () => actions.delete(), { needsKey: true, glyph: "", cls: "rs-ib rs-danger" });
  const trash = doc.createElementNS(SVG_NS, "svg"), trashPath = doc.createElementNS(SVG_NS, "path");
  trash.setAttribute("class", "rs-ic"); trash.setAttribute("viewBox", "0 0 14 14"); trash.setAttribute("aria-hidden", "true");
  trashPath.setAttribute("d", TRASH_PATH); trash.append(trashPath); del.append(trash);
  const dirtyBadge = node("span", "rsa-authoring-dirty", text("dirty")); dirtyBadge.hidden = true; keySec.append(dirtyBadge);
  const box = node("div", "rsa-authoring-notice"), message = node("span"), restore = node("button", "rsa-authoring-button", text("restore_locked"));
  box.hidden = true; box.setAttribute("role", "status"); box.setAttribute("aria-live", "polite");
  restore.type = "button"; restore.hidden = true;
  listen(restore, "click", () => {
    if (actions.state().readOnly || !restoreAction) return;
    try { restoreAction(); notice(""); } catch { notice(text("invalid_operation")); } sync();
  });
  box.append(message, restore); keySec.append(box);

  // Drawer header: the only Key and Lock controls. Lock is independent of Key; the
  // controller commits a dirty draft if needed.
  if (keyButton) bind(keyButton, "key", () => actions.key(), { atPlayhead: true });
  if (lockButton) {
    lockButton.dataset.action = "lock";
    listen(lockButton, "click", () => {
      const state = actions.state();
      if (!enabled() || state.readOnly || (!state.selectedKeyId && !state.dirty)) return;
      try { actions.lock(); } catch { notice(text("invalid_operation")); } sync();
    });
  }

  const setValue = (input: HTMLInputElement | HTMLSelectElement, value: string) => {
    if (doc.activeElement !== input && input.value !== value) input.value = value;
  };
  function notice(value: string, restoreWith?: () => void) {
    restoreAction = restoreWith;
    if (message.textContent !== value) message.textContent = value;
    box.hidden = !value; restore.hidden = !restoreWith; restore.disabled = actions.state().readOnly;
  }
  function sync() {
    const state = actions.state(), visible = enabled();
    inspector.hidden = !visible;
    if (keyButton) keyButton.hidden = !visible;
    if (lockButton) lockButton.hidden = !visible;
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
    autoKey.setAttribute("aria-checked", String(state.autoKey)); autoKey.disabled = state.readOnly;
    dirtyBadge.hidden = !state.dirty;
    const locked = state.dirty ? state.poseLocked ?? state.locked : state.locked;
    if (lockButton) {
      lockButton.disabled = state.readOnly || (!state.selectedKeyId && !state.dirty);
      lockButton.title = text(locked ? "unlock" : "lock");
      lockButton.setAttribute("aria-pressed", String(locked));
      lockButton.classList.toggle("rs-on", locked);
    }
    const caption = text(locked ? "lock_closed" : "lock_open");
    if (badge.textContent !== caption) badge.textContent = caption;
    badge.classList.toggle("rs-locked", locked);
    empty.hidden = !!state.selectedKeyId;
    setValue(retime, String(state.atS)); retime.max = state.duration === undefined ? "" : String(state.duration);
    setValue(easing, state.easing);
    restore.disabled = state.readOnly;
  }
  sync();
  return {
    sync, notice,
    dispose() {
      disposers.forEach(dispose => dispose()); inspector.remove();
      if (keyButton) keyButton.hidden = true;
      if (lockButton) lockButton.hidden = true;
    },
  };
}
