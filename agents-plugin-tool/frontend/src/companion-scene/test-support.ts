import type { Three } from "./three-types.ts";
export function fakeClock() {
  let now = 0, id = 0;
  const tasks = new Map<number,{due: number; callback: () => void}>();
  return {
    now: () => now,
    request(callback: (time: number) => void) { const key = ++id; tasks.set(key,{due:now+1,callback:() => callback(now)}); return key; },
    cancel(key: number) { tasks.delete(key); },
    timeout(callback: () => void, delay: number) { const key=++id; tasks.set(key,{due:now+delay,callback}); return key; },
    clear(key: number) { tasks.delete(key); },
    get pending() { return tasks.size; },
    advance(ms: number) {
      const end = now+ms;
      for (;;) {
        const next = [...tasks].sort((a,b) => a[1].due-b[1].due)[0];
        if (!next || next[1].due > end) break;
        tasks.delete(next[0]); now=next[1].due; next[1].callback();
      }
      now=end;
    },
  };
}
export function fakeThree(float = true) {
  const created: { kind: string; disposed: number }[] = [];
  let loseContext = 0, lost = false, renders = 0;
  class Resource {
    disposed = 0;
    readonly kind: string;
    constructor(kind: string) { this.kind=kind; created.push(this); }
    dispose() { this.disposed++; }
  }
  class Vec {
    x: number; y: number; z: number; w: number;
    constructor(x = 0,y = 0,z = 0,w = 0) { this.x=x; this.y=y; this.z=z; this.w=w; }
    set(x: number,y: number,z = 0,w = 0) { globalThis.Object.assign(this,{x,y,z,w}); return this; }
    setScalar(v: number) { return this.set(v,v,v); }
    copy(v: Vec) { return this.set(v.x,v.y,v.z,v.w); }
    fromArray(v: readonly number[]) { return this.set(v[0]!,v[1]!,v[2]!); }
    toArray() { return [this.x,this.y,this.z]; }
    clone() { return new Vec().copy(this); }
    add(v: Vec) { this.x+=v.x; this.y+=v.y; this.z+=v.z; return this; }
    sub(v: Vec) { this.x-=v.x; this.y-=v.y; this.z-=v.z; return this; }
    addScaledVector(v: Vec,n: number) { this.x+=v.x*n; this.y+=v.y*n; this.z+=v.z*n; return this; }
    multiplyScalar(n: number) { this.x*=n; this.y*=n; this.z*=n; return this; }
    length() { return Math.hypot(this.x,this.y,this.z); }
    normalize() { return this.multiplyScalar(1/(this.length() || 1)); }
    distanceToSquared(v: Vec) { return (this.x-v.x)**2+(this.y-v.y)**2+(this.z-v.z)**2; }
    dot(v: Vec) { return this.x*v.x+this.y*v.y+this.z*v.z; }
    project() { return this; }
    transformDirection() { return this.normalize(); }
  }
  class Matrix {
    set() { return this; } copy() { return this; } multiplyMatrices() { return this; } multiply() { return this; }
  }
  class Object {
    children: Object[] = []; parent: Object | null = null;
    position = new Vec(); scale = new Vec(1,1,1); up = new Vec(0,1,0); matrixWorld = new Matrix();
    visible = true; userData: Record<string,unknown> = {}; name = ""; renderOrder=0; frustumCulled=true;
    layers = { set() {}, enable() {}, disable() {} };
    add(...objects: Object[]) { for (const o of objects) { this.children.push(o); o.parent=this; } return this; }
    remove(o: Object) { this.children=this.children.filter(c => c!==o); o.parent=null; return this; }
    traverse(fn: (o: Object) => void) { fn(this); this.children.forEach(c => c.traverse(fn)); }
    updateWorldMatrix() {} updateMatrixWorld() {} lookAt() {}
    localToWorld(v: Vec) { v.add(this.position); if (this.parent) this.parent.localToWorld(v); return v; }
    getWorldPosition(v: Vec) { v.set(0,0,0); return this.localToWorld(v); }
  }
  class Attribute {
    needsUpdate=false;
    array: Float32Array; itemSize: number;
    constructor(array: Float32Array,itemSize: number) { this.array=array; this.itemSize=itemSize; }
    get count() { return this.array.length/this.itemSize; }
    setUsage() { return this; }
  }
  class Geometry extends Resource {
    attributes: Record<string,Attribute> = {}; index: Attribute | null=null; instanceCount=0;
    constructor() { super("geometry"); this.setAttribute("position",new Attribute(new Float32Array(12),3)); }
    setAttribute(key: string,a: Attribute) { this.attributes[key]=a; return this; }
    setIndex(a: number[]) { this.index=new Attribute(new Float32Array(a),1); return this; }
  }
  class Material extends Resource {
    uniforms: Record<string,{value: unknown}> = {};
    fragmentShader = ""; vertexShader = ""; needsUpdate=false;
    constructor(options: Record<string,unknown> = {}) { super("material"); globalThis.Object.assign(this,options); }
  }
  class Mesh extends Object {
    isMesh=true;
    geometry: Geometry; material: Material;
    constructor(geometry: Geometry,material: Material) { super(); this.geometry=geometry; this.material=material; }
  }
  class Camera extends Object {
    matrixWorldInverse=new Matrix(); projectionMatrix=new Matrix();
    near=0.05; far=14000; aspect=1; fov=26; left=-1; right=1; top=1; bottom=-1;
    updateProjectionMatrix() {}
    getWorldDirection(out: Vec) { return out.set(0,0,-1); }
  }
  class Texture extends Resource {
    isTexture=true; isRenderTargetTexture=false; type=0; minFilter=0; magFilter=0;
    constructor() { super("texture"); }
  }
  class Target extends Resource {
    texture=new Texture(); depthTexture: Texture | null;
    width: number; height: number;
    constructor(width: number,height: number,options: {depthTexture?: Texture} = {}) {
      super("target"); this.width=width; this.height=height; this.depthTexture=options.depthTexture ?? null; this.texture.isRenderTargetTexture=true;
    }
    setSize(w: number,h: number) { this.width=w; this.height=h; }
  }
  const gl = {
    MAX_SAMPLES: 123,
    getParameter: () => 4, isContextLost: () => lost,
    getExtension(name: string) {
      if (name==="EXT_color_buffer_float") return float ? {} : null;
      if (name==="WEBGL_lose_context") return {loseContext() { loseContext++; }};
      return null;
    },
  };
  class Renderer extends Resource {
    target: Target | null=null; toneMapping=0; outputColorSpace="";
    shadowMap={enabled:false}; autoClear=true;
    info={
      autoReset:true, reset:() => { this.info.render.calls=0; },
      memory: { geometries:0, textures:0 }, programs: [], render: { calls:0 },
    };
    constructor() { super("renderer"); }
    getContext() { return gl; } getRenderTarget() { return this.target; }
    setRenderTarget(t: Target | null) { this.target=t; }
    setClearColor() {} clear() {} setPixelRatio() {} setSize() {} resetState() {}
    render() {
      renders++; this.info.render.calls++;
      this.info.memory.geometries=created.filter(r => r.kind==="geometry" && !r.disposed).length;
      this.info.memory.textures=created.filter(r => r.kind==="texture" && !r.disposed).length;
    }
  }
  class Color {
    r=1; g=1; b=1;
    constructor(_color?: string | number) {}
  }
  const THREE = {
    Vector2:Vec,Vector3:Vec,Vector4:Vec,Matrix4:Matrix,Color,Group:Object,Object3D:Object,Scene:Object,
    Mesh,Points:Mesh,PerspectiveCamera:Camera,OrthographicCamera:Camera,
    BufferGeometry:Geometry,InstancedBufferGeometry:Geometry,PlaneGeometry:Geometry,SphereGeometry:Geometry,
    BufferAttribute:Attribute,InstancedBufferAttribute:Attribute,ShaderMaterial:Material,
    WebGLRenderTarget:Target,DepthTexture:Texture,CanvasTexture:Texture,WebGLRenderer:Renderer,
    HalfFloatType:1,UnsignedByteType:2,FloatType:3,RGBAFormat:4,RedFormat:5,LinearFilter:6,NearestFilter:7,
    NoToneMapping:0,AgXToneMapping:2,LinearSRGBColorSpace:"linear",SRGBColorSpace:"srgb",
  } as unknown as Three;
  return {
    THREE, created, get loseContext() { return loseContext; }, get renders() { return renders; },
    setLost(value: boolean) { lost=value; },
  };
}
