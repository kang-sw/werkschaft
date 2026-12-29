// Deterministic synthetic samples: every value is a function of (scenario, core, tick),
// so a live tick only extends the series and never rewrites the past.
(() => {
  "use strict";

  const T0 = 1_700_000_000_000, STEP = 2_000, POINTS = 30;

  const mod = (k, p) => ((k % p) + p) % p;
  const clamp = v => Math.round(Math.max(0, Math.min(100, v)) * 10) / 10;

  function rnd(a, b) {
    let x = Math.imul(a + 101, 374761393) ^ Math.imul(b + 7919, 668265263);
    x = Math.imul(x ^ (x >>> 13), 1274126177);
    return ((x ^ (x >>> 16)) >>> 0) / 4294967296;
  }
  function noise(a, k, period) {
    const f = Math.floor(k / period), u = k / period - f, e = u * u * (3 - 2 * u);
    return rnd(a, f) * (1 - e) + rnd(a, f + 1) * e;
  }

  function mixed(i, k) {
    const p = mod(k, 32), r = rnd(i, k), slow = noise(i, k, 5);
    switch (i % 16) {
      case 0: return 24 + slow * 34 + r * 6;
      // High at the oldest edge of the window, then falling off.
      case 2: case 7: case 12: {
        const end = i % 16 === 7 ? 11 : i % 16 === 2 ? 9 : 8;
        if (p >= 3 && p <= end) return 84 + r * 16;
        return p === end + 1 ? 46 : 6 + slow * 16;
      }
      case 4: return p >= 14 && p <= 16 ? 44 + r * 8 : 85 + r * 14;
      case 9: return mod(k, 9) < 4 ? 88 + r * 9 : 5 + r * 8;
      case 10: return mod(k, 7) === 2 ? 100 : 0;
      case 13: return 38 + slow * 42;
      default: return 3 + slow * 24 + r * 7;
    }
  }

  const cores = {
    mixed,
    idle: (i, k) => rnd(i, k) < .5 ? 0 : rnd(i, k + 999) < .05 ? 9 : rnd(i, k) * 4,
    front: (i, k) => i === 0 ? 100 : 1 + noise(i, k, 4) * 9 + rnd(i, k) * 3,
    back: (i, k, n) => i === n - 1 ? 100 : 1 + noise(i, k, 4) * 9 + rnd(i, k) * 3,
    full: (i, k) => 92 + rnd(i, k) * 13,
    cross: (i, k) => 50 + 45 * Math.sin(k * .42 * (i % 2 ? 1 : -1) + i * .9),
    gap(i, k) {
      const p = mod(k, 30);
      if (i % 3 === 1 && (p >= 28 || p === 0)) return null; // newest three samples
      if (i % 4 === 2 && (p === 19 || p === 21)) return null; // isolates one reading
      return 12 + noise(i, k, 4) * 72 + rnd(i, k) * 6;
    },
    warm: mixed,
  };

  function host(name, k) {
    const r = rnd(501, k), s = noise(502, k, 4), p = mod(k, 30);
    const burst = mod(k, 11) < 3;
    const io = { idle: .012, full: 2.4 }[name] ?? 1;
    const lost = name === "gap" && (p >= 28 || p === 0);
    return {
      mem_pct: clamp((name === "idle" ? 34 : name === "full" ? 91 : 61) + 3 * Math.sin(k / 6) + r),
      read: ((burst ? 96e6 + r * 50e6 : 5e6 + r * 9e6) * io),
      write: name === "gap" && p >= 20 && p <= 22 ? null : (14e6 + s * 52e6) * io,
      rx: lost ? null : (5e6 + s * 21e6 + (mod(k, 8) === 5 ? 14e6 : 0)) * io,
      tx: lost ? null : (1.4e6 + noise(503, k, 3) * 8e6) * io,
    };
  }

  /** Samples of the 60s window that ends at `tick`. `since` is when a warm-up panel opened. */
  function sample(name, n, tick, since) {
    const out = [];
    for (let k = tick - POINTS + 1; k <= tick; k++) {
      if (name === "warm" && k < since - 1) continue;
      if (name === "gap" && mod(k, 30) >= 12 && mod(k, 30) <= 14) continue; // polls that never arrived
      const core_pct = Array.from({ length: n }, (_, i) => {
        const v = cores[name](i, k, n);
        return v === null ? null : clamp(v);
      });
      const known = core_pct.filter(v => v !== null);
      out.push({
        ts: T0 + k * STEP, core_pct, ...host(name, k),
        cpu_pct: known.length ? clamp(known.reduce((a, b) => a + b, 0) / known.length) : null,
      });
    }
    return out;
  }

  globalThis.TaskScenarios = { sample, names: Object.keys(cores) };
})();
