import { NAME_PATTERN, PACK_LIMITS } from "./manifest-types.ts";
import {
  array, fields, keys, matches, numeric, own, range, string, vector,
} from "./validate-context.ts";
import type { ObjectValue, ValidationContext } from "./validate-context.ts";

export function validateParams(v: ValidationContext, params: ObjectValue, reserved: ReadonlySet<string>): void {
  for (const name of keys(params)) {
    const path = "params." + name, p = v.object(params[name], "params", path), typ = string(p.type);
    if (reserved.has(name)) v.bad("signals", path, "parameter collides with the engine or simulation namespace");
    let valid = false;
    switch (typ) {
      case "float": case "int": valid = range(p.default, -Number.MAX_VALUE, Number.MAX_VALUE, typ === "int"); break;
      case "bool": valid = typeof p.default === "boolean"; break;
      case "vec2": case "vec3": case "vec4": valid = vector(p.default, Number(typ[3])); break;
      case "color": valid = vector(p.default, 3, 0, 1); break;
      default: v.bad("params", path + ".type", "unknown parameter type");
    }
    if (!valid) v.bad("params", path + ".default", "default does not match parameter type");
    for (const key of ["min", "max", "step"]) v.optionalRange(p, key, "params", path, -Number.MAX_VALUE, Number.MAX_VALUE);
    if (own(p, "label") && typeof p.label !== "string") v.bad("params", path + ".label", "expected a string");
    if (["float", "int", "bool"].includes(typ)) v.identifiers.add(name);
  }
}

function knots(v: ValidationContext, value: unknown, path: string): void {
  if (!Array.isArray(value) || value.length < 2 || value.length > PACK_LIMITS.maxKnots) {
    v.bad("camera", path, "expected 2..16 knots"); return;
  }
  let previous = -Infinity;
  for (const [i, knot] of value.entries()) {
    if (!vector(knot, 2)) { v.bad("camera", path + "[" + i + "]", "expected an [x, y] knot"); continue; }
    const x = knot[0]!;
    if (x <= previous) v.bad("camera", path + "[" + i + "]", "knot x coordinates must strictly increase");
    previous = x;
  }
}

export function validateCamera(v: ValidationContext, root: ObjectValue): void {
  if (!own(root, "camera")) return;
  const camera = v.object(root.camera, "camera", "camera");
  if (own(camera, "companionStage")) {
    const path = "camera.companionStage", c = v.object(camera.companionStage, "camera", path);
    v.enum(c, "source", "camera", path, true, "screens", "progress");
    if (own(c, "clampMax") && (!numeric(c.clampMax) || c.clampMax <= 0)) v.bad("camera", path + ".clampMax", "clampMax must be positive");
    knots(v, c.altitudeKnots, path + ".altitudeKnots");
    if (own(c, "pitchKnots")) knots(v, c.pitchKnots, path + ".pitchKnots");
    v.optionalRange(c, "pointerYawDeg", "camera", path, 0, 30);
  }
  if (own(camera, "gallery")) {
    const path = "camera.gallery", c = v.object(camera.gallery, "camera", path);
    if (own(c, "eye") && !vector(c.eye, 3)) v.bad("camera", path + ".eye", "expected three coordinates");
    for (const key of ["yawDeg", "pitchDeg"]) v.optionalRange(c, key, "camera", path, -Number.MAX_VALUE, Number.MAX_VALUE);
    v.optionalRange(c, "fovYDeg", "camera", path, 10, 120);
    v.optionalRange(c, "pointerYawDeg", "camera", path, 0, 30);
    v.optionalRange(c, "pointerPitchDeg", "camera", path, 0, 30);
    v.optionalRange(c, "idleBobMeters", "camera", path, 0, 1);
  }
}

export function validateTargets(v: ValidationContext): void {
  for (const name of keys(v.targets)) {
    const path = "targets." + name, t = v.object(v.targets[name], "targets", path);
    if (!["full", "half", "quarter"].includes(string(t.size)) && !vector(t.size, 2, 1, PACK_LIMITS.maxFixedTargetSize, true)) {
      v.bad("targets", path + ".size", "expected full/half/quarter or fixed integer dimensions 1..4096");
    }
    v.enum(t, "format", "targets", path, false, "rgba8", "rgba16f", "r16f");
    v.enum(t, "filter", "targets", path, false, "linear", "nearest");
    v.enum(t, "wrap", "targets", path, false, "clamp", "repeat");
    v.optionalBool(t, "depth", "targets", path);
    v.optionalBool(t, "pingPong", "targets", path);
    if (own(t, "mipmap") && typeof t.mipmap !== "boolean") v.expression(t.mipmap, path + ".mipmap");
    v.budget += t.pingPong === true ? 2 : 1;
  }
}

