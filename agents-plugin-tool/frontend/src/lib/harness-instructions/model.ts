// Pure state for the Settings harness instruction card. Snapshot values come
// from JSON, so every read checks own properties and value types: a model ID
// such as "__proto__" or "constructor" is ordinary data, never a prototype hop.
import {
  instructionPrefix,
  type HarnessInstructions,
  type InstructionChange,
  type InstructionEntry,
  type InstructionLevel,
} from "./contracts.ts";

export { instructionPrefix };

// Snapshot rows carry the standard Entry fields beyond the locked contract.
export type SnapshotInstructionEntry = InstructionEntry & {
  readonly selectors?: Record<string, string>;
  readonly disabled_reason?: string;
};

export type LevelSource = "global" | "default" | "none";

export interface LevelState {
  readonly model: string | null;
  readonly text: string;
  readonly hasText: boolean;
  readonly disabled: boolean;
  readonly textSource: LevelSource;
  readonly disabledSource: LevelSource;
  readonly defaultText: string | null;
  readonly hasDefault: boolean;
  readonly overridden: boolean;
}

export interface MutationRequest {
  readonly path: string;
  readonly body: Record<string, unknown>;
}

export interface MutationResult {
  readonly entry?: SnapshotInstructionEntry;
  readonly affected_entries?: readonly SnapshotInstructionEntry[];
}

export type ModelIdError = "" | "required" | "spaces" | "invalid";

// Shared launch grammar: wsconfig.LaunchModelPattern (tier_routing.go), also
// wsagent profile modelPattern. ASCII-only, so JS length equals Go bytes.
const launchModelPattern = /^[A-Za-z0-9._:/\[\]~-]{1,128}$/;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function has(value: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(value, key);
}

export function isInstructionKey(key: unknown): key is string {
  return typeof key === "string" && key.startsWith(instructionPrefix) && key.length > instructionPrefix.length;
}

export function harnessOf(key: string): string {
  return isInstructionKey(key) ? key.slice(instructionPrefix.length) : "";
}

export function normalizeLevel(raw: unknown): InstructionLevel {
  const level: InstructionLevel = {};
  if (!isRecord(raw)) return level;
  if (has(raw, "text") && typeof raw.text === "string") level.text = raw.text;
  if (has(raw, "disabled") && typeof raw.disabled === "boolean") level.disabled = raw.disabled;
  return level;
}

// Enumerates every model entry once per article; per-level reads go through
// levelOf instead.
export function modelLevels(raw: unknown): Map<string, InstructionLevel> {
  const out = new Map<string, InstructionLevel>();
  if (!isRecord(raw) || !has(raw, "models") || !isRecord(raw.models)) return out;
  const models = raw.models;
  for (const id of Object.keys(models)) out.set(id, normalizeLevel(models[id]));
  return out;
}

// Reads one level by own-property lookup, so rendering a row never touches
// the other model entries.
function levelOf(raw: unknown, model: string | null): InstructionLevel {
  if (model === null) return normalizeLevel(raw);
  if (!isRecord(raw) || !has(raw, "models") || !isRecord(raw.models)) return {};
  const models = raw.models;
  return has(models, model) ? normalizeLevel(models[model]) : {};
}

export function globalSelected(entry: InstructionEntry): unknown {
  const layers = Array.isArray(entry.layers) ? entry.layers : [];
  const global = layers.find((layer) => isRecord(layer) && layer.scope === "global");
  return global ? global.selected : undefined;
}

