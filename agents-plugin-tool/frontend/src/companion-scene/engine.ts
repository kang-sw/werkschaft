import type { Three, RenderTarget, TargetOptions, Scene, Camera, Material, Object3D } from "./three-types.ts";
import type { Quality, PostSettings, ShadowSpec } from "./types.ts";
import { FS_VERT, createSharedUniforms } from "./glsl.ts";
import { PREFILTER, DOWN, UP, RAY_SRC, RAY_BLUR, STREAK, COMPOSITE } from "./post-shaders.ts";
import { QUALITY, backingScissor, createShadowInvalidator, type ClipRect } from "./quality.ts";

export function createEngine(THREE: Three, canvas: HTMLCanvasElement, initialQuality: Quality) {
  const renderer = new THREE.WebGLRenderer({
    canvas, antialias: false, alpha: false, depth: true, stencil: false,
    powerPreference: 'high-performance', preserveDrawingBuffer: false,
  });
  renderer.outputColorSpace = THREE.LinearSRGBColorSpace;
  renderer.toneMapping = THREE.NoToneMapping;
  renderer.setClearColor(0x000000, 0);
  renderer.shadowMap.enabled = false;
  const gl = renderer.getContext();
  const maxSamples = Math.max(0, Math.min(4, Number(gl.getParameter(gl.MAX_SAMPLES)) || 0));
  const floatBuffers = !!gl.getExtension("EXT_color_buffer_float");
  let quality = initialQuality, disposed = false, shadowRenders = 0;
  const shared = createSharedUniforms(THREE);
  const targets = new Set<RenderTarget>();
  const shadows = createShadowInvalidator();
  renderer.info.autoReset = false;
  // World ShaderMaterials receive output chunks on first use; tone mapping
  // is enabled only while bypassing HDR post.


  const quadGeo = new THREE.BufferGeometry();
  quadGeo.setAttribute('position', new THREE.BufferAttribute(new Float32Array([-1, -1, 0, 3, -1, 0, -1, 3, 0]), 3));
  const quadMaterial = new THREE.ShaderMaterial({ vertexShader: FS_VERT, fragmentShader: DOWN });
  const quad = new THREE.Mesh(quadGeo, quadMaterial);
  quad.frustumCulled = false;
  const quadScene = new THREE.Scene();
  const resolveScene = new THREE.Scene();
  quadScene.add(quad);
  const quadCam = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);

  const passMat = <U extends import("./three-types.ts").UniformMap>(fragmentShader: string, uniforms: U) => new THREE.ShaderMaterial({
    vertexShader: FS_VERT, fragmentShader, uniforms, depthTest: false, depthWrite: false,
  });
  const v2 = () => ({ value: new THREE.Vector2() });
  const M = {
    prefilter: passMat(PREFILTER, { tSrc: { value: null as import("./three-types.ts").Texture | null }, uTexel: v2(), uThreshold: { value: 1.1 }, uKnee: { value: 0.6 } }),
    down: passMat(DOWN, { tSrc: { value: null as import("./three-types.ts").Texture | null }, uTexel: v2() }),
    up: passMat(UP, { tLow: { value: null as import("./three-types.ts").Texture | null }, tCur: { value: null as import("./three-types.ts").Texture | null }, uTexel: v2(), uRadius: { value: 1.0 } }),
    raySrc: passMat(RAY_SRC, { tSrc: { value: null as import("./three-types.ts").Texture | null }, uSun: v2(), uAspect: { value: 1 }, uTexel: v2() }),
    rayBlur: passMat(RAY_BLUR, { tSrc: { value: null as import("./three-types.ts").Texture | null }, uSun: v2(), uDensity: { value: 0.9 }, uDecay: { value: 0.965 }, uWeight: { value: 1.0 } }),
    streak: passMat(STREAK, { tSrc: { value: null as import("./three-types.ts").Texture | null }, uTexel: v2(), uStep: { value: 1 }, uThreshold: { value: 0 } }),
    composite: passMat(COMPOSITE, {
      tScene: { value: null as import("./three-types.ts").Texture | null }, tBloom: { value: null as import("./three-types.ts").Texture | null }, tRays: { value: null as import("./three-types.ts").Texture | null }, tStreak: { value: null as import("./three-types.ts").Texture | null }, tGhost: { value: null as import("./three-types.ts").Texture | null },
      uExposure: { value: 1 }, uBloomStr: { value: 0.06 }, uRayStr: { value: 0.6 }, uStreakStr: { value: 0.05 }, uGhostStr: { value: 0.02 },
      uStylize: { value: 0.25 }, uTime: { value: 0 }, uVignette: { value: 0.22 }, uGrain: { value: 0.018 }, uSat: { value: 1.1 }, uFade: { value: 1 }, uCA: { value: 0.006 },
      uRayColor: { value: new THREE.Vector3(1, 0.9, 0.75) }, uGradeShadow: { value: new THREE.Vector3(-0.01, 0.0, 0.03) },
      uGradeHigh: { value: new THREE.Vector3(0.02, 0.01, -0.02) }, uGradeGain: { value: new THREE.Vector3(1, 1, 1) }, uContrast: { value: 1.04 },
      uSun: v2(), uSunVis: { value: 0 }, uAspect: { value: 1 },
    }),
  };


  const post: PostSettings = {
    exposure: 1, bloom: 0.06, threshold: 1.1, rays: 0.6, streak: 0.05, ghost: 0.02, stylize: 0.25,
    vignette: 0.22, grain: 0.018, sat: 1.1, ca: 0.006, fade: 1, contrast: 1.04,
    rayColor: [1, 0.9, 0.75], gradeShadow: [-0.01, 0, 0.03], gradeHigh: [0.02, 0.01, -0.02], gradeGain: [1, 1, 1],
    sunUV: [0.5, 0.5], sunVis: 0,
  };
  const size = { w: 1, h: 1, pr: 1, W: 1, H: 1 };
  let hdr: RenderTarget | null = null;
  let down: RenderTarget[] = [], up: RenderTarget[] = [];
  let rayA: RenderTarget | null = null, rayB: RenderTarget | null = null;
  let stA: RenderTarget | null = null, stB: RenderTarget | null = null;
  let postTargets: RenderTarget[] = [];
  const rtOpts = (extra: TargetOptions = {}): TargetOptions => ({
    type: floatBuffers ? THREE.HalfFloatType : THREE.UnsignedByteType,
    format: THREE.RGBAFormat, minFilter: THREE.LinearFilter, magFilter: THREE.LinearFilter,
    depthBuffer: false, stencilBuffer: false, generateMipmaps: false, ...extra,
  });
  function createRenderTarget(w: number, h: number, options: TargetOptions = {}): RenderTarget {
    const target = new THREE.WebGLRenderTarget(w, h, rtOpts(options));
    targets.add(target);
    // Count and release even if scene code calls target.dispose() directly.
    const original = target.dispose.bind(target);
    target.dispose = () => {
      if (!targets.delete(target)) return;
      target.depthTexture?.dispose();
      target.texture.dispose();
      original();
    };
    return target;
  }
  function releaseRenderTarget(target: RenderTarget) { target.dispose(); }
  function disposeTargets() {
    for (const target of postTargets) target.dispose();
    postTargets = []; down = []; up = []; hdr = rayA = rayB = stA = stB = null;
  }
  function allocTargets() {
    disposeTargets();
    // Extension failure deliberately goes directly to tone mapping, with no HDR targets.
    if (!floatBuffers || quality === "low") return;
    const rt = (w: number, h: number, options: TargetOptions = {}) => {
      const target = createRenderTarget(w, h, options); postTargets.push(target); return target;
    };
    hdr = rt(size.W, size.H, { depthBuffer: true, samples: Math.min(maxSamples, QUALITY[quality].msaa) });
    let w = size.W, h = size.H;
    for (let i = 0; i < QUALITY[quality].bloom; i++) {
      w = Math.max(1, w >> 1); h = Math.max(1, h >> 1);
      down.push(rt(w, h));
      if (i < QUALITY[quality].bloom - 1) up.push(rt(w, h));
    }
    const qw = Math.max(1, size.W >> 2), qh = Math.max(1, size.H >> 2);
    rayA = rt(qw, qh); rayB = rt(qw, qh); stA = rt(qw, qh); stB = rt(qw, qh);
  }
  function setSize(cssW: number, cssH: number, pr: number) {
    const W = Math.max(1, Math.round(cssW * pr)), H = Math.max(1, Math.round(cssH * pr));
    if (W === size.W && H === size.H && pr === size.pr && cssW === size.w && cssH === size.h) return false;
    Object.assign(size, { w: cssW, h: cssH, pr, W, H });
    renderer.setPixelRatio(pr); renderer.setSize(cssW, cssH, false);
    allocTargets();
    return true;
  }
  function pass(mat: Material, target: RenderTarget | null) {
    quad.material = mat; renderer.setRenderTarget(target); renderer.render(quadScene, quadCam);
  }
  const prepared = new WeakSet<Material>();
  function prepareOutput(scene: Scene) {
    scene.traverse(o => {
      if (!o.material) return;
      for (const mat of Array.isArray(o.material) ? o.material : [o.material]) {
        if (prepared.has(mat) || !("fragmentShader" in mat) || typeof mat.fragmentShader !== "string") continue;
        // Custom world shaders write linear HDR; only the direct renderer enables
        // Three's tone mapping/output conversion. Post materials never enter here.
        const end = mat.fragmentShader.lastIndexOf("}");
        if (end >= 0) {
          mat.fragmentShader = mat.fragmentShader.slice(0, end) + "\n#include <tonemapping_fragment>\n#include <colorspace_fragment>\n" + mat.fragmentShader.slice(end);
          mat.needsUpdate = true;
        }
        prepared.add(mat);
      }
    });
  }
  function renderTo(target: RenderTarget | null, scene: Scene, camera: Camera, clear = true) {
    prepareOutput(scene);
    renderer.setRenderTarget(target);
    if (clear) { renderer.setClearColor(0x000000, 0); renderer.clear(true, true, false); }
    renderer.render(scene, camera);
  }
  // `clip` is the visible slice of the bay in CSS px (top-left origin). Pixels
  // outside it are scrolled out of the rail and never drawn: the exact slice
  // bounds the final composite, and the HDR scene pass keeps a margin so the
  // bloom/ray taps near the cut still see lit pixels.
  // The composite keeps an overscan so a compositor scroll that outruns the next
  // draw never exposes an undrawn edge; the HDR pass adds the bloom footprint.
  const COMPOSITE_MARGIN_CSS = 64, SCENE_MARGIN_CSS = COMPOSITE_MARGIN_CSS + 32;
  function render(scene: Scene, camera: Camera, time: number, clip?: ClipRect | null) {
    renderer.toneMapping = THREE.NoToneMapping;
    renderer.outputColorSpace = THREE.LinearSRGBColorSpace;
    const visibleSlice = backingScissor(clip, size.pr, size.W, size.H);
    if (visibleSlice?.empty) return;
    const exact = visibleSlice && backingScissor(clip, size.pr, size.W, size.H, COMPOSITE_MARGIN_CSS);
    const withScissor = (s: { x: number; bottom: number; w: number; h: number } | null, draw: () => void) => {
      if (!s) { draw(); return; }
      renderer.setScissor(s.x / size.pr + 1e-6, s.bottom / size.pr + 1e-6, s.w / size.pr, s.h / size.pr);
      renderer.setScissorTest(true);
      try { draw(); } finally { renderer.setScissorTest(false); }
    };
    if (!hdr || !rayA || !rayB || !stA || !stB) {
      renderer.toneMapping = THREE.AgXToneMapping;
      renderer.toneMappingExposure = post.exposure;
      renderer.outputColorSpace = THREE.SRGBColorSpace;
      withScissor(exact, () => renderTo(null, scene, camera));
      return;
    }
    const wide = backingScissor(clip, size.pr, size.W, size.H, SCENE_MARGIN_CSS);
    try {
      // Clear the whole target first so pixels outside the scissor never carry
      // luminance from an earlier scroll offset into the bloom/ray/streak taps.
      hdr.scissorTest = false;
      renderer.setRenderTarget(hdr); renderer.setClearColor(0x000000, 0); renderer.clear(true, true, false);
      if (wide) { hdr.scissor.set(wide.x, wide.bottom, wide.w, wide.h); hdr.scissorTest = true; }
      renderTo(hdr, scene, camera, false);
    } finally { hdr.scissorTest = false; }
    // Three resolves an MSAA target (blitFramebuffer, which honors the GL scissor
    // test) at the end of every render() into the still-scissored target, so
    // hdr.texture outside the slice would keep stale luminance. Re-resolve the
    // whole, fully cleared renderbuffer with the scissor off: an empty scene,
    // autoClear off, draws nothing and only performs the unscissored blit.
    if (wide && hdr.samples > 0) {
      const auto = renderer.autoClear;
      renderer.autoClear = false;
      try { renderer.setRenderTarget(hdr); renderer.render(resolveScene, camera); } finally { renderer.autoClear = auto; }
    }
    // Bloom chain.
    M.prefilter.uniforms.tSrc.value = hdr.texture;
    M.prefilter.uniforms.uTexel.value.set(1 / size.W, 1 / size.H);
    M.prefilter.uniforms.uThreshold.value = post.threshold;
    pass(M.prefilter, down[0]!);
    for (let i = 1; i < down.length; i++) {
      M.down.uniforms.tSrc.value = down[i - 1]!.texture;
      M.down.uniforms.uTexel.value.set(1 / down[i - 1]!.width, 1 / down[i - 1]!.height);
      pass(M.down, down[i]!);
    }
    let low = down[down.length - 1]!;
    for (let i = up.length - 1; i >= 0; i--) {
      M.up.uniforms.tLow.value = low.texture;
      M.up.uniforms.tCur.value = down[i]!.texture;
      M.up.uniforms.uTexel.value.set(1 / low.width, 1 / low.height);
      pass(M.up, up[i]!);
      low = up[i]!;
    }
    const bloomTex = up[0]!.texture;

    // Sun shafts.
    const aspect = size.W / size.H;
    if ((quality === "high" || post.sunVis > 0.001) && post.rays > 0.001) {
      M.raySrc.uniforms.tSrc.value = hdr.texture;
      M.raySrc.uniforms.uSun.value.set(post.sunUV[0]!, post.sunUV[1]!);
      M.raySrc.uniforms.uAspect.value = aspect;
      M.raySrc.uniforms.uTexel.value.set(1 / size.W, 1 / size.H);
      pass(M.raySrc, rayA);
      M.rayBlur.uniforms.uSun.value.set(post.sunUV[0]!, post.sunUV[1]!);
      M.rayBlur.uniforms.tSrc.value = rayA.texture; M.rayBlur.uniforms.uDensity.value = 0.55; M.rayBlur.uniforms.uDecay.value = 0.975; M.rayBlur.uniforms.uWeight.value = 1.6;
      pass(M.rayBlur, rayB);
      M.rayBlur.uniforms.tSrc.value = rayB.texture; M.rayBlur.uniforms.uDensity.value = 0.95; M.rayBlur.uniforms.uDecay.value = 0.968; M.rayBlur.uniforms.uWeight.value = 1.5;
      pass(M.rayBlur, rayA);
    } else {
      renderer.setRenderTarget(rayA); renderer.clear(true, false, false);
    }

    // Balanced skips optical effects when the sun is not visible.
    const optical = quality === "high" || post.sunVis > 0.001;
    if (optical) {
    // Anamorphic streak from the quarter-res bloom level.
    M.streak.uniforms.uTexel.value.set(1 / stA.width, 1 / stA.height);
    M.streak.uniforms.tSrc.value = down[1]!.texture; M.streak.uniforms.uStep.value = 1.0; M.streak.uniforms.uThreshold.value = 1.4;
    pass(M.streak, stA);
    M.streak.uniforms.uThreshold.value = 0;
    M.streak.uniforms.tSrc.value = stA.texture; M.streak.uniforms.uStep.value = 3.5;
    pass(M.streak, stB);
    M.streak.uniforms.tSrc.value = stB.texture; M.streak.uniforms.uStep.value = 11.0;
    pass(M.streak, stA);

    } else { renderer.setRenderTarget(stA); renderer.clear(true, false, false); }
    const cu = M.composite.uniforms;
    cu.tScene.value = hdr.texture; cu.tBloom.value = bloomTex; cu.tRays.value = rayA.texture; cu.tStreak.value = stA.texture; cu.tGhost.value = down[2]!.texture;
    cu.uExposure.value = post.exposure; cu.uBloomStr.value = post.bloom; cu.uRayStr.value = post.rays; cu.uStreakStr.value = post.streak; cu.uGhostStr.value = quality === "high" ? post.ghost : 0;
    cu.uStylize.value = post.stylize; cu.uTime.value = time; cu.uVignette.value = post.vignette; cu.uGrain.value = post.grain; cu.uSat.value = post.sat;
    cu.uFade.value = post.fade; cu.uCA.value = post.ca; cu.uContrast.value = post.contrast;
    cu.uRayColor.value.fromArray(post.rayColor); cu.uGradeShadow.value.fromArray(post.gradeShadow); cu.uGradeHigh.value.fromArray(post.gradeHigh); cu.uGradeGain.value.fromArray(post.gradeGain);
    cu.uSun.value.set(post.sunUV[0]!, post.sunUV[1]!); cu.uSunVis.value = post.sunVis; cu.uAspect.value = aspect;
    withScissor(exact, () => pass(M.composite, null));
  }


  const BIAS = new THREE.Matrix4().set(0.5,0,0,0.5, 0,0.5,0,0.5, 0,0,0.5,0.5, 0,0,0,1);
  function createShadowCascade(sizePx: number) {
    const depthTexture = new THREE.DepthTexture(sizePx, sizePx);
    depthTexture.type = THREE.FloatType;
    depthTexture.minFilter = THREE.NearestFilter; depthTexture.magFilter = THREE.NearestFilter;
    const rt = createRenderTarget(sizePx, sizePx, {
      depthTexture, depthBuffer: true, type: THREE.UnsignedByteType, format: THREE.RedFormat,
      minFilter: THREE.NearestFilter, magFilter: THREE.NearestFilter,
    });
    const cam = new THREE.OrthographicCamera(-1,1,1,-1,0.5,100), matrix = new THREE.Matrix4();
    return { rt, cam, matrix, size: sizePx, worldTexel: 1 };
  }
  type Cascade = ReturnType<typeof createShadowCascade>;
  let cascades: Cascade[] = [];
  let specs: readonly ShadowSpec[] = [];
  const blank = createShadowCascade(1);
  function clearBlank() {
    renderer.setRenderTarget(blank.rt); renderer.setClearColor(0xffffff,1); renderer.clear(true,true,false);
    renderer.setClearColor(0x000000,0); renderer.setRenderTarget(null);
  }
  clearBlank();
  shared.uShadowMap0.value = shared.uShadowMap1.value = blank.rt.depthTexture;
  function setShadows(next: readonly ShadowSpec[]) {
    cascades.forEach(c => c.rt.dispose());
    specs = next;
    cascades = QUALITY[quality].cascades.slice(0, next.length).map(createShadowCascade);
    shared.uShadowOn.value = 0;
    shared.uShadowMap0.value = shared.uShadowMap1.value = blank.rt.depthTexture;
    shadows.invalidate();
  }
  function renderShadow(scene: Scene, cascade: Cascade) {
    const swapped: [Object3D, Material | Material[] | undefined][] = [], hidden: Object3D[] = [];
    const previous = renderer.getRenderTarget();
    try {
      scene.traverse(o => {
        if (!(o.isMesh || o.isPoints || o.isLine || o.isSprite) || !o.visible) return;
        const depth = o.userData.depthMat;
        if (depth && o.userData.castShadow !== false) { swapped.push([o, o.material]); o.material = depth as Material; }
        else { hidden.push(o); o.visible = false; }
      });
      renderer.setRenderTarget(cascade.rt); renderer.setClearColor(0xffffff,1); renderer.clear(true,true,false);
      renderer.render(scene,cascade.cam); shadowRenders++;
    } finally {
      for (const [o, mat] of swapped) o.material = mat;
      for (const o of hidden) o.visible = true;
      renderer.setClearColor(0x000000,0); renderer.setRenderTarget(previous);
    }
  }
  function updateShadows(scene: Scene) {
    const sun = shared.uSunDir.value;
    shared.uShadowOn.value = sun.y > 0.02 && cascades.length ? 1 : 0;
    if (!shadows.shouldRender(sun) || !cascades.length) return;
    for (let i = 0; i < cascades.length; i++) {
      const c = cascades[i]!, spec = specs[i]!, cam = c.cam;
      cam.left = cam.bottom = -spec.radius; cam.right = cam.top = spec.radius;
      cam.near = 1; cam.far = spec.range;
      cam.position.copy(spec.center).addScaledVector(sun, spec.range * 0.5);
      cam.up.set(0,1,0); if (Math.abs(sun.y) > 0.98) cam.up.set(0,0,1);
      cam.lookAt(spec.center); cam.updateProjectionMatrix(); cam.updateMatrixWorld(true);
      c.matrix.multiplyMatrices(BIAS, cam.projectionMatrix).multiply(cam.matrixWorldInverse);
      c.worldTexel = spec.radius * 2 / c.size;
      renderShadow(scene,c);
    }
    const c0 = cascades[0]!, c1 = cascades[1] ?? c0, s0 = specs[0]!, s1 = specs[1] ?? s0;
    shared.uShadowMap0.value = c0.rt.depthTexture; shared.uShadowMap1.value = c1.rt.depthTexture;
    shared.uShadowMatrix0.value.copy(c0.matrix); shared.uShadowMatrix1.value.copy(c1.matrix);
    shared.uShadowParams.value.set(s0.bias/s0.range,s1.bias/s1.range,1/c0.size,1/c1.size);
    shared.uShadowParams2.value.set(c0.worldTexel,c1.worldTexel,cascades.length,0);
  }
  function setQuality(next: Quality) {
    if (next === quality) return;
    quality = next; allocTargets(); setShadows(specs);
  }
  function restore() {
    renderer.resetState(); clearBlank(); shadows.invalidate();
  }
  function dispose() {
    if (disposed) return;
    disposed = true;
    for (const target of targets) target.dispose();
    Object.values(M).forEach(mat => mat.dispose());
    quadMaterial.dispose(); quadGeo.dispose(); renderer.dispose();
    gl.getExtension("WEBGL_lose_context")?.loseContext();
  }
  allocTargets();
  return {
    renderer, gl, shared, post, size, setSize, render, renderTo,
    createRenderTarget, releaseRenderTarget, setQuality, setShadows, updateShadows,
    invalidateShadows: shadows.invalidate, restore, dispose,
    get quality() { return quality; }, get hdr() { return floatBuffers && quality !== "low"; },
    get shadowRenders() { return shadowRenders; }, get renderTargets() { return targets.size; },
  };
}
