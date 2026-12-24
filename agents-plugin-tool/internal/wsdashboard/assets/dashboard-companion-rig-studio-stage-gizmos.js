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
    let authorStage = null;
    let helpersVisible = true, poleEffector = null;
    let boundCanvas = null;
    let boundCamera = null;
    let boundDoc = null;
    let getOrbit = () => null;
    let selectedBone = null, transformMode = null, transformSpace = "local", boneEditable = false;
    let boneProxy = null, parentRotation = null, boneVrm = null;
    const boneMarkers = new Map();
    let boneMaterial = null, selectedMaterial = null, boneContext = null;
    // Joint dots are an opt-in View overlay; the selected bone keeps its marker and gizmo.
    let jointDotsVisible = false;
    // Direct manipulation: limb handles (TS layer, null = not built yet, undefined = unsupported THREE)
    // and camera-plane drags of the attached object while translate TransformControls stay hidden.
    let limbView = null, limbDriven = false, axesShown = false;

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
      transform.enabled = helpersVisible && !inputCtrl.isAltTransformGuarded() && !hide;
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

    const inputCtrl = C.rigStudioStageGizmosInput.createInputController({
      opts,
      gizmos,
      boneMarkers,
      getTransform: () => transform,
      isGizmoDragging: () => gizmoDragging,
      getAuthorStage: () => authorStage,
      isHelpersVisible: () => helpersVisible,
      getBoundCanvas: () => boundCanvas,
      getBoundCamera: () => boundCamera,
      getOrbit: () => getOrbit?.(),
      getSelectedBone: () => selectedBone,
      clearSelectedBone: () => { selectedBone = null; },
      getBoneProxy: () => boneProxy,
      getBoneContext: () => boneContext,
      getLimbView: () => limbView,
      tcDecluttered,
      canEditBone,
      selectAuthorBone,
      syncBonePositions,
      syncGizmoPositions,
      syncGizmoAttachment,
      resolvePropTarget,
      onTcDragState,
      onTcObjectChange
    });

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

      inputCtrl.listenCanvas(canvas, true);
      inputCtrl.listenDoc(boundDoc, true);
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

    function setViewport(camera, element) {
      if (!transform || gizmoDragging || element === boundCanvas && camera === boundCamera) return;
      inputCtrl.restoreAltInputGuard();
      inputCtrl.listenCanvas(boundCanvas, false);
      transform.disconnect();
      boundCamera = camera; boundCanvas = element;
      transform.camera = camera;
      transform.connect(element);
      transform.axis = null;
      inputCtrl.listenCanvas(element, true);
    }

    function dispose() {
      inputCtrl.clearAltPivotPress();
      inputCtrl.restoreAltInputGuard();
      inputCtrl.listenCanvas(boundCanvas, false);
      inputCtrl.listenDoc(boundDoc, false);
      inputCtrl.directEnd(false);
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
        inputCtrl.restoreAltInputGuard(); inputCtrl.resetPickThrough();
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
