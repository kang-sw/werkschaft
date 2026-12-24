(function (C) {
  "use strict";

  // Standalone Control-Rig Studio gizmo input, raycast/picking, Alt input guard,
  // direct-drag, and pointer/keyboard routing controller.
  // Loaded before dashboard-companion-rig-studio-stage-gizmos.js.

  function createInputController(ctx) {
    const {
      opts,
      gizmos,
      boneMarkers,
      getTransform,
      isGizmoDragging,
      getAuthorStage,
      isHelpersVisible,
      getBoundCanvas,
      getBoundCamera,
      getOrbit,
      getSelectedBone,
      clearSelectedBone,
      getBoneProxy,
      getBoneContext,
      getLimbView,
      tcDecluttered,
      canEditBone,
      selectAuthorBone,
      syncBonePositions,
      syncGizmoPositions,
      syncGizmoAttachment,
      resolvePropTarget,
      onTcDragState,
      onTcObjectChange
    } = ctx;

    let lastHoverAxis = null;
    let pickThroughPress = false;
    let altPivotPress = null;
    let altOrbitPriorEnabled = null;
    let altTransformPriorEnabled = null;
    let directPress = null;
    let heldAxis = null;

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
      const boundCanvas = getBoundCanvas();
      const boundCamera = getBoundCamera();
      const rect = boundCanvas.getBoundingClientRect();
      if (!rect.width || !rect.height) return false;
      gizmos.pointer.set(((clientX - rect.left) / rect.width) * 2 - 1, -((clientY - rect.top) / rect.height) * 2 + 1);
      boundCamera.updateMatrixWorld?.(true);
      gizmos.raycaster.setFromCamera(gizmos.pointer, boundCamera);
      return true;
    }

    function pickPivotWorld(clientX, clientY) {
      const boundCamera = getBoundCamera();
      const boundCanvas = getBoundCanvas();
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
          const Vec3 = getBoneContext()?.THREE?.Vector3;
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
      if (isGizmoDragging()) return;
      const transform = getTransform();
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
      const gizmoDragging = isGizmoDragging();
      const transform = getTransform();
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
      const boundCanvas = getBoundCanvas();
      if (!boundCanvas) return;
      const onCanvas = ev.target === boundCanvas || !!boundCanvas.contains?.(ev.target);
      if (!onCanvas) return;
      const gizmoDragging = isGizmoDragging();
      const helpersVisible = isHelpersVisible();
      const transform = getTransform();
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
      const limbView = getLimbView();
      const transform = getTransform();
      const boundCamera = getBoundCamera();
      const boundCanvas = getBoundCanvas();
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
      const transform = getTransform();
      if (!hit || !transform?.object || !tcDecluttered()) return null;
      if (hit === transform.object) return hit;
      const boneProxy = getBoneProxy();
      return transform.object === boneProxy && hit === boneMarkers.get(getSelectedBone()) ? boneProxy : null;
    }

    function directMove(ev) {
      const p = directPress;
      if (!p || ev && p.pointerId !== undefined && ev.pointerId !== undefined && ev.pointerId !== p.pointerId) return false;
      if (ev) { p.lx = ev.clientX; p.ly = ev.clientY; }
      if (!setNdcFromClient(p.lx, p.ly)) return true;
      const limbView = getLimbView();
      const moved = Math.hypot(p.lx - p.x, p.ly - p.y), lock = limbView.lock(heldAxis?.key, !!heldAxis?.shift);
      if (p.limb) { limbView.drag(gizmos.raycaster, lock, moved); p.started = limbView.dragging(); return true; }
      if (!p.started) {
        if (moved < 3) return true;
        p.started = true;
        p.object = directTarget(p.hit);
        if (!p.object) return true;
        onTcDragState(true);
        p.start = p.object.position.toArray();
        p.session = limbView.beginObject(p.start, p.ray, limbView.forward(getBoundCamera()));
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
      try { getBoundCanvas()?.releasePointerCapture?.(p.pointerId); } catch (_) {}
      const limbView = getLimbView();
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
      const transform = getTransform();
      if (!transform || !transform.object || isGizmoDragging() || opts.isPlaying()) return;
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
      return !!(getAuthorStage()?.enabled() && (hit.object === gizmos.look || hit.object === gizmos.authorPole));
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
      if (!isHelpersVisible() || !gizmos.raycaster || !setNdcFromClient(ev.clientX, ev.clientY)) return null;
      const visible = gizmos.pickables.filter(m => m.visible);
      for (const mesh of visible) mesh.updateMatrixWorld(true);
      return pickPreferredHit(gizmos.raycaster.intersectObjects(visible, false));
    }

    function onCanvasPointerDown(ev) {
      if (!isHelpersVisible() || !gizmos.raycaster || !getBoundCamera() || !getBoundCanvas() || isGizmoDragging() || ev.button !== 0) return;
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
      if (getTransform()?.axis && !pickThroughPress && !directPress) return;
      const chosen = pickHandle(ev);
      if (!chosen) return;
      if (isAuthorHit(chosen)) {
        clearSelectedBone();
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
        clearSelectedBone();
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
      if (isGizmoDragging()) getTransform().pointerUp({ button: 0 });
      altPivotPress = null;
      restoreAltInputGuard();
    }

    function listenCanvas(element, on) {
      const method = on ? "addEventListener" : "removeEventListener";
      for (const [type, fn] of [
        ["pointerdown", onCanvasPointerDown], ["pointermove", onCanvasPointerMove],
        ["pointerleave", onCanvasPointerLeave], ["pointerup", onCanvasPointerUp],
        ["pointercancel", onCanvasPointerCancel]
      ]) element?.[method](type, fn);
    }

    function listenDoc(doc, on) {
      const method = on ? "addEventListener" : "removeEventListener";
      doc?.[method]?.("pointerdown", onDocPointerDownCapture, true);
      doc?.[method]?.("pointerup", onDocPointerEnd);
      doc?.[method]?.("pointercancel", onDocPointerEnd);
      doc?.[method]?.("keydown", onDocKey, true);
      doc?.[method]?.("keyup", onDocKey, true);
      doc?.defaultView?.[method]?.("blur", onWindowBlur);
    }

    return {
      isAltTransformGuarded: () => altTransformPriorEnabled !== null,
      restoreAltInputGuard,
      resetPickThrough: () => { pickThroughPress = false; },
      clearAltPivotPress: () => { altPivotPress = null; },
      directEnd,
      listenCanvas,
      listenDoc
    };
  }

  Object.assign(C, { rigStudioStageGizmosInput: { createInputController } });
})(window.WsCompanion);
