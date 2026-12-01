import type { Disposable, Object3D, Material, Texture } from "./three-types.ts";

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
