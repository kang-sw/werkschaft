import type { StudioBridge } from "./bridge.ts";
import type { Side } from "./fk-baseline.ts";
import { studioText } from "./inspector.ts";
import type { LimbHandle, LimbState, LimbTransactionController } from "./limb-transaction.ts";

export type { Side } from "./fk-baseline.ts";
export type { LimbHandle, LimbState, LimbTransactionController } from "./limb-transaction.ts";
export type LimbTransactionState = LimbState;

export const LIMB_PANEL_TEXT = {
  section_title: "js.companion.rig_studio.limb.section_title",
  strip_aria: "js.companion.rig_studio.limb.strip_aria",
  focus_label: "js.companion.rig_studio.limb.focus_label",
  focus_left: "js.companion.rig_studio.limb.focus_left",
  focus_right: "js.companion.rig_studio.limb.focus_right",
  auto_clavicle: "js.companion.rig_studio.limb.auto_clavicle",
  auto_clavicle_na: "js.companion.rig_studio.limb.auto_clavicle_na",
  auto_clavicle_na_hint: "js.companion.rig_studio.limb.auto_clavicle_na_hint",
  fingers: "js.companion.rig_studio.limb.fingers",
  palm_binding: "js.companion.rig_studio.limb.palm_binding",
  palm_binding_hint: "js.companion.rig_studio.limb.palm_binding_hint",
  commit_ik_cue: "js.companion.rig_studio.limb.commit_ik_cue",
  commit_ik_cue_disabled: "js.companion.rig_studio.limb.commit_ik_cue_disabled",
  suspended_badge: "js.companion.rig_studio.limb.suspended_badge",
  owner_cue: "js.companion.rig_studio.limb.owner_cue",
  owner_label: "js.companion.rig_studio.limb.owner_label",
} as const;

export interface LimbOwnerIdentity {
  readonly identity: { readonly atS: number; readonly opcode: string; readonly target: string };
}

/** Localized owner label for LimbTransactionHost.ownerLabel(owner). */
export function formatLimbOwnerLabel(owner: LimbOwnerIdentity): string {
  const { opcode, target, atS } = owner.identity;
  const cue = target ? `${opcode}:${target}` : opcode;
  return studioText(LIMB_PANEL_TEXT.owner_label, cue, atS.toFixed(2));
}

type LimbTextKey = keyof typeof LIMB_PANEL_TEXT;

interface BoneBadgeNodes {
  readonly wrap: HTMLElement;
  readonly suspended: HTMLElement;
  readonly owner: HTMLElement;
}

const HAND_OR_FINGER_BONE = /^(left|right)(Hand|Thumb|Index|Middle|Ring|Little)/;

function boneSide(bone: string): Side | null {
  if (bone.startsWith("left")) return "left";
  if (bone.startsWith("right")) return "right";
  return null;
}

function selectedHandBoneSide(S: StudioBridge): Side | null {
  const selection = S.author?.getSelection?.();
  const bone = selection?.kind === "bone" ? selection.bone : S.stage?.getSelectedAuthorBone?.() ?? null;
  if (!bone) return null;
  const match = HAND_OR_FINGER_BONE.exec(bone);
  return match ? (match[1] as Side) : null;
}

function ownerLabelForSide(handles: readonly LimbHandle[], side: Side | null): string {
  if (!side) return "";
  let fallback = "";
  for (const handle of handles) {
    if (handle.side !== side) continue;
    const label = handle.ownerLabel?.trim() ?? "";
    if (!label) continue;
    if (handle.owner === "cue") {
      if (!handle.finger) return label;
      if (!fallback) fallback = label;
    } else if (handle.suspended && !fallback) {
      fallback = label;
    }
  }
  return fallback;
}

function activeCommitSide(state: LimbState): Side | null {
  if (state.focus) return state.focus;
  if (state.handFocus) return state.handFocus;
  let candidate: Side | null = null;
  for (const handle of state.handles) {
    if (!handle.available || handle.owner !== "transient") continue;
    if (candidate && candidate !== handle.side) return null;
    candidate = handle.side;
  }
  return candidate;
}

function canCommitSide(state: LimbState, side: Side | null): boolean {
  if (!side) return false;
  const sideHandles = state.handles.filter(handle => handle.side === side);
  if (sideHandles.length === 0) return true;
  return sideHandles.some(handle => handle.available && handle.owner === "transient");
}

