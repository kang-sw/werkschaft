(function (C) {
  "use strict";

  // Built-in comic-bubble presets (2532) baked by the (2585) S2 passes into one
  // lazily created CanvasTexture atlas per stage. Each (preset, tail) pair is one
  // 128 px tile baked on first use. Mirrored tails get their own tile because a UV
  // flip would mirror the icon too. Icon motifs port the approved mockup
  // ai-docs/assets/mockups/261206/companion-pop-stickers/index.html (64-unit
  // icon space centred on the bubble).
  const GROUP1 = ["mail_sent", "mail_new", "agent_spawn", "agent_done"];
  const GROUP2 = ["sparkle", "hearts", "sweat", "zzz", "steam", "confetti", "exclaim", "question", "music_notes", "anger_vein"];
  const PRESET_IDS = GROUP1.concat(GROUP2);
  const TAILS = ["right", "left", "center"];
  const TILE = 128, COLS = 8, ROWS = 6;
  const INK = "#15171C", WHITE = "#FFFFFF";
  const CX = 58, CY = 56, R = 35, LINE = 10, MITER = 10;
  // S2 tail tip (96, 93) and its two control directions give the miter apex.
  const TAIL_TIP_X = 96, TAIL_TIP_Y = 93;
  const CENTER_ROT = Math.PI / 2 - Math.atan2(TAIL_TIP_Y - CY, TAIL_TIP_X - CX);
  const CENTER_SHIFT = TILE / 2 - CX;
  const ICON_SCALE = 0.95 * R / 44;

  function unit(x, y) { const l = Math.hypot(x, y) || 1; return [x / l, y / l]; }
  // Visible tip: the miter apex beyond the path tip, so the sprite pivot sits
  // where the ink point ends.
  const APEX = (function () {
    const a = unit(84 - TAIL_TIP_X, 90 - TAIL_TIP_Y), b = unit(89 - TAIL_TIP_X, 83 - TAIL_TIP_Y);
    const cos = Math.max(-1, Math.min(1, a[0] * b[0] + a[1] * b[1]));
    const half = Math.acos(cos) / 2, len = Math.min(MITER, 1 / Math.sin(half)) * LINE / 2;
    const d = unit(-(a[0] + b[0]), -(a[1] + b[1]));
    return [TAIL_TIP_X + d[0] * len, TAIL_TIP_Y + d[1] * len];
  })();
  // Pivot in sprite-centre UV space (origin bottom-left) per tail orientation.
  const PIVOTS = (function () {
    const dx = APEX[0] - CX, dy = APEX[1] - CY;
    const cx = CX + CENTER_SHIFT + dx * Math.cos(CENTER_ROT) - dy * Math.sin(CENTER_ROT);
    const cy = CY + dx * Math.sin(CENTER_ROT) + dy * Math.cos(CENTER_ROT);
    const uv = (x, y) => Object.freeze([x / TILE, 1 - y / TILE]);
    return Object.freeze({ right: uv(APEX[0], APEX[1]), left: uv(TILE - APEX[0], APEX[1]), center: uv(cx, cy) });
  })();

  // ---- icon motifs (mockup icon(), stroke width 4 in icon units) ----
  const STAR = "M0,-10 Q1.5,-1.5 10,0 Q1.5,1.5 0,10 Q-1.5,1.5 -10,0 Q-1.5,-1.5 0,-10Z";
  const HEART = "M32,56 C4,36 8,10 26,12 C30,12 32,16 32,18 C32,16 34,12 38,12 C56,10 60,36 32,56Z";
  function rr(x, y, w, h, r) {
    return "M" + (x + r) + "," + y + " H" + (x + w - r) + " A" + r + "," + r + " 0 0 1 " + (x + w) + "," + (y + r) +
      " V" + (y + h - r) + " A" + r + "," + r + " 0 0 1 " + (x + w - r) + "," + (y + h) + " H" + (x + r) +
      " A" + r + "," + r + " 0 0 1 " + x + "," + (y + h - r) + " V" + (y + r) + " A" + r + "," + r + " 0 0 1 " + (x + r) + "," + y + "Z";
  }
  function paint(g, path, fill, width) {
    if (fill) { g.fillStyle = fill; g.fill(path); }
    g.strokeStyle = INK; g.lineWidth = width; g.stroke(path);
  }
  function shape(g, d, fill, width) { paint(g, new Path2D(d), fill, width ?? 4); }
  function line(g, d, color, width) { g.strokeStyle = color; g.lineWidth = width; g.stroke(new Path2D(d)); }
  function letter(g, d, color, width) { line(g, d, INK, width + 6); line(g, d, color, width); }
  function circle(g, x, y, r, fill, width) {
    const p = new Path2D(); p.arc(x, y, r, 0, Math.PI * 2); paint(g, p, fill, width ?? 4);
  }
  function ellipse(g, x, y, rx, ry, fill) {
    const p = new Path2D(); p.ellipse(x, y, rx, ry, 0, 0, Math.PI * 2); paint(g, p, fill, 4);
  }
  function around(g, deg, cx, cy, draw) {
    g.save(); g.translate(cx, cy); g.rotate(deg * Math.PI / 180); g.translate(-cx, -cy); draw(); g.restore();
  }
  function star(g, x, y, r, fill) {
    g.save(); g.translate(x, y); g.scale(r, r); paint(g, new Path2D(STAR), fill, 4 / r); g.restore();
  }
  function heart(g, x, y, s, fill) {
    g.save(); g.translate(x, y); g.scale(s, s); paint(g, new Path2D(HEART), fill, 4 / s); g.restore();
  }
  const ICONS = {
    mail_sent(g) {
      shape(g, "M4,30 L60,6 L46,58 L32,40Z", "#5aa9ff");
      shape(g, "M32,40 L60,6 L28,34Z", "#cfe8ff");
      shape(g, "M32,40 L30,54 L40,46", "#2f7fe0");
    },
    mail_new(g) {
      shape(g, rr(5, 16, 52, 38, 7), "#ffd66b");
      shape(g, "M8,22 L31,40 L54,22", null);
      circle(g, 52, 14, 9, "#ff5a5f");
    },
    agent_spawn(g) {
      shape(g, "M32,60 V30", null);
      shape(g, "M32,38 Q6,38 6,14 Q32,14 32,38Z", "#6fd16f");
      shape(g, "M32,44 Q58,44 58,22 Q32,22 32,44Z", "#3fb36b");
      star(g, 52, 8, 0.6, "#ffd84a");
    },
    agent_done(g) {
      circle(g, 30, 34, 25, "#4cc77a");
      line(g, "M18,35 L28,45 L45,24", WHITE, 7);
      star(g, 54, 10, 0.7, "#ffd84a");
    },
    sparkle(g) { star(g, 30, 34, 2.7, "#ffd84a"); star(g, 54, 10, 0.8, "#fff3a8"); star(g, 10, 54, 0.6, "#fff3a8"); },
    hearts(g) { heart(g, 2, 6, 0.95, "#ff6b8b"); heart(g, 26, 26, 0.58, "#ffa3b8"); },
    sweat(g) {
      shape(g, "M32,4 Q56,32 52,44 Q48,60 32,60 Q16,60 12,44 Q8,32 32,4Z", "#7fd0ff");
      line(g, "M22,42 Q22,50 28,52", WHITE, 4);
    },
    zzz(g) { letter(g, "M8,30 H34 L8,58 H36", "#8fa8ff", 6); letter(g, "M40,8 H56 L40,26 H58", "#b9c7ff", 4); },
    steam(g) {
      shape(g, "M10,40 Q4,40 6,32 Q8,24 18,26 Q22,16 34,20 Q46,16 50,28 Q60,30 56,40 Q58,50 48,50 H16 Q8,50 10,40Z", "#eef2f8");
      line(g, "M20,12 Q14,6 22,2 M32,12 Q26,6 34,2 M44,12 Q38,6 46,2", "#ff7a5a", 4);
    },
    confetti(g) {
      shape(g, "M6,58 L20,22 L42,44Z", "#ffb347");
      line(g, "M13,40 L24,44", "#e8772e", 4);
      circle(g, 42, 12, 5, "#ff5a8a", 3);
      around(g, 20, 54, 30, () => shape(g, rr(50, 26, 9, 9, 2), "#4cc7ff", 3));
      around(g, -20, 30, 8, () => shape(g, rr(26, 4, 8, 8, 2), "#7be07b", 3));
      circle(g, 56, 50, 4, "#ffd84a", 3);
    },
    exclaim(g) { shape(g, rr(24, 4, 16, 38, 8), "#ff4d4d"); circle(g, 32, 54, 7.5, "#ff4d4d"); },
    question(g) {
      around(g, 12, 32, 32, () => {
        letter(g, "M18,22 Q18,6 32,6 Q46,6 46,20 Q46,30 32,36 V42", "#4d8dff", 9);
        circle(g, 32, 55, 6, "#4d8dff");
      });
    },
    music_notes(g) {
      line(g, "M24,48 V12 L54,6 V40", INK, 12);
      line(g, "M24,48 V12 L54,6 V40", "#a77bff", 4);
      shape(g, "M24,12 L54,6 V18 L24,24Z", "#a77bff");
      ellipse(g, 16, 48, 10, 8, "#8b5cf6");
      ellipse(g, 46, 42, 10, 8, "#8b5cf6");
    },
    anger_vein(g) {
      for (const deg of [0, 90, 180, 270]) around(g, deg, 32, 32, () => shape(g, "M27,27 C27,15 21,8 6,6 C11,14 11,21 6,27Z", "#ff4b4b"));
    }
  };

  // ---- S2 silhouette ----
  // One path: the circle plus the tail. Mirroring and the bottom-centre rotation
  // apply while the points are added, so fill and stroke keep a uniform width.
  // The circle runs anticlockwise like the tail, so the nonzero fill covers their
  // overlap with no seam.
  function silhouette(g, tail) {
    g.beginPath();
    g.arc(CX, CY, R, 0, Math.PI * 2, true);
    if (tail === "center") { g.translate(CX, CY); g.rotate(CENTER_ROT); g.translate(-CX, -CY); }
    g.moveTo(72, 85);
    g.quadraticCurveTo(84, 90, TAIL_TIP_X, TAIL_TIP_Y);
    g.quadraticCurveTo(89, 83, 86, 71);
    g.closePath();
  }
  function bakeTile(g, ox, oy, id, tail) {
    g.save();
    g.setTransform(1, 0, 0, 1, ox, oy);
    g.clearRect(0, 0, TILE, TILE);
    // Every frame of reference for the silhouette starts from the tile origin.
    const frame = () => {
      g.setTransform(1, 0, 0, 1, ox, oy);
      if (tail === "left") { g.translate(TILE, 0); g.scale(-1, 1); }
      else if (tail === "center") g.translate(CENTER_SHIFT, 0);
    };
    // Pass 1: outer ink.
    frame(); silhouette(g, tail);
    g.setTransform(1, 0, 0, 1, ox, oy);
    g.fillStyle = INK; g.strokeStyle = INK;
    g.lineWidth = LINE; g.lineJoin = "miter"; g.miterLimit = MITER;
    g.fill(); g.stroke();
    // Pass 2: inner white over the same circle and tail.
    frame(); silhouette(g, tail);
    g.setTransform(1, 0, 0, 1, ox, oy);
    g.fillStyle = WHITE; g.fill();
    // Pass 3: icon centred on the bubble, never mirrored.
    const cx = tail === "left" ? TILE - CX : tail === "center" ? CX + CENTER_SHIFT : CX;
    g.translate(cx - 32 * ICON_SCALE, CY - 32 * ICON_SCALE);
    g.scale(ICON_SCALE, ICON_SCALE);
    g.lineJoin = "round"; g.lineCap = "round"; g.miterLimit = MITER;
    ICONS[id](g);
    g.restore();
  }

  function create(makeCanvas) {
    const slots = new Map();
    let canvas = null, ctx = null, texture = null, bakes = 0;
    function newCanvas() {
      const w = TILE * COLS, h = TILE * ROWS, doc = globalThis.document;
      const c = typeof makeCanvas === "function" ? makeCanvas(w, h)
        : doc?.createElement ? doc.createElement("canvas")
          : typeof OffscreenCanvas === "function" ? new OffscreenCanvas(w, h) : null;
      if (c) { c.width = w; c.height = h; }
      return c;
    }
    // Returns the tile index for (id, tail), baking it once; -1 when unknown or
    // when no 2D canvas exists.
    function ensure(id, tail) {
      if (!Object.hasOwn(ICONS, id) || !TAILS.includes(tail)) return -1;
      const key = id + "|" + tail;
      const hit = slots.get(key);
      if (hit !== undefined) return hit;
      if (!ctx) {
        canvas = newCanvas();
        ctx = canvas?.getContext?.("2d") || null;
        if (!ctx) { canvas = null; return -1; }
      }
      const index = slots.size;
      if (index >= COLS * ROWS) return -1;
      bakeTile(ctx, (index % COLS) * TILE, Math.floor(index / COLS) * TILE, id, tail);
      bakes++;
      slots.set(key, index);
      if (texture) texture.needsUpdate = true;
      return index;
    }
    function getTexture(THREE) {
      if (!canvas || !THREE) return null;
      if (!texture) {
        texture = new THREE.CanvasTexture(canvas);
        if (THREE.SRGBColorSpace) texture.colorSpace = THREE.SRGBColorSpace;
        // No mipmaps: neighbouring tiles would bleed into small bubbles.
        texture.generateMipmaps = false;
        texture.minFilter = THREE.LinearFilter;
        texture.magFilter = THREE.LinearFilter;
        texture.needsUpdate = true;
      }
      return texture;
    }
    // Writes the tile's quad UVs (bottom-left, bottom-right, top-right, top-left)
    // into a 4-vertex uv attribute array. CanvasTexture flips Y on upload.
    function uvInto(index, uv) {
      const u0 = (index % COLS) / COLS, u1 = u0 + 1 / COLS;
      const top = 1 - Math.floor(index / COLS) / ROWS, bottom = top - 1 / ROWS;
      uv[0] = u0; uv[1] = bottom; uv[2] = u1; uv[3] = bottom;
      uv[4] = u1; uv[5] = top; uv[6] = u0; uv[7] = top;
    }
    return {
      ensure, uvInto, texture: getTexture,
      releaseGpu() { texture?.dispose(); },
      stats() { return { tiles: slots.size, bakes, size: canvas ? [canvas.width, canvas.height] : null }; },
      dispose() {
        texture?.dispose();
        texture = null; ctx = null;
        if (canvas) { canvas.width = 0; canvas.height = 0; }
        canvas = null;
        slots.clear();
      }
    };
  }

  C.vrmSpawnAtlas = { GROUP1, GROUP2, PRESET_IDS, TAILS, PIVOTS, TILE, INK, create };
})(window.WsCompanion);
