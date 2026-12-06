(function (C) {
  "use strict";

  // Standalone Control-Rig Studio gizmo & TransformControls controller.
  // Loaded before dashboard-companion-rig-studio-stage.js, which owns the
  // Three.js scene, VRM/VRMA lifecycle, camera/orbit, and render loop.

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
    let helpersVisible = true, pickThroughPress = false, poleEffector = null;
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
    // Direct manipulation: limb handles (TS layer, null = not built yet, undefined = unsupported THREE)
    // and camera-plane drags of the attached object while translate TransformControls stay hidden.
    let limbView = null, limbDriven = false, directPress = null, heldAxis = null, axesShown = false;

    function ensureAuthorStage() {
      if (!gizmos.look || !transform) return;
      authorStage ||= C.createStudioStageAuthoring?.({
        mesh: gizmos.look, poleMesh: gizmos.authorPole, poleTether: syncPoleTether,
        transform, getFrame: () => opts.getClipPreview()?.authorFrame(),
        asset: () => opts.getAuthorAsset(), active: opts.markActive,
        humanoid: () => opts.getVrm()?.humanoid,
        vrm0: () => String(opts.getVrm()?.meta?.metaVersion) === "0",
        hipsWorld: () => opts.boneWorld("hips") || undefined
      });
      return authorStage;
    }

    function ensureLimbView() {
      if (limbView !== null || !boneContext) return limbView;
      const make = ensureAuthorStage()?.limbViewport;
      if (!make) return null;
      limbView = make({ THREE: boneContext.THREE, group: gizmos.group, disposables: boneContext.disposables,
        limbs: () => C._rigStudio?.author?.limbs, requestRender: opts.requestRender,
        visible: () => helpersVisible && !limbDriven && canEditBone() && !authorStage?.enabled(),
        host: () => boundCanvas?.closest?.("#vp") || boundCanvas?.parentElement }) || undefined;
      syncHelpers();
      return limbView;
    }

    // Extension handle: the cue pole handle sits beyond the pole along pole - elbow (stage.ts poleExtension).
    function extendPole(pole) {
      const m = /^(hand|foot)_([lr])$/.exec(poleEffector || "");
      if (!m || !authorStage?.poleExtension) return;
      const side = m[2] === "l" ? "left" : "right";
      const pts = (m[1] === "hand" ? ["UpperArm", "LowerArm", "Hand"] : ["UpperLeg", "LowerLeg", "Foot"])
        .map(name => opts.boneWorld(side + name)?.slice());
      if (pts.every(Boolean)) gizmos.authorPole.position.fromArray(authorStage.poleExtension(pole, pts[1], pts[0], pts[2]));
    }

    function syncPoleTether(pole, effector) {
      if (arguments.length) {
        poleEffector = pole ? effector : null;
        if (pole) extendPole(pole);
      }
      const joint = poleEffector && /^(hand|foot)_[lr]$/.test(poleEffector) && opts.boneWorld((poleEffector.endsWith("_l") ? "left" : "right")
        + (poleEffector.startsWith("hand") ? "LowerArm" : "LowerLeg"));
      if (!joint || !gizmos.authorPole.visible) {
        if (gizmos.tether) gizmos.tether.visible = false;
        return;
      }
      const { THREE, disposables } = boneContext;
      if (!gizmos.tether) {
        const geo = new THREE.BufferGeometry();
        const mat = new THREE.LineDashedMaterial({ color: MODE_COLORS.pole, transparent: true,
          opacity: 0.6, depthTest: false, dashSize: 0.025, gapSize: 0.015 });
        disposables.push(geo, mat);
        gizmos.tether = new THREE.Line(geo, mat);
        gizmos.tether.renderOrder = 18;
        gizmos.group.add(gizmos.tether);
      }
      gizmos.tether.geometry.setFromPoints([new THREE.Vector3().fromArray(joint), gizmos.authorPole.position]);
      gizmos.tether.computeLineDistances();
      gizmos.tether.visible = true;
    }

    // Translate TC is replaced by direct drag when the limb layer exists; T (axes) brings it back.
    function tcDecluttered() { return !!limbView && !axesShown && transform?.mode === "translate"; }

    function syncHelpers() {
      if (gizmos.group) gizmos.group.visible = helpersVisible;
      const hide = tcDecluttered();
      if (tcRoot) tcRoot.visible = helpersVisible && !!transform?.object && !hide;
      if (!transform) return;
      transform.enabled = helpersVisible && altTransformPriorEnabled === null && !hide;
      if (hide && !gizmoDragging) transform.axis = null;
    }

    function focusSelection() {
      const obj = transform?.object || boneNode();
      if (!obj || !boneContext || !opts.onCameraPivot) return false;
      obj.updateWorldMatrix?.(true, false);
      const p = obj.getWorldPosition(new boneContext.THREE.Vector3());
      opts.onCameraPivot([p.x, p.y, p.z], "focus");
      return true;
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
      syncHelpers();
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
      syncGizmoAttachment();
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
      authorPole: null,
      tether: null,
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
        if (helpersVisible && ev.button === 0 && !gizmoDragging && !directPress && beginDirectPress(ev)) return;
        if (helpersVisible && ev.button === 0 && !gizmoDragging && transform?.object) {
          const hit = pickHandle(ev);
          if (hit && hit.object !== transform.object) {
            pickThroughPress = true;
            enterAltInputGuard();
          }
        }
      }
    }

    // Capture-phase press: limb handles first, then (translate TC hidden) classic handles. TC keeps
    // priority whenever it is enabled and hovering an axis.
    function beginDirectPress(ev) {
      if (!limbView || ev.ctrlKey || ev.metaKey || transform?.enabled && transform.axis ||
          !gizmos.raycaster || !boundCamera || !setNdcFromClient(ev.clientX, ev.clientY)) return false;
      const limb = limbView.pick(gizmos.raycaster), hit = limb || !tcDecluttered() ? null : pickHandle(ev);
      if (!limb && !hit) return false;
      directPress = { x: ev.clientX, y: ev.clientY, lx: ev.clientX, ly: ev.clientY, pointerId: ev.pointerId, limb,
        hit: hit?.object || null, ray: limbView.ray(gizmos.raycaster), started: false, object: null, session: null, start: null };
      if (limb) limbView.press(limb, gizmos.raycaster, boundCamera);
      enterAltInputGuard();
      try { boundCanvas.setPointerCapture?.(ev.pointerId); } catch (_) {}
      return true;
    }

    // The object a direct press may translate: the attached handle, or the hips proxy via its marker.
    function directTarget(hit) {
      if (!hit || !transform?.object || !tcDecluttered()) return null;
      if (hit === transform.object) return hit;
      return transform.object === boneProxy && hit === boneMarkers.get(selectedBone) ? boneProxy : null;
    }

    function directMove(ev) {
      const p = directPress;
      if (!p || ev && p.pointerId !== undefined && ev.pointerId !== undefined && ev.pointerId !== p.pointerId) return false;
      if (ev) { p.lx = ev.clientX; p.ly = ev.clientY; }
      if (!setNdcFromClient(p.lx, p.ly)) return true;
      const moved = Math.hypot(p.lx - p.x, p.ly - p.y), lock = limbView.lock(heldAxis?.key, !!heldAxis?.shift);
      if (p.limb) { limbView.drag(gizmos.raycaster, lock, moved); p.started = limbView.dragging(); return true; }
      if (!p.started) {
        if (moved < 3) return true;
        p.started = true;
        p.object = directTarget(p.hit);
        if (!p.object) return true;
        onTcDragState(true);
        p.start = p.object.position.toArray();
        p.session = limbView.beginObject(p.start, p.ray, limbView.forward(boundCamera));
      }
      if (!p.object) return true;
      p.object.position.fromArray(limbView.objectTo(p.session, limbView.ray(gizmos.raycaster), lock));
      p.object.updateMatrixWorld?.(true);
      onTcObjectChange();
      limbView.setStatus("object", lock);
      return true;
    }

    // Pointer up commits; Esc, pointercancel and blur cancel (limb transaction end(false) / restore).
    function directEnd(commit) {
      const p = directPress;
      if (!p) return;
      directPress = null;
      try { boundCanvas?.releasePointerCapture?.(p.pointerId); } catch (_) {}
      if (p.limb) limbView.release(commit);
      else if (p.object) {
        if (!commit) { p.object.position.fromArray(p.start); p.object.updateMatrixWorld?.(true); onTcObjectChange(); }
        limbView.setStatus(null);
        onTcDragState(false, commit);
      }
      restoreAltInputGuard();
      if (p.limb && p.started) syncGizmoPositions();
      opts.requestRender();
    }

    function onDocKey(ev) {
      const down = ev.type === "keydown", axis = /^Key([XYZ])$/.exec(ev.code || "")?.[1];
      if (axis) {
        if (ev.target?.closest?.("input, textarea, select, [contenteditable]")) return;
        if (down) heldAxis = { key: axis.toLowerCase(), shift: !!ev.shiftKey };
        else if (heldAxis?.key === axis.toLowerCase()) heldAxis = null;
      } else if (/^Shift/.test(ev.code || "") && heldAxis) heldAxis.shift = down;
      else if (down && ev.code === "Escape" && directPress?.started) {
        ev.preventDefault(); ev.stopImmediatePropagation?.(); directEnd(false); return;
      } else return;
      if (directPress?.started) { ev.preventDefault(); directMove(null); }
    }

    function onWindowBlur() { heldAxis = null; directEnd(false); }

    function onDocPointerEnd(ev) {
      directEnd(ev?.type !== "pointercancel");
      restoreAltInputGuard();
      pickThroughPress = false;
      if (altPivotPress && (ev?.pointerId === undefined || altPivotPress.pointerId === undefined || ev.pointerId === altPivotPress.pointerId)) {
        altPivotPress = null;
      }
    }

    function onCanvasPointerMove(ev) {
      if (altPivotPress && ev && (ev.pointerId === undefined || altPivotPress.pointerId === undefined || ev.pointerId === altPivotPress.pointerId)) {
        if (Math.hypot(ev.clientX - altPivotPress.x, ev.clientY - altPivotPress.y) >= 5) altPivotPress.moved = true;
      }
      if (!ev?.altKey && !altPivotPress && !pickThroughPress && !directPress) restoreAltInputGuard();
      if (directPress && directMove(ev)) return;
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

    function isAuthorHit(hit) {
      return !!(authorStage?.enabled() && (hit.object === gizmos.look || hit.object === gizmos.authorPole));
    }

    function pickPreferredHit(hits) {
      if (!hits.length) return null;
      if (hits[0].object?.userData?.gizmo === "bone") {
        const author = hits.find(isAuthorHit);
        if (author) return author;
      }
      return hits[0];
    }

    function pickHandle(ev) {
      if (!helpersVisible || !gizmos.raycaster || !setNdcFromClient(ev.clientX, ev.clientY)) return null;
      const visible = gizmos.pickables.filter(m => m.visible);
      for (const mesh of visible) mesh.updateMatrixWorld(true);
      return pickPreferredHit(gizmos.raycaster.intersectObjects(visible, false));
    }

    function onCanvasPointerDown(ev) {
      if (!helpersVisible || !gizmos.raycaster || !boundCamera || !boundCanvas || gizmoDragging || ev.button !== 0) return;
      if (ev.altKey) {
        if (!ev.ctrlKey && !ev.metaKey) {
          enterAltInputGuard();
          altPivotPress = { x: ev.clientX, y: ev.clientY, pointerId: ev.pointerId, moved: false };
        }
        return;
      }
      altPivotPress = null;
      if (directPress?.limb) return;
      if (!pickThroughPress && !directPress) restoreAltInputGuard();
      if (transform?.axis && !pickThroughPress && !directPress) return;
      const chosen = pickHandle(ev);
      if (!chosen) return;
      if (isAuthorHit(chosen)) {
        selectedBone = null;
        const slot = chosen.object === gizmos.authorPole ? "pole" : "target";
        opts.onGizmoSelect?.({ kind: "cue", slot });
        opts.requestRender();
        return;
      }
      const meta = chosen.object.userData;
      if (meta.gizmo === "bone") {
        if (canEditBone() && selectAuthorBone(meta.bone)) opts.onGizmoSelect?.({ kind: "bone", bone: meta.bone });
        return;
      }
      if (meta.gizmo === "prop" && resolvePropTarget() !== "none") {
        selectedBone = null;
        syncGizmoAttachment();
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
      if (gizmoDragging) transform.pointerUp({ button: 0 });
      altPivotPress = null;
      restoreAltInputGuard();
    }

    function resolvePropTarget() {
      const calProp = opts.getCalibrationPropId?.();
      return calProp === "smartphone" || calProp === "laptop" ? calProp : "none";
    }

    function syncGizmoPositions() {
      syncBonePositions();
      // Poses evaluated inside the render loop (playback, simulator frame driver) hide the limb layer
      // so its full FK sample never runs per frame; an idle pose change re-samples it once.
      limbDriven = !!opts.isInLoop?.();
      if (!limbView?.dragging?.()) ensureLimbView()?.sync();
      if (selectedBone) {
        for (const mesh of [gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop]) {
          if (mesh) mesh.visible = false;
        }
        return;
      }
      if (authorStage?.enabled()) { syncPoleTether(); return; }
      C.rigStudioPreview.syncLegacyGizmoPositions({
        gizmos,
        vrm: opts.getVrm(),
        calibrationPropId: resolvePropTarget(),
        props: opts.getProps(),
        runtime: opts.getRuntime()
      });
    }

    function syncGizmoAttachment(triggerActive = true) {
      if (!transform) return;
      syncGizmoPositions();
      if (selectedBone) {
        setAuthorTransform(null, transformSpace);
        if (canEditBone() && boneNode()) transform.attach(boneProxy);
        else transform.detach();
        syncHelpers();
        if (triggerActive !== false) opts.markActive();
        return;
      }
      if (authorStage?.enabled()) { syncHelpers(); return; }
      transform.setMode("translate");
      const target = resolvePropTarget() !== "none" ? gizmos.prop : null;
      if (target && target.visible) transform.attach(target);
      else transform.detach();
      syncHelpers();
      if (triggerActive !== false) opts.markActive();
    }

    function handleTransformDrag() {
      const vrm = opts.getVrm();
      if (!vrm) return;
      const propTarget = resolvePropTarget();
      if (propTarget !== "none") {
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

    function onTcDragState(d, commit = true) {
      if (!d) gizmoDragging = false;
      const orbit = getOrbit();
      if (orbit) orbit.enabled = !d;
      authorStage?.drag(d);
      opts.onGizmoDragState?.(d, commit);
      if (d) {
        syncGizmoPositions();
        gizmoDragging = true;
        if (transform.object) transform._positionStart?.copy?.(transform.object.position);
      }
      if (!d) syncGizmoAttachment(false);
      opts.requestRender();
    }

    function onTcObjectChange() {
      if (!gizmoDragging) return;
      if (selectedBone) handleBoneDrag();
      else if (authorStage?.enabled()) opts.onGizmoDrag?.({ kind: "v2" });
      else handleTransformDrag();
      syncPoleTether();
      opts.requestRender();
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
      transform.addEventListener("dragging-changed", ev => onTcDragState(!!ev.value));
      transform.addEventListener("objectChange", onTcObjectChange);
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
      gizmos.authorPole = buildGizmoMesh(THREE, disposables, 0.024, MODE_COLORS.pole, "octa");
      gizmos.authorPole.userData = { gizmo: "cue", slot: "pole" };
      gizmos.authorPole.visible = false;
      gizmos.prop = buildGizmoMesh(THREE, disposables, 0.026, MODE_COLORS.prop, "box");
      gizmos.prop.userData = { gizmo: "prop" };
      gizmos.group.add(gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop, gizmos.authorPole);
      gizmos.pickables = [gizmos.ikLeft, gizmos.ikRight, gizmos.poleLeft, gizmos.poleRight, gizmos.look, gizmos.prop, gizmos.authorPole];
      boneContext = ctx;
      gizmos.raycaster = new THREE.Raycaster();
      gizmos.pointer = new THREE.Vector2();
      scene.add(gizmos.group);

      listenCanvas(canvas, true);
      boundDoc?.addEventListener?.("pointerdown", onDocPointerDownCapture, true);
      boundDoc?.addEventListener?.("pointerup", onDocPointerEnd);
      boundDoc?.addEventListener?.("pointercancel", onDocPointerEnd);
      boundDoc?.addEventListener?.("keydown", onDocKey, true);
      boundDoc?.addEventListener?.("keyup", onDocKey, true);
      boundDoc?.defaultView?.addEventListener?.("blur", onWindowBlur);
      syncGizmoAttachment();
    }

    function setAuthorGizmo(binding, target, view) {
      if (!gizmos.look || !transform) return;
      ensureAuthorStage();
      if (binding) selectedBone = null;
      if (!binding && selectedBone) { syncGizmoAttachment(false); return; }
      authorStage?.set(binding, target, view);
      syncHelpers();
    }

    function screenPoint(object) {
      return object ? projectPoint(object.getWorldPosition(object.position.clone())) : null;
    }

    function projectPoint(world) {
      if (!world || !boundCamera || !boundCanvas) return null;
      const point = world.project(boundCamera);
      const rect = boundCanvas.getBoundingClientRect();
      return { x: rect.left + (point.x + 1) * rect.width / 2,
        y: rect.top + (1 - point.y) * rect.height / 2 };
    }

    function listenCanvas(element, on) {
      const method = on ? "addEventListener" : "removeEventListener";
      for (const [type, fn] of [
        ["pointerdown", onCanvasPointerDown], ["pointermove", onCanvasPointerMove],
        ["pointerleave", onCanvasPointerLeave], ["pointerup", onCanvasPointerUp],
        ["pointercancel", onCanvasPointerCancel]
      ]) element?.[method](type, fn);
    }

    function setViewport(camera, element) {
      if (!transform || gizmoDragging || element === boundCanvas && camera === boundCamera) return;
      restoreAltInputGuard();
      listenCanvas(boundCanvas, false);
      transform.disconnect();
      boundCamera = camera; boundCanvas = element;
      transform.camera = camera;
      transform.connect(element);
      transform.axis = null;
      listenCanvas(element, true);
    }

    function dispose() {
      altPivotPress = null;
      restoreAltInputGuard();
      listenCanvas(boundCanvas, false);
      boundDoc?.removeEventListener?.("pointerdown", onDocPointerDownCapture, true);
      boundDoc?.removeEventListener?.("pointerup", onDocPointerEnd);
      boundDoc?.removeEventListener?.("pointercancel", onDocPointerEnd);
      boundDoc?.removeEventListener?.("keydown", onDocKey, true);
      boundDoc?.removeEventListener?.("keyup", onDocKey, true);
      boundDoc?.defaultView?.removeEventListener?.("blur", onWindowBlur);
      directEnd(false);
      limbView?.dispose?.();
      boundDoc = null;
      boundCanvas = null;
      boundCamera = null;
      transform?.dispose?.();
    }

    return {
      init,
      setViewport,
      // heightPx: CSS height of the pane about to render; limb handles stay screen-constant per pane.
      setRenderCamera(camera, heightPx) {
        if (transform) transform.camera = camera;
        tcRoot?.updateMatrixWorld(true);
        limbView?.setRenderCamera(camera, heightPx || boundCanvas?.clientHeight || 1);
      },
      syncGizmoPositions,
      syncGizmoAttachment,
      setAuthorGizmo,
      setHelpersVisible(on) {
        restoreAltInputGuard(); pickThroughPress = false;
        helpersVisible = !!on; syncHelpers(); opts.requestRender();
      },
      isHelpersVisible: () => helpersVisible,
      focusSelection,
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
      authorMethods: () => ({
        getAuthorBasis: binding => authorStage?.basis(binding),
        getAuthorEdit: () => authorStage?.edit(),
        getAuthorLimbContext: () => ensureAuthorStage()?.limbContext(),
        // T: show the translate TransformControls axes that direct drag otherwise replaces.
        setTransformAxesVisible(on) { axesShown = !!on; syncHelpers(); opts.requestRender(); },
        isTransformAxesVisible: () => axesShown
      }),
      isDragging: () => gizmoDragging || !!limbView?.dragging?.(),
      isAuthoring: () => !!authorStage?.enabled(),
      getAttachedGizmo: () => transform?.object === gizmos.authorPole ? "pole"
        : authorStage?.enabled() && transform?.object === gizmos.look ? "target" : transform?.object?.userData?.gizmo || null,
      getDebugState: () => ({ targetScreen: screenPoint(gizmos.look), tetherVisible: helpersVisible && !!gizmos.tether?.visible, helpersVisible, poleHandle: { visible: helpersVisible && !!gizmos.authorPole?.visible }, tcMode: transform?.mode || null,
        transformAxes: { shown: axesShown, visible: !!tcRoot?.visible, enabled: !!transform?.enabled }, directDrag: !!limbView,
        limbHandles: limbView?.debug(p => projectPoint(new boneContext.THREE.Vector3().fromArray(p))) || null }),
      getGroup: () => gizmos.group,
      getTcRoot: () => tcRoot,
      dispose
    };
  }

  Object.assign(C, { rigStudioStageGizmos: { createController } });
})(window.WsCompanion);
