(function (C) {
  "use strict";

  // ============================================================================
  // VRM Overlay Viewport, Scissor/Frustum Projection, 2D FX & Bounds/Raycasting
  // ============================================================================

  const {
    BASE_FOV,
    LOGICAL_W,
    LOGICAL_H,
    ROAM_AABB_PADDING,
    DEFAULT_BLEED_PADDING
  } = C.vrmExprInternals;

  const MAX_STAGE_DPR = 1.5;
  const SS_DPR_THRESHOLD = 1.5;
  const SS_TARGET_DPR = 2;
  const SS_MAX_SAMPLES = 4;
  const SS_MAX_DIM = 2048;

  function clampDpr(raw) {
    return Math.min(Math.max(raw || 1, 1), MAX_STAGE_DPR);
  }

  const SS_BLIT_VERT =
    "varying vec2 vUv;\n" +
    "void main() {\n" +
    "  vUv = uv;\n" +
    "  gl_Position = vec4(position.xy, 0.0, 1.0);\n" +
    "}\n";

  // RT holds premultiplied linear RGBA (Three.js workingColorSpace).
  // Linear bilinear sampling in premultiplied space avoids dark edge fringes;
  // un-premultiplying before sRGB OETF and re-premultiplying matches direct
  // SRGBColorSpace + premultipliedAlpha canvas output with zero color shift.
  const SS_BLIT_FRAG =
    "uniform sampler2D tDiffuse;\n" +
    "varying vec2 vUv;\n" +
    "vec3 linearToSrgb(vec3 c) {\n" +
    "  vec3 lo = c * 12.92;\n" +
    "  vec3 hi = pow(max(c, vec3(0.0)), vec3(0.41666)) * 1.055 - vec3(0.055);\n" +
    "  return mix(hi, lo, vec3(lessThanEqual(c, vec3(0.0031308))));\n" +
    "}\n" +
    "void main() {\n" +
    "  vec4 c = texture2D(tDiffuse, vUv);\n" +
    "  float a = clamp(c.a, 0.0, 1.0);\n" +
    "  if (a <= 1e-5) {\n" +
    "    gl_FragColor = vec4(0.0);\n" +
    "    return;\n" +
    "  }\n" +
    "  vec3 straightLin = clamp(c.rgb / a, 0.0, 1.0);\n" +
    "  vec3 straightSrgb = clamp(linearToSrgb(straightLin), 0.0, 1.0);\n" +
    "  gl_FragColor = vec4(straightSrgb * a, a);\n" +
    "}\n";

  function snapCssToDevicePixel(val, activeDpr) {
    const s = Number.isFinite(activeDpr) && activeDpr > 0 ? activeDpr : 1;
    return Math.round(val * s) / s;
  }

  function create(deps) {
    const S = deps.state;
    let width = LOGICAL_W, height = LOGICAL_H, dpr = 1;
    let overlayMode = false;
    let viewport = { width: LOGICAL_W, height: LOGICAL_H, dpr: 1 };
    let anchorRect = { left: 0, top: 0, width: LOGICAL_W, height: LOGICAL_H, right: LOGICAL_W, bottom: LOGICAL_H };
    let renderMode = "docked"; // "docked" | "bleed" | "roam"
    let manualRenderMode = "docked"; // explicit setRenderMode() target ("docked" | "bleed" | "roam")
    let bleedPadding = { ...DEFAULT_BLEED_PADDING };
    let activeScissorRect = { left: 0, top: 0, width: LOGICAL_W, height: LOGICAL_H };
    let prevScissorRect = null;
    let needsFullClear = true;
    let viewportResizeCount = 0, anchorUpdateCount = 0, shrinkClearCount = 0;
    let sizedRenderer = null, sizedWidth = 0, sizedHeight = 0, sizedDpr = 0;
    let lastBotbarH = 0, lastTopbarH = 0;
    let cachedChromeBounds = null;
    let ssTarget = null;
    let ssScene = null;
    let ssCamera = null;
    let ssQuadGeo = null;
    let ssQuadMat = null;
    let ssQuadMesh = null;
    let ssActive = false;
    let ssWidth = 0, ssHeight = 0, ssSamples = 0, ssScaleApplied = 1;
    let ssTargetCreateCount = 0, ssTargetResizeCount = 0, ssTargetDisposeCount = 0;

    const boundsCtx = { width, height, dpr, overlayMode, viewport, anchorRect, renderMode, activeScissorRect };
    function getBoundsContext() {
      boundsCtx.width = width;
      boundsCtx.height = height;
      boundsCtx.dpr = dpr;
      boundsCtx.overlayMode = overlayMode;
      boundsCtx.viewport = viewport;
      boundsCtx.anchorRect = anchorRect;
      boundsCtx.renderMode = renderMode;
      boundsCtx.activeScissorRect = activeScissorRect;
      return boundsCtx;
    }

    const boundsHelper = C.vrmViewportBounds.create({
      state: S,
      clampDpr,
      getContext: getBoundsContext,
      applyAsymmetricProjection
    });
    const {
      invalidateBounds,
      markLaptopBoundsDirty,
      resetVrmBounds,
      syncFxCanvasSize,
      updateCharacterBounds,
      syncCharBoundsAfterRender,
      updateLaptopBounds,
      syncLaptopBoundsIfDirty,
      getLaptopBounds,
      getCharacterBounds,
      getHeadAnchor,
      raycastAt
    } = boundsHelper;

    function normalizeAnchorRect(rect) {
      const w = Math.max(1, Number.isFinite(rect?.width) && rect.width > 0 ? rect.width : width);
      const h = Math.max(1, Number.isFinite(rect?.height) && rect.height > 0 ? rect.height : height);
      const left = Number.isFinite(rect?.left) ? rect.left : 0;
      const top = Number.isFinite(rect?.top) ? rect.top : 0;
      return { left, top, width: w, height: h, right: left + w, bottom: top + h };
    }

    function slowPhase(op, start) {
      const end = performance.now();
      if (end - start > 16 && typeof WsJank !== "undefined" && WsJank) WsJank.stage?.("companion", op, start, end - start);
      return end;
    }

    function refreshChromeBounds() {
      const b = C.vrmOverlayMath.readChromeBounds(S.container, overlayMode, viewport, width, height);
      lastTopbarH = b.topbarH;
      lastBotbarH = b.botbarH;
      cachedChromeBounds = b;
      if (S.container?.style && typeof S.container.style.setProperty === "function") {
        S.container.style.setProperty("--vrm-chrome-top", Math.max(0, Math.round(lastTopbarH)) + "px");
        S.container.style.setProperty("--vrm-chrome-bottom", Math.max(0, lastBotbarH) + "px");
      }
      return b;
    }

    function readChromeBounds() {
      if (cachedChromeBounds &&
          cachedChromeBounds.vw === Math.max(1, Math.round(overlayMode ? viewport.width : width)) &&
          cachedChromeBounds.vh === Math.max(1, Math.round(overlayMode ? viewport.height : height))) {
        return cachedChromeBounds;
      }
      return refreshChromeBounds();
    }

    function syncCanvasCssSize(w, h, clampedDpr) {
      const style = S.container?.style;
      if (!style || typeof style.setProperty !== "function") return;
      const backingW = S.canvas && S.canvas.width > 0 ? S.canvas.width : Math.max(1, Math.floor(w * clampedDpr));
      const backingH = S.canvas && S.canvas.height > 0 ? S.canvas.height : Math.max(1, Math.floor(h * clampedDpr));
      style.setProperty("--vrm-canvas-w", (backingW / clampedDpr) + "px");
      style.setProperty("--vrm-canvas-h", (backingH / clampedDpr) + "px");
    }

    const resizing = () => !!S.container?.ownerDocument?.documentElement?.hasAttribute?.("data-companion-resizing");
    let framingPending = false;

    function syncSlotStyleVars() {
      if (!S.container) return;
      S.container.dataset.renderMode = renderMode;
      S.container.dataset.overlay = overlayMode ? "1" : "0";
      const style = S.container.style;
      if (!style || typeof style.setProperty !== "function") return;
      const activeDpr = clampDpr(overlayMode ? viewport.dpr : dpr);
      const slotL = snapCssToDevicePixel(anchorRect.left, activeDpr);
      const slotT = snapCssToDevicePixel(anchorRect.top, activeDpr);
      const slotW = Math.max(1 / activeDpr, snapCssToDevicePixel(anchorRect.right, activeDpr) - slotL);
      const slotB = Math.ceil(anchorRect.bottom * activeDpr) / activeDpr;
      const slotH = Math.max(1 / activeDpr, slotB - slotT);
      style.setProperty("--vrm-slot-left", slotL + "px");
      style.setProperty("--vrm-slot-top", slotT + "px");
      style.setProperty("--vrm-slot-width", slotW + "px");
      style.setProperty("--vrm-slot-height", slotH + "px");
      style.setProperty("--vrm-chrome-top", Math.max(0, Math.round(lastTopbarH)) + "px");
      style.setProperty("--vrm-chrome-bottom", Math.max(0, lastBotbarH) + "px");
      const cw = Math.max(64, Math.round(overlayMode ? viewport.width : width));
      const ch = Math.max(64, Math.round(overlayMode ? viewport.height : height));
      syncCanvasCssSize(cw, ch, activeDpr);
    }

    function applyAsymmetricProjection(rect) {
      if (!S.camera) return null;
      const fov = S.avatar?.getCameraFraming().fov ?? BASE_FOV;
      const near = S.camera.near || C.vrmOverlayMath?.CAMERA_NEAR || 0.35;
      const far = S.camera.far || C.vrmOverlayMath?.CAMERA_FAR || 12;
      const f = C.vrmOverlayMath.computeAsymmetricFrustum(anchorRect, rect, near, far, fov);
      S.camera.fov = fov;
      S.camera.aspect = Math.max(0.45, anchorRect.width / Math.max(1, anchorRect.height));
      if (S.camera.projectionMatrix && typeof S.camera.projectionMatrix.makePerspective === "function") {
        S.camera.projectionMatrix.makePerspective(f.left, f.right, f.top, f.bottom, f.near, f.far);
        if (S.camera.projectionMatrixInverse && typeof S.camera.projectionMatrixInverse.copy === "function") {
          S.camera.projectionMatrixInverse.copy(S.camera.projectionMatrix).invert();
        }
      } else if (typeof S.camera.updateProjectionMatrix === "function") {
        S.camera.updateProjectionMatrix();
      }
      return f;
    }

    function applyCanonicalSlotProjection() {
      if (!S.camera) return;
      S.camera.fov = S.avatar?.getCameraFraming().fov ?? BASE_FOV;
      S.camera.aspect = Math.max(0.45, anchorRect.width / Math.max(1, anchorRect.height));
      if (typeof S.camera.updateProjectionMatrix === "function") S.camera.updateProjectionMatrix();
    }

    function computeActiveScissorRect() {
      const bounds = readChromeBounds();
      if (!overlayMode) {
        return { rect: { left: 0, top: 0, width: bounds.vw, height: bounds.vh }, bounds };
      }
      const { clampRectToChrome, projectRootsToViewportRect } = C.vrmOverlayMath;
      if (renderMode === "bleed") {
        return {
          rect: clampRectToChrome({
            left: anchorRect.left - bleedPadding.left,
            top: anchorRect.top - bleedPadding.top,
            width: anchorRect.width + bleedPadding.left + bleedPadding.right,
            height: anchorRect.height + bleedPadding.top + bleedPadding.bottom
          }, bounds),
          bounds
        };
      }
      if (renderMode === "roam") {
        const roots = [];
        if (S.vrm?.scene) roots.push(S.vrm.scene);
        const props = S.props?.getPropObjects?.();
        if (Array.isArray(props)) for (const p of props) if (p && p.visible !== false) roots.push(p);
        const union = projectRootsToViewportRect(roots, bounds, S.camera, S.projMeshBox, S.projCornerVec, applyAsymmetricProjection, ROAM_AABB_PADDING);
        const fallback = {
          left: anchorRect.left - ROAM_AABB_PADDING,
          top: anchorRect.top - ROAM_AABB_PADDING,
          width: anchorRect.width + ROAM_AABB_PADDING * 2,
          height: anchorRect.height + ROAM_AABB_PADDING * 2
        };
        return { rect: clampRectToChrome(union || fallback, bounds), bounds, primaryBounds: union?.primary || null };
      }
      return { rect: clampRectToChrome(anchorRect, bounds), bounds, primaryBounds: null };
    }

    function beginFrameScissor(R, bounds) {
      if (overlayMode) R.height = Math.max(R.height, Math.min(anchorRect.bottom, bounds.maxY ?? (bounds.vh - bounds.botbarH)) - R.top);
      activeScissorRect = R;
      if (!overlayMode) return;
      if (needsFullClear) {
        S.renderer.setScissorTest?.(false);
        S.renderer.setViewport?.(0, 0, bounds.vw, bounds.vh);
        S.renderer.clear?.(true, true, true);
        needsFullClear = false;
      } else if (prevScissorRect && !C.vrmOverlayMath.rectContains(R, prevScissorRect)) {
        const pvy = Math.max(0, (S.canvas?.height / (S.renderer.getPixelRatio?.() || 1) || bounds.vh) - (prevScissorRect.top + prevScissorRect.height));
        S.renderer.setScissorTest?.(true);
        S.renderer.setScissor?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
        S.renderer.setViewport?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
        S.renderer.clear?.(true, true, true);
        shrinkClearCount++;
      }
      const rvy = Math.max(0, (S.canvas?.height / (S.renderer.getPixelRatio?.() || 1) || bounds.vh) - (R.top + R.height));
      S.renderer.setScissorTest?.(true);
      S.renderer.setScissor?.(R.left, rvy, R.width, R.height);
      S.renderer.setViewport?.(R.left, rvy, R.width, R.height);
      applyAsymmetricProjection(R);
      if (!prevScissorRect) prevScissorRect = {};
      prevScissorRect.left = R.left;
      prevScissorRect.top = R.top;
      prevScissorRect.width = R.width;
      prevScissorRect.height = R.height;
    }

    function disposeSupersampleResources() {
      if (ssTarget) {
        try { ssTarget.dispose?.(); } catch (_) { /* ignore */ }
        ssTarget = null;
        ssTargetDisposeCount++;
      }
      if (ssQuadGeo) {
        try { ssQuadGeo.dispose?.(); } catch (_) { /* ignore */ }
        ssQuadGeo = null;
      }
      if (ssQuadMat) {
        try { ssQuadMat.dispose?.(); } catch (_) { /* ignore */ }
        ssQuadMat = null;
      }
      ssQuadMesh = null;
      ssScene = null;
      ssCamera = null;
      ssActive = false;
      ssWidth = 0;
      ssHeight = 0;
      ssSamples = 0;
      ssScaleApplied = 1;
    }

    const supersampleSpec = {};
    function resolveSupersampleSpec(R) {
      const activeDpr = clampDpr(overlayMode ? viewport.dpr : dpr);
      if (renderMode !== "docked" || !(activeDpr < SS_DPR_THRESHOLD)) return null;
      const renderer = S.renderer;
      const THREE = S.runtime?.THREE;
      const caps = renderer?.capabilities;
      if (!renderer || !THREE || !caps?.isWebGL2) return null;
      if (typeof renderer.setRenderTarget !== "function" ||
          typeof THREE.WebGLRenderTarget !== "function" ||
          typeof THREE.OrthographicCamera !== "function" ||
          typeof THREE.PlaneGeometry !== "function" ||
          typeof THREE.ShaderMaterial !== "function" ||
          typeof THREE.Scene !== "function" ||
          typeof THREE.Mesh !== "function") {
        return null;
      }
      if (!R || !(R.width > 0) || !(R.height > 0)) return null;
      const ssScale = Math.min(2, Math.max(1, SS_TARGET_DPR / activeDpr));
      const maxTex = Number.isFinite(caps.maxTextureSize) && caps.maxTextureSize > 0 ? caps.maxTextureSize : SS_MAX_DIM;
      const maxRb = Number.isFinite(caps.maxRenderbufferSize) && caps.maxRenderbufferSize > 0 ? caps.maxRenderbufferSize : maxTex;
      const capDim = Math.min(SS_MAX_DIM, maxTex, maxRb);
      const rtW = Math.min(capDim, Math.max(1, Math.round(R.width * activeDpr * ssScale)));
      const rtH = Math.min(capDim, Math.max(1, Math.round(R.height * activeDpr * ssScale)));
      const maxSamples = Number.isFinite(caps.maxSamples) && caps.maxSamples > 0 ? caps.maxSamples : 0;
      const samples = maxSamples > 0 ? Math.min(SS_MAX_SAMPLES, maxSamples) : 0;
      supersampleSpec.rtW = rtW;
      supersampleSpec.rtH = rtH;
      supersampleSpec.samples = samples;
      supersampleSpec.ssScale = ssScale;
      return supersampleSpec;
    }

    function ensureSupersampleResources(spec) {
      const { THREE } = S.runtime;
      if (!ssTarget) {
        const hasColorFloat = !!(S.renderer.extensions?.has?.("EXT_color_buffer_float"));
        const rtType = hasColorFloat && THREE.HalfFloatType !== undefined
          ? THREE.HalfFloatType
          : THREE.UnsignedByteType;
        ssTarget = new THREE.WebGLRenderTarget(spec.rtW, spec.rtH, {
          type: rtType,
          minFilter: THREE.LinearFilter,
          magFilter: THREE.LinearFilter,
          depthBuffer: true,
          stencilBuffer: false,
          generateMipmaps: false,
          samples: spec.samples,
          resolveDepthBuffer: false,
          resolveStencilBuffer: false,
          storeMultisampledDepthBuffer: false,
          storeMultisampledStencilBuffer: false
        });
        ssTargetCreateCount++;
      } else if (!resizing() && (ssTarget.width !== spec.rtW || ssTarget.height !== spec.rtH)) {
        ssTarget.setSize(spec.rtW, spec.rtH);
        ssTargetResizeCount++;
      }
      if (!ssScene) {
        ssCamera = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);
        ssQuadGeo = new THREE.PlaneGeometry(2, 2);
        ssQuadMat = new THREE.ShaderMaterial({
          uniforms: { tDiffuse: { value: ssTarget.texture } },
          vertexShader: SS_BLIT_VERT,
          fragmentShader: SS_BLIT_FRAG,
          depthTest: false,
          depthWrite: false,
          transparent: false,
          blending: THREE.NoBlending,
          toneMapped: false,
          fog: false,
          lights: false
        });
        ssQuadMesh = new THREE.Mesh(ssQuadGeo, ssQuadMat);
        ssQuadMesh.frustumCulled = false;
        ssScene = new THREE.Scene();
        ssScene.add(ssQuadMesh);
      } else if (ssQuadMat.uniforms?.tDiffuse) {
        ssQuadMat.uniforms.tDiffuse.value = ssTarget.texture;
      }
      ssWidth = ssTarget.width;
      ssHeight = ssTarget.height;
      ssSamples = spec.samples;
      ssScaleApplied = spec.ssScale;
    }

    function renderFrame(R, bounds) {
      if (framingPending && !resizing()) { framingPending = false; if (S.vrm) S.avatar.autoFrameBust(S.vrm); }
      const spec = resolveSupersampleSpec(R);
      if (!spec) {
        ssActive = false;
        const activeDpr = clampDpr(overlayMode ? viewport.dpr : dpr);
        if (ssTarget && !(activeDpr < SS_DPR_THRESHOLD)) disposeSupersampleResources();
        beginFrameScissor(R, bounds);
        S.renderer.render(S.scene, S.camera);
        return;
      }
      ensureSupersampleResources(spec);
      ssActive = true;
      const info = S.renderer.info;
      const manageInfo = !!(info && typeof info.reset === "function");
      const prevAutoReset = manageInfo ? info.autoReset : undefined;
      if (manageInfo) {
        info.autoReset = false;
        info.reset();
      }
      try {
        // Pass 1: render docked slot into slot-sized 2x MSAA render target.
        // Three.js resolves MSAA 1:1 into ssTarget.texture at render() end.
        if (overlayMode) applyAsymmetricProjection(R);
        else applyCanonicalSlotProjection();
        S.renderer.setRenderTarget(ssTarget);
        S.renderer.render(S.scene, S.camera);
      } finally {
        S.renderer.setRenderTarget(null);
      }
      try {
        // Pass 2: linear downsample resolved texture into scissored slot rect R.
        beginFrameScissor(R, bounds);
        S.renderer.render(ssScene, ssCamera);
      } finally {
        if (manageInfo) info.autoReset = prevAutoReset;
      }
    }

    function applyViewportResize(force = false) {
      const started = performance.now();
      // Read chrome before writing canvas/slot styles: they share the same rail.
      refreshChromeBounds();
      if (S.fxCanvas && !S.fxCanvas.hidden) syncFxCanvasSize();
      const clampedDpr = clampDpr(overlayMode ? viewport.dpr : dpr);
      const w = Math.max(64, Math.round(overlayMode ? viewport.width : width));
      const h = Math.max(64, Math.round(overlayMode ? viewport.height : height));
      if (S.renderer && S.camera && (force || S.renderer !== sizedRenderer ||
          w !== sizedWidth || h !== sizedHeight || clampedDpr !== sizedDpr)) {
        // setPixelRatio calls setSize internally in Three.js. The atomic setter
        // avoids resetting the backing buffer twice when size and DPR change.
        if (typeof S.renderer.setDrawingBufferSize === "function") {
          S.renderer.setDrawingBufferSize(w, h, clampedDpr);
        } else {
          if (S.renderer !== sizedRenderer || clampedDpr !== sizedDpr) S.renderer.setPixelRatio(clampedDpr);
          S.renderer.setSize(w, h, false);
        }
        sizedRenderer = S.renderer;
        sizedWidth = w;
        sizedHeight = h;
        sizedDpr = clampedDpr;
        if (ssTarget && !(clampedDpr < SS_DPR_THRESHOLD)) disposeSupersampleResources();
        viewportResizeCount++;
        prevScissorRect = null;
        needsFullClear = true;
        applyCanonicalSlotProjection();
      }
      // CSS dimensions must follow the final backing size, including fractional DPR.
      syncSlotStyleVars();
      slowPhase("viewport.resize", started);
    }

    function applyBreakoutWorldOffset(wo) {
      if (!S.vrm?.scene) return;
      const dx = Number.isFinite(wo?.dx) ? wo.dx : 0;
      const dy = Number.isFinite(wo?.dy) ? wo.dy : 0;
      const dz = Number.isFinite(wo?.dz) ? wo.dz : 0;
      const yaw = Number.isFinite(wo?.yaw) ? wo.yaw : 0;
      const pitch = Number.isFinite(wo?.pitch) ? wo.pitch : 0;
      const roll = Number.isFinite(wo?.roll) ? wo.roll : 0;
      const { pos: vrmBasePos, rot: vrmBaseRot } = S.avatar.getBaseTransform();
      const rotSign = Math.cos(vrmBaseRot.y) >= 0 ? 1 : -1;
      S.vrm.scene.position?.set?.(vrmBasePos.x + dx, vrmBasePos.y + dy + (S.scrollBounceY || 0), vrmBasePos.z + dz);
      S.vrm.scene.rotation?.set?.(vrmBaseRot.x + pitch * rotSign, vrmBaseRot.y + yaw, vrmBaseRot.z + roll * rotSign);
    }

    function applyBreakoutTransition(br) {
      applyBreakoutWorldOffset(br.worldOffset);
      if (br.manualOverride) return;
      const pad = br.mode === "bleed" && br.pad ? br.pad : br.mode === "docked" ? DEFAULT_BLEED_PADDING : null;
      if (pad) {
        bleedPadding.top = pad.top; bleedPadding.right = pad.right;
        bleedPadding.bottom = pad.bottom; bleedPadding.left = pad.left;
      }
      if (br.mode !== renderMode) {
        renderMode = br.mode;
        syncSlotStyleVars();
        refreshChromeBounds();
        if (overlayMode && renderMode === "docked") {
          activeScissorRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, readChromeBounds());
        }
        invalidateBounds();
        S.options.onRenderModeChange?.(renderMode);
      }
    }

    function applyTriggeredRenderMode(next) {
      if (next && next !== renderMode) {
        renderMode = next;
        syncSlotStyleVars();
        refreshChromeBounds();
        invalidateBounds();
        S.options.onRenderModeChange?.(renderMode);
      }
    }

    function resetOnRendererDispose(forceLoss) {
      sizedRenderer = null;
      sizedWidth = sizedHeight = sizedDpr = 0;
      disposeSupersampleResources();
      if (forceLoss) {
        manualRenderMode = "docked";
        renderMode = "docked";
        bleedPadding = { ...DEFAULT_BLEED_PADDING };
      } else if (renderMode !== manualRenderMode) {
        renderMode = manualRenderMode;
        if (renderMode === "docked") bleedPadding = { ...DEFAULT_BLEED_PADDING };
        syncSlotStyleVars();
        refreshChromeBounds();
        if (overlayMode && renderMode === "docked") {
          activeScissorRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, readChromeBounds());
        }
        invalidateBounds();
        if (!S.disposed) S.options.onRenderModeChange?.(renderMode);
      }
    }

    function resetScissorState() {
      prevScissorRect = null;
      needsFullClear = true;
    }

    function initMountViewport(mountOptions) {
      if (mountOptions.viewport && Number.isFinite(mountOptions.viewport.width) && Number.isFinite(mountOptions.viewport.height)) {
        overlayMode = true;
        viewport = {
          width: Math.max(64, Math.round(mountOptions.viewport.width)),
          height: Math.max(64, Math.round(mountOptions.viewport.height)),
          dpr: clampDpr(Number.isFinite(mountOptions.viewport.dpr) ? mountOptions.viewport.dpr : mountOptions.dpr)
        };
        dpr = viewport.dpr;
        anchorRect = normalizeAnchorRect(mountOptions.anchorRect || { left: 0, top: 0, width: mountOptions.width, height: mountOptions.height });
        width = anchorRect.width;
        height = anchorRect.height;
      } else {
        overlayMode = false;
        if (Number.isFinite(mountOptions.width)) width = mountOptions.width;
        if (Number.isFinite(mountOptions.height)) height = mountOptions.height;
        if (Number.isFinite(mountOptions.dpr)) dpr = mountOptions.dpr;
        viewport = { width, height, dpr: clampDpr(dpr) };
        anchorRect = normalizeAnchorRect({ left: 0, top: 0, width, height });
      }
      activeScissorRect = { left: anchorRect.left, top: anchorRect.top, width: anchorRect.width, height: anchorRect.height };
      syncSlotStyleVars();
    }

    function abortBreakoutViewport(was, hadPending) {
      const changed = renderMode !== "docked";
      renderMode = "docked";
      bleedPadding = { ...DEFAULT_BLEED_PADDING };
      applyBreakoutWorldOffset(null);
      syncSlotStyleVars();
      refreshChromeBounds();
      if (overlayMode) {
        const b = readChromeBounds();
        const dockRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, b);
        activeScissorRect = dockRect;
        if (S.renderer && !S.disposed && !S.contextLost && prevScissorRect && !C.vrmOverlayMath.rectContains(dockRect, prevScissorRect)) {
          const pvy = Math.max(0, b.vh - (prevScissorRect.top + prevScissorRect.height));
          S.renderer.setScissorTest?.(true);
          S.renderer.setScissor?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
          S.renderer.setViewport?.(prevScissorRect.left, pvy, prevScissorRect.width, prevScissorRect.height);
          S.renderer.clear?.(true, true, true);
          shrinkClearCount++;
          prevScissorRect = null;
          needsFullClear = true;
        }
      }
      invalidateBounds();
      if (changed || was) {
        S.vrm?.springBoneManager?.reset?.();
        S.options.onRenderModeChange?.("docked");
      }
      return was || changed || hadPending;
    }

    function setViewport(vw, vh, nextDpr) {
      const nextW = Number.isFinite(vw) && vw > 0 ? Math.max(64, Math.round(vw)) : viewport.width;
      const nextH = Number.isFinite(vh) && vh > 0 ? Math.max(64, Math.round(vh)) : viewport.height;
      const clampedDpr = Number.isFinite(nextDpr) && nextDpr > 0 ? clampDpr(nextDpr) : viewport.dpr;
      const changed = !overlayMode || nextW !== viewport.width || nextH !== viewport.height || clampedDpr !== viewport.dpr;
      if (!changed) return false;
      overlayMode = true;
      viewport.width = nextW;
      viewport.height = nextH;
      viewport.dpr = clampedDpr;
      dpr = clampedDpr;
      if (changed) {
        applyViewportResize();
        invalidateBounds();
      }
      return changed;
    }

    function setAnchorRect(rect) {
      if (!rect || !Number.isFinite(rect.width) || !Number.isFinite(rect.height) || rect.width <= 0 || rect.height <= 0) {
        return false;
      }
      if (rect.width === anchorRect.width && rect.height === anchorRect.height &&
          (Number.isFinite(rect.left) ? rect.left : 0) === anchorRect.left &&
          (Number.isFinite(rect.top) ? rect.top : 0) === anchorRect.top) return false;
      const prevAspect = anchorRect.width / Math.max(1, anchorRect.height);
      const next = normalizeAnchorRect(rect);
      const changed = Math.abs(next.left - anchorRect.left) > 0.5 ||
        Math.abs(next.top - anchorRect.top) > 0.5 ||
        Math.abs(next.width - anchorRect.width) > 0.5 ||
        Math.abs(next.height - anchorRect.height) > 0.5;
      anchorRect = next;
      width = next.width;
      height = next.height;
      refreshChromeBounds();
      syncSlotStyleVars();
      if (changed) {
        anchorUpdateCount++;
        const nextAspect = anchorRect.width / Math.max(1, anchorRect.height);
        if (S.vrm && Math.abs(nextAspect - prevAspect) > 0.01) {
          if (resizing()) framingPending = true;
          else S.avatar.autoFrameBust(S.vrm);
        } else if (S.vrm && S.props) {
          applyCanonicalSlotProjection();
          S.props.layoutProp(S.avatar.getCameraFraming(), S.camera);
        }
        invalidateBounds();
      }
      return changed;
    }

    function setRenderMode(mode) {
      const next = mode === "bleed" || mode === "roam" ? mode : "docked";
      manualRenderMode = next;
      S.breakout.setManualMode(next);
      if (renderMode === next) return renderMode;
      renderMode = next;
      syncSlotStyleVars();
      refreshChromeBounds();
      if (overlayMode && renderMode === "docked") {
        activeScissorRect = C.vrmOverlayMath.clampRectToChrome(anchorRect, readChromeBounds());
      }
      invalidateBounds();
      return renderMode;
    }

    function setBleedPadding(pad) {
      if (typeof pad === "number" && Number.isFinite(pad)) {
        const v = Math.max(0, Math.round(pad));
        bleedPadding = { top: v, right: v, bottom: v, left: v };
      } else if (pad && typeof pad === "object") {
        bleedPadding = {
          top: Number.isFinite(pad.top) ? Math.max(0, Math.round(pad.top)) : bleedPadding.top,
          right: Number.isFinite(pad.right) ? Math.max(0, Math.round(pad.right)) : bleedPadding.right,
          bottom: Number.isFinite(pad.bottom) ? Math.max(0, Math.round(pad.bottom)) : bleedPadding.bottom,
          left: Number.isFinite(pad.left) ? Math.max(0, Math.round(pad.left)) : bleedPadding.left
        };
      }
      return { ...bleedPadding };
    }

    function getRenderMetrics() {
      return {
        overlayMode,
        mode: renderMode,
        viewport: { ...viewport },
        anchorRect: { ...anchorRect },
        scissorRect: { ...activeScissorRect },
        prevScissorRect: prevScissorRect ? { ...prevScissorRect } : null,
        bleedPadding: { ...bleedPadding },
        viewportResizeCount,
        anchorUpdateCount,
        shrinkClearCount,
        topbarHeight: lastTopbarH,
        botbarHeight: lastBotbarH,
        supersample: {
          active: ssActive,
          width: ssWidth,
          height: ssHeight,
          samples: ssSamples,
          scale: ssScaleApplied,
          createCount: ssTargetCreateCount,
          resizeCount: ssTargetResizeCount,
          disposeCount: ssTargetDisposeCount
        }
      };
    }

    function resize(w, h, nextDpr) {
      if (overlayMode) {
        if (Number.isFinite(nextDpr) && nextDpr > 0 && clampDpr(nextDpr) !== viewport.dpr) {
          setViewport(viewport.width, viewport.height, nextDpr);
        }
        if (Number.isFinite(w) && w > 0 && Number.isFinite(h) && h > 0) {
          setAnchorRect({ left: anchorRect.left, top: anchorRect.top, width: w, height: h });
        }
        return;
      }
      const prevAspect = width / Math.max(1, height);
      if (Number.isFinite(w) && w > 0) width = w;
      if (Number.isFinite(h) && h > 0) height = h;
      if (Number.isFinite(nextDpr) && nextDpr > 0) dpr = nextDpr;
      viewport = { width, height, dpr: clampDpr(dpr) };
      anchorRect = normalizeAnchorRect({ left: 0, top: 0, width, height });
      activeScissorRect = { left: 0, top: 0, width: anchorRect.width, height: anchorRect.height };
      applyViewportResize();
      const nextAspect = width / Math.max(1, height);
      if (S.vrm && Math.abs(nextAspect - prevAspect) > 0.01) S.avatar.autoFrameBust(S.vrm);
      else if (S.vrm && S.props) S.props.layoutProp(S.avatar.getCameraFraming(), S.camera);
      invalidateBounds();
    }

    // Scene-lighting redraw: one coalesced write-phase (rAF fallback) frame that
    // never advances clip/spring state; S.vrmLease accounts the pending frame.
    let lightingFrame = 0, lightingJob = null, lightingPending = false;
    function syncLightingResources() {
      const lease = S.vrmLease;
      lease?.setResources({ raf: !S.disposed && lease.isActive() && (lightingFrame || lightingJob) ? 1 : 0, timers: 0, listeners: 0 });
    }
    function lightingBlocked() {
      return S.disposed || S.paused || S.docHidden || S.contextLost || !S.renderer ||
        S.container?.ownerDocument?.hidden || (S.vrmLease && !S.vrmLease.isActive());
    }
    function cancelLighting() {
      lightingPending = false;
      lightingJob?.cancel?.();
      lightingJob = null;
      if (lightingFrame) cancelAnimationFrame(lightingFrame);
      lightingFrame = 0;
      syncLightingResources();
    }
    function redrawSceneLighting() {
      lightingPending = false;
      lightingJob = null;
      lightingFrame = 0;
      syncLightingResources();
      if (lightingBlocked() || !S.vrm) return;
      const { rect, bounds } = computeActiveScissorRect();
      renderFrame(rect, bounds);
    }
    function requestLightingRedraw() {
      if (lightingBlocked() || lightingFrame || lightingJob) return;
      if (window.wsWritePhase) {
        lightingPending = true;
        lightingJob = window.wsWritePhase(redrawSceneLighting, { owner: "companion-vrm", key: "lighting" });
        if (!lightingPending || !lightingJob?.queued) { lightingPending = false; lightingJob = null; }
      } else lightingFrame = requestAnimationFrame(redrawSceneLighting);
      syncLightingResources();
    }

    return {
      invalidateBounds,
      markLaptopBoundsDirty,
      resetVrmBounds,
      normalizeAnchorRect,
      refreshChromeBounds,
      readChromeBounds,
      syncSlotStyleVars,
      applyAsymmetricProjection,
      applyCanonicalSlotProjection,
      computeActiveScissorRect,
      beginFrameScissor,
      renderFrame,
      disposeSupersampleResources,
      syncFxCanvasSize,
      applyViewportResize,
      applyBreakoutWorldOffset,
      applyBreakoutTransition,
      applyTriggeredRenderMode,
      resetOnRendererDispose,
      resetScissorState,
      initMountViewport,
      updateCharacterBounds,
      syncCharBoundsAfterRender,
      updateLaptopBounds,
      syncLaptopBoundsIfDirty,
      getLaptopBounds,
      getCharacterBounds,
      getHeadAnchor,
      raycastAt,
      abortBreakoutViewport,
      setViewport,
      setAnchorRect,
      setRenderMode,
      setBleedPadding,
      getRenderMode: () => renderMode,
      getManualRenderMode: () => manualRenderMode,
      setManualRenderMode: m => { manualRenderMode = m; },
      getAnchorRect: () => anchorRect,
      getDimensions: () => ({ width, height, dpr, overlayMode, viewport }),
      getRenderMetrics,
      requestLightingRedraw,
      cancelLighting,
      syncLightingResources,
      resize
    };
  }

  C.MAX_STAGE_DPR = MAX_STAGE_DPR;
  C.vrmViewport = { create, snapCssToDevicePixel, clampDpr, MAX_STAGE_DPR, SS_DPR_THRESHOLD, SS_TARGET_DPR, SS_MAX_SAMPLES, SS_BLIT_VERT, SS_BLIT_FRAG };
})(window.WsCompanion);