export function levelState(entry: InstructionEntry, model: string | null): LevelState {
  const value = levelOf(entry.value, model);
  const fallback = levelOf(entry.default, model);
  const selected = levelOf(globalSelected(entry), model);
  const text = value.text ?? selected.text ?? fallback.text;
  const textSource: LevelSource = selected.text !== undefined ? "global" : fallback.text !== undefined ? "default" : "none";
  const disabledSource: LevelSource =
    selected.disabled !== undefined ? "global" : fallback.disabled !== undefined ? "default" : "none";
  return {
    model,
    text: text ?? "",
    hasText: text !== undefined && text !== "",
    disabled: (value.disabled ?? selected.disabled ?? fallback.disabled) === true,
    textSource,
    disabledSource,
    defaultText: fallback.text ?? null,
    hasDefault: fallback.text !== undefined || fallback.disabled !== undefined,
    overridden: selected.text !== undefined || selected.disabled !== undefined,
  };
}

export function modelIds(entry: InstructionEntry): string[] {
  const ids = new Set<string>();
  for (const raw of [entry.value, entry.default, globalSelected(entry)]) {
    for (const id of modelLevels(raw).keys()) ids.add(id);
  }
  return [...ids].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

export function hasGlobalOverride(entry: InstructionEntry): boolean {
  if (levelState(entry, null).overridden) return true;
  return modelIds(entry).some((id) => levelState(entry, id).overridden);
}

// Sends only the fields that differ from the effective level, so an edit never
// rewrites the sibling field, the harness level or another model.
export function levelPatch(state: LevelState, text?: string, disabled?: boolean): InstructionLevel | null {
  const patch: InstructionLevel = {};
  if (text !== undefined && text !== state.text) patch.text = text;
  if (disabled !== undefined && disabled !== state.disabled) patch.disabled = disabled;
  return patch.text === undefined && patch.disabled === undefined ? null : patch;
}

export function setChange(key: string, model: string | null, patch: InstructionLevel): InstructionChange {
  const level = normalizeLevel(patch);
  let value: HarnessInstructions;
  if (model === null) {
    value = level;
  } else {
    // A computed key defines an own property even for "__proto__".
    value = { models: { [model]: level } };
  }
  return { scope: "global", key, action: "set", selectors: {}, value };
}

export function resetChange(key: string, model: string | null): InstructionChange {
  return { scope: "global", key, action: "reset", selectors: model === null ? {} : { model } };
}

export function changeRequest(change: InstructionChange): MutationRequest {
  const body: Record<string, unknown> = { scope: change.scope, key: change.key, selectors: change.selectors };
  if (change.action === "set") body.value = change.value;
  return { path: "/api/config/" + change.action, body };
}

// Accepts exactly the IDs a launch can carry; the backend checks the same
// pattern (400 invalid_request). Whitespace gets its own, clearer message.
export function validateModelId(raw: string): ModelIdError {
  if (!raw) return "required";
  if (/\s/.test(raw)) return "spaces";
  return launchModelPattern.test(raw) ? "" : "invalid";
}

export function resultEntries(result: unknown): SnapshotInstructionEntry[] {
  if (!isRecord(result)) return [];
  const list = Array.isArray(result.affected_entries) ? result.affected_entries : result.entry ? [result.entry] : [];
  return list.filter((item): item is SnapshotInstructionEntry => isRecord(item) && typeof item.key === "string");
}

// Replaces instruction rows by key. The returned row keeps the page's
// editability, which the mutation response does not recompute for this view.
export function mergeInstructionEntries<T extends { key: string }>(entries: readonly T[], result: unknown): T[] {
  const fresh = new Map<string, SnapshotInstructionEntry>();
  for (const item of resultEntries(result)) if (isInstructionKey(item.key)) fresh.set(item.key, item);
  const out = entries.map((entry) => {
    const next = fresh.get(entry.key);
    if (!next) return entry;
    fresh.delete(entry.key);
    const keep = entry as unknown as Record<string, unknown>;
    return { ...next, editable: keep.editable, disabled_reason: keep.disabled_reason } as unknown as T;
  });
  for (const next of fresh.values()) out.push(next as unknown as T);
  return out;
}

export function draftKey(key: string, model: string | null): string {
  return JSON.stringify(["level", key, model]);
}

export function addDraftKey(key: string): string {
  return JSON.stringify(["add", key]);
}
