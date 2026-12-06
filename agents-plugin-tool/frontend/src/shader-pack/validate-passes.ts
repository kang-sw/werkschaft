import { PACK_LIMITS, PASS_ID_PATTERN, SIM_PRESETS } from "./manifest-types.ts";
import { validateLifecycle } from "./validate-fields.ts";
import {
  array, fields, keys, matches, numeric, object, own, parseJSON, range, string, vector,
} from "./validate-context.ts";
import type { ObjectValue, ValidationContext } from "./validate-context.ts";

function passTarget(v: ValidationContext, p: ObjectValue, path: string, required: boolean, composite = false): string {
  if (!own(p, "target")) {
    if (composite) return "screen";
    if (required) v.bad("passes", path + ".target", "target is required");
    return "";
  }
  const target = string(p.target);
  if (target === "" || composite && target !== "screen") {
    v.bad("passes", path + ".target", "invalid target (composite must write screen)"); return "";
  }
  if (target !== "screen" && !own(v.targets, target)) v.bad("reference", path + ".target", "undeclared target");
  return target;
}

function requireDepth(v: ValidationContext, target: string, path: string): void {
  if (target === "screen" || fields(v.targets[target]).depth !== true) v.bad("reference", path, "depth requires a declared target with depth enabled");
}

function inputReference(v: ValidationContext, value: unknown, path: string): void {
  const parts = string(value).split(":"), name = parts[1] ?? "";
  let valid = false;
  if (parts.length === 2 || parts.length === 3 && parts[2] === "prev") {
    switch (parts[0]) {
      case "target": valid = own(v.targets, name) && (parts.length === 2 || fields(v.targets[name]).pingPong === true); break;
      case "texture": valid = own(v.textures, name) && parts.length === 2; break;
      case "sim": valid = v.simOutputs.has(name) && parts.length === 2; break;
    }
  }
  if (!valid) v.bad("reference", path, "invalid or undeclared sampler source");
}

function drawFields(v: ValidationContext, p: ObjectValue, path: string, typ: string): string {
  const target = passTarget(v, p, path, typ !== "composite", typ === "composite");
  for (const key of ["vert", "frag"]) {
    if (!own(p, key)) {
      if (key === "frag" || typ === "mesh") v.bad("passes", path + "." + key, "shader file is required");
    } else v.fileReference(p[key], path + "." + key, ".glsl");
  }
  v.enum(p, "depth", "passes", path, false, "off", "always", "less", "lequal");
  v.enum(p, "blend", "passes", path, false, "none", "alpha", "additive", "max");
  v.enum(p, "cull", "passes", path, false, "none", "back", "front");
  v.optionalBool(p, "depthWrite", "passes", path);
  v.optionalBool(p, "colorWrite", "passes", path);
  if (own(p, "depth") && p.depth !== "off") requireDepth(v, target, path + ".depth");
  if (own(p, "clear")) {
    const c = v.object(p.clear, "passes", path + ".clear");
    if (own(c, "color") && !vector(c.color, 4)) v.bad("passes", path + ".clear.color", "expected four color components");
    v.optionalBool(c, "depth", "passes", path + ".clear");
    if (c.depth === true) requireDepth(v, target, path + ".clear.depth");
  }
  if (own(p, "inputs")) {
    const inputs = v.object(p.inputs, "passes", path + ".inputs");
    for (const uniform of keys(inputs)) {
      const f = path + ".inputs." + uniform;
      if (!matches(/^u[A-Z][A-Za-z0-9_]{0,31}$/, uniform) || uniform.startsWith("uWs") || uniform.startsWith("uParam_")) v.bad("passes", f, "invalid or reserved sampler uniform");
      inputReference(v, inputs[uniform], f);
    }
  }
  return target;
}

function meshData(v: ValidationContext, name: string, geometry: boolean): void {
  const bad = (path: string, message: string): void => v.issue("data_file", path, name, message);
  let obj: ObjectValue | null;
  try { obj = object(parseJSON(v.files.get(name)!.text ?? "")); } catch { obj = null; }
  if (!obj) { bad("", "mesh data must be a JSON object"); return; }
  const widths = obj.widths;
  if (!Array.isArray(widths) || widths.length < 1 || widths.length > 8) { bad("widths", "expected 1..8 attribute widths"); return; }
  let stride = 0;
  for (const width of widths) {
    if (!range(width, 1, 4, true)) { bad("widths", "attribute widths must be integers in 1..4"); return; }
    stride += width;
  }
  const data = obj.data;
  if (!Array.isArray(data) || data.length % stride !== 0) { bad("data", "data length must be an integral number of records"); return; }
  for (const component of data) if (!numeric(component)) { bad("data", "attribute data must contain finite numbers"); break; }
  const count = data.length / stride, cap = geometry ? PACK_LIMITS.maxMeshVertices : PACK_LIMITS.maxMeshInstances;
  if (count > cap) v.issue("budget", "data", name, "mesh data exceeds its record budget");
  if (!geometry) {
    if (count === 0) bad("data", "instance data must contain at least one record");
    return;
  }
  const indices = obj.indices;
  if (!Array.isArray(indices) || indices.length % 3 !== 0) { bad("indices", "indices must be a triangle array"); return; }
  for (const index of indices) if (!range(index, 0, Math.min(count - 1, 65535), true)) { bad("indices", "indices must be uint16 values below vertex count"); break; }
}

