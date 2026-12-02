// Structural declarations for the injected three@0.187.0 runtime. No runtime imports.
export interface Disposable { dispose(): void }
export type Vec3Tuple = [number, number, number];
export interface Vector2 { x: number; y: number; set(x: number, y: number): this; copy(v: Vector2): this }
export interface Vector3 {
  x: number; y: number; z: number;
  set(x: number, y: number, z: number): this; setScalar(n: number): this;
  copy(v: Vector3): this; clone(): Vector3; fromArray(a: readonly number[]): this; toArray(): number[];
  add(v: Vector3): this; sub(v: Vector3): this; subVectors(a: Vector3, b: Vector3): this;
  addScaledVector(v: Vector3, n: number): this; multiplyScalar(n: number): this; normalize(): this;
  dot(v: Vector3): number; crossVectors(a: Vector3, b: Vector3): this;
  length(): number; distanceToSquared(v: Vector3): number;
  applyQuaternion(q: Quaternion): this; project(c: Camera): this; transformDirection(m: Matrix4): this;
}
export interface Vector4 { x: number; y: number; z: number; w: number; set(x: number,y: number,z: number,w: number): this; copy(v: Vector4): this }
export interface Quaternion { setFromEuler(e: Euler): this; setFromUnitVectors(a: Vector3,b: Vector3): this; setFromAxisAngle(a: Vector3,n: number): this; multiply(q: Quaternion): this; copy(q: Quaternion): this; clone(): Quaternion }
export interface Euler { x: number; y: number; z: number; set(x: number,y: number,z: number,order?: string): this }
export interface Matrix4 {
  elements: number[]; set(...n: number[]): this; copy(m: Matrix4): this; clone(): Matrix4;
  multiply(m: Matrix4): this; premultiply(m: Matrix4): this; invert(): this;
  multiplyMatrices(a: Matrix4,b: Matrix4): this; makeTranslation(x: number,y: number,z: number): this;
  makeRotationX(n: number): this; makeRotationY(n: number): this; makeRotationZ(n: number): this;
  makeScale(x: number,y: number,z: number): this; makeBasis(x: Vector3,y: Vector3,z: Vector3): this; scale(v: Vector3): this; setPosition(x: number,y: number,z: number): this; compose(p: Vector3,q: Quaternion,s: Vector3): this;
}
export interface Color { r: number; g: number; b: number; setHex(n: number): this; setRGB(r: number,g: number,b: number): this }
export interface Texture extends Disposable { isTexture: true; isRenderTargetTexture?: boolean; type: number; minFilter: number; magFilter: number; needsUpdate: boolean; colorSpace: string; wrapS: number; wrapT: number; generateMipmaps: boolean; anisotropy: number }
export interface BufferAttribute {
  array: Float32Array | Uint32Array; count: number; itemSize: number; needsUpdate: boolean;
  setUsage(n: number): this; setX(i: number,x: number): this; setXYZ(i: number,x: number,y: number,z: number): this;
  getX(i: number): number; getY(i: number): number; getZ(i: number): number;
}
export interface BufferGeometry extends Disposable {
  attributes: Record<string, BufferAttribute>; index: BufferAttribute | null; instanceCount: number;
  setAttribute(k: string,a: BufferAttribute): this; getAttribute(k: string): BufferAttribute;
  setIndex(a: number[] | BufferAttribute | null): this; clone(): BufferGeometry; toNonIndexed(): BufferGeometry;
  applyMatrix4(m: Matrix4): this; computeVertexNormals(): void; computeBoundingSphere(): void;
  computeBoundingBox(): void; translate(x: number,y: number,z: number): this;
  rotateX(n: number): this; rotateY(n: number): this; rotateZ(n: number): this; scale(x: number,y: number,z: number): this;
}
export type Uniform<T> = { value: T };
export type UniformMap = Record<string, Uniform<unknown>>;
export interface Material extends Disposable {
  visible: boolean; transparent: boolean; depthWrite: boolean; depthTest: boolean; side: number;
  blending: number; blendEquation: number; blendSrc: number; blendDst: number;
  blendSrcAlpha: number; blendDstAlpha: number; toneMapped: boolean; needsUpdate: boolean;
}
export interface ShaderMaterial<U extends UniformMap = UniformMap> extends Material { uniforms: U; fragmentShader: string; vertexShader: string; defines: Record<string, string | number | boolean> }
export interface ShaderParameters<U extends UniformMap = UniformMap> {
  uniforms?: U; vertexShader?: string; fragmentShader?: string; defines?: Record<string, string | number | boolean>;
  side?: number; transparent?: boolean; depthWrite?: boolean; depthTest?: boolean; alphaToCoverage?: boolean;
  blending?: number; blendEquation?: number; blendSrc?: number; blendDst?: number;
  blendSrcAlpha?: number; blendDstAlpha?: number; toneMapped?: boolean; premultipliedAlpha?: boolean;
}
export interface Layers { set(n: number): void; enable(n: number): void; disable(n: number): void }
export interface Object3D {
  name: string; visible: boolean; position: Vector3; rotation: Euler; quaternion: Quaternion; scale: Vector3; up: Vector3;
  matrixWorld: Matrix4; layers: Layers; renderOrder: number; frustumCulled: boolean;
  children: Object3D[]; parent: Object3D | null; userData: Record<string, unknown>;
  isMesh?: boolean; isPoints?: boolean; isLine?: boolean; isSprite?: boolean;
  geometry?: BufferGeometry; material?: Material | Material[];
  add(...o: Object3D[]): this; remove(...o: Object3D[]): this; traverse(f: (o: Object3D) => void): void;
  updateMatrixWorld(force?: boolean): void; updateWorldMatrix(p: boolean,c: boolean): void;
  localToWorld(v: Vector3): Vector3; worldToLocal(v: Vector3): Vector3;
  getWorldPosition(v: Vector3): Vector3; getWorldQuaternion(q: Quaternion): Quaternion;
  lookAt(v: Vector3): void; lookAt(x: number,y: number,z: number): void;
}
export interface Mesh extends Object3D { geometry: BufferGeometry; material: Material | Material[] }
export interface InstancedMesh extends Mesh, Disposable { instanceMatrix: BufferAttribute; count: number; setMatrixAt(i: number,m: Matrix4): void }
export interface Scene extends Object3D { background: Color | Texture | null; overrideMaterial: Material | null }
export interface Camera extends Object3D {
  near: number; far: number; projectionMatrix: Matrix4; projectionMatrixInverse: Matrix4; matrixWorldInverse: Matrix4;
  updateProjectionMatrix(): void; getWorldDirection(out: Vector3): Vector3;
}
export interface PerspectiveCamera extends Camera { fov: number; aspect: number }
export interface OrthographicCamera extends Camera { left: number; right: number; top: number; bottom: number }
export interface ShapePath { moveTo(x: number,y: number): this; lineTo(x: number,y: number): this; absarc(x: number,y: number,r: number,a: number,b: number,cw: boolean): this; closePath(): this }
export interface Shape extends ShapePath { holes: ShapePath[] }
export interface RenderTarget extends Disposable {
  width: number; height: number; texture: Texture; depthTexture: Texture | null; setSize(w: number,h: number): void;
  scissor: Vector4; scissorTest: boolean; samples: number;
}
export interface TargetOptions { type?: number; format?: number; minFilter?: number; magFilter?: number; depthTexture?: Texture; depthBuffer?: boolean; stencilBuffer?: boolean; generateMipmaps?: boolean; samples?: number }
export interface Renderer extends Disposable {
  outputColorSpace: string; toneMapping: number; toneMappingExposure: number; autoClear: boolean;
  shadowMap: { enabled: boolean };
  info: { autoReset: boolean; reset(): void; memory: { geometries: number; textures: number }; programs?: unknown[]; render: { calls: number } };
  capabilities: { isWebGL2?: boolean };
  getContext(): WebGL2RenderingContext; getRenderTarget(): RenderTarget | null;
  getClearColor(out: Color): Color; getClearAlpha(): number;
  setRenderTarget(t: RenderTarget | null): void; setClearColor(c: number | Color,a?: number): void;
  clear(color?: boolean,depth?: boolean,stencil?: boolean): void;
  setScissor(x: number,y: number,w: number,h: number): void; setScissorTest(on: boolean): void;
  setPixelRatio(n: number): void; setSize(w: number,h: number,updateStyle?: boolean): void;
  render(s: Scene,c: Camera): void; resetState(): void;
}
export interface Three {
  Vector2: new(x?: number,y?: number) => Vector2; Vector3: new(x?: number,y?: number,z?: number) => Vector3;
  Vector4: new(x?: number,y?: number,z?: number,w?: number) => Vector4;
  Euler: new(x?: number,y?: number,z?: number,order?: string) => Euler; Quaternion: new() => Quaternion;
  Matrix4: new() => Matrix4; Color: new(c?: string | number) => Color;
  Object3D: new() => Object3D; Group: new() => Object3D; Scene: new() => Scene;
  Mesh: new(g?: BufferGeometry,m?: Material | Material[]) => Mesh;
  Points: new(g: BufferGeometry,m: Material) => Mesh;
  InstancedMesh: new(g: BufferGeometry,m: Material,n: number) => InstancedMesh;
  PerspectiveCamera: new(fov?: number,aspect?: number,near?: number,far?: number) => PerspectiveCamera;
  OrthographicCamera: new(l: number,r: number,t: number,b: number,near?: number,far?: number) => OrthographicCamera;
  BufferGeometry: new() => BufferGeometry; InstancedBufferGeometry: new() => BufferGeometry;
  BufferAttribute: new(a: Float32Array | Uint32Array,n: number) => BufferAttribute;
  InstancedBufferAttribute: new(a: Float32Array | Uint32Array,n: number) => BufferAttribute;
  BoxGeometry: new(w?: number,h?: number,d?: number) => BufferGeometry;
  PlaneGeometry: new(w?: number,h?: number,ws?: number,hs?: number) => BufferGeometry;
  SphereGeometry: new(r?: number,ws?: number,hs?: number,ps?: number,pl?: number,ts?: number,tl?: number) => BufferGeometry;
  CylinderGeometry: new(rt?: number,rb?: number,h?: number,rs?: number,hs?: number,open?: boolean,start?: number,length?: number) => BufferGeometry;
  ConeGeometry: new(r?: number,h?: number,rs?: number,hs?: number,open?: boolean) => BufferGeometry;
  TorusGeometry: new(r?: number,t?: number,rs?: number,ts?: number,arc?: number) => BufferGeometry;
  CircleGeometry: new(r?: number,s?: number) => BufferGeometry;
  IcosahedronGeometry: new(r?: number,detail?: number) => BufferGeometry;
  ShapeGeometry: new(s: Shape,segments?: number) => BufferGeometry;
  Shape: new(points?: Vector2[]) => Shape; Path: new() => ShapePath;
  ExtrudeGeometry: new(s: Shape,o: {depth: number; bevelEnabled: boolean; curveSegments: number; steps?: number}) => BufferGeometry;
  ShaderMaterial: new<U extends UniformMap>(p: ShaderParameters<U>) => ShaderMaterial<U>;
  CanvasTexture: new(c: HTMLCanvasElement) => Texture;
  DepthTexture: new(w: number,h: number) => Texture;
  WebGLRenderTarget: new(w: number,h: number,o?: TargetOptions) => RenderTarget;
  WebGLRenderer: new(p: { canvas: HTMLCanvasElement; antialias: boolean; alpha: boolean; depth: boolean; stencil: boolean; powerPreference: string; preserveDrawingBuffer: boolean }) => Renderer;
  FrontSide: number; BackSide: number; DoubleSide: number; DynamicDrawUsage: number;
  CustomBlending: number; AddEquation: number; OneFactor: number; ZeroFactor: number; OneMinusSrcAlphaFactor: number;
  HalfFloatType: number; FloatType: number; UnsignedByteType: number; RGBAFormat: number; RedFormat: number;
  LinearMipmapLinearFilter: number; ClampToEdgeWrapping: number;
  LinearFilter: number; NearestFilter: number; NoToneMapping: number; AgXToneMapping: number;
  LinearSRGBColorSpace: string; SRGBColorSpace: string;
}
