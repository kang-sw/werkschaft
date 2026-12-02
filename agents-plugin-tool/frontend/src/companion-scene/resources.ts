import type { Three, Disposable, BufferGeometry, Object3D, Material, Texture } from "./three-types.ts";

// A build owns its scope from its first allocation, including before the first yield.
// dispose() is idempotent, so abort and a stale factory result may both clean up.
export function createResources() {
  const owned = new Set<Disposable>();
  let disposed = false;
  return {
    track<T extends Disposable>(value: T): T {
      if (disposed) value.dispose();
      else owned.add(value);
      return value;
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      for (const resource of owned) resource.dispose();
      owned.clear();
    },
  };
}

// Helpers may dispose intermediate clones before the build returns. Guard those
// resources once, and also register clones that bypass the injected constructors.
export function sceneResources(runtime: Three) {
  const scope = createResources();
  const seen = new WeakSet<Disposable>();
  function own<T extends Disposable>(value: T): T {
    if (seen.has(value)) return value;
    seen.add(value);
    const release = value.dispose.bind(value);
    let freed = false;
    value.dispose = () => { if (!freed) { freed = true; release(); } };
    if ("attributes" in value) {
      const g = value as unknown as BufferGeometry;
      const clone = g.clone.bind(g), nonIndexed = g.toNonIndexed.bind(g);
      g.clone = () => own(clone());
      g.toNonIndexed = () => own(nonIndexed());
    }
    return scope.track(value);
  }
  const constructors = new Map<PropertyKey, unknown>();
  const THREE = new Proxy(runtime, {
    get(target, key, receiver) {
      const original: unknown = Reflect.get(target, key, receiver);
      if (typeof key !== "string" || !(/Geometry$/.test(key) || ["ShaderMaterial", "CanvasTexture", "InstancedMesh"].includes(key))) return original;
      if (!constructors.has(key)) constructors.set(key, new Proxy(original as new(...args: unknown[]) => Disposable, {
        construct(C, args) { return own(Reflect.construct(C, args) as Disposable); },
      }));
      return constructors.get(key);
    },
  });
  return { THREE, dispose: scope.dispose };
}

export function disposeObject(root: Object3D): void {
  const owned = new Set<Disposable>();
  const texture = (v: unknown) => {
    if (v && typeof v === "object" && "isTexture" in v && v.isTexture) {
      const t = v as Texture;
      // Reflection attachments are released by their render target owner.
      if (!t.isRenderTargetTexture) owned.add(t);
    }
  };
  const material = (m: Material) => {
    if (owned.has(m)) return;
    owned.add(m);
    for (const v of Object.values(m)) texture(v);
    if ("uniforms" in m && m.uniforms && typeof m.uniforms === "object") {
      for (const [key, u] of Object.entries(m.uniforms as Record<string, { value: unknown }>)) {
        // These samplers borrow engine-owned static cascade targets.
        if (key !== "uShadowMap0" && key !== "uShadowMap1") texture(u.value);
      }
    }
  };
  root.traverse(o => {
    if (o.geometry) owned.add(o.geometry);
    if (o.material) (Array.isArray(o.material) ? o.material : [o.material]).forEach(material);
    const depth = o.userData.depthMat;
    if (depth && typeof depth === "object" && "dispose" in depth) material(depth as Material);
  });
  for (const resource of owned) resource.dispose();
}

export async function yieldBuild(signal: AbortSignal): Promise<void> {
  signal.throwIfAborted();
  await new Promise<void>((resolve, reject) => {
    const abort = () => { clearTimeout(timer); reject(signal.reason); };
    const timer = setTimeout(() => { signal.removeEventListener("abort", abort); resolve(); }, 0);
    signal.addEventListener("abort", abort, { once: true });
  });
  signal.throwIfAborted();
}
