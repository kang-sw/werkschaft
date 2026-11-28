(function (C) {
  "use strict";
  const { own } = C;
  const RAD = Math.PI / 180;
  const easings = {
    linear: [0, 0, 1, 1], easeIn: [0.42, 0, 1, 1], easeOut: [0, 0, 0.58, 1],
    easeInOut: [0.42, 0, 0.58, 1], anticipate: [0.36, -0.45, 0.65, 1],
    overshoot: [0.34, 1.45, 0.64, 1], snapBounce: [0.32, -0.35, 0.22, 1.32]
  };
  const stageChannels = { lift: [-2, 2, 0], tx: [-2, 2, 0], sx: [0.1, 3, 1], sy: [0.1, 3, 1], rotDeg: [-180, 180, 0] };
  const propChannels = {
    along: [-2, 3, 1], arcY: [-3, 3, 0], offsetX: [-3, 3, 0], offsetY: [-3, 3, 0],
    scale: [0, 4, 1], rotDeg: [-720, 720, 0], alpha: [0, 1, 1]
  };

  function finite(x, fallback = 0) { return Number.isFinite(x) ? x : fallback; }
  function clamp(x, low, high) { return Math.min(high, Math.max(low, x)); }
  function mix(a, b, t) { return a + (b - a) * t; }
  function inRange(x, low, high) { return Number.isFinite(x) && x >= low && x <= high; }
  function bounded(x, low, high, fallback = 0) { return inRange(x, low, high) ? x : fallback; }
  function record(value) { return value && typeof value === "object" && !Array.isArray(value); }
  function timingId(value) { return typeof value === "string" && /^[a-z\d_-]{1,64}$/i.test(value); }
  function bezierTuple(value) {
    return Array.isArray(value) && value.length === 4 && inRange(value[0], 0, 1) && inRange(value[1], -4, 4) &&
      inRange(value[2], 0, 1) && inRange(value[3], -4, 4);
  }
  function cubic(t, a, b) {
    const u = 1 - t;
    return 3 * u * u * t * a + 3 * u * t * t * b + t * t * t;
  }
  function solveBezier(p, curve) {
    if (!curve || p <= 0 || p >= 1) return clamp(p, 0, 1);
    const x1 = curve[0], y1 = curve[1], x2 = curve[2], y2 = curve[3];
    if (x1 === y1 && x2 === y2) return p;
    // X is monotonic, including curves with a horizontal tangent. Bisection
    // keeps the interpolation deterministic at those tangents as well.
    let lo = 0, hi = 1;
    for (let i = 0; i < 24; i++) {
      const mid = (lo + hi) / 2;
      if (cubic(mid, x1, x2) < p) lo = mid;
      else hi = mid;
    }
    return cubic((lo + hi) / 2, y1, y2);
  }
  function easing(value, declared) {
    if (bezierTuple(value)) return value;
    if (!timingId(value)) return null;
    const custom = own(declared, value);
    return bezierTuple(custom) ? custom : own(easings, value);
  }

  function resolve(registry, id, fallback, usable = item => !!item &&
    (!item.fallback || Object.keys(item).some(key => key !== "fallback"))) {
    const visited = new Set();
    while (id && !visited.has(id)) {
      visited.add(id);
      const item = own(registry, id);
      if (usable(item, id)) return { id, item };
      id = item?.fallback || fallback;
    }
    const item = own(registry, fallback);
    return usable(item, fallback) ? { id: fallback, item } : null;
  }

  // The upper bound is the first key strictly after time. At a duplicated
  // time the last equal key wins, while the approach ends at the first one.
  function upperBound(keys, field, value) {
    let lo = 0, hi = keys.length;
    while (lo < hi) {
      const i = (lo + hi) >>> 1;
      if (keys[i][field] <= value) lo = i + 1;
      else hi = i;
    }
    return lo;
  }

  function compileCurve(def, bounds, declared, isProp) {
    if (!record(def) || !Array.isArray(def.keyframes) || def.keyframes.length < 1 || def.keyframes.length > 64) return null;
    const names = Object.keys(bounds);
    const keys = [], curves = [];
    let previous = 0;
    for (const frame of def.keyframes) {
      if (!record(frame) || !inRange(frame.p, previous, 1)) return null;
      for (const key of names) {
        const [low, high] = bounds[key];
        if (Object.hasOwn(frame, key) && !inRange(frame[key], low, high)) return null;
      }
      previous = frame.p;
      keys.push(frame);
      curves.push(easing(frame.ease, declared));
    }
    const { edge, recoil } = def;
    if (isProp && Object.hasOwn(def, "edge") && !["away", "left", "right"].includes(edge)) return null;
    if (isProp && Object.hasOwn(def, "recoil") && (!record(recoil) || !inRange(recoil.start, 0, 1) ||
        !inRange(recoil.peak, 0, 1) || !inRange(recoil.end, 0, 1) || !(recoil.start < recoil.peak && recoil.peak < recoil.end) ||
        Object.hasOwn(recoil, "lift") && !inRange(recoil.lift, -1, 1) ||
        Object.hasOwn(recoil, "angle") && !inRange(recoil.angle, -1.5, 1.5))) return null;
    return { edge: isProp && edge, recoil: isProp && recoil, sample(p, out) {
      const i = upperBound(keys, "p", p);
      const before = keys[Math.max(0, i - 1)], after = keys[i];
      const amount = i && after ? solveBezier((p - before.p) / (after.p - before.p), curves[i - 1]) : 0;
      for (const key of names) {
        const range = bounds[key], from = before[key] ?? range[2];
        out[key] = amount ? clamp(mix(from, after[key] ?? range[2], amount), range[0], range[1]) : from;
      }
      return out;
    } };
  }

  function compileCurves(starters, custom, declared, isProp = false) {
    const table = Object.create(null);
    const channels = isProp ? propChannels : stageChannels;
    for (const [id, definition] of Object.entries(starters)) table[id] = compileCurve(definition, channels, declared, isProp);
    for (const [id, definition] of Object.entries(record(custom) ? custom : {})) {
      if (!timingId(id)) continue;
      const curve = compileCurve(definition, channels, declared, isProp);
      if (curve) table[id] = curve;
    }
    return table;
  }

  Object.assign(C, { finite, clamp, mix, inRange, bounded, record, timingId, solveBezier, compileCurves, RAD, resolveEntry: resolve });
})(window.WsCompanion);
