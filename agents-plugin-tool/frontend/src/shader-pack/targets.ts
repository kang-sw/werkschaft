import type { ShaderPackManifest, TargetSpec, TargetFormat } from "./manifest-types.ts";

export type PackQuality = "low" | "balanced" | "high";
export type TargetScale = "full" | "half" | "quarter";
/** Pack-only budgets. Shared sky targets belong to the sky core's accounting. */
export const TARGET_BUDGET_BYTES: Readonly<Record<PackQuality, number>> = {
  low: 16 * 1024 * 1024, balanced: 24 * 1024 * 1024, high: 32 * 1024 * 1024,
};
const SCALE = { full: 1, half: 0.5, quarter: 0.25 } as const;
export interface TargetPlanOptions {
  width: number; height: number; quality: PackQuality; floatColorSupported: boolean;
  /** Pass the declared SimPreset.estimateBytes bound to its preset; omit without a sim. */
  simBytes?: (width: number, height: number) => number;
  /** Governor callers inspect overBudget and retain the running revision. */
  running?: boolean;
  /** Known live formats of retained fixed targets, used during resize fallback. */
  targetFormats?: Readonly<Record<string, TargetFormat>>;
}
export interface PlannedTarget {
  name: string; spec: TargetSpec; width: number; height: number; format: TargetFormat; bytes: number;
}
export interface TargetPlan {
  scale: TargetScale; width: number; height: number; simWidth: number; simHeight: number;
  bytes: number; fixedBytes: number; viewportBytes: number; simBytes: number; budget: number;
  overBudget: boolean; targets: readonly PlannedTarget[]; refused?: string;
  /** Retained for budget-aware resize and float fallback. */
  manifest: ShaderPackManifest; options: TargetPlanOptions;
}

function pixels(value: number): number { return Math.max(1, Math.floor(value)); }
function targetBytes(spec: TargetSpec, format: TargetFormat, w: number, h: number): number {
  // R16F also falls back to RGBA8: RED sampling remains available at lower precision.
  // Mips apply to color only; a DEPTH_COMPONENT24 attachment uses 4 bytes/pixel.
  return Math.ceil(w * h * ((format === "rgba16f" ? 8 : format === "r16f" ? 2 : 4)
    * (spec.mipmap ? 4 / 3 : 1) + (spec.depth ? 4 : 0))) * (spec.pingPong ? 2 : 1);
}

/** Uniform downscale, including the sim's effective backing size. A quarter plan
 * that still exceeds the budget is refused: fixed targets plus the smallest
 * viewport/sim allocation cannot be made safe within the allowed scale steps.
 */
export function planTargets(manifest: ShaderPackManifest, options: TargetPlanOptions): TargetPlan {
  const width = pixels(options.width), height = pixels(options.height), budget = TARGET_BUDGET_BYTES[options.quality];
  let plan: TargetPlan;
  for (const scale of ["full", "half", "quarter"] as const) {
    const simWidth = pixels(width * SCALE[scale]), simHeight = pixels(height * SCALE[scale]);
    const simBytes = options.simBytes?.(simWidth, simHeight) ?? 0;
    const targets = Object.entries(manifest.targets ?? {}).map(([name, spec]): PlannedTarget => {
      const fixed = Array.isArray(spec.size);
      const w = fixed ? spec.size[0]! : pixels(width * SCALE[spec.size as TargetScale] * SCALE[scale]);
      const h = fixed ? spec.size[1]! : pixels(height * SCALE[spec.size as TargetScale] * SCALE[scale]);
      const format = options.targetFormats?.[name] ?? (options.floatColorSupported ? spec.format ?? "rgba8" : "rgba8");
      return { name, spec, width: Number(w), height: Number(h), format, bytes: targetBytes(spec, format, Number(w), Number(h)) };
    });
    const fixedBytes = targets.filter(t => Array.isArray(t.spec.size)).reduce((sum, t) => sum + t.bytes, 0);
    const viewportBytes = targets.filter(t => !Array.isArray(t.spec.size)).reduce((sum, t) => sum + t.bytes, 0);
    const bytes = fixedBytes + viewportBytes + simBytes;
    plan = { scale, width, height, simWidth, simHeight, bytes, fixedBytes, viewportBytes, simBytes, budget,
      overBudget: bytes > budget, targets, manifest, options: { ...options } };
    if (bytes <= budget) return plan;
  }
  if (!options.running) plan!.refused = `Pack VRAM at quarter scale: fixed ${plan!.fixedBytes} + sim ${plan!.simBytes} + viewport ${plan!.viewportBytes} = ${plan!.bytes} bytes exceeds budget ${budget}`;
  return plan!;
}

