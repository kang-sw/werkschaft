import { groupTimeline, selectTimelineGroup } from "./timeline.ts";
import type { PoseDraftState } from "./pose-draft.ts";
import type { CameraState } from "./camera-presets.ts";

export interface StudioLockedKey { key_id: string; at_s?: number; t_s?: number; bones?: readonly string[]; label?: string }
export interface StudioAwarenessInput {
  selectedBone?: string | null; selectedProp?: string | null; selectedKeyId?: string | null;
  camera?: CameraState; lockedKeyframes?: readonly StudioLockedKey[]; draftPose?: PoseDraftState;
}
export interface StudioAwarenessPayload {
  selected_bone?: string; selected_prop?: string; selected_key_id?: string;
  camera?: CameraState; locked_keyframes?: StudioLockedKey[]; draft_pose?: PoseDraftState;
}

export interface StudioTweak {
  readonly path: string;
  readonly before: number;
  readonly after: number;
  readonly at: string;
}
export interface StudioContextInput extends StudioAwarenessInput {
  readonly packId: string;
  readonly clipKey: string;
  /** Required std: reference for std clips; pack paths are derived from the key. */
  readonly clipPath?: string;
  readonly sourceKind: "pack" | "std";
  readonly playheadS: number;
  readonly selectedAtS: number;
  readonly selectedCueIndex: number;
  readonly selectedTarget: string;
  readonly recentUserTweaks?: readonly StudioTweak[];
  /** "none" reports an explicit deselection; omitted derives from the clip fields. */
  readonly selectionState?: StudioSelectionState;
  readonly playing?: boolean;
  readonly durationS?: number;
  readonly validationErrors?: readonly string[];
  readonly vrm?: StudioVRMInput | null;
  /** Echoes a studio-preview command id once it has been applied. */
  readonly previewAck?: string;
}
export type StudioSelectionState = "none" | "pack" | "std";
export interface StudioVRMInput {
  readonly name?: string;
  readonly specVersion?: string;
  readonly bones?: readonly string[];
  readonly expressions?: readonly string[];
}
export interface StudioVRMPayload { name: string; spec_version: string; bones: string[]; expressions: string[] }
export interface StudioContextPayload extends StudioAwarenessPayload {
  pack_id: string;
  selection_state: StudioSelectionState;
  clip_key: string;
  clip_path: string;
  source_kind: "pack" | "std";
  playhead_s: number;
  playing: boolean;
  duration_s: number;
  selected_at_s: number;
  selected_cue_index: number;
  selected_target: string;
  recent_user_tweaks: StudioTweak[];
  validation_errors: string[];
  vrm?: StudioVRMPayload;
  preview_ack?: string;
}

/** Caps mirror the daemon's: it refuses a report past any of them. */
const BONES_MAX = 96, EXPRESSIONS_MAX = 128, ERRORS_MAX = 8;
function cut(value: string, bytes: number): string {
  const encoded = new TextEncoder().encode(value);
  if (encoded.length <= bytes) return value;
  return new TextDecoder().decode(encoded.slice(0, bytes)).replace(/�+$/, "");
}
function names(values: readonly string[] | undefined, max: number): string[] {
  return (values ?? []).filter(value => typeof value === "string" && value).slice(0, max).map(value => cut(value, 64));
}

function time(value: number): number {
  if (!Number.isFinite(value) || value < 0 || value > 600) throw new Error("Studio time must be between 0 and 600");
  return value;
}
function bounded(value: string, bytes: number): string {
  if (new TextEncoder().encode(value).length > bytes) throw new Error("Studio text exceeds its byte limit");
  return value;
}

