(function (C) {
  "use strict";

  // ============================================================================
  // Werkschaft CI Field Hardware: procedural 3D builders for the co-lead props
  // ============================================================================
  // buildLaptopModel / buildPhoneModel assemble geometry and materials once per
  // prop build. Every allocation lands in the caller's kit ({ geometries,
  // materials, textures }), so createCoLeadProps().dispose() frees all GPU
  // resources. Per-frame helpers (animateLaptop / animatePhone) only mutate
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
    steel: 0xc8cfdc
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

  // Laptop: lid back faces +Z (camera), screen faces -Z (avatar). The lid slab
  // stays children[0]; nothing extends below the hinge so the projected AABB
  // used by the dynamic scissor overlay stays tight.
  function buildLaptopModel(THREE, kit) {
    const P = paint();
    const B = makeBuilder(THREE, kit);
    const group = new THREE.Group();
    group.name = "ws-colead-laptop";

    // CNC-milled rounded slab with a single-segment diamond-cut edge chamfer.
    const lidGeo = B.geo(new THREE.ExtrudeGeometry(makeRoundedRectShape(THREE, 1.0, 0.62, 0.048), {
      depth: 0.012, bevelEnabled: true, bevelThickness: 0.007, bevelSize: 0.006, bevelSegments: 1, curveSegments: 8
    }));
    lidGeo.translate(0, 0, -0.006);
    planarUV(lidGeo, 1.012, 0.632);
    const lidTex = B.tex(P.makeLidTexture?.(THREE));
    const lidMat = B.textured(lidTex, HEX.navy, { roughness: 0.4, metalness: 0.5, emissiveIntensity: THEME.dark.lidGlow });
    const lid = B.add(group, lidGeo, lidMat, "ws-colead-lid");

    // Stepped perimeter: raised diamond-cut frame inside the slab chamfer.
    const metal = B.std({ color: HEX.slate, roughness: 0.24, metalness: 0.88 });
    const chamfer = B.add(group, B.chamferRing([0.992, 0.612, 0.045, 0.958, 0.578, 0.036], { depth: 0.0006, bevel: 0.0012, size: 0.0032, curveSegments: 5 }),
      metal, "ws-colead-lid-chamfer", 0, 0, LID_FACE_Z + 0.0012);

    // Recessed chamfered crest bezel + authentic CI crest inlay.
    const bezel = B.add(group, B.chamferRing([0.176, 0.176, 0.04, 0.152, 0.152, 0.03], { depth: 0.0008, bevel: 0.0012, size: 0.0028, curveSegments: 8 }),
      metal, "ws-colead-crest-bezel", 0, CREST_Y, LID_FACE_Z + 0.0012);
    const crestTex = B.tex(P.makeCrestTexture?.(THREE));
    const crestMat = B.textured(crestTex, HEX.anodized, { roughness: 0.36, metalness: 0.18, emissiveIntensity: THEME.dark.crestGlow });
    const crest = B.add(group, B.roundPlate(0.152, 0.152, 0.03), crestMat, "ws-colead-crest", 0, CREST_Y, LID_FACE_Z + 0.0003);

    // Cool steel catch-light riding the top chamfer step.
    const rimMat = B.basic({ color: HEX.steel, transparent: true, opacity: 0.4, depthWrite: false });
    const rim = B.add(group, B.geo(new THREE.PlaneGeometry(0.8, 0.0045)), rimMat, "ws-colead-rim", 0, 0.3035, LID_FACE_Z + 0.0032);

    // Top camera ridge / catch lip.
    const titanium = B.std({ color: HEX.titanium, roughness: 0.22, metalness: 0.9 });
    const lip = B.add(group, B.geo(new THREE.CylinderGeometry(0.0062, 0.0062, 0.2, 12, 1)), titanium, "ws-colead-lip", 0, 0.311, 0.0035);
    lip.rotation.set(0, 0, Math.PI * 0.5);

    // Vermilion signature stripe + recessed telemetry pip (upper right).
    const stripeMat = B.std({ color: HEX.vermilion, roughness: 0.4, metalness: 0.3, emissive: HEX.vermilion, emissiveIntensity: 0.14 });
    B.add(group, B.geo(new THREE.BoxGeometry(0.01, 0.104, 0.0016)), stripeMat, "ws-colead-signature", 0.41, 0.192, LID_FACE_Z + 0.0008);
    const ink = B.basic({ color: HEX.ink });
    B.add(group, B.geo(new THREE.CircleGeometry(0.0078, 16)), ink, "ws-colead-pip-socket", 0.41, 0.266, LID_FACE_Z + 0.0002);
    const pipMat = B.basic({ color: HEX.amber, transparent: true, opacity: 0.9, depthWrite: false });
    const pip = B.add(group, B.geo(new THREE.CircleGeometry(0.0048, 16)), pipMat, "ws-colead-pip", 0.41, 0.266, LID_FACE_Z + 0.0004);

    // Dual-knuckle hinge: anodized barrel + two chamfered titanium knuckles.
    const barrelMat = B.std({ color: HEX.anodized, roughness: 0.34, metalness: 0.72 });
    const hinge = B.add(group, B.geo(new THREE.CylinderGeometry(0.0165, 0.0165, 0.56, 20, 1)), barrelMat, "ws-colead-hinge", 0, -0.318, -0.002);
    hinge.rotation.set(0, 0, Math.PI * 0.5);
    const knuckleGeo = B.geo(lathe(THREE, [[0, -0.06], [0.0145, -0.06], [0.0185, -0.056], [0.0185, 0.056], [0.0145, 0.06], [0, 0.06]], 16));
    const knuckles = [-1, 1].map(sx => {
      const k = B.add(group, knuckleGeo, titanium, "ws-colead-hinge-knuckle", sx * 0.345, -0.318, -0.002);
      k.rotation.set(0, 0, Math.PI * 0.5);
      return k;
    });

    // Telemetry LED strip on the hinge spine + working scan glint.
    const ledTex = B.tex(P.makeLedStripTexture?.(THREE));
    const ledMat = B.basic({ color: HEX.amber, map: ledTex, transparent: true, opacity: 0.8, depthWrite: false });
    const hingeAccent = B.add(group, B.geo(new THREE.PlaneGeometry(0.17, 0.0105)), ledMat, "ws-colead-hinge-accent", 0, LED_Y, LID_FACE_Z + 0.0004);
    const glowTex = B.tex(P.makeGlowDotTexture?.(THREE));
    const scanMat = B.basic({ color: 0xfff1d6, map: glowTex, transparent: true, opacity: 0, depthWrite: false, blending: THREE.AdditiveBlending });
    const scan = B.add(group, B.geo(new THREE.PlaneGeometry(0.05, 0.022)), scanMat, "ws-colead-hinge-scan", 0, LED_Y, LID_FACE_Z + 0.0006);
    scan.visible = !!glowTex;

    // Screen side: clean dark inner bezel + faint panel (faces the avatar).
    const bezelIn = B.add(group, B.roundPlate(0.972, 0.592, 0.04), B.std({ color: 0x090a10, roughness: 0.2, metalness: 0 }), "ws-colead-inner-bezel", 0, 0, -LID_FACE_Z - 0.0002);
    bezelIn.rotation.set(0, Math.PI, 0);
    const panel = B.add(group, B.geo(new THREE.PlaneGeometry(0.91, 0.535)), B.basic({ color: 0x1a2036 }), "ws-colead-inner-panel", 0, 0.012, -LID_FACE_Z - 0.0004);
    panel.rotation.set(0, Math.PI, 0);

    return { group, lid, rim, crest, chamfer, bezel, lip, pip, hinge, knuckles, hingeAccent, scan, theme: "dark", crestBase: THEME.dark.crestGlow };
  }

  // Phone: screen faces +Z, back plate/camera face -Z. The extruded unibody's
  // walls read as titanium-slate rails; glass and back plate cover its caps.
  function buildPhoneModel(THREE, kit) {
    const P = paint();
    const B = makeBuilder(THREE, kit);
    const { w, h, d } = PHONE_DIMS;
    const front = d * 0.5 + 0.005;
    const group = new THREE.Group();
    group.name = "ws-colead-phone";

    const bodyGeo = B.geo(new THREE.ExtrudeGeometry(makeRoundedRectShape(THREE, w, h, 0.032), {
      depth: d, bevelEnabled: true, bevelThickness: 0.005, bevelSize: 0.004, bevelSegments: 2, curveSegments: 6
    }));
    bodyGeo.translate(0, 0, -d * 0.5);
    const body = B.add(group, bodyGeo, B.std({ color: HEX.rail, roughness: 0.3, metalness: 0.86 }), "ws-colead-phone-body");

    // Antenna seams across the rails + tactile side buttons.
    const seamGeo = B.geo(new THREE.BoxGeometry(0.0026, 0.0028, 0.019));
    const seamMat = B.basic({ color: 0x14161f });
    for (const sx of [-1, 1]) for (const sy of [-1, 1]) B.add(group, seamGeo, seamMat, "ws-colead-phone-seam", sx * 0.109, sy * 0.158, 0);
    const btnMat = B.std({ color: HEX.titanium, roughness: 0.24, metalness: 0.9 });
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

    // Back: frosted navy plate with mini crest (faces -Z).
    const backTex = B.tex(P.makePhoneBackTexture?.(THREE));
    const back = B.add(group, B.roundPlate(0.2, 0.38, 0.029), B.textured(backTex, HEX.navy, { roughness: 0.55, metalness: 0.45, emissiveIntensity: THEME.dark.backGlow }),
      "ws-colead-phone-back", 0, 0, -(front + 0.0002));
    back.rotation.set(0, Math.PI, 0);

    // Machined chamfered camera plateau with triple sapphire-ring optics.
    const plateauZ = -(front + 0.0062);
    const islandGeo = B.geo(new THREE.ExtrudeGeometry(makeRoundedRectShape(THREE, 0.094, 0.106, 0.026, 0.5), {
      depth: 0.004, bevelEnabled: true, bevelThickness: 0.002, bevelSize: 0.002, bevelSegments: 1, curveSegments: 5
    }));
    const camera = B.add(group, islandGeo, B.std({ color: 0x262c46, roughness: 0.26, metalness: 0.78 }), "ws-colead-phone-camera", 0.045, 0.125, plateauZ + 0.002);
    // Slim titanium-slate barrel: thin bright chamfer lip over a dark sapphire step.
    const ringMat = B.std({ color: HEX.rail, roughness: 0.3, metalness: 0.9, side: THREE.DoubleSide });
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
      group, body, screen, glow, back, camera, lenses, buttons, flash, statusLed, shadow,
      screenMode: "dark", screenTextures: { dark: screenTex, light: null }, theme: "dark"
    };
  }

  // Theme hooks (wired through root.userData.onStudioTheme by the props module).
  function applyLaptopTheme(model, mode) {
    if (!model?.lid) return "dark";
    const m = mode === "light" ? "light" : "dark";
    model.theme = m;
    model.lid.material.emissiveIntensity = THEME[m].lidGlow;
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

  // Rendered triangles (shared geometries count once per mesh draw).
  function countTriangles(root) {
    let tris = 0;
    let draws = 0;
    root?.traverse?.(o => {
      const g = o.isMesh ? o.geometry : null;
      if (!g) return;
      draws++;
      tris += (g.index ? g.index.count : (g.attributes?.position?.count || 0)) / 3;
    });
    return { triangles: Math.round(tris), drawCalls: draws };
  }

  C.vrmPropModels = {
    HEX,
    PHONE_DIMS,
    CREST_Y,
    TELEMETRY,
    THEME,
    classifyTelemetry,
    idleLedHex,
    makeRoundedRectShape,
    planarUV,
    buildLaptopModel,
    buildPhoneModel,
    applyLaptopTheme,
    applyPhoneTheme,
    animateLaptop,
    animatePhone,
    countTriangles
  };
})(window.WsCompanion);
