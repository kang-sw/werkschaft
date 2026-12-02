export interface StudioTweak {
  readonly path: string;
  readonly before: number;
  readonly after: number;
  readonly at: string;
}
export interface StudioContextInput {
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
export interface StudioContextPayload {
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
  if (input.previewAck) payload.preview_ack = bounded(input.previewAck, 64);
  return payload;
}

export function serializeStudioContext(input: StudioContextInput): string {
  return bounded(JSON.stringify(createStudioContext(input)), 32 << 10);
}
