import { passInputOverflow } from "./engine-passes.ts";
import type { ShaderPackSource } from "./contract-types.ts";
import type { ShaderPackIssue } from "./engine-types.ts";
import type { UniformLayout } from "./frame-data.ts";
import { resolveShader } from "./glsl-include.ts";
import type { ResolvedShader, ShaderProgramIncludes } from "./glsl-include.ts";
import { FS_QUAD_VERT } from "./glsl-stage-compat.ts";
import { SIM_PRESETS } from "./manifest-types.ts";
import type { SlotId } from "./manifest-types.ts";
import { compileRevision } from "./programs.ts";
import type { ParallelCompile, ProgramUnit, RevisionTransaction } from "./programs.ts";
import { estimateLensWaterBytes } from "./sim/lens-water-gl.ts";
import { planTargets } from "./targets.ts";
import type { PackQuality, TargetPlan } from "./targets.ts";
import { validateShaderPack } from "./validate.ts";
import type { ShaderPackFile } from "./validate.ts";

export interface EngineProgram {
  key: string;
  vert?: ResolvedShader;
  frag: ResolvedShader;
  signature: string;
  handle: WebGLProgram | null;
}
export interface PreparedLoad {
  source: ShaderPackSource;
  programs: Map<string, EngineProgram>;
  layout: UniformLayout;
  plan: TargetPlan;
  transaction: RevisionTransaction;
}
export class EngineLoadError extends Error {
  readonly issues: ShaderPackIssue[];
  constructor(issues: ShaderPackIssue[]) { super(issues[0]?.message); this.issues = issues; }
}

export function makePlan(gl: WebGL2RenderingContext, source: ShaderPackSource,
  quality: PackQuality, width: number, height: number, running = false): TargetPlan {
  const float = !!gl.getExtension("EXT_color_buffer_float");
  const sim = source.manifest.passes.some(p => p.type === "sim");
  return planTargets(source.manifest, { width, height, quality, floatColorSupported: float, running,
    simBytes: sim ? (w, h) => estimateLensWaterBytes(w, h, float ? "RGBA16F" : "RGBA8") : undefined });
}

/** All validation/resolution is CPU-only and precedes any new GL allocation. */
export function prepareLoad(gl: WebGL2RenderingContext, input: ShaderPackSource,
  quality: PackQuality, width: number, height: number,
  oldPrograms: ReadonlyMap<string, EngineProgram> | null, parallel: boolean, slot?: SlotId): PreparedLoad {
  const files: ShaderPackFile[] = [{ name: "shader-pack.json", size: input.manifestText.length }];
  for (const [name, text] of Object.entries(input.text)) files.push({ name, text, size: text.length });
  for (const name of Object.keys(input.images)) files.push({ name, size: 1 });
  const result = validateShaderPack({ manifestText: input.manifestText, files });
  if (!result.ok) throw new EngineLoadError(result.issues.map(i => ({ code: i.code === "budget" ? "budget" : "validation", file: i.file, message: i.message })));
  const source = { ...input, manifest: result.manifest, text: { ...input.text }, images: { ...input.images } };
  if (source.id !== source.manifest.id) throw new EngineLoadError([{ code: "validation", message: "Pack source id does not match manifest" }]);
  if (slot && !source.manifest.slots.includes(slot)) throw new EngineLoadError([{ code: "validation", message: "Pack does not declare this slot" }]);
  const sim = source.manifest.passes.find(p => p.type === "sim");
  const layout: UniformLayout = { params: source.manifest.params, simUniforms: sim ? SIM_PRESETS[sim.preset].uniforms : [] };
  const programs = new Map<string, EngineProgram>(), units: ProgramUnit[] = [];
  for (const pass of source.manifest.passes) {
    if (!("frag" in pass) || passInputOverflow(gl, pass)) continue;
    const program: ShaderProgramIncludes = {};
    const vert = pass.vert ? resolveShader(pass.vert, source.text, { ...layout, stage: "vertex", program }) : undefined;
    if (vert && !("source" in vert)) throw new EngineLoadError([{ code: "include", pass: pass.id, ...vert }]);
    const frag = resolveShader(pass.frag, source.text, { ...layout, stage: "fragment", program });
    if (!("source" in frag)) throw new EngineLoadError([{ code: "include", pass: pass.id, ...frag }]);
    const signature = JSON.stringify([vert?.source ?? FS_QUAD_VERT, frag.source]);
    // A pass rename may still carry the exact same linked source pair.
    const samePass = oldPrograms?.get(pass.id);
    const previous = samePass?.signature === signature ? samePass :
      oldPrograms && [...oldPrograms.values()].find(p => p.signature === signature);
    programs.set(pass.id, { key: pass.id, vert, frag, signature, handle: previous?.handle ?? null });
    if (!previous?.handle) units.push({ key: pass.id, vert, frag });
  }
  const plan = makePlan(gl, source, quality, width, height);
  if (plan.refused) throw new EngineLoadError([{ code: "budget", message: plan.refused }]);
  const extension = parallel ? gl.getExtension("KHR_parallel_shader_compile") as ParallelCompile | null : null;
  return { source, layout, programs, plan, transaction: compileRevision(gl, units, { parallel: extension }) };
}

export function deletePrograms(gl: WebGL2RenderingContext, programs: ReadonlyMap<string, EngineProgram>,
  keep: ReadonlyMap<string, EngineProgram> | null = null): void {
  const retained = new Set(keep ? [...keep.values()].map(p => p.handle) : []);
  const bound = gl.getParameter(gl.CURRENT_PROGRAM);
  for (const p of programs.values()) {
    if (!p.handle || retained.has(p.handle)) continue;
    // WebGL retains a deleted current program until another is bound. A shared
    // sky save/restore would otherwise try to rebind that delete-pending handle.
    if (p.handle === bound) gl.useProgram(null);
    gl.deleteProgram(p.handle); retained.add(p.handle);
  }
}
