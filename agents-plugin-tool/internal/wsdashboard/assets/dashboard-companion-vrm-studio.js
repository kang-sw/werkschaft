(function (C) {
  "use strict";

  // ============================================================================
  // Co-Lead Studio: Bust Framing Solver, Theme-Adaptive Lighting, Prop-Only
  // PMREM Environment, Contact Shadows, Palm Probes & Procedural Prop Textures
  // ============================================================================
  // Loaded after dashboard-companion-vrm-fx.js and before the props/pose/colead
  // modules. Every per-frame helper here is allocation-free; textures, lights,
  // and the PMREM environment are built once per renderer and disposed with it.

  const DEG = Math.PI / 180;
  const HEADROOM_RATIO = 0.12;
  const HEADROOM_MIN = 0.10;
  const HEADROOM_MAX = 0.14;
  const TYPING_FOV = 15;
  const TYPING_HEADROOM = 0.125;
  const KEYBOARD_SLOT_RATIO = 0.98;
  // Crown-to-key span at the typing camera's perspective. M2 at this span
  // corresponds to a roughly 1.58 m avatar and a 30 cm laptop.
  const TYPING_REFERENCE_SPAN = 0.59;
  const TYPING_CONE = 2 * Math.tan(TYPING_FOV * DEG * 0.5);
  const TYPING_POSE = Object.freeze({
    elapsed: 0, typingWeight: 1, glanceWeight: 0, sleepyWeight: 0, reactionWeight: 0,
    workingWeight: 0, tiltDir: 1, headYaw: 0, headPitch: 5.6 * DEG, headPitchCue: 0
  });
  const ENV_METALNESS_MIN = 0.3;

  function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v);
  }

  // ---------------------------------------------------------------------------
  // Bust framing
  // ---------------------------------------------------------------------------
  function typingFramingTargets() {
    return (C.vrmCoLeadPose || C.vrmCoLeadMath)?.computeCoLeadTargets?.(TYPING_POSE);
  }

  // The dashboard and Rig Studio measure the same lowered reference pose.
  function measureBust(THREE, vrm) {
    const bone = name => vrm.humanoid?.getNormalizedBoneNode(name);
    const at = node => node?.getWorldPosition(new THREE.Vector3());
    const head = at(bone("head")) || new THREE.Vector3(0, 1.45, 0);
    const chest = at(bone("upperChest") || bone("chest") || bone("spine")) || new THREE.Vector3(0, 1.18, 0);
    const hips = at(bone("hips"));
    const torsoSpan = Math.max(0.04, head.y - chest.y);
    const waistY = hips && hips.y < chest.y
      ? hips.y + (chest.y - hips.y) * 0.32
      : chest.y - torsoSpan * 1.05;

    let elbowY = 0, elbowZ = 0, elbowCount = 0;
    let armChainLen = 0, chainCount = 0;
    let handY = 0, handZ = 0, handCount = 0;
    const shoulders = [];
    for (const side of ["left", "right"]) {
      const shoulder = at(bone(side + "UpperArm"));
      if (shoulder) shoulders.push(shoulder.x);
      const elbow = at(bone(side + "LowerArm"));
      if (!elbow) continue;
      elbowY += elbow.y;
      elbowZ += elbow.z;
      elbowCount++;
      const wrist = at(bone(side + "Hand"));
      if (!shoulder || !wrist) continue;
      armChainLen += Math.hypot(shoulder.x - elbow.x, shoulder.y - elbow.y, shoulder.z - elbow.z)
        + Math.hypot(wrist.x - elbow.x, wrist.y - elbow.y, wrist.z - elbow.z);
      chainCount++;
      const fingers = at(bone(side + "MiddleDistal") || bone(side + "IndexDistal"));
      handY += fingers?.y ?? wrist.y;
      handZ += fingers?.z ?? wrist.z;
      handCount++;
    }

    let fullBox, upperBox;
    if (typeof THREE.Box3 === "function") {
      fullBox = new THREE.Box3();
      upperBox = new THREE.Box3();
      const meshBox = new THREE.Box3();
      vrm.scene.traverse(obj => {
        if (!obj.isMesh || obj.visible === false || !obj.geometry) return;
        if (obj.isSkinnedMesh) obj.computeBoundingBox?.();
        else if (!obj.geometry.boundingBox) obj.geometry.computeBoundingBox?.();
        const box = obj.isSkinnedMesh ? obj.boundingBox : obj.geometry.boundingBox;
        if (!box || box.isEmpty()) return;
        meshBox.copy(box).applyMatrix4(obj.matrixWorld);
        if (!Number.isFinite(meshBox.min.y) || !Number.isFinite(meshBox.max.y)) return;
        fullBox.union(meshBox);
        if (meshBox.min.y >= waistY - torsoSpan * 0.55) upperBox.union(meshBox);
      });
    }

    const usedBox3 = !!fullBox && !fullBox.isEmpty();
    const height = usedBox3 ? fullBox.max.y - fullBox.min.y : torsoSpan * 6;
    const bustSpan = Math.max(torsoSpan, height * 0.075);
    const shoulderSpan = Math.max(bustSpan * 1.25, shoulders.length === 2 ? Math.abs(shoulders[0] - shoulders[1]) : 0);
    let topY = head.y + bustSpan * 0.72;
    let frontOffset = bustSpan * 0.45;
    let upperWidth = shoulderSpan * 1.85;
    if (usedBox3) {
      topY = Math.max(topY, fullBox.max.y);
      frontOffset = clamp(fullBox.max.z - head.z, bustSpan * 0.3, height * 0.24);
      if (!upperBox.isEmpty()) {
        const halfWidth = Math.max(Math.abs(upperBox.max.x - head.x), Math.abs(upperBox.min.x - head.x));
        upperWidth = Math.max(upperWidth, Math.min(halfWidth * 2.12, shoulderSpan * 3.2));
      }
    }
    return {
      headY: head.y, chestY: chest.y, waistY, topY, centerX: head.x, headZ: head.z,
      bustSpan, upperWidth, frontOffset, usedBox3, modelHeight: height,
      bustOnly: !!(usedBox3 && Number.isFinite(hips?.y) && fullBox.min.y >= hips.y),
      elbowY: elbowCount ? elbowY / elbowCount : null,
      elbowZ: elbowCount ? elbowZ / elbowCount : head.z,
      armChainLen: chainCount ? armChainLen / chainCount : null,
      handY: handCount ? handY / handCount : null,
      handZ: handCount ? handZ / handCount : null
    };
  }

  function normalizeAvatar(THREE, vrm, renderer) {
    normalizeDockedVrmMaterials(THREE, vrm.scene, renderer);
    const { scene } = vrm;
    scene.scale?.setScalar?.(1);
    scene.updateMatrixWorld(true);
    const raw = measureBust(THREE, vrm);
    const validRig = scene.scale?.setScalar && vrm.humanoid?.getNormalizedBoneNode("head") &&
      Number.isFinite(raw.armChainLen) && raw.armChainLen > 0.04;
    const typingProp = validRig ? C.vrmCoLeadProps?.solveTypingProp?.(raw) : null;
    const span = typingProp && raw.topY - typingProp.keyboardY +
      (TYPING_HEADROOM - 0.5) * TYPING_CONE * (typingProp.keyboardZ - raw.headZ);
    const fit = Number.isFinite(span) && span > 0.04 ? TYPING_REFERENCE_SPAN / span : 1;
    let avatarScale = clamp(fit, 0.65, 1.85);
    scene.scale?.setScalar?.(avatarScale);
    scene.updateMatrixWorld(true);
    let anchors = avatarScale === 1 ? raw : measureBust(THREE, vrm);
    let fixedLaptopProjection = !!typingProp && span > 0.04 && fit === avatarScale;
    if (fixedLaptopProjection && renderer?.readRenderTargetPixels) {
      const frame = solveBustFraming({ ...anchors, fixedLaptopProjection, aspect: 2 });
      const ratio = probeTypingCrown(THREE, scene, renderer, anchors, frame);
      if (ratio > 0 && (ratio < 0.11 || ratio > 0.13)) {
        // Hair cards and crown depth can move the rendered top inside their
        // bounds. Correct the fit while the lens is still fixed to the laptop.
        const projectedSpan = TYPING_REFERENCE_SPAN - (ratio - HEADROOM_RATIO) * frame.frameHeight;
        const corrected = avatarScale * TYPING_REFERENCE_SPAN / projectedSpan;
        if (Number.isFinite(corrected) && corrected > 0) {
          avatarScale = clamp(corrected, 0.65, 1.85);
          scene.scale.setScalar(avatarScale);
          scene.updateMatrixWorld(true);
          anchors = measureBust(THREE, vrm);
          fixedLaptopProjection = avatarScale === corrected;
        }
      }
    }
    if (avatarScale !== 1) vrm.springBoneManager?.reset?.();
    return { ...anchors, avatarScale, rawHeight: raw.modelHeight, fixedLaptopProjection };
  }

  function probeTypingCrown(THREE, avatarRoot, renderer, anchors, frame) {
    const width = 480, height = 240;
    const near = C.vrmOverlayMath?.CAMERA_NEAR ?? 0.35;
    const far = C.vrmOverlayMath?.CAMERA_FAR ?? 12;
    const camera = new THREE.PerspectiveCamera(frame.fov, frame.aspect, near, far);
    camera.position.set(anchors.centerX, frame.targetY, anchors.headZ + frame.dist);
    camera.lookAt(anchors.centerX, frame.targetY, anchors.headZ);
    const target = new THREE.WebGLRenderTarget(width, height);
    const previousTarget = renderer.getRenderTarget();
    const color = renderer.getClearColor(new THREE.Color());
    const alpha = renderer.getClearAlpha();
    try {
      renderer.setRenderTarget(target);
      renderer.setClearColor(0, 0);
      renderer.clear();
      renderer.render(avatarRoot, camera);
      const pixels = alphaPixels(width, height);
      renderer.readRenderTargetPixels(target, 0, 0, width, height, pixels);
      return scanAlphaTopRow(pixels, width, height).ratio;
    } finally {
      renderer.setRenderTarget(previousTarget);
      renderer.setClearColor(color, alpha);
      target.dispose();
    }
  }

  // Fit the crown and keyboard deck at their different depths. A narrower
  // lens keeps the nearer laptop and the face closer to the same scale.
  function solveBustFraming(input) {
    const typingProp = input && C.vrmCoLeadProps?.solveTypingProp?.(input);
    const fov = typingProp ? TYPING_FOV : Number.isFinite(input?.fov) && input.fov > 1 ? input.fov : 26;
    const tanHalf = Math.tan(fov * DEG * 0.5);
    const aspect = Math.max(0.45, Number.isFinite(input?.aspect) ? input.aspect : 1.2);
    const canonical = typingProp && input.fixedLaptopProjection;
    const ratio = canonical ? TYPING_HEADROOM :
      clamp(Number.isFinite(input?.headroomRatio) ? input.headroomRatio : typingProp ? TYPING_HEADROOM : HEADROOM_RATIO, HEADROOM_MIN, HEADROOM_MAX);
    const topY = Number.isFinite(input?.topY) ? input.topY : 1.6;
    const waistY = Number.isFinite(input?.waistY) ? input.waistY : topY - 0.6;
    const bustSpan = Math.max(0.04, Number.isFinite(input?.bustSpan) ? input.bustSpan : 0.3);
    const frontOffset = Math.max(0, Number.isFinite(input?.frontOffset) ? input.frontOffset : bustSpan * 0.45);
    const upperWidth = Math.max(0.04, Number.isFinite(input?.upperWidth) ? input.upperWidth : bustSpan * 2.3);

    const visibleBustSpan = Math.max(bustSpan * 2.1, topY - waistY);
    const keyboardPct = KEYBOARD_SLOT_RATIO;
    const headZ = Number.isFinite(input?.headZ) ? input.headZ : 0;
    const keyboardDepth = typingProp ? typingProp.frontZ - headZ : 0;
    let heightFrame = typingProp
      ? (topY - typingProp.deckY + (keyboardPct - 0.5) * 2 * tanHalf * keyboardDepth) / (keyboardPct - ratio)
      : visibleBustSpan / (1 - ratio);
    if (canonical) {
      // The normalized avatar has the reference span, so keep the lens at a
      // fixed distance from the laptop. Its rigid shape projects identically.
      heightFrame = (TYPING_REFERENCE_SPAN + typingProp.keyboardY - typingProp.deckY +
        (keyboardPct - 0.5) * TYPING_CONE * (typingProp.frontZ - typingProp.keyboardZ)) / (keyboardPct - ratio) +
        TYPING_CONE * (typingProp.keyboardZ - headZ);
    }
    const distForHeight = Math.max(bustSpan, heightFrame) * 0.5 / tanHalf;
    // Width must fit on the front plane, including the nearer laptop lid.
    const bodyDist = (upperWidth / aspect) * 0.5 / tanHalf + frontOffset;
    const laptopDist = typingProp ? (typingProp.scale / aspect) * 0.55 / tanHalf + typingProp.z - headZ : 0;
    const distForWidth = Math.max(bodyDist, laptopDist);
    const limitedBy = distForWidth > distForHeight ? "width" : "height";
    const dist = Math.max(distForHeight, distForWidth);
    const frameHeight = 2 * dist * tanHalf;
    // When width sets the distance, place the extra space below the crown.
    const targetY = typingProp && limitedBy === "height"
      ? typingProp.deckY + (keyboardPct - 0.5) * 2 * tanHalf * (dist - keyboardDepth)
      : topY + frameHeight * (ratio - 0.5);
    const frameTopY = targetY + frameHeight * 0.5;
    return { dist, frameHeight, frameTopY, targetY, keyboardCrop: !!typingProp, headroomRatio: ratio, limitedBy, aspect, fov };
  }

  // Load-time framing QA metrics (slot percentages) from the solved camera.
  function measureFraming(THREE, camera, framing) {
    if (!THREE || typeof THREE.Vector3 !== "function" || !camera || !framing) return null;
    const v = new THREE.Vector3();
    if (typeof v.project !== "function") return null;
    camera.updateMatrixWorld?.(true);
    const cx = framing.centerX || 0;
    const z = framing.headZ || 0;
    v.set(cx, framing.topY, z).project(camera);
    const headroomPct = (1 - v.y) * 50;
    const halfW = Math.max(0, (framing.upperWidth || 0) * 0.5);
    v.set(cx + halfW, framing.chestY, z).project(camera);
    const rightEdge = v.x;
    v.set(cx - halfW, framing.chestY, z).project(camera);
    const leftEdge = v.x;
    const sideMarginPct = Math.min(1 - rightEdge, 1 + leftEdge) * 50;
    return {
      headroomPct: Number(headroomPct.toFixed(2)),
      sideMarginPct: Number(sideMarginPct.toFixed(2)),
      limitedBy: framing.limitedBy || "height"
    };
  }

  // One-shot pixel-true headroom probe (never per frame). Reads the docked slot's
  // alpha right after renderer.render (same task, so preserveDrawingBuffer is not
  // needed) and returns the first visible row from the top as a slot ratio. This
  // catches alpha-cut hair/ear/hat cards whose geometry bounds sit above the
  // visible silhouette. rect is CSS px (top-left origin) inside a viewport vh tall.
  let alphaProbeBuf = null;
  function alphaPixels(width, height) {
    const need = width * height * 4;
    if (!alphaProbeBuf || alphaProbeBuf.length < need) alphaProbeBuf = new Uint8Array(need);
    return alphaProbeBuf;
  }

  function measureAlphaTopRow(gl, rect, vh, dpr) {
    if (!gl || typeof gl.readPixels !== "function" || !rect || !(rect.width > 0) || !(rect.height > 0)) return null;
    const s = Number.isFinite(dpr) && dpr > 0 ? dpr : 1;
    const x = Math.max(0, Math.round(rect.left * s));
    const y = Math.max(0, Math.round((vh - rect.top - rect.height) * s));
    const w = Math.max(1, Math.round(rect.width * s));
    const h = Math.max(1, Math.round(rect.height * s));
    const pixels = alphaPixels(w, h);
    try {
      gl.readPixels(x, y, w, h, gl.RGBA, gl.UNSIGNED_BYTE, pixels);
    } catch (_) {
      return null;
    }
    return scanAlphaTopRow(pixels, w, h);
  }

  function scanAlphaTopRow(pixels, w, h) {
    // GL rows are bottom-up; two pixels keep isolated antialiasing specks out.
    for (let row = h - 1; row >= 0; row--) {
      let hits = 0;
      const base = row * w * 4;
      for (let i = 0; i < w; i++) {
        if (pixels[base + i * 4 + 3] > 12 && ++hits >= 2) break;
      }
      if (hits >= 2) return { topRow: h - 1 - row, height: h, ratio: (h - 1 - row) / h };
    }
    return { topRow: -1, height: h, ratio: -1 };
  }

  // ---------------------------------------------------------------------------
  // Theme-adaptive studio lighting presets
  // ---------------------------------------------------------------------------
  // C1 cel-shading studio rig: single warm Key + flat warm Hemisphere (sky≈ground)
  // avoids lavender skin cast, vertical 3D sphere gradients on chin/neck, and
  // hair highlight clipping under NoToneMapping. Fill and rim stay wired at
  // intensity 0 so explicit sceneLighting overrides still work in place.
  const STUDIO_PRESETS = Object.freeze({
    dark: Object.freeze({
      key: Object.freeze({ color: 0xfff8f2, intensity: 1.22, pos: Object.freeze([0.55, 1.05, 2.2]) }),
      fill: Object.freeze({ color: 0xfff8f2, intensity: 0, pos: Object.freeze([-1.3, 1.1, 1.4]) }),
      rim: Object.freeze({ color: 0xfff8f2, intensity: 0, pos: Object.freeze([-0.9, 1.75, -1.65]) }),
      hemi: Object.freeze({ sky: 0xfff6f0, ground: 0xe8dcd8, intensity: 0.30 }),
      envIntensity: 0.9,
      shadowOpacity: 0.36
    }),
    light: Object.freeze({
      key: Object.freeze({ color: 0xfff8f2, intensity: 1.26, pos: Object.freeze([0.55, 1.05, 2.2]) }),
      fill: Object.freeze({ color: 0xfff8f2, intensity: 0, pos: Object.freeze([-1.3, 1.0, 1.5]) }),
      rim: Object.freeze({ color: 0xfff8f2, intensity: 0, pos: Object.freeze([-0.9, 1.75, -1.65]) }),
      hemi: Object.freeze({ sky: 0xfff6f0, ground: 0xe8dcd8, intensity: 0.34 }),
      envIntensity: 1.1,
      shadowOpacity: 0.22
    })
  });

  // :root[data-theme="light"] is light; anything else (dark, unpinned, auto,
  // system, empty) is dark, matching dashboard CSS.
  function resolveThemeMode(doc) {
    const root = doc?.documentElement || null;
    const attr = root?.getAttribute?.("data-theme") || root?.dataset?.theme || "";
    return attr === "light" ? "light" : "dark";
  }

  function makeStudioEnvScene(THREE) {
    const envScene = new THREE.Scene();
    const disposables = [];
    if (typeof THREE.SphereGeometry === "function" && typeof THREE.MeshBasicMaterial === "function") {
      const geo = new THREE.SphereGeometry(1, 24, 12);
      const pos = geo.attributes?.position;
      if (pos && typeof THREE.BufferAttribute === "function") {
        const colors = new Float32Array(pos.count * 3);
        for (let i = 0; i < pos.count; i++) {
          const t = clamp((pos.getY(i) + 1) * 0.5, 0, 1);
          // Floor (warm charcoal) -> horizon (soft gray) -> ceiling (cool white).
          colors[i * 3] = 0.10 + t * 0.62;
          colors[i * 3 + 1] = 0.10 + t * 0.66;
          colors[i * 3 + 2] = 0.12 + t * 0.74;
        }
        geo.setAttribute("color", new THREE.BufferAttribute(colors, 3));
      }
      const mat = new THREE.MeshBasicMaterial({ vertexColors: true, side: THREE.BackSide });
      envScene.add(new THREE.Mesh(geo, mat));
      disposables.push(geo, mat);
    }
    if (typeof THREE.PlaneGeometry === "function" && typeof THREE.MeshBasicMaterial === "function") {
      // Two studio softboxes (key above-front, strip at the side) for crisp
      // metallic highlights on the lid chamfer, hinge barrel, and camera lenses.
      const boxGeo = new THREE.PlaneGeometry(1, 1);
      const boxMat = new THREE.MeshBasicMaterial({ color: 0xffffff, side: THREE.DoubleSide });
      boxMat.color.multiplyScalar?.(3.2);
      const stripMat = new THREE.MeshBasicMaterial({ color: 0xdfe8ff, side: THREE.DoubleSide });
      stripMat.color.multiplyScalar?.(1.8);
      const key = new THREE.Mesh(boxGeo, boxMat);
      key.position.set(0.25, 0.72, 0.55);
      key.scale.set(0.8, 0.45, 1);
      key.lookAt(0, 0, 0);
      const strip = new THREE.Mesh(boxGeo, stripMat);
      strip.position.set(-0.85, 0.15, 0.2);
      strip.scale.set(0.18, 0.9, 1);
      strip.lookAt(0, 0, 0);
      envScene.add(key, strip);
      disposables.push(boxGeo, boxMat, stripMat);
    }
    return { envScene, disposables };
  }

  function setLight(light, spec) {
    if (!light || !spec) return;
    light.color?.setHex?.(spec.color);
    light.intensity = spec.intensity;
    light.position?.set?.(spec.pos[0], spec.pos[1], spec.pos[2]);
  }

  // Scene producers may reuse snapshots. Copy finite components into existing
  // lights immediately, preserving prior values for malformed components.
  function setSceneLight(light, spec) {
    if (!light || !spec) return;
    if (Number.isFinite(spec.color)) light.color?.setHex?.(spec.color);
    if (Number.isFinite(spec.intensity)) light.intensity = clamp(spec.intensity, 0, 2.5);
    const p = light.position, v = spec.pos;
    if (p && v) p.set(Number.isFinite(v[0]) ? v[0] : p.x,
      Number.isFinite(v[1]) ? v[1] : p.y, Number.isFinite(v[2]) ? v[2] : p.z);
  }

  // Key/fill/rim directional lights + hemisphere light that follow the dashboard
  // theme live. Theme switches mutate existing light colors/intensities in place
  // (zero allocation, zero scene graph churn).
  function createStudioLighting(opts = {}) {
    const THREE = opts.THREE || null;
    const scene = opts.scene || null;
    const renderer = opts.renderer || null;
    const doc = opts.doc || (typeof document !== "undefined" ? document : null);
    const win = opts.win || (typeof window !== "undefined" ? window : null);
    let mode = "";
    let themeChanges = 0;
    let sceneOverride = false;
    let observer = null;
    let envTarget = null;
    let envTexture = null;
    let envFailed = false;
    const envMaterials = new Set();
    const shadowMaterials = new Set();
    // Prop roots may expose userData.onStudioTheme(mode, preset); a hook that
    // returns false (its prop was disposed) is pruned.
    const themeHooks = new Set();

    function runThemeHook(fn, m, p) {
      let keep = true;
      try { keep = fn(m, p) !== false; } catch (_) { keep = true; }
      if (!keep) themeHooks.delete(fn);
    }

    const mk = (Ctor, a, b, c) => (typeof Ctor === "function" ? new Ctor(a, b, c) : null);
    const key = mk(THREE?.DirectionalLight, 0xfff8f2, 1.22);
    const fill = mk(THREE?.DirectionalLight, 0xfff8f2, 0);
    const rim = mk(THREE?.DirectionalLight, 0xfff8f2, 0);
    const hemi = mk(THREE?.HemisphereLight, 0xfff6f0, 0xe8dcd8, 0.30);
    if (key) key.name = "ws-studio-key";
    if (fill) fill.name = "ws-studio-fill";
    if (rim) rim.name = "ws-studio-rim";
    if (hemi) hemi.name = "ws-studio-hemi";
    const lights = [key, fill, rim, hemi].filter(Boolean);
    if (scene && lights.length) scene.add(...lights);

    function applyPresetToMaterials(preset) {
      for (const m of envMaterials) m.envMapIntensity = preset.envIntensity;
      for (const m of shadowMaterials) {
        if (!m.userData) m.userData = {};
        m.userData.studioOpacity = preset.shadowOpacity;
      }
    }

    function applyLights(p) {
      setLight(key, p.key);
      setLight(fill, p.fill);
      setLight(rim, p.rim);
      if (hemi) {
        hemi.color?.setHex?.(p.hemi.sky);
        hemi.groundColor?.setHex?.(p.hemi.ground);
        hemi.intensity = p.hemi.intensity;
      }
    }

    function setSceneLightingOverride(snapshot) {
      sceneOverride = snapshot != null;
      if (!sceneOverride) applyLights(STUDIO_PRESETS[mode || "dark"]);
      else {
        setSceneLight(key, snapshot.key);
        setSceneLight(fill, snapshot.fill);
        setSceneLight(rim, snapshot.rim);
        const h = snapshot.hemi;
        if (hemi && h) {
          if (Number.isFinite(h.sky)) hemi.color?.setHex?.(h.sky);
          if (Number.isFinite(h.ground)) hemi.groundColor?.setHex?.(h.ground);
          if (Number.isFinite(h.intensity)) hemi.intensity = clamp(h.intensity, 0, 2.5);
        }
      }
      return sceneOverride;
    }

    function applyTheme(next) {
      const m = next === "light" ? "light" : "dark";
      if (m === mode) return mode;
      mode = m;
      themeChanges++;
      const p = STUDIO_PRESETS[m];
      if (!sceneOverride) applyLights(p);
      applyPresetToMaterials(p);
      for (const fn of [...themeHooks]) runThemeHook(fn, m, p);
      opts.onThemeChange?.(m, p);
      return mode;
    }

    function refresh() {
      return applyTheme(resolveThemeMode(doc, win));
    }

    const MO = win?.MutationObserver || (typeof MutationObserver === "function" ? MutationObserver : null);
    if (MO && doc?.documentElement) {
      try {
        observer = new MO(() => refresh());
        observer.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
      } catch (_) { observer = null; }
    }
    refresh();

    function ensureEnvironment() {
      if (envTexture || envFailed) return envTexture;
      const canPmrem = THREE && typeof THREE.PMREMGenerator === "function" && renderer &&
        typeof renderer.getRenderTarget === "function" && typeof renderer.setRenderTarget === "function";
      if (!canPmrem) { envFailed = true; return null; }
      let pmrem = null;
      let built = null;
      try {
        pmrem = new THREE.PMREMGenerator(renderer);
        built = makeStudioEnvScene(THREE);
        // Keep the PMREM output target: disposing only its texture leaks the FBO.
        envTarget = pmrem.fromScene(built.envScene, 0.035) || null;
        envTexture = envTarget?.texture || null;
      } catch (_) {
        envTexture = null;
      } finally {
        if (built) for (const d of built.disposables) { try { d.dispose?.(); } catch (_) { /* ignore */ } }
        try { pmrem?.dispose?.(); } catch (_) { /* ignore */ }
      }
      if (!envTexture) {
        envFailed = true;
        try { envTarget?.dispose?.(); } catch (_) { /* ignore */ }
        envTarget = null;
      }
      return envTexture;
    }

    // Prop-only env: metallic MeshStandardMaterials under the given prop roots get
    // the PMREM env; contact-shadow materials get the theme opacity. The avatar
    // (MToon) and scene.environment are never touched.
    function attachPropEnvironment(roots) {
      if (!Array.isArray(roots) || !roots.length) return envMaterials.size;
      const preset = STUDIO_PRESETS[mode || "dark"];
      const env = ensureEnvironment();
      for (const root of roots) {
        const hook = root?.userData?.onStudioTheme;
        if (typeof hook === "function" && !themeHooks.has(hook)) {
          themeHooks.add(hook);
          runThemeHook(hook, mode || "dark", preset);
        }
        if (!root || typeof root.traverse !== "function") continue;
        root.traverse(obj => {
          const mat = obj?.material;
          if (!mat || Array.isArray(mat)) return;
          if (obj.userData?.contactShadow) {
            if (!shadowMaterials.has(mat)) {
              shadowMaterials.add(mat);
              applyPresetToMaterials(preset);
            }
            return;
          }
          if (!env || !mat.isMeshStandardMaterial || mat.isMToonMaterial) return;
          if (!(mat.metalness >= ENV_METALNESS_MIN) || envMaterials.has(mat)) return;
          mat.envMap = env;
          mat.envMapIntensity = preset.envIntensity;
          mat.needsUpdate = true;
          envMaterials.add(mat);
        });
      }
      return envMaterials.size;
    }

    function getState() {
      const p = STUDIO_PRESETS[mode || "dark"];
      return {
        mode,
        themeChanges,
        sceneOverride,
        observing: !!observer,
        keyIntensity: key ? key.intensity : p.key.intensity,
        fillIntensity: fill ? fill.intensity : p.fill.intensity,
        rimIntensity: rim ? rim.intensity : p.rim.intensity,
        hemiIntensity: hemi ? hemi.intensity : p.hemi.intensity,
        envReady: !!envTexture,
        envMaterialCount: envMaterials.size,
        themeHookCount: themeHooks.size,
        shadowOpacity: p.shadowOpacity,
        lightCount: lights.length
      };
    }

    function dispose() {
      sceneOverride = false;
      try { observer?.disconnect?.(); } catch (_) { /* ignore */ }
      observer = null;
      if (scene) for (const l of lights) scene.remove(l);
      for (const m of envMaterials) { if (m.envMap === envTexture) m.envMap = null; }
      envMaterials.clear();
      shadowMaterials.clear();
      themeHooks.clear();
      // WebGLRenderTarget.dispose releases the FBO and its texture together.
      try {
        if (envTarget && typeof envTarget.dispose === "function") envTarget.dispose();
        else envTexture?.dispose?.();
      } catch (_) { /* ignore */ }
      envTarget = null;
      envTexture = null;
    }

    return { applyTheme, refresh, setSceneLightingOverride, attachPropEnvironment, getState, getMode: () => mode, lights, dispose };
  }

  // ---------------------------------------------------------------------------
  // Palm probe (allocation-free per frame)
  // ---------------------------------------------------------------------------
  function createPalmProbe(THREE, side = "left") {
    if (!THREE || typeof THREE.Vector3 !== "function") return null;
    return {
      side: side === "right" ? "right" : "left",
      ok: false,
      hasFingers: false,
      hasHead: false,
      wrist: new THREE.Vector3(),
      index: new THREE.Vector3(),
      middle: new THREE.Vector3(),
      little: new THREE.Vector3(),
      anchor: new THREE.Vector3(),
      head: new THREE.Vector3()
    };
  }

  // Sample wrist + index/middle/little proximal world positions after vrm.update.
  // probe.anchor keeps the legacy wrist->knuckle anchor used when fingers are missing.
  function samplePalmProbe(humanoid, probe) {
    if (!probe) return false;
    probe.ok = false;
    probe.hasFingers = false;
    probe.hasHead = false;
    const get = humanoid?.getNormalizedBoneNode;
    if (typeof get !== "function") return false;
    const side = probe.side;
    const wrist = get.call(humanoid, side + "Hand");
    if (!wrist || typeof wrist.getWorldPosition !== "function") return false;
    wrist.getWorldPosition(probe.wrist);
    probe.anchor.copy(probe.wrist);
    const idx = get.call(humanoid, side + "IndexProximal");
    const mid = get.call(humanoid, side + "MiddleProximal");
    const lit = get.call(humanoid, side + "LittleProximal");
    if (mid || idx) {
      (mid || idx).getWorldPosition(probe.middle);
      probe.anchor.lerp(probe.middle, 0.45);
    }
    if (idx && mid && lit) {
      idx.getWorldPosition(probe.index);
      lit.getWorldPosition(probe.little);
      probe.hasFingers = true;
    }
    const head = get.call(humanoid, "head");
    if (head) {
      head.getWorldPosition(probe.head);
      probe.hasHead = true;
    }
    probe.ok = true;
    return true;
  }

  // Debug-only (never per frame): project hand/finger/head bones and the phone
  // into the active viewport rect as percentages (x from left, y from bottom).
  function measureSlotPoints(THREE, camera, vrm, propRoots) {
    if (!THREE || typeof THREE.Vector3 !== "function" || !camera || typeof vrm?.humanoid?.getNormalizedBoneNode !== "function") return null;
    const v = new THREE.Vector3();
    if (typeof v.project !== "function") return null;
    camera.updateMatrixWorld?.(true);
    const pct = () => {
      v.project(camera);
      return { x: Number(((v.x + 1) * 50).toFixed(2)), y: Number(((v.y + 1) * 50).toFixed(2)) };
    };
    const out = {};
    for (const name of ["head", "leftHand", "rightHand", "leftMiddleDistal", "rightMiddleDistal", "leftIndexDistal"]) {
      const node = vrm.humanoid.getNormalizedBoneNode(name);
      if (!node || typeof node.getWorldPosition !== "function") continue;
      node.getWorldPosition(v);
      out[name] = pct();
    }
    const phone = Array.isArray(propRoots) ? propRoots.find(p => p?.name === "ws-colead-phone") : null;
    if (phone && typeof phone.getWorldPosition === "function") {
      phone.getWorldPosition(v);
      out.phone = pct();
    }
    return out;
  }

  const VRM_TEXTURE_SLOTS = Object.freeze([
    "map", "shadeMultiplyTexture", "shadingShiftTexture",
    "rimMultiplyTexture", "emissiveMap", "normalMap", "matcapTexture",
    "roughnessMap", "metalnessMap"
  ]);

  // Preserve authored MToon outline mode, width, lighting mix, and ink color
  // (e.g. worldCoordinates 0.0008, outlineLightingMixFactor 0, dark ink RGB).
  // Only restore visibility and guard invalid/runaway widths (NaN, negative, or
  // > 0.02 m worldCoordinates / > 0.05 screenCoordinates) so calibrated cel
  // outlines are never diluted or converted to chunky screen-space strokes.
  const WORLD_OUTLINE_MAX = 0.02;
  const WORLD_OUTLINE_FALLBACK = 0.0008;
  const SCREEN_OUTLINE_MAX = 0.05;
  const SCREEN_OUTLINE_FALLBACK = 0.005;
  const normalizedOutlines = new WeakSet();
  function normalizeOutline(mat) {
    if (!mat.isOutline || mat.outlineWidthMode === "none" || normalizedOutlines.has(mat)) return false;
    normalizedOutlines.add(mat);
    const isScreen = mat.outlineWidthMode === "screenCoordinates";
    const maxW = isScreen ? SCREEN_OUTLINE_MAX : WORLD_OUTLINE_MAX;
    const rawW = mat.outlineWidthFactor;
    if (!Number.isFinite(rawW) || rawW < 0) {
      mat.outlineWidthFactor = isScreen ? SCREEN_OUTLINE_FALLBACK : WORLD_OUTLINE_FALLBACK;
    } else if (rawW > maxW) {
      mat.outlineWidthFactor = maxW;
    }
    mat.visible = true;
    return true;
  }

  // One-time material/texture normalization; no per-frame allocations or I/O.
  function normalizeDockedVrmMaterials(THREE, root, renderer) {
    const stats = { outlinesNormalized: 0, alphaToCoverageEnabled: 0, texturesNormalized: 0 };
    if (!root || typeof root.traverse !== "function") return stats;
    const caps = renderer?.capabilities || null;
    const isWebGL2 = !!caps?.isWebGL2;
    const rawMaxAniso = typeof caps?.getMaxAnisotropy === "function" ? caps.getMaxAnisotropy() : 1;
    const targetAniso = Math.min(4, Math.max(1, Number.isFinite(rawMaxAniso) ? rawMaxAniso : 1));
    const mipFilter = THREE?.LinearMipmapLinearFilter;
    const seenMats = new Set();
    const seenTextures = new Set();

    const processMat = mat => {
      if (!mat || seenMats.has(mat)) return;
      seenMats.add(mat);
      if (mat.isOutline) {
        if (normalizeOutline(mat)) stats.outlinesNormalized++;
        return;
      }
      if (!mat.transparent && Number.isFinite(mat.alphaTest) && mat.alphaTest > 0) {
        if (!mat.alphaToCoverage) {
          mat.alphaToCoverage = true;
          mat.needsUpdate = true;
          stats.alphaToCoverageEnabled++;
        }
      }
      for (let i = 0; i < VRM_TEXTURE_SLOTS.length; i++) {
        const tex = mat[VRM_TEXTURE_SLOTS[i]];
        if (!tex || seenTextures.has(tex)) continue;
        seenTextures.add(tex);
        if (tex.isCompressedTexture || tex.isVideoTexture || tex.isRenderTargetTexture ||
            tex.isDepthTexture || tex.isCubeTexture || tex.isData3DTexture || tex.isDataArrayTexture) {
          continue;
        }
        let changed = false;
        const curAniso = Number.isFinite(tex.anisotropy) ? tex.anisotropy : 1;
        if (curAniso !== targetAniso) {
          tex.anisotropy = targetAniso;
          changed = true;
        }
        if (isWebGL2 && !tex.isDataTexture && mipFilter !== undefined) {
          if (tex.minFilter !== mipFilter) {
            tex.minFilter = mipFilter;
            changed = true;
          }
          if (tex.generateMipmaps !== true) {
            tex.generateMipmaps = true;
            changed = true;
          }
        }
        if (changed) {
          tex.needsUpdate = true;
          stats.texturesNormalized++;
        }
      }
    };

    root.traverse(obj => {
      if (!obj || !obj.material) return;
      if (Array.isArray(obj.material)) {
        for (let i = 0; i < obj.material.length; i++) processMat(obj.material[i]);
      } else {
        processMat(obj.material);
      }
    });
    return stats;
  }

  // Shared pixel headroom correction for the live rail and Studio reference camera.
  function calibrateBustHeadroom(fr, camera, probe, passes) {
    const err = probe.ratio - fr.headroomRatio;
    fr.qa = { ...(fr.qa || {}), pixelHeadroomPct: Number((probe.ratio * 100).toFixed(2)), calibPasses: passes };
    if (fr.fixedLaptopProjection && fr.limitedBy === "height" &&
        probe.ratio >= C.vrmStudio.HEADROOM_MIN && probe.ratio <= C.vrmStudio.HEADROOM_MAX) return false;
    if (Math.abs(err) < 0.006 || passes >= 2) return false;
    // Clamp so a mis-read can never throw the avatar out of frame.
    const dy = clamp(err, -0.06, 0.08) * fr.frameHeight;
    if (fr.keyboardCrop) {
      fr.silhouetteTopY -= dy;
      // Out-of-band geometry gets the same calibrated framing fallback as
      // models whose avatar scale hit a safety bound.
      if (fr.limitedBy === "height") fr.fixedLaptopProjection = false;
      const solved = C.vrmStudio.solveBustFraming({ ...fr, topY: fr.silhouetteTopY, aspect: camera.aspect });
      camera.fov = solved.fov;
      camera.position.set(fr.centerX, solved.targetY, fr.headZ + solved.dist);
      camera.lookAt(fr.centerX, solved.targetY, fr.headZ);
      camera.updateProjectionMatrix();
      fr.targetY = solved.targetY;
      fr.frameHeight = solved.frameHeight;
      fr.cameraZ = fr.headZ + solved.dist;
      fr.limitedBy = solved.limitedBy;
    } else {
      camera.position.y -= dy;
      fr.targetY -= dy;
    }
    camera.updateMatrixWorld?.(true);
    return true;
  }

  Object.assign(C, {
    vrmStudio: {
      HEADROOM_RATIO,
      HEADROOM_MIN,
      HEADROOM_MAX,
      ENV_METALNESS_MIN,
      STUDIO_PRESETS,
      measureBust,
      normalizeAvatar,
      typingFramingTargets,
      solveBustFraming,
      calibrateBustHeadroom,
      measureFraming,
      measureAlphaTopRow,
      resolveThemeMode,
      createStudioLighting,
      createPalmProbe,
      samplePalmProbe,
      measureSlotPoints,
      normalizeDockedVrmMaterials
    }
  });
})(window.WsCompanion);
