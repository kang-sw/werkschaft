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
      var hidden = opts.hidden !== undefined ? !!opts.hidden : (!!(d && d.hidden) || (typeof shHidden !== "undefined" && !!shHidden));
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
          state.popIn !== null;
      }

      function isHighFpsNeeded() {
        return state.arrivals.length > 0 ||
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

        measureEntries(baseRect);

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

      function seedHistory() { syncEntries([convoEl], false); }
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
      return {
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
            anchorX: state.anchorX,
            anchorY: state.anchorY,
            canvasHidden: canvas ? !!canvas.hidden : true
          };
        },
        destroy: destroy
      };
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
      getInstance: getInstance
    };
  })();

  if (typeof window !== "undefined") window.WsConvMotion = WsConvMotion;

  var convMotionEngine = null, convMotionSuspended = false;
  if (typeof onSessionReset === "function") onSessionReset(function () {
    convMotionSuspended = true;
    WsConvMotion.unmount();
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
      if (eng) {
        eng.syncFromDOM();
        if (name === "entries") eng.syncEntries(rows || [], !(typeof swapping !== "undefined" && swapping));
        if (name === "convlive") eng.syncEntries([doc.getElementById("r-convlive")], !(typeof swapping !== "undefined" && swapping));
      }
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
