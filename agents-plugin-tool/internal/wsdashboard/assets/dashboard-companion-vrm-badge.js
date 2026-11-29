(function (C) {
  "use strict";

  // ============================================================================
  // Werkschaft CI enamel lapel pin (3D), auto-fitted to any VRM 0.x / 1.0 chest
  // ============================================================================
  // A 36 mm x 3.5 mm pin: lathe-turned brushed titanium bezel around a recessed
  // obsidian enamel face (#181c24) whose Canvas2D texture carries the official
  // Werkschaft mark (vrmPropPaint.drawWerkschaftMark) as raised polished metal
  // cloisonne lines over amber/vermilion enamel, under a clear specular glaze.
  //
  // Placement runs ONCE per attach: skinned torso triangles near the anatomical
  // left upper chest are gathered (skin weight >= 0.5 on spine..upperChest
  // descendants, so hair/arms/neckwear never win), cached in bone-local space,
  // and a 3x3 ray grid cast from in front of the chest picks the closest
  // front-facing surface. The pin is parented to the upperChest (-> chest ->
  // spine) skinning bone, so the frame loop pays zero raycasts or allocations.
  // The torso frame comes from the arm/neck joints after rotateVRM0, so the
  // front and the anatomical left are identical for VRM 0.x and 1.0.
  //
  // pack.json calibration.badge = { enabled, offset: [x, y, z] (m), scale } is
  // additive (T0): defaults are pruned and the props validator ignores it.

  const RADIUS = 0.018;
  const THICK = 0.0035;
  const HALF_T = THICK / 2;
  const FACE_R = 0.01505;
  const FACE_Z = 0.0024;
  const SEGMENTS = 72;
  // Lathe profile (radius, height from the back plane): flat back, chamfer,
  // outer wall, rounded crown and an inner lip dropping to the recessed face.
  const BEZEL_PROFILE = [
    [0, 0], [0.0172, 0], [0.0179, 0.0004], [0.018, 0.0012], [0.018, 0.0021],
    [0.01795, 0.0027], [0.0176, 0.0032], [0.0169, 0.0035], [0.0159, 0.0035],
    [0.0154, 0.0032], [0.01515, 0.0027], [0.01505, 0.0023]
  ];
  const MARK_FRAC = 0.82;
  const MARK_CENTER = [256, 238];
  // Glaze dome: face normals lean radially up to ~11 deg at the rim (positions
  // stay flat, so no z-fighting) so the clear glaze throws a localized glint
  // instead of mirroring a studio softbox across the whole disc.
  const DOME = Math.tan(11 * Math.PI / 180);
  const CLEARANCE = 0.00125;
  const MAX_TILT = 35 * Math.PI / 180;
  const MAX_LIFT = 0.004;
  const GRID = 0.0105;
  const KEEP_TOL = 0.012;
  const LAT = 0.34;
  const DROP = 0.36;
  const REACH = 1.2;
  const MAX_DEPTH = 0.7;
  const FALLBACK_DEPTH = 0.34;
  const REGION_R = 0.16;
  const MIN_FACING = 0.17;
  const BONE_CHAIN = ["upperChest", "chest", "spine"];
  const EXCLUDE_RE = /hair|outline/i;
  const LIMITS = Object.freeze({ x: [-0.08, 0.08], y: [-0.08, 0.08], z: [-0.02, 0.04], scale: [0.6, 1.6] });
  const ENAMEL = "#181c24";

  const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));
  const round = (v, d) => { const k = 10 ** d; return Math.round(v * k) / k; };
  const now = () => (typeof performance !== "undefined" && performance.now ? performance.now() : Date.now());

  // ---- calibration (pack.json `calibration.badge`) ---------------------------

  function num(v, lim, dflt) {
    const n = Number(v);
    return Number.isFinite(n) ? clamp(n, lim[0], lim[1]) : dflt;
  }

  function normalizeBadgeCalibration(cal) {
    const raw = cal && typeof cal === "object" ? cal.badge : null;
    const b = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
    const o = Array.isArray(b.offset) ? b.offset : [];
    return {
      enabled: b.enabled !== false,
      offset: [num(o[0], LIMITS.x, 0), num(o[1], LIMITS.y, 0), num(o[2], LIMITS.z, 0)],
      scale: num(b.scale, LIMITS.scale, 1)
    };
  }

  // Patch { enabled?, x?, y?, z?, scale? } into cal.badge, pruning defaults so an
  // untouched pack keeps no `badge` key (no false dirty state, byte-stable saves).
  function writeBadgeCalibration(cal, patch) {
    if (!cal || typeof cal !== "object") return normalizeBadgeCalibration(null);
    const cur = normalizeBadgeCalibration(cal);
    const p = patch && typeof patch === "object" ? patch : {};
    if ("enabled" in p) cur.enabled = p.enabled !== false;
    ["x", "y", "z"].forEach((k, i) => { if (k in p) cur.offset[i] = num(p[k], LIMITS[k], 0); });
    if ("scale" in p) cur.scale = num(p.scale, LIMITS.scale, 1);
    const out = {};
    if (!cur.enabled) out.enabled = false;
    if (cur.offset.some(v => Math.abs(v) > 1e-9)) out.offset = cur.offset.map(v => round(v, 4));
    if (Math.abs(cur.scale - 1) > 1e-9) out.scale = round(cur.scale, 3);
    if (Object.keys(out).length) cal.badge = out;
    else delete cal.badge;
    return normalizeBadgeCalibration(cal);
  }

  // "Reset to Auto-Raycast": drop the manual offset/scale, keep the toggle.
  const resetBadgeCalibration = cal => writeBadgeCalibration(cal, { x: 0, y: 0, z: 0, scale: 1 });

  // ---- pin model ---------------------------------------------------------------

  function paintFace(THREE, P, size, data) {
    if (typeof THREE?.CanvasTexture !== "function") return null;
    const c = P?.makeCanvas?.(size, size);
    if (!c || typeof P.drawWerkschaftMark !== "function") return null;
    const { canvas, ctx } = c;
    const h = size / 2;
    if (data) {
      // R = height (bump), G = roughness, B = metalness.
      ctx.fillStyle = "rgb(76,115,0)";
      ctx.fillRect(0, 0, size, size);
    } else {
      const g = ctx.createRadialGradient(h * 0.78, h * 0.66, size * 0.04, h, h, h);
      g.addColorStop(0, "#252a36");
      g.addColorStop(0.55, ENAMEL);
      g.addColorStop(1, "#101319");
      ctx.fillStyle = g;
      ctx.fillRect(0, 0, size, size);
    }
    if (typeof ctx.arc === "function" && typeof ctx.stroke === "function") {
      ctx.strokeStyle = data ? "rgb(210,70,255)" : "#c9ccd3";
      ctx.lineWidth = size * 0.016;
      ctx.beginPath();
      ctx.arc(h, h, h - size * 0.011, 0, Math.PI * 2);
      ctx.stroke();
    }
    const s = size * MARK_FRAC;
    const k = s / 512;
    const opts = data
      ? { badge: false, torso: "rgb(96,105,0)", head: "rgb(96,105,0)", outline: "rgb(255,64,255)" }
      : { badge: false };
    P.drawWerkschaftMark(ctx, h - MARK_CENTER[0] * k, h - MARK_CENTER[1] * k, s, opts);
    if (!data) return P.toTexture(THREE, canvas, { name: "ws-ci-badge-face", anisotropy: 8 });
    const tex = new THREE.CanvasTexture(canvas);
    tex.name = "ws-ci-badge-data";
    tex.anisotropy = 4;
    tex.needsUpdate = true;
    return tex;
  }

  function paintShadow(THREE, P) {
    if (typeof THREE?.CanvasTexture !== "function") return null;
    const c = P?.makeCanvas?.(64, 64);
    if (!c || typeof c.ctx.createRadialGradient !== "function") return null;
    const { canvas, ctx } = c;
    ctx.fillStyle = "#000";
    ctx.fillRect(0, 0, 64, 64);
    const g = ctx.createRadialGradient(32, 32, 0, 32, 32, 32);
    g.addColorStop(0, "#fff");
    g.addColorStop(0.7, "#d8d8d8");
    g.addColorStop(0.84, "#5a5a5a");
    g.addColorStop(1, "#000");
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, 64, 64);
    const tex = new THREE.CanvasTexture(canvas);
    tex.name = "ws-ci-badge-shadow";
    tex.needsUpdate = true;
    return tex;
  }

  // Builds the pin once. Local frame: +Z = outward surface normal, +Y = up,
  // +X = wearer's left; the volume is centred on z = 0 (+-1.75 mm).
  function buildPinModel(THREE, P = C.vrmPropPaint) {
    const geometries = [];
    const materials = [];
    const textures = [];
    const keep = (list, v) => { if (v) list.push(v); return v; };
    const Physical = THREE.MeshPhysicalMaterial || THREE.MeshStandardMaterial;
    const group = new THREE.Group();
    group.name = "ws-ci-badge";

    const bezelGeo = keep(geometries, new THREE.LatheGeometry(BEZEL_PROFILE.map(([r, z]) => new THREE.Vector2(r, z)), SEGMENTS));
    bezelGeo.rotateX(Math.PI / 2);
    bezelGeo.translate(0, 0, -HALF_T);
    const bezelMat = keep(materials, new Physical({ color: 0xb9bec6, metalness: 1, roughness: 0.38 }));
    bezelMat.name = "ws-ci-badge-bezel";
    // Lathe u runs around the rim, so anisotropy reads as a turned/brushed finish.
    if ("anisotropy" in bezelMat) bezelMat.anisotropy = 0.7;
    const bezel = new THREE.Mesh(bezelGeo, bezelMat);
    bezel.name = "ws-ci-badge-bezel";

    const faceGeo = keep(geometries, new THREE.CircleGeometry(FACE_R, SEGMENTS));
    faceGeo.translate(0, 0, FACE_Z - HALF_T);
    const fp = faceGeo.attributes.position, fn = faceGeo.attributes.normal;
    for (let i = 0; i < fp.count; i++) {
      const x = fp.getX(i) / FACE_R * DOME, y = fp.getY(i) / FACE_R * DOME, l = Math.hypot(x, y, 1);
      fn.setXYZ(i, x / l, y / l, 1 / l);
    }
    fn.needsUpdate = true;
    const faceTex = keep(textures, paintFace(THREE, P, 1024, false));
    const dataTex = keep(textures, faceTex ? paintFace(THREE, P, 512, true) : null);
    const faceMat = keep(materials, new Physical(faceTex && dataTex ? {
      map: faceTex,
      emissiveMap: faceTex,
      emissive: 0xffffff,
      emissiveIntensity: 0.07,
      bumpMap: dataTex,
      bumpScale: 2.2,
      roughnessMap: dataTex,
      metalnessMap: dataTex,
      roughness: 1,
      metalness: 1
    } : { color: ENAMEL, roughness: 0.3, metalness: 0.35 }));
    faceMat.name = "ws-ci-badge-face";
    // Dark dielectric enamel: lower F0 so studio softboxes don't grey it out;
    // a satin glaze lobe keeps the key-light glint soft instead of blown out.
    if ("specularIntensity" in faceMat) faceMat.specularIntensity = 0.4;
    if ("clearcoat" in faceMat) { faceMat.clearcoat = 0.65; faceMat.clearcoatRoughness = 0.24; }
    const face = new THREE.Mesh(faceGeo, faceMat);
    face.name = "ws-ci-badge-face";

    // Soft contact shadow just behind the back plane grounds the pin on cloth.
    const shadowGeo = keep(geometries, new THREE.PlaneGeometry(RADIUS * 2.62, RADIUS * 2.62));
    shadowGeo.translate(0, 0, -HALF_T - 0.00015);
    const shadowTex = keep(textures, paintShadow(THREE, P));
    const shadowMat = keep(materials, new THREE.MeshBasicMaterial({
      color: 0x05060a,
      alphaMap: shadowTex,
      transparent: true,
      opacity: shadowTex ? 0.42 : 0,
      depthWrite: false,
      polygonOffset: true,
      polygonOffsetFactor: -2,
      polygonOffsetUnits: -2
    }));
    shadowMat.name = "ws-ci-badge-shadow";
    const shadow = new THREE.Mesh(shadowGeo, shadowMat);
    shadow.name = "ws-ci-badge-shadow";
    shadow.visible = !!shadowTex;
    shadow.renderOrder = 1;

    group.add(shadow, bezel, face);
    return { group, geometries, materials, textures, meshes: { bezel, face, shadow } };
  }

  function disposeModel(model) {
    if (!model) return;
    model.group.removeFromParent?.();
    for (const list of [model.textures, model.materials, model.geometries]) {
      for (const r of list) { try { r.dispose(); } catch (_) { /* ignore */ } }
      list.length = 0;
    }
  }

  // ---- one-time surface fit ------------------------------------------------

  const boneNode = (h, name) => h?.getRawBoneNode?.(name) || h?.getNormalizedBoneNode?.(name) || null;

  // spine subtree minus the neck/head and both arm chains (raw skinning bones).
  function torsoBones(h) {
    const set = new Set();
    const root = boneNode(h, "spine") || boneNode(h, "chest") || boneNode(h, "upperChest");
    if (!root) return set;
    const stop = new Set(["neck", "head", "leftUpperArm", "rightUpperArm"].map(n => boneNode(h, n)).filter(Boolean));
    const walk = n => {
      if (!n || stop.has(n)) return;
      set.add(n);
      for (const c of n.children || []) walk(c);
    };
    walk(root);
    return set;
  }

  const comp = (a, i, k) => (k === 0 ? a.getX(i) : k === 1 ? a.getY(i) : k === 2 ? a.getZ(i) : a.getW(i));

  // Resolves the bone + torso frame and caches nearby torso triangles in
  // bone-local space. Returns null when the rig has no usable torso bone.
  function prepareFit(THREE, vrm) {
    const h = vrm?.humanoid;
    let boneName = "";
    let node = null;
    for (const n of BONE_CHAIN) {
      node = boneNode(h, n);
      if (node) { boneName = n; break; }
    }
    if (!node || !vrm.scene) return null;
    try { h.update?.(); } catch (_) { /* ignore */ }
    vrm.scene.updateMatrixWorld(true);
    const V = () => new THREE.Vector3();
    const wp = n => { const b = boneNode(h, n); return b ? b.getWorldPosition(V()) : null; };
    const origin = node.getWorldPosition(V());
    const la = wp("leftUpperArm");
    const ra = wp("rightUpperArm");
    const left = la && ra ? la.clone().sub(ra) : V();
    let span = left.length();
    if (!(span > 1e-4)) { left.set(1, 0, 0); span = 0.3; }
    left.normalize();
    const unit = clamp(span, 0.12, 0.8);
    const top = wp("neck") || wp("head");
    const up = top ? top.sub(origin) : V().set(0, 1, 0);
    up.addScaledVector(left, -up.dot(left));
    if (up.lengthSq() < 1e-10) up.set(0, 1, 0);
    up.normalize();
    const fwd = V().crossVectors(left, up).normalize();
    up.crossVectors(fwd, left).normalize();
    const target = (la && ra ? la.clone().add(ra).multiplyScalar(0.5) : origin.clone())
      .addScaledVector(left, LAT * unit).addScaledVector(up, -DROP * unit);

    const inv = node.matrixWorld.clone().invert();
    const ls = 1 / Math.max(1e-6, node.matrixWorld.getMaxScaleOnAxis());
    const flipBone = inv.determinant() < 0;
    const reach = REACH * unit;
    const torso = torsoBones(h);
    const out = [];
    let meshes = 0;
    const pos = V();
    const rel = V();
    vrm.scene.traverseVisible(obj => {
      if (!obj.isSkinnedMesh || EXCLUDE_RE.test(obj.name || "") || typeof obj.getVertexPosition !== "function") return;
      const g = obj.geometry;
      const pa = g?.attributes?.position;
      const si = g?.attributes?.skinIndex;
      const sw = g?.attributes?.skinWeight;
      const bones = obj.skeleton?.bones;
      if (!pa || !si || !sw || !bones) return;
      const n = pa.count;
      const mark = new Uint8Array(n);
      const wpos = new Float32Array(n * 3);
      let near = 0;
      for (let i = 0; i < n; i++) {
        let w = 0;
        for (let k = 0; k < 4; k++) {
          const wk = comp(sw, i, k);
          if (wk > 0 && torso.has(bones[comp(si, i, k)])) w += wk;
        }
        if (w < 0.5) continue;
        obj.getVertexPosition(i, pos).applyMatrix4(obj.matrixWorld);
        pos.toArray(wpos, i * 3);
        rel.subVectors(pos, target);
        const d = rel.dot(fwd);
        const lat = rel.addScaledVector(fwd, -d).length();
        mark[i] = lat <= REGION_R && d > -0.06 && d < reach ? 2 : 1;
        if (mark[i] === 2) near++;
      }
      if (!near) return;
      meshes++;
      const flip = (obj.matrixWorld.determinant() < 0) !== flipBone;
      const idx = g.index;
      const triCount = Math.floor((idx ? idx.count : n) / 3);
      for (let t = 0; t < triCount; t++) {
        const a = idx ? idx.getX(t * 3) : t * 3;
        let b = idx ? idx.getX(t * 3 + 1) : t * 3 + 1;
        let c = idx ? idx.getX(t * 3 + 2) : t * 3 + 2;
        if (!mark[a] || !mark[b] || !mark[c] || (mark[a] | mark[b] | mark[c]) < 2) continue;
        if (flip) { const s = b; b = c; c = s; }
        for (const v of [a, b, c]) {
          pos.fromArray(wpos, v * 3).applyMatrix4(inv);
          out.push(pos.x, pos.y, pos.z);
        }
      }
    });
    const local = v => v.clone().transformDirection(inv);
    return {
      node,
      boneName,
      nodeName: node.name || "",
      version: String(vrm.meta?.metaVersion ?? ""),
      ls,
      unit,
      span,
      target: target.clone().applyMatrix4(inv),
      left: local(left),
      up: local(up),
      fwd: local(fwd),
      tris: Float32Array.from(out),
      triCount: out.length / 9,
      meshes
    };
  }

  function makeScratch(THREE) {
    const V = () => new THREE.Vector3();
    return { ray: new THREE.Ray(), a: V(), b: V(), c: V(), hit: V(), e1: V(), e2: V(), n: V(), center: V(), m: new THREE.Matrix4() };
  }

  // 3x3 grid inside the pin footprint; closest valid front-facing hit per ray.
  function castGrid(fit, cal, s) {
    const { tris, triCount, left, up, fwd, ls, unit } = fit;
    const reach = REACH * unit * ls;
    const maxDepth = MAX_DEPTH * unit * ls;
    const step = GRID * cal.scale * ls;
    s.center.copy(fit.target).addScaledVector(left, cal.offset[0] * ls).addScaledVector(up, cal.offset[1] * ls);
    const { ray, a, b, c, hit, e1, e2, n } = s;
    const hits = [];
    for (let j = -1; j <= 1; j++) {
      for (let i = -1; i <= 1; i++) {
        ray.origin.copy(s.center).addScaledVector(left, i * step).addScaledVector(up, j * step).addScaledVector(fwd, reach);
        ray.direction.copy(fwd).negate();
        let best = Infinity;
        let bp = null;
        let bn = null;
        for (let t = 0; t < triCount; t++) {
          const o = t * 9;
          a.fromArray(tris, o);
          b.fromArray(tris, o + 3);
          c.fromArray(tris, o + 6);
          if (!ray.intersectTriangle(a, b, c, true, hit)) continue;
          const d = hit.distanceTo(ray.origin);
          const depth = reach - d;
          if (d >= best || depth < -0.02 * ls || depth > maxDepth) continue;
          n.crossVectors(e1.subVectors(b, a), e2.subVectors(c, a)).normalize();
          if (n.dot(fwd) < MIN_FACING) continue;
          best = d;
          bp = hit.clone();
          bn = n.clone();
        }
        if (bp) hits.push({ p: bp, n: bn, t: best, center: i === 0 && j === 0 });
      }
    }
    return hits;
  }

  // Bone-local pose for the pin from the cached fit + calibration.
  function placeBadge(THREE, fit, cal, s = makeScratch(THREE)) {
    const { left, up, fwd, ls, unit } = fit;
    const hits = fit.triCount ? castGrid(fit, cal, s) : [];
    let kept = [];
    let P;
    let N;
    let hitT = null;
    if (hits.length) {
      const ts = hits.map(h => h.t).sort((x, y) => x - y);
      const med = ts[(ts.length - 1) >> 1];
      const tol = KEEP_TOL * ls * Math.max(1, cal.scale);
      kept = hits.filter(h => Math.abs(h.t - med) <= tol);
      const ctr = kept.find(h => h.center);
      P = ctr ? ctr.p.clone() : kept.reduce((acc, h) => acc.add(h.p), new THREE.Vector3()).multiplyScalar(1 / kept.length);
      N = kept.reduce((acc, h) => acc.add(h.n), new THREE.Vector3()).normalize();
      hitT = ctr ? ctr.t : med;
    } else {
      P = fit.target.clone().addScaledVector(left, cal.offset[0] * ls).addScaledVector(up, cal.offset[1] * ls)
        .addScaledVector(fwd, FALLBACK_DEPTH * unit * ls);
      N = fwd.clone();
    }
    const cos = clamp(N.dot(fwd), -1, 1);
    const tilt = Math.acos(cos);
    const clamped = tilt > MAX_TILT;
    if (clamped) {
      const perp = N.addScaledVector(fwd, -cos);
      if (perp.lengthSq() < 1e-12) perp.copy(up);
      perp.normalize();
      N = fwd.clone().multiplyScalar(Math.cos(MAX_TILT)).addScaledVector(perp, Math.sin(MAX_TILT)).normalize();
    }
    let lift = 0;
    for (const h of kept) lift = Math.max(lift, s.e1.subVectors(h.p, P).dot(N));
    lift = Math.min(lift, MAX_LIFT * ls);
    const Y = up.clone().addScaledVector(N, -up.dot(N)).normalize();
    const X = new THREE.Vector3().crossVectors(Y, N).normalize();
    const position = P.clone().addScaledVector(N, (HALF_T * cal.scale + CLEARANCE + cal.offset[2]) * ls + lift);
    const quaternion = new THREE.Quaternion().setFromRotationMatrix(s.m.makeBasis(X, Y, N));
    return {
      method: hits.length ? "raycast" : "fallback",
      position,
      quaternion,
      scale: ls * cal.scale,
      normal: N,
      surface: P,
      rays: 9,
      hits: hits.length,
      kept: kept.length,
      hitT,
      tiltDeg: tilt * 180 / Math.PI,
      clamped,
      lift
    };
  }

  // ---- controller ----------------------------------------------------------

  function createBadgeController({ THREE, paint } = {}) {
    if (!THREE) return null;
    let model = null;
    let fit = null;
    let cal = normalizeBadgeCalibration(null);
    let dockLift = 0;
    let diag = { attached: false, enabled: true, method: "none" };
    const scratch = makeScratch(THREE);

    function apply() {
      if (!fit) return diag;
      diag.enabled = cal.enabled;
      if (!cal.enabled) {
        model?.group.removeFromParent();
        diag.attached = false;
        return diag;
      }
      if (!model) model = buildPinModel(THREE, paint || C.vrmPropPaint);
      const t0 = now();
      let r = placeBadge(THREE, fit, cal, scratch);
      if (dockLift > 0 && cal.offset[1] === 0) {
        const offset = [cal.offset[0], cal.offset[1] + dockLift, cal.offset[2]];
        const raised = placeBadge(THREE, fit, { ...cal, offset }, scratch);
        if (raised.kept >= 3) r = raised;
        else dockLift = 0;
      }
      const g = model.group;
      g.position.copy(r.position);
      g.quaternion.copy(r.quaternion);
      g.scale.setScalar(r.scale);
      if (g.parent !== fit.node) fit.node.add(g);
      g.updateMatrixWorld(true);
      const world = r.position.clone().applyMatrix4(fit.node.matrixWorld);
      const worldN = r.normal.clone().transformDirection(fit.node.matrixWorld);
      const v3 = (v, d = 4) => [round(v.x, d), round(v.y, d), round(v.z, d)];
      const m = 1 / fit.ls;
      diag = {
        attached: true,
        enabled: true,
        method: r.method,
        bone: fit.boneName,
        node: fit.nodeName,
        vrmVersion: fit.version,
        rays: r.rays,
        hits: r.hits,
        kept: r.kept,
        triangles: fit.triCount,
        meshes: fit.meshes,
        hitDistance: r.hitT == null ? null : round(r.hitT * m, 4),
        surfaceDepth: r.hitT == null ? null : round((REACH * fit.unit * fit.ls - r.hitT) * m, 4),
        localPosition: v3(r.position),
        localNormal: v3(r.normal, 3),
        worldPosition: v3(world),
        worldNormal: v3(worldN, 3),
        tiltDeg: round(r.tiltDeg, 1),
        clamped: r.clamped,
        liftMm: round(r.lift * m * 1000, 2),
        diameterMm: round(RADIUS * 2000 * cal.scale, 1),
        shoulderSpan: round(fit.span, 4),
        prepMs: fit.prepMs,
        placeMs: round(now() - t0, 2),
        calibration: { offset: cal.offset.slice(), scale: cal.scale }
      };
      return diag;
    }

    function detach() {
      model?.group.removeFromParent();
      fit = null;
      dockLift = 0;
      diag = { ...diag, attached: false };
    }

    function attach(vrm, calibration) {
      detach();
      if (calibration !== undefined) cal = normalizeBadgeCalibration(calibration);
      const t0 = now();
      try { fit = prepareFit(THREE, vrm); } catch (err) { fit = null; diag = { attached: false, enabled: cal.enabled, method: "error", error: String(err?.message || err) }; return diag; }
      if (!fit) { diag = { attached: false, enabled: cal.enabled, method: "no-torso-bone" }; return diag; }
      fit.prepMs = round(now() - t0, 2);
      return apply();
    }

    function setCalibration(calibration) {
      cal = normalizeBadgeCalibration(calibration);
      if (cal.offset[1] !== 0) dockLift = 0;
      apply();
      return { ...cal, offset: cal.offset.slice() };
    }

    // Refit once after the avatar is seated. Keep the pin's lower edge above
    // the lid where the cached torso surface has room for the full pin.
    function fitDockedClearance(camera, lidPct) {
      const pin = model?.group;
      if (!fit || !pin?.parent || !Number.isFinite(lidPct) || cal.offset[1] !== 0) return;
      const projection = camera?.projectionMatrix?.elements;
      const p5 = projection?.[5];
      if (!Number.isFinite(p5) || p5 <= 0 || !Number.isFinite(projection[9])) return;
      const center = pin.getWorldPosition(scratch.center);
      const lidRayY = (lidPct * 0.02 - 1 + projection[9]) / p5;
      const lidAtPin = camera.position.y + lidRayY * (camera.position.z - center.z);
      const next = clamp(dockLift + lidAtPin + RADIUS * cal.scale + 0.014 - center.y, 0, fit.unit * 0.36);
      if (Math.abs(next - dockLift) < 0.002) return;
      dockLift = next;
      apply();
    }

    function resetDockedClearance() {
      if (dockLift === 0) return;
      dockLift = 0;
      apply();
    }

    return {
      attach,
      detach,
      setCalibration, fitDockedClearance, resetDockedClearance,
      getCalibration: () => ({ ...cal, offset: cal.offset.slice() }),
      getObject: () => (model && model.group.parent ? model.group : null),
      getPropObjects: () => (model && model.group.parent ? [model.group] : []),
      getDiagnostics: () => JSON.parse(JSON.stringify(diag)),
      getResourceCounts: () => ({ geometries: model?.geometries.length || 0, materials: model?.materials.length || 0, textures: model?.textures.length || 0 }),
      dispose() {
        detach();
        disposeModel(model);
        model = null;
      }
    };
  }

  C.vrmBadge = {
    RADIUS,
    THICK,
    LIMITS,
    BONE_CHAIN,
    normalizeBadgeCalibration,
    writeBadgeCalibration,
    resetBadgeCalibration,
    buildPinModel,
    disposeModel,
    torsoBones,
    prepareFit,
    placeBadge,
    createBadgeController
  };
})(window.WsCompanion);