function setText(node: HTMLElement, value: string): void {
  if (node.textContent !== value) node.textContent = value;
}

function setTitleAndDescription(node: HTMLElement, value: string): void {
  if (node.title !== value) node.title = value;
  if (value) {
    if (node.getAttribute?.("aria-description") !== value) node.setAttribute("aria-description", value);
  } else {
    node.removeAttribute?.("aria-description");
  }
}

function setPressed(node: HTMLElement, on: boolean): void {
  const next = String(on);
  if (node.getAttribute?.("aria-pressed") !== next) node.setAttribute("aria-pressed", next);
  node.classList?.toggle("rs-on", on);
}

function setChecked(node: HTMLElement, on: boolean): void {
  const next = String(on);
  if (node.getAttribute?.("aria-checked") !== next) node.setAttribute("aria-checked", next);
  node.classList?.toggle("rs-on", on);
}

/** Mounts minimal limb controls into the existing Rig Studio context strip and
 * inspector hosts, and annotates inspector [data-bone] rows in place with
 * localized IK-suspended badges and handle-derived owner cue labels. */
export function mountLimbPanel(
  S: StudioBridge,
  limb: LimbTransactionController,
  doc: Document = document,
): { sync(): void; dispose(): void } {
  const text = (key: LimbTextKey, ...args: (string | number)[]) => studioText(LIMB_PANEL_TEXT[key], ...args);
  const el = <K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", value?: string): HTMLElementTagNameMap[K] => {
    const node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (value !== undefined) node.textContent = value;
    return node;
  };
  const disposers: (() => void)[] = [];
  const listen = (node: HTMLElement, type: string, handler: (event: Event) => void) => {
    node.addEventListener(type, handler);
    disposers.push(() => node.removeEventListener?.(type, handler));
  };

  let palmBinding = false;
  let lastBoneHandSide: Side | null = null;
  let syncing = false;
  const boneBadges = new WeakMap<HTMLElement, BoneBadgeNodes>();

  const isEditingEnabled = (): boolean =>
    S.getSelectedItem()?.kind === "clip-v2" && S.state.drawerMode === "timeline-v2";

  const isReadOnly = (): boolean =>
    !!S.getSelectedItem()?.readOnly || !S.isPackAuthorable(S.state.packInfo).ok;

  const toggleAutoClavicle = () => {
    const state = limb.state();
    if (!state.autoClavicleApplicable) return;
    limb.setAutoClavicle(!state.autoClavicle);
    sync();
  };
  const toggleFingers = () => {
    const state = limb.state();
    const next = !state.fingers;
    if (next && !state.handFocus) {
      const side = state.focus ?? selectedHandBoneSide(S);
      if (side) limb.handFocus(side);
    }
    limb.setFingers(next);
    sync();
  };
  const togglePalmBinding = () => {
    palmBinding = !palmBinding;
    sync();
  };
  const toggleFocus = (side: Side) => {
    const state = limb.state();
    const active = state.handFocus ?? state.focus;
    const next = active === side ? null : side;
    limb.focus(next);
    limb.handFocus(next);
    sync();
  };
  const commitIKCue = () => {
    if (isReadOnly()) return;
    const state = limb.state();
    const side = activeCommitSide(state);
    if (!canCommitSide(state, side)) return;
    limb.commitAsIKCue(side!, { palmBinding });
    sync();
  };

  // 1. Optional viewport context strip host (#studioContextStrip)
  const stripRoot = doc.getElementById?.("studioContextStrip") ?? null;
  let stripGroup: HTMLDivElement | null = null;
  let stripAutoClavicle: HTMLButtonElement | null = null;
  let stripAutoClavicleNA: HTMLSpanElement | null = null;
  let stripFingers: HTMLButtonElement | null = null;
  let stripPalmBinding: HTMLButtonElement | null = null;
  let stripCommit: HTMLButtonElement | null = null;

  if (stripRoot) {
    stripGroup = el("div", "rsa-limb-strip");
    stripGroup.id = "stripLimb";
    stripGroup.setAttribute("role", "group");
    stripGroup.setAttribute("aria-label", text("strip_aria"));

    stripAutoClavicle = el("button", "rsa-strip-pill", text("auto_clavicle"));
    stripAutoClavicle.type = "button";
    stripAutoClavicle.id = "stripAutoClavicle";
    stripAutoClavicle.setAttribute("aria-pressed", "false");

    stripAutoClavicleNA = el("span", "rsa-strip-hint rsa-limb-na", text("auto_clavicle_na"));
    stripAutoClavicleNA.id = "stripAutoClavicleNA";
    stripAutoClavicleNA.hidden = true;

    stripFingers = el("button", "rsa-strip-pill", text("fingers"));
    stripFingers.type = "button";
    stripFingers.id = "stripFingers";
    stripFingers.setAttribute("aria-pressed", "false");

    stripPalmBinding = el("button", "rsa-strip-pill", text("palm_binding"));
    stripPalmBinding.type = "button";
    stripPalmBinding.id = "stripPalmBinding";
    stripPalmBinding.setAttribute("aria-pressed", "false");
    setTitleAndDescription(stripPalmBinding, text("palm_binding_hint"));

    stripCommit = el("button", "rsa-strip-pill", text("commit_ik_cue"));
    stripCommit.type = "button";
    stripCommit.id = "stripCommitIKCue";

    stripGroup.append(stripAutoClavicle, stripAutoClavicleNA, stripFingers, stripPalmBinding, stripCommit);
    stripRoot.append(stripGroup);

    listen(stripAutoClavicle, "click", toggleAutoClavicle);
    listen(stripFingers, "click", toggleFingers);
    listen(stripPalmBinding, "click", togglePalmBinding);
    listen(stripCommit, "click", commitIKCue);
    for (const button of [stripAutoClavicle, stripFingers, stripPalmBinding, stripCommit]) {
      listen(button, "click", event => {
        if ((event as MouseEvent).detail > 0) button.blur?.();
      });
    }
  }

  // 2. Optional inspector host (#studioInspectorProperties / #studioInspectorPane)
  const inspPane = doc.getElementById?.("studioInspectorPane") ?? null;
  const inspProps = doc.getElementById?.("studioInspectorProperties") ?? null;
  const inspHost = inspProps ?? inspPane;
  let inspSection: HTMLElement | null = null;
  let inspOwnerBadge: HTMLSpanElement | null = null;
  let inspLeftBtn: HTMLButtonElement | null = null;
  let inspRightBtn: HTMLButtonElement | null = null;
  let inspAutoClavicle: HTMLButtonElement | null = null;
  let inspAutoClavicleNA: HTMLSpanElement | null = null;
  let inspFingers: HTMLButtonElement | null = null;
  let inspPalmBinding: HTMLButtonElement | null = null;
  let inspCommit: HTMLButtonElement | null = null;

  if (inspHost) {
    inspSection = el("section", "rs-insp-sec rsa-limb-panel");
    inspSection.id = "studioLimbInspector";
    inspSection.setAttribute("aria-label", text("section_title"));

    const head = el("div", "rs-insp-sec-h");
    head.append(el("span", "rs-sec-t", text("section_title")));
    inspOwnerBadge = el("span", "rs-lock-badge rsa-limb-owner-badge");
    inspOwnerBadge.id = "studioLimbOwnerBadge";
    inspOwnerBadge.setAttribute("role", "status");
    inspOwnerBadge.hidden = true;
    head.append(inspOwnerBadge);
    inspSection.append(head);

    const focusRow = el("div", "rs-row-sw");
    focusRow.append(el("span", "", text("focus_label")));
    const focusSeg = el("div", "rs-seg");
    focusSeg.id = "studioLimbFocus";
    focusSeg.setAttribute("role", "group");
    focusSeg.setAttribute("aria-label", text("focus_label"));
    inspLeftBtn = el("button", "", text("focus_left"));
    inspLeftBtn.type = "button";
    inspLeftBtn.dataset.limbFocus = "left";
    inspLeftBtn.setAttribute("aria-pressed", "false");
    inspRightBtn = el("button", "", text("focus_right"));
    inspRightBtn.type = "button";
    inspRightBtn.dataset.limbFocus = "right";
    inspRightBtn.setAttribute("aria-pressed", "false");
    focusSeg.append(inspLeftBtn, inspRightBtn);
    focusRow.append(focusSeg);
    inspSection.append(focusRow);

    const makeSwitchRow = (id: string, labelKey: LimbTextKey, extraBadge?: HTMLElement) => {
      const row = el("label", "rs-row-sw");
      row.htmlFor = id;
      const sw = el("button", "rs-switch");
      sw.type = "button";
      sw.id = id;
      sw.setAttribute("role", "switch");
      sw.setAttribute("aria-checked", "false");
      sw.setAttribute("aria-label", text(labelKey));
      row.append(el("span", "", text(labelKey)));
      if (extraBadge) row.append(extraBadge);
      row.append(sw);
      inspSection!.append(row);
      return sw;
    };

    inspAutoClavicleNA = el("span", "rs-inspector-badge rsa-limb-na", text("auto_clavicle_na"));
    inspAutoClavicleNA.id = "studioLimbAutoClavicleNA";
    inspAutoClavicleNA.hidden = true;
    inspAutoClavicle = makeSwitchRow("studioLimbAutoClavicle", "auto_clavicle", inspAutoClavicleNA);
    inspFingers = makeSwitchRow("studioLimbFingers", "fingers");
    inspPalmBinding = makeSwitchRow("studioLimbPalmBinding", "palm_binding");
    setTitleAndDescription(inspPalmBinding, text("palm_binding_hint"));

    inspCommit = el("button", "rs-tbtn rs-primary rs-btn-full", text("commit_ik_cue"));
    inspCommit.type = "button";
    inspCommit.id = "studioLimbCommitIK";
    inspSection.append(inspCommit);

    inspHost.append(inspSection);

    listen(inspLeftBtn, "click", () => toggleFocus("left"));
    listen(inspRightBtn, "click", () => toggleFocus("right"));
    listen(inspAutoClavicle, "click", toggleAutoClavicle);
    listen(inspFingers, "click", toggleFingers);
    listen(inspPalmBinding, "click", togglePalmBinding);
    listen(inspCommit, "click", commitIKCue);
  }

  function ensureBoneBadges(row: HTMLElement): BoneBadgeNodes {
    const cached = boneBadges.get(row);
    if (cached) return cached;
    const existingWrap = row.querySelector?.<HTMLElement>('[data-limb-bone-badges="true"]') ?? null;
    const existingSusp = existingWrap?.querySelector?.<HTMLElement>('[data-limb-badge="suspended"]') ?? null;
    const existingOwner = existingWrap?.querySelector?.<HTMLElement>('[data-limb-badge="owner"]') ?? null;
    if (existingWrap && existingSusp && existingOwner) {
      const nodes = { wrap: existingWrap, suspended: existingSusp, owner: existingOwner };
      boneBadges.set(row, nodes);
      return nodes;
    }
    const wrap = el("span", "rsa-limb-bone-badges");
    wrap.dataset.limbBoneBadges = "true";
    const suspended = el("span", "rs-lock-badge rs-locked rsa-limb-suspended");
    suspended.dataset.limbBadge = "suspended";
    suspended.setAttribute("role", "status");
    suspended.hidden = true;
    const owner = el("span", "rs-inspector-badge rsa-limb-owner");
    owner.dataset.limbBadge = "owner";
    owner.hidden = true;
    wrap.append(suspended, owner);
    row.append(wrap);
    const nodes = { wrap, suspended, owner };
    boneBadges.set(row, nodes);
    return nodes;
  }

  function syncBoneRows(state: LimbState): void {
    const roots = new Set<HTMLElement>();
    for (const candidate of [inspPane, inspProps, doc.getElementById?.("studioSkeletonPicker"), S.ui?.inspBody]) {
      if (candidate) roots.add(candidate);
    }
    const rows = new Set<HTMLElement>();
    for (const root of roots) {
      if (root.dataset?.bone || root.getAttribute?.("data-bone")) rows.add(root);
      for (const row of root.querySelectorAll?.<HTMLElement>("[data-bone]") ?? []) rows.add(row);
    }
    for (const row of rows) {
      const bone = row.dataset?.bone || row.getAttribute?.("data-bone") || "";
      const side = boneSide(bone);
      const suspended = Boolean(bone && state.suspendedBones?.has(bone));
      const ownerLabel = ownerLabelForSide(state.handles, side);
      if (!suspended && !ownerLabel && !boneBadges.has(row) && !row.querySelector?.('[data-limb-bone-badges="true"]')) {
        continue;
      }
      const nodes = ensureBoneBadges(row);
      nodes.suspended.hidden = !suspended;
      if (suspended) {
        const msg = text("suspended_badge");
        setText(nodes.suspended, msg);
        setTitleAndDescription(nodes.suspended, msg);
      } else {
        setText(nodes.suspended, "");
        setTitleAndDescription(nodes.suspended, "");
      }
      nodes.owner.hidden = !ownerLabel;
      if (ownerLabel) {
        const msg = text("owner_cue", ownerLabel);
        setText(nodes.owner, msg);
        setTitleAndDescription(nodes.owner, msg);
      } else {
        setText(nodes.owner, "");
        setTitleAndDescription(nodes.owner, "");
      }
      nodes.wrap.hidden = !suspended && !ownerLabel;
    }
  }

  function sync(): void {
    if (syncing) return;
    syncing = true;
    try {
      const boneHandSide = selectedHandBoneSide(S);
      if (boneHandSide !== lastBoneHandSide) {
        lastBoneHandSide = boneHandSide;
        if (boneHandSide && limb.state().handFocus !== boneHandSide) {
          limb.handFocus(boneHandSide);
        }
      }
      const state = limb.state();
      const visible = isEditingEnabled();
      const readOnly = isReadOnly();
      const commitSide = activeCommitSide(state);
      const commitEnabled = !readOnly && canCommitSide(state, commitSide);
      const naHint = state.autoClavicleApplicable ? "" : text("auto_clavicle_na_hint");
      const commitDisabledHint = commitEnabled ? "" : text("commit_ik_cue_disabled");
      const activeSide = state.handFocus ?? state.focus;
      const activeOwner = ownerLabelForSide(state.handles, activeSide);

      if (stripGroup) stripGroup.hidden = !visible;
      if (stripAutoClavicle) {
        stripAutoClavicle.disabled = !state.autoClavicleApplicable;
        setPressed(stripAutoClavicle, state.autoClavicleApplicable && state.autoClavicle);
        setTitleAndDescription(stripAutoClavicle, naHint);
      }
      if (stripAutoClavicleNA) {
        stripAutoClavicleNA.hidden = state.autoClavicleApplicable;
        setText(stripAutoClavicleNA, text("auto_clavicle_na"));
      }
      if (stripFingers) setPressed(stripFingers, state.fingers);
      if (stripPalmBinding) setPressed(stripPalmBinding, palmBinding);
      if (stripCommit) {
        stripCommit.disabled = !commitEnabled;
        setTitleAndDescription(stripCommit, commitDisabledHint);
      }

      if (inspSection) inspSection.hidden = !visible;
      if (inspOwnerBadge) {
        inspOwnerBadge.hidden = !activeOwner;
        setText(inspOwnerBadge, activeOwner ? text("owner_cue", activeOwner) : "");
      }
      if (inspLeftBtn) setPressed(inspLeftBtn, activeSide === "left");
      if (inspRightBtn) setPressed(inspRightBtn, activeSide === "right");
      if (inspAutoClavicle) {
        inspAutoClavicle.disabled = !state.autoClavicleApplicable;
        setChecked(inspAutoClavicle, state.autoClavicleApplicable && state.autoClavicle);
        setTitleAndDescription(inspAutoClavicle, naHint);
      }
      if (inspAutoClavicleNA) {
        inspAutoClavicleNA.hidden = state.autoClavicleApplicable;
        setText(inspAutoClavicleNA, text("auto_clavicle_na"));
      }
      if (inspFingers) setChecked(inspFingers, state.fingers);
      if (inspPalmBinding) setChecked(inspPalmBinding, palmBinding);
      if (inspCommit) {
        inspCommit.disabled = !commitEnabled;
        setTitleAndDescription(inspCommit, commitDisabledHint);
      }

      syncBoneRows(state);
    } finally {
      syncing = false;
    }
  }

  const unsubscribe = limb.subscribe(sync);
  disposers.push(unsubscribe);
  sync();

  return {
    sync,
    dispose() {
      disposers.splice(0).forEach(fn => fn());
      stripGroup?.remove?.();
      inspSection?.remove?.();
    },
  };
}
