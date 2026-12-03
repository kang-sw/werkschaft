(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead props: procedural 3D builders (3 laptop chassis + Pineapple Phone)
  // ============================================================================
  // buildLaptopModel / buildPhoneModel assemble geometry and materials once per
  // prop build. Every allocation lands in the caller's kit ({ geometries,
  // materials, textures }), so createCoLeadProps().dispose() frees all GPU
  // resources. setLaptopVariant only toggles visibility and retints existing
  // materials; per-frame helpers (animateLaptop / animatePhone) only mutate
  // existing colors, opacities and positions: zero allocation, zero redraws.

  const HEX = Object.freeze({
    navy: 0x1e2235,
    cream: 0xf2ebdd,
    amber: 0xf3a712,
    vermilion: 0xe4572e,
    ink: 0x07080d,
    anodized: 0x2a3050,
    slate: 0x6c7592,
    titanium: 0x9aa2b6,
    rail: 0x7d859b,
    steel: 0xc8cfdc,
    frame: 0x9a9da4,
    glass: 0x2f3647
  });
  const CREAM_RGB = [242, 235, 221];
  const PHONE_DIMS = Object.freeze({ w: 0.21, h: 0.39, d: 0.018 });
  const CREST_Y = 0.192;
  const LID_FACE_Z = 0.013;
  const LED_Y = -0.271;
  const THEME = Object.freeze({
    dark: { lidGlow: 0.17, crestGlow: 0.34, backGlow: 0.1 },
    light: { lidGlow: 0.07, crestGlow: 0.22, backGlow: 0.05 }
  });
  // Telemetry LED states derived from the co-lead emblem target.
  const TELEMETRY = Object.freeze({
    working: Object.freeze({ hex: HEX.amber, base: 0.9, pulse: 0.1, rate: 5.4, scan: true }),
    idle: Object.freeze({ hex: -1, base: 0.6, pulse: 0.14, rate: 1.5, scan: false }),
    alert: Object.freeze({ hex: HEX.vermilion, base: 0.62, pulse: 0.34, rate: 8.0, scan: false, blink: true }),
    sleepy: Object.freeze({ hex: HEX.cream, base: 0.14, pulse: 0.06, rate: 0.7, scan: false })
  });

  function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v);
  }

  function classifyTelemetry(emblemTarget) {
    const e = Number.isFinite(emblemTarget) ? emblemTarget : 0.88;
    return e >= 0.93 ? "working" : (e >= 0.6 ? "idle" : (e >= 0.35 ? "alert" : "sleepy"));
  }

  // Idle LED tone: session accent pulled 35% toward CI cream (never neon).
  function idleLedHex(rgb) {
    const a = Array.isArray(rgb) ? rgb : [122, 162, 255];
    const k = 0.35;
    return (Math.round(a[0] + (CREAM_RGB[0] - a[0]) * k) << 16) |
      (Math.round(a[1] + (CREAM_RGB[1] - a[1]) * k) << 8) |
      Math.round(a[2] + (CREAM_RGB[2] - a[2]) * k);
  }

  function paint() {
    return C.vrmPropPaint || {};
  }

  function own(list, item) {
    if (item) list.push(item);
    return item || null;
  }

  // Rounded rectangle centered at (0, 0); maxFrac caps the radius against the
  // half extents (0.35 keeps the legacy vrmCoLeadProps.makeRoundedRectShape).
  function makeRoundedRectShape(THREE, w, h, radius, maxFrac = 0.35) {
    const shape = new THREE.Shape();
    const hw = w * 0.5;
    const hh = h * 0.5;
    const r = Math.min(radius, hw * maxFrac, hh * maxFrac);
    shape.moveTo(-hw + r, -hh);
    shape.lineTo(hw - r, -hh);
    shape.quadraticCurveTo(hw, -hh, hw, -hh + r);
    shape.lineTo(hw, hh - r);
    shape.quadraticCurveTo(hw, hh, hw - r, hh);
    shape.lineTo(-hw + r, hh);
    shape.quadraticCurveTo(-hw, hh, -hw, hh - r);
    shape.lineTo(-hw, -hh + r);
    shape.quadraticCurveTo(-hw, -hh, -hw + r, -hh);
    return shape;
  }

  function ringShape(THREE, ow, oh, or, iw, ih, ir, seg) {
    const outer = makeRoundedRectShape(THREE, ow, oh, or, 0.5);
    const inner = makeRoundedRectShape(THREE, iw, ih, ir, 0.5);
    outer.holes.push(new THREE.Path(inner.getPoints(seg)));
    return outer;
  }

  // Planar UVs spanning a w x h box centered at the origin.
  function planarUV(g, w, h) {
    const p = g?.attributes?.position;
    const uv = g?.attributes?.uv;
    if (!p || !uv) return g;
    for (let i = 0; i < p.count; i++) uv.setXY(i, clamp(p.getX(i) / w + 0.5, 0, 1), clamp(p.getY(i) / h + 0.5, 0, 1));
    uv.needsUpdate = true;
    return g;
  }

  function makeBuilder(THREE, kit) {
    const geo = g => own(kit.geometries, g);
    const tex = t => own(kit.textures, t);
    const std = o => own(kit.materials, new THREE.MeshStandardMaterial(o));
    const basic = o => own(kit.materials, new THREE.MeshBasicMaterial(o));
    const add = (parent, g, m, name, x = 0, y = 0, z = 0) => {
      const mesh = new THREE.Mesh(g, m);
      if (name) mesh.name = name;
      mesh.position.set(x, y, z);
      mesh.frustumCulled = false;
      parent.add(mesh);
      return mesh;
    };
    const roundPlate = (w, h, r, seg = 6) => geo(planarUV(new THREE.ShapeGeometry(makeRoundedRectShape(THREE, w, h, r, 0.5), seg), w, h));
    const chamferRing = (dims, opts) => geo(new THREE.ExtrudeGeometry(ringShape(THREE, ...dims, opts.curveSegments), {
      depth: opts.depth, bevelEnabled: true, bevelThickness: opts.bevel, bevelSize: opts.size, bevelSegments: 1, curveSegments: opts.curveSegments
    }));
    const textured = (t, fallback, o) => std(Object.assign({
      color: t ? 0xffffff : fallback,
      map: t,
      emissive: t ? 0xffffff : fallback,
      emissiveMap: t
    }, o));
    return { geo, tex, std, basic, add, roundPlate, chamferRing, textured };
  }

  function lathe(THREE, pts, seg) {
    return new THREE.LatheGeometry(pts.map(p => new THREE.Vector2(p[0], p[1])), seg);
  }

  function polygonRing(THREE, n, ro, ri) {
    const pts = rad => Array.from({ length: n }, (_, i) => {
      const a = Math.PI / 2 + i * 2 * Math.PI / n;
      return new THREE.Vector2(Math.cos(a) * rad, Math.sin(a) * rad);
    });
    const shape = new THREE.Shape(pts(ro));
    shape.holes.push(new THREE.Path(pts(ri)));
    return shape;
  }

  // Mirror bitten-pineapple logo (thin bevelled extrusion, centered at 0).
  function pineappleLogo(THREE, B, height, depth) {
    const shapes = C.vrmPropStickers?.pineappleShapes?.(THREE, height) || [];
    if (!shapes.length) return null;
    return B.geo(new THREE.ExtrudeGeometry(shapes, {
      depth, bevelEnabled: true, bevelThickness: depth * 0.8, bevelSize: height * 0.0045, bevelSegments: 1, curveSegments: 4
    }));
  }

  // Lid slab per chassis: corner radius, thickness and edge treatment (bevel
  // = chamfer); face = +Z cap height. All share the 1.012 x 0.632 lid UVs.
  const LID_SPECS = Object.freeze({
    "pineapple-pro": Object.freeze({ r: 0.05, depth: 0.004, bt: 0.0022, bs: 0.0026, seg: 2, curve: 10, roughness: 0.34, metalness: 0.62 }),
    "ultrabook-x": Object.freeze({ r: 0.022, depth: 0.006, bt: 0.004, bs: 0.006, seg: 1, curve: 4, roughness: 0.3, metalness: 0.66 }),
    "field-unit": Object.freeze({ r: 0.048, depth: 0.012, bt: 0.007, bs: 0.006, seg: 1, curve: 8, roughness: 0.4, metalness: 0.5 })
  });
  const LAPTOP_VARIANTS = Object.freeze(Object.keys(LID_SPECS));
  const lidFace = v => LID_SPECS[v].depth * 0.5 + LID_SPECS[v].bt;

  // Laptop: lid back faces +Z (camera), screen faces -Z (avatar). Three chassis
  // are built once; only the active lid slab + chassis group render (the lid
  // slabs stay children[0..2] and share one material + lid canvas).
  function buildLaptopModel(THREE, kit, lidTilt = 11 * Math.PI / 180, keyboardY = -0.32, keyboardZ = -0.22) {
    const P = paint();
    const B = makeBuilder(THREE, kit);
    const group = new THREE.Group();
    group.name = "ws-colead-laptop";

    const lidTex = B.tex(P.makeLidTexture?.(THREE));
    const lidMat = B.textured(lidTex, HEX.navy, { roughness: 0.4, metalness: 0.5, emissiveIntensity: THEME.dark.lidGlow });
    const lids = {};
    for (const v of LAPTOP_VARIANTS) {
      const s = LID_SPECS[v];
      const g = B.geo(new THREE.ExtrudeGeometry(makeRoundedRectShape(THREE, 1.0, 0.62, s.r), {
        depth: s.depth, bevelEnabled: true, bevelThickness: s.bt, bevelSize: s.bs, bevelSegments: s.seg, curveSegments: s.curve
      }));
      g.translate(0, 0, -s.depth * 0.5);
      planarUV(g, 1.012, 0.632);
      lids[v] = B.add(group, g, lidMat, "ws-colead-lid");
      lids[v].userData.variant = v;
    }
    const chassis = {};
    for (const v of LAPTOP_VARIANTS) {
      chassis[v] = new THREE.Group();
      chassis[v].name = "ws-colead-chassis-" + v;
      group.add(chassis[v]);
    }

    // pineapple-pro: seamless CNC unibody, mirror logo, slim hidden barrel hinge.
    const pro = chassis["pineapple-pro"];
    const logoMat = B.std({ color: 0xeceef2, roughness: 0.08, metalness: 1.0 });
    const logoGeo = pineappleLogo(THREE, B, 0.15, 0.0006);
    const logo = logoGeo ? B.add(pro, logoGeo, logoMat, "ws-colead-pro-logo", 0, 0, lidFace("pineapple-pro") + 0.0002) : null;
    const trimMat = B.std({ color: 0x3e4044, roughness: 0.32, metalness: 0.85 });
    B.add(pro, B.geo(new THREE.CylinderGeometry(0.0085, 0.0085, 0.8, 16, 1)), trimMat, "ws-colead-pro-hinge", 0, -0.316, -0.003).rotation.set(0, 0, Math.PI * 0.5);

    // ultrabook-x: sharp chamfers, slate lip over a stealth hinge, chrome hex-X emblem.
    const ux = chassis["ultrabook-x"];
    const uxFace = lidFace("ultrabook-x");
    const slate = B.std({ color: 0x23262c, roughness: 0.58, metalness: 0.32 });
    B.add(ux, B.geo(new THREE.BoxGeometry(0.986, 0.032, uxFace * 2 + 0.003)), slate, "ws-colead-ux-lip", 0, -0.297, 0);
    B.add(ux, B.geo(new THREE.CylinderGeometry(0.0075, 0.0075, 0.9, 12, 1)), slate, "ws-colead-ux-hinge", 0, -0.317, -0.004).rotation.set(0, 0, Math.PI * 0.5);
    const emblemMat = B.std({ color: 0xf5f6f8, roughness: 0.12, metalness: 1.0 });
    B.add(ux, B.geo(new THREE.ExtrudeGeometry(polygonRing(THREE, 6, 0.04, 0.032), {
      depth: 0.0006, bevelEnabled: true, bevelThickness: 0.0005, bevelSize: 0.0006, bevelSegments: 1, curveSegments: 1
    })), emblemMat, "ws-colead-ux-emblem", 0, 0, uxFace + 0.0002);
    const barGeo = B.geo(new THREE.BoxGeometry(0.0058, 0.054, 0.0012));
    for (const a of [1, -1]) B.add(ux, barGeo, emblemMat, "ws-colead-ux-emblem-bar", 0, 0, uxFace + 0.0007).rotation.set(0, 0, a * Math.PI / 4);
    B.add(ux, B.geo(new THREE.PlaneGeometry(0.94, 0.0028)), B.basic({ color: HEX.steel, transparent: true, opacity: 0.32, depthWrite: false }),
      "ws-colead-ux-rim", 0, 0.3065, uxFace + 0.0003);

    // field-unit: rugged CI chassis (beveled shell, louvers, telemetry, fasteners).
    const field = chassis["field-unit"];
    // Stepped perimeter: raised diamond-cut frame inside the slab chamfer.
    const metal = B.std({ color: HEX.slate, roughness: 0.24, metalness: 0.88 });
    const chamfer = B.add(field, B.chamferRing([0.992, 0.612, 0.045, 0.958, 0.578, 0.036], { depth: 0.0006, bevel: 0.0012, size: 0.0032, curveSegments: 5 }),
      metal, "ws-colead-lid-chamfer", 0, 0, LID_FACE_Z + 0.0012);

    // Recessed chamfered crest bezel + authentic CI crest inlay.
    const bezel = B.add(field, B.chamferRing([0.176, 0.176, 0.04, 0.152, 0.152, 0.03], { depth: 0.0008, bevel: 0.0012, size: 0.0028, curveSegments: 8 }),
      metal, "ws-colead-crest-bezel", 0, CREST_Y, LID_FACE_Z + 0.0012);
    const crestTex = B.tex(P.makeCrestTexture?.(THREE));
    const crestMat = B.textured(crestTex, HEX.anodized, { roughness: 0.36, metalness: 0.18, emissiveIntensity: THEME.dark.crestGlow });
    const crest = B.add(field, B.roundPlate(0.152, 0.152, 0.03), crestMat, "ws-colead-crest", 0, CREST_Y, LID_FACE_Z + 0.0003);

    // Cool steel catch-light riding the top chamfer step.
    const rimMat = B.basic({ color: HEX.steel, transparent: true, opacity: 0.4, depthWrite: false });
    const rim = B.add(field, B.geo(new THREE.PlaneGeometry(0.8, 0.0045)), rimMat, "ws-colead-rim", 0, 0.3035, LID_FACE_Z + 0.0032);

    // Top camera ridge / catch lip.
    const titanium = B.std({ color: HEX.titanium, roughness: 0.22, metalness: 0.9 });
    const lip = B.add(field, B.geo(new THREE.CylinderGeometry(0.0062, 0.0062, 0.2, 12, 1)), titanium, "ws-colead-lip", 0, 0.311, 0.0035);
    lip.rotation.set(0, 0, Math.PI * 0.5);

    // Vermilion signature stripe + recessed telemetry pip (upper right).
    const stripeMat = B.std({ color: HEX.vermilion, roughness: 0.4, metalness: 0.3, emissive: HEX.vermilion, emissiveIntensity: 0.14 });
    B.add(field, B.geo(new THREE.BoxGeometry(0.01, 0.104, 0.0016)), stripeMat, "ws-colead-signature", 0.41, 0.192, LID_FACE_Z + 0.0008);
    const ink = B.basic({ color: HEX.ink });
    B.add(field, B.geo(new THREE.CircleGeometry(0.0078, 16)), ink, "ws-colead-pip-socket", 0.41, 0.266, LID_FACE_Z + 0.0002);
    const pipMat = B.basic({ color: HEX.amber, transparent: true, opacity: 0.9, depthWrite: false });
    const pip = B.add(field, B.geo(new THREE.CircleGeometry(0.0048, 16)), pipMat, "ws-colead-pip", 0.41, 0.266, LID_FACE_Z + 0.0004);

    // Dual-knuckle hinge: anodized barrel + two chamfered titanium knuckles.
    const barrelMat = B.std({ color: HEX.anodized, roughness: 0.34, metalness: 0.72 });
    const hinge = B.add(field, B.geo(new THREE.CylinderGeometry(0.0165, 0.0165, 0.56, 20, 1)), barrelMat, "ws-colead-hinge", 0, -0.318, -0.002);
    hinge.rotation.set(0, 0, Math.PI * 0.5);
    const knuckleGeo = B.geo(lathe(THREE, [[0, -0.06], [0.0145, -0.06], [0.0185, -0.056], [0.0185, 0.056], [0.0145, 0.06], [0, 0.06]], 16));
    const knuckles = [-1, 1].map(sx => {
      const k = B.add(field, knuckleGeo, titanium, "ws-colead-hinge-knuckle", sx * 0.345, -0.318, -0.002);
      k.rotation.set(0, 0, Math.PI * 0.5);
      return k;
    });

    // Telemetry LED strip on the hinge spine + working scan glint.
    const ledTex = B.tex(P.makeLedStripTexture?.(THREE));
    const ledMat = B.basic({ color: HEX.amber, map: ledTex, transparent: true, opacity: 0.8, depthWrite: false });
    const hingeAccent = B.add(field, B.geo(new THREE.PlaneGeometry(0.17, 0.0105)), ledMat, "ws-colead-hinge-accent", 0, LED_Y, LID_FACE_Z + 0.0004);
    const glowTex = B.tex(P.makeGlowDotTexture?.(THREE));
    const scanMat = B.basic({ color: 0xfff1d6, map: glowTex, transparent: true, opacity: 0, depthWrite: false, blending: THREE.AdditiveBlending });
    const scan = B.add(field, B.geo(new THREE.PlaneGeometry(0.05, 0.022)), scanMat, "ws-colead-hinge-scan", 0, LED_Y, LID_FACE_Z + 0.0006);
    scan.visible = !!glowTex;

    // Screen side: clean dark inner bezel + faint panel (faces the avatar).
    const bezelIn = B.add(group, B.roundPlate(0.972, 0.592, 0.04), B.std({ color: 0x090a10, roughness: 0.2, metalness: 0 }), "ws-colead-inner-bezel", 0, 0, -LID_FACE_Z - 0.0002);
    bezelIn.rotation.set(0, Math.PI, 0);
    const panel = B.add(group, B.geo(new THREE.PlaneGeometry(0.91, 0.535)), B.basic({ color: 0x1a2036 }), "ws-colead-inner-panel", 0, 0.012, -LID_FACE_Z - 0.0004);
    panel.rotation.set(0, Math.PI, 0);

    // Keep the deck level at the rest angle and center the keys on the clip anchor.
    const deck = new THREE.Group();
    deck.name = "ws-colead-keyboard";
    deck.position.set(0, keyboardY, keyboardZ);
    deck.rotation.set(-lidTilt, 0, 0);
    group.add(deck);
    B.add(deck, B.geo(new THREE.BoxGeometry(0.97, 0.027, 0.50)), trimMat, "ws-colead-keyboard-deck", 0, -0.020, -0.032);
    const keys = [];
    for (let row = 0; row < 4; row++) {
      for (let col = 0; col < 12; col++) {
        const x = (col - 5.5) * 0.068;
        const z = (row - 1.5) * 0.057;
        keys.push(new THREE.Shape().moveTo(x - 0.029, z - 0.022).lineTo(x + 0.029, z - 0.022)
          .lineTo(x + 0.029, z + 0.022).lineTo(x - 0.029, z + 0.022).lineTo(x - 0.029, z - 0.022));
      }
    }
    const keycaps = B.add(deck, B.geo(new THREE.ExtrudeGeometry(keys, { depth: 0.006, bevelEnabled: false })),
      B.std({ color: HEX.ink, roughness: 0.75 }), "ws-colead-keycaps", 0, -0.006, 0);
    keycaps.rotation.set(-Math.PI * 0.5, 0, 0);

    const model = {
      group, deck, lid: lids["field-unit"], lids, chassis, lidMat, logo, logoMat, trimMat, emblemMat, bezelIn, panel,
      rim, crest, chamfer, bezel, lip, pip, hinge, knuckles, hingeAccent, scan,
      theme: "dark", crestBase: THEME.dark.crestGlow, glowScale: 1, variant: "", colorway: ""
    };
    setLaptopVariant(model, "field-unit", "field-navy");
    return model;
  }

  // Toggle the active chassis (visibility only: no rebuild, no allocation) and
  // tune the shared lid finish + trim/logo tints for the colorway.
  function setLaptopVariant(model, variant, colorwayId) {
    if (!model?.lids) return "";
    const v = LID_SPECS[variant] ? variant : "pineapple-pro";
    const cw = C.vrmPropStickers?.COLORWAYS?.[colorwayId] || null;
    for (const k of LAPTOP_VARIANTS) {
      model.lids[k].visible = k === v;
      model.chassis[k].visible = k === v;
    }
    const spec = LID_SPECS[v];
    const m = model.lidMat;
    model.lid = model.lids[v];
    m.roughness = spec.roughness;
    m.metalness = spec.metalness;
    if (cw && !m.map) {
      m.color.setHex(cw.chassis);
      m.emissive.setHex(cw.chassis);
    }
    model.glowScale = cw ? cw.glow : 1;
    m.emissiveIntensity = THEME[model.theme === "light" ? "light" : "dark"].lidGlow * model.glowScale;
    if (cw) {
      model.trimMat.color.setHex(cw.trim);
      model.logoMat.color.setHex(cw.logo);
      model.emblemMat.color.setHex(cw.logo);
    }
    const face = lidFace(v);
    model.bezelIn.position.z = -face - 0.0002;
    model.panel.position.z = -face - 0.0004;
    model.variant = v;
    model.colorway = cw ? cw.id : "";
    return v;
  }

  // "Pineapple Phone": screen faces +Z, frosted glass back/camera face -Z. The
  // extruded unibody's single-segment bevel reads as a chamfered brushed
  // titanium frame; glass and back plate cover its caps.
  function buildPhoneModel(THREE, kit) {
    const P = paint();
    const B = makeBuilder(THREE, kit);
    const { w, h, d } = PHONE_DIMS;
    const front = d * 0.5 + 0.005;
    const group = new THREE.Group();
    group.name = "ws-colead-phone";

    const bodyGeo = B.geo(new THREE.ExtrudeGeometry(makeRoundedRectShape(THREE, w, h, 0.034), {
      depth: d, bevelEnabled: true, bevelThickness: 0.0045, bevelSize: 0.0038, bevelSegments: 1, curveSegments: 7
    }));
    bodyGeo.translate(0, 0, -d * 0.5);
    const body = B.add(group, bodyGeo, B.std({ color: HEX.frame, roughness: 0.34, metalness: 0.92 }), "ws-colead-phone-body");

    // Antenna seams across the rails + tactile side buttons.
    const seamGeo = B.geo(new THREE.BoxGeometry(0.0026, 0.0028, 0.019));
    const seamMat = B.basic({ color: 0x14161f });
    for (const sx of [-1, 1]) for (const sy of [-1, 1]) B.add(group, seamGeo, seamMat, "ws-colead-phone-seam", sx * 0.109, sy * 0.158, 0);
    const btnMat = B.std({ color: HEX.frame, roughness: 0.26, metalness: 0.92 });
    const actionMat = B.std({ color: HEX.vermilion, roughness: 0.38, metalness: 0.35, emissive: HEX.vermilion, emissiveIntensity: 0.16 });
    const buttons = [[-1, 0.098, 0.04, btnMat], [-1, 0.046, 0.04, btnMat], [1, 0.064, 0.056, btnMat], [1, 0.128, 0.026, actionMat]].map(([sx, y, len, m]) =>
      B.add(group, B.geo(new THREE.BoxGeometry(0.0036, len, 0.0072)), m, m === actionMat ? "ws-colead-phone-action" : "ws-colead-phone-button", sx * 0.1098, y, 0));

    // Front: black glass + Werkschaft messenger HUD screen.
    B.add(group, B.roundPlate(w - 0.004, h - 0.004, 0.03), B.std({ color: 0x07080d, roughness: 0.12, metalness: 0.35 }), "ws-colead-phone-glass", 0, 0, front + 0.0002);
    const screenTex = B.tex(P.makePhoneScreenTexture?.(THREE, "dark"));
    const screenMat = B.textured(screenTex, HEX.navy, { roughness: 0.3, metalness: 0, emissiveIntensity: 0.5 });
    if (screenTex) screenMat.color.setHex(0x3a3a3a);
    const screen = B.add(group, B.roundPlate(0.194, 0.374, 0.024), screenMat, "ws-colead-phone-screen", 0, 0, front + 0.0005);

    const haloTex = B.tex(P.makeBuzzHaloTexture?.(THREE));
    const glow = B.add(group, B.geo(new THREE.PlaneGeometry(w * 1.24, h * 1.18)),
      B.basic({ color: HEX.amber, map: haloTex, transparent: true, opacity: 0, depthWrite: false }), "ws-colead-phone-buzz", 0, 0, d * 0.5 + 0.004);

    // Back: frosted satin glass (faces -Z) with a centered mirror pineapple.
    const backTex = B.tex(P.makePhoneBackTexture?.(THREE));
    const back = B.add(group, B.roundPlate(0.2, 0.38, 0.031), B.textured(backTex, HEX.glass, { roughness: 0.58, metalness: 0.3, emissiveIntensity: THEME.dark.backGlow }),
      "ws-colead-phone-back", 0, 0, -(front + 0.0002));
    back.rotation.set(0, Math.PI, 0);
    const logoGeo = pineappleLogo(THREE, B, 0.064, 0.0004);
    const logo = logoGeo ? B.add(group, logoGeo, B.std({ color: 0xeef0f4, roughness: 0.08, metalness: 1.0 }), "ws-colead-phone-logo", 0, 0, -(front + 0.0006)) : null;
    if (logo) logo.rotation.set(0, Math.PI, 0);

    // Minimal glossy glass camera plateau with triple sapphire-ring optics.
    const plateauZ = -(front + 0.0062);
    const islandGeo = B.geo(new THREE.ExtrudeGeometry(makeRoundedRectShape(THREE, 0.094, 0.106, 0.028, 0.5), {
      depth: 0.004, bevelEnabled: true, bevelThickness: 0.002, bevelSize: 0.002, bevelSegments: 1, curveSegments: 6
    }));
    const camera = B.add(group, islandGeo, B.std({ color: 0x353d50, roughness: 0.12, metalness: 0.42 }), "ws-colead-phone-camera", 0.045, 0.125, plateauZ + 0.002);
    // Slim titanium barrel: thin bright chamfer lip over a dark sapphire step.
    const ringMat = B.std({ color: HEX.frame, roughness: 0.28, metalness: 0.92, side: THREE.DoubleSide });
    const barrelGeo = B.geo(lathe(THREE, [[0.0168, 0], [0.0168, 0.0018], [0.0158, 0.003], [0.0142, 0.003], [0.0136, 0.0024]], 18));
    const lensTex = B.tex(P.makeLensTexture?.(THREE));
    const glassMat = B.textured(lensTex, 0x0b1020, { roughness: 0.06, metalness: 0.5, emissiveIntensity: 0.4 });
    const glassGeo = B.geo(new THREE.CircleGeometry(0.0134, 20));
    const lenses = [[0.068, 0.152], [0.068, 0.098], [0.022, 0.125]].map(([x, y]) => {
      const ring = B.add(group, barrelGeo, ringMat, "ws-colead-phone-lens", x, y, plateauZ);
      ring.rotation.set(-Math.PI * 0.5, 0, 0);
      const glass = B.add(group, glassGeo, glassMat, "ws-colead-phone-lens-glass", x, y, plateauZ - 0.0029);
      glass.rotation.set(0, Math.PI, 0);
      return ring;
    });
    const flashRing = B.add(group, B.geo(new THREE.RingGeometry(0.0062, 0.0084, 16)), ringMat, "ws-colead-phone-flash-ring", 0.022, 0.16, plateauZ - 0.0002);
    flashRing.rotation.set(0, Math.PI, 0);
    const flash = B.add(group, B.geo(new THREE.CircleGeometry(0.0062, 16)),
      B.std({ color: HEX.cream, roughness: 0.35, metalness: 0.05, emissive: HEX.amber, emissiveIntensity: 0.22 }), "ws-colead-phone-flash", 0.022, 0.16, plateauZ - 0.0003);
    flash.rotation.set(0, Math.PI, 0);
    const statusLed = B.add(group, B.geo(new THREE.CircleGeometry(0.0032, 12)),
      B.basic({ color: HEX.vermilion, transparent: true, opacity: 0.4, depthWrite: false }), "ws-colead-phone-status", 0.022, 0.0905, plateauZ - 0.0003);
    statusLed.rotation.set(0, Math.PI, 0);

    // Soft contact shadow grounding the desk phone (fades when held or flipped).
    let shadow = null;
    const shadowTex = B.tex(P.makeContactShadowTexture?.(THREE));
    if (shadowTex) {
      const shadowMat = B.basic({ color: 0x000000, map: shadowTex, transparent: true, opacity: 0.3, depthWrite: false });
      shadowMat.userData = { studioOpacity: 0.3 };
      shadow = B.add(group, B.geo(new THREE.PlaneGeometry(w * 1.55, h * 1.22)), shadowMat, "ws-colead-contact-shadow", 0.012, -0.024, -(d * 0.5 + 0.034));
      shadow.userData.contactShadow = true;
      shadow.renderOrder = -1;
    }

    return {
      group, body, screen, glow, back, logo, camera, lenses, buttons, flash, statusLed, shadow,
      screenMode: "dark", screenTextures: { dark: screenTex, light: null }, theme: "dark"
    };
  }

  // Theme hooks (wired through root.userData.onStudioTheme by the props module).
  function applyLaptopTheme(model, mode) {
    if (!model?.lid) return "dark";
    const m = mode === "light" ? "light" : "dark";
    model.theme = m;
    model.lid.material.emissiveIntensity = THEME[m].lidGlow * (model.glowScale || 1);
    model.crestBase = THEME[m].crestGlow;
    return m;
  }

  // Swap the screen between dark/light HUD textures; the light one is painted
  // lazily on first use and registered in the kit for disposal.
  function applyPhoneTheme(THREE, kit, model, mode) {
    if (!model?.screen) return "dark";
    const m = mode === "light" ? "light" : "dark";
    model.theme = m;
    if (model.back?.material) model.back.material.emissiveIntensity = THEME[m].backGlow;
    if (model.screenMode === m || !model.screenTextures.dark) return model.screenMode;
    let t = model.screenTextures[m];
    if (!t) {
      t = own(kit.textures, paint().makePhoneScreenTexture?.(THREE, m));
      if (!t) return model.screenMode;
      model.screenTextures[m] = t;
    }
    model.screen.material.map = t;
    model.screen.material.emissiveMap = t;
    model.screenMode = m;
    return m;
  }

  // Per frame: telemetry LED strip/pip, working scan glint, crest glow.
  function animateLaptop(model, s) {
    if (!model?.hingeAccent) return;
    const spec = TELEMETRY[s.state] || TELEMETRY.idle;
    const t = Number.isFinite(s.clock) ? s.clock : 0;
    const wave = Math.sin(t * spec.rate);
    const alpha = spec.blink ? (wave > 0 ? spec.base + spec.pulse : spec.base - spec.pulse) : spec.base + spec.pulse * wave;
    const hex = spec.hex >= 0 ? spec.hex : idleLedHex(s.accentRgb);
    const strip = model.hingeAccent.material;
    strip.color.setHex(hex);
    strip.opacity = clamp(alpha, 0, 1);
    if (model.pip?.material) {
      model.pip.material.color.setHex(hex);
      model.pip.material.opacity = clamp(alpha + 0.08, 0, 1);
    }
    if (model.scan?.material) {
      const f = (t * 0.75) % 1;
      model.scan.position.x = -0.085 + 0.17 * f;
      model.scan.material.opacity = spec.scan ? 0.85 * Math.sin(Math.PI * f) : 0;
    }
    if (model.crest?.material) {
      const level = clamp(Number.isFinite(s.level) ? s.level : 0.88, 0, 1);
      model.crest.material.emissiveIntensity = model.crestBase * (0.45 + 0.55 * level);
    }
  }

  function animatePhone(model, s) {
    if (!model?.statusLed?.material) return;
    const buzz = clamp(Number.isFinite(s.buzz) ? s.buzz : 0, 0, 1);
    const t = Number.isFinite(s.clock) ? s.clock : 0;
    model.statusLed.material.opacity = clamp(0.32 + buzz * 1.6 * (0.6 + 0.4 * Math.sin(t * 9)), 0, 1);
  }

  // Rendered triangles (shared geometries count once per mesh draw). Hidden
  // descendants (inactive chassis variants) are skipped; the root's own
  // visibility is ignored so a parked phone still reports its shown cost.
  function countTriangles(root) {
    const acc = { tris: 0, draws: 0 };
    const walk = (o, isRoot) => {
      if (!o || (!isRoot && o.visible === false)) return;
      const g = o.isMesh ? o.geometry : null;
      if (g) {
        acc.draws++;
        acc.tris += (g.index ? g.index.count : (g.attributes?.position?.count || 0)) / 3;
      }
      for (const c of o.children || []) walk(c, false);
    };
    walk(root, true);
    return { triangles: Math.round(acc.tris), drawCalls: acc.draws };
  }

  // Palm-fitted smartphone grip shared by Live (syncPhoneToHand) and the clip/v2
  // rig. The palm frame comes from computePalmFrame (world joint positions, so
  // VRM 0.x and 1.0 give the same frame): palmY wrist->middle knuckle, palmZ out
  // of the palm, center at 55% of the way to the knuckle.
  const GRIP_PALM_DEPTH = 0.774, GRIP_SCALE = 5.248;
  const GRIP_PITCH = 0.3094, GRIP_TILT = 0.3654, GRIP_ROLL = 1.2888;
  const PHONE_BEVEL = 0.0038, PHONE_BACK_DEPTH = 0.024;

  function createPhoneGrip(THREE) {
    const { Matrix4, Quaternion, Euler, Vector3 } = THREE;
    const basis = new Matrix4(), ax = new Vector3(), ay = new Vector3(), az = new Vector3();
    const left = new Quaternion().setFromEuler(new Euler(GRIP_PITCH, GRIP_TILT, GRIP_ROLL, "ZYX"));
    const right = new Quaternion().setFromEuler(new Euler(GRIP_PITCH, -GRIP_TILT, -GRIP_ROLL, "ZYX"));
    // Support of the tilted phone along the palm normal. Roll is in-plane.
    const tiltCos = Math.cos(GRIP_TILT);
    const depth = (PHONE_DIMS.w * 0.5 + PHONE_BEVEL) * Math.sin(GRIP_TILT) +
      (PHONE_DIMS.h * 0.5 + PHONE_BEVEL) * tiltCos * Math.sin(GRIP_PITCH) +
      PHONE_BACK_DEPTH * tiltCos * Math.cos(GRIP_PITCH);
    // out: { position: Vector3, quaternion: Quaternion }; returns the phone scale.
    function solve(frame, calScale, out) {
      const { palmX: px, palmY: py, palmZ: pz, center: pc } = frame;
      const isRight = frame.side === "right";
      basis.makeBasis(ax.set(px.x, px.y, px.z), ay.set(py.x, py.y, py.z), az.set(pz.x, pz.y, pz.z));
      out.quaternion.setFromRotationMatrix(basis).multiply(isRight ? right : left);
      const scale = frame.length * GRIP_SCALE * calScale;
      const lift = frame.width * GRIP_PALM_DEPTH + depth * scale;
      const across = frame.length * (isRight ? -0.312 : 0.312);
      const along = frame.length * -0.166;
      out.position.set(
        pc.x + px.x * across + py.x * along + pz.x * lift,
        pc.y + px.y * across + py.y * along + pz.y * lift,
        pc.z + px.z * across + py.z * along + pz.z * lift
      );
      return scale;
    }
    return { solve };
  }

  C.vrmPropModels = {
    createPhoneGrip,
    HEX,
    PHONE_DIMS,
    CREST_Y,
    TELEMETRY,
    THEME,
    LID_SPECS,
    LAPTOP_VARIANTS,
    classifyTelemetry,
    idleLedHex,
    makeRoundedRectShape,
    planarUV,
    buildLaptopModel,
    buildPhoneModel,
    setLaptopVariant,
    applyLaptopTheme,
    applyPhoneTheme,
    animateLaptop,
    animatePhone,
    countTriangles
  };
})(window.WsCompanion);