function mesh(v: ValidationContext, p: ObjectValue, path: string): void {
  const topology = string(p.topology);
  v.enum(p, "topology", "passes", path, true, "grid", "blade", "ribbon", "billboard", "box", "sphere", "cylinder", "points", "indexed");
  const params = own(p, "topologyParams") ? v.object(p.topologyParams, "passes", path + ".topologyParams") : {};
  const paramPath = path + ".topologyParams";
  let valid = true;
  switch (topology) {
    case "grid": valid = vector(params.cells, 2, 1, 255, true); break;
    case "blade": case "ribbon": v.optionalRange(params, "segments", "passes", paramPath, 1, 64, true); break;
    case "sphere": {
      const segments = array(params.segments);
      valid = segments.length === 2 && range(segments[0], 3, 128, true) && range(segments[1], 2, 64, true);
      break;
    }
    case "cylinder":
      valid = range(params.segments, 3, 128, true);
      v.optionalBool(params, "caps", "passes", paramPath);
      break;
    case "points": valid = range(params.count, 1, PACK_LIMITS.maxMeshInstances, true); break;
  }
  if (!valid) v.bad("passes", paramPath, "missing or out-of-range topology parameters");
  if (own(p, "instances")) {
    if (numeric(p.instances) && p.instances > PACK_LIMITS.maxMeshInstances) v.bad("budget", path + ".instances", "instance count exceeds 16384");
    else if (!range(p.instances, 1, PACK_LIMITS.maxMeshInstances, true)) v.bad("passes", path + ".instances", "instance count must be a positive integer");
  }
  for (const key of ["geometry", "instanceData"]) {
    if (topology !== "indexed") {
      if (own(p, key)) v.bad("passes", path + "." + key, "data files require indexed topology");
      continue;
    }
    if (!own(p, key)) {
      if (key === "geometry") v.bad("passes", path + ".geometry", "indexed topology requires geometry");
      continue;
    }
    const name = v.fileReference(p[key], path + "." + key, ".json");
    if (name !== "") meshData(v, name, key === "geometry");
  }
}

export function validatePasses(v: ValidationContext, value: unknown): void {
  const passes = array(value);
  if (!Array.isArray(value) || !passes.length || passes.length > PACK_LIMITS.maxPasses) v.bad("passes", "passes", "expected 1..8 passes");
  const seen = new Set<string>();
  let simCount = 0, skyCount = 0, writesScreen = false;
  for (const [i, raw] of passes.entries()) {
    const path = "passes[" + i + "]", p = v.object(raw, "passes", path), id = string(p.id);
    if (!matches(PASS_ID_PATTERN, id) || seen.has(id)) v.bad("passes", path + ".id", "invalid or duplicate pass id");
    seen.add(id);
    if (own(p, "lifecycle")) validateLifecycle(v, p.lifecycle, path + ".lifecycle");
    const typ = string(p.type);
    switch (typ) {
      case "init": case "bake": case "tiled": case "buffer": case "mesh": case "composite": {
        const target = drawFields(v, p, path, typ);
        writesScreen ||= target === "screen";
        if (typ === "tiled") {
          if (!vector(p.tiles, 2, 1, 16, true)) v.bad("passes", path + ".tiles", "tiles must be two integers in 1..16");
          v.optionalRange(p, "budgetMs", "passes", path, 0.25, 8);
          v.optionalBool(p, "reproject", "passes", path);
          if (fields(v.targets[target]).pingPong !== true) v.bad("reference", path + ".target", "tiled passes require a ping-pong target");
        }
        if (typ === "mesh") mesh(v, p, path);
        break;
      }
      case "sim":
        if (++simCount > 1) v.bad("passes", path, "only one simulation pass is permitted");
        if (!Object.hasOwn(SIM_PRESETS, string(p.preset))) v.bad("sim_preset", path + ".preset", "unknown simulation preset");
        if (own(p, "params")) {
          const params = v.object(p.params, "passes", path + ".params");
          for (const key of keys(params)) if (!numeric(params[key])) v.bad("passes", path + ".params." + key, "simulation parameters must be numbers");
        }
        break;
      case "ws-sky":
        if (++skyCount > 1) v.bad("passes", path, "only one sky pass is permitted");
        v.enum(p, "profile", "passes", path, true, "rail-compact", "full");
        v.enum(p, "layers", "passes", path, true, "ground", "cirrus");
        v.optionalBool(p, "draw", "passes", path);
        if (p.draw === true || own(p, "target")) {
          const target = passTarget(v, p, path, true);
          writesScreen ||= p.draw === true && target === "screen";
        }
        break;
      case "ws-precip": {
        if (!skyCount) v.bad("passes", path, "precipitation requires an earlier sky pass");
        const target = passTarget(v, p, path, true);
        writesScreen ||= target === "screen";
        v.optionalBool(p, "depth", "passes", path);
        if (p.depth === true) requireDepth(v, target, path + ".depth");
        for (const key of ["camera", "lens"]) if (own(p, key)) {
          const items = p[key];
          if (!Array.isArray(items) || items.length !== 3) { v.bad("passes", path + "." + key, "expected three camera/lens values"); continue; }
          for (const [j, item] of items.entries()) {
            if (numeric(item)) continue;
            const f = path + "." + key + "[" + j + "]";
            if (typeof item === "string" && (key === "camera" || j === 0)) v.expression(item, f);
            else v.bad("passes", f, "expected a number or permitted expression");
          }
        }
        break;
      }
      default: v.bad("pass_type", path + ".type", "unknown pass type");
    }
  }
  if (!writesScreen) v.bad("passes", "passes", "at least one pass must write screen");
}
