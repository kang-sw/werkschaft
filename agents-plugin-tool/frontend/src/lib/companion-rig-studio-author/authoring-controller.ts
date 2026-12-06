import type { AuthorGizmoView, StudioBridge, StudioItem } from "./bridge.ts";
import type { StudioAsset } from "./asset.ts";
import { validateClipV2, type ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { NumericLiteral } from "./numbers.ts";
import { patchNumericLiteral } from "./numbers.ts";
import { recompileStudioAsset } from "./asset.ts";
import { createPoseDraft } from "./pose-draft.ts";
import { createDraftHistory } from "./draft-history.ts";
import { createKeyframeLocks, LockedKeyframeError } from "./locks.ts";
import type { KeyframeLocks, KeyframeRetime } from "./locks.ts";
import { insertKeyframe, readKeyframes, duplicateKeyframe, deleteKeyframe, retimeKeyframe,
  previousKeyframe, nextKeyframe, setKeyframeEasing, matchSeam } from "./timeline-ops.ts";
import type { V2Easing } from "./timeline-ops.ts";
import { mirrorPose, resetPose, copyPose, pastePose } from "./bone-gizmo.ts";
import type { HumanoidPose } from "./bone-gizmo.ts";
import { mountAuthoringPanel, AUTHORING_TEXT } from "./authoring-panel.ts";
import { bindGizmo, cueIdentityOf, rebindCueStep } from "./gizmo.ts";
import type { CueIdentity, GizmoSlot } from "./gizmo.ts";
import { groupTimeline } from "./timeline.ts";
import type { PoseAction } from "./toolbar.ts";
import { studioText } from "./inspector.ts";

interface AuthoringOptions {
  install(item: StudioItem, document: ClipV2Document): void;
  refresh(): void;
  release(): void;
  seek(atS: number): void;
  changed?(): void;
  rebindCue?(stepIndex: number, slot?: GizmoSlot): void;
  gizmoView?(): AuthorGizmoView | undefined;
}
interface DraftHistoryHost {
  draftHistory?: {
    canUndo(): boolean;
    canRedo(): boolean;
    undo(): boolean;
    redo(): boolean;
    isActive(): boolean;
  };
  syncTopBar?(): void;
  renderInspector?(): void;
}
type InspectorCueElement = {
  dataset?: Record<string, string>;
  querySelector?(selector: string): InspectorCueElement | null;
};
const TARGETED_CHANNEL_OPS = new Set(["ik", "ik_off", "prop", "expr", "bone", "blend", "blend_off"]);
const stepChannel = (step: readonly unknown[]) =>
  `${String(step[0])}:${TARGETED_CHANNEL_OPS.has(String(step[0])) ? String(step[1]) : ""}`;

/** Owns only authoring state. Persisted mutations all use the classic history manager. */
export function createStudioAuthoringController(S: StudioBridge, options: AuthoringOptions) {
  let previewAsset: StudioAsset | undefined;
  let clipboard: HumanoidPose | undefined, clipboardHips: [number, number, number] | undefined;
  let locks: KeyframeLocks | undefined, identity = "";
  let lastSyncedClip: ClipV2Document | undefined;
  const retimeEdges: KeyframeRetime[] = [];
  const draftHistory = createDraftHistory<ClipV2Document>();
  let draftHistoryScope = "";
  let draftHistoryAtS: number | null = null;
  let activeCue: CueIdentity | null = null;
  let activeCueStep = -1;
  let pendingCueRebind = false;
  let editDepth = 0;
  let editing = false, autoAfterEdit = false;
  let draggingBone = false;
  let panel: ReturnType<typeof mountAuthoringPanel> | undefined;
  const item = () => S.getSelectedItem();
  const at = () => Math.max(0, Math.min(600, Math.round(S.state.playTime * 1000) / 1000));
  const scopeIdentity = () => JSON.stringify([S.state.packInfo?.id ?? "", item()?.key ?? ""]);
  const syncTopBar = () => { (S as DraftHistoryHost).syncTopBar?.(); };
  const document = () => item()?.kind === "clip-v2" ? draft.getOverlayDocument() ?? item()?.clip ?? null : null;
  const writable = () => item()?.kind === "clip-v2" && !!item()?.v2Asset && !item()?.readOnly && S.isPackAuthorable(S.state.packInfo).ok && S.state.drawerMode !== "calibration" && S.state.drawerMode !== "sm";
  function clearDraftHistory() {
    if (!draftHistoryScope && draftHistoryAtS === null && !draftHistory.isActive()
      && !draftHistory.canUndo() && !draftHistory.canRedo()) return;
    draftHistory.clear();
    draftHistoryScope = "";
    draftHistoryAtS = null;
    syncTopBar();
  }
  function inspectorBody(): { querySelector?(s: string): InspectorCueElement | null } | undefined {
    return (S.ui as { inspBody?: { querySelector?(s: string): InspectorCueElement | null } } | undefined)?.inspBody;
  }
  function readInspectorCue(doc: ClipV2Document): { id: CueIdentity; stepIndex: number } | null {
    const active = inspectorBody()?.querySelector?.(".rsa-cue.rsa-cue-active");
    const stepIndex = Number(active?.dataset?.step);
    if (!Number.isInteger(stepIndex) || stepIndex < 0 || stepIndex >= doc.steps.length) return null;
    const slot: GizmoSlot = active?.querySelector?.(".rsa-cue-pole.rsa-cue-slot-active") ? "pole" : "target";
    const id = cueIdentityOf(doc, stepIndex, slot);
    return id ? { id, stepIndex } : null;
  }
  function syncStageCueGizmo(doc: ClipV2Document, stepIndex: number, slot: GizmoSlot) {
    if (stepIndex < 0 || stepIndex >= doc.steps.length || S.stage?.getSelectedAuthorBone?.()) return;
    const op = String(doc.steps[stepIndex]![0]);
    if (!["ik", "look", "hips", "prop"].includes(op)) return;
    const binding = bindGizmo(doc, stepIndex, slot);
    S.stage?.setAuthorGizmo?.({ ...binding, ...(writable() ? {} : { mode: "readonly" as const }) }, doc.steps[stepIndex], options.gizmoView?.());
  }
  function alignDraftScope(time = at()): string {
    const scope = scopeIdentity();
    if (draftHistoryScope !== scope || S.state.playing || (draftHistoryAtS !== null && draftHistoryAtS !== time)) {
      clearDraftHistory();
      activeCue = null;
      activeCueStep = -1;
      pendingCueRebind = false;
    }
    return scope;
  }
  function notify(error: unknown) {
    panel?.notice(studioText(error instanceof LockedKeyframeError ? AUTHORING_TEXT.locked_notice : AUTHORING_TEXT.invalid_operation));
  }
  function inferRestoreRetimes(clip: ClipV2Document): KeyframeRetime[] | undefined {
    if (!locks || !retimeEdges.length) return undefined;
    const frames = new Set(readKeyframes(clip).map(frame => frame.atS));
    const currentEntries = locks.list();
    const present = new Set(currentEntries.map(entry => entry.atS));
    const removed = currentEntries.filter(entry => !entry.locked && !frames.has(entry.atS)).map(entry => entry.atS);
    const added = [...frames].filter(atS => !present.has(atS));
    if (removed.length !== 1 || added.length !== 1) return undefined;
    const [fromS, toS] = [removed[0]!, added[0]!];
    for (let i = retimeEdges.length - 1; i >= 0; i--) {
      const edge = retimeEdges[i]!;
      if ((edge.fromS === fromS && edge.toS === toS) || (edge.fromS === toS && edge.toS === fromS)) {
        return [{ fromS, toS }];
      }
    }
    return undefined;
  }
  function ensureLocks(reconcile = true) {
    const current = item(), next = JSON.stringify([S.state.packInfo?.id ?? "", current?.key ?? ""]);
    if (!current?.clip || current.kind !== "clip-v2" || current.stdRef || current.clip.schema !== "ws-companion-clip/v2" || current.clip.key !== current.key) {
      locks = undefined; identity = ""; lastSyncedClip = undefined; retimeEdges.length = 0; return;
    }
    if (next !== identity) {
      identity = next; retimeEdges.length = 0;
      locks = createKeyframeLocks(S.state.packInfo?.id ?? "", current.key);
      locks.sync(current.clip);
      lastSyncedClip = current.clip;
    } else if (reconcile && locks && current.clip !== lastSyncedClip) {
      try {
        locks.sync(current.clip, inferRestoreRetimes(current.clip));
      } catch {
        locks.sync(current.clip);
      }
      lastSyncedClip = current.clip;
    }
  }
  function selectedKey() {
    ensureLocks();
    const time = at();
    return locks?.list().findLast(key => key.atS <= time);
  }
  function install(next: ClipV2Document, retimes?: readonly KeyframeRetime[], restore = false): boolean {
    const current = item();
    if (!writable() || !current?.clip) return false;
    ensureLocks();
    try {
      if (!restore) locks?.guard(current.clip, next);
      const apply = () => options.install(current, next);
      if (editing) apply();
      else S.history.runTx({ kind: "item", key: current.key }, apply);
      if (retimes?.length) {
        retimeEdges.push(...retimes);
        if (retimeEdges.length > 64) retimeEdges.splice(0, retimeEdges.length - 64);
      }
      locks?.sync(current.clip!, retimes);
      lastSyncedClip = current.clip;
      options.release();
      return true;
    } catch (error) { notify(error); return false; }
  }
  const draft = createPoseDraft({
    getDocument: () => item()?.kind === "clip-v2" ? item()?.clip ?? null : null,
    commit: next => {
      if (!install(next)) return false;
      clearDraftHistory();
      options.refresh(); return true;
    },
    preview(next) {
      const asset = item()?.v2Asset;
      previewAsset = next && asset ? recompileStudioAsset(asset, next) : undefined;
      S.evaluateCurrentPose(); panel?.sync(); options.changed?.();
    },
    notice: () => panel?.notice(studioText(AUTHORING_TEXT.draft_discarded)),
  });
  function edit(next: ClipV2Document) {
    if (!writable()) return false;
    ensureLocks();
    const time = at();
    const scope = alignDraftScope(time);
    draftHistoryScope = scope;
    draftHistoryAtS = time;
    const before = draft.getOverlayDocument();
    try {
      if (item()?.clip) locks?.guard(item()!.clip!, next);
      const edited = draft.edit(next, time);
      if (!draft.getDraftPoseState().auto_key) {
        const after = draft.getOverlayDocument();
        if (draftHistory.record(before, after)) syncTopBar();
      }
      return edited;
    } catch (error) { notify(error); return false; }
  }
  function applyDraftSnapshot(target: ClipV2Document | null): boolean {
    const current = item();
    if (!current?.clip || !writable()) return false;
    const priorDoc = document() ?? current.clip;
    const cueRef = readInspectorCue(priorDoc) ?? (activeCue ? { id: activeCue, stepIndex: activeCueStep } : null);
    ensureLocks();
    try {
      if (target !== null) locks?.guard(current.clip, target);
    } catch (error) {
      notify(error);
      return false;
    }
    const wasAuto = draft.getDraftPoseState().auto_key;
    if (wasAuto) draft.setAutoKey(false);
    try {
      if (target === null) draft.discard("history");
      else draft.edit(target, at());
    } finally {
      if (wasAuto) draft.setAutoKey(wasAuto);
    }
    const afterDoc = document();
    if (afterDoc && cueRef) {
      const rebound = rebindCueStep(afterDoc, cueRef.id, cueRef.stepIndex);
      activeCue = { ...cueRef.id };
      activeCueStep = rebound;
      if (rebound >= 0) {
        if (rebound !== cueRef.stepIndex) options.rebindCue?.(rebound, cueRef.id.slot);
        syncStageCueGizmo(afterDoc, rebound, cueRef.id.slot);
      }
    }
    (S as DraftHistoryHost).renderInspector?.();
    panel?.sync();
    syncTopBar();
    return true;
  }
  function stepAtS(doc: ClipV2Document, index: number): number | undefined {
    if (index < 0 || index >= doc.steps.length) return undefined;
    let currentAt = 0;
    for (let i = 0; i <= index; i++) {
      const step = doc.steps[i]!;
      if (step[0] === "at" && typeof step[1] === "number") currentAt = step[1];
    }
    return currentAt;
  }
  function applyDraftHistoryStep(undo: boolean): boolean {
    const current = item();
    if (!current?.clip || !writable()) return false;
    const preview = undo ? draftHistory.peekUndo() : draftHistory.peekRedo();
    if (!preview.applied) return false;
    ensureLocks();
    try {
      if (preview.state !== null) locks?.guard(current.clip, preview.state);
    } catch (error) {
      notify(error);
      return false;
    }
    const step = undo ? draftHistory.undo() : draftHistory.redo();
    if (!step.applied) return false;
    return applyDraftSnapshot(step.state);
  }
  const undoDraft = () => applyDraftHistoryStep(true);
  const redoDraft = () => applyDraftHistoryStep(false);
  function writeCues(base: ClipV2Document, cues: readonly (readonly unknown[])[]) {
    // Patch existing steps in-place within the target timestamp group (including split/implicit-0 blocks).
    const time = at();
    if (!groupTimeline(base).some(group => group.atS === time)) return insertKeyframe(base, time, cues);

    // Merge only authored bone keys. Keep every other pose value (including expression ASTs).
    const next = structuredClone(base);
    let scanAt = 0, insertionAnchor = -1;
    const indices: number[] = [];
    next.steps.forEach((step, i) => {
      if (step[0] === "at" && typeof step[1] === "number") scanAt = step[1];
      if (scanAt === time) {
        insertionAnchor = i;
        if (step[0] !== "at") indices.push(i);
      }
    });
    const pending: unknown[][] = [];
    for (const cue of cues) {
      const bones = cue[0] === "bone" ? { [String(cue[1])]: cue.slice(2, 5) }
        : cue[0] === "pose" ? cue[1] as Record<string, unknown> : null;
      if (bones) {
        const cueOptions = cue[cue[0] === "bone" ? 5 : 2] ?? { dur: 0 };
        // A pose shares timing across all its bones. Merge only when options match;
        // otherwise retain untouched timing and emit a separate targeted bone cue.
        const poseIndex = indices.findLast(i => next.steps[i]![0] === "pose"
          && JSON.stringify(next.steps[i]![2]) === JSON.stringify(cueOptions));
        for (const [bone, value] of Object.entries(bones)) {
          for (const i of indices) {
            const step = next.steps[i]!;
            if (step[0] === "pose") delete (step[1] as Record<string, unknown>)[bone];
            if (step[0] === "bone" && step[1] === bone) next.steps[i] = [];
          }
          if (poseIndex !== undefined) {
            (next.steps[poseIndex]![1] as Record<string, unknown>)[bone] = structuredClone(value);
          } else pending.push(["bone", bone, ...value as unknown[], structuredClone(cueOptions)]);
        }
      } else {
        const matches = indices.filter(i => stepChannel(next.steps[i]!) === stepChannel(cue));
        if (matches.length) {
          next.steps[matches[0]!] = structuredClone([...cue]);
          for (const i of matches.slice(1)) next.steps[i] = [];
        } else pending.push(structuredClone([...cue]));
      }
    }
    next.steps.splice(insertionAnchor + 1, 0, ...pending);
    next.steps = next.steps.filter(step => step.length && (step[0] !== "pose" || Object.keys(step[1] as object).length));
    return validateClipV2(JSON.stringify(next), base.key).document;
  }

  function cue(step: readonly unknown[], base = document()) {
    const lengths: Record<string, number> = { bone: 5, pose: 2, hips: 2, ik: 3, ik_off: 2, prop: 3, look: 2, expr: 3 };
    const minimum = lengths[String(step[0])];
    const last = step.at(-1);
    const instantaneous = minimum === undefined ? step : step.length > minimum && last && typeof last === "object" && !Array.isArray(last)
      ? [...step.slice(0, -1), { ...last, dur: 0 }] : [...step, { dur: 0 }];
    return !!base && edit(writeCues(base, [instantaneous]));
  }
  function poseAction(action: PoseAction) {
    const pose = S.stage?.getHumanoidPose?.() ?? {};
    const hips = S.stage?.getAuthorHipsPosition?.();
    if (action === "copy") {
      clipboard = copyPose(pose); clipboardHips = hips ? [...hips] : undefined; return;
    }
    const base = document();
    if (!base || !writable()) return;
    const selected = S.stage?.getSelectedAuthorBone?.();
    const next = action === "reset" ? resetPose(pose, selected ?? undefined)
      : action === "mirror" ? mirrorPose(pose) : clipboard ? pastePose(pose, clipboard, Object.keys(pose)) : undefined;
    if (!next) return;
    const affected = Object.fromEntries(Object.entries(next).filter(([bone, rotation]) =>
      JSON.stringify(rotation) !== JSON.stringify(pose[bone])));
    const cues: unknown[][] = Object.keys(affected).length ? [["pose", affected, { dur: 0 }]] : [];
    const nextHips = action === "reset" && (!selected || selected === "hips") ? [0, 0, 0]
      : action === "mirror" && hips ? [-hips[0], hips[1], hips[2]] : action === "paste" ? clipboardHips : undefined;
    if (nextHips && JSON.stringify(nextHips) !== JSON.stringify(hips)) cues.push(["hips", nextHips, { dur: 0 }]);
    if (!cues.length) return;
    edit(writeCues(base, cues)); panel?.sync();
  }

  function key() {
    if (!writable()) return;
    if (!draft.commit()) {
      if (draft.getDraftPoseState().dirty) return;
      const base = document();
      const change = S.stage?.getSelectedAuthorBone?.() ? S.stage?.getAuthorBoneEdit?.() : undefined;
      if (base && change && install(writeCues(base, [["bone", change.bone, ...change.rotation, { dur: 0 }]]))) {
        clearDraftHistory();
        options.refresh();
      }
    }
    panel?.sync();
  }
  function mutate(fn: (clip: ClipV2Document, time: number) => ClipV2Document, retimes?: readonly KeyframeRetime[]) {
    const current = item(), keyframe = selectedKey();
    if (!current?.clip || !writable()) return false;
    try {
      const next = fn(current.clip, keyframe?.atS ?? at());
      if (!install(next, retimes)) return false;
      draft.discard("timeline"); clearDraftHistory(); options.refresh(); panel?.sync();
      return true;
    } catch (error) { notify(error); return false; }
  }
  function retime(to: number, from = selectedKey()?.atS) {
    if (from === undefined || from === to) return;
    if (mutate(clip => retimeKeyframe(clip, from, to), [{ fromS: from, toS: to }])) options.seek(to);
  }
  function lock() {
    ensureLocks();
    if (!writable() || !item()?.clip) return;
    const dirty = draft.getDraftPoseState().dirty;
    if (dirty && !locks?.list().some(key => key.atS === at() && key.locked)) {
      if (!draft.commit()) return; // One classic history entry, then snapshot the committed bytes.
    }
    locks?.sync(item()!.clip!);
    const selected = selectedKey();
    if (!selected) return;
    locks?.setLocked(item()!.clip!, selected.id, !selected.locked);
    panel?.sync(); options.refresh(); options.changed?.();
  }
  function restoreLocks() {
    const clip = item()?.clip;
    if (!clip || !locks) return;
    let next = clip;
    for (const drift of locks.detectDrift(clip)) next = locks.restore(next, drift.id);
    if (install(next, undefined, true)) { panel?.notice(""); options.refresh(); }
  }
  const actions = {
    state() {
      const bone = S.stage?.getSelectedAuthorBone?.() ?? null;
      const pose = S.stage?.getHumanoidPose?.() ?? {};
      const selected = selectedKey();
      const group = item()?.kind === "clip-v2" && item()?.clip ? readKeyframes(item()!.clip!).find(frame => frame.atS === selected?.atS) : undefined;
      const opts = group?.steps.map(step => step.at(-1)).find(value => value && typeof value === "object" && !Array.isArray(value) && "ease" in value);
      return {
        bone, bones: Object.keys(pose), rotation: bone ? pose[bone] ?? [0, 0, 0] : [0, 0, 0],
        position: bone === "hips" ? S.stage?.getAuthorHipsPosition?.() : undefined,
        dirty: draft.getDraftPoseState().dirty, autoKey: draft.getDraftPoseState().auto_key,
        locked: !!selected?.locked, poseLocked: !!locks?.list().find(key => key.atS === at())?.locked, selectedKeyId: selected?.id ?? null,
        easing: opts && typeof opts === "object" && "ease" in opts ? String(opts.ease) : "linear",
        readOnly: !writable(), atS: selected?.atS ?? at(), duration: item()?.v2Asset?.duration,
      };
    },
    selectBone(name: string | null) { S.stage?.selectAuthorBone?.(name); panel?.sync(); options.changed?.(); },
    rotation(axis: 0 | 1 | 2, value: number) {
      const bone = S.stage?.getSelectedAuthorBone?.();
      if (!bone || !Number.isFinite(value)) return;
      const rotation = [...(S.stage?.getHumanoidPose?.()[bone] ?? [0, 0, 0])];
      rotation[axis] = value; cue(["bone", bone, ...rotation, { dur: 0 }]); panel?.sync();
    },
    position(axis: 0 | 1 | 2, value: number) {
      if (!Number.isFinite(value)) return;
      const position = [...(S.stage?.getAuthorHipsPosition?.() ?? [0, 0, 0])];
      position[axis] = value; cue(["hips", position, { dur: 0 }]); panel?.sync();
    },
    autoKey(on: boolean) { draft.setAutoKey(on); panel?.sync(); options.changed?.(); },
    key, lock,
    duplicate() {
      const current = item()?.clip, selected = selectedKey();
      if (!current || !selected) return;
      let to = at() > selected.atS ? at() : Math.min(600, selected.atS + .1);
      const times = new Set(readKeyframes(current).map(frame => frame.atS));
      while (times.has(to) && to < 600) to = Math.min(600, Math.round((to + .1) * 1000) / 1000);
      mutate((clip, time) => duplicateKeyframe(clip, time, to));
    },
    delete() { mutate(deleteKeyframe); },
    retime,
    previous() { const clip = item()?.clip, to = clip && previousKeyframe(clip, S.state.playTime); if (typeof to === "number") options.seek(to); },
    next() { const clip = item()?.clip, to = clip && nextKeyframe(clip, S.state.playTime); if (typeof to === "number") options.seek(to); },
    easing(value: string) { mutate((clip, time) => setKeyframeEasing(clip, time, value as V2Easing)); },
    seam() { mutate(clip => {
      const start = Array.isArray(clip.loop) ? clip.loop[0] : 0;
      const previous = [S.state.playTime, S.state.v2Total] as const;
      let pose: HumanoidPose = {};
      try {
        S.state.playTime = S.state.v2Total = start;
        S.evaluateCurrentPose();
        pose = S.stage?.getHumanoidPose?.() ?? {};
      } finally {
        [S.state.playTime, S.state.v2Total] = previous;
        S.evaluateCurrentPose();
      }
      const base = Object.keys(pose).length ? insertKeyframe(clip, start, [["pose", pose, { dur: 0 }]]) : clip;
      const matched = matchSeam(base);
      const end = Array.isArray(clip.loop) ? clip.loop[1] : clip.dur ?? item()?.v2Asset?.duration ?? 0;
      const target = readKeyframes(matched).find(frame => frame.atS === end);
      if (!target) return matched;
      return { ...clip, steps: [...readKeyframes(clip).filter(frame => frame.atS !== end), target]
        .sort((a, b) => a.atS - b.atS).flatMap(frame => [["at", frame.atS], ...frame.steps.map(step => [...step])]) };
    }); },
    restoreLocks,
  };
  function beginEdit() {
    if (editDepth === 0) {
      autoAfterEdit = draft.getDraftPoseState().auto_key;
      if (autoAfterEdit) draft.setAutoKey(false);
      const time = at();
      const scope = alignDraftScope(time);
      draftHistoryScope = scope;
      draftHistoryAtS = time;
    }
    editDepth++;
    editing = true;
    draftHistory.begin(draft.getOverlayDocument());
    syncTopBar();
  }
  function endEdit() {
    if (editDepth === 0) return;
    editDepth--;
    if (editDepth > 0) {
      draftHistory.end(draft.getOverlayDocument());
      return;
    }
    editing = false;
    const restoreAuto = autoAfterEdit;
    autoAfterEdit = false;
    if (restoreAuto) draft.commit();
    draftHistory.end(draft.getOverlayDocument());
    draft.setAutoKey(restoreAuto);
    if (pendingCueRebind && activeCue) {
      pendingCueRebind = false;
      const currentDoc = document();
      if (currentDoc) {
        const rebound = rebindCueStep(currentDoc, activeCue, activeCueStep);
        activeCueStep = rebound;
        if (rebound >= 0) {
          options.rebindCue?.(rebound, activeCue.slot);
          (S as DraftHistoryHost).renderInspector?.();
          syncStageCueGizmo(currentDoc, rebound, activeCue.slot);
        }
      }
    }
    panel?.sync();
    syncTopBar();
  }
  panel = mountAuthoringPanel(S, { ...actions, beginEdit, endEdit });
  (S as DraftHistoryHost).draftHistory = {
    canUndo: () => writable() && editDepth === 0 && draftHistory.canUndo(),
    canRedo: () => writable() && editDepth === 0 && draftHistory.canRedo(),
    undo: undoDraft,
    redo: redoDraft,
    isActive: () => editDepth > 0 || draftHistory.isActive(),
  };
  return {
    actions, key, poseAction,
    transform(mode: "rotate" | "translate", space: "local" | "world") { S.stage?.setAuthorTransform?.(mode, space); panel?.sync(); },
    getDraftPoseState: draft.getDraftPoseState,
    getLockedKeyframesSummary() {
      ensureLocks();
      return locks?.list().filter(key => key.locked).map(key => ({ key_id: key.id, at_s: key.atS })) ?? [];
    },
    get selected_bone() { return S.stage?.getSelectedAuthorBone?.() ?? null; },
    get selected_prop() {
      const doc = document();
      if (!doc) return null;
      const frames = readKeyframes(doc);
      const exact = frames.find(frame => frame.atS === at())?.steps.find(step => step[0] === "prop");
      const keyFrame = frames.find(frame => frame.atS === selectedKey()?.atS)?.steps.find(step => step[0] === "prop");
      return (exact?.[1] ?? keyFrame?.[1]) as string | undefined ?? null;
    },
    get selected_key_id() { return selectedKey()?.id ?? null; },
    get selected_cue() { return activeCue && activeCueStep >= 0 ? { ...activeCue, stepIndex: activeCueStep } : null; },
    getPreviewAsset(current: StudioItem) { return current === item() ? previewAsset : undefined; },
    getDocument: document,
    sync() {
      ensureLocks();
      const scope = scopeIdentity(), time = at();
      draft.selection(S.state.packInfo?.id ?? "", item()?.key ?? "");
      draft.time(time, S.state.playing);
      if (draftHistoryScope !== "" && (scope !== draftHistoryScope || S.state.playing || (draftHistoryAtS !== null && time !== draftHistoryAtS))) {
        clearDraftHistory();
        activeCue = null;
        activeCueStep = -1;
        pendingCueRebind = false;
      }
      S.stage?.setAuthorBoneEditable?.(writable());
      panel?.sync();
    },
    clear(reason: string) {
      draft.discard(reason); clearDraftHistory();
      activeCue = null; activeCueStep = -1; pendingCueRebind = false; panel?.sync();
    },
    external(key: string) {
      if (key !== item()?.key) return;
      draft.discard("external");
      clearDraftHistory();
      activeCue = null; activeCueStep = -1; pendingCueRebind = false;
      ensureLocks(false);
      if (item()?.clip) { locks?.sync(item()!.clip!); lastSyncedClip = item()!.clip ?? undefined; }
      if (item()?.clip && locks?.detectDrift(item()!.clip!).length) panel?.notice(studioText(AUTHORING_TEXT.lock_drift), restoreLocks);
    },
    guard(next: ClipV2Document) {
      ensureLocks(); if (item()?.clip) locks?.guard(item()!.clip!, next);
    },
    beginEdit,
    endEdit,
    number(chip: NumericLiteral, value: number) {
      const base = document(); if (!base) return;
      let patched: ClipV2Document;
      try {
        patched = patchNumericLiteral(base, chip.path, value);
      } catch (error) {
        notify(error);
        (S as DraftHistoryHost).renderInspector?.();
        return;
      }
      const step = patched.steps[chip.stepIndex];
      if (!step) return;
      if (step[0] === "at" || chip.path.at(-1) === "dur") {
        if (!mutate(() => patched)) (S as DraftHistoryHost).renderInspector?.();
        return;
      }
      const slot: GizmoSlot = chip.path.includes("pole") ? "pole" : "target";
      const id = cueIdentityOf(base, chip.stepIndex, slot);
      try {
        if (!edit(validateClipV2(JSON.stringify(patched), patched.key).document)) {
          (S as DraftHistoryHost).renderInspector?.();
          return;
        }
        const afterDoc = document() ?? patched;
        if (id) {
          activeCue = id;
          activeCueStep = rebindCueStep(afterDoc, id, chip.stepIndex);
        }
      } catch (error) {
        notify(error);
        (S as DraftHistoryHost).renderInspector?.();
      }
    },
    previewCueDocument(next: ClipV2Document, step: number) {
      const edited = next.steps[step];
      if (!edited) return;
      const time = at();
      const rawId = cueIdentityOf(next, step, "target");
      const inspCue = readInspectorCue(next);
      const slot: GizmoSlot = inspCue && rawId && inspCue.id.opcode === rawId.opcode && inspCue.id.target === rawId.target
        ? inspCue.id.slot
        : activeCue && rawId && activeCue.opcode === rawId.opcode && activeCue.target === rawId.target
          ? activeCue.slot
          : "target";
      const id = rawId ? { ...rawId, slot } : null;
      const finalizeRebind = (cueId: CueIdentity | null, rebound: number, orig: number) => {
        if (cueId) { activeCue = { ...cueId }; activeCueStep = rebound; }
        const afterDoc = document();
        if (afterDoc && rebound >= 0) syncStageCueGizmo(afterDoc, rebound, slot);
        if (cueId && rebound >= 0 && rebound !== orig) {
          if (editing) pendingCueRebind = true;
          else {
            options.rebindCue?.(rebound, cueId.slot);
            (S as DraftHistoryHost).renderInspector?.();
          }
        }
      };
      if (stepAtS(next, step) !== time) {
        if (!cue(edited)) return;
        const afterDoc = document();
        const targetId = id ? { ...id, atS: time } : null;
        const rebound = afterDoc && targetId ? rebindCueStep(afterDoc, targetId) : -1;
        finalizeRebind(targetId, rebound, step);
        return;
      }
      const op = String(edited[0]);
      let targetDoc = next;
      const drop = new Set<number>();
      if (!["at", "mark", "bone", "pose"].includes(op)) {
        const ch = stepChannel(edited);
        let curAt = 0;
        for (let i = 0; i < next.steps.length; i++) {
          const entry = next.steps[i]!;
          if (entry[0] === "at" && typeof entry[1] === "number") { curAt = entry[1]; continue; }
          if (curAt === time && !["mark", "bone", "pose"].includes(String(entry[0])) && stepChannel(entry) === ch && i !== step) {
            drop.add(i);
          }
        }
        if (drop.size > 0) targetDoc = { ...next, steps: next.steps.filter((_, i) => !drop.has(i)) };
      }
      let dropBefore = 0;
      for (const idx of drop) if (idx < step) dropBefore++;
      try {
        const validated = validateClipV2(JSON.stringify(targetDoc), targetDoc.key).document;
        if (!edit(validated)) return;
        const afterDoc = document() ?? validated;
        const rebound = id ? rebindCueStep(afterDoc, id, step - dropBefore) : step - dropBefore;
        finalizeRebind(id, rebound, step);
      } catch (error) {
        notify(error);
      }
    },
    boneDrag(on: boolean) {
      if (on) draggingBone = !!S.stage?.getSelectedAuthorBone?.();
      else draggingBone = false;
      return draggingBone;
    },
    boneMove() {
      if (!draggingBone) return false;
      const change = S.stage?.getAuthorBoneEdit?.();
      if (!change) return false;
      const base = document(); if (!base) return false;
      const cues: unknown[][] = [["bone", change.bone, ...change.rotation, { dur: 0 }]];
      if (change.position) cues.push(["hips", change.position, { dur: 0 }]);
      edit(writeCues(base, cues)); panel?.sync(); return true;
    },
    undoDraft, redoDraft,
    canUndoDraft: () => writable() && editDepth === 0 && draftHistory.canUndo(),
    canRedoDraft: () => writable() && editDepth === 0 && draftHistory.canRedo(),
    getDraftHistoryState: draftHistory.getDebugState,
    retime, syncPanel: () => panel?.sync(),
  };
}
