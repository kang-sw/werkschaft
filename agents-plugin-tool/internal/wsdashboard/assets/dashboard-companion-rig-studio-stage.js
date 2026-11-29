(function (C) {
  "use strict";

  // Standalone 3D Control-Rig Studio viewport stage.
  // Reuses C.vrmStudio (bust framing + Dark/Light studio lighting + prop PMREM),
  // C.vrmCoLeadProps (smartphone & laptop props + calibration), C.vrmIk (2-bone
  // IK + Target Attach), and C.vrmClip (clip sampler + pose application).
  // Renders strictly on demand: 1 frame per edit/resize, continuous rAF only
  // during playback, active gizmo drag, or active camera orbit/damping.

  const DEG = Math.PI / 180;
  const BASE_FOV = 26;
  const SLOT_ASPECT = 240 / 280;
  const ORBIT_DAMP_EPS_SQ = 1e-8;
  const ZERO_EULER = Object.freeze([0, 0, 0]);
  const NEUTRAL_POSE_ARGS = Object.freeze({
    elapsed: 0, typingWeight: 0, glanceWeight: 0, sleepyWeight: 0,
    reactionWeight: 0, workingWeight: 0, tiltDir: 1, headYaw: 0, headPitch: 0, headPitchCue: 0
  });
  const EXPR_ALIAS_MAP = Object.freeze({
    happy: Object.freeze(["happy", "joy"]),
    relaxed: Object.freeze(["relaxed", "fun"]),
    sad: Object.freeze(["sad", "sorrow"]),
    angry: Object.freeze(["angry"]),
    surprised: Object.freeze(["surprised", "Surprised", "Fcl_ALL_Surprised", "oh", "o"]),
    oo: Object.freeze(["surprised", "Surprised", "Fcl_ALL_Surprised", "oh", "o"]),
    blink: Object.freeze(["blink"]),
    half_lid: Object.freeze(["blink"]),
    wink: Object.freeze(["blinkLeft", "Blink_L", "blinkRight", "Blink_R"]),
    neutral: Object.freeze(["neutral"])
  });
  let cachedNeutralBase = null;

  function getNeutralBaseTargets() {
    if (!cachedNeutralBase) {
      cachedNeutralBase = C.vrmCoLeadPose?.computeCoLeadTargets
        ? C.vrmCoLeadPose.computeCoLeadTargets(NEUTRAL_POSE_ARGS)
        : {};
    }
    return cachedNeutralBase;
  }

  const BASE_BONES = [
    "hips", "spine", "chest", "upperChest", "neck", "head",
    "leftShoulder", "leftUpperArm", "leftLowerArm", "leftHand",
    "rightShoulder", "rightUpperArm", "rightLowerArm", "rightHand"
  ];
  const FINGER_BONES = C.vrmCoLeadPose?.FINGER_BONES ? Array.from(C.vrmCoLeadPose.FINGER_BONES) : [];
  const POSE_BONES = BASE_BONES.concat(FINGER_BONES);

  const MODE_COLORS = {
    ikLeft: 0x5fd0e0,
    ikRight: 0xff8a80,
    pole: 0xffd479,
    look: 0xb7a5f5,
    prop: 0x8fe0a8
  };

  function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  function createStage(opts) {
    const canvas = opts.canvas;
    const overlaySvg = opts.overlaySvg;
    const viewportEl = opts.viewportEl;
    let runtime = null;
    let renderer = null;
    let scene = null;
    let camera = null;
    let orbit = null;
    let transform = null;
    let tcRoot = null;
    let studioLighting = null;
    let props = null;
    let vrm = null;
    let isVrm0 = false;
    let mixer = null;
    let activeVrmaAction = null;
    let activeVrmaClip = null;
    let lookTarget = null;
    const pip = C.rigStudioPip?.createPipController?.({
      canvas,
      pipViewEl: opts.pipViewEl || null,
      onInvalidate: () => markActive()
    }) || null;

    let framing = {
      headY: 1.45, chestY: 1.18, waistY: 0.90, topY: 1.72, centerX: 0, headZ: 0,
      bustSpan: 0.27, targetY: 1.36, frameHeight: 0.9, headroomRatio: 0.12, cameraZ: 1.9
    };
    let armChains = { left: null, right: null };
    let calibration = { props: {} };
    let activeMode = "ik"; // "ik" | "pole" | "look" | "prop"
    let activeSide = "right"; // "left" | "right"
    let activePropId = "none"; // "none" | "smartphone" | "laptop"
    let slotPx = 280;
    let theme = "dark";
    let currentSample = null;
    let currentKeyframe = null;
    let isPlaying = false;
    let playingKind = "clip"; // "clip" | "vrma"
    let lastFrameAt = 0;
    let rafId = 0;
    let inLoop = false;
    let renderRequested = false;
    let orbitActive = false;
    let orbitDamping = false;
    let suppressOrbitEvents = false;
    let vpWidth = 640;
    let vpHeight = 480;
    let renderCount = 0;
    let disposed = false;
    let gizmoDragging = false;
    let lastHoverAxis = null;
    let resizeObserver = null;
    let vrmLoadToken = 0;
    let vrmaLoadToken = 0;
    let activeVrmaLoop = true;
    let clipEditable = false;

    const gizmos = {
      group: null,
      ikLeft: null,
      ikRight: null,
      poleLeft: null,
      poleRight: null,
      look: null,
      prop: null,
      raycaster: null,
      pointer: null,
      pickables: []
    };
    const exprAvailable = new Set();
    const exprMap = Object.create(null);
    const disposables = [];
    const scratchVec = { a: null, b: null, head: null };
    const scratchBone = [0, 0, 0];
    const scratchHandL = [0, 0, 0];
    const scratchHandR = [0, 0, 0];
    const scratchToPt = [0, 0, 0];
    const scratchSvgA = { x: 0, y: 0 };
    const scratchSvgB = { x: 0, y: 0 };
    const rigCtxHeadPos = [0, 1.45, 0];
    const rigCtx = {
      vrm: null,
      THREE: null,
      camera: null,
      chains: armChains,
      headPos: rigCtxHeadPos,
      getPropAnchorWorld: (propId, anchor) => {
        if (!props || !runtime) return null;
        if (propId !== "smartphone" && propId !== "laptop") return null;
        return props.getPropAnchorWorld(runtime.THREE, propId, anchor);
      }
    };
    const poseTargets = Object.create(null);
    for (const bone of POSE_BONES) poseTargets[bone] = [0, 0, 0];
    const tetherPoolData = [];
    const lastTethers = [];
    const overlayState = {
      mounted: false,
      viewBox: "",
      guideKey: "",
      guideRect: null,
      headroomLine: null,
      guideText: null,
      tetherNodes: [],
      visibleTethers: 0
    };

    function requestRender() {
      if (disposed) return;
      renderRequested = true;
      scheduleLoop();
    }

    function markActive() {
      requestRender();
    }

    function scheduleLoop() {
      if (disposed || inLoop || rafId || (typeof document !== "undefined" && document.hidden)) return;
      lastFrameAt = performance.now();
      rafId = requestAnimationFrame(loop);
    }

    function stopLoop() {
      if (rafId) {
        cancelAnimationFrame(rafId);
        rafId = 0;
      }
    }

    function buildGizmoMesh(THREE, radius, color, shape) {
      const geo = shape === "octa"
        ? new THREE.OctahedronGeometry(radius, 0)
        : (shape === "box" ? new THREE.BoxGeometry(radius * 1.7, radius * 1.7, radius * 1.7) : new THREE.SphereGeometry(radius, 16, 12));
      const mat = new THREE.MeshBasicMaterial({
        color,
        transparent: true,
        opacity: 0.92,
        depthTest: false
      });
      disposables.push(geo, mat);
      const mesh = new THREE.Mesh(geo, mat);
      mesh.renderOrder = 20;
      return mesh;
    }

    async function init() {
      if (runtime) return runtime;
      if (typeof C.vrmRuntimeLoader !== "function") {
        throw new Error("Studio VRM runtime loader is not configured");
      }
      runtime = await C.vrmRuntimeLoader();
      if (disposed) return null;
      const { THREE, OrbitControls, TransformControls } = runtime;
      scene = new THREE.Scene();
      const rect = viewportEl.getBoundingClientRect();
      vpWidth = Math.max(120, Math.round(rect.width || 640));
      vpHeight = Math.max(120, Math.round(rect.height || 480));
      camera = new THREE.PerspectiveCamera(BASE_FOV, vpWidth / vpHeight, 0.05, 30);
      camera.position.set(0, 1.38, 1.9);

      renderer = new THREE.WebGLRenderer({ canvas, alpha: true, antialias: true, powerPreference: "high-performance" });
      renderer.outputColorSpace = THREE.SRGBColorSpace;
      renderer.toneMapping = THREE.NoToneMapping;
      renderer.shadowMap.enabled = false;
      renderer.setClearColor(0x000000, 0);
      renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
      renderer.setSize(vpWidth, vpHeight, false);

      studioLighting = C.vrmStudio?.createStudioLighting?.({ THREE, scene, renderer }) || null;
      studioLighting?.applyTheme(theme);

      props = C.vrmCoLeadProps?.createCoLeadProps?.({ THREE, scene, camera }) || null;
      lookTarget = new THREE.Object3D();
      scene.add(lookTarget);

      scratchVec.a = new THREE.Vector3();
      scratchVec.b = new THREE.Vector3();
      scratchVec.head = new THREE.Vector3();

      orbit = new OrbitControls(camera, canvas);
      orbit.enableDamping = true;
      orbit.dampingFactor = 0.09;
      orbit.minDistance = 0.45;
      orbit.maxDistance = 5.5;
      orbit.target.set(0, 1.36, 0);
      orbit.addEventListener("start", () => {
        if (suppressOrbitEvents) return;
        orbitActive = true;
        orbitDamping = false;
        scheduleLoop();
      });
      orbit.addEventListener("end", () => {
        if (suppressOrbitEvents) return;
        orbitActive = false;
        orbitDamping = !!orbit?.enableDamping;
        if (orbitDamping) scheduleLoop();
      });
      orbit.addEventListener("change", () => {
        if (suppressOrbitEvents || inLoop) return;
        if (!orbitActive && !orbitDamping && orbit?.enableDamping) orbitDamping = true;
        requestRender();
      });

      transform = new TransformControls(camera, canvas);
      transform.setMode("translate");
      transform.setSize(0.68);
      transform.addEventListener("dragging-changed", ev => {
        const d = !!ev.value;
        if (!d) gizmoDragging = false;
        if (orbit) orbit.enabled = !d;
        opts.onGizmoDragState?.(d);
        if (d) {
          syncGizmoPositions();
          gizmoDragging = true;
          if (transform.object) transform._positionStart?.copy?.(transform.object.position);
        }
        requestRender();
      });
      transform.addEventListener("objectChange", () => {
        if (!gizmoDragging) return;
        handleTransformDrag();
        requestRender();
      });
      transform.addEventListener("change", () => {
        if (gizmoDragging || inLoop || !transform?.object) return;
        requestRender();
      });
      // Three.js r169+ exposes TransformControls.getHelper() for scene attachment.
      tcRoot = typeof transform.getHelper === "function" ? transform.getHelper() : transform;
      scene.add(tcRoot);
      pip?.init(THREE);
      pip?.setViewportSize(vpWidth, vpHeight);
      pip?.setSlot(slotPx, framing);
      pip?.setTheme(theme);

      gizmos.group = new THREE.Group();
      gizmos.group.name = "ws-rig-studio-gizmos";
      gizmos.ikLeft = buildGizmoMesh(THREE, 0.026, MODE_COLORS.ikLeft, "sphere");
      gizmos.ikLeft.userData = { gizmo: "ik", side: "left" };
      gizmos.ikRight = buildGizmoMesh(THREE, 0.026, MODE_COLORS.ikRight, "sphere");
      gizmos.ikRight.userData = { gizmo: "ik", side: "right" };
      gizmos.poleLeft = buildGizmoMesh(THREE, 0.024, MODE_COLORS.pole, "octa");
      gizmos.poleLeft.userData = { gizmo: "pole", side: "left" };
      gizmos.poleRight = buildGizmoMesh(THREE, 0.024, MODE_COLORS.pole, "octa");
      gizmos.poleRight.userData = { gizmo: "pole", side: "right" };
      gizmos.look = buildGizmoMesh(THREE, 0.024, MODE_COLORS.look, "sphere");
      gizmos.look.userData = { gizmo: "look" };
      gizmos.prop = buildGizmoMesh(THREE, 0.026, MODE_COLORS.prop, "box");
      gizmos.prop.userData = { gizmo: "prop" };
      gizmos.group.add(gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop);
      gizmos.pickables = [gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop];
      gizmos.raycaster = new THREE.Raycaster();
      gizmos.pointer = new THREE.Vector2();
      scene.add(gizmos.group);

      canvas.addEventListener("pointerdown", onCanvasPointerDown);
      canvas.addEventListener("pointermove", onCanvasPointerMove);
      canvas.addEventListener("pointerleave", onCanvasPointerLeave);
      if (typeof ResizeObserver === "function") {
        resizeObserver = new ResizeObserver(entries => resize(entries && entries[0]));
        resizeObserver.observe(viewportEl);
      }
      document.addEventListener("visibilitychange", onVisibilityChange);
      syncGizmoAttachment();
      requestRender();
      return runtime;
    }

    function onVisibilityChange() {
      if (document.hidden) stopLoop();
      else requestRender();
    }

    function onCanvasPointerMove() {
      if (!transform || !transform.object || gizmoDragging || isPlaying) return;
      const ax = transform.axis || null;
      if (ax !== lastHoverAxis) {
        lastHoverAxis = ax;
        requestRender();
      }
    }

    function onCanvasPointerLeave() {
      if (lastHoverAxis !== null) {
        lastHoverAxis = null;
        requestRender();
      }
    }

    function onCanvasPointerDown(ev) {
      if (!gizmos.raycaster || !camera || gizmoDragging || ev.button !== 0) return;
      const rect = canvas.getBoundingClientRect();
      if (!rect.width || !rect.height) return;
      gizmos.pointer.set(((ev.clientX - rect.left) / rect.width) * 2 - 1, -((ev.clientY - rect.top) / rect.height) * 2 + 1);
      gizmos.raycaster.setFromCamera(gizmos.pointer, camera);
      const visible = gizmos.pickables.filter(m => m.visible);
      const hits = gizmos.raycaster.intersectObjects(visible, false);
      if (!hits.length) return;
      const meta = hits[0].object.userData;
      if (meta.gizmo !== "prop" && (!clipEditable || playingKind === "vrma")) return;
      if (meta.gizmo === "ik" || meta.gizmo === "pole" || meta.gizmo === "look" || meta.gizmo === "prop") {
        activeMode = meta.gizmo;
        if (meta.side) activeSide = meta.side;
        syncGizmoAttachment();
        opts.onGizmoSelect?.({ mode: activeMode, side: activeSide });
        requestRender();
      }
    }

    function resize(entry) {
      if (!renderer || !camera || !viewportEl) return;
      const cr = entry?.contentRect;
      let w, h;
      if (cr && cr.width > 0 && cr.height > 0) {
        w = Math.max(120, Math.round(cr.width));
        h = Math.max(120, Math.round(cr.height));
      } else {
        const rect = viewportEl.getBoundingClientRect();
        w = Math.max(120, Math.round(rect.width || 640));
        h = Math.max(120, Math.round(rect.height || 480));
      }
      vpWidth = w;
      vpHeight = h;
      pip?.setViewportSize(w, h);
      camera.aspect = w / h;
      camera.updateProjectionMatrix();
      renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
      renderer.setSize(w, h, false);
      requestRender();
    }

    function disposeVrmOnly() {
      vrmaLoadToken++;
      if (activeVrmaAction) {
        try { activeVrmaAction.stop(); } catch (_) {}
        activeVrmaAction = null;
      }
      activeVrmaClip = null;
      if (mixer && vrm) {
        try { mixer.stopAllAction(); mixer.uncacheRoot(vrm.scene); } catch (_) {}
      }
      mixer = null;
      if (vrm && scene) {
        try {
          scene.remove(vrm.scene);
          runtime?.VRMUtils?.deepDispose?.(vrm.scene);
        } catch (_) {}
      }
      vrm = null;
      exprAvailable.clear();
    }

    function collectExpressions(loaded, manifestExprMap) {
      exprAvailable.clear();
      for (const k of Object.keys(exprMap)) delete exprMap[k];
      if (manifestExprMap && typeof manifestExprMap === "object") Object.assign(exprMap, manifestExprMap);
      const mgr = loaded?.expressionManager;
      if (!mgr) return;
      for (const ex of mgr.expressions || []) if (ex?.expressionName) exprAvailable.add(ex.expressionName);
      if (mgr.presetExpressionMap) for (const k of Object.keys(mgr.presetExpressionMap)) exprAvailable.add(k);
      if (mgr.customExpressionMap) for (const k of Object.keys(mgr.customExpressionMap)) exprAvailable.add(k);
    }

    function computePosedBounds(THREE, loaded, waistY) {
      const fullBox = new THREE.Box3();
      const upperBox = new THREE.Box3();
      const meshBox = new THREE.Box3();
      let found = false;
      loaded.scene.traverse(obj => {
        if (!obj || !obj.isMesh || obj.visible === false || !obj.geometry) return;
        const box = obj.isSkinnedMesh && typeof obj.computeBoundingBox === "function"
          ? (obj.computeBoundingBox(), obj.boundingBox)
          : (!obj.geometry.boundingBox && obj.geometry.computeBoundingBox(), obj.geometry.boundingBox);
        if (!box || box.isEmpty()) return;
        meshBox.copy(box).applyMatrix4(obj.matrixWorld);
        if (!Number.isFinite(meshBox.max.y) || !Number.isFinite(meshBox.min.y)) return;
        fullBox.union(meshBox);
        if (meshBox.min.y >= waistY - 0.12) upperBox.union(meshBox);
        found = true;
      });
      return found ? { fullBox, upperBox } : null;
    }

    function computeBustFraming(loaded) {
      const { THREE } = runtime;
      loaded.scene.updateMatrixWorld(true);
      const h = loaded.humanoid;
      const headNode = h?.getNormalizedBoneNode("head");
      const chestNode = h?.getNormalizedBoneNode("upperChest") || h?.getNormalizedBoneNode("chest") || h?.getNormalizedBoneNode("spine");
      const hipsNode = h?.getNormalizedBoneNode("hips");
      const lArm = h?.getNormalizedBoneNode("leftUpperArm");
      const rArm = h?.getNormalizedBoneNode("rightUpperArm");
      const headPos = new THREE.Vector3(0, 1.45, 0);
      const chestPos = new THREE.Vector3(0, 1.18, 0);
      if (headNode) headNode.getWorldPosition(headPos);
      if (chestNode) chestNode.getWorldPosition(chestPos);
      const bustSpan = Math.max(0.18, headPos.y - chestPos.y);
      let waistY = chestPos.y - bustSpan * 1.05;
      if (hipsNode) {
        const hp = new THREE.Vector3();
        hipsNode.getWorldPosition(hp);
        if (Number.isFinite(hp.y) && hp.y < chestPos.y) waistY = hp.y + (chestPos.y - hp.y) * 0.32;
      }
      let shoulderSpan = bustSpan * 1.25;
      if (lArm && rArm) {
        const lp = new THREE.Vector3(), rp = new THREE.Vector3();
        lArm.getWorldPosition(lp); rArm.getWorldPosition(rp);
        const span = Math.abs(lp.x - rp.x);
        if (Number.isFinite(span) && span > 0.12) shoulderSpan = span;
      }
      const bounds = computePosedBounds(THREE, loaded, waistY);
      let topY = headPos.y + Math.max(0.18, bustSpan * 0.72);
      let frontOffset = 0.10;
      let upperWidth = shoulderSpan * 1.85;
      if (bounds && !bounds.fullBox.isEmpty()) {
        topY = Math.max(topY, Math.min(bounds.fullBox.max.y, headPos.y + Math.max(0.75, bustSpan * 3.0)));
        frontOffset = clamp(bounds.fullBox.max.z - headPos.z, 0.08, 0.42);
        if (!bounds.upperBox.isEmpty()) {
          const halfW = Math.max(Math.abs(bounds.upperBox.max.x - headPos.x), Math.abs(bounds.upperBox.min.x - headPos.x));
          upperWidth = Math.max(upperWidth, Math.min(halfW * 2.12, shoulderSpan * 3.2));
        }
      }
      const fr = C.vrmStudio.solveBustFraming({ topY, waistY, bustSpan, upperWidth, frontOffset, aspect: SLOT_ASPECT, fov: BASE_FOV });
      framing = {
        headY: headPos.y, chestY: chestPos.y, waistY, topY, centerX: headPos.x, headZ: headPos.z,
        bustSpan, targetY: fr.targetY, frameHeight: fr.frameHeight, headroomRatio: fr.headroomRatio,
        cameraZ: headPos.z + fr.dist, upperWidth, frontOffset, limitedBy: fr.limitedBy
      };
      pip?.updateFraming(framing, slotPx);
      resetCamera();
    }

    function computeSlotGuideRect(w, h, px) {
      const displayScale = Math.min(1.26, Math.max(0.68, (h - 152) / (360 / SLOT_ASPECT)));
      const sw = Math.round(px * displayScale);
      const sh = Math.round((px / SLOT_ASPECT) * displayScale);
      const sx = Math.round((w - sw) * 0.5);
      const sy = Math.round((h - sh) * 0.5) + 14;
      return { sx, sy, sw, sh };
    }

    function resetCamera() {
      if (!camera || !orbit || !viewportEl) return;
      const w = vpWidth;
      const h = vpHeight;
      const refGuide = computeSlotGuideRect(w, h, 280);
      const baseDist = Math.max(0.5, framing.cameraZ - framing.headZ);
      // Match camera distance to the 280px slot guide height so the avatar's bust
      // aligns with the 12% headroom line and hand IK gizmos stay comfortably visible.
      const zoomOut = clamp(h / Math.max(180, refGuide.sh), 1.15, 1.85);
      camera.fov = BASE_FOV;
      camera.position.set(framing.centerX, framing.targetY - framing.bustSpan * 0.12, framing.headZ + baseDist * zoomOut);
      orbit.target.set(framing.centerX, framing.targetY - framing.bustSpan * 0.12, framing.headZ);
      orbitActive = false;
      orbitDamping = false;
      suppressOrbitEvents = true;
      try { orbit.update(); } finally { suppressOrbitEvents = false; }
      camera.updateProjectionMatrix();
      layoutProps();
      requestRender();
    }

    function layoutProps() {
      if (!props || !camera) return;
      // Solve prop layout using a canonical bust-aspect clone of camera so the
      // laptop/phone sit where the dashboard bust slot places them.
      const savedAspect = camera.aspect;
      camera.aspect = SLOT_ASPECT;
      camera.updateProjectionMatrix();
      props.layoutProp(framing, camera, { accentHex: "#7aa2ff" });
      props.setCalibration(calibration);
      studioLighting?.attachPropEnvironment(props.getPropObjects());
      camera.aspect = savedAspect;
      camera.updateProjectionMatrix();
      updatePropVisibility();
    }

    function updatePropVisibility() {
      if (!props) return;
      const objs = props.getPropObjects();
      for (const o of objs) {
        if (o.name === "ws-colead-laptop") o.visible = activePropId === "laptop";
        else if (o.name === "ws-colead-phone") o.visible = activePropId === "smartphone";
      }
      if (activePropId === "smartphone") {
        // Bring smartphone into a clear held/inspectable foreground position.
        const heldX = framing.centerX - 0.14;
        const heldY = framing.chestY + framing.bustSpan * 0.18;
        const heldZ = framing.headZ + 0.34;
        props.updateVisuals({
          dt: 1,
          accentHex: "#7aa2ff",
          targetOffset: { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 },
          immediateOffset: true,
          phoneTarget: { x: heldX, y: heldY, z: heldZ, rx: -18 * DEG, ry: 22 * DEG, rz: 4 * DEG },
          targetPhoneGlow: 0.28,
          targetBuzzRingAlpha: 0,
          targetGlow: 0.08,
          emblemTarget: 0.7
        });
      } else if (activePropId === "laptop") {
        props.updateVisuals({
          dt: 1,
          accentHex: "#7aa2ff",
          targetOffset: { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 },
          immediateOffset: true,
          phoneTarget: { x: 0.25, y: 0, z: 0, rx: -48 * DEG, ry: -12 * DEG, rz: -6 * DEG },
          targetPhoneGlow: 0.1,
          targetBuzzRingAlpha: 0,
          targetGlow: 0.2,
          emblemTarget: 0.92
        });
      }
      syncGizmoPositions();
      markActive();
    }

    async function loadVrm(modelUrl, manifestExprMap, packCalibration) {
      const token = ++vrmLoadToken;
      await init();
      if (disposed || token !== vrmLoadToken) return null;
      const resp = await fetch(modelUrl, { credentials: "same-origin" });
      if (!resp.ok) throw new Error("Failed to fetch VRM asset (" + resp.status + ")");
      const buf = await resp.arrayBuffer();
      if (disposed || token !== vrmLoadToken) return null;

      const { GLTFLoader, VRMLoaderPlugin, VRMAnimationLoaderPlugin, VRMUtils, THREE } = runtime;
      const loader = new GLTFLoader();
      loader.register(p => new VRMLoaderPlugin(p));
      loader.register(p => new VRMAnimationLoaderPlugin(p));
      const gltf = await loader.parseAsync(buf.slice(0), "");
      if (disposed || token !== vrmLoadToken) {
        try { VRMUtils?.deepDispose?.(gltf?.userData?.vrm?.scene || gltf?.scene); } catch (_) {}
        return null;
      }
      const loaded = gltf.userData?.vrm;
      if (!loaded) throw new Error("Invalid VRM payload");

      VRMUtils.removeUnnecessaryVertices(gltf.scene);
      VRMUtils.combineSkeletons(gltf.scene);
      VRMUtils.rotateVRM0(loaded);

      disposeVrmOnly();
      loaded.scene.traverse(o => { if (o && o.isSkinnedMesh) o.frustumCulled = false; });
      scene.add(loaded.scene);
      vrm = loaded;
      isVrm0 = String(loaded.meta?.metaVersion ?? "") === "0";
      if (loaded.lookAt && lookTarget) loaded.lookAt.target = lookTarget;
      mixer = new THREE.AnimationMixer(loaded.scene);
      collectExpressions(loaded, manifestExprMap);
      calibration = packCalibration && typeof packCalibration === "object" ? packCalibration : { props: {} };

      // Apply relaxed standing pose first to measure arm chains & framing cleanly.
      applyNeutralRestPose();
      if (C.vrmIk) {
        armChains = {
          left: C.vrmIk.measureArmChain(loaded, "left", THREE),
          right: C.vrmIk.measureArmChain(loaded, "right", THREE)
        };
      }
      computeBustFraming(loaded);
      if (currentSample) applyClipSample(currentSample, currentKeyframe);
      markActive();
      return {
        isVrm0,
        metaVersion: String(loaded.meta?.metaVersion ?? "1"),
        chains: armChains,
        expressions: Array.from(exprAvailable).sort()
      };
    }

    async function loadVrmaBuffer(arrayBuffer, loop) {
      if (!vrm || !runtime || !mixer) return null;
      const token = ++vrmaLoadToken;
      const curVrm = vrm, curMixer = mixer;
      const { GLTFLoader, VRMAnimationLoaderPlugin, createVRMAnimationClip, THREE } = runtime;
      const loader = new GLTFLoader();
      loader.register(p => new VRMAnimationLoaderPlugin(p));
      const gltf = await loader.parseAsync(arrayBuffer.slice(0), "");
      if (disposed || token !== vrmaLoadToken || vrm !== curVrm || mixer !== curMixer) return null;
      const anims = gltf.userData?.vrmAnimations;
      if (!anims || !anims.length) throw new Error("No VRMC_vrm_animation tracks in file");
      const clip = createVRMAnimationClip(anims[0], vrm);
      if (activeVrmaAction) {
        try { activeVrmaAction.stop(); } catch (_) {}
      }
      activeVrmaClip = clip;
      activeVrmaLoop = loop !== false;
      activeVrmaAction = mixer.clipAction(clip);
      activeVrmaAction.reset();
      activeVrmaAction.setLoop?.(activeVrmaLoop ? THREE.LoopRepeat : THREE.LoopOnce, activeVrmaLoop ? Infinity : 1);
      activeVrmaAction.clampWhenFinished = !activeVrmaLoop;
      activeVrmaAction.paused = false;
      activeVrmaAction.play();
      mixer.update(0);
      vrm.update(0);
      playingKind = "vrma";
      syncGizmoAttachment();
      return { duration_s: Number((clip.duration || 1).toFixed(2)) };
    }

    function setVrmaLoop(loop) {
      activeVrmaLoop = !!loop;
      if (!activeVrmaAction || !runtime?.THREE) return;
      const { THREE } = runtime;
      activeVrmaAction.setLoop?.(activeVrmaLoop ? THREE.LoopRepeat : THREE.LoopOnce, activeVrmaLoop ? Infinity : 1);
      activeVrmaAction.clampWhenFinished = !activeVrmaLoop;
      if (activeVrmaLoop && activeVrmaAction.paused) {
        activeVrmaAction.paused = false;
        activeVrmaAction.play?.();
      }
      markActive();
    }

    function stopVrma() {
      vrmaLoadToken++;
      if (activeVrmaAction) {
        try { activeVrmaAction.stop(); } catch (_) {}
        activeVrmaAction = null;
      }
      activeVrmaClip = null;
      playingKind = "clip";
      syncGizmoAttachment();
    }

    function applyNeutralRestPose() {
      if (!vrm?.humanoid) return;
      const base = getNeutralBaseTargets();
      const conjSign = isVrm0 ? -1 : 1;
      for (let i = 0; i < POSE_BONES.length; i++) {
        const bone = POSE_BONES[i];
        const node = vrm.humanoid.getNormalizedBoneNode(bone);
        if (!node) continue;
        const t = base[bone] || ZERO_EULER;
        node.rotation.set(conjSign * t[0], t[1], conjSign * t[2], "XYZ");
      }
      vrm.update(0);
      vrm.scene.updateMatrixWorld(true);
    }

    function resolveExprAlias(key) {
      if (exprAvailable.has(key)) return key;
      const list = EXPR_ALIAS_MAP[key];
      if (!list) return null;
      for (let i = 0; i < list.length; i++) if (exprAvailable.has(list[i])) return list[i];
      return null;
    }

    function applyExpressions(exprObj) {
      const mgr = vrm?.expressionManager;
      if (!mgr) return;
      for (const name of exprAvailable) mgr.setValue(name, 0);
      if (!exprObj) {
        const kN = resolveExprAlias("neutral");
        if (kN) mgr.setValue(kN, 1);
        return;
      }
      for (const k in exprObj) {
        if (!Object.hasOwn(exprObj, k)) continue;
        const val = clamp(Number(exprObj[k]) || 0, 0, 1);
        if (val <= 0.001) continue;
        if (k === "half_lid") {
          const kb = resolveExprAlias("blink");
          if (kb) mgr.setValue(kb, Math.max(mgr.getValue?.(kb) || 0, val * 0.55));
          continue;
        }
        const resolved = resolveExprAlias(k);
        if (resolved) mgr.setValue(resolved, val);
      }
    }

    function updateRigContext() {
      const headNode = vrm?.humanoid?.getNormalizedBoneNode("head");
      if (headNode && scratchVec.head) {
        headNode.getWorldPosition(scratchVec.head);
        rigCtxHeadPos[0] = scratchVec.head.x;
        rigCtxHeadPos[1] = scratchVec.head.y;
        rigCtxHeadPos[2] = scratchVec.head.z;
      } else {
        rigCtxHeadPos[0] = framing.centerX;
        rigCtxHeadPos[1] = framing.headY;
        rigCtxHeadPos[2] = framing.headZ;
      }
      rigCtx.vrm = vrm;
      rigCtx.THREE = runtime?.THREE || null;
      rigCtx.camera = camera;
      rigCtx.chains = armChains;
      return rigCtx;
    }

    function applyClipSample(sample, keyframe, editable) {
      currentSample = sample || null;
      currentKeyframe = keyframe || null;
      if (editable !== undefined && !!editable !== clipEditable) {
        clipEditable = !!editable;
        if (!gizmoDragging) syncGizmoAttachment(false);
      }
      if (!vrm || !runtime || !sample || playingKind === "vrma") return;
      // Seed relaxed base into reused poseTargets so untouched bones stay natural without GC churn.
      const base = getNeutralBaseTargets();
      for (let i = 0; i < POSE_BONES.length; i++) {
        const bone = POSE_BONES[i];
        const src = base[bone] || ZERO_EULER;
        const dst = poseTargets[bone];
        dst[0] = src[0];
        dst[1] = src[1];
        dst[2] = src[2];
      }

      const ctx = updateRigContext();
      const res = C.vrmClip?.applySampleToTargets?.(sample, poseTargets, 1, ctx);
      const conjSign = isVrm0 ? -1 : 1;

      for (let i = 0; i < POSE_BONES.length; i++) {
        const bone = POSE_BONES[i];
        const node = vrm.humanoid?.getNormalizedBoneNode(bone);
        if (!node) continue;
        const t = poseTargets[bone] || ZERO_EULER;
        node.rotation.set(conjSign * t[0], t[1], conjSign * t[2], "XYZ");
      }

      // Apply gaze / lookAt target.
      if (lookTarget) {
        const yaw = res && Number.isFinite(res.eyeYaw) ? res.eyeYaw : ((sample.head?.yaw_deg || 0) * DEG * 0.45);
        const pitch = res && Number.isFinite(res.eyePitch) ? -res.eyePitch : ((sample.head?.pitch_deg || 0) * DEG * 0.45);
        const dist = 1.4;
        lookTarget.position.set(
          ctx.headPos[0] + Math.sin(yaw) * dist,
          ctx.headPos[1] - Math.sin(pitch) * dist,
          ctx.headPos[2] + Math.cos(yaw) * dist
        );
      }

      applyExpressions(res?.expressionTargets || sample.expression || null);
      vrm.update(0);
      vrm.scene.updateMatrixWorld(true);

      // Compute active Target Attach tether endpoints for SVG overlay using pooled entries.
      lastTethers.length = 0;
      if (sample.target_attach && C.vrmIk) {
        const handL = boneWorldInto("leftHand", scratchHandL);
        const handR = boneWorldInto("rightHand", scratchHandR);
        let tIdx = 0;
        for (const slot in sample.target_attach) {
          if (!Object.hasOwn(sample.target_attach, slot)) continue;
          const origin = (slot === "gaze" || slot === "head")
            ? ctx.headPos
            : (slot === "hand_l" ? handL : (slot === "hand_r" ? handR : null));
          if (!origin) continue;
          const resolved = C.vrmIk.resolveTargetAttach(sample.target_attach[slot], ctx);
          if (!resolved) continue;
          let entry = tetherPoolData[tIdx];
          if (!entry) {
            entry = { slot: "", space: "", from: [0, 0, 0], to: [0, 0, 0] };
            tetherPoolData[tIdx] = entry;
          }
          entry.slot = slot;
          entry.space = resolved.space;
          entry.from[0] = origin[0]; entry.from[1] = origin[1]; entry.from[2] = origin[2];
          entry.to[0] = resolved.x; entry.to[1] = resolved.y; entry.to[2] = resolved.z;
          lastTethers.push(entry);
          tIdx++;
        }
      }

      if (!gizmoDragging) syncGizmoPositions();
      requestRender();
    }

    function boneWorldInto(name, out) {
      const node = vrm?.humanoid?.getNormalizedBoneNode(name);
      if (!node || !scratchVec.a) return null;
      node.getWorldPosition(scratchVec.a);
      out[0] = scratchVec.a.x;
      out[1] = scratchVec.a.y;
      out[2] = scratchVec.a.z;
      return out;
    }

    function boneWorld(name) {
      return boneWorldInto(name, scratchBone);
    }

    function syncGizmoPositions() {
      if (!gizmos.group || !C.vrmIk || !vrm) return;
      const kf = currentKeyframe || currentSample;
      const lChain = armChains.left;
      const rChain = armChains.right;
      const setIkMesh = (mesh, side, chain) => {
        const ik = kf?.hands?.[side]?.ik;
        if (ik && chain) {
          const w = C.vrmIk.chestLocalToWorld(ik, chain);
          mesh.position.set(w[0], w[1], w[2]);
        } else {
          const bw = boneWorld(side + "Hand");
          if (bw) mesh.position.set(bw[0], bw[1], bw[2]);
        }
      };
      const setPoleMesh = (mesh, side, chain) => {
        const pole = kf?.hands?.[side]?.pole || [side === "left" ? 0.3 : -0.3, -0.35, -0.85];
        const elbow = boneWorld(side + "LowerArm") || (chain ? [chain.chestPos[0] + chain.shoulderOffset[0], chain.chestPos[1] - 0.1, chain.chestPos[2]] : [0, 1.1, 0]);
        const len = Math.hypot(pole[0], pole[1], pole[2]) || 1;
        mesh.position.set(elbow[0] + (pole[0] / len) * 0.24, elbow[1] + (pole[1] / len) * 0.24, elbow[2] + (pole[2] / len) * 0.24);
      };
      setIkMesh(gizmos.ikLeft, "left", lChain);
      setIkMesh(gizmos.ikRight, "right", rChain);
      setPoleMesh(gizmos.poleLeft, "left", lChain);
      setPoleMesh(gizmos.poleRight, "right", rChain);

      const headW = boneWorld("head") || [framing.centerX, framing.headY, framing.headZ];
      const yaw = (kf?.head?.yaw_deg || 0) * DEG;
      const pitch = (kf?.head?.pitch_deg || 0) * DEG;
      gizmos.look.position.set(headW[0] + Math.sin(yaw) * 0.42, headW[1] - Math.sin(pitch) * 0.42, headW[2] + Math.cos(yaw) * 0.42);

      if (activePropId === "smartphone" || activePropId === "laptop") {
        const p = props?.getPropAnchorWorld?.(runtime?.THREE, activePropId, activePropId === "smartphone" ? "grip" : "screen");
        if (p) gizmos.prop.position.set(p.x, p.y, p.z);
      }

      const showClipGizmos = clipEditable && playingKind !== "vrma";
      gizmos.ikLeft.visible = showClipGizmos && activeMode === "ik";
      gizmos.ikRight.visible = showClipGizmos && activeMode === "ik";
      gizmos.poleLeft.visible = showClipGizmos && activeMode === "pole";
      gizmos.poleRight.visible = showClipGizmos && activeMode === "pole";
      gizmos.look.visible = showClipGizmos && activeMode === "look";
      gizmos.prop.visible = activeMode === "prop" && activePropId !== "none";
    }

    function syncGizmoAttachment(triggerActive = true) {
      if (!transform) return;
      syncGizmoPositions();
      let target = null;
      if (clipEditable && playingKind !== "vrma") {
        if (activeMode === "ik") target = activeSide === "left" ? gizmos.ikLeft : gizmos.ikRight;
        else if (activeMode === "pole") target = activeSide === "left" ? gizmos.poleLeft : gizmos.poleRight;
        else if (activeMode === "look") target = gizmos.look;
      }
      if (activeMode === "prop" && activePropId !== "none") target = gizmos.prop;
      if (target && target.visible) transform.attach(target);
      else transform.detach();
      if (triggerActive !== false) markActive();
    }

    function handleTransformDrag() {
      if (!vrm || !C.vrmIk) return;
      if (activeMode === "ik") {
        const mesh = activeSide === "left" ? gizmos.ikLeft : gizmos.ikRight;
        const chain = armChains[activeSide];
        if (!chain) return;
        const local = C.vrmIk.worldToChestLocal([mesh.position.x, mesh.position.y, mesh.position.z], chain)
          .map(v => Number(clamp(v, -1.35, 1.35).toFixed(3)));
        opts.onGizmoDrag?.({ kind: "ik", side: activeSide, value: local });
      } else if (activeMode === "pole") {
        const mesh = activeSide === "left" ? gizmos.poleLeft : gizmos.poleRight;
        const elbow = boneWorld(activeSide + "LowerArm") || [0, 1.1, 0];
        const dx = mesh.position.x - elbow[0], dy = mesh.position.y - elbow[1], dz = mesh.position.z - elbow[2];
        const l = Math.hypot(dx, dy, dz) || 1;
        opts.onGizmoDrag?.({ kind: "pole", side: activeSide, value: [Number((dx / l).toFixed(3)), Number((dy / l).toFixed(3)), Number((dz / l).toFixed(3))] });
      } else if (activeMode === "look") {
        const headW = boneWorld("head") || [framing.centerX, framing.headY, framing.headZ];
        const dx = gizmos.look.position.x - headW[0];
        const dy = gizmos.look.position.y - headW[1];
        const dz = Math.max(0.05, gizmos.look.position.z - headW[2]);
        const yaw_deg = Math.round(clamp(Math.atan2(dx, dz) / DEG, -45, 45));
        const pitch_deg = Math.round(clamp(-Math.atan2(dy, Math.hypot(dx, dz)) / DEG, -30, 30));
        opts.onGizmoDrag?.({ kind: "look", value: { yaw_deg, pitch_deg } });
      } else if (activeMode === "prop" && activePropId !== "none") {
        const cur = calibration?.props?.[activePropId]?.offset || [0, 0, 0];
        const anchorNow = props?.getPropAnchorWorld?.(runtime?.THREE, activePropId, activePropId === "smartphone" ? "grip" : "screen");
        if (!anchorNow) return;
        const nextOff = [
          Number(clamp((cur[0] || 0) + (gizmos.prop.position.x - anchorNow.x), -0.5, 0.5).toFixed(3)),
          Number(clamp((cur[1] || 0) + (gizmos.prop.position.y - anchorNow.y), -0.5, 0.5).toFixed(3)),
          Number(clamp((cur[2] || 0) + (gizmos.prop.position.z - anchorNow.z), -0.5, 0.5).toFixed(3))
        ];
        opts.onGizmoDrag?.({ kind: "prop", propId: activePropId, offset: nextOff });
      }
    }

    function projectToSvg(pt, w, h, out) {
      if (!pt || !camera || !scratchVec.b) return null;
      scratchVec.b.set(pt[0], pt[1], pt[2]).project(camera);
      if (scratchVec.b.z > 1) return null;
      out.x = (scratchVec.b.x + 1) * 0.5 * w;
      out.y = (1 - scratchVec.b.y) * 0.5 * h;
      return out;
    }

    function ensureOverlayGuide(ns) {
      if (overlayState.mounted) return true;
      if (typeof overlaySvg.appendChild !== "function" || typeof document === "undefined" || typeof document.createElementNS !== "function") {
        return false;
      }
      const mk = (tag, attrs) => {
        const node = document.createElementNS(ns, tag);
        for (const k in attrs) if (Object.hasOwn(attrs, k)) node.setAttribute(k, String(attrs[k]));
        overlaySvg.appendChild(node);
        return node;
      };
      overlayState.guideRect = mk("rect", { rx: 12, fill: "none", "stroke-width": 1.25, "stroke-dasharray": "5 5" });
      overlayState.headroomLine = mk("line", { "stroke-width": 1, "stroke-dasharray": "3 4" });
      overlayState.guideText = mk("text", { "font-size": 10, "font-family": "ui-monospace, monospace", "font-weight": 700 });
      overlayState.mounted = true;
      return true;
    }

    function drawOverlay() {
      if (!overlaySvg || !viewportEl) return;
      const w = vpWidth;
      const h = vpHeight;
      const vb = "0 0 " + w + " " + h;
      if (vb !== overlayState.viewBox) {
        overlayState.viewBox = vb;
        overlaySvg.setAttribute("viewBox", vb);
      }
      const ns = "http://www.w3.org/2000/svg";
      if (!ensureOverlayGuide(ns)) return;

      const guideKey = w + "|" + h + "|" + slotPx + "|" + theme;
      if (guideKey !== overlayState.guideKey) {
        overlayState.guideKey = guideKey;
        const { sx, sy, sw, sh } = computeSlotGuideRect(w, h, slotPx);
        const stroke = theme === "light" ? "rgba(34,36,42,0.28)" : "rgba(231,231,228,0.22)";
        const accent = theme === "light" ? "rgba(47,95,208,0.52)" : "rgba(122,162,255,0.48)";
        const headroomY = Math.round(sy + sh * 0.12);

        const gr = overlayState.guideRect;
        gr.setAttribute("x", String(sx));
        gr.setAttribute("y", String(sy));
        gr.setAttribute("width", String(sw));
        gr.setAttribute("height", String(sh));
        gr.setAttribute("stroke", stroke);

        const hl = overlayState.headroomLine;
        hl.setAttribute("x1", String(sx + 8));
        hl.setAttribute("y1", String(headroomY));
        hl.setAttribute("x2", String(sx + sw - 8));
        hl.setAttribute("y2", String(headroomY));
        hl.setAttribute("stroke", accent);

        const gt = overlayState.guideText;
        gt.setAttribute("x", String(sx + 6));
        gt.setAttribute("y", String(Math.max(14, sy - 6)));
        gt.setAttribute("fill", stroke);
        gt.textContent = "SLOT " + slotPx + "px · 12% HEADROOM";
      }

      if (lastTethers.length === 0 && overlayState.visibleTethers === 0) return;

      const halo = theme === "light" ? "rgba(246,245,241,0.92)" : "rgba(17,18,22,0.88)";
      const setSlotVis = (s, show) => {
        const d = show ? "" : "none";
        s.line.setAttribute("display", d);
        s.circle.setAttribute("display", d);
        s.text.setAttribute("display", d);
        s.active = show;
      };
      let used = 0;
      for (let i = 0; i < lastTethers.length; i++) {
        const t = lastTethers[i];
        const a = projectToSvg(t.from, w, h, scratchSvgA);
        let toPt = t.to;
        if (t.space === "camera") {
          scratchToPt[0] = t.from[0] + (t.to[0] - t.from[0]) * 0.36;
          scratchToPt[1] = t.from[1] + (t.to[1] - t.from[1]) * 0.36 + 0.08;
          scratchToPt[2] = t.from[2] + (t.to[2] - t.from[2]) * 0.36;
          toPt = scratchToPt;
        }
        const b = projectToSvg(toPt, w, h, scratchSvgB);
        if (!a || !b) continue;

        let slot = overlayState.tetherNodes[used];
        if (!slot) {
          const line = document.createElementNS(ns, "line");
          line.setAttribute("stroke-width", "1.6");
          line.setAttribute("stroke-dasharray", "4 3");
          const circle = document.createElementNS(ns, "circle");
          circle.setAttribute("r", "4.5");
          const text = document.createElementNS(ns, "text");
          text.setAttribute("stroke-width", "3");
          text.setAttribute("stroke-linejoin", "round");
          text.setAttribute("paint-order", "stroke");
          text.setAttribute("font-size", "10");
          text.setAttribute("font-family", "ui-monospace, monospace");
          text.setAttribute("font-weight", "700");
          overlaySvg.appendChild(line);
          overlaySvg.appendChild(circle);
          overlaySvg.appendChild(text);
          slot = { line, circle, text, active: true, key: "" };
          overlayState.tetherNodes[used] = slot;
        }
        const ax = a.x.toFixed(1), ay = a.y.toFixed(1);
        const bx = b.x.toFixed(1), by = b.y.toFixed(1);
        const tx = (b.x + 8).toFixed(1), ty = (b.y + 3).toFixed(1);
        const col = t.slot.startsWith("hand") ? (theme === "light" ? "#0e7a83" : "#5fd0e0") : (theme === "light" ? "#6a4fc4" : "#b7a5f5");
        const label = t.slot + " → " + t.space;
        const key = ax + "," + ay + "," + bx + "," + by + "," + col + "," + halo + "," + label;
        if (!slot.active) setSlotVis(slot, true);
        if (slot.key !== key) {
          slot.key = key;
          slot.line.setAttribute("x1", ax);
          slot.line.setAttribute("y1", ay);
          slot.line.setAttribute("x2", bx);
          slot.line.setAttribute("y2", by);
          slot.line.setAttribute("stroke", col);
          slot.circle.setAttribute("cx", bx);
          slot.circle.setAttribute("cy", by);
          slot.circle.setAttribute("fill", col);
          slot.text.setAttribute("x", tx);
          slot.text.setAttribute("y", ty);
          slot.text.setAttribute("fill", col);
          slot.text.setAttribute("stroke", halo);
          if (slot.text.textContent !== label) slot.text.textContent = label;
        }
        used++;
      }
      for (let i = used; i < overlayState.tetherNodes.length; i++) {
        if (overlayState.tetherNodes[i].active) setSlotVis(overlayState.tetherNodes[i], false);
      }
      overlayState.visibleTethers = used;
    }

    function loop(now) {
      rafId = 0;
      if (disposed || !renderer || !scene || !camera) return;
      inLoop = true;
      try {
        const dt = Math.min(0.1, Math.max(0.001, (now - lastFrameAt) / 1000));
        lastFrameAt = now;

        if (orbit && (orbitActive || orbitDamping)) {
          const cp = camera.position;
          const tp = orbit.target;
          const px = cp.x, py = cp.y, pz = cp.z;
          const tx = tp.x, ty = tp.y, tz = tp.z;
          orbit.update();
          if (!orbitActive && orbitDamping) {
            const dx = cp.x - px, dy = cp.y - py, dz = cp.z - pz;
            const dtx = tp.x - tx, dty = tp.y - ty, dtz = tp.z - tz;
            if (dx * dx + dy * dy + dz * dz + dtx * dtx + dty * dty + dtz * dtz < ORBIT_DAMP_EPS_SQ) {
              orbitDamping = false;
            }
          }
        }
        if (isPlaying) {
          if (playingKind === "vrma" && mixer && vrm) {
            const speed = opts.getSpeed ? opts.getSpeed() : 1;
            if (activeVrmaAction) {
              if (activeVrmaAction.paused) activeVrmaAction.paused = false;
              mixer.update(dt * speed);
              vrm.update(dt);
              const dur = Math.max(0.01, Number(activeVrmaClip?.duration) || 1);
              const curT = Number.isFinite(activeVrmaAction.time) ? activeVrmaAction.time : 0;
              const notRunning = typeof activeVrmaAction.isRunning === "function" && !activeVrmaAction.isRunning();
              const finished = !activeVrmaLoop && (notRunning || curT >= dur - 1e-4);
              const reportedT = finished ? dur : (activeVrmaLoop ? (((curT % dur) + dur) % dur) : clamp(curT, 0, dur));
              if (finished) {
                isPlaying = false;
                syncGizmoAttachment(false);
              }
              opts.onPlayStep?.(reportedT, finished, "vrma");
            } else {
              isPlaying = false;
              opts.onPlayStep?.(0, true, "vrma");
            }
          } else {
            opts.onPlayStep?.(dt);
          }
        }
        renderRequested = false;
        renderer.render(scene, camera);
        pip?.renderPass(renderer, scene, gizmos.group, tcRoot);
        drawOverlay();
        renderCount++;
      } finally {
        inLoop = false;
      }

      if (!rafId && !disposed && !(typeof document !== "undefined" && document.hidden) &&
          (isPlaying || gizmoDragging || orbitActive || orbitDamping || renderRequested)) {
        rafId = requestAnimationFrame(loop);
      }
    }

    return {
      init,
      loadVrm,
      loadVrmaBuffer,
      setVrmaLoop,
      stopVrma,
      applyClipSample,
      setClipEditable(flag) {
        const next = !!flag;
        if (next === clipEditable) return;
        clipEditable = next;
        syncGizmoAttachment();
      },
      setMode(mode) { activeMode = mode; syncGizmoAttachment(); },
      setSide(side) { activeSide = side === "left" ? "left" : "right"; syncGizmoAttachment(); },
      setSlot(px) { slotPx = Number(px) || 280; pip?.setSlot(slotPx, framing); markActive(); },
      setTheme(next) {
        theme = next === "light" ? "light" : "dark";
        studioLighting?.applyTheme(theme);
        pip?.setTheme(theme);
        markActive();
      },
      setPipCollapsed(flag) { pip?.setCollapsed(flag); markActive(); },
      setProp(propId) {
        activePropId = propId === "laptop" || propId === "smartphone" ? propId : "none";
        updatePropVisibility();
        syncGizmoAttachment();
      },
      setCalibration(cal) {
        calibration = cal && typeof cal === "object" ? cal : { props: {} };
        props?.setCalibration?.(calibration);
        syncGizmoPositions();
        markActive();
      },
      setPlaying(flag, kind) {
        const wasPlaying = isPlaying;
        isPlaying = !!flag;
        if (kind) playingKind = kind;
        if (isPlaying && playingKind === "vrma" && activeVrmaAction) {
          const dur = Number(activeVrmaClip?.duration) || 0;
          if (activeVrmaAction.paused || (!activeVrmaLoop && dur > 0 && activeVrmaAction.time >= dur - 1e-4)) {
            activeVrmaAction.paused = false;
            if (!activeVrmaLoop && dur > 0 && activeVrmaAction.time >= dur - 1e-4) activeVrmaAction.time = 0;
            activeVrmaAction.play?.();
          }
        }
        if (wasPlaying !== isPlaying && !gizmoDragging) syncGizmoAttachment(true);
        if (isPlaying) requestRender();
      },
      seekVrma(timeSec) {
        if (activeVrmaAction && mixer && vrm) {
          activeVrmaAction.paused = false;
          activeVrmaAction.time = Number(timeSec) || 0;
          mixer.update(0);
          vrm.update(0);
          markActive();
        }
      },
      resetCamera,
      resize,
      markActive,
      getDebugState() {
        return {
          ready: !!vrm,
          isVrm0,
          metaVersion: vrm ? String(vrm.meta?.metaVersion ?? "1") : "",
          framing,
          chains: armChains,
          activeMode,
          activeSide,
          slotPx,
          theme,
          propId: activePropId,
          renderCount,
          rafActive: !!rafId,
          playing: isPlaying,
          playingKind,
          vrmaLoaded: !!activeVrmaClip,
          vrmaLoop: activeVrmaLoop,
          clipEditable,
          attachedGizmo: transform?.object?.userData?.gizmo || null,
          pip: pip?.getDebugState?.() || null,
          tetherCount: lastTethers.length
        };
      },
      dispose() {
        disposed = true;
        stopLoop();
        resizeObserver?.disconnect?.();
        pip?.dispose?.();
        document.removeEventListener("visibilitychange", onVisibilityChange);
        canvas?.removeEventListener("pointerdown", onCanvasPointerDown);
        canvas?.removeEventListener("pointermove", onCanvasPointerMove);
        canvas?.removeEventListener("pointerleave", onCanvasPointerLeave);
        disposeVrmOnly();
        props?.dispose?.();
        studioLighting?.dispose?.();
        orbit?.dispose?.();
        transform?.dispose?.();
        for (const d of disposables) { try { d.dispose?.(); } catch (_) {} }
        renderer?.dispose?.();
      }
    };
  }

  Object.assign(C, { rigStudioStage: { createStage } });
})(window.WsCompanion);
