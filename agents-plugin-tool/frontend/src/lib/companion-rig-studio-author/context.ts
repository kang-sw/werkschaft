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
}
export interface StudioContextPayload {
  pack_id: string;
  clip_key: string;
  clip_path: string;
  source_kind: "pack" | "std";
  playhead_s: number;
  selected_at_s: number;
  selected_cue_index: number;
  selected_target: string;
  recent_user_tweaks: StudioTweak[];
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
  const clipPath = input.sourceKind === "pack" ? (input.clipKey ? "clips-v2/" + input.clipKey + ".clip2.json" : "") : input.clipPath ?? "";
  if (input.sourceKind === "std" && !/^std:[a-z][a-z0-9_-]*\/[a-z][a-z0-9_-]*(?![\s\S])/.test(clipPath)) throw new Error("Invalid std reference");
  const tweaks = (input.recentUserTweaks ?? []).slice(-16).map(tweak => {
    if (!Number.isFinite(tweak.before) || !Number.isFinite(tweak.after)) throw new Error("Tweak values must be finite");
    return { path: bounded(tweak.path, 256), before: tweak.before, after: tweak.after, at: bounded(tweak.at, 64) };
  });
  return {
    pack_id: input.packId, clip_key: input.clipKey, clip_path: bounded(clipPath, 256), source_kind: input.sourceKind,
    playhead_s: time(input.playheadS), selected_at_s: time(input.selectedAtS), selected_cue_index: input.selectedCueIndex,
    selected_target: bounded(input.selectedTarget, 128), recent_user_tweaks: tweaks,
  };
}

export function serializeStudioContext(input: StudioContextInput): string {
  return bounded(JSON.stringify(createStudioContext(input)), 32 << 10);
}
