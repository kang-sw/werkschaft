// Shared transient spawn contract. Unknown fields remain forward-tolerant.
import { isRecord, timingId } from "./dto.ts";
import type { CompanionSpawn, SpawnAnchor } from "./types.ts";

export class Violation extends Error {}
export const SPAWN_ENTRIES_MAX = 4;
export const SPAWN_PRESET_IDS = [
  "mail_sent", "mail_new", "agent_spawn", "agent_done", "sparkle", "hearts", "sweat",
  "zzz", "steam", "confetti", "exclaim", "question", "music_notes", "anger_vein",
] as const;
export const SPAWN_DEFAULT_ANCHORS: Readonly<Record<string, string>> = Object.freeze(Object.fromEntries(
  SPAWN_PRESET_IDS.map((id, index) => [id, index < 4 ? "laptop#top" : "head#side"]),
));
const KEYS = new Set(["id", "action", "kind", "assetId", "anchor", "offset", "scale", "ttlMs"]);
// Group 1 notification-cue presets (mirrors GROUP1 in dashboard-companion-vrm-spawn-atlas.js);
// omitted particle scale defaults to 0.75 for these only, matching CUE_SCALE in the renderer.
const GROUP1_PRESET_IDS: ReadonlySet<string> = new Set(["mail_sent", "mail_new", "agent_spawn", "agent_done"]);
const ANCHOR = /^[A-Za-z][A-Za-z0-9_]{0,47}(#[a-z][a-z0-9_]{0,31})?$/;
type Catalog = { stickers?: readonly string[] };
type Warn = (message: string) => void;
function anchorName(value: unknown): value is string {
  return typeof value === "string" && ANCHOR.test(value) && value.split("#")[0] !== "camera";
}
function number(value: unknown, where: string, lo: number, hi: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) throw new Violation(where + " must be a finite number");
  return Math.min(hi, Math.max(lo, value));
}

/** Returns a fresh entry; omitted scale defaults to 0.75 for Group 1 particle presets and 1 otherwise; offset stays omitted unless authored. */
export function validateSpawn(raw: unknown, catalog: Catalog, warn: Warn, where = "spawn", mixer = false): CompanionSpawn | null {
  if (!isRecord(raw)) throw new Violation(where + " must be an object");
  const drop = (reason: string): null => { warn(where + ": " + reason + "; dropped"); return null; };
  for (const key of Object.keys(raw)) if (!KEYS.has(key) && !(mixer && key === "seq")) warn(where + "." + key + " is unknown; dropped");
  const id = raw["id"], action = raw["action"] === undefined ? "spawn" : raw["action"];
  if (typeof id !== "string") throw new Violation(where + ".id must be a string");
  if (typeof action !== "string") throw new Violation(where + ".action must be a string");
  if (!timingId(id)) return drop("invalid id");
  if (action === "despawn") return { id, action };
  if (action !== "spawn") return drop("unknown action");
  const assetId = raw["assetId"];
  if (assetId !== undefined && typeof assetId !== "string") throw new Violation(where + ".assetId must be a string");
  const preset = typeof assetId === "string" && Object.hasOwn(SPAWN_DEFAULT_ANCHORS, assetId);
  const kind = raw["kind"] === undefined && preset ? "particle" : raw["kind"];
  if (kind !== undefined && typeof kind !== "string") throw new Violation(where + ".kind must be a string");
  const scale = raw["scale"] === undefined ? (kind === "particle" && typeof assetId === "string" && GROUP1_PRESET_IDS.has(assetId) ? 0.75 : 1) : number(raw["scale"], where + ".scale", .25, 4);
  const ttlMs = raw["ttlMs"] === undefined ? undefined : number(raw["ttlMs"], where + ".ttlMs", 100, 10000);
  let offset: [number, number, number] | undefined;
  if (raw["offset"] !== undefined) {
    const v = raw["offset"];
    if (!Array.isArray(v) || v.length !== 3) throw new Violation(where + ".offset must have three numbers");
    offset = [number(v[0], where + ".offset", -.5, .5), number(v[1], where + ".offset", -.5, .5), number(v[2], where + ".offset", -.5, .5)];
  }
  const a = raw["anchor"];
  if (a !== undefined && typeof a !== "string" && !Array.isArray(a)) throw new Violation(where + ".anchor must be a string or midpoint tuple");
  let anchor: SpawnAnchor | undefined;
  if (a === undefined) anchor = preset ? SPAWN_DEFAULT_ANCHORS[assetId as string] : undefined;
  else if (anchorName(a)) anchor = a;
  else if (Array.isArray(a) && a.length === 3 && a[0] === "midpoint" && anchorName(a[1]) && anchorName(a[2])) anchor = ["midpoint", a[1], a[2]];
  if (!assetId) return drop("assetId required");
  if (kind !== "particle" && kind !== "sticker") return drop("unknown kind");
  if (kind === "particle" ? !preset : !catalog.stickers?.includes(assetId)) return drop("unknown assetId");
  if (!anchor) return drop("invalid or missing anchor");
  if (ttlMs === undefined) return drop("ttlMs required");
  return { id, action, kind, assetId, anchor, scale, ttlMs, ...(offset ? { offset } : {}) };
}

export function validateSpawns(raw: unknown, catalog: Catalog, warn: Warn, where = "spawn"): CompanionSpawn[] {
  if (isRecord(raw)) raw = [raw];
  if (!Array.isArray(raw)) throw new Violation(where + " must be an object or an array");
  if (raw.length > SPAWN_ENTRIES_MAX) throw new Violation(where + " holds more than " + SPAWN_ENTRIES_MAX + " entries");
  const out: CompanionSpawn[] = [];
  raw.forEach((entry, i) => { const value = validateSpawn(entry, catalog, warn, where + "[" + i + "]"); if (value) out.push(value); });
  return out;
}
