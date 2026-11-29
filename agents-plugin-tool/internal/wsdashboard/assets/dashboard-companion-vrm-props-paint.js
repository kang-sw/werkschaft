(function (C) {
  "use strict";

  // ============================================================================
  // Werkschaft CI Field Hardware: procedural 2D canvas painters
  // ============================================================================
  // High-DPI CanvasTextures for the co-lead laptop/phone props: field-unit lid,
  // the authentic Werkschaft CI crest, dark/light messenger HUD screens, frosted
  // satin glass phone back, sapphire lens face, telemetry LED strip, buzz halo,
  // glow dot and contact shadow. Painters run once per prop build (the light
  // screen lazily on the first light theme; the lid only on a look change).

  const CI = Object.freeze({
    navy: "#1e2235",
    cream: "#f2ebdd",
    amber: "#f3a712",
    vermilion: "#e4572e",
    ink: "#0d0f18",
    slate: "#2a3046",
    steel: "#8d94a7"
  });

  // Mark geometry in its 512 viewBox (inner group translated +8 on y).
  const MARK_FILLS = [
    ["amber", [196, 222, 314, 212, 328, 288, 244, 328, 184, 284]],
    ["vermilion", [222, 70, 310, 64, 316, 138, 220, 146]],
    ["vermilion", [146, 202, 206, 146, 322, 140, 374, 196, 346, 224, 260, 188, 176, 224]]
  ];
  const MARK_STROKES = [
    [25, "M222 134 C198 84 256 48 298 80 C324 106 286 154 234 140"],
    [26, "M142 206 L196 144 L258 156 L322 138 L370 202"],
    [25, "M106 312 C148 290 174 342 142 384 C110 412 60 372 86 326"],
    [26, "M162 232 L148 298 L184 350 L238 386"],
    [25, "M406 312 C364 290 338 342 370 384 C402 412 452 372 426 326"],
    [26, "M350 232 L364 298 L328 350 L274 386"]
  ];
  // Wordmark letters (assets/brand/werkschaft-*.svg): [x, path, flags]; flag 1 =
  // vermilion leg with butt cap, 2 = butt cap. 920 x 100 units, stroke 14.
  const WORDMARK = [
    [0, "M0 0 L22 100 L48 30 L74 100 L96 0"],
    [126, "M56 0 H0 V100 H56 M0 50 H48"],
    [212, "M0 100 V0 H22 A25 25 0 0 1 22 50 H0"],
    [212, "M27 64 L42 100", 1],
    [290, "M0 0 V100 M58 0 L4 54"],
    [290, "M32.7 44 L56 100", 1],
    [380, "M48.5 10.7 A25 25 0 1 0 28 50 A25 25 0 1 1 7.5 89.3", 2],
    [450, "M81 19 A44 44 0 1 0 81 81", 2],
    [570, "M0 0 V100 M60 0 V100 M0 50 H60"],
    [660, "M0 100 L41 0 L63.1 54 M19.7 48 H60.7"],
    [660, "M67 64 L82 100", 1],
    [772, "M0 100 V0 H54 M0 48 H46"],
    [856, "M0 0 H64 M32 0 V100"]
  ];
  const FONT = "Inter, system-ui, -apple-system, 'Segoe UI', sans-serif";
  const MONO = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";

  // Deterministic PRNG so every build paints byte-identical textures.
  function rng(seed) {
    let s = seed >>> 0;
    return () => {
      s = (s + 0x6d2b79f5) >>> 0;
      let t = Math.imul(s ^ (s >>> 15), 1 | s);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  function makeCanvas(w, h) {
    if (typeof document === "undefined" || typeof document.createElement !== "function") return null;
    const canvas = document.createElement("canvas");
    canvas.width = w;
    canvas.height = h;
    const ctx = canvas.getContext?.("2d");
    if (!ctx || typeof ctx.createLinearGradient !== "function" || typeof ctx.fillRect !== "function" ||
        typeof ctx.beginPath !== "function" || typeof ctx.fill !== "function" ||
        typeof ctx.quadraticCurveTo !== "function") return null;
    return { canvas, ctx };
  }

  function toTexture(THREE, canvas, opts = {}) {
    const tex = new THREE.CanvasTexture(canvas);
    if (THREE.SRGBColorSpace) tex.colorSpace = THREE.SRGBColorSpace;
    if (typeof THREE.LinearMipmapLinearFilter !== "undefined") tex.minFilter = THREE.LinearMipmapLinearFilter;
    tex.anisotropy = opts.anisotropy || 8;
    tex.name = opts.name || "";
    tex.needsUpdate = true;
    return tex;
  }

  function begin(THREE, w, h) {
    if (typeof THREE?.CanvasTexture !== "function") return null;
    return makeCanvas(w, h);
  }

  function roundRectPath(ctx, x, y, w, h, r) {
    const rr = Math.min(r, w * 0.5, h * 0.5);
    ctx.beginPath();
    ctx.moveTo(x + rr, y);
    ctx.lineTo(x + w - rr, y);
    ctx.quadraticCurveTo(x + w, y, x + w, y + rr);
    ctx.lineTo(x + w, y + h - rr);
    ctx.quadraticCurveTo(x + w, y + h, x + w - rr, y + h);
    ctx.lineTo(x + rr, y + h);
    ctx.quadraticCurveTo(x, y + h, x, y + h - rr);
    ctx.lineTo(x, y + rr);
    ctx.quadraticCurveTo(x, y, x + rr, y);
    ctx.closePath();
  }

  function fillRound(ctx, x, y, w, h, r, style) {
    ctx.fillStyle = style;
    roundRectPath(ctx, x, y, w, h, r);
    ctx.fill();
  }

  function strokeRound(ctx, x, y, w, h, r, style, lw) {
    if (typeof ctx.stroke !== "function") return;
    ctx.strokeStyle = style;
    ctx.lineWidth = lw;
    roundRectPath(ctx, x, y, w, h, r);
    ctx.stroke();
  }

  function dot(ctx, x, y, r, style) {
    ctx.fillStyle = style;
    ctx.beginPath();
    if (typeof ctx.arc === "function") ctx.arc(x, y, r, 0, Math.PI * 2);
    else ctx.rect?.(x - r, y - r, r * 2, r * 2);
    ctx.fill();
  }

  function text(ctx, str, x, y, font, style, align) {
    if (typeof ctx.fillText !== "function") return;
    ctx.font = font;
    ctx.fillStyle = style;
    ctx.textAlign = align || "left";
    ctx.textBaseline = "alphabetic";
    ctx.fillText(str, x, y);
  }

  // Trace an absolute M/L/C path (the CI mark only uses these commands).
  function tracePath(ctx, d) {
    const tok = d.match(/[MLC]|-?\d+(?:\.\d+)?/g) || [];
    let cmd = "M";
    let i = 0;
    ctx.beginPath();
    while (i < tok.length) {
      if (/[MLC]/.test(tok[i])) cmd = tok[i++];
      const n = cmd === "C" ? 6 : 2;
      const a = tok.slice(i, i + n).map(Number);
      i += n;
      if (a.length < n) break;
      if (cmd === "M") { ctx.moveTo(a[0], a[1]); cmd = "L"; }
      else if (cmd === "L") ctx.lineTo(a[0], a[1]);
      else if (typeof ctx.bezierCurveTo === "function") ctx.bezierCurveTo(a[0], a[1], a[2], a[3], a[4], a[5]);
      else ctx.lineTo(a[4], a[5]);
    }
  }

  // Authentic Werkschaft mark at (x, y) sized `size` px. opts.badge=false skips
  // the navy rounded badge; opts.outline/torso/head/badgeColor override colors.
  function drawWerkschaftMark(ctx, x, y, size, opts = {}) {
    if (!ctx || typeof ctx.save !== "function" || typeof ctx.translate !== "function" || typeof ctx.scale !== "function") return false;
    const colors = { amber: opts.torso || CI.amber, vermilion: opts.head || CI.vermilion };
    ctx.save();
    ctx.translate(x, y);
    ctx.scale(size / 512, size / 512);
    if (opts.badge !== false) fillRound(ctx, 0, 0, 512, 512, 96, opts.badgeColor || CI.navy);
    ctx.translate(0, 8);
    for (const [key, pts] of MARK_FILLS) {
      ctx.fillStyle = colors[key];
      ctx.beginPath();
      ctx.moveTo(pts[0], pts[1]);
      for (let i = 2; i < pts.length; i += 2) ctx.lineTo(pts[i], pts[i + 1]);
      ctx.closePath();
      ctx.fill();
    }
    if (typeof ctx.stroke === "function") {
      ctx.strokeStyle = opts.outline || CI.cream;
      ctx.lineCap = "round";
      ctx.lineJoin = "miter";
      ctx.miterLimit = 4;
      for (const [w, d] of MARK_STROKES) {
        ctx.lineWidth = w;
        tracePath(ctx, d);
        ctx.stroke();
      }
    }
    ctx.restore();
    return true;
  }

  // Engraved WERKSCHAFT wordmark (needs Path2D for the S/C/R arcs; browser only).
  function drawWordmark(ctx, x, y, width, opts = {}) {
    if (typeof Path2D !== "function" || !ctx || typeof ctx.stroke !== "function" || typeof ctx.save !== "function") return false;
    const s = width / 920;
    ctx.save();
    ctx.translate(x, y);
    ctx.scale(s, s);
    ctx.lineWidth = 14;
    ctx.lineJoin = "miter";
    ctx.miterLimit = 2;
    for (const [dx, d, flag] of WORDMARK) {
      ctx.save();
      ctx.translate(dx, 0);
      ctx.strokeStyle = flag === 1 ? (opts.accent || CI.vermilion) : (opts.color || CI.cream);
      ctx.lineCap = flag ? "butt" : "square";
      ctx.stroke(new Path2D(d));
      ctx.restore();
    }
    ctx.restore();
    return true;
  }

  function brushed(ctx, w, h, rand, light, dark) {
    for (let y = 0; y < h; y++) {
      const a = 0.008 + rand() * 0.03;
      ctx.fillStyle = rand() < 0.55 ? `rgba(${light},${a.toFixed(3)})` : `rgba(${dark},${(a * 1.3).toFixed(3)})`;
      ctx.fillRect(0, y, w, 1);
    }
    for (let i = 0; i < 160; i++) {
      ctx.fillStyle = `rgba(${light},${(0.02 + rand() * 0.04).toFixed(3)})`;
      ctx.fillRect(rand() * w, Math.floor(rand() * h), 60 + rand() * 340, 1);
    }
  }

  function microScrew(ctx, x, y, r) {
    const g = ctx.createRadialGradient ? ctx.createRadialGradient(x - r * 0.35, y - r * 0.35, r * 0.1, x, y, r) : null;
    if (g) {
      g.addColorStop(0, "#9aa2b8");
      g.addColorStop(0.55, "#4a5168");
      g.addColorStop(1, "#1a1d2b");
    }
    dot(ctx, x, y, r + 1.5, "rgba(4,5,10,0.55)");
    dot(ctx, x, y, r, g || "#4a5168");
    ctx.fillStyle = "rgba(8,9,15,0.9)";
    ctx.beginPath();
    for (let k = 0; k < 6; k++) {
      const a = k * Math.PI / 3 + 0.3;
      ctx[k ? "lineTo" : "moveTo"](x + Math.cos(a) * r * 0.42, y + Math.sin(a) * r * 0.42);
    }
    ctx.closePath();
    ctx.fill();
  }

  // Field-unit colorway: anodized ramp (top -> bottom), brushed tint, satin tint.
  const FIELD_NAVY = Object.freeze({ lid: ["#2c3252", "#242944", "#1e2235", "#171a2a"], tint: "214,222,255", sheen: "150,165,215" });

  // Rugged field-unit lid back (+Z face). Canvas top = lid top; UVs span the lid
  // outline (u=(x+0.506)/1.012, v=(y+0.316)/0.632) set by the lid builder. The
  // whole canvas is overwritten, so a reused lid canvas repaints cleanly.
  function paintFieldLid(ctx, W, H, colorway) {
    const cw = colorway?.lid ? colorway : FIELD_NAVY;
    const sheen = cw.sheen || cw.tint;
    const X = x => (x + 0.506) / 1.012 * W;
    const Y = y => (0.316 - y) / 0.632 * H;
    const rand = rng(0x5eed1d);
    const base = ctx.createLinearGradient(0, 0, 0, H);
    base.addColorStop(0, cw.lid[0]);
    base.addColorStop(0.14, cw.lid[1]);
    base.addColorStop(0.58, cw.lid[2]);
    base.addColorStop(1, cw.lid[3]);
    ctx.fillStyle = base;
    ctx.fillRect(0, 0, W, H);
    const satin = ctx.createLinearGradient(0, 0, W, 0);
    satin.addColorStop(0, `rgba(${sheen},0)`);
    satin.addColorStop(0.36, `rgba(${sheen},0.05)`);
    satin.addColorStop(0.5, `rgba(${sheen},0.09)`);
    satin.addColorStop(0.68, `rgba(${sheen},0.04)`);
    satin.addColorStop(1, `rgba(${sheen},0)`);
    ctx.fillStyle = satin;
    ctx.fillRect(0, 0, W, H);
    brushed(ctx, W, H, rand, cw.tint, "4,5,12");
    const top = ctx.createLinearGradient(0, 0, 0, 70);
    top.addColorStop(0, "rgba(205,214,245,0.12)");
    top.addColorStop(1, "rgba(205,214,245,0)");
    ctx.fillStyle = top;
    ctx.fillRect(0, 0, W, 70);

    // Soft ambient occlusion pooling around the recessed crest bezel.
    if (typeof ctx.createRadialGradient === "function") {
      const ao = ctx.createRadialGradient(X(0), Y(0.192), 60, X(0), Y(0.192), 150);
      ao.addColorStop(0, "rgba(3,4,9,0.34)");
      ao.addColorStop(1, "rgba(3,4,9,0)");
      ctx.fillStyle = ao;
      ctx.fillRect(X(-0.16), Y(0.316), X(0.16) - X(-0.16), Y(0.04) - Y(0.316));
    }

    // Corner precision micro-screws.
    for (const sx of [-1, 1]) for (const sy of [-1, 1]) microScrew(ctx, X(sx * 0.458), Y(sy * 0.268), 7.5);

    // Machined lower grip band: split groove + exhaust slots near the hinge.
    const gy = Y(-0.198);
    ctx.fillStyle = "rgba(3,4,9,0.7)";
    ctx.fillRect(X(-0.452), gy - 2, X(0.452) - X(-0.452), 3);
    ctx.fillStyle = "rgba(196,206,240,0.16)";
    ctx.fillRect(X(-0.452), gy + 1, X(0.452) - X(-0.452), 1);
    ctx.fillStyle = "rgba(2,3,8,0.14)";
    ctx.fillRect(X(-0.47), gy + 2, X(0.47) - X(-0.47), H - gy);
    // Two exhaust banks flank the central telemetry window (no overlap).
    const slots = 25, pitch = 0.026, sw = 0.011, sh = 0.05;
    for (let i = 0; i < slots; i++) {
      const cx = (i - (slots - 1) / 2) * pitch;
      if (Math.abs(cx) < 0.12) continue;
      const x0 = X(cx - sw / 2), y0 = Y(-0.214), w = X(sw) - X(0), h = Y(-0.214 - sh) - y0;
      fillRound(ctx, x0, y0, w, h, w / 2, "rgba(2,3,7,0.88)");
      fillRound(ctx, x0, y0 + h - 1, w, 2, 1, "rgba(200,210,245,0.14)");
    }
    // Recessed telemetry window: machined pocket with a lit lower lip.
    fillRound(ctx, X(-0.1), Y(-0.258), X(0.1) - X(-0.1), Y(-0.284) - Y(-0.258), 10, "rgba(2,3,7,0.62)");
    fillRound(ctx, X(-0.096), Y(-0.284) - 2, X(0.096) - X(-0.096), 2, 1, "rgba(200,210,245,0.16)");
    text(ctx, "WS · FIELD UNIT 01", X(-0.432), Y(-0.27), `600 13px ${MONO}`, "rgba(242,235,221,0.34)");
    [CI.cream, CI.amber, CI.vermilion].forEach((col, i) => fillRound(ctx, X(0.338 + i * 0.024), Y(-0.252), 13, 13, 2.5, col));

    // Laser-etched wordmark under the crest (shadow pass + cream pass).
    const wmW = 0.24 * (W / 1.012);
    drawWordmark(ctx, X(0) - wmW / 2, Y(-0.092) + 1.5, wmW, { color: "rgba(2,3,8,0.55)", accent: "rgba(2,3,8,0.55)" });
    drawWordmark(ctx, X(0) - wmW / 2, Y(-0.092), wmW, { color: "rgba(242,235,221,0.4)", accent: "rgba(228,87,46,0.62)" });
    return true;
  }

  // Shared lid CanvasTexture; its 2D context is kept on userData so the props
  // module can repaint the same canvas when the laptop look changes.
  function makeLidTexture(THREE, colorway) {
    const c = begin(THREE, 1024, 640);
    if (!c) return null;
    paintFieldLid(c.ctx, c.canvas.width, c.canvas.height, colorway);
    const tex = toTexture(THREE, c.canvas, { name: "ws-ci-lid" });
    if (tex.userData) tex.userData.ctx = c.ctx;
    return tex;
  }

  // Recessed crest inlay: navy enamel badge, inner bezel shadow, authentic mark.
  function makeCrestTexture(THREE) {
    const c = begin(THREE, 512, 512);
    if (!c) return null;
    const { canvas, ctx } = c;
    const g = typeof ctx.createRadialGradient === "function" ? ctx.createRadialGradient(256, 190, 30, 256, 256, 360) : null;
    if (g) {
      g.addColorStop(0, "#2a3050");
      g.addColorStop(0.6, "#1e2235");
      g.addColorStop(1, "#141726");
    }
    ctx.fillStyle = g || CI.navy;
    ctx.fillRect(0, 0, 512, 512);
    for (let i = 0; i < 6; i++) strokeRound(ctx, 3 + i * 3, 3 + i * 3, 506 - i * 6, 506 - i * 6, 92 - i * 3, `rgba(2,3,8,${(0.3 - i * 0.045).toFixed(3)})`, 4);
    drawWerkschaftMark(ctx, 52, 44, 408, { badge: false });
    const gloss = ctx.createLinearGradient(0, 0, 0, 260);
    gloss.addColorStop(0, "rgba(255,255,255,0.08)");
    gloss.addColorStop(1, "rgba(255,255,255,0)");
    ctx.fillStyle = gloss;
    ctx.fillRect(0, 0, 512, 260);
    return toTexture(THREE, canvas, { name: "ws-ci-crest" });
  }

  const SCREEN_PALETTE = {
    dark: {
      bg0: "#1c2033", bg1: "#11131d", fg: CI.cream, sub: "rgba(242,235,221,0.56)", line: "rgba(242,235,221,0.08)",
      inBub: "#272c42", inText: "rgba(242,235,221,0.8)", outBub: CI.amber, outText: "rgba(30,34,53,0.84)",
      card: "#20253a", cardEdge: "rgba(242,235,221,0.09)", track: "rgba(242,235,221,0.1)", chrome: "rgba(242,235,221,0.07)",
      badgeEdge: "rgba(242,235,221,0.2)"
    },
    light: {
      bg0: "#f7f4ed", bg1: "#ebe6db", fg: CI.navy, sub: "rgba(30,34,53,0.56)", line: "rgba(30,34,53,0.09)",
      inBub: "#ffffff", inText: "rgba(30,34,53,0.72)", outBub: CI.navy, outText: "rgba(242,235,221,0.9)",
      card: "#ffffff", cardEdge: "rgba(30,34,53,0.1)", track: "rgba(30,34,53,0.09)", chrome: "rgba(30,34,53,0.06)",
      badgeEdge: "rgba(30,34,53,0)"
    }
  };

  // Werkschaft messenger + status HUD (384 x 740, matches the screen aspect).
  function makePhoneScreenTexture(THREE, mode) {
    const c = begin(THREE, 384, 740);
    if (!c) return null;
    const { canvas, ctx } = c;
    const light = mode === "light";
    const P = SCREEN_PALETTE[light ? "light" : "dark"];
    const bg = ctx.createLinearGradient(0, 0, 0, 740);
    bg.addColorStop(0, P.bg0);
    bg.addColorStop(1, P.bg1);
    ctx.fillStyle = bg;
    ctx.fillRect(0, 0, 384, 740);
    // Front-camera island pill between the clock and the signal cluster.
    fillRound(ctx, 146, 13, 92, 29, 14.5, "#040509");
    dot(ctx, 221, 27.5, 5.5, "#141a2e");
    dot(ctx, 219.5, 26, 1.6, "rgba(160,180,255,0.5)");
    // Status bar: clock, signal, battery.
    text(ctx, "9:41", 30, 36, `600 19px ${FONT}`, P.fg);
    for (let i = 0; i < 4; i++) fillRound(ctx, 284 + i * 7, 32 - (i + 1) * 4, 4.5, (i + 1) * 4, 1.5, P.fg);
    strokeRound(ctx, 318, 21, 34, 16, 5, P.sub, 2);
    fillRound(ctx, 321, 24, 22, 10, 2.5, P.fg);
    fillRound(ctx, 353, 26, 3, 6, 1.5, P.sub);
    // Header: crest, title, live status, vermilion unread badge.
    drawWerkschaftMark(ctx, 22, 60, 52, { badgeColor: CI.navy });
    strokeRound(ctx, 22, 60, 52, 52, 10, P.badgeEdge, 1.5);
    text(ctx, "Werkschaft", 88, 84, `700 24px ${FONT}`, P.fg);
    dot(ctx, 94, 102, 5, CI.amber);
    text(ctx, "co-lead · live", 106, 108, `500 15px ${FONT}`, P.sub);
    dot(ctx, 348, 86, 13, CI.vermilion);
    text(ctx, "2", 348, 91, `700 15px ${FONT}`, CI.cream, "center");
    ctx.fillStyle = P.line;
    ctx.fillRect(18, 132, 348, 2);
    // Chat thread.
    fillRound(ctx, 20, 154, 236, 66, 20, P.inBub);
    if (light) strokeRound(ctx, 20, 154, 236, 66, 20, P.cardEdge, 1.5);
    fillRound(ctx, 40, 174, 180, 10, 5, P.inText);
    fillRound(ctx, 40, 194, 126, 10, 5, P.inText);
    fillRound(ctx, 132, 234, 232, 52, 20, P.outBub);
    fillRound(ctx, 152, 255, 164, 10, 5, P.outText);
    // Status card: CI build progress + step pips.
    fillRound(ctx, 20, 302, 312, 120, 20, P.card);
    strokeRound(ctx, 20, 302, 312, 120, 20, P.cardEdge, 1.5);
    fillRound(ctx, 38, 320, 26, 26, 7, CI.amber);
    if (typeof ctx.stroke === "function") {
      ctx.strokeStyle = CI.navy;
      ctx.lineWidth = 3.5;
      ctx.lineCap = "round";
      ctx.lineJoin = "round";
      ctx.beginPath();
      ctx.moveTo(44, 334);
      ctx.lineTo(49.5, 339.5);
      ctx.lineTo(58, 327);
      ctx.stroke();
    }
    text(ctx, "CI · build", 76, 340, `600 17px ${FONT}`, P.fg);
    text(ctx, "3/4", 312, 340, `700 16px ${FONT}`, CI.amber, "right");
    fillRound(ctx, 38, 362, 276, 10, 5, P.track);
    const prog = ctx.createLinearGradient(38, 0, 245, 0);
    prog.addColorStop(0, CI.amber);
    prog.addColorStop(1, CI.vermilion);
    fillRound(ctx, 38, 362, 207, 10, 5, prog);
    for (let i = 0; i < 4; i++) {
      if (i < 3) dot(ctx, 46 + i * 24, 398, 6, CI.amber);
      else strokeRound(ctx, 40 + i * 24, 392, 12, 12, 6, P.sub, 2);
    }
    fillRound(ctx, 150, 393, 140, 10, 5, P.track);
    // Typing indicator.
    fillRound(ctx, 20, 438, 88, 42, 21, P.inBub);
    if (light) strokeRound(ctx, 20, 438, 88, 42, 21, P.cardEdge, 1.5);
    dot(ctx, 44, 459, 5, P.inText);
    dot(ctx, 64, 459, 5, P.sub);
    dot(ctx, 84, 459, 4, P.sub);
    // Activity waveform.
    fillRound(ctx, 20, 498, 344, 96, 22, P.chrome);
    dot(ctx, 58, 546, 22, CI.amber);
    fillRound(ctx, 51, 536, 4, 20, 2, CI.navy);
    fillRound(ctx, 61, 536, 4, 20, 2, CI.navy);
    const wave = ctx.createLinearGradient(96, 0, 346, 0);
    wave.addColorStop(0, CI.amber);
    wave.addColorStop(1, CI.vermilion);
    for (let i = 0; i < 32; i++) {
      const hgt = 8 + Math.abs(Math.sin(i * 0.72) * Math.cos(i * 0.31)) * 46 + (i % 3) * 3;
      fillRound(ctx, 96 + i * 7.9, 546 - hgt / 2, 4.6, hgt, 2.3, i < 22 ? wave : P.track);
    }
    // Composer + send button + home indicator.
    fillRound(ctx, 20, 622, 284, 50, 25, P.chrome);
    fillRound(ctx, 44, 642, 122, 10, 5, P.sub);
    dot(ctx, 336, 647, 25, CI.amber);
    if (typeof ctx.stroke === "function") {
      ctx.strokeStyle = CI.navy;
      ctx.lineWidth = 4;
      ctx.beginPath();
      ctx.moveTo(336, 658);
      ctx.lineTo(336, 636);
      ctx.moveTo(327, 645);
      ctx.lineTo(336, 636);
      ctx.lineTo(345, 645);
      ctx.stroke();
    }
    fillRound(ctx, 142, 712, 100, 6, 3, P.sub);
    return toTexture(THREE, canvas, { name: light ? "ws-ci-phone-screen-light" : "ws-ci-phone-screen-dark" });
  }

  // Frosted satin glass back (viewed from behind): acid-etched grain, a soft
  // diagonal satin sheen and a gentle falloff toward the titanium frame. The
  // mirror logo and the glass camera plateau are 3D meshes layered on top.
  function makePhoneBackTexture(THREE) {
    const c = begin(THREE, 384, 736);
    if (!c) return null;
    const { canvas, ctx } = c;
    const rand = rng(0xbacc);
    const g = ctx.createLinearGradient(0, 0, 384, 736);
    g.addColorStop(0, "#3b4356");
    g.addColorStop(0.5, "#2f3647");
    g.addColorStop(1, "#262c3a");
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, 384, 736);
    // Etched frost in two fixed-alpha passes (no per-grain style strings).
    ctx.fillStyle = "rgba(236,240,252,0.055)";
    for (let i = 0; i < 2400; i++) ctx.fillRect(rand() * 384, rand() * 736, 1.25, 1.25);
    ctx.fillStyle = "rgba(4,6,12,0.075)";
    for (let i = 0; i < 2400; i++) ctx.fillRect(rand() * 384, rand() * 736, 1.25, 1.25);
    const sheen = ctx.createLinearGradient(0, 80, 384, 600);
    sheen.addColorStop(0, "rgba(255,255,255,0)");
    sheen.addColorStop(0.42, "rgba(226,232,248,0.1)");
    sheen.addColorStop(0.52, "rgba(226,232,248,0.035)");
    sheen.addColorStop(1, "rgba(255,255,255,0)");
    ctx.fillStyle = sheen;
    ctx.fillRect(0, 0, 384, 736);
    for (let i = 0; i < 6; i++) strokeRound(ctx, 1 + i * 3, 1 + i * 3, 382 - i * 6, 734 - i * 6, 54 - i * 3, `rgba(2,3,8,${(0.2 - i * 0.032).toFixed(3)})`, 3.5);
    // Soft occlusion pooling under the camera plateau (top-left in back view).
    for (let i = 0; i < 5; i++) strokeRound(ctx, 14 - i * 2, 22 - i * 2, 182 + i * 4, 206 + i * 4, 50 + i * 2, `rgba(2,3,8,${(0.18 - i * 0.034).toFixed(3)})`, 3);
    // Faint polished halo behind the centered mirror logo.
    if (typeof ctx.createRadialGradient === "function") {
      const halo = ctx.createRadialGradient(192, 368, 10, 192, 368, 92);
      halo.addColorStop(0, "rgba(230,236,252,0.08)");
      halo.addColorStop(1, "rgba(230,236,252,0)");
      ctx.fillStyle = halo;
      ctx.fillRect(98, 274, 188, 188);
    }
    return toTexture(THREE, canvas, { name: "ws-ci-phone-back" });
  }

  // Sapphire lens face: dark glass, element rings, coating sheen, aperture, glint.
  function makeLensTexture(THREE) {
    const c = begin(THREE, 256, 256);
    if (!c || typeof c.ctx.createRadialGradient !== "function") return null;
    const { canvas, ctx } = c;
    const g = ctx.createRadialGradient(120, 114, 6, 128, 128, 128);
    g.addColorStop(0, "#04050a");
    g.addColorStop(0.55, "#0c1020");
    g.addColorStop(0.86, "#1a2036");
    g.addColorStop(1, "#2b3250");
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, 256, 256);
    if (typeof ctx.stroke === "function" && typeof ctx.arc === "function") {
      const ring = (r, style, lw, a0 = 0, a1 = Math.PI * 2) => {
        ctx.strokeStyle = style;
        ctx.lineWidth = lw;
        ctx.beginPath();
        ctx.arc(128, 128, r, a0, a1);
        ctx.stroke();
      };
      ring(120, "rgba(150,160,195,0.4)", 5);
      ring(98, "rgba(110,125,180,0.22)", 2);
      ring(74, "rgba(110,125,180,0.2)", 2);
      ring(52, "rgba(110,125,180,0.18)", 2);
      ring(86, "rgba(150,110,230,0.26)", 12, 3.4, 5.2);
      ring(62, "rgba(70,190,170,0.18)", 9, 0.3, 1.4);
    }
    ctx.fillStyle = "#020306";
    ctx.beginPath();
    for (let k = 0; k < 6; k++) {
      const a = k * Math.PI / 3 + 0.2;
      ctx[k ? "lineTo" : "moveTo"](128 + Math.cos(a) * 30, 128 + Math.sin(a) * 30);
    }
    ctx.closePath();
    ctx.fill();
    const glint = ctx.createRadialGradient(92, 86, 1, 92, 86, 26);
    glint.addColorStop(0, "rgba(255,255,255,0.92)");
    glint.addColorStop(0.4, "rgba(230,236,255,0.35)");
    glint.addColorStop(1, "rgba(230,236,255,0)");
    ctx.fillStyle = glint;
    ctx.fillRect(60, 56, 64, 60);
    dot(ctx, 158, 164, 5, "rgba(255,255,255,0.45)");
    return toTexture(THREE, canvas, { name: "ws-ci-lens" });
  }

  // Seven rounded telemetry LED segments (white; tinted by material color).
  function makeLedStripTexture(THREE) {
    const c = begin(THREE, 256, 32);
    if (!c) return null;
    const { canvas, ctx } = c;
    ctx.clearRect?.(0, 0, 256, 32);
    for (let i = 0; i < 7; i++) {
      const x = 6 + i * 36;
      fillRound(ctx, x - 3, 6, 34, 20, 10, "rgba(255,255,255,0.22)");
      fillRound(ctx, x, 9, 28, 14, 7, "rgba(255,255,255,0.98)");
    }
    return toTexture(THREE, canvas, { name: "ws-ci-led", anisotropy: 4 });
  }

  // Soft rounded-rect halo hugging the phone outline (buzz glow).
  function makeBuzzHaloTexture(THREE) {
    const c = begin(THREE, 180, 320);
    if (!c) return null;
    const { canvas, ctx } = c;
    ctx.clearRect?.(0, 0, 180, 320);
    // Inner box = phone outline (plane is 1.24w x 1.18h); the falloff reaches
    // zero 2px inside the canvas so the additive plane never shows an edge.
    const bw = 145, bh = 271, x0 = (180 - bw) / 2, y0 = (320 - bh) / 2;
    for (let i = 12; i >= 0; i--) {
      const a = Math.pow(1 - i / 12, 2) * 0.5;
      strokeRound(ctx, x0 - i * 1.2, y0 - i * 1.2, bw + i * 2.4, bh + i * 2.4, 22 + i * 1.2, `rgba(255,255,255,${a.toFixed(3)})`, 2);
    }
    fillRound(ctx, x0, y0, bw, bh, 22, "rgba(255,255,255,0.14)");
    return toTexture(THREE, canvas, { name: "ws-ci-buzz-halo", anisotropy: 2 });
  }

  function radialTexture(THREE, size, stops, name) {
    const c = begin(THREE, size, size);
    if (!c || typeof c.ctx.createRadialGradient !== "function") return null;
    const { canvas, ctx } = c;
    const h = size / 2;
    ctx.clearRect?.(0, 0, size, size);
    const g = ctx.createRadialGradient(h, h, size / 32, h, h, h - 2);
    for (const [o, col] of stops) g.addColorStop(o, col);
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, size, size);
    return toTexture(THREE, canvas, { name, anisotropy: 2 });
  }

  const makeGlowDotTexture = THREE => radialTexture(THREE, 64, [[0, "rgba(255,255,255,1)"], [0.35, "rgba(255,255,255,0.5)"], [1, "rgba(255,255,255,0)"]], "ws-ci-glow-dot");
  // Soft elliptical radial falloff used by prop contact shadows.
  const makeContactShadowTexture = THREE => radialTexture(THREE, 128, [[0, "rgba(0,0,0,1)"], [0.45, "rgba(0,0,0,0.55)"], [1, "rgba(0,0,0,0)"]], "ws-ci-contact-shadow");

  C.vrmPropPaint = {
    CI,
    MARK_FILLS,
    MARK_STROKES,
    WORDMARK,
    rng,
    makeCanvas,
    toTexture,
    roundRectPath,
    tracePath,
    drawWerkschaftMark,
    drawWordmark,
    brushed,
    paintFieldLid,
    makeLidTexture,
    makeCrestTexture,
    makePhoneScreenTexture,
    makePhoneBackTexture,
    makeLensTexture,
    makeLedStripTexture,
    makeBuzzHaloTexture,
    makeGlowDotTexture,
    makeContactShadowTexture
  };
})(window.WsCompanion);
