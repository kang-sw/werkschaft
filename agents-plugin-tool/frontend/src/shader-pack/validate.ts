import {
  ENGINE_IDENTIFIERS, PACK_ID_PATTERN, PACK_LIMITS, RESERVED_PACK_IDS, SHADER_PACK_SCHEMA, SIM_PRESETS,
} from "./manifest-types.ts";
import type { ShaderPackManifest, SimPresetId } from "./manifest-types.ts";
import { array, fields, MANIFEST, matches, object, parseJSON, string, ValidationContext } from "./validate-context.ts";
import type { ShaderPackFile, ValidationIssue } from "./validate-context.ts";
import {
  validateCadence, validateCamera, validateParams, validateSignals, validateTargets, validateTextures,
} from "./validate-fields.ts";
import { validatePasses } from "./validate-passes.ts";

export type { ShaderPackFile, ValidationIssue } from "./validate-context.ts";

export interface ShaderPackValidationInput {
  /** Authoritative raw manifest text; files must include its shader-pack.json entry. */
  manifestText: string;
  files: readonly ShaderPackFile[];
}
export type ShaderPackValidationResult =
  | { ok: true; manifest: ShaderPackManifest; issues: ValidationIssue[] }
  | { ok: false; manifest: null; issues: ValidationIssue[] };

/** Pure, in-memory counterpart of the daemon's pack-file validator. */
export function validateShaderPack(input: ShaderPackValidationInput): ShaderPackValidationResult {
  const v = new ValidationContext();
  const failed = (): ShaderPackValidationResult => ({ ok: false, manifest: null, issues: v.issues });
  v.validateFiles(input.files, input.manifestText);
  if (!v.files.has(MANIFEST)) {
    v.issue("file_missing", "", MANIFEST, "manifest is missing");
    return failed();
  }
  let root: Record<string, unknown> | null;
  try { root = object(parseJSON(input.manifestText)); } catch { root = null; }
  if (!root) {
    v.bad("json", "", "manifest must be a JSON object");
    return failed();
  }
  if (root.schema !== SHADER_PACK_SCHEMA) v.bad("schema", "schema", "expected ws-shader-pack/v1");
  const id = string(root.id), name = string(root.name);
  if (!matches(PACK_ID_PATTERN, id)) v.bad("id", "id", "invalid pack id");
  else if (RESERVED_PACK_IDS.includes(id)) v.bad("reserved_id", "id", "pack id is reserved");
  if ([...name].length < 1 || [...name].length > 64) v.bad("name", "name", "name must have 1..64 characters");
  const slots = array(root.slots), seenSlots = new Set<string>();
  if (!Array.isArray(root.slots) || !slots.length) v.bad("slots", "slots", "expected a nonempty slot array");
  for (const [i, raw] of slots.entries()) {
    const slot = string(raw);
    if (!["companionStage", "gallery"].includes(slot) || seenSlots.has(slot)) v.bad("slots", "slots[" + i + "]", "unknown or repeated slot");
    seenSlots.add(slot);
  }
  for (const name of ENGINE_IDENTIFIERS) v.identifiers.add(name);
  const reserved = new Set(ENGINE_IDENTIFIERS);
  for (const preset of Object.values(SIM_PRESETS)) for (const name of preset.signals) reserved.add(name);
  for (const raw of array(root.passes)) {
    const pass = fields(raw), presetId = string(pass.preset);
    if (pass.type === "sim" && Object.hasOwn(SIM_PRESETS, presetId)) {
      const preset = SIM_PRESETS[presetId as SimPresetId];
      v.budget += preset.persistentTargets;
      for (const name of preset.signals) { v.signals.add(name); v.identifiers.add(name); }
      for (const name of preset.outputs) v.simOutputs.add(name);
    }
  }
  const params = v.collection(root, "params", "params", PACK_LIMITS.maxParams);
  validateParams(v, params, reserved);
  validateCamera(v, root);
  v.targets = v.collection(root, "targets", "targets", -1);
  v.textures = v.collection(root, "textures", "textures", PACK_LIMITS.maxTextures);
  validateSignals(v, root, params, reserved);
  validateTargets(v);
  validateTextures(v);
  validateCadence(v, root);
  validatePasses(v, root.passes);
  if (v.budget > PACK_LIMITS.maxPersistentTargets) v.bad("budget", "targets", "persistent target budget exceeds 4 (including ping-pong and simulation targets)");
  return v.issues.length ? failed() : { ok: true, manifest: root as unknown as ShaderPackManifest, issues: v.issues };
}