/** Root and validation error belong to the server and never enter this payload. */
export function createStudioContext(input: StudioContextInput): StudioContextPayload {
  if (!/^[a-z0-9][a-z0-9_-]{0,63}(?![\s\S])/.test(input.packId)) throw new Error("Invalid pack ID");
  if (input.clipKey && (!/^[a-z][a-z0-9_]{0,31}(?![\s\S])/.test(input.clipKey) || /^(con|prn|aux|nul|(?:com|lpt)[1-9])$/.test(input.clipKey))) {
    throw new Error("Invalid clip key");
  }
  if (input.sourceKind !== "pack" && input.sourceKind !== "std") throw new Error("Invalid source kind");
  if (!Number.isInteger(input.selectedCueIndex) || input.selectedCueIndex < -1 || input.selectedCueIndex > (256 << 10)) {
    throw new Error("Invalid selected cue index");
  }
  if (input.selectionState !== undefined && !["none", "pack", "std"].includes(input.selectionState)) throw new Error("Invalid selection state");
  const none = input.selectionState === "none" || (input.sourceKind === "pack" && !input.clipKey);
  const clipPath = none ? "" : input.sourceKind === "pack" ? "clips-v2/" + input.clipKey + ".clip2.json" : input.clipPath ?? "";
  if (!none && input.sourceKind === "std" && !/^std:[a-z][a-z0-9_-]*\/[a-z][a-z0-9_-]*(?![\s\S])/.test(clipPath)) throw new Error("Invalid std reference");
  const tweaks = (input.recentUserTweaks ?? []).slice(-16).map(tweak => {
    if (!Number.isFinite(tweak.before) || !Number.isFinite(tweak.after)) throw new Error("Tweak values must be finite");
    return { path: bounded(tweak.path, 256), before: tweak.before, after: tweak.after, at: bounded(tweak.at, 64) };
  });
  const payload: StudioContextPayload = {
    pack_id: input.packId, selection_state: none ? "none" : input.sourceKind,
    clip_key: none ? "" : input.clipKey, clip_path: bounded(clipPath, 256), source_kind: none ? "pack" : input.sourceKind,
    playhead_s: time(input.playheadS), playing: !none && !!input.playing, duration_s: none ? 0 : time(Math.min(600, input.durationS ?? 0)),
    selected_at_s: time(input.selectedAtS), selected_cue_index: none ? -1 : input.selectedCueIndex,
    selected_target: none ? "" : bounded(input.selectedTarget, 128), recent_user_tweaks: tweaks,
    validation_errors: (input.validationErrors ?? []).slice(-ERRORS_MAX).map(error => cut(String(error), 500)),
  };
  if (input.vrm) {
    payload.vrm = { name: cut(input.vrm.name ?? "", 128), spec_version: cut(input.vrm.specVersion ?? "", 16),
      bones: names(input.vrm.bones, BONES_MAX), expressions: names(input.vrm.expressions, EXPRESSIONS_MAX) };
  }
  if (input.selectedBone !== undefined) payload.selected_bone = cut(input.selectedBone ?? "", 64);
  if (input.selectedProp !== undefined) payload.selected_prop = cut(input.selectedProp ?? "", 64);
  if (input.selectedKeyId !== undefined) payload.selected_key_id = cut(input.selectedKeyId ?? "", 128);
  if (input.camera) {
    const vector = (value: readonly number[]) => {
      if (value.length !== 3 || value.some(n => !Number.isFinite(n) || Math.abs(n) > 1e6)) throw new Error("Invalid Studio camera");
      return [...value] as [number, number, number];
    };
    payload.camera = { preset: cut(input.camera.preset, 64), position: vector(input.camera.position), target: vector(input.camera.target) };
  }
  if (input.lockedKeyframes) payload.locked_keyframes = input.lockedKeyframes.slice(0, 32).map(key => ({
    key_id: bounded(key.key_id, 128), ...(key.at_s !== undefined ? { at_s: time(key.at_s) } : {}),
    ...(key.t_s !== undefined ? { t_s: time(key.t_s) } : {}),
    ...(key.bones ? { bones: names(key.bones, 16) } : {}), ...(key.label ? { label: cut(key.label, 128) } : {}),
  }));
  if (input.draftPose) {
    const draft = input.draftPose;
    const scalar = (value: unknown) => {
      if (typeof value === "string") return cut(value, 128);
      if (value === null || typeof value === "boolean" || (typeof value === "number" && Number.isFinite(value))) return value;
      return undefined;
    };
    payload.draft_pose = { dirty: !!draft.dirty, auto_key: !!draft.auto_key,
      draft_at_s: draft.draft_at_s === null ? null : time(draft.draft_at_s),
      deltas: draft.deltas.slice(0, 64).map(delta => ({ path: cut(delta.path, 256), before: scalar(delta.before), after: scalar(delta.after) })) };
  }
  if (input.previewAck) payload.preview_ack = bounded(input.previewAck, 64);
  return payload;
}

