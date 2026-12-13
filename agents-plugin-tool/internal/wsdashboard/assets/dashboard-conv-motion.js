  // WsConvMotion v2. Entry strokes and the thinking cloud share a single
  // canvas, frame budget and visibility gate. Counter-only snapshots retain
  // the turn-token flight when no individual calls were published.
  var WsConvMotion = (function () {
    var STEP_FPS = 15;
    var STEP_DT = 1 / STEP_FPS;
    var SWAY_PERIOD = 1.68;
    var DEFAULT_STALE_MS = 90000; // wslive.StaleAfterBeats (3) * HeartbeatInterval (30s)
    var MONO_FONT = 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace';

    // Modern 3-beat tension curve: Whip -> Hang Peak-Stop -> Snap-Whip!
    var TENSION_KEYS = [
      { t: 0.00, v: 0.00, m: 1.35 },
      { t: 0.41, v: 0.50, m: 0.13 },
      { t: 0.57, v: 0.53, m: 0.16 },
      { t: 1.00, v: 1.00, m: 2.55 }
    ];

    var PALETTES = {
      dark: {
        exec:     { id: "exec",     hex: "#e5b567", rgb: [229, 181, 103], hi: [253, 232, 188], sway: "spark",   swayAmp: 12.2 },
        tickets:  { id: "tickets",  hex: "#7aa2ff", rgb: [122, 162, 255], hi: [210, 220, 246], sway: "classic", swayAmp: 11.5 },
        agent:    { id: "agent",    hex: "#b392f0", rgb: [179, 146, 240], hi: [230, 217, 253], sway: "orbit",   swayAmp: 11.0 },
        git:      { id: "git",      hex: "#5ccfe6", rgb: [92, 207, 230],  hi: [198, 243, 252], sway: "weave",   swayAmp: 11.8 },
        file:     { id: "file",     hex: "#8ea6c8", rgb: [142, 166, 200], hi: [214, 226, 242], sway: "classic", swayAmp: 11.2 },
        thinking: { id: "thinking", hex: "#6d84ad", rgb: [109, 132, 173], hi: [185, 201, 230], sway: "cloud",   swayAmp: 0 },
        ok:       { hex: "#6cc39a", rgb: [108, 195, 154], hi: [200, 242, 220] },
        fail:     { hex: "#f0797e", rgb: [240, 121, 126], hi: [252, 206, 208] },
        popupBg:  "rgba(18, 21, 27, 0.72)"
      },
      light: {
        exec:     { id: "exec",     hex: "#b4690e", rgb: [180, 105, 14],  hi: [242, 198, 124], sway: "spark",   swayAmp: 12.2 },
        tickets:  { id: "tickets",  hex: "#2d5bd1", rgb: [45, 91, 209],   hi: [156, 186, 248], sway: "classic", swayAmp: 11.5 },
        agent:    { id: "agent",    hex: "#7248c7", rgb: [114, 72, 199],  hi: [196, 174, 246], sway: "orbit",   swayAmp: 11.0 },
        git:      { id: "git",      hex: "#0b7c96", rgb: [11, 124, 150],  hi: [130, 214, 232], sway: "weave",   swayAmp: 11.8 },
        file:     { id: "file",     hex: "#4b6484", rgb: [75, 100, 132],  hi: [168, 188, 212], sway: "classic", swayAmp: 11.2 },
        thinking: { id: "thinking", hex: "#4d63b8", rgb: [77, 99, 184],   hi: [170, 184, 238], sway: "cloud",   swayAmp: 0 },
        ok:       { hex: "#1d7348", rgb: [29, 115, 72],   hi: [132, 210, 168] },
        fail:     { hex: "#c0262d", rgb: [192, 38, 45],   hi: [244, 152, 156] },
        popupBg:  "rgba(255, 255, 255, 0.88)"
      }
    };

    function classifyTool(name) {
      var raw = String(name || "").trim().toLowerCase();
      if (!raw) return "file";
      // Strip common MCP prefixes so ws/exec.shell, mcp_ws_exec_shell, exec_shell match uniformly.
      var norm = raw.replace(/^mcp_/, "").replace(/^ws[/.:_]/, "");
      if (/^exec([/.:_]|$)/.test(norm) || /(^|[/.:_ -])(shell|bash|zsh|powershell|terminal|run_command|exec_shell|exec_run|command)($|[/.:_ -])/.test(raw) || raw === "sh") {
        return "exec";
      }
      if (/^(tickets?|whiteboard|todo|agenda|note|route|review|playbook)([/.:_]|$)/.test(norm) || /(^|[/.:_ -])(tickets?|whiteboard)($|[/.:_ -])/.test(raw)) {
        return "tickets";
      }
      if (/^(agent|mailbox|swarm|subagent)([/.:_]|$)/.test(norm) || /(^|[/.:_ -])(subagent|swarm|mailbox|spawn)($|[/.:_ -])/.test(raw)) {
        return "agent";
      }
      if (/^(git|worktree|rationale)([/.:_]|$)/.test(norm) || /^git[/.:_ -]/.test(raw)) {
        return "git";
      }
      return "file";
    }

    function clamp(v, lo, hi) { return v < lo ? lo : v > hi ? hi : v; }
    function lerp(a, b, t) { return a + (b - a) * t; }
    function mixRgb(a, b, t) {
      return [
        Math.round(lerp(a[0], b[0], t)),
        Math.round(lerp(a[1], b[1], t)),
        Math.round(lerp(a[2], b[2], t))
      ];
    }
    function rgba(rgb, a) {
      return "rgba(" + rgb[0] + "," + rgb[1] + "," + rgb[2] + "," + clamp(a, 0, 1).toFixed(3) + ")";
    }

    function evalHermite1D(keys, u) {
      u = clamp(u, 0, 1);
      for (var i = 0; i < keys.length - 1; i++) {
        var a = keys[i], b = keys[i + 1];
        if (u <= b.t || i === keys.length - 2) {
          var h = Math.max(1e-6, b.t - a.t);
          var s = clamp((u - a.t) / h, 0, 1);
          var s2 = s * s, s3 = s2 * s;
          var h00 = 2 * s3 - 3 * s2 + 1;
          var h10 = s3 - 2 * s2 + s;
          var h01 = -2 * s3 + 3 * s2;
          var h11 = s3 - s2;
          return h00 * a.v + h10 * h * a.m + h01 * b.v + h11 * h * b.m;
        }
      }
      return 1;
    }
    function warpTension(u) { return clamp(evalHermite1D(TENSION_KEYS, u), 0, 1); }

    function warpFail(u) {
      u = clamp(u, 0, 1);
      var base = u < 0.72
        ? 0.74 * Math.pow(u / 0.72, 0.92)
        : 0.74 + 0.26 * Math.pow((u - 0.72) / 0.28, 1.55);
      var cough =
        -0.024 * Math.exp(-Math.pow((u - 0.22) / 0.045, 2)) -
        0.028 * Math.exp(-Math.pow((u - 0.56) / 0.055, 2)) -
        0.020 * Math.exp(-Math.pow((u - 0.80) / 0.040, 2));
      return clamp(base + cough, 0, 1);
    }

    function evalHermite2D(segs, s) {
      s = clamp(s, 0, 1);
      var n = segs.length;
      var scaled = s * n;
      var idx = Math.min(n - 1, Math.floor(scaled));
      var u = scaled - idx;
      var seg = segs[idx];
      var u2 = u * u, u3 = u2 * u;
      var h00 = 2 * u3 - 3 * u2 + 1;
      var h10 = u3 - 2 * u2 + u;
      var h01 = -2 * u3 + 3 * u2;
      var h11 = u3 - u2;
      return {
        x: h00 * seg.p0[0] + h10 * seg.m0[0] + h01 * seg.p1[0] + h11 * seg.m1[0],
        y: h00 * seg.p0[1] + h10 * seg.m0[1] + h01 * seg.p1[1] + h11 * seg.m1[1]
      };
    }

    function pickNonRepeating(count, lastKind, rng) {
      var r = typeof rng === "function" ? rng : Math.random;
      var pick = Math.floor(r() * count);
      if (pick === lastKind) pick = (pick + 1 + Math.floor(r() * (count - 1))) % count;
      return pick;
    }

    function buildOkFlightProfile(lastKind, ox, oy, tx, ty, launchVx, launchVy, W, H, rng) {
      var r = typeof rng === "function" ? rng : Math.random;
      function rr(a, b) { return a + r() * (b - a); }
      var kind = pickNonRepeating(5, lastKind, r);
      var dx = tx - ox;
      var spanX = Math.abs(dx) < 60 ? (dx >= 0 ? 110 : -110) : dx;
      var dy = ty - oy;
      var rise = Math.max(46, Math.min(180, Math.abs(dy) || 72));
      var midY = lerp(oy, ty, 0.5);
      var minY = 10, maxY = Math.max(40, (H || 260) - 10);
      var maxX = Math.max(160, (W || 520) - 14);
      var m0x = clamp((launchVx || 70) * 0.42 + (spanX >= 0 ? 45 : -45), -170, 170);
      var m0y = clamp((launchVy || 0) * 0.35 - 16, -65, 45);
      var segs, dur, name;

      if (kind === 0) {
        name = "High Loft Apex Dive";
        dur = rr(0.84, 0.96);
        var apexX = clamp(ox + spanX * rr(0.46, 0.58), 24, maxX);
        var apexY = clamp(Math.min(oy, ty) - rise * rr(0.28, 0.44), minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x + spanX * 0.14, m0y - 34], p1: [apexX, apexY], m1: [spanX * 0.44, -8] },
          { p0: [apexX, apexY], m0: [spanX * 0.44, -8], p1: [tx, ty], m1: [spanX * 0.36, clamp(ty - apexY, -120, 120) * 0.65] }
        ];
      } else if (kind === 1) {
        name = "Under-Scoop Slingshot";
        dur = rr(0.82, 0.94);
        var dipX = clamp(ox + spanX * rr(0.32, 0.44), 24, maxX);
        var dipY = clamp(Math.max(oy, ty) + rr(12, 24), minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x + spanX * 0.12, rr(18, 30)], p1: [dipX, dipY], m1: [spanX * 0.56, -24] },
          { p0: [dipX, dipY], m0: [spanX * 0.56, -24], p1: [tx, ty], m1: [spanX * 0.24, -rise * 0.85] }
        ];
      } else if (kind === 2) {
        name = "Tight Diagonal S-Whip";
        dur = rr(0.84, 0.98);
        var m1x = clamp(ox + spanX * rr(0.36, 0.46), 24, maxX);
        var m1y = clamp(midY - rr(14, 28), minY, maxY);
        var m2x = clamp(ox + spanX * rr(0.64, 0.74), 24, maxX);
        var m2y = clamp(ty + rr(10, 22), minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x + spanX * 0.16, m0y - 24], p1: [m1x, m1y], m1: [spanX * 0.28, rr(-4, 14)] },
          { p0: [m1x, m1y], m0: [spanX * 0.28, rr(-4, 14)], p1: [m2x, m2y], m1: [spanX * 0.34, -22] },
          { p0: [m2x, m2y], m0: [spanX * 0.34, -22], p1: [tx, ty], m1: [spanX * 0.30, -34] }
        ];
      } else if (kind === 3) {
        name = "Sleek Single Ribbon Bank";
        dur = rr(0.76, 0.88);
        var bankX = clamp(ox + spanX * rr(0.50, 0.62), 24, maxX);
        var bankY = clamp(lerp(oy, ty, 0.62) - rr(10, 20), minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x + spanX * 0.24, -18], p1: [bankX, bankY], m1: [spanX * 0.46, -26] },
          { p0: [bankX, bankY], m0: [spanX * 0.46, -26], p1: [tx, ty], m1: [spanX * 0.42, -16] }
        ];
      } else {
        name = "Short Punchy Snap-Dart";
        dur = rr(0.72, 0.82);
        var dartX = clamp(ox + spanX * rr(0.42, 0.54), 24, maxX);
        var dartY = clamp(lerp(oy, ty, 0.48) - rr(8, 16), minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x + spanX * 0.26, -12], p1: [dartX, dartY], m1: [spanX * 0.54, -22] },
          { p0: [dartX, dartY], m0: [spanX * 0.54, -22], p1: [tx, ty], m1: [spanX * 0.50, -18] }
        ];
      }

      return { kind: kind, name: name, segs: segs, dur: dur, origTx: tx, origTy: ty, splatSeed: Math.floor(r() * 1000) };
    }

    function buildFailFlightProfile(lastKind, ox, oy, tx, ty, launchVx, W, H, rng) {
      var r = typeof rng === "function" ? rng : Math.random;
      function rr(a, b) { return a + r() * (b - a); }
      var kind = pickNonRepeating(3, lastKind, r);
      var dx = tx - ox;
      var spanX = Math.abs(dx) < 60 ? (dx >= 0 ? 110 : -110) : dx;
      var minY = 10, maxY = Math.max(40, (H || 260) - 10);
      var maxX = Math.max(160, (W || 520) - 14);
      var m0x = clamp((launchVx || 55) * 0.35 + (spanX >= 0 ? 28 : -28), -120, 120);
      var segs, dur, name;

      if (kind === 0) {
        name = "Frail Sputter Crawl";
        dur = rr(1.12, 1.24);
        var p1x = clamp(ox + spanX * 0.36, 24, maxX), p1y = clamp(lerp(oy, ty, 0.25) + 8, minY, maxY);
        var p2x = clamp(ox + spanX * 0.72, 24, maxX), p2y = clamp(lerp(oy, ty, 0.55) + 12, minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x, 12], p1: [p1x, p1y], m1: [spanX * 0.28, 8] },
          { p0: [p1x, p1y], m0: [spanX * 0.28, 8], p1: [p2x, p2y], m1: [spanX * 0.28, -8] },
          { p0: [p2x, p2y], m0: [spanX * 0.28, -8], p1: [tx, ty], m1: [spanX * 0.18, -32] }
        ];
      } else if (kind === 1) {
        name = "Leaky Sag Limp";
        dur = rr(1.16, 1.28);
        var sagX = clamp(ox + spanX * 0.50, 24, maxX), sagY = clamp(Math.max(oy, ty) + rr(14, 24), minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x, 22], p1: [sagX, sagY], m1: [spanX * 0.40, 2] },
          { p0: [sagX, sagY], m0: [spanX * 0.40, 2], p1: [tx, ty], m1: [spanX * 0.22, -40] }
        ];
      } else {
        name = "Trembling Wobble Limp";
        dur = rr(1.14, 1.26);
        var w1x = clamp(ox + spanX * 0.44, 24, maxX), w1y = clamp(lerp(oy, ty, 0.42) + 8, minY, maxY);
        var w2x = clamp(ox + spanX * 0.76, 24, maxX), w2y = clamp(lerp(oy, ty, 0.66) + 14, minY, maxY);
        segs = [
          { p0: [ox, oy], m0: [m0x + 12, 6], p1: [w1x, w1y], m1: [spanX * 0.30, 12] },
          { p0: [w1x, w1y], m0: [spanX * 0.30, 12], p1: [w2x, w2y], m1: [spanX * 0.24, -10] },
          { p0: [w2x, w2y], m0: [spanX * 0.24, -10], p1: [tx, ty], m1: [spanX * 0.20, -34] }
        ];
      }

      return { kind: kind, name: name, segs: segs, dur: dur, origTx: tx, origTy: ty, splatSeed: Math.floor(r() * 1000) };
    }

    function drawPaintBlob(ctx, x, y, r, angle, stretch, col, hi, alpha, wobbleSeed) {
      if (alpha <= 0.01 || r <= 0.4) return;
      ctx.save();
      ctx.translate(x, y);
      ctx.rotate(angle);
      var rx = r * stretch;
      var ry = r / Math.sqrt(Math.max(0.55, stretch));
      var grad = ctx.createRadialGradient(-rx * 0.24, -ry * 0.24, 0, 0, 0, Math.max(rx, ry) * 1.15);
      grad.addColorStop(0, rgba(hi, alpha * 0.96));
      grad.addColorStop(0.52, rgba(col, alpha * 0.94));
      grad.addColorStop(1, rgba(col, alpha * 0.42));
      ctx.fillStyle = grad;
      ctx.beginPath();
      var steps = 16;
      for (var i = 0; i <= steps; i++) {
        var th = (i / steps) * Math.PI * 2;
        var wob = 1 + 0.08 * Math.sin(th * 3 + wobbleSeed) + 0.05 * Math.cos(th * 5 - wobbleSeed * 1.4);
        var px = Math.cos(th) * rx * wob;
        var py = Math.sin(th) * ry * wob;
        if (i === 0) ctx.moveTo(px, py); else ctx.lineTo(px, py);
      }
      ctx.closePath();
      ctx.fill();
      ctx.beginPath();
      ctx.ellipse(-rx * 0.26, -ry * 0.22, rx * 0.28, ry * 0.20, -0.3, 0, Math.PI * 2);
      ctx.fillStyle = rgba(hi, alpha * 0.62);
      ctx.fill();
      ctx.restore();
    }

    function drawBrushTail(ctx, points, baseWidth, col, hi, alpha, wobbleAmp) {
      if (points.length < 2 || alpha <= 0.01) return;
      var n = points.length;
      var left = [], right = [];
      for (var i = 0; i < n; i++) {
        var frac = i / (n - 1);
        var p = points[i];
        var p0 = points[Math.max(0, i - 1)];
        var p1 = points[Math.min(n - 1, i + 1)];
        var dx = p1.x - p0.x, dy = p1.y - p0.y;
        var len = Math.hypot(dx, dy) || 1;
        var nx = -dy / len, ny = dx / len;
        var w = baseWidth * Math.pow(frac, 0.78) * (1 - 0.16 * Math.sin(frac * Math.PI));
        var wb = wobbleAmp ? Math.sin(i * 1.7 + p.x * 0.12) * wobbleAmp : 0;
        left.push({ x: p.x + nx * (w + wb), y: p.y + ny * (w + wb) });
        right.push({ x: p.x - nx * (w - wb), y: p.y - ny * (w - wb) });
      }
      var head = points[n - 1], tail = points[0];
      var grad = ctx.createLinearGradient(tail.x, tail.y, head.x, head.y);
      grad.addColorStop(0, rgba(col, 0.02 * alpha));
      grad.addColorStop(0.55, rgba(col, 0.54 * alpha));
      grad.addColorStop(1, rgba(hi, 0.88 * alpha));
      ctx.save();
      ctx.beginPath();
      ctx.moveTo(left[0].x, left[0].y);
      for (var j = 1; j < n; j++) ctx.lineTo(left[j].x, left[j].y);
      for (var k = n - 1; k >= 0; k--) ctx.lineTo(right[k].x, right[k].y);
      ctx.closePath();
      ctx.fillStyle = grad;
      ctx.fill();
      ctx.restore();
    }

    function drawSplat(ctx, x, y, radius, alpha, seed, col, hi) {
      if (alpha <= 0.01 || radius <= 0.5) return;
      ctx.save();
      ctx.translate(x, y);
      ctx.beginPath();
      var lobes = 9, steps = 42;
      for (var i = 0; i <= steps; i++) {
        var th = (i / steps) * Math.PI * 2;
        var wave = 1 +
          0.26 * Math.sin(th * lobes + seed) +
          0.16 * Math.cos(th * 4 - seed * 1.3) +
          0.10 * Math.sin(th * 13 + seed * 0.7);
        var rr = radius * Math.max(0.45, wave);
        var px = Math.cos(th) * rr, py = Math.sin(th) * rr;
        if (i === 0) ctx.moveTo(px, py); else ctx.lineTo(px, py);
      }
      ctx.closePath();
      var grad = ctx.createRadialGradient(-radius * 0.2, -radius * 0.2, 0, 0, 0, radius * 1.35);
      grad.addColorStop(0, rgba(hi, alpha * 0.90));
      grad.addColorStop(0.55, rgba(col, alpha * 0.86));
      grad.addColorStop(1, rgba(col, alpha * 0.36));
      ctx.fillStyle = grad;
      ctx.fill();
      ctx.restore();
    }

    function drawThinkingCloud(ctx, x, y, tq, scale, alpha, pal) {
      if (alpha <= 0.01 || scale <= 0.05) return;
      var col = pal.thinking.rgb;
      var hi = pal.thinking.hi;
      var breath = 1 + 0.14 * Math.sin(tq * 2.1);
      var rOuter = 13.5 * breath * scale;
      var rMid = 8.8 * (1 + 0.10 * Math.cos(tq * 2.6 + 0.7)) * scale;
      var rCore = 4.8 * (1 + 0.08 * Math.sin(tq * 3.1 + 1.3)) * scale;

      var halo = ctx.createRadialGradient(x, y, 0, x, y, rOuter * 1.45);
      halo.addColorStop(0, rgba(hi, 0.24 * alpha));
      halo.addColorStop(0.55, rgba(col, 0.18 * alpha));
      halo.addColorStop(1, rgba(col, 0));
      ctx.fillStyle = halo;
      ctx.beginPath();
      ctx.arc(x, y, rOuter * 1.45, 0, Math.PI * 2);
      ctx.fill();

      drawPaintBlob(ctx, x + Math.sin(tq * 1.5) * 1.6 * scale, y + Math.cos(tq * 1.3) * 1.0 * scale, rMid, tq * 0.35, 1.08, col, hi, 0.54 * alpha, tq * 1.6);
      drawPaintBlob(ctx, x - Math.cos(tq * 1.9) * 1.0 * scale, y + Math.sin(tq * 1.7) * 0.8 * scale, rCore, -tq * 0.42, 1.04, col, hi, 0.88 * alpha, tq * 2.4 + 2.1);
    }

    // Extensible motion registry: all #r-convlive live states share one canvas
    // host and register their step/draw handlers here (future permwait /
    // compacting states plug in without rewriting the loop).
    var MOTION_REGISTRY = {
      _handlers: Object.create(null),
      register: function (phase, handler) {
        if (!phase || !handler) return;
        this._handlers[phase] = handler;
      },
      get: function (phase) {
        return this._handlers[phase] || null;
      },
      list: function () {
        return Object.keys(this._handlers);
      }
    };

    MOTION_REGISTRY.register("thinking", {
      fps: STEP_FPS,
      category: function () { return "thinking"; },
      step: function (st, dt, pal) {
        var tq = Math.floor(st.runnerT * STEP_FPS) / STEP_FPS;
        var stepIdx = Math.floor(st.runnerT * STEP_FPS);
        if (stepIdx !== st.lastStepFrame) {
          st.lastStepFrame = stepIdx;
          if (stepIdx % 4 === 0 && st.motes.length < 10) {
            var ang = st.rng() * Math.PI * 2;
            st.motes.push({
              x: st.anchorX + Math.cos(ang) * (4 + st.rng() * 6),
              y: st.anchorY + Math.sin(ang) * (2.5 + st.rng() * 3.5),
              vx: Math.cos(ang) * (4 + st.rng() * 6),
              vy: -6 - st.rng() * 8,
              r: 1.2 + st.rng() * 1.1,
              age: 0,
              life: 0.72 + st.rng() * 0.38,
              col: st.rng() > 0.45 ? pal.thinking.hi : pal.thinking.rgb
            });
          }
        }
        return tq;
      },
      draw: function (ctx, st, pal) {
        var tq = Math.floor(st.runnerT * STEP_FPS) / STEP_FPS;
        drawThinkingCloud(ctx, st.anchorX, st.anchorY, tq, 1, 1, pal);
      }
    });

    MOTION_REGISTRY.register("tool", {
      fps: STEP_FPS,
      category: function (toolName) { return classifyTool(toolName); },
      step: function (st, dt, pal) {
        var cat = pal[st.catId] || pal.file;
        var amp = cat.swayAmp || 13.5;
        var omega = (2 * Math.PI) / SWAY_PERIOD;
        var stepIdx = Math.floor(st.runnerT * STEP_FPS);
        if (stepIdx !== st.lastStepFrame) {
          st.lastStepFrame = stepIdx;
          var tq = stepIdx / STEP_FPS;
          var rx = st.anchorX + amp * Math.sin(omega * tq);
          var ry = st.anchorY + 2.0 * (1 - Math.cos(2 * omega * tq));
          st.swayTrail.push({ x: rx, y: ry });
          if (st.swayTrail.length > 10) st.swayTrail.shift();

          if (cat.sway === "weave") {
            var wx = st.anchorX + amp * 0.85 * Math.sin(omega * tq - 0.55);
            var wy = st.anchorY - 3.0 * Math.sin(2 * omega * tq);
            st.swayWeave.push({ x: wx, y: wy });
            if (st.swayWeave.length > 9) st.swayWeave.shift();
          } else {
            st.swayWeave.length = 0;
          }

          if (cat.sway === "spark" && stepIdx % 3 === 0 && st.drops.length < 24) {
            var spAng = (st.rng() - 0.5) * 2.4 - Math.PI * 0.5;
            st.drops.push({
              x: rx, y: ry,
              vx: Math.cos(spAng) * (18 + st.rng() * 24),
              vy: Math.sin(spAng) * (14 + st.rng() * 22),
              r: 1.2 + st.rng() * 0.8,
              col: st.rng() > 0.4 ? cat.hi : cat.rgb,
              grav: 42, age: 0, life: 0.24 + st.rng() * 0.14
            });
          }
        }
      },
      draw: function (ctx, st, pal) {
        var cat = pal[st.catId] || pal.file;
        var amp = cat.swayAmp || 13.5;
        var omega = (2 * Math.PI) / SWAY_PERIOD;
        var tq = Math.floor(st.runnerT * STEP_FPS) / STEP_FPS;
        var rx = st.anchorX + amp * Math.sin(omega * tq);
        var ry = st.anchorY + 2.0 * (1 - Math.cos(2 * omega * tq));
        var vx = amp * omega * Math.cos(omega * tq);
        var vy = 4.0 * omega * Math.sin(2 * omega * tq);
        var ang = Math.atan2(vy, vx);
        var spd = Math.hypot(vx, vy);

        var popScale = 1.0;
        if (st.popIn) {
          var p = st.popIn;
          if (p.cloudCondense && p.t < 0.14) {
            var cu = p.t / 0.14;
            drawThinkingCloud(ctx, st.anchorX, st.anchorY, tq, 1 - 0.72 * cu, 1 - cu, pal);
          }
          var pt = p.cloudCondense ? Math.max(0, p.t - 0.08) : p.t;
          var pu = clamp(pt / p.dur, 0, 1);
          // Spring pop-in: 0 -> ~1.27 -> 0.94 -> 1.0
          popScale = pu >= 1 ? 1.0 : (1 - Math.exp(-9.5 * pu) * Math.cos(9.8 * pu) + 0.34 * Math.sin(Math.PI * pu) * Math.exp(-2.8 * pu));
          if (pu > 0 && pu < 1) {
            ctx.save();
            ctx.beginPath();
            ctx.arc(rx, ry, 5 + 14 * pu, 0, Math.PI * 2);
            ctx.strokeStyle = rgba(cat.rgb, (1 - pu) * 0.55);
            ctx.lineWidth = Math.max(0.7, 2.0 * (1 - pu));
            ctx.stroke();
            ctx.restore();
          }
        }

        if (cat.sway === "weave" && st.swayWeave.length >= 2) {
          drawBrushTail(ctx, st.swayWeave, 2.4 * popScale, cat.rgb, cat.hi, 0.55, 0.25);
        }
        if (st.swayTrail.length >= 2) {
          drawBrushTail(ctx, st.swayTrail, 3.6 * popScale, cat.rgb, cat.hi, 0.78, 0.2);
        }
        drawPaintBlob(ctx, rx, ry, 5.4 * popScale, ang, 1 + clamp(spd / 220, 0, 0.28), cat.rgb, cat.hi, 0.95, tq * 5.0);

        if (cat.sway === "orbit") {
          var oa = tq * 5.2;
          var ox2 = rx + Math.cos(oa) * 10.5 * popScale;
          var oy2 = ry + Math.sin(oa) * 5.2 * popScale;
          drawPaintBlob(ctx, ox2, oy2, 2.5 * popScale, oa, 1.12, cat.hi, cat.hi, 0.85, tq * 3.0);
        }
      }
    });

    // Each arrival has one target. Sample a tapered brush along the current
    // curve so scroll can move the entire tail and landing together.
    var sumi = {
      wb:    { rgb: [100,123,163], hi: [185,201,230], dur: 1.15, width: 14, wave: 7.5 },
      user:  { rgb: [109,132,173], hi: [182,200,232], dur: .68, width: 6.5, wave: 3.5 },
      lead:  { rgb: [122,134,156], hi: [204,212,224], dur: .68, width: 6.5, wave: 3.5 },
      spawn: { rgb: [124,137,166], hi: [193,202,219], dur: 1.48 },
      mail:  { rgb: [91,110,130], hi: [143,159,179], dur: .62, width: 2.6, wave: 2 },
      tool:  { rgb: [111,117,128], hi: [164,173,188], dur: 1.39 }
    };

    function paintSweep(ctx, a, ink) {
      var wb = a.kind === "wb", mail = ink === sumi.mail;
      var u = Math.min(1, a.t / (wb ? 1.05 : ink.dur));
      var fade = Math.min(1, u / .18) * (1 - Math.pow(u, 1.6));
      var end = 1 - Math.pow(1 - Math.min(1, u / .68), 2.3);
      var points = [];
      for (var i = 0; i <= 14; i++) {
        var f = lerp(Math.max(0, (u - .18) / .82), end, i / 14);
        var x = a.left + (a.reverse ? 1 - f : f) * a.width;
        var y = a.y + Math.sin(f * 6.6 + a.seed) * ink.wave;
        points.push({ x: x, y: y });
      }
      var head = points[14];
      drawBrushTail(ctx, points, ink.width, ink.rgb, ink.hi, fade * (wb ? .44 : mail ? .36 : .26), ink.width * .13);
      drawPaintBlob(ctx, head.x, head.y, ink.width + 1, .2, 1.36, ink.rgb, ink.hi, fade * (wb ? .48 : .32), u * 5);
      if (wb) {
        var b = a.t / ink.dur;
        drawPaintBlob(ctx, a.left + .22 * a.width, a.y, 26 + 34 * b, .3, 1.9,
          ink.rgb, ink.hi, .24 * Math.sin(Math.PI * b), a.seed + 2 * b);
      }
    }

    function paintArc(ctx, a, ink, state, pal) {
      var spawn = a.kind === "spawn", count = a.braid ? 3 : 1;
      var start = state.anchorVisible ? [state.anchorX, state.anchorY] : [28, state.H - 22];
      for (var i = 0; i < count; i++) {
        var u = (a.t - i * .045) / (spawn ? .56 : .44 + i * .03);
        if (u < 0 || u >= 1) continue;
        var spread = (i - (count - 1) / 2) * 55;
        var path = [{ p0: start, m0: spawn ? [140,-220] : [180 + spread,-190 - i * 28],
          p1: [a.x, a.y], m1: spawn ? [-160,-90] : [90,-110 + spread * .4] }];
        var tint = i === 1 ? pal.ok : ink, points = [];
        for (var j = 0; j <= 14; j++) {
          var f = lerp(Math.max(0, u - .44), u, j / 14);
          var pt = evalHermite2D(path, 1 - Math.pow(1 - f, 2.1));
          if (count > 1) pt.y += 6 * Math.sin(4 * Math.PI * f + i * 2.1) * Math.sin(Math.PI * f);
          points.push(pt);
        }
        var head = points[14], prev = points[13];
        drawBrushTail(ctx, points, spawn ? 4.4 : 2.9, tint.rgb, tint.hi, .86, .25);
        drawPaintBlob(ctx, head.x, head.y, spawn ? 5.6 : 3.6, Math.atan2(head.y - prev.y, head.x - prev.x),
          1.24, tint.rgb, tint.hi, .94, a.t * 14);
      }
      if (spawn && a.t >= .56) {
        var b = (a.t - .56) / .92, angle = a.seed + b * 6.9;
        var dx = Math.cos(angle) * (5 + 6 * b), dy = Math.sin(angle) * (5 + 6 * b);
        var alpha = Math.sin(Math.PI * b);
        drawPaintBlob(ctx, a.x + dx, a.y + dy, 6 + 4 * b, angle, 1.25, ink.rgb, ink.hi, .72 * alpha, b * 5);
        drawPaintBlob(ctx, a.x - dx, a.y - dy, 5 + 3 * b, -angle, 1.18, ink.hi, ink.rgb, .62 * alpha, 2 + b * 4);
      }
    }

    function createEngine(opts) {
      opts = opts || {};
      var d = opts.doc || (typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null));
      var win = opts.win || (typeof window !== "undefined" ? window : null);
      var rt = opts.root || (d && d.documentElement) || null;
      var convoEl = opts.convo || (d && d.getElementById("convo")) || null;
      var gridEl = opts.grid || (d && d.getElementById("grid")) || null;
      var staleMs = typeof opts.staleMs === "number" && opts.staleMs > 0 ? opts.staleMs : DEFAULT_STALE_MS;
      var nowFn = typeof opts.now === "function" ? opts.now : function () { return Date.now(); };
      var perfNow = typeof opts.perfNow === "function" ? opts.perfNow : function () {
        return win && win.performance && typeof win.performance.now === "function" ? win.performance.now() : nowFn();
      };
      var rafFn = typeof opts.requestAnimationFrame === "function" ? opts.requestAnimationFrame : function (cb) { return win && win.requestAnimationFrame ? win.requestAnimationFrame(cb) : 0; };
      var cafFn = typeof opts.cancelAnimationFrame === "function" ? opts.cancelAnimationFrame : function (id) { if (win && win.cancelAnimationFrame) win.cancelAnimationFrame(id); };
      var rng = typeof opts.rng === "function" ? opts.rng : Math.random;
      var onMute = typeof opts.onMute === "function" ? opts.onMute : function () {
        if (typeof setExtraMotion === "function") setExtraMotion("off", true);
      };
      var tFn = typeof opts.t === "function" ? opts.t : function (k, fb) {
        if (typeof wsT === "function") {
          var v = wsT(k);
          if (v && v !== k) return v;
        }
        return fb;
      };

      var overlay = null;
      var canvas = opts.canvas || null;
      var ctx = null;
      if (!canvas && d && convoEl) {
        var host = convoEl.parentNode;
        if (host) {
          overlay = d.createElement("div");
          overlay.className = "d-conv-motion-overlay";
          overlay.setAttribute("aria-hidden", "true");
          overlay.hidden = true;
          canvas = d.createElement("canvas");
          canvas.className = "d-conv-motion-canvas";
          canvas.setAttribute("aria-hidden", "true");
          canvas.hidden = true;
          overlay.appendChild(canvas);
          host.appendChild(overlay);
        }
      }
      if (canvas && typeof canvas.getContext === "function") {
        ctx = canvas.getContext("2d");
      }

      var mql = opts.reducedMotionMedia || (win && win.matchMedia ? win.matchMedia("(prefers-reduced-motion: reduce)") : null);
      var reducedMotion = !!(mql && mql.matches);
      var enabled = opts.enabled !== undefined ? !!opts.enabled : (typeof extraMotion !== "undefined" ? !!extraMotion : rt?.getAttribute("data-extra-motion") !== "off");
      var hidden = opts.hidden !== undefined ? !!opts.hidden : (!!(d && d.hidden) || (typeof shHidden !== "undefined" && !!shHidden));
      var returnSettleMs = typeof opts.returnSettleMs === "number" && opts.returnSettleMs >= 0 ? opts.returnSettleMs : 1500;
      var returnQuietUntil = 0;
      var stale = false;
      var staleTimer = 0;
      var pulseTimer = 0;

      var rafId = 0;
      var frameTimer = 0;
      var lastTs = 0;
      var lastDrawKey = "";
      var scrollBound = false;
      var convoRO = null;
      var geomDirty = true;

      // Observed live turn tracking
      var seeded = false;
      var lastTurn = "";
      var lastDone = 0;
      var lastFailed = 0;
      var lastExactTokens = 0;
      var lastTool = "";
      var lastPhase = "";
      var lastActivityAt = 0;
      var lastLiveStamp = 0;
      var activeTokEl = null;

      var state = {
        W: 0, H: 0, dpr: 1,
        anchorX: 28, anchorY: 100, anchorVisible: false,
        targetX: 280, targetY: 22, targetW: 52, targetVisible: false,
        runnerMode: "idle", // "idle" | "thinking" | "sway"
        catId: "file",
        runnerT: 0,
        lastStepFrame: -1,
        swayTrail: [],
        swayWeave: [],
        popIn: null,
        arrivals: [],
        flights: [],
        impacts: [],
        popups: [],
        drops: [],
        motes: [],
        spawnFx: [],
        lastOkKind: -1,
        lastFailKind: -1,
        rng: rng
      };

      function getPalette() {
        var theme = rt && rt.getAttribute ? rt.getAttribute("data-theme") : "";
        return theme === "light" ? PALETTES.light : PALETTES.dark;
      }

      function isConvoShown() {
        if (opts.convoVisible !== undefined) return !!opts.convoVisible;
        if (!convoEl || (convoEl.closest && convoEl.closest("[data-cv-off]"))) return false;
        if (gridEl && gridEl.getAttribute) {
          var tab = gridEl.getAttribute("data-tab");
          if (tab === "board") {
            // In narrow/tabbed view, convo is hidden when data-tab="board".
            if (typeof convoVisible === "function") return !!convoVisible();
            if (convoEl.getBoundingClientRect) {
              var r = convoEl.getBoundingClientRect();
              return r.width > 0 && r.height > 0;
            }
          }
        }
        return true;
      }

      function canAnimate() {
        return enabled && !reducedMotion && !hidden && !stale && isConvoShown();
      }

      function hasActiveWork() {
        return state.runnerMode !== "idle" ||
          state.arrivals.length > 0 || state.flights.length > 0 ||
          state.impacts.length > 0 ||
          state.popups.length > 0 ||
          state.drops.length > 0 ||
          state.motes.length > 0 ||
          state.spawnFx.length > 0 ||
          state.popIn !== null;
      }

      function isHighFpsNeeded() {
        return state.arrivals.length > 0 || state.flights.length > 0 ||
          state.spawnFx.length > 0 ||
          state.impacts.length > 0 ||
          state.popups.length > 0 ||
          state.drops.length > 0 ||
          state.popIn !== null;
      }

      function clearStaleTimer() {
        if (staleTimer) { clearTimeout(staleTimer); staleTimer = 0; }
      }

      function armStaleTimer(delayMs) {
        clearStaleTimer();
        if (state.runnerMode === "idle") return;
        var wait = typeof delayMs === "number" ? Math.max(0, delayMs) : staleMs;
        staleTimer = setTimeout(function () {
          staleTimer = 0;
          if (state.runnerMode === "idle") return;
          stale = true;
          stopAllMotion();
          syncActivityDOM();
        }, wait);
      }

      function markGeomDirty() { geomDirty = true; }

      function bindActiveListeners(on) {
        if (on === scrollBound) return;
        scrollBound = on;
        if (on) {
          if (convoEl && convoEl.addEventListener) convoEl.addEventListener("scroll", markGeomDirty, { passive: true });
          if (win && win.addEventListener) win.addEventListener("resize", markGeomDirty, { passive: true });
          if (convoEl && !convoRO) {
            var RO = (win && win.ResizeObserver) || (typeof ResizeObserver === "function" ? ResizeObserver : null);
            if (typeof RO === "function") {
              convoRO = new RO(markGeomDirty);
              convoRO.observe(convoEl);
            }
          }
        } else {
          if (convoEl && convoEl.removeEventListener) convoEl.removeEventListener("scroll", markGeomDirty);
          if (win && win.removeEventListener) win.removeEventListener("resize", markGeomDirty);
          if (convoRO) {
            convoRO.disconnect();
            convoRO = null;
          }
        }
      }

      function stopLoop() {
        if (frameTimer) { clearTimeout(frameTimer); frameTimer = 0; }
        if (rafId) {
          cafFn(rafId);
          rafId = 0;
        }
        lastTs = 0;
        lastDrawKey = "";
        bindActiveListeners(false);
        if (overlay) overlay.hidden = true;
        if (canvas) {
          if (ctx && state.W > 0 && state.H > 0) ctx.clearRect(0, 0, state.W, state.H);
          canvas.hidden = true;
        }
      }

      function clearTransientParticles() {
        state.arrivals.forEach(retireEntry);
        state.arrivals.length = 0;
        if (typeof ConvoScroll !== "undefined") ConvoScroll.finishGlide();
        state.flights.length = 0;
        state.impacts.length = 0;
        state.popups.length = 0;
        state.drops.length = 0;
        state.motes.length = 0;
        state.spawnFx.length = 0;
        state.swayTrail.length = 0;
        state.swayWeave.length = 0;
        state.popIn = null;
      }

      function isReturnSettling(now) {
        if (!returnQuietUntil) return false;
        if (now >= returnQuietUntil) {
          returnQuietUntil = 0;
          return false;
        }
        return true;
      }

      function stopAllMotion() {
        clearTransientParticles();
        stopLoop();
      }

      function ensureLoop() {
        if (!canAnimate() || !hasActiveWork()) {
          stopLoop();
          return;
        }
        if (overlay) overlay.hidden = false;
        if (canvas) canvas.hidden = false;
        geomDirty = true;
        bindActiveListeners(true);
        if (!rafId && !frameTimer) {
          lastTs = 0;
          rafId = rafFn(tick);
        }
      }

      // Revisions move keyed calls between live and completed turns. Seed on
      // mount and remember recent identities even while motion is disabled.
      var seen = new Map(), liveNodes = new WeakSet(), streamSegments = new Set(), streamStart = "", settledSegments = new Set(), settledEntry = "";
      var rowSelector = ".wbupdate, .msg.user, .msg.fromlead, .mailline, .mail-notification, summary.au-row, .au-do-head, .au-hid.au-kind-subagent";
      function queueEntry(row, play, fresh) {
        var call = row.getAttribute("data-call");
        var data = row.getAttribute("data-sumi");
        var entry = row.closest && row.closest("[data-entry]");
        var key = call ? "call:" + call : row.getAttribute("data-key") || row.getAttribute("data-au-row-key");
        if (!key && row.hasAttribute("data-entry")) key = "entry:" + row.getAttribute("data-entry");
        if (!key && entry) key = "entry:" + entry.getAttribute("data-entry") + ":" + (row.getAttribute("data-reply-seg") || data || "row");
        if (row.hasAttribute("data-do-group")) {
          var group = row.getAttribute("data-do-group"), list = row.parentNode && row.parentNode.parentNode;
          // Inspector identity is shared across fragments; motion belongs to
          // the immutable first entry of each contiguous run.
          key = row.hasAttribute("data-do-frag") ? "fragment:" + row.getAttribute("data-do-frag") : "group:" + group;
          // The Go anchor changes from live to the first RingTools entry.
          // Its exact child calls retain their identities across that handoff.
          if (list && list.querySelectorAll) list.querySelectorAll(".au-do-child[data-do-id]").forEach(function (li) {
            if (li.getAttribute("data-do-id") !== group) return;
            var child = li.querySelector(".au-row[data-call]");
            if (child && seen.has("call:" + child.getAttribute("data-call"))) play = false;
          });
        }
        // Content can change on finalization without a matching live snapshot.
        // Keep observed segment indexes through an empty live tick, then bind
        // them to exactly one finalized entry (including all its split rows).
        // History scans seed identities only; only fresh deliveries may settle
        // or abandon the handoff, even when motion itself is disabled.
        if (row.hasAttribute("data-live-seg")) {
          var start = row.getAttribute("data-live-start");
          if (start && start !== streamStart) { streamSegments.clear(); streamStart = start; }
          var liveSegment = row.getAttribute("data-live-seg");
          key = "live:" + streamStart + ":" + liveSegment;
          if (!seen.has(key)) streamSegments.add(liveSegment);
        } else if (fresh && row.hasAttribute("data-reply-h") && !seen.has(key)) {
          var replyEntry = entry && entry.getAttribute("data-entry");
          if (streamSegments.size && replyEntry !== settledEntry) {
            settledEntry = replyEntry;
            settledSegments = new Set(streamSegments);
            streamSegments.clear();
          }
          if (replyEntry && replyEntry === settledEntry &&
              settledSegments.has(row.getAttribute("data-reply-seg"))) play = false;
        } else if (fresh && row.matches(".msg.user") && !seen.has(key)) {
          // A new turn cannot inherit an abandoned streaming handoff.
          streamSegments.clear();
        }
        if (key) {
          if (seen.has(key)) {
            seen.set(key, row);
            // Handoff can replace the element while a stroke is in flight.
            state.arrivals.forEach(function (a) { if (a.key === key) a.row = row; });
            return;
          }
          seen.set(key, row);
          // Retain every mounted identity, even large live tool gaps. Only
          // detached rows leave the recent tail; mounted rerenders never replay.
          if (seen.size > 512) seen.forEach(function (node, id) {
            if (seen.size > 512 && node.isConnected === false) seen.delete(id);
          });
        } else {
          if (liveNodes.has(row)) return;
          liveNodes.add(row);
        }
        if (!play) return;
        var kind = data || (row.matches(".wbupdate") ? "wb" : row.matches(".user") ? "user" :
          row.matches(".fromlead") ? "lead" : row.matches(".agent-note, .child-report, .au-kind-subagent") ? "spawn" :
          row.matches(".mailline, .mail-notification") ? (row.matches(".sent") ? "send" : "recv") : "tool");
        var ink = sumi[kind] || (kind === "recv" || kind === "send" ? sumi.mail : sumi.tool);
        var a = { row: row, key: key, kind: kind, ink: ink, t: 0, seed: rng() * 6,
          reverse: kind === "user" || kind === "recv", braid: kind === "wsdo" || row.hasAttribute("data-do-inner") };
        if (kind === "user" || kind === "lead") {
          // Clip the paint, never animate the row's measured height.
          if (row.animate) a.reveal = row.animate([
            { opacity: 0, clipPath: "inset(92% 0 0)" },
            { opacity: 1, clipPath: "inset(0 0 0)" }
          ], { duration: 340, easing: "cubic-bezier(.22,1,.36,1)" });
          if (typeof ConvoScroll !== "undefined") ConvoScroll.glideToBottom();
        }
        if (state.arrivals.length >= 12) retireEntry(state.arrivals.shift());
        state.arrivals.push(a);
      }

      function retireEntry(a) {
        if (a.reveal) a.reveal.cancel();
        if (a.flash) a.flash.classList.remove("d-motion-tok-flash");
      }

      function syncEntries(roots, animate) {
        var play = animate && canAnimate() && !isReturnSettling(nowFn()) &&
          (typeof ConvoScroll === "undefined" || ConvoScroll.following());
        roots.forEach(function (root) {
          if (!root || !root.querySelectorAll) return;
          if (root.matches && root.matches(rowSelector)) queueEntry(root, play, animate);
          root.querySelectorAll(rowSelector).forEach(function (row) { queueEntry(row, play, animate); });
        });
        if (state.arrivals.length) {
          if (frameTimer) { clearTimeout(frameTimer); frameTimer = 0; }
          ensureLoop();
        }
      }

      function measureEntries(base) {
        state.arrivals.forEach(function (a) {
          var row = a.row;
          if (!row.isConnected) { a.visible = false; return; }
          var badge = a.ink === sumi.tool && (row.querySelector(".au-tok:not(:empty)") || row.querySelector(".au-dur:not(:empty)"));
          var rect = (badge || row).getBoundingClientRect();
          a.left = rect.left - base.left;
          a.width = rect.width;
          var top = rect.top - base.top, bottom = top + rect.height;
          a.visible = rect.width > 0 && rect.height > 0 && top < base.height && bottom > 0;
          a.y = (Math.max(0, top) + Math.min(base.height, bottom)) / 2;
          a.x = a.left + (badge ? rect.width / 2 : a.kind === "spawn" ? 23 : rect.width - 34);
          a.badge = badge;
        });
      }

      function stepEntries(dt, pal) {
        for (var i = state.arrivals.length - 1; i >= 0; i--) {
          var a = state.arrivals[i];
          a.t += dt;
          if (a.t >= a.ink.dur || !a.row.isConnected) {
            retireEntry(a);
            state.arrivals.splice(i, 1);
            continue;
          }
          if (a.ink !== sumi.tool || a.t < .44 || a.landed) continue;
          a.landed = true;
          if (!a.visible) continue;
          state.impacts.push({ kind: "okring", entry: a, t: 0, dur: .48 });
          if (a.badge) {
            a.flash = a.badge;
            a.flash.classList.add("d-motion-tok-flash");
            var label = a.flash.textContent.trim();
            if (label[0] === "+") state.popups.push({ text: label, entry: a, t: 0, dur: .95, hex: pal.ok.hex });
          }
        }
      }

      // --- ws/do subagent spawn FX ---
      // One-shot canvas ripple/arc/spark from the spawning ws/do row toward
      // #sbadge plus finite WAAPI pulses. It rides this engine's frame loop,
      // so canAnimate(), stale, hidden and reduced-motion gating all apply.
      var spawnFxLastAt = 0;
      function isAnimationPaused() {
        return !!(rt && rt.hasAttribute && rt.hasAttribute("data-animation-paused"));
      }
      function spawnBlockReason() {
        if (!enabled) return "motion-off";
        if (reducedMotion) return "reduced-motion";
        if (isAnimationPaused()) return "paused";
        if (hidden) return "hidden";
        if (stale) return "stale";
        if (!isConvoShown()) return "convo-hidden";
        return "";
      }
      function spawnTone(alpha) {
        var light = getPalette() === PALETTES.light;
        return (light ? "rgba(98,86,214," : "rgba(160,148,255,") + alpha + ")";
      }
      function oneShot(el, frames, timing) {
        if (!el || typeof el.animate !== "function") return null;
        try { return el.animate(frames, timing); } catch (e) { return null; }
      }
      function pulseSpawnBadge(preset, delayMs) {
        if (spawnBlockReason()) return false;
        var badge = d && d.getElementById ? d.getElementById("sbadge") : null;
        if (!badge || badge.hidden) return false;
        preset = spawnPresetOf(preset);
        var frames = preset === "a"
          ? [{ opacity: 1, boxShadow: "0 0 0 0 " + spawnTone(0) }, { opacity: .62, boxShadow: "0 0 0 4px " + spawnTone(.22), offset: .4 }, { opacity: 1, boxShadow: "0 0 0 0 " + spawnTone(0) }]
          : preset === "c"
          ? [{ transform: "scale(1)" }, { transform: "scale(1.24)", offset: .28 }, { transform: "scale(.95)", offset: .62 }, { transform: "scale(1)" }]
          : [{ transform: "scale(1)", boxShadow: "0 0 0 0 " + spawnTone(.55) }, { transform: "scale(1.08)", boxShadow: "0 0 0 7px " + spawnTone(0), offset: .55 }, { transform: "scale(1)", boxShadow: "0 0 0 0 " + spawnTone(0) }];
        oneShot(badge, frames, { duration: preset === "a" ? 1100 : preset === "c" ? 520 : 760, delay: Math.max(0, delayMs || 0), easing: "cubic-bezier(.22,1,.36,1)" });
        return true;
      }
      // Largest launch-ring radius (px); anchors keep this clearance from
      // the canvas edges.
      var SPAWN_RING_MAX = 26;
      // The visible row of a spawning ws/do: a grouped head, or the flat
      // summary row of an ungrouped call (Gemini mcp_ws_do).
      function spawnHeadEl(el) {
        if (!el || !el.querySelector) return el || null;
        return el.querySelector(".au-do-head") || el.querySelector("summary.au-row") || el;
      }
      function pulseSpawnGroup(group, preset) {
        var head = spawnHeadEl(group);
        if (!head) return;
        var frames = preset === "a"
          ? [{ backgroundColor: spawnTone(0) }, { backgroundColor: spawnTone(.16), offset: .3 }, { backgroundColor: spawnTone(0) }]
          : preset === "c"
          ? [{ transform: "translateY(0)" }, { transform: "translateY(-1.5px)", offset: .3 }, { transform: "translateY(0)" }]
          : [{ boxShadow: "inset 0 0 0 0 " + spawnTone(0) }, { boxShadow: "inset 3px 0 0 0 " + spawnTone(.95), offset: .18 }, { boxShadow: "inset 3px 0 0 0 " + spawnTone(0) }];
        oneShot(head, frames, { duration: preset === "c" ? 420 : 950, easing: "cubic-bezier(.22,1,.36,1)" });
      }
      // Play one spawn effect. target is a spawning ws/do li (grouped or
      // flat); null anchors on the live activity spinner when it is visible
      // and otherwise plays only the #sbadge pulse. Returns false when
      // motion is gated off; spawnBlockReason() names why.
      function spawnFX(target, preset, info) {
        preset = spawnPresetOf(preset);
        if (spawnBlockReason()) return false;
        var count = Math.max(1, Math.min(9, (info && info.count) || 1));
        // One butterfly per agent (capped). Every flight draws its own
        // duration, pacing, loop shape, flutter and wing rhythm, and later
        // butterflies launch after random gaps, so no two share a track.
        var n = Math.min(BUTTERFLY_MAX, count), swoops = [], delay = 0, end = 0;
        for (var i = 0; i < n; i++) {
          if (i) delay += butterflyGap(rng);
          var fl = butterflyFlight(rng, i);
          swoops.push({ delay: delay, dur: fl.dur, knots: fl.knots, v: fl.v, flutter: fl.flutter, wing: fl.wing, path: null });
          end = Math.max(end, delay + fl.dur);
        }
        if (state.spawnFx.length >= 6) state.spawnFx.shift();
        state.spawnFx.push({
          el: target || null, preset: preset, count: count, preview: !!(info && info.preview),
          t: 0, dur: end + BUTTERFLY_LAND, seed: rng() * Math.PI * 2,
          swoops: swoops, pathKey: "",
          visible: false, x: 0, y: 0, left: 0, top: 0, w: 0, h: 0, tx: 0, ty: 0
        });
        spawnFxLastAt = nowFn();
        if (target) pulseSpawnGroup(target, preset);
        // The badge lands the first swoop; with nothing to fly from it
        // pulses at once.
        pulseSpawnBadge(preset, target || state.anchorVisible ? Math.round(swoops[0].dur * 1000) : 0);
        if (frameTimer) { clearTimeout(frameTimer); frameTimer = 0; }
        ensureLoop();
        return true;
      }
      // Reads only: the shared measureGeometry pass calls this.
      function measureSpawnFx(base) {
        if (!state.spawnFx.length) return;
        var badge = d && d.getElementById ? d.getElementById("sbadge") : null;
        var b = badge && !badge.hidden && badge.getBoundingClientRect ? badge.getBoundingClientRect() : null;
        var bw = Math.max(20, base.width), bh = Math.max(20, base.height);
        var tx = b && b.width > 0 ? b.left + b.width / 2 - base.left : bw - 48;
        var ty = b && b.width > 0 ? b.top + b.height / 2 - base.top : 10;
        // The arrival ring only draws when the badge sits inside the canvas;
        // a ring clamped to the canvas edge reads as a clipped smudge.
        var badgeIn = !!(b && b.width > 0 && tx >= 14 && tx <= bw - 14 && ty >= 14 && ty <= bh - 14);
        var pad = SPAWN_RING_MAX + 2;
        state.spawnFx.forEach(function (fx) {
          fx.tx = clamp(tx, 12, bw - 12);
          fx.ty = clamp(ty, 10, bh - 10);
          fx.badgeIn = badgeIn;
          var el = fx.el && fx.el.isConnected !== false ? fx.el : null;
          var head = spawnHeadEl(el);
          var r = head && head.getBoundingClientRect ? head.getBoundingClientRect() : null;
          var top = r ? r.top - base.top : 0;
          var onScreen = !!(r && r.width > 0 && r.height > 0 && top >= 0 && top + r.height <= bh);
          var ax = 0, ay = 0;
          // Launch from the row's robot badges when they are laid out.
          var bots = onScreen && head.querySelector ? head.querySelector(".d-wsdp-robots:not([hidden])") : null;
          var br = bots && bots.getBoundingClientRect ? bots.getBoundingClientRect() : null;
          if (br && br.width > 0 && br.height > 0) {
            ax = br.left - base.left + br.width / 2; ay = br.top - base.top + br.height / 2;
          } else if (onScreen) {
            ax = r.left - base.left + Math.min(24, r.width / 2); ay = top + r.height / 2;
          } else if ((!fx.el || fx.preview) && state.anchorVisible) {
            // No spawning row on screen: the live activity spinner only.
            ax = state.anchorX; ay = state.anchorY;
          } else {
            // Never an arbitrary point over unrelated cards; #sbadge's
            // one-shot pulse carries the effect alone.
            fx.visible = false;
            return;
          }
          // Keep every ring fully inside the canvas so none is cut off.
          fx.x = clamp(ax, pad, Math.max(pad, bw - pad));
          fx.y = clamp(ay, pad, Math.max(pad, bh - pad));
          fx.visible = true;
          // Paths are pure math over measured points; rebuild them only when
          // the geometry moves (scroll, resize).
          var key = [ax, ay, fx.tx, fx.ty, bw, bh].map(Math.round).join(",");
          if (fx.pathKey !== key) {
            fx.pathKey = key;
            fx.swoops.forEach(function (sw) {
              sw.path = butterflyPath({ x: ax, y: ay, tx: fx.tx, ty: fx.ty, bw: bw, bh: bh }, sw.v);
            });
          }
        });
      }
      function stepSpawnFx(dt) {
        for (var i = state.spawnFx.length - 1; i >= 0; i--) {
          var fx = state.spawnFx[i];
          fx.t += dt;
          if (fx.t >= fx.dur || (fx.el && fx.el.isConnected === false && !fx.preview)) state.spawnFx.splice(i, 1);
        }
      }
      function easeOut(u) { return 1 - Math.pow(1 - clamp(u, 0, 1), 3); }
      function spawnColors() {
        var light = getPalette() === PALETTES.light;
        return light
          ? { violet: [98, 86, 214], blue: [45, 105, 214], hi: [176, 164, 250], spark: [190, 112, 32] }
          : { violet: [168, 152, 255], blue: [112, 172, 255], hi: [232, 226, 255], spark: [255, 204, 128] };
      }
      function ringAt(c, x, y, r, width, col, alpha) {
        if (alpha <= .01 || r <= 0) return;
        c.beginPath();
        c.arc(x, y, r, 0, Math.PI * 2);
        c.lineWidth = width;
        c.strokeStyle = rgba(col, alpha);
        c.stroke();
      }
      function dotAt(c, x, y, r, col, alpha) {
        if (alpha <= .01 || r <= 0) return;
        c.beginPath();
        c.arc(x, y, r, 0, Math.PI * 2);
        c.fillStyle = rgba(col, alpha);
        c.fill();
      }
      function swoopTone(preset, colors) {
        if (preset === "a") return { tail: colors.violet, lead: colors.blue, head: colors.hi, alpha: .62 };
        if (preset === "c") return { tail: colors.blue, lead: colors.hi, head: colors.spark, alpha: .95 };
        return { tail: colors.violet, lead: colors.blue, head: colors.hi, alpha: 1 };
      }
      // One butterfly swoop: a tapered ribbon trail with alpha falloff, a
      // glowing head with two wing strokes flickering at ~10 Hz along the
      // tangent normal, then a landing ring (or a tiny dissolve when the
      // badge sits outside the canvas).
      function drawSwoop(c, fx, sw, tone) {
        var tau = fx.t - sw.delay, path = sw.path, dur = sw.dur || BUTTERFLY_DUR, fl = sw.flutter, wing = sw.wing;
        if (tau < 0 || !path || !(path.len > 0)) return;
        var u = tau / dur;
        var land = u >= 1 ? clamp((tau - dur) / BUTTERFLY_LAND, 0, 1) : 0;
        if (land >= 1) return;
        var p = butterflyTime(u, sw.knots), trail = .2;
        var tail = u >= 1 ? 1 - trail * (1 - land) : Math.max(0, p - trail);
        var fadeIn = clamp(u / .06, 0, 1), A = tone.alpha * fadeIn * (1 - land);
        c.lineCap = "round";
        if (p - tail > .002) {
          var steps = 18, prev = flutterPoint(path, tail, fl);
          for (var i = 1; i <= steps; i++) {
            var k = i / steps, cur = flutterPoint(path, tail + (p - tail) * k, fl);
            c.beginPath();
            c.moveTo(prev.x, prev.y);
            c.lineTo(cur.x, cur.y);
            c.lineWidth = .5 + 2.6 * k;
            c.strokeStyle = rgba(mixRgb(tone.tail, tone.lead, k), Math.pow(k, 1.4) * .8 * A);
            c.stroke();
            prev = cur;
          }
        }
        if (u < 1) {
          // Wing beat at the flight's own rate; the glow breathes at half
          // that, so brightness and size never pulse in lockstep.
          var h = flutterPoint(path, p, fl), nx = -h.ay, ny = h.ax;
          var hz = wing ? wing.hz : 10, ph = wing ? wing.phase : 0, br = wing ? wing.breathe : .6;
          var beat = Math.sin(tau * Math.PI * 2 * hz + ph), breath = Math.sin(tau * Math.PI * hz + ph * .5);
          var span = 4.2 + 1.8 * beat;
          dotAt(c, h.x, h.y, 6.5 + 1.4 * br * breath, tone.head, (.16 + .05 * br * breath) * A);
          c.lineWidth = 1.2 + .25 * (beat + 1);
          c.strokeStyle = rgba(tone.lead, (.7 + .12 * beat) * A);
          for (var sgn = -1; sgn <= 1; sgn += 2) {
            c.beginPath();
            c.moveTo(h.x - h.ax * .6, h.y - h.ay * .6);
            c.lineTo(h.x + nx * span * sgn - h.ax * 2.4, h.y + ny * span * sgn - h.ay * 2.4);
            c.stroke();
          }
          dotAt(c, h.x, h.y, 2.4, tone.head, (.87 + .08 * breath) * A);
          return;
        }
        var ex = path.xs[path.xs.length - 1], ey = path.ys[path.ys.length - 1];
        if (fx.badgeIn) {
          ringAt(c, ex, ey, 4 + 13 * easeOut(land), 1.6 * (1 - land) + .4, tone.head, (1 - land) * .85 * tone.alpha);
          return;
        }
        for (var j = 0; j < 5; j++) {
          var ang = Math.PI + (j + .5) * Math.PI / 5, rr = 3 + 9 * easeOut(land);
          dotAt(c, ex + Math.cos(ang) * rr, ey + Math.sin(ang) * rr, 1.2, tone.head, (1 - land) * .7 * tone.alpha);
        }
      }
      function drawSpawnSparks(c, fx, u, colors) {
        var n = 10 + 2 * Math.min(fx.count, 4);
        var q = easeOut(u);
        c.lineCap = "round";
        for (var i = 0; i < n; i++) {
          var ang = fx.seed + i * Math.PI * 2 / n;
          var reach = 7 + 13 * q + (i % 3) * 3 * q;
          var len = 5 * (1 - u) + 1;
          var x0 = fx.x + Math.cos(ang) * reach, y0 = fx.y + Math.sin(ang) * reach * .78;
          c.beginPath();
          c.moveTo(x0, y0);
          c.lineTo(x0 + Math.cos(ang) * len, y0 + Math.sin(ang) * len * .78);
          c.lineWidth = 1.7;
          c.strokeStyle = rgba(i % 2 ? colors.spark : colors.violet, (1 - u) * .95);
          c.stroke();
        }
        if (u < .4) ringAt(c, fx.x, fx.y, 4 + 14 * (u / .4), 2, colors.hi, (1 - u / .4) * .9);
      }
      function drawSpawnFx(c) {
        if (!state.spawnFx.length) return;
        var colors = spawnColors();
        state.spawnFx.forEach(function (fx) {
          if (!fx.visible) return;
          // Preset launch ornament at the row (A ripple, B dual ring, C
          // spark burst), then the shared butterfly swoops.
          var u = clamp(fx.t / (fx.preset === "a" ? 1.1 : fx.preset === "c" ? .8 : 1), 0, 1);
          c.save();
          if (u < 1 && fx.preset === "a") {
            var ink = mixRgb(colors.violet, colors.blue, .45);
            ringAt(c, fx.x, fx.y, 5 + (SPAWN_RING_MAX - 6) * easeOut(u), 2.2 * (1 - u) + .5, ink, Math.pow(1 - u, 1.6) * .5);
            ringAt(c, fx.x, fx.y, 3 + 12 * easeOut(u), 1.2, colors.hi, Math.pow(1 - u, 2) * .35);
          } else if (u < 1 && fx.preset === "c") {
            drawSpawnSparks(c, fx, u, colors);
          } else if (u < 1) {
            ringAt(c, fx.x, fx.y, 5 + 15 * easeOut(u / .7), 2.4 * (1 - u) + .4, colors.violet, Math.pow(clamp(1 - u / .7, 0, 1), 1.4) * .75);
            var u2 = clamp((u - .16) / .7, 0, 1);
            if (u2 > 0) ringAt(c, fx.x, fx.y, 5 + (SPAWN_RING_MAX - 5) * easeOut(u2), 1.6 * (1 - u2) + .3, colors.blue, Math.pow(1 - u2, 1.6) * .55);
          }
          var tone = swoopTone(fx.preset, colors);
          (fx.swoops || []).forEach(function (sw) { drawSwoop(c, fx, sw, tone); });
          c.restore();
        });
      }

      function findLiveRegion() {
        return opts.convlive || (d && d.getElementById("r-convlive")) || null;
      }

      function findTargetTokenEl() {
        var rows = convoEl && convoEl.querySelectorAll ? convoEl.querySelectorAll("[data-conv-turn] .turn-tok") : [];
        return rows.length ? { el: rows[rows.length - 1], fallbackEdge: false } : null;
      }

      // Single batched DOM measurement pass (reads only, zero interleaved writes).
      function measureGeometry() {
        geomDirty = false;
        if (!canvas || !canvas.getBoundingClientRect) return;
        var hostRect = (convoEl && convoEl.getBoundingClientRect) ? convoEl.getBoundingClientRect() : canvas.getBoundingClientRect();
        var cRect = canvas.getBoundingClientRect();
        var baseRect = (cRect.width > 0 && cRect.height > 0) ? cRect : hostRect;
        var w = Math.max(0, Math.round(baseRect.width));
        var h = Math.max(0, Math.round(baseRect.height));
        var dpr = Math.min(2, (win && win.devicePixelRatio) || 1);

        var liveReg = findLiveRegion();
        var actEl = liveReg && liveReg.querySelector ? liveReg.querySelector(".clive .activity") : null;
        var spinEl = actEl && actEl.querySelector ? actEl.querySelector(".spin") : null;
        var anchorRect = spinEl && spinEl.getBoundingClientRect ? spinEl.getBoundingClientRect() : (actEl && actEl.getBoundingClientRect ? actEl.getBoundingClientRect() : null);
        var tgt = findTargetTokenEl();
        var tgtRect = tgt && tgt.el && tgt.el.getBoundingClientRect ? tgt.el.getBoundingClientRect() : null;

        measureEntries(baseRect);
        measureSpawnFx(baseRect);

        // Apply canvas backing resize only when dimensions changed.
        if (w > 0 && h > 0 && (state.W !== w || state.H !== h || state.dpr !== dpr)) {
          state.W = w;
          state.H = h;
          state.dpr = dpr;
          canvas.width = Math.round(w * dpr);
          canvas.height = Math.round(h * dpr);
          if (ctx && ctx.setTransform) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
        }

        if (anchorRect && anchorRect.width > 0) {
          state.anchorX = anchorRect.left + anchorRect.width * 0.5 - baseRect.left;
          state.anchorY = anchorRect.top + anchorRect.height * 0.5 - baseRect.top;
          state.anchorVisible = state.anchorY > -40 && state.anchorY < state.H + 40;
        } else {
          state.anchorVisible = false;
        }

        if (tgtRect && tgtRect.width > 0) {
          activeTokEl = tgt.el;
          state.targetX = tgt.fallbackEdge
            ? (tgtRect.right - 28 - baseRect.left)
            : (tgtRect.left + tgtRect.width * 0.5 - baseRect.left);
          state.targetY = tgtRect.top + tgtRect.height * 0.5 - baseRect.top;
          state.targetW = tgt.fallbackEdge ? 44 : tgtRect.width;
          state.targetVisible = state.targetY > -40 && state.targetY < state.H + 40;
        } else {
          activeTokEl = null;
          state.targetX = Math.max(120, state.W - 56);
          state.targetY = Math.max(18, state.anchorY - 48);
          state.targetW = 48;
          state.targetVisible = false;
        }
      }

      function pulseTargetEl(mode) {
        if (!activeTokEl || !activeTokEl.classList) return;
        if (isReturnSettling(nowFn())) return;
        var cls = mode === "fail" ? "d-motion-tok-shake" : "d-motion-tok-flash";
        activeTokEl.classList.remove("d-motion-tok-flash", "d-motion-tok-shake");
        activeTokEl.classList.add(cls);
        var el = activeTokEl;
        if (pulseTimer) { clearTimeout(pulseTimer); pulseTimer = 0; }
        pulseTimer = setTimeout(function () {
          pulseTimer = 0;
          if (el && el.classList) el.classList.remove(cls);
        }, 440);
      }

      function spawnPopIn(cat, wasThinking) {
        state.popIn = { t: 0, dur: 0.24, cloudCondense: !!wasThinking };
        for (var i = 0; i < 3; i++) {
          var a = -Math.PI * 0.85 + i * (Math.PI * 0.42) + (rng() - 0.5) * 0.25;
          var spd = 28 + rng() * 24;
          state.drops.push({
            x: state.anchorX, y: state.anchorY,
            vx: Math.cos(a) * spd, vy: Math.sin(a) * spd,
            r: 1.4 + rng() * 0.8,
            col: i === 1 ? cat.hi : cat.rgb,
            grav: 28, age: 0, life: 0.26 + rng() * 0.12
          });
        }
      }

      function launchFlight(catId, mode, tokensDelta) {
        if (!canAnimate()) return;
        measureGeometry();
        var pal = getPalette();
        var cat = pal[catId] || pal.file;
        var amp = cat.swayAmp || 13.5;
        var omega = (2 * Math.PI) / SWAY_PERIOD;
        var tq = Math.floor(state.runnerT * STEP_FPS) / STEP_FPS;
        var ox = state.anchorX + (state.runnerMode === "sway" ? amp * Math.sin(omega * tq) : 0);
        var oy = state.anchorY + (state.runnerMode === "sway" ? 2.0 * (1 - Math.cos(2 * omega * tq)) : 0);
        var rawVx = state.runnerMode === "sway" ? amp * omega * Math.cos(omega * tq) : 60;
        var launchVx = Math.max(55, rawVx * 0.85 + 75);
        var launchVy = state.runnerMode === "sway" ? 4.0 * omega * Math.sin(2 * omega * tq) : -12;
        var tx = state.targetX;
        var ty = state.targetY;
        var prof;
        if (mode === "fail") {
          prof = buildFailFlightProfile(state.lastFailKind, ox, oy, tx, ty, launchVx, state.W || 520, state.H || 260, rng);
          state.lastFailKind = prof.kind;
        } else {
          prof = buildOkFlightProfile(state.lastOkKind, ox, oy, tx, ty, launchVx, launchVy, state.W || 520, state.H || 260, rng);
          state.lastOkKind = prof.kind;
        }
        state.flights.push({
          catId: cat.id,
          mode: mode,
          prof: prof,
          t: 0,
          dur: prof.dur,
          trail: state.swayTrail.slice(-5),
          weave: state.swayWeave.slice(-4),
          dropFlags: [false, false, false, false, false],
          tokensDelta: tokensDelta > 0 ? Math.round(tokensDelta) : 0
        });
        state.swayTrail.length = 0;
        state.swayWeave.length = 0;
      }

      function handleFlightImpact(fl) {
        var pal = getPalette();
        var tx = state.targetX;
        var ty = state.targetY;
        var delta = fl.tokensDelta;
        pulseTargetEl(fl.mode);

        if (fl.mode === "ok") {
          state.impacts.push({ kind: "okring", x: tx, y: ty, t: 0, dur: 0.56 });
          var angs = [-2.4, -0.8, 0.7, 2.3];
          for (var k = 0; k < angs.length; k++) {
            state.drops.push({
              x: tx, y: ty,
              vx: Math.cos(angs[k]) * (36 + k * 6),
              vy: Math.sin(angs[k]) * (36 + k * 6),
              r: 1.9,
              col: k % 2 === 0 ? pal.ok.rgb : pal.ok.hi,
              grav: 18, age: 0, life: 0.34
            });
          }
          if (delta > 0) {
            state.popups.push({
              text: "+" + delta,
              x: tx + state.targetW * 0.28,
              y: ty - 4,
              col: pal.ok.rgb,
              hex: pal.ok.hex,
              jitter: false,
              t: 0,
              dur: 0.82
            });
          }
        } else {
          var sDrops = [];
          for (var si = 0; si < 7; si++) {
            var bAng = -Math.PI + (si / 7) * Math.PI * 2 + (rng() - 0.5) * 0.56;
            var spd = 34 + rng() * 38;
            sDrops.push({
              x: tx, y: ty,
              vx: Math.cos(bAng) * spd, vy: Math.sin(bAng) * spd,
              r: 1.3 + rng() * 1.0, drag: 6.2 + rng() * 1.6, creep: 3.0 + rng() * 3.5
            });
          }
          state.impacts.push({
            kind: "splat", x: tx, y: ty, t: 0, dur: 0.96,
            seed: fl.prof.splatSeed, drops: sDrops
          });
          if (delta > 0) {
            state.popups.push({
              text: "+" + delta,
              x: tx + state.targetW * 0.28,
              y: ty - 3,
              col: pal.fail.rgb,
              hex: pal.fail.hex,
              jitter: true,
              t: 0,
              dur: 0.88
            });
          }
        }
      }

      function stepSim(dt) {
        var pal = getPalette();
        stepEntries(dt, pal);
        stepSpawnFx(dt);
        if (state.runnerMode === "thinking" || state.runnerMode === "sway") {
          state.runnerT += dt;
          var regKey = state.runnerMode === "thinking" ? "thinking" : "tool";
          var handler = MOTION_REGISTRY.get(regKey);
          if (handler && handler.step) handler.step(state, dt, pal);
        }

        if (state.popIn) {
          state.popIn.t += dt;
          if (state.popIn.t >= state.popIn.dur + (state.popIn.cloudCondense ? 0.08 : 0)) {
            state.popIn = null;
          }
        }

        for (var i = state.flights.length - 1; i >= 0; i--) {
          var fl = state.flights[i];
          fl.t += dt;
          var u = clamp(fl.t / fl.dur, 0, 1);
          var s = fl.mode === "fail" ? warpFail(u) : warpTension(u);
          var pos = evalHermite2D(fl.prof.segs, s);
          // Smoothly track target shifts as footer metadata or the scroll offset changes.
          var shiftW = s * s;
          var px = pos.x + (state.targetX - fl.prof.origTx) * shiftW;
          var py = pos.y + (state.targetY - fl.prof.origTy) * shiftW;
          if (fl.mode === "fail") {
            var jAmp = 2.6 + 2.4 * Math.sin(u * Math.PI);
            px += (Math.sin(fl.t * 48) * 0.65 + Math.cos(fl.t * 73) * 0.35) * jAmp;
            py += (Math.cos(fl.t * 54) * 0.60 + Math.sin(fl.t * 81) * 0.40) * jAmp;
          }
          fl.curX = px;
          fl.curY = py;
          fl.trail.push({ x: px, y: py });
          var maxTrail = fl.mode === "fail" ? 13 : 20;
          if (fl.trail.length > maxTrail) fl.trail.shift();

          // Flung droplets (OK) / heavy leaky gravity drips (FAIL)
          var dropAt = fl.mode === "fail" ? [0.16, 0.32, 0.48, 0.66, 0.82] : [0.18, 0.46, 0.72];
          for (var di = 0; di < dropAt.length; di++) {
            if (!fl.dropFlags[di] && u >= dropAt[di]) {
              fl.dropFlags[di] = true;
              var cat = pal[fl.catId] || pal.file;
              var col = fl.mode === "fail" ? pal.fail.rgb : mixRgb(cat.rgb, pal.ok.rgb, u);
              state.drops.push({
                x: px, y: py,
                vx: fl.mode === "fail" ? (rng() - 0.5) * 18 : (rng() - 0.5) * 32,
                vy: fl.mode === "fail" ? (12 + rng() * 24) : (-16 + rng() * 24),
                r: fl.mode === "fail" ? (1.8 + rng() * 1.1) : (1.3 + rng() * 0.8),
                col: col,
                grav: fl.mode === "fail" ? 310 : 65,
                age: 0,
                life: fl.mode === "fail" ? 0.58 : 0.34
              });
            }
          }

          if (fl.t >= fl.dur) {
            state.flights.splice(i, 1);
            handleFlightImpact(fl);
          }
        }

        for (var ii = state.impacts.length - 1; ii >= 0; ii--) {
          var imp = state.impacts[ii];
          imp.t += dt;
          if (imp.kind === "splat" && imp.drops) {
            for (var sd = 0; sd < imp.drops.length; sd++) {
              var dr = imp.drops[sd];
              dr.x += dr.vx * dt;
              dr.y += dr.vy * dt + dr.creep * dt;
              var damp = Math.exp(-dr.drag * dt);
              dr.vx *= damp;
              dr.vy *= damp;
            }
          }
          if (imp.t >= imp.dur) state.impacts.splice(ii, 1);
        }

        for (var pi = state.popups.length - 1; pi >= 0; pi--) {
          state.popups[pi].t += dt;
          if (state.popups[pi].t >= state.popups[pi].dur) state.popups.splice(pi, 1);
        }

        for (var dri = state.drops.length - 1; dri >= 0; dri--) {
          var dObj = state.drops[dri];
          dObj.age += dt;
          dObj.x += dObj.vx * dt;
          dObj.y += dObj.vy * dt;
          dObj.vy += dObj.grav * dt;
          if (dObj.age >= dObj.life) state.drops.splice(dri, 1);
        }

        for (var mi = state.motes.length - 1; mi >= 0; mi--) {
          var mt = state.motes[mi];
          mt.age += dt;
          mt.x += mt.vx * dt;
          mt.y += mt.vy * dt;
          if (mt.age >= mt.life) state.motes.splice(mi, 1);
        }
      }

      function render() {
        if (!ctx || state.W <= 0 || state.H <= 0) return;
        var pal = getPalette();
        ctx.clearRect(0, 0, state.W, state.H);

        // 1. Live thinking / tool runner
        if (state.runnerMode !== "idle" && state.anchorVisible) {
          var regKey = state.runnerMode === "thinking" ? "thinking" : "tool";
          var handler = MOTION_REGISTRY.get(regKey);
          if (handler && handler.draw) handler.draw(ctx, state, pal);
        }

        // 2. Drifting thought motes
        for (var mi = 0; mi < state.motes.length; mi++) {
          var mt = state.motes[mi];
          var ma = Math.sin((mt.age / mt.life) * Math.PI) * 0.72;
          if (ma > 0.01) {
            ctx.beginPath();
            ctx.arc(mt.x, mt.y, mt.r, 0, Math.PI * 2);
            ctx.fillStyle = rgba(mt.col, ma);
            ctx.fill();
          }
        }

        state.arrivals.forEach(function (a) {
          if (!a.visible) return;
          if (a.ink.width) paintSweep(ctx, a, a.ink);
          else paintArc(ctx, a, a.ink, state, pal);
        });
        drawSpawnFx(ctx);

        // 3. Active OK/FAIL flights
        for (var fi = 0; fi < state.flights.length; fi++) {
          var fl = state.flights[fi];
          var u = clamp(fl.t / fl.dur, 0, 1);
          var cat = pal[fl.catId] || pal.file;
          var col, hi, r, tailW, wobble;
          if (fl.mode === "fail") {
            var blendF = clamp(u * 1.4, 0, 1);
            col = mixRgb(cat.rgb, pal.fail.rgb, blendF);
            hi = mixRgb(cat.hi, pal.fail.hi, blendF);
            r = lerp(4.6, 3.0, u);
            tailW = lerp(2.8, 1.4, u);
            wobble = 0.75;
          } else {
            var blendO = clamp((u - 0.22) / 0.62, 0, 1);
            col = mixRgb(cat.rgb, pal.ok.rgb, blendO);
            hi = mixRgb(cat.hi, pal.ok.hi, blendO);
            r = lerp(5.4, 3.9, u);
            tailW = lerp(4.4, 2.6, u);
            wobble = 0.16;
          }
          if (fl.trail.length >= 2) {
            drawBrushTail(ctx, fl.trail, tailW, col, hi, fl.mode === "fail" ? 0.72 : 0.88, wobble);
          }
          var p0 = fl.trail.length >= 2 ? fl.trail[fl.trail.length - 2] : { x: fl.curX - 1, y: fl.curY };
          var ang = Math.atan2(fl.curY - p0.y, fl.curX - p0.x);
          var stretch = fl.mode === "fail" ? 1.06 : 1.24;
          drawPaintBlob(ctx, fl.curX, fl.curY, r, ang, stretch, col, hi, 0.96, fl.t * 14);
        }

        // 4. Impacts (OK absorption ring / FAIL compact splat)
        for (var ii = 0; ii < state.impacts.length; ii++) {
          var imp = state.impacts[ii];
          if (imp.entry) {
            if (!imp.entry.visible) continue;
            imp.x = imp.entry.x; imp.y = imp.entry.y;
          }
          var iu = clamp(imp.t / imp.dur, 0, 1);
          if (imp.kind === "okring") {
            var rOut = 4 + 17 * (1 - Math.pow(1 - iu, 2.4));
            var aOut = (1 - iu) * 0.82;
            ctx.save();
            ctx.beginPath();
            ctx.arc(imp.x, imp.y, rOut, 0, Math.PI * 2);
            ctx.strokeStyle = rgba(pal.ok.rgb, aOut);
            ctx.lineWidth = Math.max(0.8, 2.4 * (1 - iu));
            ctx.stroke();
            ctx.beginPath();
            ctx.arc(imp.x, imp.y, 4.5 * (1 - iu), 0, Math.PI * 2);
            ctx.fillStyle = rgba(pal.ok.hi, aOut * 0.72);
            ctx.fill();
            ctx.restore();
          } else if (imp.kind === "splat") {
            var grow = clamp(iu / 0.16, 0, 1);
            var fade = iu > 0.45 ? 1 - (iu - 0.45) / 0.55 : 1;
            drawSplat(ctx, imp.x, imp.y, 9.2 * (0.4 + 0.6 * grow), fade * 0.88, imp.seed, pal.fail.rgb, pal.fail.hi);
            for (var sd = 0; sd < imp.drops.length; sd++) {
              var dr = imp.drops[sd];
              ctx.beginPath();
              ctx.arc(dr.x, dr.y, dr.r, 0, Math.PI * 2);
              ctx.fillStyle = rgba(pal.fail.rgb, fade * 0.84);
              ctx.fill();
            }
          }
        }

        // 5. Flung droplets & micro-sparks
        for (var dri = 0; dri < state.drops.length; dri++) {
          var dObj = state.drops[dri];
          var da = clamp(1 - dObj.age / dObj.life, 0, 1);
          ctx.beginPath();
          ctx.arc(dObj.x, dObj.y, dObj.r * (0.45 + 0.55 * da), 0, Math.PI * 2);
          ctx.fillStyle = rgba(dObj.col, da * 0.88);
          ctx.fill();
        }

        // 6. RPG floating "+m" damage-number popups
        for (var pi = 0; pi < state.popups.length; pi++) {
          var pop = state.popups[pi];
          if (pop.entry) {
            if (!pop.entry.visible) continue;
            pop.x = pop.entry.x; pop.y = pop.entry.y;
          }
          var pu = clamp(pop.t / pop.dur, 0, 1);
          var riseY = pop.y - (8 + 20 * (1 - Math.pow(1 - pu, 2.2)));
          var popAlpha = pu < 0.14 ? (pu / 0.14) : (pu > 0.62 ? clamp(1 - (pu - 0.62) / 0.38, 0, 1) : 1);
          var scale = pu < 0.16 ? lerp(0.65, 1.16, pu / 0.16) : (pu < 0.30 ? lerp(1.16, 1.0, (pu - 0.16) / 0.14) : 1.0);
          var jx = pop.jitter ? Math.sin(pop.t * 58) * 1.6 * (1 - pu) : 0;
          var px = clamp(pop.x + jx, 22, Math.max(24, state.W - 24));
          ctx.save();
          ctx.translate(px, riseY);
          ctx.scale(scale, scale);
          ctx.font = "700 11.5px " + MONO_FONT;
          ctx.textAlign = "center";
          ctx.textBaseline = "middle";
          ctx.globalAlpha = popAlpha;
          var tw = ctx.measureText ? ctx.measureText(pop.text).width : 28;
          ctx.fillStyle = pal.popupBg;
          if (ctx.beginPath) {
            var bw = tw + 10, bh = 16, bx = -bw * 0.5, by = -bh * 0.5;
            ctx.beginPath();
            ctx.rect(bx, by, bw, bh);
            ctx.fill();
          }
          ctx.fillStyle = pop.hex;
          ctx.fillText(pop.text, 0, 0.5);
          ctx.restore();
        }
      }

      function tick(ts) {
        rafId = 0;
        if (!canAnimate() || !hasActiveWork()) {
          stopLoop();
          return;
        }
        var nowT = typeof ts === "number" && ts > 0 ? ts : perfNow();
        var dt = lastTs > 0 ? clamp((nowT - lastTs) / 1000, 0.001, 0.08) : (1 / 60);
        lastTs = nowT;
        if (geomDirty) measureGeometry();
        stepSim(dt);

        // Throttle canvas raster to 15fps when only thinking/sway is active.
        var drawKey = isHighFpsNeeded()
          ? String(nowT)
          : (state.runnerMode + ":" + state.catId + ":" + state.lastStepFrame + ":" + state.motes.length + ":" + state.W + "x" + state.H + ":" + Math.round(state.anchorX) + "," + Math.round(state.anchorY));
        if (drawKey !== lastDrawKey) {
          lastDrawKey = drawKey;
          render();
        }

        if (canAnimate() && hasActiveWork()) {
          if (isHighFpsNeeded()) {
            rafId = rafFn(tick);
          } else {
            // Sleep between low-rate frames; DOM syncs must keep this deadline.
            frameTimer = setTimeout(function () {
              frameTimer = 0;
              if (canAnimate() && hasActiveWork()) rafId = rafFn(tick);
              else stopLoop();
            }, Math.max(0, 1000 / 15 - (perfNow() - nowT)));
          }
        } else {
          stopLoop();
        }
      }

      function syncActivityDOM() {
        var liveReg = findLiveRegion();
        if (!liveReg || !liveReg.querySelector) return;
        var act = liveReg.querySelector(".clive .activity");
        if (!act) return;
        var cat = state.runnerMode === "thinking" ? "thinking" : (state.catId || "file");
        act.setAttribute("data-motion-cat", cat);
        var active = canAnimate() && state.runnerMode !== "idle";
        var muteBtn = act.querySelector("[data-motion-mute]");
        if (active) {
          act.setAttribute("data-motion-active", "1");
          act.removeAttribute("data-motion-fallback");
          if (!muteBtn && d && d.createElement) {
            muteBtn = d.createElement("button");
            muteBtn.type = "button";
            muteBtn.className = "d-motion-mute d-hold-btn";
            muteBtn.setAttribute("data-motion-mute", "1");
            muteBtn.setAttribute("data-hold-mode", "bar");
            muteBtn.textContent = tFn("js.motion.off", "Turn off motion");
            muteBtn.title = tFn("js.motion.off.title", "Hold 1s to turn off Extra Motion (re-enable in Settings)");
            muteBtn.setAttribute("aria-label", muteBtn.title);
            act.appendChild(muteBtn);
          }
        } else {
          act.removeAttribute("data-motion-active");
          act.setAttribute("data-motion-fallback", "1");
          if (muteBtn && muteBtn.parentNode) muteBtn.parentNode.removeChild(muteBtn);
        }
      }

      function readExactTurnTokens(clive) {
        return clive ? Math.max(0, parseInt(clive.getAttribute("data-turn-tokens") || "0", 10) || 0) : 0;
      }

      function observe(snap) {
        var phase = snap.phase || "";
        var tool = snap.tool || "";
        var done = snap.done || 0;
        var failed = snap.failed || 0;
        var turn = snap.turn || "";
        var exactTokens = snap.exactTokens || 0;
        var activityAt = snap.activityAt || 0;
        var hasActivity = !!snap.hasActivity;

        var now = nowFn();
        var settling = isReturnSettling(now);
        var age = activityAt > 0 ? Math.max(0, now - activityAt) : 0;
        var isAlreadyStale = activityAt > 0 && age >= staleMs;
        var remainingStaleMs = activityAt > 0 ? Math.max(0, staleMs - age) : staleMs;

        var changed = phase !== lastPhase || tool !== lastTool || done !== lastDone || failed !== lastFailed || exactTokens !== lastExactTokens || activityAt !== lastActivityAt || turn !== lastTurn;
        if (changed) {
          lastLiveStamp = now;
          stale = isAlreadyStale;
          if (stale) {
            clearStaleTimer();
            stopAllMotion();
          }
        } else if (!stale && isAlreadyStale) {
          stale = true;
          clearStaleTimer();
          stopAllMotion();
        }

        var completedCount = 0;
        if (!seeded || settling || (turn && turn !== lastTurn) || done < lastDone || failed < lastFailed) {
          seeded = true;
          lastTurn = turn;
          lastDone = done;
          lastFailed = failed;
          lastExactTokens = exactTokens;
        } else {
          var deltaDone = Math.max(0, done - lastDone);
          var deltaFailed = Math.max(0, failed - lastFailed);
          var totalDelta = deltaDone + deltaFailed;
          completedCount = totalDelta;
          var tokenDelta = exactTokens > lastExactTokens ? (exactTokens - lastExactTokens) : 0;
          if (exactTokens > lastExactTokens) lastExactTokens = exactTokens;
          if (totalDelta > 0 && !snap.hasRows) {
            var launchCat = lastTool ? classifyTool(lastTool) : (state.catId !== "thinking" ? state.catId : classifyTool(tool));
            var count = Math.min(3, totalDelta);
            // Explicit flight list: oks first, then fails; truncation keeps at least one of each kind present.
            var nFail = deltaFailed > 0 ? Math.max(1, Math.min(deltaFailed, count - (deltaDone > 0 ? 1 : 0))) : 0;
            var nOk = count - nFail;
            for (var c = 0; c < count; c++) {
              var isFail = c >= nOk;
              var isLast = c === count - 1;
              launchFlight(launchCat, isFail ? "fail" : "ok", isLast ? tokenDelta : 0);
            }
          }
          lastDone = done;
          lastFailed = failed;
          if (turn) lastTurn = turn;
        }

        var prevMode = state.runnerMode;
        if (hasActivity && phase === "thinking") {
          if (state.runnerMode !== "thinking") {
            state.runnerMode = "thinking";
            state.catId = "thinking";
            state.runnerT = 0;
            state.lastStepFrame = -1;
            state.swayTrail.length = 0;
            state.swayWeave.length = 0;
            state.popIn = null;
          }
          if (!stale && (changed || !staleTimer)) armStaleTimer(remainingStaleMs);
        } else if (hasActivity && phase === "tool") {
          var nextCat = classifyTool(tool);
          var newTool = state.runnerMode !== "sway" || tool !== lastTool || completedCount > 0;
          state.catId = nextCat;
          if (newTool) {
            state.runnerMode = "sway";
            state.runnerT = 0;
            state.lastStepFrame = -1;
            state.swayTrail.length = 0;
            state.swayWeave.length = 0;
            if (canAnimate() && !settling) {
              measureGeometry();
              spawnPopIn(getPalette()[nextCat] || getPalette().file, prevMode === "thinking");
            }
          }
          if (!stale && (changed || !staleTimer)) armStaleTimer(remainingStaleMs);
        } else {
          state.runnerMode = "idle";
          state.swayTrail.length = 0;
          state.swayWeave.length = 0;
          state.popIn = null;
          clearStaleTimer();
        }

        lastPhase = phase;
        lastTool = tool;
        lastActivityAt = activityAt;
        syncActivityDOM();
        ensureLoop();
      }

      function syncFromDOM() {
        var liveReg = findLiveRegion();
        var clive = liveReg && liveReg.querySelector ? liveReg.querySelector(".clive") : null;
        if (!clive) {
          observe({ phase: "idle", hasActivity: false });
          return;
        }
        observe({
          phase: clive.getAttribute("data-phase") || "",
          tool: clive.getAttribute("data-tool") || "",
          done: parseInt(clive.getAttribute("data-done") || "0", 10) || 0,
          failed: parseInt(clive.getAttribute("data-failed") || "0", 10) || 0,
          turn: clive.getAttribute("data-turn") || "",
          exactTokens: readExactTurnTokens(clive),
          activityAt: parseInt(clive.getAttribute("data-activity-at") || "0", 10) || 0,
          hasRows: !!clive.querySelector("summary.au-row"),
          hasActivity: !!(clive.querySelector && clive.querySelector(".activity"))
        });
      }

      function setEnabled(on) {
        var next = !!on;
        if (next === enabled) return;
        enabled = next;
        if (!enabled) {
          stopAllMotion();
        } else {
          var now = nowFn();
          var age = lastActivityAt > 0 ? Math.max(0, now - lastActivityAt) : 0;
          stale = lastActivityAt > 0 && age >= staleMs;
          if (stale) {
            clearStaleTimer();
            stopAllMotion();
          } else if (state.runnerMode !== "idle") {
            armStaleTimer(lastActivityAt > 0 ? Math.max(0, staleMs - age) : staleMs);
          }
        }
        syncActivityDOM();
        ensureLoop();
      }

      function setHidden(isHidden) {
        var next = !!isHidden;
        if (next === hidden) return;
        hidden = next;
        if (hidden) {
          returnQuietUntil = 0;
          stopAllMotion();
        } else {
          clearTransientParticles();
          seeded = false;
          returnQuietUntil = returnSettleMs > 0 ? nowFn() + returnSettleMs : 0;
          ensureLoop();
        }
      }

      function setReducedMotion(isReduced) {
        var next = !!isReduced;
        if (next === reducedMotion) return;
        reducedMotion = next;
        if (reducedMotion) stopAllMotion();
        syncActivityDOM();
        ensureLoop();
      }

      function relayout() {
        geomDirty = true;
        syncActivityDOM();
        ensureLoop();
      }

      // Single short clicks must NEVER turn off Extra Motion (accidental clicks
      // near the live thinking indicator are why this guard exists): the mute
      // pill is gated behind the shared 1-second press-and-hold controller
      // (WsHoldConfirm, injected into every frame before this bundle). Fail
      // closed when the controller is absent - a plain click then does nothing.
      var holdCtrl = null;
      if (win && win.WsHoldConfirm && typeof win.WsHoldConfirm.delegate === "function" && d && d.addEventListener) {
        holdCtrl = win.WsHoldConfirm.delegate(d, "[data-motion-mute]", {
          mode: "bar",
          duration: 1000,
          onConfirm: function () { setEnabled(false); onMute(); }
        });
      }

      function handleExtraMotionEvent(e) {
        if (e && e.detail && typeof e.detail.enabled === "boolean") setEnabled(e.detail.enabled);
      }

      function handleVisibilityEvent() {
        setHidden(!!(d && d.hidden) || (typeof shHidden !== "undefined" && !!shHidden));
      }

      function handleReducedMotionChange(e) {
        setReducedMotion(!!(e && e.matches));
      }

      if (d && d.addEventListener) {
        d.addEventListener("ws-extra-motion", handleExtraMotionEvent);
        d.addEventListener("visibilitychange", handleVisibilityEvent);
        d.addEventListener("ws-page-visibility", handleVisibilityEvent);
      }
      if (mql && mql.addEventListener) mql.addEventListener("change", handleReducedMotionChange);

      function seedHistory() { syncEntries([convoEl], false); scanSpawns([convoEl], false, null); }
      if (d && d.addEventListener) d.addEventListener("ws-history-page", seedHistory);
      function destroy() {
        clearStaleTimer();
        if (pulseTimer) { clearTimeout(pulseTimer); pulseTimer = 0; }
        stopAllMotion();
        if (d && d.removeEventListener) {
          d.removeEventListener("ws-history-page", seedHistory);
          d.removeEventListener("ws-extra-motion", handleExtraMotionEvent);
          d.removeEventListener("visibilitychange", handleVisibilityEvent);
          d.removeEventListener("ws-page-visibility", handleVisibilityEvent);
        }
        if (holdCtrl) holdCtrl.destroy();
        if (mql && mql.removeEventListener) mql.removeEventListener("change", handleReducedMotionChange);
        if (overlay && overlay.parentNode) overlay.parentNode.removeChild(overlay);
        else if (canvas && canvas.parentNode && !opts.canvas) canvas.parentNode.removeChild(canvas);
      }

      syncEntries([convoEl], false);
      scanSpawns([convoEl], false, null);
      return {
        spawnFX: spawnFX,
        pulseSpawnBadge: pulseSpawnBadge,
        spawnBlockReason: spawnBlockReason,
        lastSpawnFxAt: function () { return spawnFxLastAt; },
        syncEntries: syncEntries,
        observe: observe,
        syncFromDOM: syncFromDOM,
        setEnabled: setEnabled,
        setHidden: setHidden,
        setReducedMotion: setReducedMotion,
        relayout: relayout,
        measureGeometry: measureGeometry,
        launchFlight: launchFlight,
        stepFrame: function (dt) {
          if (!canAnimate() || !hasActiveWork()) { stopLoop(); return; }
          if (geomDirty) measureGeometry();
          stepSim(dt);
          render();
          if (!hasActiveWork()) stopLoop();
        },
        getState: function () {
          return {
            enabled: enabled,
            hidden: hidden,
            reducedMotion: reducedMotion,
            stale: stale,
            rafActive: rafId !== 0,
            rafId: rafId,
            runnerMode: state.runnerMode,
            catId: state.catId,
            arrivals: state.arrivals.map(function (a) { return a.kind; }),
            flights: state.flights.length,
            impacts: state.impacts.length,
            popups: state.popups.slice(),
            spawnFx: state.spawnFx.map(function (fx) { return fx.preset; }),
            targetX: state.targetX,
            targetY: state.targetY,
            anchorX: state.anchorX,
            anchorY: state.anchorY,
            canvasHidden: canvas ? !!canvas.hidden : true
          };
        },
        destroy: destroy
      };
    }

    // --- ws/do subagent spawn detection & decoration ---
    // A ws/do head (li.au-do-group > .au-do-head) owns the sibling
    // li.au-do-child rows sharing its data-do-id. Spawn children carry
    // data-sumi="spawn"; their ArgsPreview (pre.au-call-input) is raw input
    // JSON, possibly cut, or a one-line tool summary.
    var SPAWN_PRESETS = { a: "Quiet Ink", b: "Signal Flow", c: "Split Inspector" };

    // --- Butterfly-loop spawn swoop (pure geometry/timing; exported for tests) ---
    // Each spawned agent flies from the row's robot badge, sweeps right,
    // rises into an airy oval loop in the upper right, curls over its crest
    // back across the climb, then dives into #sbadge.
    var BUTTERFLY_DUR = 1.5;
    var BUTTERFLY_DUR_MIN = 1.35;
    var BUTTERFLY_DUR_MAX = 1.65;
    var BUTTERFLY_DELAY_MIN = .09;
    var BUTTERFLY_DELAY_MAX = .22;
    var BUTTERFLY_MAX = 4;
    var BUTTERFLY_LAND = .4;
    // Monotone cubic Hermite knots [u, progress, slope]: quick lift-off
    // (0..0.30), buoyant hover around the loop crest (0.30..0.62), and an
    // accelerating dive (0.62..1). Every segment meets the Fritsch-Carlson
    // bound, so progress never runs backwards.
    var BUTTERFLY_KNOTS = [[0, 0, 2], [.3, .42, .9], [.62, .66, .45], [1, 1, 1.7]];
    function butterflyTime(u, knots) {
      var K = knots || BUTTERFLY_KNOTS;
      u = u <= 0 ? 0 : u >= 1 ? 1 : u;
      for (var i = 0; i < K.length - 1; i++) {
        var a = K[i], b = K[i + 1];
        if (u > b[0]) continue;
        var h = b[0] - a[0], t = (u - a[0]) / h, t2 = t * t, t3 = t2 * t;
        return (2 * t3 - 3 * t2 + 1) * a[1] + (t3 - 2 * t2 + t) * h * a[2] + (-2 * t3 + 3 * t2) * b[1] + (t3 - t2) * h * b[2];
      }
      return 1;
    }
    // g: { x, y, tx, ty, bw, bh } start/end in canvas px; v: { dx, dy, dr }
    // per-swoop loop offsets. Returns an arc-length table of points kept
    // inside the canvas.
    function butterflyPath(g, v) {
      v = v || {};
      var W = Math.max(40, g.bw || 0), H = Math.max(40, g.bh || 0), pad = 10;
      var sx = clamp(g.x, pad, W - pad), sy = clamp(g.y, pad, H - pad);
      var ex = clamp(g.tx, pad, W - pad), ey = clamp(g.ty, pad, H - pad);
      // ecc stretches the loop vertically, lift tilts the entry climb,
      // rise scales the crest height, and curl < 1 opens the loop into a
      // high-crest swoop that does not cross itself.
      var ecc = v.ecc || 1.25, lift = v.lift == null ? .12 : v.lift, curl = v.curl == null ? 1 : v.curl;
      var R = clamp(W * .075, 20, 34) + (v.dr || 0);
      var rx = R, ry = R * ecc;
      var rise = clamp(H * .3, 70, 220) * (v.rise || 1);
      var cx = clamp(Math.max(sx, ex) - R * .2 + (v.dx || 0), Math.min(W - rx - pad, sx + 2 * R), W - rx - pad);
      var cy = clamp(Math.min(sy, ey) - rise + (v.dy || 0), ry + pad + 4, H - ry - pad);
      var ctrl = [
        [sx, sy],
        [sx + (cx - sx) * .45, sy - (sy - cy) * lift],
        [cx + rx * .95, cy + ry * .55],
        [cx + rx * .55, cy - ry * .85],
        [cx + rx * (.55 - .9 * curl), cy - ry * .95],
        [cx + rx * (.55 - 1.5 * curl), cy - ry * .05],
        [cx + rx * (.55 - .7 * curl), cy + ry * .85],
        [ex + (cx - ex) * .1, (cy + ry * .85 + ey) / 2],
        [ex, ey]
      ];
      var xs = [], ys = [], cum = [0], per = 12;
      for (var i = 0; i < ctrl.length - 1; i++) {
        var p0 = ctrl[Math.max(0, i - 1)], p1 = ctrl[i], p2 = ctrl[i + 1], p3 = ctrl[Math.min(ctrl.length - 1, i + 2)];
        for (var k = 0; k < per; k++) {
          var t = k / per, t2 = t * t, t3 = t2 * t;
          var bx = .5 * (2 * p1[0] + (-p0[0] + p2[0]) * t + (2 * p0[0] - 5 * p1[0] + 4 * p2[0] - p3[0]) * t2 + (-p0[0] + 3 * p1[0] - 3 * p2[0] + p3[0]) * t3);
          var by = .5 * (2 * p1[1] + (-p0[1] + p2[1]) * t + (2 * p0[1] - 5 * p1[1] + 4 * p2[1] - p3[1]) * t2 + (-p0[1] + 3 * p1[1] - 3 * p2[1] + p3[1]) * t3);
          xs.push(clamp(bx, pad, W - pad));
          ys.push(clamp(by, pad, H - pad));
        }
      }
      xs.push(ex); ys.push(ey);
      for (var j = 1; j < xs.length; j++) cum.push(cum[j - 1] + Math.hypot(xs[j] - xs[j - 1], ys[j] - ys[j - 1]));
      return { xs: xs, ys: ys, cum: cum, len: cum[cum.length - 1] || 0 };
    }
    // One randomized flight: duration, hover pacing (monotone Hermite
    // knots), loop geometry, flutter harmonics and wing rhythm. rng
    // defaults to Math.random; i > 0 offsets later butterflies.
    function butterflyFlight(rng, i) {
      var r = typeof rng === "function" ? rng : Math.random;
      var lerp = function (lo, hi) { return lo + (hi - lo) * r(); };
      var t1 = lerp(.27, .33), p1 = lerp(.4, .46), t2 = lerp(.58, .66);
      var p2 = p1 + (t2 - t1) * lerp(.5, .72);
      var d0 = p1 / t1, d1 = (p2 - p1) / (t2 - t1), d2 = (1 - p2) / (1 - t2);
      // Slopes within the Fritsch-Carlson bound keep progress monotone.
      var knots = [[0, 0, 1.4 * d0], [t1, p1, .7 * Math.min(d0, d1)], [t2, p2, .6 * Math.min(d1, d2)], [1, 1, 1.9 * d2]];
      var crest = r() < .25, side = i ? (i % 2 ? 1 : -1) : 0;
      return {
        dur: lerp(BUTTERFLY_DUR_MIN, BUTTERFLY_DUR_MAX),
        knots: knots,
        v: {
          dx: side * lerp(8, 22) + lerp(-10, 10), dy: lerp(-18, 16), dr: lerp(-5, 5),
          ecc: crest ? lerp(.9, 1.1) : lerp(1.05, 1.5), lift: lerp(.04, .26), rise: lerp(.82, 1.2),
          curl: crest ? lerp(.3, .5) : lerp(.8, 1.05)
        },
        flutter: { a1: lerp(2.5, 5), f1: lerp(1.6, 2.6), p1: lerp(0, 6.283), a2: lerp(1, 2.5), f2: lerp(3.1, 4.7), p2: lerp(0, 6.283) },
        wing: { hz: lerp(8.5, 11.5), phase: lerp(0, 6.283), breathe: lerp(.4, .9) }
      };
    }
    // Gap before the next butterfly of a multi-spawn.
    function butterflyGap(rng) {
      var r = typeof rng === "function" ? rng : Math.random;
      return BUTTERFLY_DELAY_MIN + (BUTTERFLY_DELAY_MAX - BUTTERFLY_DELAY_MIN) * r();
    }
    // butterflyPoint plus an air-drift offset along the normal: two
    // incommensurate sines enveloped by sin(pi*s)^1.4, so launch and
    // landing stay exact.
    function flutterPoint(path, s, fl) {
      var p = butterflyPoint(path, s);
      if (!fl) return p;
      var env = Math.pow(Math.sin(Math.PI * clamp(s, 0, 1)), 1.4);
      var off = env * (fl.a1 * Math.sin(Math.PI * 2 * fl.f1 * s + fl.p1) + fl.a2 * Math.sin(Math.PI * 2 * fl.f2 * s + fl.p2));
      p.x += -p.ay * off;
      p.y += p.ax * off;
      return p;
    }
    // Point and unit tangent at arc-length fraction s of a butterflyPath.
    function butterflyPoint(path, s) {
      var n = path.xs.length, target = clamp(s, 0, 1) * path.len, lo = 0, hi = n - 1;
      while (hi - lo > 1) {
        var mid = (lo + hi) >> 1;
        if (path.cum[mid] < target) lo = mid; else hi = mid;
      }
      var seg = path.cum[hi] - path.cum[lo], f = seg > 0 ? (target - path.cum[lo]) / seg : 0;
      var dx = path.xs[hi] - path.xs[lo], dy = path.ys[hi] - path.ys[lo], dl = Math.hypot(dx, dy) || 1;
      return { x: path.xs[lo] + dx * f, y: path.ys[lo] + dy * f, ax: dx / dl, ay: dy / dl };
    }
    function spawnPresetOf(p) {
      var r = typeof document !== "undefined" && document ? document.documentElement : null;
      p = String(p || (r && r.getAttribute && r.getAttribute("data-wsdp-preset")) || "b").toLowerCase();
      return SPAWN_PRESETS[p] ? p : "b";
    }
    function parseSpawnArgs(tool, text) {
      var src = String(text || "").trim();
      var info = { tool: String(tool || "").trim(), playbook: "", label: "", tier: "", count: 1, batch: false };
      var obj = null;
      if (src.charAt(0) === "{") {
        try { obj = JSON.parse(src); } catch (e) { obj = null; }
      }
      function pick(k) {
        if (obj && typeof obj[k] === "string") return obj[k].trim();
        var m = new RegExp('"' + k + '"\\s*:\\s*"((?:[^"\\\\]|\\\\.){1,160})').exec(src);
        return m ? m[1].replace(/\\(.)/g, "$1").trim() : "";
      }
      info.playbook = pick("playbook");
      info.label = pick("label");
      info.tier = pick("tier");
      if (/batch/i.test(info.tool) || /"agents"\s*:/.test(src)) {
        info.batch = true;
        var agents = obj && Array.isArray(obj.agents) ? obj.agents : null;
        info.count = agents ? Math.max(1, agents.length) : Math.max(1, (src.match(/"prompt"\s*:/g) || []).length);
        if (agents && agents[0] && typeof agents[0] === "object") {
          if (!info.playbook && typeof agents[0].playbook === "string") info.playbook = agents[0].playbook;
          if (!info.tier && typeof agents[0].tier === "string") info.tier = agents[0].tier;
        }
      }
      // A tool-summary preview is plain text (the label or playbook line).
      if (!obj && src && src.charAt(0) !== "{" && !info.label) info.label = src.slice(0, 80);
      return info;
    }
    function spawnInfoFromRow(row) {
      var det = row.parentNode;
      var pre = det && det.querySelector ? det.querySelector("pre.au-call-input") : null;
      var toolEl = row.querySelector(".au-tool"), pv = row.querySelector(".au-pv");
      var tool = toolEl ? (toolEl.getAttribute("title") || toolEl.textContent || "") : "";
      var text = pre ? pre.textContent : pv ? (pv.getAttribute("title") || pv.textContent || "") : "";
      var info = parseSpawnArgs(tool, text);
      info.call = row.getAttribute("data-call") || "";
      info.running = !!(row.classList && row.classList.contains("au-run"));
      info.failed = !!(row.classList && row.classList.contains("au-fail"));
      return info;
    }
    function cssIdent(s) {
      return typeof CSS !== "undefined" && CSS && CSS.escape ? CSS.escape(s) : String(s).replace(/["\\]/g, "\\$&");
    }
    function spawnHeadFor(li) {
      var id = li.getAttribute("data-do-id"), list = li.parentNode;
      if (!id) return null;
      var sel = '.au-do-head[data-do-group="' + cssIdent(id) + '"]';
      var head = list && list.querySelector ? list.querySelector(sel) : null;
      if (!head && typeof document !== "undefined" && document && typeof document.getElementById === "function") {
        var convo = document.getElementById("convo");
        head = convo ? convo.querySelector(sel) : null;
      }
      return head;
    }
    function groupSpawnRows(head) {
      var id = head.getAttribute("data-do-group"), li = head.parentNode, list = li && li.parentNode;
      if (!id || !list || !list.querySelectorAll) return [];
      var rows = [];
      list.querySelectorAll('.au-do-child[data-do-id] summary.au-row[data-sumi="spawn"]').forEach(function (row) {
        var child = row.closest(".au-do-child");
        if (child && child.getAttribute("data-do-id") === id) rows.push(row);
      });
      return rows;
    }
    function spawnEl(d, tag, cls, text, attrs) {
      var n = d.createElement(tag);
      n.className = cls;
      if (text != null) n.textContent = text;
      if (attrs) Object.keys(attrs).forEach(function (k) { if (attrs[k] != null) n.setAttribute(k, attrs[k]); });
      return n;
    }
    function spawnTitle(info) {
      return info.label || info.playbook || (info.batch ? "batch" : "agent");
    }
    // ws/do tool names across harnesses: do, ws/do, ws.do, ws_do, Claude's
    // mcp__<srv>__do, and Gemini's single-underscore mcp_<srv>_do.
    function isDoToolName(name) {
      return /^(?:mcp__[a-z0-9_-]+__|mcp_[a-z0-9_-]+_|ws[/._]|wsflow[/._])?do$/.test(String(name || "").trim().toLowerCase());
    }
    var SPAWN_CALL_RE = /\bagent[._]spawn(?:_playbook|_batch)?\s*\(/g;
    // A flat (ungrouped) ws/do call row carries either raw input JSON with
    // the script in "code", or only its one-line tool summary. Script calls
    // are counted exactly; a summary that mentions spawning infers one.
    function flatDoSpawnInfo(row) {
      var det = row.parentNode;
      var pre = det && det.querySelector ? det.querySelector("pre.au-call-input") : null;
      var pv = row.querySelector(".au-pv");
      var src = String(pre ? pre.textContent : pv ? (pv.getAttribute("title") || pv.textContent || "") : "").trim();
      var info = { tool: "ws/do", playbook: "", label: "", tier: "", count: 0, batch: false, inferred: false };
      var exact = spawnCountAttr([row, det, det && det.parentNode]);
      var code = "";
      if (src.charAt(0) === "{") {
        try {
          var obj = JSON.parse(src);
          code = obj && typeof obj.code === "string" ? obj.code : "";
        } catch (e) {
          var m = /"code"\s*:\s*"((?:[^"\\]|\\.)*)/.exec(src);
          code = m ? m[1].replace(/\\n/g, "\n").replace(/\\(.)/g, "$1") : "";
        }
      }
      // A hydrated data-spawn-count is authoritative: 0 means no spawn.
      if (exact === 0) return null;
      if (code) {
        var calls = code.match(SPAWN_CALL_RE) || [];
        if (!calls.length && exact < 0) return null;
        info.count = calls.length;
        info.batch = calls.some(function (c) { return /_batch/.test(c); });
        var pick = function (k) {
          var r = new RegExp("\\b" + k + "\\s*:\\s*[\"'`]([^\"'`\\n]{1,80})[\"'`]").exec(code);
          return r ? r[1].trim() : "";
        };
        info.playbook = pick("playbook");
        info.label = pick("label");
        info.tier = pick("tier");
      } else if (/\bagent[._]spawn|\bspawn(?:s|ed|ing)?\b|\bsub-?agents?\b/i.test(src)) {
        info.count = 1;
        info.inferred = true;
      } else if (exact < 0) {
        return null;
      }
      if (exact > 0) {
        info.count = exact;
        info.inferred = false;
      }
      info.call = row.getAttribute("data-call") || "";
      info.running = !!(row.classList && row.classList.contains("au-run"));
      info.failed = !!(row.classList && row.classList.contains("au-fail"));
      return info;
    }
    // First positive-or-zero data-spawn-count on els (hydrated by the
    // backend later); -1 when none carries one.
    function spawnCountAttr(els) {
      for (var i = 0; i < els.length; i++) {
        var e = els[i];
        var v = e && e.getAttribute ? e.getAttribute("data-spawn-count") : null;
        var n = v == null || v === "" ? NaN : parseInt(v, 10);
        if (isFinite(n) && n >= 0) return n;
      }
      return -1;
    }
    var MAX_INDIVIDUAL_BADGES = 5;
    var ROBOT_ICON = '<svg class="i" aria-hidden="true"><use href="#i-agents"></use></svg>';
    // A dimmed #sbadge-style robot pill per spawned agent (capped, with a
    // "+N" overflow pill); the cluster title names the count and who.
    function robotCluster(d, total, infos, inferred, preview) {
      var who = [];
      infos.forEach(function (i) {
        var w = i.playbook || i.label;
        if (w && who.indexOf(w) < 0 && who.length < 3) who.push(w);
      });
      var label = inferred
        ? "Subagent spawn (count from the call summary)"
        : total + " subagent spawn" + (total === 1 ? "" : "s");
      if (who.length) label += ": " + who.join(", ");
      var wrap = spawnEl(d, "span", "d-wsdp-robots", null, { role: "img", title: label, "aria-label": label, "data-wsdp-count": String(total), "data-wsdp-preview": preview ? "1" : null });
      var shown = Math.min(total, MAX_INDIVIDUAL_BADGES);
      for (var i = 0; i < shown; i++) {
        var pill = spawnEl(d, "span", "d-wsdp-robot", null, { "aria-hidden": "true" });
        pill.innerHTML = ROBOT_ICON;
        wrap.appendChild(pill);
      }
      if (total > shown) wrap.appendChild(spawnEl(d, "span", "d-wsdp-robot d-wsdp-robot-more", "+" + (total - shown), { "aria-hidden": "true" }));
      return wrap;
    }
    function decorateSpawnGroup(head, infos, owner) {
      var d = head.ownerDocument, li = owner || head.parentNode;
      if (!d || !li) return;
      var exact = spawnCountAttr([li, head, head.parentNode]);
      var total = exact > 0 ? exact : infos.reduce(function (n, i) { return n + i.count; }, 0);
      var inferred = exact <= 0 && infos.every(function (i) { return i.inferred; });
      var sig = total + "#" + infos.map(function (i) {
        return [i.call, i.playbook, i.label, i.tier, i.count, i.running ? 1 : 0, i.failed ? 1 : 0, i.inferred ? 1 : 0].join("|");
      }).join(";");
      var chips = head.querySelector(".d-wsdp-chips");
      if (li.getAttribute("data-wsdp-sig") === sig && chips) return;
      li.setAttribute("data-wsdp-spawn", String(total));
      li.setAttribute("data-wsdp-sig", sig);
      var content = head.querySelector(".row-content"), tool = head.querySelector(".au-tool");
      if (!chips && content) {
        chips = spawnEl(d, "span", "d-wsdp-chips");
        if (tool && tool.nextSibling) content.insertBefore(chips, tool.nextSibling);
        else content.appendChild(chips);
      }
      if (chips) {
        chips.textContent = "";
        chips.appendChild(robotCluster(d, total, infos, inferred, false));
        infos.slice(0, 3).forEach(function (i) {
          if (i.playbook) chips.appendChild(spawnEl(d, "span", "d-wsdp-chip", i.playbook, { "data-wsdp-kind": "playbook", title: "playbook" }));
          if (i.label && i.label !== i.playbook) chips.appendChild(spawnEl(d, "span", "d-wsdp-chip", i.label, { "data-wsdp-kind": "label", title: "label" }));
        });
        if (infos.length > 3) chips.appendChild(spawnEl(d, "span", "d-wsdp-chip", "+" + (infos.length - 3), { "data-wsdp-kind": "more" }));
      }
      var cards = li.querySelector(".d-wsdp-cards");
      if (!cards) {
        cards = spawnEl(d, "div", "d-wsdp-cards", null, { "aria-hidden": "true" });
        li.appendChild(cards);
      }
      cards.textContent = "";
      infos.slice(0, 8).forEach(function (i) {
        if (i.inferred) return;
        var card = spawnEl(d, "span", "d-wsdp-card", null, { "data-wsdp-state": i.failed ? "fail" : i.running ? "run" : "done" });
        card.appendChild(spawnEl(d, "span", "d-wsdp-card-dot"));
        card.appendChild(spawnEl(d, "b", "d-wsdp-card-name", spawnTitle(i)));
        var meta = [i.label && i.playbook ? i.playbook : "", i.tier, i.count > 1 ? "\u00d7" + i.count : ""].filter(Boolean).join(" \u00b7 ");
        if (meta) card.appendChild(spawnEl(d, "span", "d-wsdp-card-meta", meta));
        cards.appendChild(card);
      });
    }
    function decorateSpawnRow(row, info) {
      if (row.getAttribute("data-wsdp-spawn-row") && row.querySelector(".d-wsdp-rowchip")) return;
      var d = row.ownerDocument, content = row.querySelector(".row-content"), tool = row.querySelector(".au-tool");
      if (!d || !content) return;
      row.setAttribute("data-wsdp-spawn-row", info.batch ? "batch" : "1");
      var text = [info.playbook || info.label, info.tier, info.batch ? "\u00d7" + info.count : ""].filter(Boolean).join(" \u00b7 ");
      if (!text) return;
      var chip = spawnEl(d, "span", "d-wsdp-rowchip", text);
      if (tool && tool.nextSibling) content.insertBefore(chip, tool.nextSibling);
      else content.appendChild(chip);
    }
    var spawnSeen = new Set();
    // Decorates every spawning ws/do group or flat ws/do row under roots and
    // returns how many it decorated. Fresh arrivals of unseen spawn calls
    // fire one effect per group/row (at most two per sync).
    function scanSpawns(roots, fresh, eng) {
      var heads = new Map(), burst = [];
      (roots || []).forEach(function (root) {
        if (!root || !root.querySelectorAll) return;
        root.querySelectorAll('.au-do-child[data-do-id] summary.au-row[data-sumi="spawn"]').forEach(function (row) {
          var head = spawnHeadFor(row.closest(".au-do-child"));
          if (head && !heads.has(head)) heads.set(head, true);
        });
      });
      heads.forEach(function (_, head) {
        var rows = groupSpawnRows(head), infos = [], fresh0 = 0;
        rows.forEach(function (row) {
          var info = spawnInfoFromRow(row);
          infos.push(info);
          decorateSpawnRow(row, info);
          if (info.call && !spawnSeen.has(info.call)) {
            spawnSeen.add(info.call);
            fresh0 += info.count;
          }
        });
        if (!infos.length) return;
        decorateSpawnGroup(head, infos);
        if (fresh && fresh0) burst.push({ li: head.parentNode, count: fresh0 });
      });
      // Flat ws/do rows (no .au-do-group; e.g. Gemini mcp_ws_do) decorate
      // their own li and summary row.
      var flats = new Set(), flatCount = 0;
      (roots || []).forEach(function (root) {
        if (!root || !root.querySelectorAll) return;
        root.querySelectorAll("summary.au-row[data-call]").forEach(function (row) {
          var det = row.parentNode, li = det && det.parentNode, list = li && li.parentNode;
          if (!det || !det.classList || !det.classList.contains("au-call-details")) return;
          if (!li || li.tagName !== "LI" || li.hasAttribute("data-do-id")) return;
          if (!list || !list.classList || !list.classList.contains("au-calls")) return;
          var toolEl = row.querySelector(".au-tool");
          if (!toolEl || !isDoToolName(toolEl.getAttribute("title") || toolEl.textContent)) return;
          if (flats.has(row)) return;
          flats.add(row);
          var info = flatDoSpawnInfo(row);
          if (!info) return;
          flatCount++;
          li.setAttribute("data-wsdp-flat", "1");
          decorateSpawnGroup(row, [info], li);
          if (info.call && !spawnSeen.has(info.call)) {
            spawnSeen.add(info.call);
            if (fresh) burst.push({ li: li, count: info.count });
          }
        });
      });
      if (spawnSeen.size > 2048) {
        var drop = 512;
        spawnSeen.forEach(function (k) { if (drop-- > 0) spawnSeen.delete(k); });
      }
      if (eng && fresh) burst.slice(-2).forEach(function (b) { eng.spawnFX(b.li, null, { count: b.count }); });
      return heads.size + flatCount;
    }
    var subLast = { tree: -1, convlive: -1 };
    function readSubCount(name) {
      if (typeof document === "undefined" || !document || typeof document.querySelector !== "function") return -1;
      var el = document.querySelector(name === "tree" ? "#r-tree .ag-source[data-sub]" : "#r-convlive .clive[data-sub]");
      var n = el ? parseInt(el.getAttribute("data-sub"), 10) : NaN;
      return isFinite(n) ? n : -1;
    }
    function latestLiveSpawnGroup() {
      var live = typeof document !== "undefined" ? document.getElementById("r-convlive") : null;
      var g = live ? live.querySelectorAll("li[data-wsdp-spawn]") : [];
      return g.length ? g[g.length - 1] : null;
    }
    // Region hook: entries/convlive scan spawn rows; tree/convlive watch the
    // direct-subagent count for upward deltas. No name seeds silently.
    function syncSpawns(eng, name, rows, fresh) {
      var d = typeof document !== "undefined" ? document : null;
      if (!d) return;
      if (!name) {
        scanSpawns([d.getElementById("convo"), d.getElementById("r-convlive")], false, null);
        subLast.tree = readSubCount("tree");
        subLast.convlive = readSubCount("convlive");
        return;
      }
      if (name === "entries") scanSpawns(rows || [], fresh, eng);
      if (name === "convlive") scanSpawns([d.getElementById("r-convlive")], fresh, eng);
      if (name !== "tree" && name !== "convlive") return;
      var n = readSubCount(name), prev = subLast[name];
      subLast[name] = n;
      if (!eng || !fresh || prev < 0 || n <= prev) return;
      var last = eng.lastSpawnFxAt();
      if (last && Date.now() - last < 1600) return;
      eng.spawnFX(latestLiveSpawnGroup(), null, { count: n - prev });
    }
    function resetSpawns() {
      spawnSeen.clear();
      subLast.tree = -1;
      subLast.convlive = -1;
    }
    // Latest spawning ws/do li (grouped or flat), preferring one whose row
    // is on screen; null when none exists (the effect then anchors on the
    // live spinner or #sbadge, never on an unrelated row).
    function latestDoGroup() {
      var convo = typeof document !== "undefined" ? document.getElementById("convo") : null;
      if (!convo) return null;
      var g = convo.querySelectorAll(".au-calls > li[data-wsdp-spawn]");
      if (!g.length) return null;
      var vh = typeof window !== "undefined" && window.innerHeight ? window.innerHeight : 0;
      for (var i = g.length - 1; i >= 0 && vh; i--) {
        var row = g[i].querySelector(".au-do-head") || g[i].querySelector("summary.au-row");
        var r = row && row.getBoundingClientRect ? row.getBoundingClientRect() : null;
        if (r && r.height > 0 && r.top >= 0 && r.bottom <= vh) return g[i];
      }
      return g[g.length - 1];
    }
    // Temporarily shows n robot pills on li's cluster, restoring the real
    // cluster after the swoop (or on the next decoration pass).
    var robotPreviewTimer = 0;
    function previewRobots(li, n) {
      var real = li && li.querySelector ? li.querySelector(".d-wsdp-robots:not([data-wsdp-preview])") : null;
      if (!real || !real.parentNode || typeof setTimeout !== "function") return;
      li.querySelectorAll(".d-wsdp-robots[data-wsdp-preview]").forEach(function (old) { if (old.parentNode) old.parentNode.removeChild(old); });
      var tmp = robotCluster(real.ownerDocument, n, [], false, true);
      real.parentNode.insertBefore(tmp, real);
      real.hidden = true;
      if (robotPreviewTimer) clearTimeout(robotPreviewTimer);
      robotPreviewTimer = setTimeout(function () {
        robotPreviewTimer = 0;
        if (tmp.parentNode) tmp.parentNode.removeChild(tmp);
        real.hidden = false;
      }, Math.round((BUTTERFLY_DUR_MAX + BUTTERFLY_LAND + (Math.min(n, BUTTERFLY_MAX) - 1) * BUTTERFLY_DELAY_MAX) * 1000) + 600);
    }
    // Dev preview: replay the exact spawn effect on the latest ws/do group
    // (or the live anchor), under the same motion gates as live spawns.
    // opts.count overrides the row's own agent count and previews that many
    // robot badges on the row.
    function previewSpawnFX(preset, opts) {
      if (!singleton) return { ok: false, reason: "no-engine", target: "", count: 0 };
      var target = latestDoGroup();
      var own = target ? parseInt(target.getAttribute("data-wsdp-spawn"), 10) || 1 : 1;
      var n = opts && opts.count > 0 ? Math.min(9, Math.round(opts.count)) : own;
      if (target && n !== own) previewRobots(target, n);
      var ok = singleton.spawnFX(target, preset, { count: n, preview: true });
      return { ok: ok, reason: ok ? "" : singleton.spawnBlockReason(), target: target ? (target.getAttribute("data-wsdp-flat") ? "row" : "group") : "badge", count: n };
    }

    var singleton = null;
    function mount(opts) {
      if (singleton) singleton.destroy();
      singleton = createEngine(opts);
      singleton.syncFromDOM();
      return singleton;
    }
    function unmount() {
      if (singleton) singleton.destroy();
      singleton = null;
    }
    function getInstance() { return singleton; }

    return {
      classifyTool: classifyTool,
      MOTION_REGISTRY: MOTION_REGISTRY,
      PALETTES: PALETTES,
      TENSION_KEYS: TENSION_KEYS,
      warpTension: warpTension,
      warpFail: warpFail,
      evalHermite2D: evalHermite2D,
      buildOkFlightProfile: buildOkFlightProfile,
      buildFailFlightProfile: buildFailFlightProfile,
      createEngine: createEngine,
      mount: mount,
      unmount: unmount,
      getInstance: getInstance,
      SPAWN_PRESETS: SPAWN_PRESETS,
      spawnPresetOf: spawnPresetOf,
      parseSpawnArgs: parseSpawnArgs,
      isDoToolName: isDoToolName,
      scanSpawns: scanSpawns,
      syncSpawns: syncSpawns,
      resetSpawns: resetSpawns,
      previewSpawnFX: previewSpawnFX,
      MAX_INDIVIDUAL_BADGES: MAX_INDIVIDUAL_BADGES,
      BUTTERFLY_DUR: BUTTERFLY_DUR,
      butterflyTime: butterflyTime,
      butterflyFlight: butterflyFlight,
      butterflyGap: butterflyGap,
      flutterPoint: flutterPoint,
      butterflyPath: butterflyPath,
      butterflyPoint: butterflyPoint
    };
  })();

  if (typeof window !== "undefined") window.WsConvMotion = WsConvMotion;

  var convMotionEngine = null, convMotionSuspended = false;
  if (typeof onSessionReset === "function") onSessionReset(function () {
    convMotionSuspended = true;
    WsConvMotion.unmount();
    WsConvMotion.resetSpawns();
    convMotionEngine = null;
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    // Boot runs while swapping is still true, after incoming regions are bound.
    convMotionSuspended = false;
    convMotionSync();
  });
  function convMotionInit() {
    // Late syncs during fragment fetch must not remount the outgoing DOM.
    if (convMotionSuspended) return null;
    if (convMotionEngine) return convMotionEngine;
    if (typeof doc === "undefined" || !doc || !doc.getElementById("convo")) return null;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionInit") : null;
    try {
      convMotionEngine = WsConvMotion.mount({});
      return convMotionEngine;
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function convMotionSync(name, rows) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionSync") : null;
    try {
      var eng = convMotionInit();
      var fresh = !(typeof swapping !== "undefined" && swapping);
      if (eng) {
        if (name !== "tree") eng.syncFromDOM();
        if (name === "entries") eng.syncEntries(rows || [], fresh);
        if (name === "convlive") eng.syncEntries([doc.getElementById("r-convlive")], fresh);
      }
      // Spawn decoration does not depend on the engine; only the FX does.
      if (!convMotionSuspended) WsConvMotion.syncSpawns(eng, name, rows, fresh);
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function convMotionRelayout() {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionRelayout") : null;
    try {
      if (convMotionEngine) convMotionEngine.relayout();
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  if (typeof doc !== "undefined" && doc && doc.getElementById && doc.getElementById("convo")) {
    convMotionInit();
  }