export interface TargetSurface {
  texture: WebGLTexture; framebuffer: WebGLFramebuffer; depth: WebGLRenderbuffer | null;
  width: number; height: number; format: TargetFormat;
}
export interface PackTarget {
  readonly spec: TargetSpec;
  /** Current write surface; after swap it becomes previous. */
  readonly current: TargetSurface;
  readonly previous: TargetSurface;
  readonly surfaces: readonly TargetSurface[];
  swap(): void;
  /** State transition only: generates once on enable and switches MIN_FILTER. */
  setMipmap(enabled: boolean): void;
  /** Call after the last write, even when the mipmap expression stayed true. */
  regenerateMipmap(): void;
}
export interface TargetSet {
  readonly targets: ReadonlyMap<string, PackTarget>;
  readonly plan: TargetPlan;
  readonly bytes: number;
  resize(width: number, height: number): TargetPlan;
  /** Apply a fitting governor plan; an over-budget plan leaves allocations intact. */
  reconfigure(plan: TargetPlan): TargetPlan;
  dispose(): void;
  /** Discard invalid handles without touching a lost context. */
  onContextLost(): void;
  /** Context-loss handles are discarded; rebuild all targets, including fixed ones. */
  rebuild(gl?: WebGL2RenderingContext): TargetPlan;
}

class FloatTargetIncomplete extends Error {}

/** Owns pack targets only. Allocation binds FBO/texture/renderbuffer; the host
 * establishes its draw state afterwards. Never binds or deletes programs.
 */
