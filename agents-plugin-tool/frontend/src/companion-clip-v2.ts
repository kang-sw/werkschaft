export { compileClosure } from "./lib/companion-clip-v2/compile.ts";
export { loadClipClosure } from "./lib/companion-clip-v2/closure.ts";
export { createMixer } from "./lib/companion-clip-v2/mixer.ts";
export { createPlayback } from "./lib/companion-clip-v2/playback.ts";
export { createPlayer } from "./lib/companion-clip-v2/player.ts";
export { createLayeredClipMixer } from "./lib/companion-clip-v2/layered-mixer.ts";
export type {
  LayeredClipMixer, LayeredFrameHooks, LayeredMixerLayerState, LayeredMixerOptions, LayeredMixerState, ProgramResolver,
} from "./lib/companion-clip-v2/layered-mixer.ts";
export { DIRECTED_OVERLAY_ID, adaptLegacyBeat, beatToMixerState, createLegacyAdapter, liveBeatActionKey } from "./lib/companion-state-machine/legacy-adapter.ts";
export type { LegacyBeat, LegacyBeatOptions, LegacyClipResolution, LegacyClipResolver } from "./lib/companion-state-machine/legacy-adapter.ts";
export { validateClipV2 } from "./lib/companion-clip-v2/validate.ts";
export { eulerXYZ, toVrm0 } from "./lib/companion-clip-v2/math.ts";
export { createPoseOwnership } from "./lib/companion-pose-ownership.ts";
