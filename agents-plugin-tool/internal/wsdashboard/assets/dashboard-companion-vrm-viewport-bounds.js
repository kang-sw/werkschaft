(function (C) {
  "use strict";

  // ============================================================================
  // VRM Overlay Bounds Projection, Head Anchor, Raycasting & 2D FX Overlay
  // ============================================================================
  // Loaded before dashboard-companion-vrm-viewport.js, which owns the WebGL
  // viewport, scissor/frustum projection, and supersampled render passes.

  function create(deps) {
    const S = deps.state;
    const clampDpr = deps.clampDpr;
    const getContext = deps.getContext;
    const applyAsymmetricProjection = deps.applyAsymmetricProjection;

    const CHAR_BOUNDS_TTL_MS = 120;
    const cachedCharBounds = { x: 0, y: 0, width: 0, height: 0, viewportX: 0, viewportY: 0 };
    let hasCachedCharBounds = false, charBoundsDirty = true, lastCharBoundsAt = -Infinity;
    let cachedLaptopBounds = null, laptopBoundsDirty = true, lastLaptopVisible = null;
    let lastLaptopPosX = NaN, lastLaptopPosY = NaN, lastLaptopPosZ = NaN;
    let lastLaptopRotX = NaN, lastLaptopRotY = NaN, lastLaptopRotZ = NaN;

    function invalidateBounds() {
      charBoundsDirty = true;
      lastCharBoundsAt = -Infinity;
      laptopBoundsDirty = true;
    }

    function markLaptopBoundsDirty() {
      laptopBoundsDirty = true;
    }

    function resetVrmBounds() {
      hasCachedCharBounds = false;
      cachedLaptopBounds = null;
      lastLaptopVisible = null;
      lastLaptopPosX = lastLaptopPosY = lastLaptopPosZ = NaN;
      lastLaptopRotX = lastLaptopRotY = lastLaptopRotZ = NaN;
      invalidateBounds();
    }

    function syncFxCanvasSize() {
      if (!S.fxCanvas) return;
      const ctx = getContext();
      const clampedDpr = clampDpr(ctx.overlayMode ? ctx.viewport.dpr : ctx.dpr);
      const w = Math.max(64, Math.round(ctx.overlayMode ? ctx.viewport.width : ctx.width));
      const h = Math.max(64, Math.round(ctx.overlayMode ? ctx.viewport.height : ctx.height));
      const pxW = Math.round(w * clampedDpr);
      const pxH = Math.round(h * clampedDpr);
      if (S.fxCanvas.width !== pxW || S.fxCanvas.height !== pxH) {
        S.fxCanvas.width = pxW;
        S.fxCanvas.height = pxH;
      }
    }

    function renderDizzyFxOverlay(coState) {
      if (!S.fxCanvas || !S.fxCtx || !C.vrmDizzyFx) return;
      const ctx = getContext();
      const { width, height, dpr, overlayMode, viewport, activeScissorRect } = ctx;
      const dizzyAlpha = coState && Number.isFinite(coState.dizzyFxAlpha) ? coState.dizzyFxAlpha : 0;
      const actionAlpha = coState && Number.isFinite(coState.actionFxAlpha) ? coState.actionFxAlpha : 0;
      const actionKind = coState && typeof coState.actionFxKind === "string" ? coState.actionFxKind : "";
      const hasDizzy = dizzyAlpha > 0.002;
      const hasAction = actionAlpha > 0.002 && !!actionKind && typeof C.vrmDizzyFx.drawActionFx === "function";
      if (!hasDizzy && !hasAction) {
        if (!S.fxCanvas.hidden) {
          S.fxCtx.setTransform?.(1, 0, 0, 1, 0, 0);
          S.fxCtx.clearRect?.(0, 0, S.fxCanvas.width || width, S.fxCanvas.height || height);
          S.fxCanvas.hidden = true;
          if (overlayMode) {
            S.fxCanvas.width = 0;
            S.fxCanvas.height = 0;
          }
        }
        return;
      }
      syncFxCanvasSize();
      if (S.fxCanvas.hidden) S.fxCanvas.hidden = false;

      const clampedDpr = clampDpr(overlayMode ? viewport.dpr : dpr);
      const R = activeScissorRect || { left: 0, top: 0, width: Math.max(64, Math.round(width)), height: Math.max(64, Math.round(height)) };
      const fullW = Math.max(64, Math.round(overlayMode ? viewport.width : width));
      const fullH = Math.max(64, Math.round(overlayMode ? viewport.height : height));
      const w = Math.max(64, Math.round(R.width));
      const h = Math.max(64, Math.round(R.height));
      let headX = w * 0.5;
      let headY = h * 0.42;
      let headRadius = Math.min(w, h) * 0.19;
      let crownY = headY - headRadius * 1.28;

      if (S.vrm && S.camera && S.projHeadVec && typeof S.projHeadVec.project === "function") {
        const cameraFraming = S.avatar.getCameraFraming();
        const headNode = S.vrm.humanoid?.getNormalizedBoneNode("head");
        const bustSpan = Math.max(0.04, cameraFraming.bustSpan || 0.27);
        S.projHeadVec.set(cameraFraming.centerX || 0, cameraFraming.headY || 1.45, cameraFraming.headZ || 0);
        if (headNode) headNode.getWorldPosition(S.headPosVec ? (S.headPosVec.copy(S.projHeadVec), S.projHeadVec) : S.projHeadVec);
        S.projHeadVec.y += bustSpan * 0.24;
        const worldY = S.projHeadVec.y;
        const worldX = S.projHeadVec.x;
        const worldZ = S.projHeadVec.z;
        S.projHeadVec.project(S.camera);
        if (Number.isFinite(S.projHeadVec.x) && Number.isFinite(S.projHeadVec.y)) {
          headX = (S.projHeadVec.x * 0.5 + 0.5) * w;
          headY = (-S.projHeadVec.y * 0.5 + 0.5) * h;
        }
        S.projHeadVec.set(worldX, worldY + bustSpan * 0.42, worldZ).project(S.camera);
        if (Number.isFinite(S.projHeadVec.y)) {
          const topPx = (-S.projHeadVec.y * 0.5 + 0.5) * h;
          const est = Math.abs(headY - topPx);
          if (Number.isFinite(est) && est > 12) headRadius = est;
        }
        const crownWorldY = Math.max(worldY + bustSpan * 0.58, (cameraFraming.topY || 0) - (cameraFraming.avatarSinkY || 0) - bustSpan * 0.08);
        S.projHeadVec.set(worldX, crownWorldY, worldZ).project(S.camera);
        if (Number.isFinite(S.projHeadVec.y)) {
          crownY = (-S.projHeadVec.y * 0.5 + 0.5) * h;
        }
      }

      S.fxCtx.setTransform?.(clampedDpr, 0, 0, clampedDpr, 0, 0);
      S.fxCtx.clearRect?.(0, 0, fullW, fullH);
      S.fxCtx.save?.();
      if (overlayMode && (R.left || R.top)) {
        S.fxCtx.translate?.(R.left, R.top);
      }
      if (hasDizzy) {
        C.vrmDizzyFx.drawDizzyFx(S.fxCtx, {
          width: w,
          height: h,
          headX,
          headY,
          headRadius,
          crownY,
          alpha: dizzyAlpha,
          time: Number.isFinite(coState.dizzyTime) ? coState.dizzyTime : S.elapsed,
          skipClear: overlayMode
        });
      }
      if (hasAction) {
        C.vrmDizzyFx.drawActionFx(S.fxCtx, {
          width: w,
          height: h,
          headX,
          headY,
          headRadius,
          crownY,
          kind: actionKind,
          alpha: actionAlpha,
          time: S.elapsed
        });
      }
      S.fxCtx.restore?.();
    }

    // Project posed vrm.scene character meshes ONLY (laptopGroup and phoneGroup live
    // directly under scene, never vrm.scene) into active viewport rect R.
    function updateCharacterBounds(nowMs) {
      lastCharBoundsAt = nowMs;
      charBoundsDirty = false;
      if (S.disposed || !S.vrm?.scene || !S.camera || !S.projMeshBox || !S.projCornerVec || typeof S.projCornerVec.project !== "function") {
        hasCachedCharBounds = false;
        return false;
      }
      const { width, height, overlayMode, anchorRect, activeScissorRect } = getContext();
      const R = activeScissorRect || { left: 0, top: 0, width: Math.max(64, Math.round(width)), height: Math.max(64, Math.round(height)) };
      const w = Math.max(1, Math.round(R.width));
      const h = Math.max(1, Math.round(R.height));
      if (w <= 0 || h <= 0) {
        hasCachedCharBounds = false;
        return false;
      }
      if (overlayMode) applyAsymmetricProjection(R);
      S.vrm.scene.updateMatrixWorld?.(true);
      S.camera.updateMatrixWorld?.();

      let uMinX = Infinity, uMinY = Infinity, uMaxX = -Infinity, uMaxY = -Infinity;
      let anyVisible = false;

      S.vrm.scene.traverse(obj => {
        if (!obj || !obj.isMesh || obj.visible === false || !obj.geometry) return;
        if (obj.isSkinnedMesh && typeof obj.computeBoundingBox === "function") {
          obj.computeBoundingBox();
          if (!obj.boundingBox || obj.boundingBox.isEmpty()) return;
          S.projMeshBox.copy(obj.boundingBox).applyMatrix4(obj.matrixWorld);
        } else {
          if (!obj.geometry.boundingBox && typeof obj.geometry.computeBoundingBox === "function") {
            obj.geometry.computeBoundingBox();
          }
          if (!obj.geometry.boundingBox || obj.geometry.boundingBox.isEmpty()) return;
          S.projMeshBox.copy(obj.geometry.boundingBox).applyMatrix4(obj.matrixWorld);
        }
        const min = S.projMeshBox.min, max = S.projMeshBox.max;
        if (!Number.isFinite(min.x) || !Number.isFinite(min.y) || !Number.isFinite(min.z) ||
            !Number.isFinite(max.x) || !Number.isFinite(max.y) || !Number.isFinite(max.z)) {
          return;
        }

        let mMinX = Infinity, mMinY = Infinity, mMaxX = -Infinity, mMaxY = -Infinity;
        let projectedCount = 0;
        for (let i = 0; i < 8; i++) {
          S.projCornerVec.set(
            (i & 1) ? max.x : min.x,
            (i & 2) ? max.y : min.y,
            (i & 4) ? max.z : min.z
          ).project(S.camera);
          if (!Number.isFinite(S.projCornerVec.x) || !Number.isFinite(S.projCornerVec.y) || !Number.isFinite(S.projCornerVec.z)) continue;
          if (S.projCornerVec.z < -1 || S.projCornerVec.z > 1) continue;
          const sx = (S.projCornerVec.x * 0.5 + 0.5) * w;
          const sy = (-S.projCornerVec.y * 0.5 + 0.5) * h;
          if (sx < mMinX) mMinX = sx;
          if (sx > mMaxX) mMaxX = sx;
          if (sy < mMinY) mMinY = sy;
          if (sy > mMaxY) mMaxY = sy;
          projectedCount++;
        }
        if (!projectedCount || mMaxX <= 0 || mMinX >= w || mMaxY <= 0 || mMinY >= h) return;

        const cMinX = mMinX < 0 ? 0 : mMinX, cMaxX = mMaxX > w ? w : mMaxX;
        const cMinY = mMinY < 0 ? 0 : mMinY, cMaxY = mMaxY > h ? h : mMaxY;
        if (cMaxX <= cMinX || cMaxY <= cMinY) return;
        if (cMinX < uMinX) uMinX = cMinX;
        if (cMaxX > uMaxX) uMaxX = cMaxX;
        if (cMinY < uMinY) uMinY = cMinY;
        if (cMaxY > uMaxY) uMaxY = cMaxY;
        anyVisible = true;
      });
      if (!anyVisible || uMaxX <= uMinX || uMaxY <= uMinY) { hasCachedCharBounds = false; return false; }
      const x1 = C.clamp(Math.floor(uMinX), 0, w), y1 = C.clamp(Math.floor(uMinY), 0, h);
      const x2 = C.clamp(Math.ceil(uMaxX), 0, w), y2 = C.clamp(Math.ceil(uMaxY), 0, h);
      if (x2 <= x1 || y2 <= y1) { hasCachedCharBounds = false; return false; }
      const vpX = R.left + x1, vpY = R.top + y1;
      Object.assign(cachedCharBounds, {
        viewportX: vpX, viewportY: vpY,
        x: overlayMode ? Math.round(vpX - anchorRect.left) : x1,
        y: overlayMode ? Math.round(vpY - anchorRect.top) : y1,
        width: x2 - x1, height: y2 - y1
      });
      hasCachedCharBounds = true;
      return true;
    }

    function syncCharBoundsAfterRender(primaryBounds) {
      const { renderMode, anchorRect } = getContext();
      if (renderMode === "roam" && primaryBounds) {
        cachedCharBounds.viewportX = primaryBounds.left;
        cachedCharBounds.viewportY = primaryBounds.top;
        cachedCharBounds.x = Math.round(primaryBounds.left - anchorRect.left);
        cachedCharBounds.y = Math.round(primaryBounds.top - anchorRect.top);
        cachedCharBounds.width = primaryBounds.width;
        cachedCharBounds.height = primaryBounds.height;
        hasCachedCharBounds = true;
        charBoundsDirty = false;
        lastCharBoundsAt = performance.now();
      } else if (charBoundsDirty) {
        updateCharacterBounds(performance.now());
      }
    }

    function updateLaptopBounds() {
      laptopBoundsDirty = false;
      const prev = cachedLaptopBounds;
      let next = null;
      if (!S.disposed && S.camera && S.coLead?.projectLaptopBounds) {
        const { width, height, overlayMode, anchorRect, activeScissorRect } = getContext();
        const R = activeScissorRect || { left: 0, top: 0, width: Math.max(64, Math.round(width)), height: Math.max(64, Math.round(height)) };
        if (overlayMode) applyAsymmetricProjection(R);
        next = S.coLead.projectLaptopBounds(S.camera, R, anchorRect, overlayMode, S.projMeshBox, S.projCornerVec);
      }
      cachedLaptopBounds = next;
      const changed = (!!prev !== !!next) || (prev && next && (prev.x !== next.x || prev.y !== next.y || prev.width !== next.width || prev.height !== next.height || prev.viewportX !== next.viewportX || prev.viewportY !== next.viewportY));
      if (changed) S.options.onLaptopBoundsChange?.(next ? { ...next } : null);
      return next;
    }

    function syncLaptopBoundsIfDirty() {
      const lapObj = S.coLead?.getLaptopObject?.();
      const lapVis = !!(lapObj && lapObj.visible !== false);
      if (lapVis !== lastLaptopVisible) { lastLaptopVisible = lapVis; laptopBoundsDirty = true; }
      if (lapVis && lapObj?.position) {
        const px = lapObj.position.x || 0, py = lapObj.position.y || 0, pz = lapObj.position.z || 0;
        const rx = lapObj.rotation?.x || 0, ry = lapObj.rotation?.y || 0, rz = lapObj.rotation?.z || 0;
        if (!(Math.abs(px - lastLaptopPosX) <= 1e-3 && Math.abs(py - lastLaptopPosY) <= 1e-3 && Math.abs(pz - lastLaptopPosZ) <= 1e-3 &&
            Math.abs(rx - lastLaptopRotX) <= 1e-3 && Math.abs(ry - lastLaptopRotY) <= 1e-3 && Math.abs(rz - lastLaptopRotZ) <= 1e-3)) {
          lastLaptopPosX = px; lastLaptopPosY = py; lastLaptopPosZ = pz;
          lastLaptopRotX = rx; lastLaptopRotY = ry; lastLaptopRotZ = rz;
          laptopBoundsDirty = true;
        }
      }
      if (laptopBoundsDirty) updateLaptopBounds();
    }

    function getLaptopBounds() {
      if (S.disposed || !S.camera) return null;
      syncLaptopBoundsIfDirty();
      return cachedLaptopBounds ? { ...cachedLaptopBounds } : null;
    }

    function getCharacterBounds() {
      if (S.disposed || !S.vrm || !S.camera) return null;
      const nowMs = performance.now();
      if (charBoundsDirty || lastCharBoundsAt === -Infinity || nowMs - lastCharBoundsAt >= CHAR_BOUNDS_TTL_MS) updateCharacterBounds(nowMs);
      return hasCachedCharBounds ? { ...cachedCharBounds } : null;
    }

    // Project the cached head-local crown into the active rect without allocating vectors.
    function getHeadAnchor() {
      const crown = S.headCrown;
      if (S.disposed || !S.vrm || !S.camera || !crown?.node || !crown.local || !crown.scratch) return null;
      const { overlayMode, anchorRect, activeScissorRect } = getContext();
      const R = activeScissorRect || anchorRect;
      const w = Math.max(1, Math.round(R.width)), h = Math.max(1, Math.round(R.height));
      if (overlayMode) applyAsymmetricProjection(R);
      crown.node.updateWorldMatrix?.(true, false);
      S.camera.updateMatrixWorld?.();
      const v = crown.node.localToWorld(crown.scratch.copy(crown.local)).applyMatrix4(S.camera.matrixWorldInverse);
      if (!(v.z < -(S.camera.near || 1e-3))) return null;
      v.applyMatrix4(S.camera.projectionMatrix);
      if (!Number.isFinite(v.x) || !Number.isFinite(v.y)) return null;
      return { viewportX: R.left + (v.x * 0.5 + 0.5) * w, viewportY: R.top + (-v.y * 0.5 + 0.5) * h };
    }

    function raycastAt(clientX, clientY) {
      if (S.disposed || !S.vrm?.scene || !S.camera || !Number.isFinite(clientX) || !Number.isFinite(clientY)) {
        return { hit: false, area: "none", clientX, clientY };
      }
      const { overlayMode, anchorRect, activeScissorRect } = getContext();
      const R = activeScissorRect || anchorRect;
      if (clientX < R.left || clientX > R.left + R.width || clientY < R.top || clientY > R.top + R.height) {
        return { hit: false, area: "outside", clientX, clientY };
      }
      if (S.raycaster && S.rayNdcVec && typeof S.raycaster.setFromCamera === "function" && typeof S.raycaster.intersectObject === "function") {
        if (overlayMode) applyAsymmetricProjection(R);
        S.vrm.scene.updateMatrixWorld?.(true);
        S.camera.updateMatrixWorld?.();
        const ndcX = ((clientX - R.left) / Math.max(1, R.width)) * 2 - 1;
        const ndcY = -(((clientY - R.top) / Math.max(1, R.height)) * 2 - 1);
        S.rayNdcVec.set(ndcX, ndcY);
        S.raycaster.setFromCamera(S.rayNdcVec, S.camera);
        const hits = S.raycaster.intersectObject(S.vrm.scene, true);
        if (Array.isArray(hits) && hits.length > 0) {
          return { hit: true, area: "character", distance: hits[0].distance ?? 0, objectName: hits[0].object?.name || "", clientX, clientY };
        }
        return { hit: false, area: "messenger", clientX, clientY };
      }
      const bounds = getCharacterBounds();
      if (bounds) {
        const inside = clientX >= bounds.viewportX && clientX <= bounds.viewportX + bounds.width &&
          clientY >= bounds.viewportY && clientY <= bounds.viewportY + bounds.height;
        return { hit: inside, area: inside ? "character" : "messenger", clientX, clientY };
      }
      return { hit: false, area: "messenger", clientX, clientY };
    }

    return {
      invalidateBounds,
      markLaptopBoundsDirty,
      resetVrmBounds,
      syncFxCanvasSize,
      renderDizzyFxOverlay,
      updateCharacterBounds,
      syncCharBoundsAfterRender,
      updateLaptopBounds,
      syncLaptopBoundsIfDirty,
      getLaptopBounds,
      getCharacterBounds,
      getHeadAnchor,
      raycastAt
    };
  }

  C.vrmViewportBounds = { create };
})(window.WsCompanion);
