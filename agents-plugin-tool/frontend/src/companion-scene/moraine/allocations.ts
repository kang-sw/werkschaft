import type { Three, Disposable, BufferGeometry } from "../three-types.ts";
import type { EngineApi } from "../types.ts";

// Helpers may dispose intermediate clones before the build returns. Guard those
// resources once, and also register clones that bypass the injected constructors.
export function sceneResources(runtime: Three, api: EngineApi) {
  const scope = api.createResources();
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
