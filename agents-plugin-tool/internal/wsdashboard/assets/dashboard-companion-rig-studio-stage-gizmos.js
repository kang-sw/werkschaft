(function (C) {
  "use strict";

  // Standalone Control-Rig Studio gizmo & TransformControls controller.
  // Loaded before dashboard-companion-rig-studio-stage.js, which owns the
  // Three.js scene, VRM/VRMA lifecycle, camera/orbit, and render loop.

  const DEG = Math.PI / 180;
  const MODE_COLORS = {
    ikLeft: 0x5fd0e0,
    ikRight: 0xff8a80,
    pole: 0xffd479,
    look: 0xb7a5f5,
    prop: 0x8fe0a8
  };

  function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  function createController(opts) {
    let transform = null;
    let tcRoot = null;
    let gizmoDragging = false;
    let lastHoverAxis = null;
    let authorStage = null;
    let boundCanvas = null;
    let boundCamera = null;
    let getOrbit = () => null;
    let selectedBone = null, transformMode = null, transformSpace = "local", boneEditable = false;
    let boneProxy = null, parentRotation = null, boneVrm = null;
    const boneMarkers = new Map();
    let boneMaterial = null, selectedMaterial = null, boneContext = null;
    // Joint dots are an opt-in View overlay; the selected bone keeps its marker and gizmo.
    let jointDotsVisible = false;

    function ensureAuthorStage() {
      if (!gizmos.look || !transform) return;
      authorStage ||= C.createStudioStageAuthoring?.({
        mesh: gizmos.look, transform, getFrame: () => opts.getClipPreview()?.authorFrame(),
        asset: () => opts.getAuthorAsset(), active: opts.markActive,
        humanoid: () => opts.getVrm()?.humanoid,
        vrm0: () => String(opts.getVrm()?.meta?.metaVersion) === "0",
        hipsWorld: () => opts.boneWorld("hips") || undefined
      });
      return authorStage;
    }

    function boneNode() {
      return selectedBone && opts.getVrm()?.humanoid?.getNormalizedBoneNode(selectedBone);
    }

    function canEditBone() {
      return boneEditable && !!opts.getAuthorAsset() && opts.getPlayingKind() !== "vrma" && !opts.isPlaying();
    }

    function ensureBoneGizmos() {
      if (boneProxy || !boneContext || !C.createStudioStageAuthoring) return;
      const { THREE, disposables } = boneContext;
      boneProxy = new THREE.Object3D();
      boneProxy.name = "ws-rig-studio-bone-proxy";
      boneProxy.userData = { gizmo: "bone" };
      parentRotation = new THREE.Quaternion();
      gizmos.group.add(boneProxy);
      const boneGeometry = new THREE.SphereGeometry(0.009, 8, 6);
      boneMaterial = new THREE.MeshBasicMaterial({ color: 0x93a4b8, transparent: true, opacity: 0.65, depthTest: false });
      selectedMaterial = new THREE.MeshBasicMaterial({ color: 0x7aa2ff, depthTest: false });
      disposables.push(boneGeometry, boneMaterial, selectedMaterial);
      for (const name of opts.getBoneNames()) {
        const marker = new THREE.Mesh(boneGeometry, boneMaterial);
        marker.userData = { gizmo: "bone", bone: name };
        marker.renderOrder = 19;
        marker.visible = false;
        if (/Thumb|Index|Middle|Ring|Little/.test(name)) marker.scale.setScalar(0.5);
        boneMarkers.set(name, marker);
        gizmos.group.add(marker);
        gizmos.pickables.push(marker);
      }
    }

    function syncBonePositions() {
      ensureBoneGizmos();
      const vrm = opts.getVrm();
      if (vrm !== boneVrm) { selectedBone = null; boneVrm = vrm; }
      const visible = canEditBone();
      for (const [name, marker] of boneMarkers) {
        const node = vrm?.humanoid?.getNormalizedBoneNode(name);
        marker.visible = visible && !!node && (jointDotsVisible || name === selectedBone);
        if (!marker.visible) continue;
        node.getWorldPosition(marker.position);
        marker.material = name === selectedBone ? selectedMaterial : boneMaterial;
      }
      const node = boneNode();
      if (node && boneProxy && !gizmoDragging) {
        node.getWorldPosition(boneProxy.position);
        node.getWorldQuaternion(boneProxy.quaternion);
        boneProxy.updateMatrixWorld(true);
      }
    }

    function setAuthorTransform(mode, space) {
      if (mode === "rotate" || mode === "translate") transformMode = mode;
      if (space === "local" || space === "world") transformSpace = space;
      if (!transform || gizmoDragging) return;
      // General FK only rotates. Hips and spatial helpers also support translation.
      transform.setMode(selectedBone && selectedBone !== "hips" ? "rotate"
        : selectedBone ? transformMode || "translate" : "translate");
      transform.setSpace(transformSpace);
      opts.requestRender();
    }

    function selectAuthorBone(name) {
      const node = name && opts.getVrm()?.humanoid?.getNormalizedBoneNode(name);
      if (name && (!opts.getBoneNames().includes(name) || !node)) return false;
      if (gizmoDragging) return false;
      syncBonePositions();
      ensureAuthorStage()?.set(null);
      if (name !== selectedBone) transformMode = name === "hips" ? "translate" : "rotate";
      selectedBone = name || null;
      opts.setActiveMode(selectedBone ? "bone" : "ik");
      syncGizmoAttachment();
      opts.onGizmoSelect?.({ mode: selectedBone ? "bone" : "ik", bone: selectedBone });
      opts.requestRender();
      return true;
    }

    function handleBoneDrag() {
      const node = boneNode();
      if (!node || !boneProxy || !canEditBone() || !ensureAuthorStage()) return;
      if (transform.mode === "translate" && selectedBone === "hips") {
        node.position.copy(boneProxy.position);
        node.parent?.worldToLocal(node.position);
      } else {
        if (node.parent) node.parent.getWorldQuaternion(parentRotation);
        else parentRotation.set(0, 0, 0, 1);
        node.quaternion.fromArray(authorStage.boneQuaternion(boneProxy.quaternion.toArray(), parentRotation.toArray()));
      }
      node.updateWorldMatrix(false, true);
      opts.getVrm()?.update(0);
      syncBonePositions();
      opts.onGizmoDrag?.({ kind: "v2", bone: selectedBone });
    }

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

    function buildGizmoMesh(THREE, disposables, radius, color, shape) {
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

    function onCanvasPointerMove() {
      if (!transform || !transform.object || gizmoDragging || opts.isPlaying()) return;
      const ax = transform.axis || null;
      if (ax !== lastHoverAxis) {
        lastHoverAxis = ax;
        opts.requestRender();
      }
    }

    function onCanvasPointerLeave() {
      if (lastHoverAxis !== null) {
        lastHoverAxis = null;
        opts.requestRender();
      }
    }

    function onCanvasPointerDown(ev) {
      if (!gizmos.raycaster || !boundCamera || !boundCanvas || gizmoDragging || ev.button !== 0) return;
      if (transform?.axis) return;
      const rect = boundCanvas.getBoundingClientRect();
      if (!rect.width || !rect.height) return;
      gizmos.pointer.set(((ev.clientX - rect.left) / rect.width) * 2 - 1, -((ev.clientY - rect.top) / rect.height) * 2 + 1);
      gizmos.raycaster.setFromCamera(gizmos.pointer, boundCamera);
      const visible = gizmos.pickables.filter(m => m.visible);
      const hits = gizmos.raycaster.intersectObjects(visible, false);
      if (!hits.length) return;
      const meta = hits[0].object.userData;
      const clipEditable = opts.getClipEditable();
      const playingKind = opts.getPlayingKind();
      if (meta.gizmo === "bone") {
        if (canEditBone()) selectAuthorBone(meta.bone);
        return;
      }
      if (meta.gizmo !== "prop" && (!clipEditable || playingKind === "vrma")) return;
      if (meta.gizmo === "ik" || meta.gizmo === "pole" || meta.gizmo === "look" || meta.gizmo === "prop") {
        selectedBone = null;
        opts.setActiveMode(meta.gizmo);
        if (meta.side) opts.setActiveSide(meta.side);
        syncGizmoAttachment();
        opts.onGizmoSelect?.({ mode: opts.getActiveMode(), side: opts.getActiveSide() });
        opts.requestRender();
      }
    }

    function resolvePropTarget() {
      const calProp = opts.getCalibrationPropId?.();
      if (calProp === "ci_badge" || calProp === "none") return "none";
      if (calProp) return calProp;
      const active = opts.getActivePropId();
      return active === "both" ? "laptop" : active;
    }

    function syncGizmoPositions() {
      syncBonePositions();
      if (selectedBone) {
        for (const mesh of [gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop]) {
          if (mesh) mesh.visible = false;
        }
        return;
      }
      if (authorStage?.enabled()) return;
      C.rigStudioPreview.syncLegacyGizmoPositions({
        gizmos,
        C,
        vrm: opts.getVrm(),
        currentKeyframe: opts.getCurrentKeyframe(),
        currentSample: opts.getCurrentSample(),
        armChains: opts.getArmChains(),
        boneWorld: opts.boneWorld,
        framing: opts.getFraming(),
        DEG,
        activePropId: resolvePropTarget(),
        props: opts.getProps(),
        runtime: opts.getRuntime(),
        clipEditable: opts.getClipEditable(),
        playingKind: opts.getPlayingKind(),
        activeMode: opts.getActiveMode()
      });
    }

    function syncGizmoAttachment(triggerActive = true) {
      if (!transform) return;
      syncGizmoPositions();
      if (selectedBone) {
        setAuthorTransform(null, transformSpace);
        if (canEditBone() && boneNode()) transform.attach(boneProxy);
        else transform.detach();
        if (triggerActive !== false) opts.markActive();
        return;
      }
      if (authorStage?.enabled()) return;
      transform.setMode("translate");
      const activeMode = opts.getActiveMode();
      const activeSide = opts.getActiveSide();
      const propTarget = resolvePropTarget();
      let target = null;
      if (opts.getClipEditable() && opts.getPlayingKind() !== "vrma") {
        if (activeMode === "ik") target = activeSide === "left" ? gizmos.ikLeft : gizmos.ikRight;
        else if (activeMode === "pole") target = activeSide === "left" ? gizmos.poleLeft : gizmos.poleRight;
        else if (activeMode === "look") target = gizmos.look;
      }
      if (activeMode === "prop" && propTarget !== "none") target = gizmos.prop;
      if (target && target.visible) transform.attach(target);
      else transform.detach();
      if (triggerActive !== false) opts.markActive();
    }

    function handleTransformDrag() {
      const vrm = opts.getVrm();
      if (!vrm || !C.vrmIk) return;
      const activeMode = opts.getActiveMode();
      const activeSide = opts.getActiveSide();
      const activePropId = opts.getActivePropId();
      const armChains = opts.getArmChains();
      const framing = opts.getFraming();
      if (activeMode === "ik") {
        const mesh = activeSide === "left" ? gizmos.ikLeft : gizmos.ikRight;
        const chain = armChains[activeSide];
        if (!chain) return;
        const local = C.vrmIk.worldToChestLocal([mesh.position.x, mesh.position.y, mesh.position.z], chain)
          .map(v => Number(clamp(v, -1.35, 1.35).toFixed(3)));
        opts.onGizmoDrag?.({ kind: "ik", side: activeSide, value: local });
      } else if (activeMode === "pole") {
        const mesh = activeSide === "left" ? gizmos.poleLeft : gizmos.poleRight;
        const elbow = opts.boneWorld(activeSide + "LowerArm") || [0, 1.1, 0];
        const dx = mesh.position.x - elbow[0], dy = mesh.position.y - elbow[1], dz = mesh.position.z - elbow[2];
        const l = Math.hypot(dx, dy, dz) || 1;
        opts.onGizmoDrag?.({ kind: "pole", side: activeSide, value: [Number((dx / l).toFixed(3)), Number((dy / l).toFixed(3)), Number((dz / l).toFixed(3))] });
      } else if (activeMode === "look") {
        const headW = opts.boneWorld("head") || [framing.centerX, framing.headY, framing.headZ];
        const dx = gizmos.look.position.x - headW[0];
        const dy = gizmos.look.position.y - headW[1];
        const dz = Math.max(0.05, gizmos.look.position.z - headW[2]);
        const yaw_deg = Math.round(clamp(Math.atan2(dx, dz) / DEG, -45, 45));
        const pitch_deg = Math.round(clamp(-Math.atan2(dy, Math.hypot(dx, dz)) / DEG, -30, 30));
        opts.onGizmoDrag?.({ kind: "look", value: { yaw_deg, pitch_deg } });
      } else if (activeMode === "prop") {
        const propTarget = resolvePropTarget();
        if (propTarget === "none") return;
        const calibration = opts.getCalibration();
        const cur = calibration?.props?.[propTarget]?.offset || [0, 0, 0];
        const anchorNow = opts.getProps()?.getPropAnchorWorld?.(opts.getRuntime()?.THREE, propTarget, propTarget === "smartphone" ? "grip" : "screen");
        if (!anchorNow) return;
        const nextOff = [
          Number(clamp((cur[0] || 0) + (gizmos.prop.position.x - anchorNow.x), -0.5, 0.5).toFixed(3)),
          Number(clamp((cur[1] || 0) + (gizmos.prop.position.y - anchorNow.y), -0.5, 0.5).toFixed(3)),
          Number(clamp((cur[2] || 0) + (gizmos.prop.position.z - anchorNow.z), -0.5, 0.5).toFixed(3))
        ];
        opts.onGizmoDrag?.({ kind: "prop", propId: propTarget, offset: nextOff });
      }
    }

    function init(ctx) {
      const { THREE, TransformControls, scene, camera, canvas, disposables } = ctx;
      boundCanvas = canvas;
      boundCamera = camera;
      getOrbit = ctx.getOrbit;

      transform = new TransformControls(camera, canvas);
      transform.setMode("translate");
      transform.setSize(0.68);
      transform.addEventListener("dragging-changed", ev => {
        const d = !!ev.value;
        if (!d) gizmoDragging = false;
        const orbit = getOrbit();
        if (orbit) orbit.enabled = !d;
        authorStage?.drag(d);
        opts.onGizmoDragState?.(d);
        if (d) {
          syncGizmoPositions();
          gizmoDragging = true;
          if (transform.object) transform._positionStart?.copy?.(transform.object.position);
        }
        if (!d) syncGizmoAttachment(false);
        opts.requestRender();
      });
      transform.addEventListener("objectChange", () => {
        if (!gizmoDragging) return;
        if (selectedBone) handleBoneDrag();
        else if (authorStage?.enabled()) opts.onGizmoDrag?.({ kind: "v2" });
        else handleTransformDrag();
        opts.requestRender();
      });
      transform.addEventListener("change", () => {
        if (gizmoDragging || opts.isInLoop() || !transform?.object) return;
        opts.requestRender();
      });
      // r169+ TransformControls.getHelper().
      tcRoot = typeof transform.getHelper === "function" ? transform.getHelper() : transform;
      scene.add(tcRoot);

      gizmos.group = new THREE.Group();
      gizmos.group.name = "ws-rig-studio-gizmos";
      gizmos.ikLeft = buildGizmoMesh(THREE, disposables, 0.026, MODE_COLORS.ikLeft, "sphere");
      gizmos.ikLeft.userData = { gizmo: "ik", side: "left" };
      gizmos.ikRight = buildGizmoMesh(THREE, disposables, 0.026, MODE_COLORS.ikRight, "sphere");
      gizmos.ikRight.userData = { gizmo: "ik", side: "right" };
      gizmos.poleLeft = buildGizmoMesh(THREE, disposables, 0.024, MODE_COLORS.pole, "octa");
      gizmos.poleLeft.userData = { gizmo: "pole", side: "left" };
      gizmos.poleRight = buildGizmoMesh(THREE, disposables, 0.024, MODE_COLORS.pole, "octa");
      gizmos.poleRight.userData = { gizmo: "pole", side: "right" };
      gizmos.look = buildGizmoMesh(THREE, disposables, 0.024, MODE_COLORS.look, "sphere");
      gizmos.look.userData = { gizmo: "look" };
      gizmos.prop = buildGizmoMesh(THREE, disposables, 0.026, MODE_COLORS.prop, "box");
      gizmos.prop.userData = { gizmo: "prop" };
      gizmos.group.add(gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop);
      gizmos.pickables = [gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop];
      boneContext = ctx;
      gizmos.raycaster = new THREE.Raycaster();
      gizmos.pointer = new THREE.Vector2();
      scene.add(gizmos.group);

      canvas.addEventListener("pointerdown", onCanvasPointerDown);
      canvas.addEventListener("pointermove", onCanvasPointerMove);
      canvas.addEventListener("pointerleave", onCanvasPointerLeave);
      syncGizmoAttachment();
    }

    function setAuthorGizmo(binding, target) {
      if (!gizmos.look || !transform) return;
      ensureAuthorStage();
      if (binding) selectedBone = null;
      if (!binding && selectedBone) { syncGizmoAttachment(false); return; }
      transform.setMode("translate");
      transform.setSpace(transformSpace);
      authorStage?.set(binding, target);
    }

    function dispose() {
      boundCanvas?.removeEventListener("pointerdown", onCanvasPointerDown);
      boundCanvas?.removeEventListener("pointermove", onCanvasPointerMove);
      boundCanvas?.removeEventListener("pointerleave", onCanvasPointerLeave);
      transform?.dispose?.();
    }

    return {
      init,
      syncGizmoPositions,
      syncGizmoAttachment,
      setAuthorGizmo,
      selectAuthorBone,
      getSelectedAuthorBone: () => selectedBone,
      setAuthorBoneEditable(flag) {
        if (boneEditable === !!flag) return;
        boneEditable = !!flag; syncGizmoAttachment(false); opts.requestRender();
      },
      setAuthorTransform,
      setJointDotsVisible(flag) {
        if (jointDotsVisible === !!flag) return;
        jointDotsVisible = !!flag; syncGizmoPositions(); opts.requestRender();
      },
      isJointDotsVisible: () => jointDotsVisible,
      getHumanoidPose: () => ensureAuthorStage()?.humanoidPose() || {},
      getAuthorHipsPosition: () => ensureAuthorStage()?.hipsPosition(),
      getAuthorBoneEdit: () => selectedBone ? ensureAuthorStage()?.boneEdit(selectedBone, transform?.mode === "translate") : undefined,
      getAuthorBasis: binding => authorStage?.basis(binding),
      getAuthorEdit: () => authorStage?.edit(),
      isDragging: () => gizmoDragging,
      isAuthoring: () => !!authorStage?.enabled(),
      getAttachedGizmo: () => transform?.object?.userData?.gizmo || null,
      getGroup: () => gizmos.group,
      getTcRoot: () => tcRoot,
      dispose
    };
  }

  Object.assign(C, { rigStudioStageGizmos: { createController } });
})(window.WsCompanion);
