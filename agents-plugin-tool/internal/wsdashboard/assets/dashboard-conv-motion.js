  // WsConvMotion v2. Entry strokes and the thinking cloud share a single
  // canvas, frame budget and visibility gate. Counter-only snapshots retain
  // a single restrained in-place pulse at the live spinner when no individual
  // calls were published.
  var WsConvMotion = (function () {
    var STEP_FPS = 15;
    var STEP_DT = 1 / STEP_FPS;
    var SWAY_PERIOD = 1.68;
    var DEFAULT_STALE_MS = 90000; // wslive.StaleAfterBeats (3) * HeartbeatInterval (30s)
    var MONO_FONT = 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace';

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
    // mixRgb was deleted with the retired turn-token flights (4b9693e76b);
    // spawn butterfly rendering still blends palette tones through it.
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
      var hidden = opts.hidden !== undefined ? !!opts.hidden : (!!(d && d.hidden) || (typeof shHidden !== "undefined" && !!shHidden) || isAnimationPaused());
      var returnSettleMs = typeof opts.returnSettleMs === "number" && opts.returnSettleMs >= 0 ? opts.returnSettleMs : 1500;
      var returnQuietUntil = 0;
      var stale = false;
      var staleTimer = 0;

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
      var turnToolRows = 0; // fresh per-call rows seen since the current turn began

      var state = {
        W: 0, H: 0, dpr: 1,
        anchorX: 28, anchorY: 100, anchorVisible: false,
        runnerMode: "idle", // "idle" | "thinking" | "sway"
        catId: "file",
        runnerT: 0,
        lastStepFrame: -1,
        swayTrail: [],
        swayWeave: [],
        popIn: null,
        arrivals: [],
        impacts: [],
        popups: [],
        drops: [],
        motes: [],
        spawnFx: [],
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
          state.arrivals.length > 0 ||
          state.impacts.length > 0 ||
          state.popups.length > 0 ||
          state.drops.length > 0 ||
          state.motes.length > 0 ||
          state.spawnFx.length > 0 ||
          state.popIn !== null;
      }

      function isHighFpsNeeded() {
        return state.arrivals.length > 0 ||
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
        state.impacts.length = 0;
        state.popups.length = 0;
        state.drops.length = 0;
        state.motes.length = 0;
        state.spawnFx.length = 0;
        state.swayTrail.length = 0;
        state.swayWeave.length = 0;
        state.popIn = null;
        // Spawn WAAPI pulses, the preview robot-badge timer and a pending
        // preview measurement die with the canvas particles (hide, pause,
        // stale, disable, reduced motion, destroy).
        cancelSpawnAnims();
        cancelSpawnPreview();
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
        if (fresh && row.matches && row.matches("summary.au-row, .au-do-head")) turnToolRows++;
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
      // Every spawn WAAPI pulse is retained here until it finishes, so hide,
      // pause, reset, conversation switch and destroy can cancel it.
      // Keyframes animate transform/opacity only (compositor-only motion).
      var spawnAnims = new Set();
      function oneShot(el, frames, timing) {
        if (!el || typeof el.animate !== "function") return null;
        var anim = null;
        try { anim = el.animate(frames, timing); } catch (e) { return null; }
        if (!anim) return null;
        spawnAnims.add(anim);
        var drop = function () { spawnAnims.delete(anim); };
        anim.onfinish = drop;
        anim.oncancel = drop;
        return anim;
      }
      function cancelSpawnAnims() {
        if (!spawnAnims.size) return;
        var live = Array.from(spawnAnims);
        spawnAnims.clear();
        live.forEach(function (a) { try { a.cancel(); } catch (e) { /* already gone */ } });
      }
      function pulseSpawnBadge(preset, delayMs) {
        if (spawnBlockReason()) return false;
        var badge = d && d.getElementById ? d.getElementById("sbadge") : null;
        if (!badge || badge.hidden) return false;
        preset = spawnPresetOf(preset);
        var frames = preset === "a"
          ? [{ opacity: 1, transform: "scale(1)" }, { opacity: .62, transform: "scale(1.04)", offset: .4 }, { opacity: 1, transform: "scale(1)" }]
          : preset === "c"
          ? [{ transform: "scale(1)" }, { transform: "scale(1.24)", offset: .28 }, { transform: "scale(.95)", offset: .62 }, { transform: "scale(1)" }]
          : [{ transform: "scale(1)", opacity: 1 }, { transform: "scale(1.1)", opacity: .78, offset: .32 }, { transform: "scale(.98)", opacity: 1, offset: .7 }, { transform: "scale(1)", opacity: 1 }];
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
      // A: the row breathes (opacity); B: the robot badges the butterflies
      // launch from kick and pop; C: the row hops.
      function pulseSpawnGroup(group, preset) {
        var head = spawnHeadEl(group);
        if (!head) return;
        var bots = preset === "b" && head.querySelector ? head.querySelector(".d-wsdp-robots:not([hidden])") : null;
        var frames = preset === "a"
          ? [{ opacity: 1 }, { opacity: .55, offset: .3 }, { opacity: 1 }]
          : preset === "c"
          ? [{ transform: "translateY(0)" }, { transform: "translateY(-1.5px)", offset: .3 }, { transform: "translateY(0)" }]
          : bots
          // The gutter robot is centered with translateY(-50%); keep it in
          // every keyframe so the pulse never drops the icon off its row.
          ? [{ transform: "translateY(-50%) scale(1)", opacity: 1 }, { transform: "translateY(-50%) scale(1.18)", opacity: .7, offset: .18 }, { transform: "translateY(-50%) scale(1)", opacity: 1 }]
          : [{ transform: "translateX(0)" }, { transform: "translateX(3px)", offset: .18 }, { transform: "translateX(0)" }];
        oneShot(bots || head, frames, { duration: preset === "c" ? 420 : 950, easing: "cubic-bezier(.22,1,.36,1)" });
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
        var motion = spawnMotionOf(info && info.motion);
        for (var i = 0; i < n; i++) {
          if (i) delay += butterflyGap(rng, motion);
          var fl = butterflyFlight(rng, i, motion);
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
      // Light theme neon keeps darker, saturated edges and a fainter halo so
      // the butterfly does not wash out on a pale surface.
      var SPAWN_COLORS = {
        light: {
          violet: [98, 86, 214], blue: [45, 105, 214], hi: [176, 164, 250], spark: [190, 112, 32],
          wing: {
            edge: [74, 32, 196], hindEdge: [176, 20, 124], fill: [124, 92, 246], hindFill: [214, 92, 196],
            glow: [92, 60, 230], body: [36, 22, 84], core: [124, 92, 246],
            glowAlpha: .2, glowWidth: 3, fillAlpha: .3, edgeWidth: 1.25
          }
        },
        dark: {
          violet: [168, 152, 255], blue: [112, 172, 255], hi: [232, 226, 255], spark: [255, 204, 128],
          wing: {
            edge: [118, 240, 255], hindEdge: [255, 128, 236], fill: [150, 128, 255], hindFill: [214, 120, 255],
            glow: [150, 200, 255], body: [244, 240, 255], core: [255, 255, 255],
            glowAlpha: .3, glowWidth: 3.6, fillAlpha: .38, edgeWidth: 1.1
          }
        }
      };
      function spawnColors() {
        return getPalette() === PALETTES.light ? SPAWN_COLORS.light : SPAWN_COLORS.dark;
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
      // Traces one wing outline (a BFLY_* shape) of a butterfly centered at
      // (cx, cy) heading along the unit vector (ax, ay). Unit-space x spans
      // the wing normal (-ay, ax), scaled by side (+1/-1) and the flap's
      // apparent width; -y runs along the heading. Affine, so transformed
      // bezier control points trace the exact transformed outline.
      function traceWing(c, shape, side, flap, S, cx, cy, ax, ay) {
        var kx = side * flap * S, nx = -ay, ny = ax;
        c.moveTo(cx + shape[0] * kx * nx - shape[1] * S * ax, cy + shape[0] * kx * ny - shape[1] * S * ay);
        for (var i = 2; i + 5 < shape.length; i += 6) {
          c.bezierCurveTo(
            cx + shape[i] * kx * nx - shape[i + 1] * S * ax, cy + shape[i] * kx * ny - shape[i + 1] * S * ay,
            cx + shape[i + 2] * kx * nx - shape[i + 3] * S * ax, cy + shape[i + 2] * kx * ny - shape[i + 3] * S * ay,
            cx + shape[i + 4] * kx * nx - shape[i + 5] * S * ax, cy + shape[i + 4] * kx * ny - shape[i + 5] * S * ay);
        }
        c.closePath();
      }
      // One fluttering neon butterfly: a soft halo stroke under every wing,
      // filled forewings and hindwings with crisp edge strokes in two neon
      // tones, then the body, antennae and a bright thorax core. flap and
      // hindFlap are apparent wing widths (0..1] around the body axis.
      function drawButterfly(c, cx, cy, ax, ay, S, flap, hindFlap, wing, A) {
        if (A <= .01 || S <= 0) return;
        c.lineJoin = "round";
        c.beginPath();
        traceWing(c, BFLY_FORE, 1, flap, S, cx, cy, ax, ay);
        traceWing(c, BFLY_FORE, -1, flap, S, cx, cy, ax, ay);
        traceWing(c, BFLY_HIND, 1, hindFlap, S, cx, cy, ax, ay);
        traceWing(c, BFLY_HIND, -1, hindFlap, S, cx, cy, ax, ay);
        c.lineWidth = wing.glowWidth;
        c.strokeStyle = rgba(wing.glow, wing.glowAlpha * A);
        c.stroke();

        c.beginPath();
        traceWing(c, BFLY_FORE, 1, flap, S, cx, cy, ax, ay);
        traceWing(c, BFLY_FORE, -1, flap, S, cx, cy, ax, ay);
        c.fillStyle = rgba(wing.fill, wing.fillAlpha * A);
        c.fill();
        c.lineWidth = wing.edgeWidth;
        c.strokeStyle = rgba(wing.edge, .95 * A);
        c.stroke();

        c.beginPath();
        traceWing(c, BFLY_HIND, 1, hindFlap, S, cx, cy, ax, ay);
        traceWing(c, BFLY_HIND, -1, hindFlap, S, cx, cy, ax, ay);
        c.fillStyle = rgba(wing.hindFill, wing.fillAlpha * A);
        c.fill();
        c.lineWidth = wing.edgeWidth;
        c.strokeStyle = rgba(wing.hindEdge, .92 * A);
        c.stroke();

        // Body along the heading, antennae curling forward from the head.
        var nx = -ay, ny = ax, hx = cx + ax * .78 * S, hy = cy + ay * .78 * S;
        c.beginPath();
        c.moveTo(hx, hy);
        c.lineTo(cx - ax * .9 * S, cy - ay * .9 * S);
        c.lineWidth = 1.6;
        c.strokeStyle = rgba(wing.body, .95 * A);
        c.stroke();
        c.beginPath();
        for (var side = -1; side <= 1; side += 2) {
          c.moveTo(hx, hy);
          c.quadraticCurveTo(
            cx + nx * side * .08 * S + ax * 1.22 * S, cy + ny * side * .08 * S + ay * 1.22 * S,
            cx + nx * side * .36 * S + ax * 1.36 * S, cy + ny * side * .36 * S + ay * 1.36 * S);
        }
        c.lineWidth = .8;
        c.strokeStyle = rgba(wing.edge, .85 * A);
        c.stroke();
        dotAt(c, cx + ax * .2 * S, cy + ay * .2 * S, 1.3, wing.core, .9 * A);
      }
      // One butterfly swoop: a tapered ribbon trail with alpha falloff, the
      // fluttering neon butterfly oriented along the flight tangent, then a
      // landing ring (or a tiny dissolve when the badge sits outside the
      // canvas).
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
          // The butterfly emerges small from the robot badges, flies full
          // size, and folds slightly smaller as it dives into #sbadge. Its
          // heading banks a little around the flight tangent.
          var h = flutterPoint(path, p, fl);
          var ph = wing ? wing.phase : 0;
          var S = BFLY_SIZE * (.55 + .45 * easeOut(u / .12)) * (u > .9 ? 1 - .35 * (u - .9) / .1 : 1);
          var bank = .12 * Math.sin(tau * 2.3 + ph), cb = Math.cos(bank), sb = Math.sin(bank);
          var hax = h.ax * cb - h.ay * sb, hay = h.ax * sb + h.ay * cb;
          var beat = butterflyBeat(tau, wing);
          // Keep every wingtip, antenna and halo inside the canvas.
          var R = BFLY_EXTENT * S + 2;
          var bx = state.W > 2 * R ? clamp(h.x, R, state.W - R) : h.x;
          var by = state.H > 2 * R ? clamp(h.y, R, state.H - R) : h.y;
          drawButterfly(c, bx, by, hax, hay, S, butterflyWingFlap(beat), butterflyWingFlap(beat - .07), spawnColors().wing, A);
          return;
        }
        var ex = path.xs[path.xs.length - 1], ey = path.ys[path.ys.length - 1];
        if (fx.badgeIn) {
          ringAt(c, ex, ey, 4 + 13 * easeOut(land), 1.6 * (1 - land) + .4, tone.head, (1 - land) * .85 * tone.alpha);
          if (sw.v && sw.v.motion === "m4") {
            // Breeze Hop: a subtle four-ray arrival sparkle.
            var sc = spawnColors();
            for (var q = 0; q < 4; q++) {
              var qa = Math.PI / 4 + q * Math.PI / 2, q0 = 3 + 7 * easeOut(land), q1 = q0 + 3.5 * (1 - land);
              c.beginPath();
              c.moveTo(ex + Math.cos(qa) * q0, ey + Math.sin(qa) * q0);
              c.lineTo(ex + Math.cos(qa) * q1, ey + Math.sin(qa) * q1);
              c.lineWidth = 1.3;
              c.strokeStyle = rgba(q % 2 ? sc.spark : sc.hi, (1 - land) * .9 * tone.alpha);
              c.stroke();
            }
          }
          return;
        }
        for (var j = 0; j < 5; j++) {
          var ang = Math.PI + (j + .5) * Math.PI / 5, rr = 3 + 9 * easeOut(land);
          // The badge sits off-canvas here, so keep the dissolve inside.
          dotAt(c, clamp(ex + Math.cos(ang) * rr, 1.2, Math.max(1.2, state.W - 1.2)), clamp(ey + Math.sin(ang) * rr, 1.2, Math.max(1.2, state.H - 1.2)), 1.2, tone.head, (1 - land) * .7 * tone.alpha);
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

      // Single batched DOM measurement pass (reads only, zero interleaved writes).
      function measureGeometry() {
        geomDirty = false;
        if (!canvas || !canvas.getBoundingClientRect) { state.anchorVisible = false; return; }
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

        // The anchor comes first, against this pass's measured height:
        // measureSpawnFx falls back to it when no spawning row is on screen.
        if (anchorRect && anchorRect.width > 0) {
          state.anchorX = anchorRect.left + anchorRect.width * 0.5 - baseRect.left;
          state.anchorY = anchorRect.top + anchorRect.height * 0.5 - baseRect.top;
          state.anchorVisible = state.anchorY > -40 && state.anchorY < h + 40;
        } else {
          state.anchorVisible = false;
        }

        measureEntries(baseRect);
        measureSpawnFx(baseRect);

        // Writes last: apply the canvas backing resize only when dimensions
        // changed, after every read above.
        if (w > 0 && h > 0 && (state.W !== w || state.H !== h || state.dpr !== dpr)) {
          state.W = w;
          state.H = h;
          state.dpr = dpr;
          canvas.width = Math.round(w * dpr);
          canvas.height = Math.round(h * dpr);
          if (ctx && ctx.setTransform) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
        }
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

      // Counter-only completion feedback: one compact ring on the live spinner.
      // Never travels, never targets other rows, never fires offscreen.
      function pulseAnchor(mode) {
        if (!canAnimate()) return false;
        measureGeometry();
        if (!state.anchorVisible) return false;
        state.impacts = state.impacts.filter(function (imp) { return imp.entry; });
        state.impacts.push({
          kind: "okring", x: state.anchorX, y: state.anchorY, t: 0, dur: 0.46,
          fail: mode === "fail"
        });
        return true;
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

        for (var ii = state.impacts.length - 1; ii >= 0; ii--) {
          var imp = state.impacts[ii];
          imp.t += dt;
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

        // 3. Impact rings (arrival landing / counter-only anchor pulse)
        for (var ii = 0; ii < state.impacts.length; ii++) {
          var imp = state.impacts[ii];
          if (imp.entry) {
            if (!imp.entry.visible) continue;
            imp.x = imp.entry.x; imp.y = imp.entry.y;
          }
          var iu = clamp(imp.t / imp.dur, 0, 1);
          if (imp.kind === "okring") {
            var rc = imp.fail ? pal.fail : pal.ok;
            var rOut = 4 + 17 * (1 - Math.pow(1 - iu, 2.4));
            var aOut = (1 - iu) * 0.82;
            ctx.save();
            ctx.beginPath();
            ctx.arc(imp.x, imp.y, rOut, 0, Math.PI * 2);
            ctx.strokeStyle = rgba(rc.rgb, aOut);
            ctx.lineWidth = Math.max(0.8, 2.4 * (1 - iu));
            ctx.stroke();
            ctx.beginPath();
            ctx.arc(imp.x, imp.y, 4.5 * (1 - iu), 0, Math.PI * 2);
            ctx.fillStyle = rgba(rc.hi, aOut * 0.72);
            ctx.fill();
            ctx.restore();
          }
        }

        // 4. Pop-in sparks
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

        // A finished turn must not leave later (possibly turnless) turns suppressed.
        if (phase === "idle" && lastPhase !== "idle") turnToolRows = 0;
        var completedCount = 0;
        if (!seeded || settling || (turn && turn !== lastTurn) || done < lastDone || failed < lastFailed) {
          seeded = true;
          if (turn !== lastTurn) turnToolRows = 0;
          lastTurn = turn;
          lastDone = done;
          lastFailed = failed;
          lastExactTokens = exactTokens;
        } else {
          var deltaDone = Math.max(0, done - lastDone);
          var deltaFailed = Math.max(0, failed - lastFailed);
          completedCount = deltaDone + deltaFailed;
          if (exactTokens > lastExactTokens) lastExactTokens = exactTokens;
          // Counter-only feedback: skip when per-call rows already animated this
          // turn. Failures still pulse once (arrivals paint every tool in ok ink).
          var rowsCovered = snap.hasRows || turnToolRows > 0;
          if (deltaFailed > 0) pulseAnchor("fail");
          else if (deltaDone > 0 && !rowsCovered) pulseAnchor("ok");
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

      // The page-visibility pause (:root[data-animation-paused], announced by
      // ws-page-visibility) suspends motion like a hidden tab does.
      function handleVisibilityEvent() {
        setHidden(!!(d && d.hidden) || (typeof shHidden !== "undefined" && !!shHidden) || isAnimationPaused());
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
        // Drops in-flight spawn butterflies and their WAAPI pulses (reset).
        cancelSpawnFx: function () {
          cancelSpawnAnims();
          state.spawnFx.length = 0;
          ensureLoop();
        },
        syncEntries: syncEntries,
        observe: observe,
        syncFromDOM: syncFromDOM,
        setEnabled: setEnabled,
        setHidden: setHidden,
        setReducedMotion: setReducedMotion,
        relayout: relayout,
        measureGeometry: measureGeometry,
        pulseAnchor: pulseAnchor,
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
            impacts: state.impacts.length,
            popups: state.popups.slice(),
            spawnFx: state.spawnFx.map(function (fx) { return fx.preset; }),
            spawnAnims: spawnAnims.size,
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
    // Butterfly silhouette in unit body space (head toward -y, right wings
    // toward +x, mirrored for the left): one closed cubic-bezier outline per
    // wing, [x0, y0, (c1x, c1y, c2x, c2y, x, y) x2]. Forewings are the large
    // pointed upper pair, hindwings the smaller rounded lower pair; their
    // roots meet at the body, so the notch between them reads at any flap.
    var BFLY_FORE = [.06, -.12, .26, -.92, .98, -1.1, 1.02, -.62, 1.05, -.3, .62, -.02, .07, .04];
    var BFLY_HIND = [.07, .1, .55, .02, .86, .36, .66, .74, .5, .98, .2, .86, .05, .42];
    // Farthest unit-space reach of any control point (wingtips, antennae).
    var BFLY_EXTENT = 1.5;
    // Half-wingspan in px at full size.
    var BFLY_SIZE = 7.5;
    // Wing-beat phase in cycles at tau seconds into a flight: the flight's
    // own flap rate with a slow phase wobble, so the cadence never ticks
    // like a metronome and no two butterflies beat in sync.
    function butterflyBeat(tau, wing) {
      var w = wing || {}, ph = w.phase || 0;
      return tau * (w.flap || 6.2) + ph / (Math.PI * 2) + (w.jitter || 0) * Math.sin(Math.PI * 2 * (w.jitterHz || 1.3) * tau + ph);
    }
    // Apparent wing width (0.18..1) at a beat phase in cycles: a quick
    // accelerating downstroke folds the wings in the first 34% of a cycle,
    // then a slower eased upstroke spreads them again (not a sine).
    function butterflyWingFlap(beat) {
      var p = beat - Math.floor(beat), k;
      if (p < .34) {
        k = Math.pow(p / .34, 1.6);
      } else {
        var r = (p - .34) / .66;
        k = 1 - r * r * (3 - 2 * r);
      }
      return 1 - .82 * k;
    }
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
    // PHASE 2: keep only the owner-selected trajectory. Dev preview motion
    // candidates as Catmull-Rom control points in a chord frame: s runs
    // along start->target, h along the upward chord normal; fan offsets
    // later butterflies of a multi-spawn so a flock never shares a line.
    var SPAWN_MOTIONS = { m1: 1, m2: 1, m3: 1, m4: 1 };
    function motionCtrl(m, sx, sy, ex, ey, v) {
      var dx = ex - sx, dy = ey - sy, L = Math.hypot(dx, dy);
      if (!SPAWN_MOTIONS[m] || !(L > 1)) return null;
      var ux = dx / L, uy = dy / L, nx = -uy, ny = ux;
      if (ny > 0 || (ny === 0 && nx < 0)) { nx = -nx; ny = -ny; }
      var fan = v.fan || 0;
      var P = function (s, h) { return [sx + ux * s * L + nx * h, sy + uy * s * L + ny * h]; };
      var Q = function (along, h) { return [sx + ux * along + nx * h, sy + uy * along + ny * h]; };
      var a;
      if (m === "m1") {
        // Flutter Rise: lifts off the icon, crests, crosses the chord and
        // eases back up into the target (an S), plus a lateral weave.
        a = clamp(L * .16, 22, 80);
        return [P(0, 0), P(.05, a * .55 + fan * .4), P(.27, a + fan), P(.5, a * .2 + fan * .5), P(.74, -a * .32 + fan * .3), P(.92, -a * .1), P(1, 0)];
      }
      if (m === "m2") {
        // Silk Glide: one clean sweeping arc with a soft landing flare.
        a = clamp(L * .2, 26, 110);
        return [P(0, 0), P(.28, a * .8 + fan), P(.6, a * .8 + fan * .6), P(.88, a * .26 + fan * .2), P(1, 0)];
      }
      if (m === "m3") {
        // Spiral Lift: a small takeoff loop over the icon, then a crisp
        // upward arc darting to the target.
        var r = clamp(L * .05, 9, 16);
        a = clamp(L * .22, 30, 110);
        return [Q(0, 0), Q(r * 1.2, r * .9), Q(r * .4, r * 2.4), Q(-r * .9, r * 1.6), Q(-r * .3, r * .5), Q(r * 1.5, r * 1.2 + fan * .3), P(.45, a + fan), P(.8, a * .55 + fan * .5), P(1, 0)];
      }
      // m4 Breeze Hop: a quick low hop that never lingers over text.
      a = clamp(L * .07, 8, 26);
      return [P(0, 0), P(.3, a * .9 + fan * .5), P(.66, a + fan * .4), P(1, 0)];
    }
    function butterflyPath(g, v) {
      v = v || {};
      var W = Math.max(40, g.bw || 0), H = Math.max(40, g.bh || 0), pad = 10;
      var sx = clamp(g.x, pad, W - pad), sy = clamp(g.y, pad, H - pad);
      var ex = clamp(g.tx, pad, W - pad), ey = clamp(g.ty, pad, H - pad);
      var ctrl = v.motion ? motionCtrl(v.motion, sx, sy, ex, ey, v) : null;
      if (!ctrl) {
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
      }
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
    function butterflyFlight(rng, i, motion) {
      var r = typeof rng === "function" ? rng : Math.random;
      var lerp = function (lo, hi) { return lo + (hi - lo) * r(); };
      if (motion && SPAWN_MOTIONS[motion]) return motionFlight(motion, i, lerp);
      var t1 = lerp(.27, .33), p1 = lerp(.4, .46), t2 = lerp(.58, .66);
      var p2 = p1 + (t2 - t1) * lerp(.5, .72);
      var d0 = p1 / t1, d1 = (p2 - p1) / (t2 - t1), d2 = (1 - p2) / (1 - t2);
      // Slopes within the Fritsch-Carlson bound keep progress monotone.
      var knots = [[0, 0, 1.4 * d0], [t1, p1, .7 * Math.min(d0, d1)], [t2, p2, .6 * Math.min(d1, d2)], [1, 1, 1.9 * d2]];
      var crest = r() < .25, side = i ? (i % 2 ? 1 : -1) : 0;
      var flight = {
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
      // Wing-beat rhythm (butterflyBeat): flap rate in Hz plus a slow phase
      // wobble. Drawn last so earlier per-seed flight fields keep their draws.
      flight.wing.flap = lerp(5.4, 7.4);
      flight.wing.jitter = lerp(.04, .12);
      flight.wing.jitterHz = lerp(.9, 1.8);
      return flight;
    }
    // Dev preview motion flights (see motionCtrl). Every knot table stays
    // inside the Fritsch-Carlson bound, so progress is monotone.
    function motionFlight(m, i, lerp) {
      var side = i ? (i % 2 ? 1 : -1) * Math.ceil(i / 2) : 0;
      var spec = m === "m1"
        ? { dur: [1.15, 1.3], knots: [[0, 0, 1.2], [.5, .52, 1.05], [1, 1, .8]], a1: [3.5, 6], f1: [2.2, 3.2], a2: [1, 2], f2: [4, 5.5], flap: [5.5, 6.5] }
        : m === "m2"
        ? { dur: [1, 1.15], knots: [[0, 0, 2.2], [.55, .8, .7], [1, 1, .25]], a1: [.5, 1.1], f1: [1.2, 1.8], a2: [.2, .5], f2: [2.5, 3.5], flap: [4.6, 5.4] }
        : m === "m3"
        ? { dur: [1.2, 1.35], knots: [[0, 0, 1.6], [.38, .4, .75], [1, 1, 1.4]], a1: [1, 2], f1: [1.6, 2.4], a2: [.4, 1], f2: [3.2, 4.2], flap: [6.5, 7.5] }
        : { dur: [.48, .55], knots: [[0, 0, 1.5], [1, 1, .6]], a1: [.4, .8], f1: [1, 1.4], a2: [.1, .3], f2: [2, 2.6], flap: null };
      var dur = lerp(spec.dur[0], spec.dur[1]);
      return {
        dur: dur,
        knots: spec.knots,
        v: { motion: m, fan: side * lerp(12, 18) },
        flutter: { a1: lerp(spec.a1[0], spec.a1[1]), f1: lerp(spec.f1[0], spec.f1[1]), p1: lerp(0, 6.283), a2: lerp(spec.a2[0], spec.a2[1]), f2: lerp(spec.f2[0], spec.f2[1]), p2: lerp(0, 6.283) },
        // Breeze Hop beats exactly twice per flight with no wobble.
        wing: { hz: lerp(8.5, 11.5), phase: lerp(0, 6.283), breathe: lerp(.4, .9), flap: spec.flap ? lerp(spec.flap[0], spec.flap[1]) : 2 / dur, jitter: spec.flap ? lerp(.04, .1) : 0, jitterHz: lerp(.9, 1.8) }
      };
    }
    // Gap before the next butterfly of a multi-spawn; motion flocks launch
    // on a tight 75-90ms stagger.
    function butterflyGap(rng, motion) {
      var r = typeof rng === "function" ? rng : Math.random;
      if (motion && SPAWN_MOTIONS[motion]) return .075 + .015 * r();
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
      p = String(p || (r && r.getAttribute && r.getAttribute("data-wsdp-preset")) || "a").toLowerCase();
      return SPAWN_PRESETS[p] ? p : "a";
    }
    // PHASE 2: remove with WsDoPreviewDev once a trajectory is chosen.
    // :root[data-wsdp-motion] selects m1..m4; anything else keeps the
    // original organic loop flight ("").
    function spawnMotionOf(m) {
      var r = typeof document !== "undefined" && document ? document.documentElement : null;
      m = String(m || (r && r.getAttribute && r.getAttribute("data-wsdp-motion")) || "").toLowerCase();
      return SPAWN_MOTIONS[m] ? m : "";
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
    function indexDoHeads(root, headsById) {
      if (!root || !root.querySelectorAll) return;
      root.querySelectorAll(".au-do-head[data-do-group]").forEach(function (head) {
        var id = head.getAttribute("data-do-group");
        if (!id) return;
        var li = head.parentNode, list = li && li.parentNode;
        var byList = headsById.get(id);
        if (!byList) { byList = new Map(); headsById.set(id, byList); }
        if (list && !byList.has(list)) byList.set(list, head);
        if (!byList.has(null)) byList.set(null, head);
      });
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
      // One bare gutter icon; two or more agents add a session-rail-style
      // bottom-right count subscript.
      var bot = spawnEl(d, "span", "d-wsdp-robot", null, { "aria-hidden": "true" });
      bot.innerHTML = ROBOT_ICON;
      if (total >= 2) bot.appendChild(spawnEl(d, "span", "d-wsdp-robot-sub", String(total), { "aria-hidden": "true" }));
      wrap.appendChild(bot);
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
      // The robot hangs in the far-left gutter as a direct child of the
      // head (absolutely positioned; see dashboard-conv-motion.css).
      var oldBots = head.querySelectorAll ? head.querySelectorAll(".d-wsdp-robots:not([data-wsdp-preview])") : [];
      for (var ob = 0; ob < oldBots.length; ob++) if (oldBots[ob].parentNode) oldBots[ob].parentNode.removeChild(oldBots[ob]);
      head.insertBefore(robotCluster(d, total, infos, inferred, false), head.firstChild || null);
      if (chips) {
        chips.textContent = "";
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
      var listRoots = Array.isArray(roots) ? roots : [];
      var headsById = new Map(), groups = new Map(), seenRows = new Set(), burst = [];
      var convoHeads = null;
      listRoots.forEach(function (root) { indexDoHeads(root, headsById); });
      listRoots.forEach(function (root) {
        if (!root || !root.querySelectorAll) return;
        root.querySelectorAll('.au-do-child[data-do-id] summary.au-row[data-sumi="spawn"]').forEach(function (row) {
          if (seenRows.has(row)) return;
          seenRows.add(row);
          var child = row.closest ? row.closest(".au-do-child") : null;
          if (!child) return;
          var id = child.getAttribute("data-do-id"), list = child.parentNode;
          if (!id) return;
          var byList = headsById.get(id);
          var head = byList ? (byList.get(list) || byList.get(null) || null) : null;
          if (!head && typeof document !== "undefined" && document && typeof document.getElementById === "function") {
            if (!convoHeads) {
              convoHeads = new Map();
              indexDoHeads(document.getElementById("convo"), convoHeads);
            }
            var cByList = convoHeads.get(id);
            head = cByList ? (cByList.get(list) || cByList.get(null) || null) : null;
          }
          if (!head) return;
          var rows = groups.get(head);
          if (!rows) { rows = []; groups.set(head, rows); }
          rows.push(row);
        });
      });
      groups.forEach(function (rows, head) {
        var infos = [], fresh0 = 0;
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
      listRoots.forEach(function (root) {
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
          var call = row.getAttribute("data-call") || "";
          var running = !!(row.classList && row.classList.contains("au-run"));
          var exact = spawnCountAttr([row, det, li]);
          var doneState = row.classList && row.classList.contains("au-fail") ? "fail" : "done";
          if (!running && exact !== 0 &&
              li.getAttribute("data-wsdp-sig") &&
              li.getAttribute("data-wsdp-sc") === String(exact) &&
              li.getAttribute("data-wsdp-done") === doneState &&
              row.querySelector(".d-wsdp-chips") &&
              (!fresh || !call || spawnSeen.has(call))) {
            flatCount++;
            return;
          }
          var info = flatDoSpawnInfo(row);
          if (!info) return;
          flatCount++;
          li.setAttribute("data-wsdp-flat", "1");
          li.setAttribute("data-wsdp-sc", String(exact));
          if (!info.running) li.setAttribute("data-wsdp-done", info.failed ? "fail" : "done");
          else li.removeAttribute("data-wsdp-done");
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
      return groups.size + flatCount;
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
    // Session reset / conversation switch: forget seen spawns and drop any
    // pending preview measurement, robot-badge preview timer and spawn
    // WAAPI pulses.
    function resetSpawns() {
      spawnSeen.clear();
      subLast.tree = -1;
      subLast.convlive = -1;
      cancelSpawnPreview();
      if (singleton) singleton.cancelSpawnFx();
    }
    // PHASE 2: remove WsDoPreviewDev - the preview-only helpers below
    // (latestDoGroup, previewRobots, previewSpawnFX) exist for its replay.
    var PREVIEW_OWNER = "conv-motion-preview";
    var previewGen = 0, previewPending = null;
    function layoutWin() {
      return typeof window !== "undefined" && window ? window : null;
    }
    // Latest spawning ws/do li (grouped or flat), preferring one whose row
    // is on screen; null when none exists (the effect then anchors on the
    // live spinner or #sbadge, never on an unrelated row). Row geometry is
    // read in the shared scheduler's read phase and done(li) runs in its
    // write phase; a newer request or cancelSpawnPreview() drops a pending
    // one. Without a scheduler it picks the latest row without measuring.
    function latestDoGroup(done) {
      var convo = typeof document !== "undefined" && document ? document.getElementById("convo") : null;
      var g = convo ? convo.querySelectorAll(".au-calls > li[data-wsdp-spawn]") : [];
      var w = layoutWin();
      if (!g.length || !w || typeof w.wsReadPhase !== "function" || typeof w.wsWritePhase !== "function") {
        done(g.length ? g[g.length - 1] : null);
        return;
      }
      var gen = ++previewGen;
      w.wsReadPhase(function () {
        var pick = g[g.length - 1], vh = w.innerHeight || 0;
        for (var i = g.length - 1; i >= 0 && vh; i--) {
          var row = g[i].querySelector(".au-do-head") || g[i].querySelector("summary.au-row");
          var r = row && row.getBoundingClientRect ? row.getBoundingClientRect() : null;
          if (r && r.height > 0 && r.top >= 0 && r.bottom <= vh) { pick = g[i]; break; }
        }
        w.wsWritePhase(function () {
          if (gen !== previewGen) return;
          done(pick && pick.isConnected !== false ? pick : null);
        }, { owner: PREVIEW_OWNER, key: "apply" });
      }, { owner: PREVIEW_OWNER, key: "measure" });
    }
    // Temporarily shows n robot pills on li's cluster, restoring the real
    // cluster after the swoop. robotPreviewTimer and its restore are
    // retained so hide, pause, reset and destroy restore at once.
    var robotPreviewTimer = 0, robotPreviewRestore = null;
    function clearRobotPreview() {
      if (robotPreviewTimer) { clearTimeout(robotPreviewTimer); robotPreviewTimer = 0; }
      var restore = robotPreviewRestore;
      robotPreviewRestore = null;
      if (restore) restore();
    }
    function previewRobots(li, n) {
      var real = li && li.querySelector ? li.querySelector(".d-wsdp-robots:not([data-wsdp-preview])") : null;
      if (!real || !real.parentNode || typeof setTimeout !== "function") return;
      clearRobotPreview();
      li.querySelectorAll(".d-wsdp-robots[data-wsdp-preview]").forEach(function (old) { if (old.parentNode) old.parentNode.removeChild(old); });
      var tmp = robotCluster(real.ownerDocument, n, [], false, true);
      real.parentNode.insertBefore(tmp, real);
      real.hidden = true;
      robotPreviewRestore = function () {
        if (tmp.parentNode) tmp.parentNode.removeChild(tmp);
        real.hidden = false;
      };
      robotPreviewTimer = setTimeout(function () {
        robotPreviewTimer = 0;
        clearRobotPreview();
      }, Math.round((BUTTERFLY_DUR_MAX + BUTTERFLY_LAND + (Math.min(n, BUTTERFLY_MAX) - 1) * BUTTERFLY_DELAY_MAX) * 1000) + 600);
    }
    // Drops a pending preview measurement (its callback reports
    // "cancelled") and restores any robot-badge preview.
    function cancelSpawnPreview() {
      previewGen++;
      var w = layoutWin();
      if (w && w.wsLayoutScheduler && typeof w.wsLayoutScheduler.cancelOwner === "function") w.wsLayoutScheduler.cancelOwner(PREVIEW_OWNER);
      var pending = previewPending;
      previewPending = null;
      if (pending) pending({ ok: false, reason: "cancelled", target: "", count: 0 });
      clearRobotPreview();
    }
    // Dev preview: replay the exact spawn effect on the latest ws/do group
    // (or the live anchor), under the same motion gates as live spawns.
    // opts.count overrides the row's own agent count and previews that many
    // robot badges on the row. The target is measured through the layout
    // scheduler, so the result arrives through done(result) exactly once;
    // the return value is that result when it resolved synchronously, else
    // { pending: true }.
    function previewSpawnFX(preset, opts, done) {
      var settled = null;
      var finish = function (r) {
        settled = r;
        if (typeof done === "function") done(r);
      };
      if (!singleton) { finish({ ok: false, reason: "no-engine", target: "", count: 0 }); return settled; }
      var blocked = singleton.spawnBlockReason();
      if (blocked) { finish({ ok: false, reason: blocked, target: "", count: 0 }); return settled; }
      if (previewPending) cancelSpawnPreview();
      previewPending = finish;
      latestDoGroup(function (target) {
        if (previewPending !== finish) return;
        previewPending = null;
        if (!singleton) { finish({ ok: false, reason: "no-engine", target: "", count: 0 }); return; }
        var own = target ? parseInt(target.getAttribute("data-wsdp-spawn"), 10) || 1 : 1;
        var n = opts && opts.count > 0 ? Math.min(9, Math.round(opts.count)) : own;
        if (target && n !== own) previewRobots(target, n);
        var ok = singleton.spawnFX(target, preset, { count: n, preview: true });
        finish({ ok: ok, reason: ok ? "" : singleton.spawnBlockReason(), target: target ? (target.getAttribute("data-wsdp-flat") ? "row" : "group") : "badge", count: n });
      });
      return settled || { ok: false, pending: true, reason: "measuring", target: "", count: 0 };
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
      evalHermite2D: evalHermite2D,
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
      spawnMotionOf: spawnMotionOf,
      BUTTERFLY_DUR: BUTTERFLY_DUR,
      butterflyTime: butterflyTime,
      butterflyFlight: butterflyFlight,
      butterflyGap: butterflyGap,
      flutterPoint: flutterPoint,
      butterflyPath: butterflyPath,
      butterflyPoint: butterflyPoint,
      butterflyBeat: butterflyBeat,
      butterflyWingFlap: butterflyWingFlap,
      BFLY_FORE: BFLY_FORE,
      BFLY_HIND: BFLY_HIND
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
