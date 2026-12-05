import type { StudioBridge, StudioItem } from "./bridge.ts";
import type { StudioAsset } from "./asset.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { NumericLiteral } from "./numbers.ts";
import { patchNumericLiteral } from "./numbers.ts";
import { recompileStudioAsset } from "./asset.ts";
import { createPoseDraft } from "./pose-draft.ts";
import { createKeyframeLocks, LockedKeyframeError } from "./locks.ts";
import type { KeyframeLocks, KeyframeRetime } from "./locks.ts";
import { insertKeyframe, readKeyframes, duplicateKeyframe, deleteKeyframe, retimeKeyframe,
  previousKeyframe, nextKeyframe, setKeyframeEasing, matchSeam } from "./timeline-ops.ts";
import type { V2Easing } from "./timeline-ops.ts";
import { mirrorPose, resetPose, copyPose, pastePose } from "./bone-gizmo.ts";
import type { HumanoidPose } from "./bone-gizmo.ts";
import { mountAuthoringPanel, AUTHORING_TEXT } from "./authoring-panel.ts";
import type { PoseAction } from "./toolbar.ts";
import { studioText } from "./inspector.ts";

interface AuthoringOptions {
  install(item: StudioItem, document: ClipV2Document): void;
  refresh(): void;
  release(): void;
  seek(atS: number): void;
  changed?(): void;
}
/** Owns only authoring state. Persisted mutations all use the classic history manager. */
export function createStudioAuthoringController(S: StudioBridge, options: AuthoringOptions) {
  let previewAsset: StudioAsset | undefined;
  let clipboard: HumanoidPose | undefined, clipboardHips: [number, number, number] | undefined;
  let locks: KeyframeLocks | undefined, identity = "";
  let lastSyncedClip: ClipV2Document | undefined;
  const retimeEdges: KeyframeRetime[] = [];
  let editing = false, autoAfterEdit = false;
  let draggingBone = false;
  let panel: ReturnType<typeof mountAuthoringPanel> | undefined;
  const item = () => S.getSelectedItem();
  const at = () => Math.max(0, Math.min(600, Math.round(S.state.playTime * 1000) / 1000));
  const document = () => item()?.kind === "clip-v2" ? draft.getOverlayDocument() ?? item()?.clip ?? null : null;
  const writable = () => item()?.kind === "clip-v2" && !!item()?.v2Asset && !item()?.readOnly && S.isPackAuthorable(S.state.packInfo).ok && S.state.drawerMode !== "calibration" && S.state.drawerMode !== "sm";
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
      locks.sync(current.clip, inferRestoreRetimes(current.clip));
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
    try {
      if (item()?.clip) locks?.guard(item()!.clip!, next);
      return draft.edit(next, at());
    } catch (error) { notify(error); return false; }
  }
  function writeCues(base: ClipV2Document, cues: readonly (readonly unknown[])[]) {
    // Preserve expressions for untouched channels and replace spatial writes at this time.
    const channel = (s: readonly unknown[]) => String(s[0]) + ":" + (["ik", "ik_off", "prop", "expr"].includes(String(s[0])) ? String(s[1]) : "");
    const channels = new Set(cues.filter(step => !["bone", "pose"].includes(String(step[0]))).map(channel));
    const frames = readKeyframes(base).map(frame => ({ ...frame, steps: frame.atS === at()
      ? frame.steps.filter(step => !channels.has(channel(step))) : frame.steps }));
    const cleaned = { ...base, steps: frames.flatMap(frame => [["at", frame.atS], ...frame.steps.map(step => [...step])]) };
    return insertKeyframe(cleaned, at(), cues);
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
    const cues: unknown[][] = [action === "reset" && selected
      ? ["bone", selected, ...next[selected]!, { dur: 0 }] : ["pose", next, { dur: 0 }]];
    const nextHips = action === "reset" && (!selected || selected === "hips") ? [0, 0, 0]
      : action === "mirror" && hips ? [-hips[0], hips[1], hips[2]] : action === "paste" ? clipboardHips : undefined;
    if (nextHips) cues.push(["hips", nextHips, { dur: 0 }]);
    edit(writeCues(base, cues)); panel?.sync();
  }

  function key() {
    if (!writable()) return;
    if (!draft.commit()) {
      if (draft.getDraftPoseState().dirty) return;
      const base = document();
      if (base && install(insertKeyframe(base, at(), [["pose", S.stage?.getHumanoidPose?.() ?? {}, { dur: 0 }]]))) options.refresh();
    }
    panel?.sync();
  }
  function mutate(fn: (clip: ClipV2Document, time: number) => ClipV2Document, retimes?: readonly KeyframeRetime[]) {
    const current = item(), keyframe = selectedKey();
    if (!current?.clip || !writable()) return false;
    try {
      const next = fn(current.clip, keyframe?.atS ?? at());
      if (!install(next, retimes)) return false;
      draft.discard("timeline"); options.refresh(); panel?.sync();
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
  panel = mountAuthoringPanel(S, actions);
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
      const frame = item()?.kind === "clip-v2" && item()?.clip ? readKeyframes(item()!.clip!).find(frame => frame.atS === selectedKey()?.atS) : undefined;
      return frame?.steps.find(step => step[0] === "prop")?.[1] as string | undefined ?? null;
    },
    get selected_key_id() { return selectedKey()?.id ?? null; },
    getPreviewAsset(current: StudioItem) { return current === item() ? previewAsset : undefined; },
    getDocument: document,
    sync() {
      ensureLocks();
      draft.selection(S.state.packInfo?.id ?? "", item()?.key ?? "");
      draft.time(at(), S.state.playing);
      S.stage?.setAuthorBoneEditable?.(writable());
      panel?.sync();
    },
    clear(reason: string) { draft.discard(reason); },
    external(key: string) {
      if (key !== item()?.key) return;
      draft.discard("external");
      ensureLocks(false);
      if (item()?.clip) { locks?.sync(item()!.clip!); lastSyncedClip = item()!.clip ?? undefined; }
      if (item()?.clip && locks?.detectDrift(item()!.clip!).length) panel?.notice(studioText(AUTHORING_TEXT.lock_drift), restoreLocks);
    },
    guard(next: ClipV2Document) {
      ensureLocks(); if (item()?.clip) locks?.guard(item()!.clip!, next);
    },
    beginEdit() {
      editing = true; autoAfterEdit = draft.getDraftPoseState().auto_key; draft.setAutoKey(false);
    },
    endEdit() {
      if (autoAfterEdit) draft.commit();
      draft.setAutoKey(autoAfterEdit); editing = false; panel?.sync();
    },
    number(chip: NumericLiteral, value: number) {
      const base = document(); if (!base) return;
      const patched = patchNumericLiteral(base, chip.path, value);
      const step = patched.steps[chip.stepIndex];
      if (!step) return;
      if (step[0] === "at" || chip.path.at(-1) === "dur") { mutate(() => patched); return; }
      cue(step, base);
    },
    previewCueDocument(next: ClipV2Document, step: number) {
      const edited = next.steps[step]; if (edited) cue(edited);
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
    retime, syncPanel: () => panel?.sync(),
  };
}
