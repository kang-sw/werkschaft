/** Structural Three.js boundary: the stage supplies its already-loaded runtime. */
export interface CaptureVector {
  x: number; y: number; z: number;
  clone(): CaptureVector;
  copy(value: CaptureVector): CaptureVector;
  set(x: number, y: number, z: number): CaptureVector;
}
export interface CaptureObject {
  visible: boolean;
  parent?: CaptureObject | null;
  isMesh?: boolean;
  isSkinnedMesh?: boolean;
  isGridHelper?: boolean;
  isTransformControls?: boolean;
  userData?: Record<string, unknown>;
  material?: { visible?: boolean; opacity?: number } | { visible?: boolean; opacity?: number }[];
  traverse(visit: (object: CaptureObject) => void): void;
  updateMatrixWorld(force: boolean): void;
}
export interface CaptureCamera {
  position: CaptureVector;
  up: CaptureVector;
  fov?: number;
  aspect?: number;
  clone(): CaptureCamera;
  lookAt(target: CaptureVector): void;
  updateProjectionMatrix(): void;
  updateMatrixWorld(force: boolean): void;
}
interface Rectangle { x: number; y: number; z: number; w: number }
interface Target { viewport: Rectangle & { set(x: number, y: number, width: number, height: number): void }; dispose(): void }
interface Color {}
export interface CaptureRenderer {
  autoClear: boolean;
  getRenderTarget(): Target | null;
  getActiveCubeFace?(): number;
  getActiveMipmapLevel?(): number;
  getViewport(rect: Rectangle): Rectangle;
  getScissor(rect: Rectangle): Rectangle;
  getScissorTest(): boolean;
  getClearColor(color: Color): Color;
  getClearAlpha(): number;
  setRenderTarget(target: Target | null, face?: number, level?: number): void;
  setViewport(x: number, y: number, width: number, height: number): void;
  setScissor(x: number, y: number, width: number, height: number): void;
  setScissorTest(on: boolean): void;
  setClearColor(color: Color | number, alpha: number): void;
  clear(): void;
  render(scene: CaptureObject, camera: CaptureCamera): void;
  readRenderTargetPixels(target: Target, x: number, y: number, width: number, height: number, pixels: Uint8Array): void;
}
export interface CaptureThree {
  Vector2: new (x: number, y: number) => object;
  Vector3: new (x?: number, y?: number, z?: number) => CaptureVector;
  Vector4: new () => Rectangle;
  Color: new () => Color;
  Box3: new () => {
    setFromObject(root: CaptureObject, precise?: boolean): { getCenter(out: CaptureVector): CaptureVector; getSize(out: CaptureVector): CaptureVector; isEmpty(): boolean };
  };
  Raycaster: new () => {
    setFromCamera(center: object, camera: CaptureCamera): void;
    intersectObjects(meshes: CaptureObject[], recursive: boolean): { distance: number; point: CaptureVector }[];
  };
  OrthographicCamera: new (left: number, right: number, top: number, bottom: number, near: number, far: number) => CaptureCamera;
  WebGLRenderTarget: new (width: number, height: number) => Target;
  MathUtils: { degToRad(value: number): number };
}
export interface QuadCaptureInputs {
  THREE: CaptureThree;
  renderer: CaptureRenderer;
  scene: CaptureObject;
  camera: CaptureCamera;
  orbit: { target: CaptureVector };
  model: CaptureObject;
  props: readonly CaptureObject[];
  helpers: readonly CaptureObject[];
}
export interface QuadCaptureOptions {
  hideProps?: boolean;
  clipKey?: string;
  playheadS?: number;
  /** Translated captions: Current Perspective, Front, Side, Top, No Props. */
  labels: readonly [string, string, string, string, string];
  document?: Pick<Document, "createElement">;
}
export interface QuadCaptureResult {
  blob: Blob;
  width: number;
  height: number;
  hideProps: boolean;
  focusSource: "raycast" | "fallback";
}

function visible(object: CaptureObject): boolean {
  for (let current: CaptureObject | null | undefined = object; current; current = current.parent) {
    if (!current.visible || current.isGridHelper || current.isTransformControls ||
      current.userData?.boneHitProxy || current.userData?.studioHitProxy) return false;
  }
  const materials = Array.isArray(object.material) ? object.material : object.material ? [object.material] : [];
  return !materials.length || materials.some(material => material.visible !== false && material.opacity !== 0);
}