export function createTargetSet(context: WebGL2RenderingContext, initialPlan: TargetPlan): TargetSet {
  let gl = context, plan = initialPlan, disposed = false;
  const targets = new Map<string, PackTarget>();
  let floatSupported = plan.options.floatColorSupported && !!gl.getExtension("EXT_color_buffer_float");
  function remove(target: PackTarget) {
    for (const s of target.surfaces) {
      gl.deleteFramebuffer(s.framebuffer); gl.deleteTexture(s.texture);
      if (s.depth) gl.deleteRenderbuffer(s.depth);
    }
  }
  function allocate(p: PlannedTarget): PackTarget {
    const surfaces: TargetSurface[] = [];
    let index = 0, mipmap = false;
    const filter = p.spec.filter === "nearest" ? gl.NEAREST : gl.LINEAR;
    const mipFilter = p.spec.filter === "nearest" ? gl.NEAREST_MIPMAP_NEAREST : gl.LINEAR_MIPMAP_LINEAR;
    const target: PackTarget = {
      spec: p.spec, surfaces,
      get current() { return surfaces[index]!; },
      get previous() { return surfaces[surfaces.length === 2 ? 1 - index : 0]!; },
      swap() { if (surfaces.length === 2) index = 1 - index; },
      setMipmap(enabled) {
        if (mipmap === enabled) return;
        mipmap = enabled;
        for (const s of surfaces) {
          gl.bindTexture(gl.TEXTURE_2D, s.texture);
          if (enabled) gl.generateMipmap(gl.TEXTURE_2D);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, enabled ? mipFilter : filter);
        }
      },
      regenerateMipmap() {
        if (!mipmap) return;
        gl.bindTexture(gl.TEXTURE_2D, target.current.texture); gl.generateMipmap(gl.TEXTURE_2D);
      },
    };
    try {
      for (let i = 0; i < (p.spec.pingPong ? 2 : 1); i++) {
        const texture = gl.createTexture();
        if (!texture) throw new Error("Target texture allocation failed");
        const framebuffer = gl.createFramebuffer();
        if (!framebuffer) { gl.deleteTexture(texture); throw new Error("Target framebuffer allocation failed"); }
        const s: TargetSurface = { texture, framebuffer, depth: null, width: p.width, height: p.height, format: p.format };
        surfaces.push(s);
        gl.bindTexture(gl.TEXTURE_2D, texture);
        gl.texImage2D(gl.TEXTURE_2D, 0, p.format === "rgba16f" ? gl.RGBA16F : p.format === "r16f" ? gl.R16F : gl.RGBA8,
          p.width, p.height, 0, p.format === "r16f" ? gl.RED : gl.RGBA, p.format === "rgba8" ? gl.UNSIGNED_BYTE : gl.HALF_FLOAT, null);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter);
        for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T]) {
          gl.texParameteri(gl.TEXTURE_2D, axis, p.spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);
        }
        gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);
        gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0);
        if (p.spec.depth) {
          s.depth = gl.createRenderbuffer();
          if (!s.depth) throw new Error("Target depth allocation failed");
          gl.bindRenderbuffer(gl.RENDERBUFFER, s.depth);
          gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT24, p.width, p.height);
          gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, s.depth);
        }
        if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
          if (p.format !== "rgba8" && !gl.isContextLost()) throw new FloatTargetIncomplete();
          throw new Error("Pack render target is incomplete");
        }
      }
      target.setMipmap(p.spec.mipmap === true);
      return target;
    } catch (error) { remove(target); throw error; }
  }
  function update(width: number, height: number): TargetPlan {
    if (disposed) throw new Error("Target set is disposed");
    for (;;) {
      const targetFormats = Object.fromEntries([...targets].filter(([, t]) => Array.isArray(t.spec.size))
        .map(([name, t]) => [name, t.current.format]));
      const next = planTargets(plan.manifest, { ...plan.options, width, height, floatColorSupported: floatSupported, targetFormats });
      if (next.overBudget) throw new Error(next.refused ?? "Running target plan exceeds the VRAM budget; retain existing targets");
      const made = new Map<string, PackTarget>();
      try {
        for (const p of next.targets) {
          const existing = targets.get(p.name);
          if (existing && (Array.isArray(p.spec.size) || (existing.current.width === p.width && existing.current.height === p.height && existing.current.format === p.format))) continue;
          made.set(p.name, allocate(p));
        }
      } catch (error) {
        for (const t of made.values()) remove(t);
        if (error instanceof FloatTargetIncomplete && floatSupported) { floatSupported = false; continue; }
        throw error;
      }
      // Keep fixed targets and unchanged dimensions intact. Their actual float
      // formats can differ after a resize fallback, so stats use live surfaces.
      let bytes = next.simBytes;
      for (const p of next.targets) {
        const t = made.get(p.name) ?? targets.get(p.name)!;
        bytes += targetBytes(p.spec, t.current.format, p.width, p.height);
      }
      if (bytes > next.budget) {
        for (const t of made.values()) remove(t);
        throw new Error("Retained fixed targets exceed the VRAM budget");
      }
      for (const [name, t] of made) { const old = targets.get(name); if (old) remove(old); targets.set(name, t); }
      plan = { ...next, bytes };
      return plan;
    }
  }
  // Initial allocation uses the same fallback/replanning path as resize.
  update(plan.width, plan.height);
  return {
    targets, get plan() { return plan; }, get bytes() { return plan.bytes; },
    resize: update,
    reconfigure(next) {
      if (next.overBudget) return next;
      const previous = plan;
      plan = next;
      try { return update(next.width, next.height); } catch (error) { plan = previous; throw error; }
    },
    dispose() { if (disposed) return; for (const t of targets.values()) remove(t); targets.clear(); disposed = true; },
    onContextLost() { targets.clear(); },
    rebuild(restored = gl) {
      // The old context has lost its objects; never delete old handles in a new context.
      targets.clear(); gl = restored; disposed = false;
      floatSupported = initialPlan.options.floatColorSupported && !!gl.getExtension("EXT_color_buffer_float");
      return update(plan.width, plan.height);
    },
  };
}
