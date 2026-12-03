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
  CLASSIC_EVENT_MAP, createClassicTranslator, isUrgentClassicKind, PASSTHROUGH_KINDS, URGENT_CLASSIC_KINDS,
  urgentClassicKinds,
} from "./classic-map.ts";
export type { ClassicCounterSource, ClassicCounters, ClassicInput, ClassicMapping, ClassicTranslator } from "./classic-map.ts";
export { BEAT_FIELDS, createBuiltinEngine, mergeScenarioTable, scenarioSteps } from "./builtin.ts";
export { scriptCatalog } from "./catalog.ts";
export type { ScriptCatalog, ScriptCatalogSources } from "./catalog.ts";
export type { BuiltinEngine } from "./builtin.ts";