/** Positive subject allowlist: no scene traversal can accidentally include editor hit proxies. */
export function captureSubjects(input: QuadCaptureInputs): CaptureObject[] {
  const meshes = new Set<CaptureObject>();
  const add = (root: CaptureObject, model: boolean) => root.traverse(object => {
    if ((model ? object.isSkinnedMesh : object.isMesh) && visible(object)) meshes.add(object);
  });
  add(input.model, true);
  for (const prop of input.props) add(prop, false);
  return [...meshes];
}

export function captureFocus(input: QuadCaptureInputs) {
  const { THREE, model, camera, orbit, scene } = input;
  scene.updateMatrixWorld(true);
  model.updateMatrixWorld(true);
  camera.updateMatrixWorld(true);
  const bounds = new THREE.Box3().setFromObject(model, true);
  const empty = bounds.isEmpty();
  const size = empty ? new THREE.Vector3(.3, 1.7, .3) : bounds.getSize(new THREE.Vector3());
  const fullModelHalfExtent = Math.max(.15, size.x / 2, size.y / 2, size.z / 2);
  const fallback = orbit?.target ?? (empty ? new THREE.Vector3(0, .85, 0) : bounds.getCenter(new THREE.Vector3()));
  const raycaster = new THREE.Raycaster();
  raycaster.setFromCamera(new THREE.Vector2(0, 0), camera);
  const hits = raycaster.intersectObjects(captureSubjects(input), false);
  const hit = hits[0];
  const halfHeight = hit
    ? Math.max(.15, Math.min(fullModelHalfExtent * 1.15,
      hit.distance * Math.tan(THREE.MathUtils.degToRad((camera.fov ?? 26) * .5))))
    : fullModelHalfExtent * 1.15;
  return { point: (hit?.point ?? fallback).clone(), halfHeight, fullModelHalfExtent,
    source: hit ? "raycast" as const : "fallback" as const };
}

/** Synchronous offscreen work completes and restores the live stage before PNG encoding yields. */
export async function captureQuad(input: QuadCaptureInputs, options: QuadCaptureOptions): Promise<QuadCaptureResult> {
  const { THREE, renderer, scene, camera } = input;
  const doc = options.document ?? document;
  const size = 1024, header = 48, tile = 512, imageHeight = 464;
  const canvas = doc.createElement("canvas"); canvas.width = canvas.height = size;
  const context = canvas.getContext("2d");
  const scratch = doc.createElement("canvas"); scratch.width = tile; scratch.height = imageHeight;
  const pixels2d = scratch.getContext("2d");
  if (!context || !pixels2d) throw new Error("2D capture canvas unavailable");
  const restoreCapture = saveCaptureState(input, !!options.hideProps);
  let target: Target | undefined;
  let focusSource: QuadCaptureResult["focusSource"] = "fallback";
  try {
    const focus = captureFocus(input); focusSource = focus.source;
    const [perspective, ...orthographic] = captureCameras(input, focus, tile, imageHeight);
    context.fillStyle = "#16181d"; context.fillRect(0, 0, size, size);
    context.fillStyle = "#e7e7e4"; context.font = "600 18px system-ui";
    context.fillText((options.clipKey || "—") + " · " + (options.playheadS ?? 0).toFixed(2) + "s" +
      (options.hideProps ? " · " + options.labels[4] : ""), 16, 29, size - 32);
    target = new THREE.WebGLRenderTarget(tile, imageHeight);
    const pixels = new Uint8Array(tile * imageHeight * 4);
    const image = pixels2d.createImageData(tile, imageHeight);
    renderer.autoClear = true; renderer.setScissorTest(false);
    for (const [index, view] of [perspective, ...orthographic].entries()) {
      target.viewport.set(0, 0, tile, imageHeight);
      renderer.setRenderTarget(target);
      renderer.setClearColor(0x16181d, 1);
      renderer.clear();
      if (index === 0) {
        const aspect = camera.aspect ?? tile / imageHeight;
        const width = Math.min(tile, imageHeight * aspect), height = Math.min(imageHeight, tile / aspect);
        target.viewport.set((tile - width) / 2, (imageHeight - height) / 2, width, height);
        renderer.setRenderTarget(target);
      }
      renderer.render(scene, view);
      readCaptureTile(renderer, target, tile, imageHeight, pixels, image, pixels2d);
      const x = index % 2 * tile, y = header + Math.floor(index / 2) * 488;
      context.fillStyle = "#a2a6ad"; context.font = "500 14px system-ui";
      context.fillText(options.labels[index]!, x + 12, y + 17);
      context.drawImage(scratch, x, y + 24);
    }
  } finally {
    restoreCapture();
    target?.dispose();
  }
  const blob = await new Promise<Blob>((resolve, reject) => canvas.toBlob(value => value ? resolve(value) : reject(new Error("PNG encoding failed")), "image/png"));
  return { blob, width: size, height: size, hideProps: !!options.hideProps, focusSource };
}

