import { paintBackdrop, resolveBackdrop } from "./backdrop.ts";
import type { BackgroundSpec } from "./backdrop.ts";
import { readSrgbForeground } from "./srgb-composite.ts";
import { drawTraceTile, traceIntervalText } from "./skeletal-trace-render.ts";
import type { TraceRun } from "./skeletal-trace-render.ts";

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
  top?: number; bottom?: number; left?: number; right?: number;
  near?: number; far?: number; zoom?: number;
  fov?: number;
  aspect?: number;
  /** Column-major Three.js matrices, current after updateMatrixWorld/updateProjectionMatrix (skeletal_trace projection). */
  matrixWorldInverse?: { elements: ArrayLike<number> };
  projectionMatrix?: { elements: ArrayLike<number> };
  clone(): CaptureCamera;
  lookAt(target: CaptureVector): void;
  updateProjectionMatrix(): void;
  updateMatrixWorld(force: boolean): void;
}
interface Rectangle { x: number; y: number; z: number; w: number }
export interface Target { isXRRenderTarget?: boolean; texture: { colorSpace: string; internalFormat?: string | null }; viewport: Rectangle & { set(x: number, y: number, width: number, height: number): void }; dispose(): void }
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
  SRGBColorSpace: string;
  WebGLRenderTarget: new (width: number, height: number, options?: { samples: number }) => Target;
  MathUtils: { degToRad(value: number): number };
}
export interface QuadCaptureInputs {
  quadCameras?: Readonly<Record<"perspective" | "front" | "right" | "top", CaptureCamera>> | null;
  THREE: CaptureThree;
  renderer: CaptureRenderer;
  scene: CaptureObject;
  camera: CaptureCamera;
  orbit: { target: CaptureVector };
  model: CaptureObject;
  props: readonly CaptureObject[];
  /** Dynamic renderable-prop inventory, re-read after every evaluator/trace
   * sample because clip-rig props (coffee) are created lazily during
   * evaluation. Falls back to the static `props` snapshot when absent. */
  getProps?: () => readonly CaptureObject[];
  helpers: readonly CaptureObject[];
  /** The loaded VRM's humanoid (normalized bone nodes) for skeletal_trace sampling. */
  humanoid?: CaptureHumanoid;
}
export interface CaptureHumanoid {
  getNormalizedBoneNode(name: string): { getWorldPosition(out: CaptureVector): CaptureVector } | null | undefined;
}
export interface QuadCaptureOptions {
  background?: BackgroundSpec;
  /** Keep the transparent sRGB foreground for the markup layer. */
  foreground?: boolean;
  hideProps?: boolean;
  clipKey?: string;
  playheadS?: number;
  /** Translated captions: Current Perspective, Front, Side, Top, No Props. */
  labels: readonly [string, string, string, string, string];
  document?: Pick<Document, "createElement">;
}
export interface CaptureCaption { text: string; x: number; y: number; font: string; maxWidth?: number }
export interface QuadCaptureResult {
  captions?: CaptureCaption[];
  foreground?: HTMLCanvasElement;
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

/** Current renderable prop inventory: the stage's dynamic getter when
 * supplied, otherwise the static snapshot taken at getCaptureInputs(). */
export function capturePropInventory(input: QuadCaptureInputs): readonly CaptureObject[] {
  return input.getProps?.() ?? input.props;
}

/** Positive subject allowlist: no scene traversal can accidentally include editor hit proxies. */
export function captureSubjects(input: QuadCaptureInputs): CaptureObject[] {
  const meshes = new Set<CaptureObject>();
  const add = (root: CaptureObject, model: boolean) => root.traverse(object => {
    if ((model ? object.isSkinnedMesh : object.isMesh) && visible(object)) meshes.add(object);
  });
  add(input.model, true);
  for (const prop of capturePropInventory(input)) add(prop, false);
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
export async function captureQuad(input: QuadCaptureInputs, options: QuadCaptureOptions, trace?: TraceRun): Promise<QuadCaptureResult> {
  const { THREE, renderer, scene, camera } = input;
  const doc = options.document ?? document;
  const size = 1024, header = 48, tile = 512, imageHeight = 464;
  const canvas = doc.createElement("canvas"); canvas.width = canvas.height = size;
  const context = canvas.getContext("2d");
  const scratch = doc.createElement("canvas"); scratch.width = tile; scratch.height = imageHeight;
  const pixels2d = scratch.getContext("2d");
  if (!context || !pixels2d) throw new Error("2D capture canvas unavailable");
  const background = options.background ?? resolveBackdrop("dark");
  const foreground = options.foreground ? doc.createElement("canvas") : undefined;
  if (foreground) foreground.width = foreground.height = size;
  const front = foreground?.getContext("2d");
  if (foreground && !front) throw new Error("2D capture canvas unavailable");
  const captions: CaptureCaption[] = [];
  const caption = (text: string, x: number, y: number, font: string, maxWidth?: number) => {
    captions.push({ text, x, y, font, maxWidth });
  };
  // Only avatar pixels go into the transparent foreground.
  const content = front ?? context;
  // A trace seeks the committed clip, so its begin()/restore wraps the renderer save/restore.
  const restoreWorkspace = trace?.begin();
  let restoreCapture: CaptureStateRestore | undefined;
  let target: Target | undefined;
  let focusSource: QuadCaptureResult["focusSource"] = "fallback";
  try {
    restoreCapture = saveCaptureState(input, !!options.hideProps);
    const samples = trace?.sample(0);
    // Trace sampling evaluates the clip, which may lazily create props
    // (coffee) absent from the capture-start inventory: enroll and hide
    // them before focus/rendering, restore in finally below.
    restoreCapture.reconcileProps();
    const focus = input.quadCameras ? null : captureFocus(input); focusSource = focus?.source ?? "fallback";
    const [perspective, ...orthographic] = captureCameras(input, focus, tile, imageHeight);
    paintBackdrop(context, size, size, background);
    caption((options.clipKey || "—") + " · " + (samples ? traceIntervalText(samples.interval) + " · skeletal_trace · " + trace!.steps + " steps"
      : (options.playheadS ?? 0).toFixed(2) + "s") + (options.hideProps ? " · " + options.labels[4] : ""), 16, 29, "600 18px system-ui", size - 32);
    target = createCaptureTarget(input, tile, imageHeight);
    const pixels = new Uint8Array(tile * imageHeight * 4);
    const image = pixels2d.createImageData(tile, imageHeight);
    renderer.autoClear = true; renderer.setScissorTest(false);
    for (const [index, view] of [perspective, ...orthographic].entries()) {
      target.viewport.set(0, 0, tile, imageHeight);
      renderer.setRenderTarget(target);
      renderer.setClearColor(0, 0);
      renderer.clear();
      if (index === 0 && !input.quadCameras) {
        const aspect = camera.aspect ?? tile / imageHeight;
        const width = Math.min(tile, imageHeight * aspect), height = Math.min(imageHeight, tile / aspect);
        target.viewport.set((tile - width) / 2, (imageHeight - height) / 2, width, height);
        renderer.setRenderTarget(target);
      }
      renderer.render(scene, view);
      readCaptureTile(renderer, target, tile, imageHeight, pixels, image, pixels2d);
      const x = index % 2 * tile, y = header + Math.floor(index / 2) * 488;
      caption(options.labels[index]!, x + 12, y + 17, "500 14px system-ui");
      if (samples) drawTraceTile(content, { image: scratch, x, y: y + 24, width: tile, height: imageHeight, index, aspect: input.quadCameras ? tile / imageHeight : camera.aspect, camera: view, light: background.ink === "#1b1d22", samples });
      else content.drawImage(scratch, x, y + 24);
    }
  } finally {
    try { restoreCapture?.(); target?.dispose(); } finally { restoreWorkspace?.(); }
  }
  if (foreground) context.drawImage(foreground, 0, 0);
  paintCaptureCaptions(context, captions, background.ink);
  const blob = await new Promise<Blob>((resolve, reject) => canvas.toBlob(value => value ? resolve(value) : reject(new Error("PNG encoding failed")), "image/png"));
  return { blob, foreground, captions, width: size, height: size, hideProps: !!options.hideProps, focusSource };
}

export function captureCameras(input: QuadCaptureInputs, focus: ReturnType<typeof captureFocus> | null, tile: number, imageHeight: number): [CaptureCamera, ...CaptureCamera[]] {
  const { camera, THREE } = input;
  if (input.quadCameras) {
    const aspect = tile / imageHeight;
    const views = (["perspective", "front", "right", "top"] as const).map(key => {
      // Three.clone preserves pose (including quaternion), clipping planes and zoom.
      const view = input.quadCameras![key].clone();
      if (key === "perspective") view.aspect = aspect;
      else {
        const cx = (view.left! + view.right!) / 2, halfH = (view.top! - view.bottom!) / 2;
        view.left = cx - halfH * aspect; view.right = cx + halfH * aspect;
      }
      view.updateProjectionMatrix(); view.updateMatrixWorld(true);
      return view;
    });
    return views as [CaptureCamera, ...CaptureCamera[]];
  }
  if (!focus) throw new Error("Capture focus unavailable");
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

export interface CaptureStateRestore {
  (): void;
  /** Re-read the dynamic prop inventory after an evaluator/trace sample:
   * enroll each newly discovered object at its current visibility, then
   * re-hide helpers (always) and props (only under hideProps). Enrolled
   * objects are restored by the returned callable in capture finally. */
  reconcileProps(): void;
}

export function saveCaptureState(input: QuadCaptureInputs, hideProps: boolean): CaptureStateRestore {
  const { THREE, renderer } = input;
  const previous = {
    target: renderer.getRenderTarget(), face: renderer.getActiveCubeFace?.(), level: renderer.getActiveMipmapLevel?.(),
    viewport: renderer.getViewport(new THREE.Vector4()), scissor: renderer.getScissor(new THREE.Vector4()),
    scissorTest: renderer.getScissorTest(), clear: renderer.getClearColor(new THREE.Color()),
    alpha: renderer.getClearAlpha(), autoClear: renderer.autoClear,
  };
  const visibility = new Map<CaptureObject, boolean>();
  const enroll = (objects: readonly CaptureObject[]) => {
    for (const object of objects) if (!visibility.has(object)) visibility.set(object, object.visible);
  };
  enroll([...input.helpers, ...capturePropInventory(input)]);
  for (const object of input.helpers) object.visible = false;
  if (hideProps) for (const object of capturePropInventory(input)) object.visible = false;
  const restore = (() => {
    for (const [object, wasVisible] of visibility) object.visible = wasVisible;
    renderer.setRenderTarget(previous.target, previous.face, previous.level);
    renderer.setViewport(previous.viewport.x, previous.viewport.y, previous.viewport.z, previous.viewport.w);
    renderer.setScissor(previous.scissor.x, previous.scissor.y, previous.scissor.z, previous.scissor.w);
    renderer.setScissorTest(previous.scissorTest);
    renderer.setClearColor(previous.clear, previous.alpha);
    renderer.autoClear = previous.autoClear;
  }) as CaptureStateRestore;
  restore.reconcileProps = () => {
    const inventory = capturePropInventory(input);
    // Enroll before hiding so late-created props restore to the
    // visibility they had when first discovered after evaluation.
    enroll(inventory);
    enroll(input.helpers);
    for (const object of input.helpers) object.visible = false;
    if (hideProps) for (const object of inventory) object.visible = false;
  };
  return restore;
}

/** Match the live sRGB framebuffer's shader transfer AND alpha blending.
 * Three r187 emits display color only for the default/XR target paths. This
 * target flag selects that output path without enabling renderer.xr. RGBA8
 * avoids sRGB attachment decoding, which would blend overlapping hair/eye
 * layers in linear space instead of matching the live canvas. Keep this
 * pinned-runtime adapter covered by the overlapping-alpha browser probes. */
export function createCaptureTarget(input: QuadCaptureInputs, width: number, height: number): Target {
  const { THREE } = input;
  const target = new THREE.WebGLRenderTarget(width, height, { samples: 4 });
  target.texture.colorSpace = THREE.SRGBColorSpace;
  target.texture.internalFormat = "RGBA8";
  target.isXRRenderTarget = true;
  // The display path preserves the stage's NoToneMapping without mutating it.
  return target;
}

export function readCaptureTile(renderer: CaptureRenderer, target: Target, width: number, height: number,
  pixels: Uint8Array, image: ImageData, context: CanvasRenderingContext2D) {
  renderer.readRenderTargetPixels(target, 0, 0, width, height, pixels);
  readSrgbForeground(pixels, image.data, width, height);
  context.putImageData(image, 0, 0);
}

export function paintCaptureCaptions(context: CanvasRenderingContext2D, captions: readonly CaptureCaption[], ink: string) {
  context.fillStyle = ink;
  for (const caption of captions) {
    context.font = caption.font;
    if (caption.maxWidth === undefined) context.fillText(caption.text, caption.x, caption.y);
    else context.fillText(caption.text, caption.x, caption.y, caption.maxWidth);
  }
}
