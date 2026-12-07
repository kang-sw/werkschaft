// Public surface of the pure companion state-machine core: contract types,
// the DTO builders, intent validation, the classic-kind translator and the
// built-in engine. Host code (iframe bridge, Worker) imports from here.

export * from "./types.ts";
export {
  buildContext, CATALOG_MAX, count, COUNT_MAX, DEFAULT_WINDOW_MODE, gazeId, isEventKind, localHour, MS_MAX,
  normalizeRelayTokens, sanitizeEvent, SCROLL_VELOCITY_MAX, timeOfDay, timingId,
} from "./dto.ts";
export {
  clampScriptPriority, INTENT_MS_MAX, INTENT_STEPS_MAX, sanitizeQuip, SCRIPT_PRIORITY_DEFAULT,
  shouldDropScriptIntent, validateIntent, WARNINGS_MAX,
} from "./intent.ts";
export type { IntentCatalog, IntentValidation } from "./intent.ts";
export {
  MIXER_FADE_MS_MAX, MIXER_NEXT_TICK_MAX_MS, MIXER_NEXT_TICK_MIN_MS, MIXER_OVERLAYS_MAX, MIXER_SPAWNS_MAX,
  MIXER_SPEED_MAX, resolveMixerClip, STD_MOTION_KEYS, validateMixerState,
} from "./mixer-state.ts";
export type { MixerCatalog, MixerStateValidation } from "./mixer-state.ts";
export * from "./live-signals.ts";
export {
  CLASSIC_EVENT_MAP, createClassicTranslator, isUrgentClassicKind, PASSTHROUGH_KINDS, URGENT_CLASSIC_KINDS,
  urgentClassicKinds,
} from "./classic-map.ts";
export type { ClassicCounterSource, ClassicCounters, ClassicInput, ClassicMapping, ClassicTranslator } from "./classic-map.ts";
export { BEAT_FIELDS, createBuiltinEngine, mergeScenarioTable, scenarioSteps } from "./builtin.ts";
export { scriptCatalog } from "./catalog.ts";
export type { ScriptCatalog, ScriptCatalogSources } from "./catalog.ts";
export type { BuiltinEngine } from "./builtin.ts";

export { SPAWN_PRESET_IDS, SPAWN_DEFAULT_ANCHORS, SPAWN_ENTRIES_MAX, validateSpawn, validateSpawns } from "./spawn.ts";
