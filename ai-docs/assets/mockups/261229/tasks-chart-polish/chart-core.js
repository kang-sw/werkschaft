// Mockup port of frontend/src/tasks/{history,charts,iso-cpu}.ts.
// With the BEFORE config every branch below reduces to the live drawing order,
// geometry, colour stops and hit test. Proposed changes are gated by `cfg`.
(() => {
  "use strict";

  const WINDOW_MS = 60_000, STEP_MS = 2_000, GAP_FACTOR = 1.75;

  const BEFORE = Object.freeze({
    curve: "linear", tip: "off", readout: "hover", label: "old",
    casing: false, fill: 20, fade: false, recency: false, depth: false,
  });

  const pad = n => String(n).padStart(2, "0");
  const clamp = (n, lo, hi) => Math.max(lo, Math.min(hi, n));
  const rounded = v => v === null ? "—" : Math.round(v) + "%";
  const percent = v => v === null ? "—" : v.toFixed(1) + "%";
  const ageLabel = ms => ms === 0 ? "지금" : Number((ms / 1000).toFixed(1)) + "초 전";
  const tint = (c, opacity) => `color-mix(in srgb, ${c} ${opacity}%, transparent)`;
  const megabits = v => v === null ? null : v * 8 / 1e6;
  const mb = v => v === null ? null : v / 1e6;
  const sum = (a, b) => a === null || b === null ? null : a + b;

  // ---- history.ts -------------------------------------------------------

  class History {
    constructor(samples) {
      this.latest = samples.at(-1)?.ts ?? null;
      this.live = samples.map((p, i) => ({
        ...p, gap: i > 0 && p.ts - samples[i - 1].ts > STEP_MS * GAP_FACTOR,
      }));
      this.aggregate = this.live;
    }
    age(ts) { return Math.max(0, (this.latest ?? ts) - ts); }
    x(ts, width) { return width * (1 - this.age(ts) / WINDOW_MS); }
  }

  const count = history => Math.min(512, history.live.at(-1)?.core_pct.length ?? 0);

  // ---- curve maths: always in (time, value) space -------------------------

  /** Hermite tangents dv/dt at every sample of one unbroken run. */
  function tangents(ts, vs, mode) {
    const n = ts.length, m = new Array(n).fill(0);
    if (n < 2) return m;
    const d = [];
    for (let k = 0; k < n - 1; k++) d.push((vs[k + 1] - vs[k]) / (ts[k + 1] - ts[k]));
    m[0] = d[0];
    m[n - 1] = d[n - 2];
    if (mode === "catmull") {
      for (let k = 1; k < n - 1; k++) m[k] = (vs[k + 1] - vs[k - 1]) / (ts[k + 1] - ts[k - 1]);
      return m;
    }
    // Fritsch-Carlson: flat at local extrema, then limit alpha^2 + beta^2 <= 9.
    for (let k = 1; k < n - 1; k++) m[k] = d[k - 1] * d[k] <= 0 ? 0 : (d[k - 1] + d[k]) / 2;
    for (let k = 0; k < n - 1; k++) {
      if (d[k] === 0) { m[k] = m[k + 1] = 0; continue; }
      const a = m[k] / d[k], b = m[k + 1] / d[k], q = a * a + b * b;
      if (q > 9) {
        const tau = 3 / Math.sqrt(q);
        m[k] = tau * a * d[k];
        m[k + 1] = tau * b * d[k];
      }
    }
    return m;
  }

  function hermite(t0, v0, m0, t1, v1, m1, u) {
    const h = t1 - t0, u2 = u * u, u3 = u2 * u;
    return (2 * u3 - 3 * u2 + 1) * v0 + (u3 - 2 * u2 + u) * h * m0 +
      (3 * u2 - 2 * u3) * v1 + (u3 - u2) * h * m1;
  }

  /** Splits on gaps and nulls, like the live trace(). */
  function runs(history, points, value) {
    const out = [];
    let run;
    for (const p of points) {
      const v = value(p) ?? null;
      if (p.gap || v === null) run = undefined;
      if (v === null) continue;
      if (!run) out.push(run = { t: [], v: [] });
      run.t.push(history.x(p.ts, 1));
      run.v.push(v);
    }
    return out;
  }

  /** How far the drawn curve leaves 0..max, for the readout next to the chart. */
  function overshoot(history, curve) {
    let worst = 0, segments = 0;
    if (curve === "linear") return { worst, segments };
    for (let i = 0; i < count(history); i++) {
      for (const { t, v } of runs(history, history.live, p => p.core_pct[i])) {
        const m = tangents(t, v, curve);
        for (let k = 0; k < t.length - 1; k++) {
          let out = 0;
          for (let j = 1; j < 16; j++) {
            const y = hermite(t[k], v[k], m[k], t[k + 1], v[k + 1], m[k + 1], j / 16);
            out = Math.max(out, -y, y - 100);
          }
          if (out > 1e-6) segments++;
          worst = Math.max(worst, out);
        }
      }
    }
    return { worst, segments };
  }

  // ---- charts.ts ----------------------------------------------------------

  function surface(canvas, w, h, scale, colors) {
    if (w < 2 || h < 2) return;
    const width = Math.round(w * scale), height = Math.round(h * scale);
    if (canvas.width !== width) canvas.width = width;
    if (canvas.height !== height) canvas.height = height;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    ctx.setTransform(scale, 0, 0, scale, 0, 0);
    ctx.clearRect(0, 0, w, h);
    ctx.font = "10px system-ui, sans-serif";
    ctx.textBaseline = "middle";
    ctx.lineJoin = ctx.lineCap = "round";
    return { ctx, w, h, scale, colors };
  }

  function line({ ctx, colors }, x, y, endX, endY, color = colors.grid) {
    ctx.strokeStyle = color;
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.moveTo(x, y);
    ctx.lineTo(endX, endY);
    ctx.stroke();
  }

  function label({ ctx, colors }, text, x, y, align = "left", color = colors.ink, maxWidth = 90) {
    ctx.fillStyle = color;
    ctx.textAlign = align;
    ctx.fillText(text, x, y, maxWidth);
  }

  /** Appends one run to a context or Path2D, starting at sample `from`. */
  function addCurve(target, row, max, t, v, m, from = 0) {
    const px = t => row.x + row.dx * t;
    const py = (t, v) => row.y + row.dy * t - row.height * v / max;
    target.moveTo(px(t[from]), py(t[from], v[from]));
    for (let k = from; k < t.length - 1; k++) {
      const t1 = t[k + 1], v1 = v[k + 1];
      if (!m) { target.lineTo(px(t1), py(t1, v1)); continue; }
      // (t, v) -> pixels is affine, so projecting the Bezier control points
      // gives exactly the projected Hermite curve, even on the skewed axes.
      const h = (t1 - t[k]) / 3;
      const ta = t[k] + h, va = v[k] + m[k] * h, tb = t1 - h, vb = v1 - m[k + 1] * h;
      target.bezierCurveTo(px(ta), py(ta, va), px(tb), py(tb, vb), px(t1), py(t1, v1));
    }
  }

  function trace(ctx, history, row, points, value, max, stroke, fill, weight, halo = 0, curve = "linear", casing) {
    const px = t => row.x + row.dx * t;
    const py = (t, v) => row.y + row.dy * t - row.height * v / max;
    for (const { t, v } of runs(history, points, value)) {
      const last = t.length - 1;
      if (last === 0) {
        ctx.fillStyle = stroke;
        ctx.beginPath();
        ctx.arc(px(t[0]), py(t[0], v[0]), Math.max(1.3, weight), 0, 2 * Math.PI);
        ctx.fill();
        continue;
      }
      ctx.beginPath();
      addCurve(ctx, row, max, t, v, curve === "linear" ? undefined : tangents(t, v, curve));
      if (casing) {
        ctx.strokeStyle = casing;
        ctx.lineWidth = weight + 2.6;
        ctx.stroke();
      }
      ctx.strokeStyle = stroke;
      ctx.lineWidth = weight;
      ctx.stroke();
      if (halo) {
        const alpha = ctx.globalAlpha;
        ctx.globalAlpha *= halo;
        ctx.lineWidth = weight * 3;
        ctx.stroke();
        ctx.globalAlpha = alpha;
      }
      if (fill) {
        ctx.lineTo(px(t[last]), row.y + row.dy * t[last]);
        ctx.lineTo(px(t[0]), row.y + row.dy * t[0]);
        ctx.closePath();
        ctx.fillStyle = fill;
        ctx.fill();
      }
    }
  }

  /** End dot. The ring is solid background, or punched out where the backdrop varies. */
  function dot({ ctx, colors }, x, y, r, ring, color, punch = false) {
    if (ring) {
      if (punch) ctx.globalCompositeOperation = "destination-out";
      ctx.fillStyle = colors.plot;
      ctx.beginPath();
      ctx.arc(x, y, r + ring, 0, 2 * Math.PI);
      ctx.fill();
      ctx.globalCompositeOperation = "source-over";
    }
    ctx.fillStyle = `color-mix(in srgb, ${color} 78%, ${colors.fg})`;
    ctx.beginPath();
    ctx.arc(x, y, r, 0, 2 * Math.PI);
    ctx.fill();
  }

  // ---- neon live edge -------------------------------------------------------
  // Static paint only: layered translucent strokes and radial gradients, no
  // shadowBlur and no animation. Colour still follows the load thresholds.

  const GLOW = { subtle: .55, balanced: 1, vivid: 1.5 };
  const TAIL_MS = 12_000, TAIL = 1 - TAIL_MS / WINDOW_MS, MINI_BLOOM = 4;
  const HISTORY = { tail: .55, beam: .5, ribbon: .42 };
  const isNeon = cfg => cfg.tip in HISTORY;
  const ease = u => u * u * (3 - 2 * u);
  const rgba = (c, a) => `rgb(${c[0] | 0} ${c[1] | 0} ${c[2] | 0} / ${a})`;
  const blend = (a, b, u) => a.map((v, i) => v + (b[i] - v) * u);

  /** Token colours as RGB, once per palette. Neon ones are pushed away from grey. */
  const resolved = new WeakMap();
  function resolve(colors) {
    let out = resolved.get(colors);
    if (out) return out;
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 1;
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    const rgb = color => {
      ctx.clearRect(0, 0, 1, 1);
      ctx.fillStyle = color;
      ctx.fillRect(0, 0, 1, 1);
      return [...ctx.getImageData(0, 0, 1, 1).data.slice(0, 3)];
    };
    const luma = c => c[0] * .3 + c[1] * .59 + c[2] * .11;
    const dark = luma(rgb(colors.plot)) < 128;
    const neon = {};
    for (const key of ["cpu", "ram", "disk", "network", "hot"]) {
      const c = rgb(colors[key]), grey = luma(c);
      neon[key] = c.map(v => clamp(grey + (v - grey) * (dark ? 1.45 : 1.2), 0, 255));
    }
    // The live threshold ramp of iso-cpu.ts, as a function of the value.
    const stops = [[0, "cpu"], [36, "cpu"], [67, "network"], [70, "network"], [70.5, "disk"], [90, "disk"], [90.5, "hot"], [100, "hot"]];
    const ramp = v => {
      const i = stops.findIndex(([at]) => at >= v);
      if (i <= 0) return neon[i ? "hot" : "cpu"];
      const [a, from] = stops[i - 1], [b, to] = stops[i];
      return blend(neon[from], neon[to], (v - a) / (b - a));
    };
    out = { dark, neon, ramp, soft: dark ? 1 : .8 };
    resolved.set(colors, out);
    return out;
  }

  function curveOf(row, t, v, max, curve, start) {
    const m = curve === "linear" ? undefined : tangents(t, v, curve);
    let from = 0;
    while (from < t.length - 2 && t[from + 1] <= start) from++;
    const path = t.length > 1 ? new Path2D() : undefined;
    if (path) addCurve(path, row, max, t, v, m, from);
    const at = time => {
      if (time <= t[0]) return v[0];
      let k = from;
      while (k < t.length - 2 && t[k + 1] < time) k++;
      if (t.length < 2) return v[0];
      const u = (time - t[k]) / (t[k + 1] - t[k]);
      return m ? hermite(t[k], v[k], m[k], t[k + 1], v[k + 1], m[k + 1], u) : v[k] + (v[k + 1] - v[k]) * u;
    };
    return { path, at };
  }

  /** The run that reaches t=0, or nothing when the latest reading is missing. */
  function frontier(history, row, points, value, max, curve) {
    const run = runs(history, points, value).at(-1);
    if (!run || run.t.at(-1) < 1) return;
    const v = run.v.at(-1);
    return { ...curveOf(row, run.t, run.v, max, curve, TAIL), v, x: row.x + row.dx, y: row.y + row.dy - row.height * v / max };
  }

  /**
   * x is a pure function of time, so one horizontal gradient carries both the
   * alpha ramp into t=0 and the threshold colour of the curve at that moment.
   */
  function sweep(ctx, live, row, start, samples, colorAt, alphaAt) {
    const g = ctx.createLinearGradient(row.x + row.dx * start, 0, row.x + row.dx, 0);
    for (let i = 0; i <= samples; i++) {
      const u = i / samples;
      g.addColorStop(u, rgba(colorAt(clamp(live.at(start + (1 - start) * u), 0, 100)), alphaAt(u)));
    }
    return g;
  }

  function strokes(ctx, path, style, passes) {
    const alpha = ctx.globalAlpha;
    ctx.strokeStyle = style;
    for (const [width, a] of passes) {
      ctx.globalAlpha = alpha * Math.min(1, a);
      ctx.lineWidth = width;
      ctx.stroke(path);
    }
    ctx.globalAlpha = alpha;
  }

  /** Narrowing strokes whose alphas accumulate into a smooth falloff, without contour steps. */
  const falloff = (width, a) => [[1, .035], [.86, .045], [.72, .055], [.59, .07], [.47, .09], [.36, .12], [.26, .17]]
    .map(([part, alpha]) => [width * part, alpha * a]);

  function softTail(ctx, live, row, colorAt, width, k, lit) {
    if (!live.path) return;
    strokes(ctx, live.path, sweep(ctx, live, row, TAIL, 20, colorAt, ease), falloff(width, k * lit.soft));
  }

  /** Saturated core, then a thin hot centre over the last few seconds (dark only). */
  function crispTail(ctx, live, row, colorAt, width, k, lit) {
    if (!live.path) return;
    strokes(ctx, live.path, sweep(ctx, live, row, TAIL, 20, colorAt, ease), [[width, 1]]);
    if (lit.dark) {
      const hot = v => blend(colorAt(v), [255, 255, 255], .72);
      strokes(ctx, live.path, sweep(ctx, live, row, .92, 8, hot, ease), [[width * .42, .5 + .3 * k]]);
    }
  }

  function bloom(ctx, x, y, radius, c, alpha, lit) {
    const g = ctx.createRadialGradient(x, y, 0, x, y, radius), a = Math.min(.95, alpha * lit.soft);
    g.addColorStop(0, rgba(c, a));
    g.addColorStop(.3, rgba(c, a * .52));
    g.addColorStop(.62, rgba(c, a * .16));
    g.addColorStop(1, rgba(c, 0));
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.arc(x, y, radius, 0, 2 * Math.PI);
    ctx.fill();
  }

  function hotDot(ctx, x, y, r, c, lit) {
    ctx.fillStyle = rgba(c, 1);
    ctx.beginPath();
    ctx.arc(x, y, r, 0, 2 * Math.PI);
    ctx.fill();
    ctx.fillStyle = rgba(blend(c, [255, 255, 255], lit.dark ? .85 : .35), 1);
    ctx.beginPath();
    ctx.arc(x, y, r * (lit.dark ? .58 : .4), 0, 2 * Math.PI);
    ctx.fill();
  }

  function lines(s, history, metric, mini, cfg) {
    const { w, h, ctx, colors } = s;
    if (metric === "gpu") return;
    const dual = metric === "network" || metric === "disk";
    const points = history.live.map(p => ({
      ts: p.ts, gap: p.gap,
      a: metric === "network" ? megabits(p.rx) : metric === "disk" ? mb(p.read) : metric === "ram" ? p.mem_pct : p.cpu_pct,
      b: metric === "network" ? megabits(p.tx) : mb(p.write),
    }));
    if (mini && dual) for (const p of points) p.a = sum(p.a, p.b);
    let peak = 0;
    for (const p of points) peak = Math.max(peak, p.a ?? 0, dual && !mini ? p.b ?? 0 : 0);
    const max = mini ? Math.max(peak, 1) * 1.08 : dual ? Math.max(1, Math.ceil(peak / 8)) * 8 : 100;
    const tips = cfg.tip !== "off", neon = isNeon(cfg);
    // The mini bloom radius equals the inset, so it can never reach the canvas edge.
    const inset = mini && neon ? MINI_BLOOM : mini && tips ? 3 : 1;
    const x = mini ? 1 : 35, end = w - (mini ? inset : 20);
    const top = mini ? Math.max(2, inset) : 16, base = h - (mini ? inset : 24);
    const row = { x, y: base, dx: end - x, dy: 0, height: base - top };
    if (!mini) {
      for (let i = 0; i <= 4; i++) {
        const y = base - row.height * i / 4;
        line(s, x, y, end, y);
        label(s, String(max * i / 4), x - 7, y, "right", colors.ink, 27);
      }
      for (let i = 0; i <= 6; i++) {
        const px = x + row.dx * i / 6;
        line(s, px, top, px, base);
        if (i % 2 === 0) label(s, ageLabel(WINDOW_MS * (6 - i) / 6), px, base + 13, "center", colors.ink, i === 6 ? 39 : 68);
      }
    }
    const series = [["a", colors[metric], metric]];
    if (dual && !mini) series.push(["b", colors.cpu, "cpu"]);
    for (const [field, color] of series) {
      const wash = ctx.createLinearGradient(0, top, 0, base);
      wash.addColorStop(0, tint(color, 33));
      wash.addColorStop(1, tint(color, 2));
      ctx.globalAlpha = neon ? .72 : 1;
      trace(ctx, history, row, points, p => p[field], max, color, wash, mini ? 1.25 : 1.8, 0, cfg.curve);
      ctx.globalAlpha = 1;
    }
    if (!tips) return;
    if (neon) {
      const lit = resolve(colors), k = GLOW[cfg.glow];
      for (const [field, , key] of series) {
        const live = frontier(history, row, points, p => p[field], max, cfg.curve);
        if (!live) continue;
        const c = () => lit.neon[key];
        softTail(ctx, live, row, c, mini ? 4.6 : 11, k, lit);
        bloom(ctx, live.x, live.y, mini ? MINI_BLOOM : 11, c(), .6 * k, lit);
        crispTail(ctx, live, row, c, mini ? 1.6 : 2.2, k, lit);
        hotDot(ctx, live.x, live.y, mini ? 1.6 : 3, c(), lit);
      }
      return;
    }
    for (const [field, color] of series) {
      const v = points.at(-1)?.[field] ?? null;
      if (v !== null) dot(s, end, base - row.height * v / max, mini ? 1.8 : 3, mini ? 1 : 1.6, color, true);
    }
  }

  // ---- iso-cpu.ts -----------------------------------------------------------

  const color = (c, v) => v === null ? c.ink : v > 90 ? c.hot : v > 70 ? c.disk : v > 40 ? c.network : c.cpu;

  function retained(history, sel) {
    if (sel && sel.core < count(history) && history.live.some(p => p.ts === sel.ts)) return sel;
  }

  function movePin(history, key, active) {
    const n = count(history);
    if (!n || key === "Escape") return;
    const last = history.live.length - 1;
    const from = active ? history.live.findIndex(p => p.ts === active.ts) : last;
    const index = clamp((from < 0 ? last : from) + Number(key === "ArrowRight") - Number(key === "ArrowLeft"), 0, last);
    const core = clamp((active?.core ?? 0) + Number(key === "ArrowUp") - Number(key === "ArrowDown"), 0, n - 1);
    return { core, ts: history.live[index].ts };
  }

  function coreRows(w, h, history, mode) {
    const n = count(history);
    if (mode === "grid") {
      const area = w - 8 - 63;
      const cols = n <= 16 ? Math.min(n, 4) : n <= 32 ? 8 : Math.ceil(Math.sqrt(n * area / (h * 1.5)));
      const cw = area / cols, ch = (h - 6) / Math.ceil(n / cols);
      return Array.from({ length: n }, (_, i) => {
        const top = 3 + ch * Math.floor(i / cols);
        const dense = ch < 27 || cw < 24;
        return {
          x: 7 + cw * (i % cols), y: top + ch - (dense ? 2 : 5), top,
          dx: Math.max(1, cw - (dense ? 3 : 8)), dy: 0, height: Math.max(1, ch - (dense ? 4 : 21)),
        };
      });
    }
    const depthX = w * .245, depthY = (h - 40) * .45;
    const dx = w - depthX - 84, dy = Math.max(22, (h - 40) * .15);
    const height = h - 40 - depthY - dy;
    return Array.from({ length: n }, (_, i) => {
      const t = i / Math.max(1, n - 1);
      return { x: 40 + depthX * t, y: h - 24 - dy - depthY * t, dx, dy, height };
    });
  }

  function hit(history, rows, px, py) {
    let found, closest = Infinity;
    for (const [core, row] of rows.entries()) {
      if (px < row.x - 4 || px > row.x + row.dx + 5) continue;
      if (row.top !== undefined && (py < row.top || py > row.y + 4)) continue;
      let distance = Infinity, nearest;
      for (const point of history.live) {
        const d = Math.abs(px - row.x - history.x(point.ts, row.dx));
        if (d < distance) { nearest = point; distance = d; }
      }
      if (!nearest || distance > Math.max(6, row.dx * .05)) continue;
      const v = nearest.core_pct[core];
      if (v == null) continue;
      const base = row.y + history.x(nearest.ts, row.dy);
      const y = base - row.height * v / 100;
      if (row.top === undefined && (py > base + 10 || py < y - 16)) continue;
      const d = Math.hypot(distance, py - y);
      if (d < closest) { closest = d; found = { core, ts: nearest.ts }; }
    }
    return found;
  }

  function grid(s, rows, history) {
    const { ctx, colors, w, h } = s;
    const total = history.aggregate.at(-1)?.cpu_pct ?? null;
    const center = w - 32, base = h - 24, bar = base - 41;
    ctx.fillStyle = colors.grid;
    ctx.fillRect(center - 6, 41, 12, bar);
    if (total !== null) {
      ctx.fillStyle = color(colors, total);
      ctx.fillRect(center - 6, base, 12, -bar * total / 100);
    }
    label(s, rounded(total), center, h - 12, "center", color(colors, total));
    const latest = history.live.at(-1);
    rows.forEach(({ x, top, y, dx }, i) => {
      const v = latest.core_pct[i] ?? null;
      const dense = y - top < 22 || dx < 16;
      ctx.fillStyle = colors.wash;
      ctx.beginPath();
      ctx.roundRect(x - 1, top, dx + (dense ? 2 : 4), y - top + (dense ? 1 : 2), dense ? 2 : 5);
      ctx.fill();
      if (!dense) {
        label(s, pad(i + 1), x + 3, top + 9);
        if (dx >= 48) label(s, rounded(v), x + dx - 1, top + 9, "right", color(colors, v));
      }
    });
  }

  function axes(s, rows, active, cfg) {
    if (!rows.length) return;
    const first = rows[0], back = rows.at(-1);
    const { x, y, dx, dy, height } = first;
    for (const value of [0, 50, 100]) {
      const offset = value * height / 100;
      label(s, value + "%", 32, y - offset, "right");
      line(s, x, y - offset, back.x, back.y - offset);
      line(s, back.x, back.y - offset, back.x + dx, back.y + dy - offset);
    }
    line(s, x, y, x, y - height);
    line(s, back.x, back.y, back.x, back.y - height);
    const moved = cfg.label === "new";
    const stride = dx < 230 ? 6 : 3;
    for (let i = 0; i <= 12; i++) {
      const time = dx * i / 12, slope = dy * i / 12;
      line(s, x + time, y + slope, back.x + time, back.y + slope);
      if (i % stride === 0) {
        // The moved C01 label needs the space right of the front corner.
        const now = moved && i === 12;
        label(s, ageLabel(WINDOW_MS * (12 - i) / 12), x + time + (now ? 3 : 0), y + slope + 13,
          now ? "right" : "center", s.colors.ink, dx * stride / 12 - 3);
      }
    }
    const step = Math.max(1, Math.ceil(rows.length / (y - back.y < 56 ? 2 : 4)));
    const selected = active && rows[active.core];
    rows.forEach((r, i) => {
      if (i % Math.ceil(rows.length / 32) === 0) line(s, r.x, r.y, r.x + dx, r.y + dy);
      const show = i === 0 || i === rows.length - 1 || (i + 1) % step === 0;
      if (r === selected || (show && (!selected || Math.abs(r.y - selected.y) > 11))) {
        const ink = r === selected ? s.colors.network : s.colors.ink;
        const ex = r.x + dx, ey = r.y + dy;
        // Every ridge is above the t=0 floor edge, so below it is always free.
        if (moved) line(s, ex + 2.5, ey + 2, ex + 6, ey + 5, ink);
        label(s, "C" + pad(i + 1), ex + (moved ? 8 : 9), ey + (moved ? 9 : 0), "left", ink, 34);
      }
    });
  }

  let scratch, glowCanvas;
  function layer(s) {
    scratch ??= document.createElement("canvas");
    return surface(scratch, s.w, s.h, s.scale, s.colors);
  }
  function glowLayer(s) {
    glowCanvas ??= document.createElement("canvas");
    return surface(glowCanvas, s.w, s.h, s.scale, s.colors).ctx;
  }

  function ridge(s, history, row, i, n, active, cfg, maskLayer) {
    const { colors } = s;
    const { x, y, dx, dy, height } = row;
    const iso = dy !== 0;
    const selected = i === active?.core;
    const slope = dy / dx;
    const gradient = () => s.ctx.createLinearGradient(x, y, x + height * slope, y - height);
    const stroke = gradient();
    const area = iso ? cfg.fill : BEFORE.fill;
    const fill = area || selected ? gradient() : undefined;
    const stops = [
      [0, colors.cpu], [.36, colors.cpu], [.67, colors.network], [.70, colors.network],
      [.705, colors.disk], [.90, colors.disk], [.905, colors.hot], [1, colors.hot],
    ];
    for (const [at, c] of stops) {
      const offset = at / (1 + slope ** 2);
      stroke.addColorStop(offset, c);
      fill?.addColorStop(offset, tint(c, at === 0 ? 3 : selected ? 58 : n > 8 ? area : area * 1.75));
    }
    const depth = iso && cfg.depth && !selected ? 1 - .58 * i / Math.max(1, n - 1) : 1;
    const calm = !iso && isNeon(cfg) && !selected ? .72 : 1;
    const alpha = (selected || !active ? 1 : .28) * depth * calm;
    const paint = ctx => trace(ctx, history, row, history.live, p => p.core_pct[i] ?? null, 100, stroke, fill,
      selected ? 2.5 : n > 8 ? 1.1 : 1.6, selected ? .25 : .105, cfg.curve, iso && cfg.casing ? colors.plot : undefined);

    if (!maskLayer) {
      s.ctx.globalAlpha = alpha;
      paint(s.ctx);
      s.ctx.globalAlpha = 1;
      return;
    }
    // Inside one ridge x is a pure function of time, so a horizontal alpha
    // gradient is an exact time mask. One shared layer, one drawImage per core.
    const { ctx } = maskLayer, { scale } = s;
    const neon = isNeon(cfg);
    const old = selected ? 1 : (neon ? HISTORY[cfg.tip] : 1) * (cfg.recency ? neon ? .72 : .55 : 1);
    const mask = ctx.createLinearGradient(x, 0, x + dx, 0);
    mask.addColorStop(0, `rgb(0 0 0 / ${cfg.fade ? 0 : old})`);
    if (cfg.fade) mask.addColorStop(.03, `rgb(0 0 0 / ${old * .1})`);
    mask.addColorStop(.115, `rgb(0 0 0 / ${old})`);
    mask.addColorStop(neon ? .78 : .72, `rgb(0 0 0 / ${old})`);
    mask.addColorStop(neon ? 1 : .78, `rgb(0 0 0 / ${cfg.tip === "ribbon" && !selected ? .72 : 1})`);
    ctx.clearRect(0, 0, s.w, s.h);
    paint(ctx);
    ctx.globalCompositeOperation = "destination-in";
    ctx.fillStyle = mask;
    ctx.fillRect(0, 0, s.w, s.h);
    ctx.globalCompositeOperation = "source-over";
    const left = Math.max(0, Math.floor((x - 5) * scale)), top = Math.max(0, Math.floor((y - height * 1.3 - 5) * scale));
    const right = Math.min(scratch.width, Math.ceil((x + dx + 5) * scale));
    const bottom = Math.min(scratch.height, Math.ceil((y + dy + height * .3 + 5) * scale));
    s.ctx.globalAlpha = alpha;
    s.ctx.drawImage(scratch, left, top, right - left, bottom - top,
      left / scale, top / scale, (right - left) / scale, (bottom - top) / scale);
    s.ctx.globalAlpha = 1;
  }

  /** Latest valid readings, highest first. */
  function ranking(history) {
    const latest = history.live.at(-1);
    return (latest?.core_pct ?? []).map((v, core) => ({ core, v })).filter(e => e.v !== null)
      .sort((a, b) => b.v - a.v || a.core - b.core);
  }

  /** Dot size follows the distance between neighbouring t=0 points. */
  function density(rows) {
    if (rows.length < 2) return { gap: Infinity, level: "full", r: 2.8, ring: 1.5, stem: .42 };
    const a = rows[0], b = rows.at(-1);
    const gap = Math.hypot(b.x - a.x, b.y - a.y) / (rows.length - 1);
    if (gap >= 6) return { gap, level: "full", r: Math.min(2.8, gap * .32), ring: 1.5, stem: .42 };
    if (gap >= 3) return { gap, level: "reduced", r: 1.6, ring: .8, stem: .24 };
    return { gap, level: "minimal", r: 1.1, ring: 0, stem: 0 };
  }

  /** 0%, 50% and 100% of the t=0 plane, front core to rear core. */
  function guides(s, rows, strength) {
    const first = rows[0], back = rows.at(-1);
    const x0 = first.x + first.dx, y0 = first.y + first.dy, x1 = back.x + back.dx, y1 = back.y + back.dy;
    for (const [value, alpha] of [[0, .5], [50, .34], [100, .5]]) {
      const offset = first.height * value / 100;
      s.ctx.globalAlpha = alpha * strength;
      line(s, x0, y0 - offset, x1, y1 - offset, s.colors.ink);
      s.ctx.globalAlpha = 1;
      if (value) label(s, String(value), x1 + 7, y1 - offset, "left");
    }
  }

  /** Glow size and strength per core: 1 from 9px between end points, down to .28. */
  const room = rows => clamp(density(rows).gap / 9, .28, 1);

  function neonCPU(s, history, rows, active, cfg) {
    const { ctx, colors } = s, lit = resolve(colors), { ramp } = lit;
    const k = GLOW[cfg.glow], wide = .85 + .15 * k, space = room(rows), { level } = density(rows);
    const ranked = ranking(history);
    const top = new Set(ranked.slice(0, 3).filter(e => e.v > 70).map(e => e.core));
    const items = ranked.map(({ core, v }) => {
      const row = rows[core];
      const strong = active ? core === active.core : top.has(core);
      return {
        core, v, row, strong, x: row.x + row.dx, base: row.y + row.dy, y: row.y + row.dy - row.height * v / 100,
        size: strong ? 1 : space, dim: active && !strong ? .2 : 1,
        live: cfg.tip === "ribbon" && !(active && strong) ? undefined
          : frontier(history, row, history.live, p => p.core_pct[core], 100, cfg.curve),
      };
    }).sort((a, b) => a.strong - b.strong || b.core - a.core);
    if (cfg.guides) guides(s, rows, .6);

    // All soft light goes to one layer with source-over, where it can only
    // converge to the saturated hue. It then lands on the chart once: additive
    // while cores are apart, shifting to plain blending as they get dense, so
    // red light over the blue fills of 64 busy cores stays red, not white.
    const g = glowLayer(s);
    const first = rows[0], back = rows.at(-1);
    if (cfg.tip === "beam") {
      const pitch = rows.length > 1 ? (back.x - first.x) / (rows.length - 1) : 9;
      for (const { x, y, base, v, strong, size, dim } of items) {
        if (base - y < .5) continue;
        const c = ramp(v), beam = g.createLinearGradient(0, y, 0, base);
        const width = (strong ? Math.max(5, Math.min(7, pitch * .8)) : clamp(pitch * .72, 1.4, 7)) * wide;
        for (const [at, a] of [[0, 1], [.35, .7], [.7, .32], [1, 0]]) beam.addColorStop(at, rgba(c, a));
        g.fillStyle = beam;
        for (const [part, a] of [[1, .2], [.56, .34], [.24, .6]]) {
          const w = Math.max(1, width * part);
          g.globalAlpha = Math.min(1, a * k * lit.soft * (.4 + .6 * size)) * dim;
          g.fillRect(x - w / 2, y, w, base - y);
        }
      }
    }

    let ribbons = [];
    if (cfg.tip === "ribbon" && rows.length > 1) {
      // Same curve maths, with the core index as the horizontal axis.
      const edge = { x: first.x + first.dx, y: first.y + first.dy, dx: back.x - first.x, dy: back.y - first.y, height: first.height };
      const latest = history.live.at(-1), parts = [];
      let part;
      rows.forEach((_, i) => {
        const v = latest.core_pct[i] ?? null;
        if (v === null) { part = undefined; return; }
        if (!part) parts.push(part = { t: [], v: [] });
        part.t.push(i / (rows.length - 1));
        part.v.push(v);
      });
      const samples = Math.min(192, (rows.length - 1) * 6);
      const dim = active ? .3 : 1, slope = edge.dy / edge.dx;
      const curtain = g.createLinearGradient(edge.x, edge.y, edge.x + edge.height * slope, edge.y - edge.height);
      for (const v of [0, 20, 36, 67, 71, 90, 91, 100]) curtain.addColorStop(v / 100 / (1 + slope ** 2), rgba(ramp(v), v / 100 * .34));
      ribbons = parts.filter(p => p.t.length > 1).map(({ t, v }) => {
        const live = curveOf(edge, t, v, 100, cfg.curve, 0);
        const area = new Path2D(live.path);
        area.lineTo(edge.x + edge.dx * t.at(-1), edge.y + edge.dy * t.at(-1));
        area.lineTo(edge.x + edge.dx * t[0], edge.y + edge.dy * t[0]);
        area.closePath();
        g.globalAlpha = Math.min(1, k * lit.soft) * dim;
        g.fillStyle = curtain;
        g.fill(area);
        g.globalAlpha = dim;
        strokes(g, live.path, sweep(g, live, edge, 0, samples, ramp, () => 1),
          falloff(12 * wide, 1.1 * k * lit.soft));
        return { live, edge, samples, dim };
      });
    }

    for (const { live, row, x, y, v, strong, size, dim } of items) {
      g.globalAlpha = dim;
      if (live) softTail(g, live, row, ramp, (3.4 + 6.6 * size) * wide, k * (.4 + .6 * size), lit);
      bloom(g, x, y, (strong ? 11 : 3.5 + 5.5 * size) * wide, ramp(v), .62 * k * (.4 + .6 * size), lit);
    }
    const additive = lit.dark ? clamp((space - .28) / .4, 0, 1) : 0;
    for (const [mode, alpha] of [["source-over", 1 - additive], ["lighter", additive]]) {
      if (!alpha) continue;
      ctx.globalCompositeOperation = mode;
      ctx.globalAlpha = alpha;
      ctx.drawImage(glowCanvas, 0, 0, glowCanvas.width / s.scale, glowCanvas.height / s.scale);
    }
    ctx.globalCompositeOperation = "source-over";
    ctx.globalAlpha = 1;

    // Crisp light on top, rear to front, hottest cores last.
    for (const { live, row, size, dim } of items) {
      if (!live) continue;
      ctx.globalAlpha = dim;
      crispTail(ctx, live, row, ramp, 1.1 + .7 * size, k, lit);
    }
    for (const { live, edge, samples, dim } of ribbons) {
      ctx.globalAlpha = dim;
      strokes(ctx, live.path, sweep(ctx, live, edge, 0, samples, ramp, () => 1), [[1.9, 1]]);
      if (lit.dark) {
        const hot = v => blend(ramp(v), [255, 255, 255], .72);
        strokes(ctx, live.path, sweep(ctx, live, edge, 0, samples, hot, () => 1), [[.8, .5 + .3 * k]]);
      }
    }
    const r = { full: 2.6, reduced: 1.7, minimal: 1.1 }[level];
    for (const { x, y, v, strong, dim } of items) {
      ctx.globalAlpha = active && !strong ? .4 : dim;
      hotDot(ctx, x, y, strong ? 2.9 : r, ramp(v), lit);
    }
    ctx.globalAlpha = 1;
  }

  function tips(s, history, rows, active, cfg) {
    const { ctx, colors } = s;
    const { r, ring, stem } = density(rows);
    const stems = cfg.tip !== "dot";
    if (cfg.tip === "guide") guides(s, rows, 1);
    const ranked = ranking(history);
    const top = new Set(ranked.slice(0, 3).filter(e => e.v > 70).map(e => e.core));
    // Rear to front, but the hottest cores (and the selection) always end on top.
    const order = ranked.sort((a, b) => (a.core === active?.core) - (b.core === active?.core) ||
      top.has(a.core) - top.has(b.core) || b.core - a.core);
    for (const { core, v } of order) {
      const row = rows[core], x = row.x + row.dx, base = row.y + row.dy, y = base - row.height * v / 100;
      const strong = core === active?.core || (!active && top.has(core));
      ctx.globalAlpha = active && core !== active.core ? .3 : 1;
      const c = color(colors, v), alpha = ctx.globalAlpha;
      if (stems && (stem || strong)) {
        ctx.globalAlpha = alpha * (strong ? Math.max(.7, stem) : stem);
        line(s, x, base, x, y, c);
        ctx.globalAlpha = alpha;
      }
      dot(s, x, y, strong ? Math.max(2.3, r) : r, strong ? 1.5 : ring, c);
    }
    ctx.globalAlpha = 1;
  }

  /** Sits in the empty corner above the front-left axis, where no ridge can reach. */
  function badges(s, history, cfg) {
    const { ctx, colors } = s;
    ranking(history).slice(0, cfg.readout === "top3" ? 3 : 1).forEach(({ core, v }, i) => {
      const x = 6, y = 5 + i * 16, c = color(colors, v);
      ctx.fillStyle = tint(c, 17);
      ctx.beginPath();
      ctx.roundRect(x, y, 61, 14, 7);
      ctx.fill();
      label(s, "C" + pad(core + 1), x + 7, y + 7.5, "left", colors.fg);
      label(s, rounded(v), x + 55, y + 7.5, "right", `color-mix(in srgb, ${c} 82%, ${colors.fg})`);
    });
  }

  function drawCPU(s, history, rows, mode, active, pinned, cfg) {
    const iso = mode === "iso", n = rows.length;
    if (iso) axes(s, rows, active, cfg);
    else grid(s, rows, history);
    const maskLayer = iso && (cfg.fade || cfg.recency || isNeon(cfg)) ? layer(s) : undefined;
    for (let i = n - 1; i >= 0; i--) {
      if (i !== active?.core) ridge(s, history, rows[i], i, n, active, cfg, maskLayer);
    }
    if (active) ridge(s, history, rows[active.core], active.core, n, active, cfg, maskLayer);

    // Final pass: nothing drawn above can cover the current values.
    if (iso) {
      if (cfg.tip !== "off" && n) (isNeon(cfg) ? neonCPU : tips)(s, history, rows, active, cfg);
      if (cfg.readout !== "hover") badges(s, history, cfg);
    } else if (cfg.tip !== "off") {
      const latest = history.live.at(-1);
      rows.forEach((row, i) => {
        const v = latest.core_pct[i] ?? null;
        if (v === null || row.y - row.top < 22 || row.dx < 30) return;
        s.ctx.globalAlpha = active && active.core !== i ? .4 : 1;
        if (isNeon(cfg)) {
          const { ctx } = s, lit = resolve(s.colors), k = GLOW[cfg.glow];
          const live = frontier(history, row, history.live, p => p.core_pct[i], 100, cfg.curve);
          softTail(ctx, live, row, lit.ramp, 6, k, lit);
          bloom(ctx, live.x, live.y, 6.5, lit.ramp(v), .6 * k, lit);
          crispTail(ctx, live, row, lit.ramp, 1.6, k, lit);
          hotDot(ctx, live.x, live.y, 1.9, lit.ramp(v), lit);
        } else dot(s, row.x + row.dx, row.y - row.height * v / 100, 1.9, 1, color(s.colors, v), true);
        s.ctx.globalAlpha = 1;
      });
    }
    if (!active) return;

    const { core, ts } = active;
    const row = rows[core];
    const value = history.live.find(p => p.ts === ts)?.core_pct[core] ?? null;
    const x = row.x + history.x(ts, row.dx), base = row.y + history.x(ts, row.dy);
    let y = base;
    if (value !== null) {
      y -= row.height * value / 100;
      line(s, x, y, x, base, s.colors.ink);
      s.ctx.fillStyle = color(s.colors, value);
      s.ctx.beginPath();
      s.ctx.arc(x, y, 3.5, 0, Math.PI * 2);
      s.ctx.fill();
    }
    let peak = null;
    for (const p of history.live) {
      const v = p.core_pct[core];
      if (v != null && (peak === null || v > peak)) peak = v;
    }
    const text = ["코어 " + pad(core + 1), percent(value), "최고 " + rounded(peak), ageLabel(history.age(ts)), pinned ? "고정됨" : ""]
      .filter(Boolean).join(" · ");
    return { x, y, text };
  }

  globalThis.TaskCharts = {
    WINDOW_MS, STEP_MS, BEFORE, History, count, tangents, hermite, runs, overshoot, surface, lines,
    coreRows, hit, movePin, retained, density, isNeon, room, drawCPU, percent, megabits, mb, sum, pad,
  };
})();
