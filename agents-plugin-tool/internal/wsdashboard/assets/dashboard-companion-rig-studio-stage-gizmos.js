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
    let authorBinding = null;
    let authorStep = null;
    let boundCanvas = null;
    let boundCamera = null;
    let boundDoc = null;
    let altPivotPress = null;
    let altOrbitPriorEnabled = null;
    let altTransformPriorEnabled = null;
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
      authorBinding = null;
      authorStep = null;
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

    function isRenderableMesh(obj) {
      for (let cur = obj; cur; cur = cur.parent) {
        if (cur.visible === false || cur.isGridHelper || cur.isTransformControls ||
            cur.userData?.boneHitProxy || cur.userData?.studioHitProxy) return false;
      }
      const mats = Array.isArray(obj.material) ? obj.material : obj.material ? [obj.material] : [];
      return !mats.length || mats.some(m => m && m.visible !== false && m.opacity !== 0);
    }

    function refreshMeshBounds(mesh) {
      if (typeof mesh.computeBoundingBox === "function") mesh.computeBoundingBox();
      else mesh.geometry?.computeBoundingBox?.();
      if (typeof mesh.computeBoundingSphere === "function") mesh.computeBoundingSphere();
      else mesh.geometry?.computeBoundingSphere?.();
    }

    function setNdcFromClient(clientX, clientY) {
      const rect = boundCanvas.getBoundingClientRect();
      if (!rect.width || !rect.height) return false;
      gizmos.pointer.set(((clientX - rect.left) / rect.width) * 2 - 1, -((clientY - rect.top) / rect.height) * 2 + 1);
      boundCamera.updateMatrixWorld?.(true);
      gizmos.raycaster.setFromCamera(gizmos.pointer, boundCamera);
      return true;
    }

    function pickPivotWorld(clientX, clientY) {
      if (!gizmos.raycaster || !boundCamera || !boundCanvas || !setNdcFromClient(clientX, clientY)) return null;
      const vrm = opts.getVrm();
      vrm?.scene?.updateMatrixWorld?.(true);
      syncBonePositions();
      const jointMeshes = [];
      for (const marker of boneMarkers.values()) {
        if (!marker.visible) continue;
        marker.updateMatrixWorld?.(true);
        jointMeshes.push(marker);
      }
      if (jointMeshes.length) {
        const jointHits = gizmos.raycaster.intersectObjects(jointMeshes, false);
        if (jointHits.length) {
          const hitObj = jointHits[0].object;
          const node = hitObj?.userData?.bone && vrm?.humanoid?.getNormalizedBoneNode?.(hitObj.userData.bone);
          const Vec3 = boneContext?.THREE?.Vector3;
          const out = Vec3 ? new Vec3() : { x: 0, y: 0, z: 0, set(x, y, z) { this.x = x; this.y = y; this.z = z; } };
          if (node?.getWorldPosition) {
            node.updateWorldMatrix?.(true, false);
            node.getWorldPosition(out);
            return [out.x, out.y, out.z];
          }
          if (hitObj?.getWorldPosition) {
            hitObj.getWorldPosition(out);
            return [out.x, out.y, out.z];
          }
          if (hitObj?.position) return [hitObj.position.x, hitObj.position.y, hitObj.position.z];
        }
      }

      const propRoots = opts.getPivotProps?.() || opts.getProps?.()?.getPropObjects?.() || [];
      const propMeshes = [];
      const collectProp = child => {
        if (child.isMesh && isRenderableMesh(child)) { refreshMeshBounds(child); propMeshes.push(child); }
      };
      for (const root of propRoots) {
        if (!root) continue;
        root.updateMatrixWorld?.(true);
        if (typeof root.traverse === "function") root.traverse(collectProp);
        else collectProp(root);
      }
      if (propMeshes.length) {
        const propHits = gizmos.raycaster.intersectObjects(propMeshes, false);
        if (propHits.length && propHits[0].point) {
          const p = propHits[0].point;
          return [p.x, p.y, p.z];
        }
      }

      const vrmRoot = vrm?.scene;
      if (vrmRoot) {
        const vrmMeshes = [];
        const collectVrm = child => {
          if ((child.isSkinnedMesh || child.isMesh) && isRenderableMesh(child)) {
            refreshMeshBounds(child);
            vrmMeshes.push(child);
          }
        };
        if (typeof vrmRoot.traverse === "function") vrmRoot.traverse(collectVrm);
        else if (vrmRoot.children) {
          for (const c of vrmRoot.children) collectVrm(c);
        }
        if (vrmMeshes.length) {
          const vrmHits = gizmos.raycaster.intersectObjects(vrmMeshes, false);
          if (vrmHits.length && vrmHits[0].point) {
            const p = vrmHits[0].point;
            return [p.x, p.y, p.z];
          }
        }
      }
      return null;
    }

    function enterAltInputGuard() {
      if (gizmoDragging) return;
      if (transform && altTransformPriorEnabled === null) {
        altTransformPriorEnabled = transform.enabled;
        transform.enabled = false;
      }
      const orbit = getOrbit?.();
      if (orbit && altOrbitPriorEnabled === null) {
        altOrbitPriorEnabled = orbit.enabled;
        orbit.enabled = false;
      }
    }

    function restoreAltInputGuard() {
      if (altTransformPriorEnabled !== null) {
        if (transform && !gizmoDragging) transform.enabled = altTransformPriorEnabled;
        altTransformPriorEnabled = null;
      }
      if (altOrbitPriorEnabled !== null) {
        const orbit = getOrbit?.();
        if (orbit && !gizmoDragging) orbit.enabled = altOrbitPriorEnabled;
        altOrbitPriorEnabled = null;
      }
    }

    function onDocPointerDownCapture(ev) {
      if (!boundCanvas) return;
      const onCanvas = ev.target === boundCanvas || !!boundCanvas.contains?.(ev.target);
      if (!onCanvas) return;
      if (ev.altKey && ev.button === 0 && !ev.ctrlKey && !ev.metaKey && !gizmoDragging) {
        enterAltInputGuard();
      } else if (!ev.altKey) {
        restoreAltInputGuard();
      }
    }

    function onDocPointerEnd(ev) {
      restoreAltInputGuard();
      if (altPivotPress && (ev?.pointerId === undefined || altPivotPress.pointerId === undefined || ev.pointerId === altPivotPress.pointerId)) {
        altPivotPress = null;
      }
    }

    function onCanvasPointerMove(ev) {
      if (altPivotPress && ev && (ev.pointerId === undefined || altPivotPress.pointerId === undefined || ev.pointerId === altPivotPress.pointerId)) {
        if (Math.hypot(ev.clientX - altPivotPress.x, ev.clientY - altPivotPress.y) >= 5) altPivotPress.moved = true;
      }
      if (!ev?.altKey && !altPivotPress) restoreAltInputGuard();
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

    function isAuthorIkOrPoleHit(hit) {
      return !!(authorStage?.enabled() && hit.object === gizmos.look && Array.isArray(authorStep) && authorStep[0] === "ik");
    }

    function pickPreferredHit(hits, clipEditable, playingKind) {
      if (!hits.length) return null;
      if (hits[0].object?.userData?.gizmo === "bone") {
        const clipOk = clipEditable && playingKind !== "vrma";
        const ikOrPole = hits.find(h => {
          const g = h.object?.userData?.gizmo;
          return ((g === "ik" || g === "pole") && clipOk) || isAuthorIkOrPoleHit(h);
        });
        if (ikOrPole) return ikOrPole;
      }
      return hits[0];
    }

    function onCanvasPointerDown(ev) {
      if (!gizmos.raycaster || !boundCamera || !boundCanvas || gizmoDragging || ev.button !== 0) return;
      if (ev.altKey) {
        if (!ev.ctrlKey && !ev.metaKey) {
          enterAltInputGuard();
          altPivotPress = { x: ev.clientX, y: ev.clientY, pointerId: ev.pointerId, moved: false };
        }
        return;
      }
      altPivotPress = null;
      restoreAltInputGuard();
      if (transform?.axis) return;
      if (!setNdcFromClient(ev.clientX, ev.clientY)) return;
      const visible = gizmos.pickables.filter(m => m.visible);
      const hits = gizmos.raycaster.intersectObjects(visible, false);
      const clipEditable = opts.getClipEditable();
      const playingKind = opts.getPlayingKind();
      const chosen = pickPreferredHit(hits, clipEditable, playingKind);
      if (!chosen) return;
      if (authorStage?.enabled() && chosen.object === gizmos.look) {
        selectedBone = null;
        if (authorBinding?.mode !== "readonly") transform?.attach?.(gizmos.look);
        else transform?.detach?.();
        opts.requestRender();
        return;
      }
      const meta = chosen.object.userData;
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

    function onCanvasPointerUp(ev) {
      restoreAltInputGuard();
      const press = altPivotPress;
      if (!press) return;
      if (ev.pointerId !== undefined && press.pointerId !== undefined && ev.pointerId !== press.pointerId) return;
      altPivotPress = null;
      if (typeof ev.button === "number" && ev.button !== 0) return;
      if (press.moved || Math.hypot(ev.clientX - press.x, ev.clientY - press.y) >= 5) return;
      const pivot = pickPivotWorld(ev.clientX, ev.clientY);
      if (pivot) opts.onCameraPivot?.(pivot);
    }

    function onCanvasPointerCancel() {
      altPivotPress = null;
      restoreAltInputGuard();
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
      boundDoc = canvas.ownerDocument || null;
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
      canvas.addEventListener("pointerup", onCanvasPointerUp);
      canvas.addEventListener("pointercancel", onCanvasPointerCancel);
      boundDoc?.addEventListener?.("pointerdown", onDocPointerDownCapture, true);
      boundDoc?.addEventListener?.("pointerup", onDocPointerEnd);
      boundDoc?.addEventListener?.("pointercancel", onDocPointerEnd);
      syncGizmoAttachment();
    }

    function setAuthorGizmo(binding, target) {
      if (!gizmos.look || !transform) return;
      ensureAuthorStage();
      authorBinding = binding || null;
      authorStep = target || null;
      if (binding) selectedBone = null;
      if (!binding && selectedBone) { syncGizmoAttachment(false); return; }
      transform.setMode("translate");
      transform.setSpace(transformSpace);
      authorStage?.set(binding, target);
    }

    function dispose() {
      altPivotPress = null;
      restoreAltInputGuard();
      boundCanvas?.removeEventListener("pointerdown", onCanvasPointerDown);
      boundCanvas?.removeEventListener("pointermove", onCanvasPointerMove);
      boundCanvas?.removeEventListener("pointerleave", onCanvasPointerLeave);
      boundCanvas?.removeEventListener("pointerup", onCanvasPointerUp);
      boundCanvas?.removeEventListener("pointercancel", onCanvasPointerCancel);
      boundDoc?.removeEventListener?.("pointerdown", onDocPointerDownCapture, true);
      boundDoc?.removeEventListener?.("pointerup", onDocPointerEnd);
      boundDoc?.removeEventListener?.("pointercancel", onDocPointerEnd);
      boundDoc = null;
      boundCanvas = null;
      boundCamera = null;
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
