// The intent catalog a state-machine script sees as ctx.catalog. The docked
// stage and Rig Studio's Event Simulator both build it here, so a script
// smoke-tested in Studio is validated against the same names it gets on the
// stage.

import { SPAWN_PRESET_IDS } from "./spawn.ts";
import type { BuiltinScenarioTable, StateMachineContext } from "./types.ts";

export type ScriptCatalog = StateMachineContext["catalog"];

/** Name sources beside the scenario table; each is optional. */
export type ScriptCatalogSources = {
  /** The pack's clip-v2 catalog (WsCompanion.clipV2.catalog): its action and sentinel keys. */
  clipCatalog?: unknown;
  stickers?: unknown;
  /** Expression names the renderer offers (VRM vocabulary, the manifest's expressionMap). */
  expressions?: Iterable<string>;
  /** Gesture names the renderer offers. */
  gestures?: Iterable<string>;
};

const keysOf = (value: unknown): string[] => value !== null && typeof value === "object" ? Object.keys(value) : [];

/**
 * The clip-v2 keys (actions and sentinels), the offered expressions and
 * gestures, united with every expression and gesture the merged scenario
 * table uses, so the reference port can return each built-in beat unchanged.
 */
export function scriptCatalog(sources: ScriptCatalogSources, table: BuiltinScenarioTable): ScriptCatalog {
  const clip = sources.clipCatalog as { [key: string]: unknown } | null | undefined;
  const clips = new Set([...keysOf(clip?.["actions"]), ...keysOf(clip?.["sentinels"])]);
  const expressions = new Set(sources.expressions ?? []);
  const gestures = new Set(sources.gestures ?? []);
  for (const data of Object.values(table || {})) {
    for (const beat of [data, ...(Array.isArray(data?.steps) ? data.steps : [])]) {
      if (typeof beat?.expression === "string") expressions.add(beat.expression);
      if (typeof beat?.gesture === "string") gestures.add(beat.gesture);
    }
  }
  return { clips: [...clips], expressions: [...expressions], gestures: [...gestures], stickers: sources.stickers !== null && typeof sources.stickers === "object" && !Array.isArray(sources.stickers) ? Object.keys(sources.stickers) : [], particles: [...SPAWN_PRESET_IDS] };
}
