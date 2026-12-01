import type { Three, Scene, RenderTarget } from "../three-types.ts";
import type { EngineApi, BeforeRender, SceneSize, Quality } from "../types.ts";
import type { createShaders } from "./shaders.ts";

// The scene owns this target; the engine counts it with its other GPU targets.
// Size changes occur only on resize/quality changes, never on render ticks.
export function createWater(THREE: Three, api: EngineApi, scene: Scene, shaders: ReturnType<typeof createShaders>, quality: Quality) {
  let target: RenderTarget | null = null, disposed = false;
  const U = {
    ...api.shared, uRefl: { value: null as RenderTarget["texture"] | null },
    uReflMat: { value: new THREE.Matrix4() }, uReflOn: { value: 0 },
  };
  const water = new THREE.Mesh(
    new THREE.PlaneGeometry(1000, 1700).rotateX(-Math.PI / 2).translate(-40, 0, -600),
    new THREE.ShaderMaterial({ uniforms: U, vertexShader: shaders.WATER_VERT, fragmentShader: shaders.WATER_FRAG }),
  );
  water.name = "glacial-water"; water.frustumCulled = false; scene.add(water);
  const camera = new THREE.PerspectiveCamera();
  camera.layers.set(0); // Camera-following particles never enter the reflection.
  const forward = new THREE.Vector3(), up = new THREE.Vector3(), look = new THREE.Vector3();
  const clearColor = new THREE.Color();
  const bias = new THREE.Matrix4().set(0.5, 0, 0, 0.5, 0, 0.5, 0, 0.5, 0, 0, 0.5, 0.5, 0, 0, 0, 1);

  function release() {
    if (target) api.releaseRenderTarget(target);
    target = null; U.uRefl.value = null; U.uReflOn.value = 0;
  }
  function resize(size: Readonly<SceneSize>, tier: Quality) {
    if (disposed) return;
    const dimensions = api.reflectionSize(size.W, size.H, tier);
    // Without float color buffers the engine uses direct tone mapping. The
    // analytic sky/turquoise body remains usable without an HDR reflection.
    if (!dimensions || !api.hdr) { release(); return; }
    if (target?.width === dimensions.width && target.height === dimensions.height) return;
    // Three's setSize() calls dispose() internally; engine targets use that
    // method as final ownership release. Replace only when dimensions change.
    release();
    target = api.createRenderTarget(dimensions.width, dimensions.height, { depthBuffer: true });
    U.uRefl.value = target.texture; U.uReflOn.value = 0;
  }
  function beforeRender(frame: BeforeRender) {
    if (disposed || !target || frame.camera.position.y < 0.05) { U.uReflOn.value = 0; return; }
    const source = frame.camera, renderer = frame.renderer;
    camera.projectionMatrix.copy(source.projectionMatrix);
    camera.projectionMatrixInverse.copy(source.projectionMatrixInverse);
    camera.near = source.near; camera.far = source.far;
    camera.position.set(source.position.x, -source.position.y, source.position.z);
    forward.set(0, 0, -1).applyQuaternion(source.quaternion); forward.y = -forward.y;
    up.set(0, 1, 0).applyQuaternion(source.quaternion); up.y = -up.y;
    camera.up.copy(up); camera.lookAt(look.copy(camera.position).add(forward)); camera.updateMatrixWorld(true);
    const previousTarget = renderer.getRenderTarget(), previousClip = api.shared.uClipReflect.value;
    const visible = water.visible, colorSpace = renderer.outputColorSpace;
    const mapping = renderer.toneMapping, exposure = renderer.toneMappingExposure, autoClear = renderer.autoClear;
    renderer.getClearColor(clearColor); const alpha = renderer.getClearAlpha();
    try {
      water.visible = false; api.shared.uClipReflect.value = 1;
      renderer.toneMapping = THREE.NoToneMapping; renderer.outputColorSpace = THREE.LinearSRGBColorSpace;
      api.renderTo(target, scene, camera, true);
      U.uReflMat.value.copy(bias).multiply(camera.projectionMatrix).multiply(camera.matrixWorldInverse);
      U.uReflOn.value = 1;
    } finally {
      water.visible = visible; api.shared.uClipReflect.value = previousClip;
      renderer.setRenderTarget(previousTarget); renderer.setClearColor(clearColor, alpha);
      renderer.toneMapping = mapping; renderer.toneMappingExposure = exposure;
      renderer.outputColorSpace = colorSpace; renderer.autoClear = autoClear;
    }
  }
  // Delay allocation until construction is complete so factory cleanup owns it.
  // The controller calls resize again with the measured dock size on mount.
  try { resize(api.size, quality); }
  catch (error) { release(); throw error; }
  return {
    resize, beforeRender,
    dispose() { if (disposed) return; disposed = true; release(); },
  };
}