export function validateTextures(v: ValidationContext): void {
  for (const name of keys(v.textures)) {
    const path = "textures." + name, t = v.object(v.textures[name], "textures", path);
    v.fileReference(t.file, path + ".file", ".png", ".webp");
    v.enum(t, "filter", "textures", path, false, "linear", "nearest");
    v.enum(t, "wrap", "textures", path, false, "clamp", "repeat");
    v.optionalBool(t, "mipmap", "textures", path);
  }
}

export function validateSignals(v: ValidationContext, root: ObjectValue, params: ObjectValue, reserved: ReadonlySet<string>): void {
  if (!own(root, "signals")) return;
  const signals = array(root.signals);
  if (!Array.isArray(root.signals) || signals.length > PACK_LIMITS.maxSignals) v.bad("signals", "signals", "expected an ordered array with at most 32 signals");
  for (const raw of signals) {
    const s = fields(raw), name = string(s.name);
    v.allSignals.add(name);
    if (s.type === "edge") v.allSignals.add(name + "_epoch");
  }
  const seen = new Set<string>();
  for (const [i, raw] of signals.entries()) {
    const path = "signals[" + i + "]", s = v.object(raw, "signals", path), name = string(s.name);
    if (!matches(NAME_PATTERN, name) || seen.has(name)) v.bad("name", path + ".name", "invalid or duplicate signal name");
    seen.add(name);
    const names = s.type === "edge" ? [name, name + "_epoch"] : [name];
    for (const n of names) if (reserved.has(n) || own(params, n) || v.signals.has(n)) {
      v.bad("signals", path + ".name", "signal collides with an existing identifier");
    }
    switch (s.type) {
      case "edge":
        v.expression(s.input, path + ".input", true);
        if (!numeric(s.threshold)) v.bad("signals", path + ".threshold", "expected a number");
        v.enum(s, "direction", "signals", path, false, "rising", "falling", "both");
        break;
      case "latch":
        v.expression(s.trigger, path + ".trigger", true);
        if (!numeric(s.durationMs) || s.durationMs <= 0 || s.durationMs > 600000) v.bad("signals", path + ".durationMs", "duration must be positive and at most 600000 ms");
        break;
      case "spring":
        v.expression(s.target, path + ".target", true);
        if (!numeric(s.frequencyHz) || s.frequencyHz <= 0) v.bad("signals", path + ".frequencyHz", "frequency must be positive");
        v.optionalRange(s, "damping", "signals", path, 0, Number.MAX_VALUE);
        break;
      case "expr": v.expression(s.expr, path + ".expr", true); break;
      default: v.bad("signals", path + ".type", "unknown signal type");
    }
    for (const n of names) { v.signals.add(n); v.identifiers.add(n); }
  }
}

export function validateCadence(v: ValidationContext, root: ObjectValue): void {
  if (!own(root, "cadence")) return;
  const c = v.object(root.cadence, "cadence", "cadence");
  v.expression(c.activeWhen, "cadence.activeWhen");
  if (!range(c.activeFps, 1, 60)) v.bad("cadence", "cadence.activeFps", "active FPS must be 1..60");
  if (!range(c.idleFps, 1, numeric(c.activeFps) ? c.activeFps : 0)) v.bad("cadence", "cadence.idleFps", "idle FPS must be 1..activeFps");
}

export function validateLifecycle(v: ValidationContext, value: unknown, path: string): void {
  const l = v.object(value, "lifecycle", path);
  v.enum(l, "mode", "lifecycle", path, false, "once", "on-change", "always", "interval");
  if (l.mode === "interval" && !range(l.intervalMs, 16, 600000)) v.bad("lifecycle", path + ".intervalMs", "interval mode requires intervalMs in 16..600000");
  else v.optionalRange(l, "intervalMs", "lifecycle", path, 16, 600000);
  v.optionalRange(l, "cooldownMs", "lifecycle", path, 0, 600000);
  if (own(l, "when")) v.expression(l.when, path + ".when");
  const watch = array(l.watch), invalidate = array(l.invalidateOn);
  if (own(l, "watch") && !Array.isArray(l.watch)) v.bad("lifecycle", path + ".watch", "expected a watch array");
  for (const [i, raw] of watch.entries()) {
    const f = path + ".watch[" + i + "]", w = v.object(raw, "lifecycle", f);
    if (!v.identifiers.has(string(w.var))) v.bad("reference", f + ".var", "watch variable is not a declared identifier");
    v.optionalRange(w, "epsilon", "lifecycle", f, 0, Number.MAX_VALUE);
  }
  if (own(l, "invalidateOn") && !Array.isArray(l.invalidateOn)) v.bad("lifecycle", path + ".invalidateOn", "expected a signal-name array");
  for (const [i, name] of invalidate.entries()) if (!v.signals.has(string(name))) v.bad("reference", path + ".invalidateOn[" + i + "]", "invalidation requires a declared or simulation signal");
  if (l.mode === "on-change" && !watch.length && !invalidate.length) v.bad("lifecycle", path, "on-change mode requires watch or invalidateOn");
}
