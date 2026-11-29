(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead laptop looks: colorways, seeded chassis picks, die-cut vinyl stickers
  // ============================================================================
  // deriveLaptopLook(seed, theme) maps a seed to one of three chassis variants,
  // a curated anodized colorway and 1-4 non-overlapping die-cut stickers placed
  // in the variant's safe lid zones. paintLaptopLid() repaints the shared lid
  // canvas for a look with pure Canvas2D + Path2D (no images, no network); the
  // props module calls it only when the (variant, colorway, seed, theme) key
  // changes. Lid units match the lid UVs: x in [-0.506, 0.506], y in
  // [-0.316, 0.316], canvas top = lid top.

  const DEG = Math.PI / 180;
  const CREAM = "#F7F4EC";
  const CI = Object.freeze({ navy: "#1E2235", cream: "#F2EBDD", amber: "#F3A712", vermilion: "#E4572E" });
  const FONT = "Inter, system-ui, -apple-system, 'Segoe UI', sans-serif";
  const MONO = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
  const VARIANTS = Object.freeze(["pineapple-pro", "ultrabook-x", "field-unit"]);

  // id, label, lid ramp (top -> bottom), satin/grain tint, flat chassis hex
  // (no-canvas fallback), trim hex (hinge/lip), mirror logo hex, emissive scale.
  function colorway(id, name, lid, tint, chassis, trim, logo, glow, sheen) {
    return Object.freeze({ id, name, lid: Object.freeze(lid), tint, sheen: sheen || tint, chassis, trim, logo, glow });
  }
  const COLORWAYS = Object.freeze({
    "space-gray": colorway("space-gray", "Space Gray", ["#76787d", "#686a6f", "#5d5f64", "#515358"], "232,234,240", 0x5d5f64, 0x3e4044, 0xeceef2, 0.8),
    silver: colorway("silver", "Silver", ["#e8eaed", "#dddfe2", "#d3d5d9", "#c7c9cd"], "255,255,255", 0xd8dadd, 0xa9acb2, 0xf5f6f8, 0.42),
    midnight: colorway("midnight", "Midnight Navy", ["#3e4759", "#353d4e", "#2e3544", "#272d3a"], "200,212,238", 0x323a49, 0x20252f, 0xcdd5e3, 0.9),
    starlight: colorway("starlight", "Starlight Champagne", ["#efe7d8", "#e6dcc9", "#dcd1bc", "#d1c5af"], "255,250,240", 0xe2d8c4, 0xbcaf97, 0xf2e5c8, 0.42),
    graphite: colorway("graphite", "Matte Graphite", ["#4d4f54", "#44464b", "#3c3e42", "#34363a"], "214,216,222", 0x404246, 0x26282b, 0xd8dbe1, 0.85),
    sage: colorway("sage", "Sage Slate", ["#95a29a", "#89968f", "#7e8b84", "#727e78"], "238,246,240", 0x85928b, 0x56615b, 0xe8eeea, 0.6),
    "field-navy": colorway("field-navy", "Field Navy", ["#2c3252", "#242944", "#1e2235", "#171a2a"], "214,222,255", 0x1e2235, 0x6c7592, 0xe8ebf2, 1, "150,165,215")
  });
  const VARIANT_COLORWAYS = Object.freeze({
    "pineapple-pro": Object.freeze(["space-gray", "silver", "midnight", "starlight"]),
    "ultrabook-x": Object.freeze(["silver", "graphite", "sage", "midnight"]),
    "field-unit": Object.freeze(["field-navy", "field-navy", "graphite", "sage"])
  });
  // Keep-out rects [x0, x1, y0, y1] in lid units: center logo / emblem, the
  // ultrabook slate lip, and the field unit's crest, wordmark, grip band
  // (vents, telemetry window, chips), signature stripe and corner fasteners.
  const KEEP_OUT = Object.freeze({
    "pineapple-pro": [[-0.1, 0.1, -0.1, 0.1]],
    "ultrabook-x": [[-0.075, 0.075, -0.075, 0.075], [-0.6, 0.6, -0.4, -0.25]],
    "field-unit": [[-0.11, 0.11, 0.085, 0.4], [-0.19, 0.19, -0.14, -0.04], [-0.6, 0.6, -0.4, -0.185],
      [0.385, 0.44, 0.12, 0.4], [-0.6, -0.42, 0.24, 0.4], [0.42, 0.6, 0.24, 0.4]]
  });
  const LID_HALF_W = 0.47, LID_HALF_H = 0.285;
  const BORDER = 0.13;
  // Seed 0 hero look: tilted CI corner sticker plus two companions.
  const HERO_STICKERS = Object.freeze([
    Object.freeze({ id: "ci", x: -0.335, y: 0.152, r: 0.074, rot: -11 * DEG }),
    Object.freeze({ id: "terminal", x: 0.318, y: -0.168, r: 0.058, rot: 8 * DEG }),
    Object.freeze({ id: "duck", x: 0.352, y: 0.158, r: 0.056, rot: 13 * DEG })
  ]);

  function rng(seed) {
    let s = seed >>> 0;
    return () => {
      s = (s + 0x6d2b79f5) >>> 0;
      let t = Math.imul(s ^ (s >>> 15), 1 | s);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  // Bitten pineapple: faceted body with a curved bite on the right plus three
  // crown leaves, in 1/100 units (114 tall, centered, y up).
  const PINEAPPLE = [
    "M0 -57 L15 -54.5 L25.5 -47 L30.5 -34.5 L31.5 -21 L30 -11 Q12 -1.5 26 8 L21.5 15.5 L12 21 L0 22.5 L-12 21 L-21.5 15.5 L-28.5 6.5 L-31.5 -6 L-31.5 -21 L-30.5 -34.5 L-25.5 -47 L-15 -54.5 Z",
    "M-5 25.5 Q-7 41 0 57 Q7 41 5 25.5 Z",
    "M-8.5 25.2 Q-20 28 -29 44 Q-16 41 -7.5 29.5 Z",
    "M8.5 25.2 Q20 28 29 44 Q16 41 7.5 29.5 Z"
  ].map(d => {
    const tok = d.match(/[MLQZ]|-?\d+(?:\.\d+)?/g) || [];
    const ops = [];
    for (let i = 0; i < tok.length;) {
      const c = tok[i++];
      const n = c === "Q" ? 4 : (c === "Z" ? 0 : 2);
      ops.push([c].concat(tok.slice(i, i + n).map(Number)));
      i += n;
    }
    return ops;
  });

  // Trace subpaths [from, to) into a 2D context or THREE.Path-like target (a
  // function target(i) supplies one target per subpath). flipY for canvases.
  function tracePineapple(target, cx, cy, height, flipY, from = 0, to = PINEAPPLE.length) {
    const k = height / 114, sy = flipY ? -k : k;
    for (let p = from; p < to; p++) {
      const t = typeof target === "function" ? target(p) : target;
      if (!t) continue;
      for (const op of PINEAPPLE[p]) {
        if (op[0] === "M") t.moveTo(cx + op[1] * k, cy + op[2] * sy);
        else if (op[0] === "L") t.lineTo(cx + op[1] * k, cy + op[2] * sy);
        else if (op[0] === "Q") t.quadraticCurveTo(cx + op[1] * k, cy + op[2] * sy, cx + op[3] * k, cy + op[4] * sy);
        else if (typeof t.closePath === "function") t.closePath();
      }
    }
  }

  function pineappleShapes(THREE, height) {
    if (typeof THREE?.Shape !== "function") return [];
    const shapes = PINEAPPLE.map(() => new THREE.Shape());
    tracePineapple(i => shapes[i], 0, 0, height, false);
    return shapes;
  }

  // --- 2D helpers (subpaths never call beginPath) ---------------------------
  function rr(ctx, x, y, w, h, r) {
    const q = Math.min(r, w / 2, h / 2);
    ctx.moveTo(x + q, y);
    ctx.lineTo(x + w - q, y);
    ctx.quadraticCurveTo(x + w, y, x + w, y + q);
    ctx.lineTo(x + w, y + h - q);
    ctx.quadraticCurveTo(x + w, y + h, x + w - q, y + h);
    ctx.lineTo(x + q, y + h);
    ctx.quadraticCurveTo(x, y + h, x, y + h - q);
    ctx.lineTo(x, y + q);
    ctx.quadraticCurveTo(x, y, x + q, y);
    ctx.closePath();
  }
  function oval(ctx, x, y, rx, ry) {
    ctx.moveTo(x + rx, y);
    if (typeof ctx.ellipse === "function") ctx.ellipse(x, y, rx, ry, 0, 0, Math.PI * 2);
    else for (let i = 1; i <= 24; i++) ctx.lineTo(x + Math.cos(i * Math.PI / 12) * rx, y + Math.sin(i * Math.PI / 12) * ry);
    ctx.closePath();
  }
  const circ = (ctx, x, y, r) => oval(ctx, x, y, r, r);
  function fillWith(ctx, style, build) {
    ctx.beginPath();
    build();
    ctx.fillStyle = style;
    ctx.fill();
  }
  function strokeWith(ctx, style, width, build) {
    if (typeof ctx.stroke !== "function") return;
    ctx.beginPath();
    build();
    ctx.strokeStyle = style;
    ctx.lineWidth = width;
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    ctx.stroke();
  }
  const dot = (ctx, x, y, r, style) => fillWith(ctx, style, () => circ(ctx, x, y, r));
  function label(ctx, str, x, y, font, style, maxW) {
    if (typeof ctx.fillText !== "function") return;
    ctx.font = font;
    ctx.fillStyle = style;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText(str, x, y, maxW);
  }
  function sparkle(ctx, x, y, s) {
    fillWith(ctx, "rgba(255,255,255,0.92)", () => {
      ctx.moveTo(x, y - s);
      ctx.quadraticCurveTo(x, y, x + s, y);
      ctx.quadraticCurveTo(x, y, x, y + s);
      ctx.quadraticCurveTo(x, y, x - s, y);
      ctx.quadraticCurveTo(x, y, x, y - s);
      ctx.closePath();
    });
  }

  const PIXEL_CAT = ["..k.....k..", ".kkk...kkk.", ".kkkkkkkkk.", "kkkkkkkkkkk", "kkeekkkeekk", "kkeekkkeekk", "kkkkkpkkkkk", "kkkkwwwkkkk", ".kkkkkkkkk.", "..kk...kk.."];
  const CAT_COLORS = { k: "#2b2d36", e: CI.amber, p: "#ff9fb8", w: CI.cream };
  function catCells(r, fn) {
    const px = 0.18 * r, x0 = -5.5 * px, y0 = -5 * px;
    PIXEL_CAT.forEach((row, j) => {
      for (let i = 0; i < row.length; i++) if (row[i] !== ".") fn(x0 + i * px, y0 + j * px, px, row[i]);
    });
  }
  function tagPath(ctx, r) {
    ctx.moveTo(-1.2 * r, 0);
    ctx.lineTo(-0.76 * r, -0.5 * r);
    ctx.lineTo(1.04 * r, -0.5 * r);
    ctx.quadraticCurveTo(1.2 * r, -0.5 * r, 1.2 * r, -0.34 * r);
    ctx.lineTo(1.2 * r, 0.34 * r);
    ctx.quadraticCurveTo(1.2 * r, 0.5 * r, 1.04 * r, 0.5 * r);
    ctx.lineTo(-0.76 * r, 0.5 * r);
    ctx.closePath();
  }
  function rocket(ctx, x, y, u) {
    ctx.save();
    ctx.translate(x, y);
    ctx.rotate(Math.PI / 4);
    fillWith(ctx, CI.amber, () => { ctx.moveTo(-0.14 * u, 0.4 * u); ctx.quadraticCurveTo(0, 1.0 * u, 0.14 * u, 0.4 * u); ctx.closePath(); });
    fillWith(ctx, CI.vermilion, () => {
      ctx.moveTo(-0.2 * u, 0.06 * u); ctx.lineTo(-0.44 * u, 0.46 * u); ctx.lineTo(-0.15 * u, 0.38 * u); ctx.closePath();
      ctx.moveTo(0.2 * u, 0.06 * u); ctx.lineTo(0.44 * u, 0.46 * u); ctx.lineTo(0.15 * u, 0.38 * u); ctx.closePath();
    });
    fillWith(ctx, CI.cream, () => {
      ctx.moveTo(0, -0.78 * u);
      ctx.quadraticCurveTo(0.36 * u, -0.4 * u, 0.2 * u, 0.42 * u);
      ctx.lineTo(-0.2 * u, 0.42 * u);
      ctx.quadraticCurveTo(-0.36 * u, -0.4 * u, 0, -0.78 * u);
      ctx.closePath();
    });
    dot(ctx, 0, -0.14 * u, 0.14 * u, CI.navy);
    dot(ctx, -0.04 * u, -0.18 * u, 0.05 * u, "rgba(255,255,255,0.75)");
    ctx.restore();
  }

  // Sticker = silhouette (die-cut contour) + art drawn inside it. ext is the
  // bounding radius in units of the sticker size r (border excluded).
  const STICKERS = Object.freeze({
    ci: {
      ext: 1.26,
      shape: (ctx, r) => rr(ctx, -r, -r, 2 * r, 2 * r, 0.375 * r),
      art: (ctx, r) => C.vrmPropPaint?.drawWerkschaftMark?.(ctx, -r, -r, 2 * r)
    },
    terminal: {
      ext: 1.3,
      shape: (ctx, r) => rr(ctx, -1.1 * r, -0.82 * r, 2.2 * r, 1.64 * r, 0.24 * r),
      art: (ctx, r) => {
        fillWith(ctx, "#1b1f2b", () => rr(ctx, -1.1 * r, -0.82 * r, 2.2 * r, 1.64 * r, 0.24 * r));
        fillWith(ctx, "#2a3046", () => { rr(ctx, -1.1 * r, -0.82 * r, 2.2 * r, 0.42 * r, 0.24 * r); rr(ctx, -1.1 * r, -0.6 * r, 2.2 * r, 0.2 * r, 0); });
        [CI.vermilion, CI.amber, "#6cc787"].forEach((col, i) => dot(ctx, (-0.82 + i * 0.22) * r, -0.61 * r, 0.075 * r, col));
        strokeWith(ctx, "#8fe3a2", 0.17 * r, () => { ctx.moveTo(-0.62 * r, -0.14 * r); ctx.lineTo(-0.26 * r, 0.14 * r); ctx.lineTo(-0.62 * r, 0.42 * r); });
        fillWith(ctx, CI.cream, () => rr(ctx, -0.08 * r, 0.34 * r, 0.52 * r, 0.14 * r, 0.03 * r));
      }
    },
    git: {
      ext: 1.0,
      shape: (ctx, r) => circ(ctx, 0, 0, r),
      art: (ctx, r) => {
        dot(ctx, 0, 0, r, "#232733");
        strokeWith(ctx, CI.cream, 0.13 * r, () => {
          ctx.moveTo(-0.28 * r, 0.5 * r); ctx.lineTo(-0.28 * r, -0.5 * r);
          ctx.moveTo(-0.28 * r, 0.3 * r); ctx.quadraticCurveTo(0.3 * r, 0.24 * r, 0.3 * r, -0.28 * r);
        });
        for (const [x, y, col] of [[-0.28, -0.5, CI.amber], [-0.28, 0.5, CI.cream], [0.3, -0.34, CI.vermilion]]) {
          dot(ctx, x * r, y * r, 0.2 * r, "#232733");
          dot(ctx, x * r, y * r, 0.15 * r, col);
        }
      }
    },
    espresso: {
      ext: 1.16,
      shape: (ctx, r) => {
        rr(ctx, -0.58 * r, -0.22 * r, 1.0 * r, 0.8 * r, 0.28 * r);
        circ(ctx, 0.5 * r, 0.14 * r, 0.27 * r);
        oval(ctx, -0.05 * r, 0.62 * r, 0.92 * r, 0.2 * r);
        rr(ctx, -0.44 * r, -0.98 * r, 0.72 * r, 0.7 * r, 0.34 * r);
      },
      art: (ctx, r) => {
        fillWith(ctx, "#e6dccb", () => oval(ctx, -0.05 * r, 0.62 * r, 0.9 * r, 0.18 * r));
        strokeWith(ctx, "#cbbda6", 0.05 * r, () => oval(ctx, -0.05 * r, 0.6 * r, 0.6 * r, 0.1 * r));
        strokeWith(ctx, CI.vermilion, 0.13 * r, () => circ(ctx, 0.48 * r, 0.14 * r, 0.17 * r));
        fillWith(ctx, CI.vermilion, () => rr(ctx, -0.58 * r, -0.22 * r, 1.0 * r, 0.8 * r, 0.28 * r));
        fillWith(ctx, "rgba(255,255,255,0.18)", () => rr(ctx, -0.5 * r, -0.14 * r, 0.16 * r, 0.6 * r, 0.08 * r));
        fillWith(ctx, "#c88a4d", () => oval(ctx, -0.08 * r, -0.2 * r, 0.46 * r, 0.1 * r));
        fillWith(ctx, "#7a4a26", () => oval(ctx, -0.08 * r, -0.19 * r, 0.26 * r, 0.05 * r));
        strokeWith(ctx, "#b5a693", 0.07 * r, () => {
          for (const sx of [-0.26, -0.08, 0.1]) {
            ctx.moveTo(sx * r, -0.36 * r);
            ctx.quadraticCurveTo((sx - 0.14) * r, -0.56 * r, sx * r, -0.66 * r);
            ctx.quadraticCurveTo((sx + 0.12) * r, -0.76 * r, sx * r, -0.88 * r);
          }
        });
      }
    },
    duck: {
      ext: 1.03,
      shape: (ctx, r) => {
        oval(ctx, 0.12 * r, 0.28 * r, 0.84 * r, 0.52 * r);
        circ(ctx, -0.22 * r, -0.34 * r, 0.42 * r);
        oval(ctx, -0.7 * r, -0.26 * r, 0.26 * r, 0.12 * r);
      },
      art: (ctx, r) => {
        fillWith(ctx, "#ff8a1f", () => oval(ctx, -0.7 * r, -0.26 * r, 0.26 * r, 0.12 * r));
        fillWith(ctx, "#ffd23f", () => { oval(ctx, 0.12 * r, 0.28 * r, 0.84 * r, 0.52 * r); circ(ctx, -0.22 * r, -0.34 * r, 0.42 * r); });
        fillWith(ctx, "rgba(255,255,255,0.35)", () => oval(ctx, -0.3 * r, -0.5 * r, 0.14 * r, 0.08 * r));
        strokeWith(ctx, "#e3a500", 0.08 * r, () => { ctx.moveTo(-0.02 * r, 0.24 * r); ctx.quadraticCurveTo(0.28 * r, 0.54 * r, 0.6 * r, 0.16 * r); });
        dot(ctx, -0.3 * r, -0.4 * r, 0.08 * r, CI.navy);
        dot(ctx, -0.33 * r, -0.43 * r, 0.026 * r, "#ffffff");
        dot(ctx, -0.08 * r, -0.22 * r, 0.07 * r, "rgba(255,138,120,0.45)");
      }
    },
    ship: {
      ext: 1.25,
      shape: (ctx, r) => rr(ctx, -1.25 * r, -0.575 * r, 2.5 * r, 1.15 * r, 0.575 * r),
      art: (ctx, r) => {
        fillWith(ctx, CI.navy, () => rr(ctx, -1.25 * r, -0.575 * r, 2.5 * r, 1.15 * r, 0.575 * r));
        rocket(ctx, -0.74 * r, 0.02 * r, 0.52 * r);
        label(ctx, "SHIP IT", 0.36 * r, 0.04 * r, `800 ${(0.4 * r).toFixed(1)}px ${FONT}`, CI.amber, 1.4 * r);
      }
    },
    pineapple: {
      ext: 0.97,
      shape: (ctx, r) => tracePineapple(ctx, 0, 0, 1.9 * r, true),
      art: (ctx, r) => {
        const g = ctx.createLinearGradient(-0.7 * r, -r, 0.7 * r, r);
        ["#ffc4e4", "#cdbcff", "#a6ecdc", "#ffe2ad", "#ffc4e4"].forEach((c, i) => g.addColorStop(i / 4, c));
        fillWith(ctx, g, () => tracePineapple(ctx, 0, 0, 1.9 * r, true, 0, 1));
        if (typeof ctx.clip === "function" && typeof ctx.save === "function") {
          ctx.save();
          ctx.beginPath();
          tracePineapple(ctx, 0, 0, 1.9 * r, true, 0, 1);
          ctx.clip();
          strokeWith(ctx, "rgba(255,255,255,0.62)", Math.max(1, 0.045 * r), () => {
            for (let i = -4; i <= 4; i++) {
              const o = i * 0.24 * r;
              ctx.moveTo(-r + o, -r); ctx.lineTo(r + o, r);
              ctx.moveTo(r + o, -r); ctx.lineTo(-r + o, r);
            }
          });
          ctx.restore();
        }
        const lg = ctx.createLinearGradient(0, -r, 0, -0.3 * r);
        lg.addColorStop(0, "#c2f7cf");
        lg.addColorStop(1, "#7fd9b4");
        fillWith(ctx, lg, () => tracePineapple(ctx, 0, 0, 1.9 * r, true, 1, 4));
        sparkle(ctx, 0.44 * r, -0.6 * r, 0.16 * r);
        sparkle(ctx, -0.36 * r, 0.42 * r, 0.09 * r);
      }
    },
    cafe: {
      ext: 1.26,
      shape: (ctx, r) => tagPath(ctx, r),
      art: (ctx, r) => {
        const g = ctx.createLinearGradient(0, -0.5 * r, 0, 0.5 * r);
        g.addColorStop(0, "#f7bb3a");
        g.addColorStop(1, "#e3950b");
        fillWith(ctx, g, () => tagPath(ctx, r));
        dot(ctx, -0.78 * r, 0, 0.11 * r, CREAM);
        strokeWith(ctx, CI.navy, 0.04 * r, () => circ(ctx, -0.78 * r, 0, 0.11 * r));
        label(ctx, "0xCAFE", 0.2 * r, 0.03 * r, `800 ${(0.4 * r).toFixed(1)}px ${MONO}`, CI.navy, 1.6 * r);
      }
    },
    cat: {
      ext: 1.1,
      shape: (ctx, r) => catCells(r, (x, y, px) => rr(ctx, x, y, px, px, 0)),
      art: (ctx, r) => catCells(r, (x, y, px, k) => { ctx.fillStyle = CAT_COLORS[k]; ctx.fillRect(x, y, px + 0.6, px + 0.6); })
    }
  });
  const STICKER_IDS = Object.freeze(Object.keys(STICKERS));

  // Die-cut vinyl: cream contour border with a lifted drop shadow (shadow on
  // the border stroke only, so it never darkens the art), art, then a soft
  // diagonal gloss. x, y, r in canvas px; rot in radians.
  function drawSticker(ctx, id, x, y, r, rot, theme) {
    const st = STICKERS[id];
    if (!st || !ctx || typeof ctx.save !== "function" || typeof ctx.rotate !== "function" || typeof ctx.translate !== "function") return false;
    ctx.save();
    ctx.translate(x, y);
    ctx.rotate(rot || 0);
    ctx.beginPath();
    st.shape(ctx, r);
    ctx.shadowColor = theme === "light" ? "rgba(24,26,34,0.28)" : "rgba(0,0,0,0.45)";
    ctx.shadowBlur = Math.max(2, r * 0.2);
    ctx.shadowOffsetX = r * 0.03;
    ctx.shadowOffsetY = r * 0.085;
    if (typeof ctx.stroke === "function") {
      ctx.strokeStyle = CREAM;
      ctx.lineWidth = Math.max(4, r * BORDER * 2);
      ctx.lineJoin = "round";
      ctx.lineCap = "round";
      ctx.stroke();
    }
    ctx.shadowColor = "rgba(0,0,0,0)";
    ctx.shadowBlur = 0;
    ctx.shadowOffsetX = 0;
    ctx.shadowOffsetY = 0;
    ctx.fillStyle = CREAM;
    ctx.fill();
    st.art(ctx, r);
    const gloss = ctx.createLinearGradient(-r, -r, r, r);
    gloss.addColorStop(0, "rgba(255,255,255,0.24)");
    gloss.addColorStop(0.45, "rgba(255,255,255,0.05)");
    gloss.addColorStop(1, "rgba(255,255,255,0)");
    fillWith(ctx, gloss, () => st.shape(ctx, r));
    ctx.restore();
    return true;
  }

  function blocked(variant, x, y, b) {
    if (Math.abs(x) > LID_HALF_W - b || Math.abs(y) > LID_HALF_H - b) return true;
    for (const [x0, x1, y0, y1] of KEEP_OUT[variant] || []) {
      const dx = Math.max(x0 - x, 0, x - x1), dy = Math.max(y0 - y, 0, y - y1);
      if (dx * dx + dy * dy < b * b) return true;
    }
    return false;
  }

  const bound = s => s.r * ((STICKERS[s.id]?.ext || 1) + BORDER);

  // Deterministic look for a seed. Seed 0 is the hero pineapple-pro (Space Gray
  // in dark, Silver in light) with the tilted CI corner sticker + 2 companions;
  // any other seed picks variant, colorway and 1-4 stickers (the CI mark
  // always on pineapple-pro, ~72% otherwise) by rejection-sampled placement.
  function deriveLaptopLook(seed, theme) {
    const s = (Number(seed) >>> 0);
    const mode = theme === "light" ? "light" : "dark";
    let variant, cwId, stickers;
    if (s === 0) {
      variant = "pineapple-pro";
      cwId = mode === "light" ? "silver" : "space-gray";
      stickers = HERO_STICKERS.slice();
    } else {
      const rand = rng(s ^ 0x2545f491);
      const roll = rand();
      variant = roll < 0.45 ? "pineapple-pro" : (roll < 0.75 ? "ultrabook-x" : "field-unit");
      const pool = VARIANT_COLORWAYS[variant];
      cwId = pool[Math.floor(rand() * pool.length) % pool.length];
      const want = 1 + Math.floor(rand() * 4) % 4;
      const ids = [];
      if (variant === "pineapple-pro" || rand() < 0.72) ids.push("ci");
      const rest = ["terminal", "git", "espresso", "duck", "ship", "pineapple", rand() < 0.5 ? "cafe" : "cat"];
      for (let i = rest.length - 1; i > 0; i--) {
        const j = Math.floor(rand() * (i + 1));
        const t = rest[i]; rest[i] = rest[j]; rest[j] = t;
      }
      for (let i = 0; ids.length < want; i++) ids.push(rest[i]);
      stickers = [];
      for (const id of ids) {
        for (let attempt = 0; attempt < 48; attempt++) {
          const st = { id, x: 0, y: 0, r: 0.05 + rand() * 0.032, rot: (rand() * 2 - 1) * 14 * DEG };
          const b = bound(st);
          st.x = (rand() * 2 - 1) * (LID_HALF_W - b);
          st.y = (rand() * 2 - 1) * (LID_HALF_H - b);
          if (blocked(variant, st.x, st.y, b)) continue;
          if (stickers.some(o => Math.hypot(o.x - st.x, o.y - st.y) < bound(o) + b + 0.012)) continue;
          stickers.push(st);
          break;
        }
      }
    }
    return { seed: s, variant, colorway: cwId, theme: mode, stickers, key: `${variant}|${cwId}|${s}|${mode}` };
  }

  // Session id -> seed: FNV-1a forced odd (never the hero seed 0), bumped
  // until (variant, colorway) differs from the visible look `cur`.
  function sessionSeed(id, cur, theme) {
    const raw = String(id || "");
    let h = 2166136261 >>> 0;
    for (let i = 0; i < raw.length; i++) {
      h ^= raw.charCodeAt(i);
      h = Math.imul(h, 16777619) >>> 0;
    }
    let s = (h | 1) >>> 0;
    for (let i = 0; cur && i < 12; i++) {
      const next = deriveLaptopLook(s, theme);
      if (next.variant !== cur.variant || next.colorway !== cur.colorway) break;
      s = ((s + 0x9e3779b9) | 1) >>> 0;
    }
    return s;
  }

  function strokeRR(ctx, x, y, w, h, r, style, lw) {
    if (typeof ctx.stroke !== "function") return;
    ctx.beginPath();
    rr(ctx, x, y, w, h, r);
    ctx.strokeStyle = style;
    ctx.lineWidth = lw;
    ctx.stroke();
  }

  // CNC aluminum lid: anodized ramp + satin sheen, then bead-blast grain
  // (pineapple-pro) or brushed grain with diamond-cut edge lines (ultrabook-x).
  function paintAluminum(ctx, W, H, cw, variant) {
    const ultra = variant === "ultrabook-x";
    const rand = rng(ultra ? 0xa1b2c3 : 0xb1a57ed);
    const base = ctx.createLinearGradient(0, 0, 0, H);
    cw.lid.forEach((c, i) => base.addColorStop(i / 3, c));
    ctx.fillStyle = base;
    ctx.fillRect(0, 0, W, H);
    const satin = ctx.createLinearGradient(0, 0, W, H * 0.7);
    [[0, 0], [0.36, 0.07], [0.5, 0.13], [0.64, 0.04], [1, 0]].forEach(([o, a]) => satin.addColorStop(o, `rgba(${cw.tint},${a})`));
    ctx.fillStyle = satin;
    ctx.fillRect(0, 0, W, H);
    if (ultra) {
      C.vrmPropPaint?.brushed?.(ctx, W, H, rand, cw.tint, "6,7,10");
      strokeRR(ctx, 8, 8, W - 16, H - 16, 16, `rgba(${cw.tint},0.5)`, 2.5);
      strokeRR(ctx, 12, 12, W - 24, H - 24, 12, "rgba(4,5,8,0.16)", 2);
    } else {
      ctx.fillStyle = `rgba(${cw.tint},0.06)`;
      for (let i = 0; i < 7000; i++) ctx.fillRect(rand() * W, rand() * H, 1, 1);
      ctx.fillStyle = "rgba(0,0,0,0.05)";
      for (let i = 0; i < 7000; i++) ctx.fillRect(rand() * W, rand() * H, 1, 1);
    }
    if (typeof ctx.createRadialGradient === "function") {
      // Soft occlusion where the center logo / emblem sits, then edge falloff.
      const ao = ctx.createRadialGradient(W / 2, H / 2, 0, W / 2, H / 2, H * (ultra ? 0.14 : 0.2));
      ao.addColorStop(0, "rgba(0,0,0,0.05)");
      ao.addColorStop(1, "rgba(0,0,0,0)");
      ctx.fillStyle = ao;
      ctx.fillRect(0, 0, W, H);
      const vig = ctx.createRadialGradient(W / 2, H * 0.45, H * 0.4, W / 2, H * 0.45, W * 0.62);
      vig.addColorStop(0, "rgba(0,0,0,0)");
      vig.addColorStop(1, "rgba(0,0,0,0.13)");
      ctx.fillStyle = vig;
      ctx.fillRect(0, 0, W, H);
    }
  }

  // Repaint the whole lid canvas for a look (variant base + stickers).
  function paintLaptopLid(ctx, W, H, look) {
    if (!ctx || !look || typeof ctx.fillRect !== "function") return false;
    const cw = COLORWAYS[look.colorway] || COLORWAYS["space-gray"];
    ctx.globalAlpha = 1;
    ctx.globalCompositeOperation = "source-over";
    ctx.shadowColor = "rgba(0,0,0,0)";
    ctx.shadowBlur = 0;
    if (look.variant === "field-unit") {
      if (typeof C.vrmPropPaint?.paintFieldLid !== "function") return false;
      C.vrmPropPaint.paintFieldLid(ctx, W, H, cw);
    } else {
      paintAluminum(ctx, W, H, cw, look.variant);
    }
    const k = W / 1.012;
    for (const st of look.stickers || []) {
      drawSticker(ctx, st.id, (st.x + 0.506) * k, (0.316 - st.y) / 0.632 * H, st.r * k, st.rot, look.theme);
    }
    return true;
  }

  C.vrmPropStickers = {
    CREAM,
    VARIANTS,
    COLORWAYS,
    VARIANT_COLORWAYS,
    KEEP_OUT,
    HERO_STICKERS,
    STICKER_IDS,
    STICKERS,
    PINEAPPLE_HEIGHT: 1.14,
    tracePineapple,
    pineappleShapes,
    drawSticker,
    stickerBound: bound,
    isBlocked: blocked,
    deriveLaptopLook,
    sessionSeed,
    paintLaptopLid
  };
})(window.WsCompanion);