export function serializeStudioContext(input: StudioContextInput): string {
  return bounded(JSON.stringify(createStudioContext(input)), 32 << 10);
}

/** Workspace adaptation stays here so transport and awareness remain outside editor wiring. */
export function createWorkspaceContext(S: import("./bridge.ts").StudioBridge, authoring: import("./bridge.ts").StudioWorkspace | {
  getDraftPoseState(): PoseDraftState;
  getLockedKeyframesSummary(): readonly StudioLockedKey[];
  readonly selected_bone: string | null;
  readonly selected_prop: string | null;
  readonly selected_key_id: string | null;
}, options: {
  selectedStep(): number;
  tweaks: readonly StudioTweak[];
  errors: ReadonlyMap<string, string>;
  bound(): boolean;
}) {
  let work: Promise<void> = Promise.resolve();
  function snapshot(none = false): StudioContextPayload | undefined {
    const { state } = S;
    if (!state.packInfo) return;
    const item = none ? undefined : S.getSelectedItem();
    const clip = item?.kind === "clip-v2" ? item.clip : undefined;
    const group = clip ? selectTimelineGroup(groupTimeline(clip), state.playTime) : undefined;
    const cue = group?.cues.find(cue => cue.stepIndex === options.selectedStep()) ?? group?.cues[0];
    const meta = state.vrmMeta;
    return createStudioContext({
      packId: state.packInfo.id, clipKey: clip?.key ?? "", selectionState: clip ? item!.stdRef ? "std" : "pack" : "none",
      sourceKind: item?.stdRef && clip ? "std" : "pack", ...(item?.stdRef && clip ? { clipPath: item.stdRef } : {}),
      playheadS: Math.max(0, Math.min(600, state.playTime || 0)), playing: !!state.playing, durationS: item?.v2Asset?.duration ?? 0,
      selectedAtS: group?.atS ?? 0, selectedCueIndex: cue?.cueIndex ?? -1,
      selectedTarget: clip && cue ? cue.opcode + (typeof clip.steps[cue.stepIndex]?.[1] === "string" ? ":" + clip.steps[cue.stepIndex]![1] : "") : "",
      selectedBone: none ? null : authoring.selected_bone, selectedProp: none ? null : authoring.selected_prop,
      selectedKeyId: none ? null : authoring.selected_key_id, camera: S.stage?.getCameraState?.(),
      lockedKeyframes: none ? [] : authoring.getLockedKeyframesSummary?.() ?? [],
      draftPose: none ? { dirty: false, auto_key: false, draft_at_s: null, deltas: [] } : authoring.getDraftPoseState?.(),
      recentUserTweaks: options.tweaks, validationErrors: [...options.errors].map(([key, error]) => key + ": " + error),
      vrm: meta ? { name: meta.name ?? "", specVersion: meta.metaVersion ?? "", bones: meta.bones ?? [], expressions: meta.expressions ?? [] } : null,
    });
  }
  function body(packId: string, none: boolean, previewAck?: string) {
    const payload = snapshot(none);
    if (!payload) return "";
    return bounded(JSON.stringify({ ...payload, pack_id: packId, ...(previewAck ? { preview_ack: bounded(previewAck, 64) } : {}) }), 32 << 10);
  }
  return {
    snapshot,
    post(previewAck?: string): Promise<void> {
      work = work.catch(() => {}).then(async () => {
        if (!S.state.packInfo || !options.bound()) return;
        const response = await fetch("/api/companion/studio/context", { method: "POST", credentials: "same-origin",
          headers: { "Content-Type": "application/json" }, body: body(S.state.packInfo.id, false, previewAck) });
        if (!response.ok) throw new Error("Studio context failed (" + response.status + ")");
      });
      return work;
    },
    clear(packId: string) {
      try {
        void fetch("/api/companion/studio/context", { method: "POST", credentials: "same-origin", keepalive: true,
          headers: { "Content-Type": "application/json" }, body: body(packId, true) }).catch(() => {});
      } catch { /* best effort */ }
    },
  };
}