export function captureCameras(input: QuadCaptureInputs, focus: ReturnType<typeof captureFocus>, tile: number, imageHeight: number): [CaptureCamera, ...CaptureCamera[]] {
  const { camera, THREE } = input;
  const perspective = camera.clone();
  // Keep the exact camera pose and field of view; letterbox its live aspect below.
  perspective.updateMatrixWorld(true);
  const distance = Math.max(3, focus.fullModelHalfExtent * 6);
  const orthographic = [[0, 0, distance], [distance, 0, 0], [0, distance, 0]].map((offset, index) => {
    const halfWidth = focus.halfHeight * tile / imageHeight;
    const view = new THREE.OrthographicCamera(-halfWidth, halfWidth, focus.halfHeight, -focus.halfHeight, .01, distance * 4);
    view.position.set(focus.point.x + offset[0]!, focus.point.y + offset[1]!, focus.point.z + offset[2]!);
    if (index === 2) view.up.set(0, 0, -1);
    view.lookAt(focus.point); view.updateProjectionMatrix(); view.updateMatrixWorld(true);
    return view;
  });
  return [perspective, ...orthographic];
}

export function saveCaptureState(input: QuadCaptureInputs, hideProps: boolean) {
  const { THREE, renderer } = input;
  const previous = {
    target: renderer.getRenderTarget(), face: renderer.getActiveCubeFace?.(), level: renderer.getActiveMipmapLevel?.(),
    viewport: renderer.getViewport(new THREE.Vector4()), scissor: renderer.getScissor(new THREE.Vector4()),
    scissorTest: renderer.getScissorTest(), clear: renderer.getClearColor(new THREE.Color()),
    alpha: renderer.getClearAlpha(), autoClear: renderer.autoClear,
  };
  const visibility = new Map([...input.helpers, ...input.props].map(object => [object, object.visible]));
  for (const object of [...input.helpers, ...(hideProps ? input.props : [])]) object.visible = false;
  return () => {
    for (const [object, wasVisible] of visibility) object.visible = wasVisible;
    renderer.setRenderTarget(previous.target, previous.face, previous.level);
    renderer.setViewport(previous.viewport.x, previous.viewport.y, previous.viewport.z, previous.viewport.w);
    renderer.setScissor(previous.scissor.x, previous.scissor.y, previous.scissor.z, previous.scissor.w);
    renderer.setScissorTest(previous.scissorTest);
    renderer.setClearColor(previous.clear, previous.alpha);
    renderer.autoClear = previous.autoClear;
  };
}

export function flipCaptureRows(pixels: Uint8Array, image: ImageData, width: number, height: number) {
  const stride = width * 4;
  for (let y = 0; y < height; y++) image.data.set(pixels.subarray(y * stride, (y + 1) * stride), (height - y - 1) * stride);
}

export function readCaptureTile(renderer: CaptureRenderer, target: Target, width: number, height: number,
  pixels: Uint8Array, image: ImageData, context: CanvasRenderingContext2D) {
  renderer.readRenderTargetPixels(target, 0, 0, width, height, pixels);
  flipCaptureRows(pixels, image, width, height);
  context.putImageData(image, 0, 0);
}
