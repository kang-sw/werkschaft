import type { ShaderPackHostFrame, ShaderPackSkyHost, ShaderPackSkyView } from "./engine-types.ts";
import type { ShaderPackFrameData, UniformLayout } from "./frame-data.ts";
import { createEnvBinder } from "./glsl-env.ts";
import type { ResolvedShader } from "./glsl-include.ts";
import { createStageCompatBinder } from "./glsl-stage-compat.ts";
import { createParamSimBinder } from "./glsl-uniforms.ts";
import type { CompiledExpression } from "./expr.ts";
import { PassLifecycle } from "./lifecycle.ts";
import type { DrawFields, PassSpec } from "./manifest-types.ts";
import type { SignalBank } from "./signals.ts";
import type { SimPreset } from "./sim/types.ts";
import { WS_SKY_UNITS } from "./sky-samplers.ts";
import type { PackTarget, TargetSet } from "./targets.ts";
import type { MeshBuffers } from "./topology.ts";

/** Setup-only hardware limit; minimal contexts use the WebGL2 minimum. */
export function passInputOverflow(gl: WebGL2RenderingContext, spec: PassSpec): string | null {
  const reported = Number(gl.getParameter(gl.MAX_TEXTURE_IMAGE_UNITS));
  const maxUnits = Number.isFinite(reported) && reported > 0 ? reported : 16;
  const available = Math.max(0, maxUnits - WS_SKY_UNITS.count);
  const count = "inputs" in spec ? Object.keys(spec.inputs ?? {}).length : 0;
  return count > available ? `Pass ${spec.id} quarantined: ${count} inputs exceed ${available} available texture units` : null;
}

// Retained target identity also survives transactional executor replacement.
const partialBakes = new WeakSet<PackTarget>();

export interface PassExecutionContext {
  frame: ShaderPackHostFrame;
  data: ShaderPackFrameData;
  targets: TargetSet;
  textures: ReadonlyMap<string, WebGLTexture>;
  sim: SimPreset | null;
  sky: ShaderPackSkyHost | null;
  now: () => number;
  view: ShaderPackSkyView | null;
}

export interface PassExecutorState {
  tile: number;
  previousMatrix: Float32Array;
  bakingMatrix: Float32Array;
}

export interface PassExecutor {
  readonly spec: PassSpec;
  readonly lifecycle: PassLifecycle;
  /** Reused until this executor is retired; consume before the next execute. */
  execute(ctx: PassExecutionContext): { drawCalls: number; complete: boolean };
  reset(): void;
  /** Hot-reload only: snapshots own their arrays; lifecycle transfers separately. */
  snapshotState(): PassExecutorState;
  /** Parent verifies matching program, pass, inputs and retained target surfaces. */
  restoreState(state: PassExecutorState): void;
  readonly inputSignature: string;
}

/** Parent gates lifecycle before execute and marks it only after completion.
 * Targets publish here, per writer; mipmap policy stays with the parent.
 * Programs and meshes belong to the parent and survive reset.
 */
export function createPassExecutor(gl: WebGL2RenderingContext, spec: PassSpec, bank: SignalBank,
  options: { program?: WebGLProgram; frag?: ResolvedShader; vert?: ResolvedShader; mesh?: MeshBuffers; layout: UniformLayout }): PassExecutor {
  const lifecycle = new PassLifecycle(bank, spec.type, spec.lifecycle);
  const result = { drawCalls: 0, complete: true };
  const overflow = passInputOverflow(gl, spec);
  if (overflow) {
    const empty = new Float32Array(16);
    return { spec, lifecycle, inputSignature: JSON.stringify("inputs" in spec ? spec.inputs : {}),
      execute: () => result, reset() { lifecycle.invalidate(); },
      snapshotState: () => ({ tile: 0, previousMatrix: empty.slice(), bakingMatrix: empty.slice() }),
      restoreState() {} };
  }
  const draw = "frag" in spec ? spec : null;
  const program = options.program;
  if (draw && !program) throw new Error("Drawing pass requires a program: " + spec.id);
  if (spec.type === "mesh" && !options.mesh) throw new Error("Mesh pass requires buffers: " + spec.id);
  const include = options.frag?.engineInclude ?? options.vert?.engineInclude;
  const bind = !program ? null : include === "ws/env.glsl" ? createEnvBinder(gl, program, options.layout) :
    include === "ws/stage-compat.glsl" ? createStageCompatBinder(gl, program,
      { ...options.layout, bakedSky: options.frag?.engineInclude === "ws/stage-compat.glsl" && options.frag.stageCompat === "terrestrial" }) :
      createParamSimBinder(gl, program, options.layout);
  const entries = Object.entries(draw?.inputs ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const inputSignature = JSON.stringify(entries);
  const inputs = entries.map(([uniform, ref], index) => {
    const [kind, name, suffix] = ref.split(":");
    return { kind, name: name!, previous: suffix === "prev", unit: WS_SKY_UNITS.count + index,
      location: gl.getUniformLocation(program!, uniform) };
  });
  const previousMatrix = new Float32Array(16), bakingMatrix = new Float32Array(16);
  function identity(matrix: Float32Array) { matrix.fill(0); matrix[0] = matrix[5] = matrix[10] = matrix[15] = 1; }
  identity(previousMatrix);
  let tile = 0;
  const tiledLocation = spec.type === "tiled" && spec.reproject && program
    ? gl.getUniformLocation(program, "uTiledPrevViewProj") : null;
  const camera: [number, number, number] = [0, 0, 0], lens: [number, number, number] = [0, .15, 90];
  const precipOptions = { depth: spec.type === "ws-precip" && !!spec.depth, camera, lens };
  const cameraExpressions: Array<CompiledExpression | null> = [null, null, null];
  const lensExpressions: Array<CompiledExpression | null> = [null, null, null];
  if (spec.type === "ws-precip") {
    for (let i = 0; i < 3; i++) {
      const c = spec.camera?.[i], l = spec.lens?.[i];
      if (typeof c === "string") cameraExpressions[i] = bank.compile(c);
      else if (c !== undefined) camera[i] = c;
      if (typeof l === "string") lensExpressions[i] = bank.compile(l);
      else if (l !== undefined) lens[i] = l;
    }
  }

  function bindTarget(ctx: PassExecutionContext): PackTarget | null {
    const name = spec.type === "composite" ? "screen" : "target" in spec ? spec.target ?? "screen" : "screen";
    if (name === "screen") {
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, ctx.frame.width, ctx.frame.height);
      gl.enable(gl.SCISSOR_TEST);
      gl.scissor(0, ctx.frame.y, ctx.frame.width, ctx.frame.rows);
      return null;
    }
    const target = ctx.targets.targets.get(name);
    if (!target) throw new Error("Pass target is unavailable: " + name);
    // Geometry and host overlays append to the published image. Fullscreen
    // writers build a new image in back, then publish it after completion.
    const surface = target.spec.pingPong && (spec.type === "mesh" || spec.type === "ws-sky" || spec.type === "ws-precip")
      ? target.previous : target.current;
    gl.bindFramebuffer(gl.FRAMEBUFFER, surface.framebuffer);
    gl.viewport(0, 0, surface.width, surface.height);
    gl.disable(gl.SCISSOR_TEST);
    return target;
  }

  function state(fields: Partial<DrawFields>) {
    const depth = fields.depth ?? "off";
    if (depth === "off") gl.disable(gl.DEPTH_TEST);
    else {
      gl.enable(gl.DEPTH_TEST);
      gl.depthFunc(depth === "always" ? gl.ALWAYS : depth === "less" ? gl.LESS : gl.LEQUAL);
    }
    gl.depthMask(fields.depthWrite ?? depth !== "off");
    const color = fields.colorWrite ?? true;
    gl.colorMask(color, color, color, color);
    if (!fields.blend || fields.blend === "none") gl.disable(gl.BLEND);
    else {
      gl.enable(gl.BLEND);
      gl.blendEquation(fields.blend === "max" ? gl.MAX : gl.FUNC_ADD);
      gl.blendFunc(fields.blend === "alpha" ? gl.SRC_ALPHA : gl.ONE,
        fields.blend === "alpha" ? gl.ONE_MINUS_SRC_ALPHA : gl.ONE);
    }
    if (!fields.cull || fields.cull === "none") gl.disable(gl.CULL_FACE);
    else { gl.enable(gl.CULL_FACE); gl.cullFace(fields.cull === "front" ? gl.FRONT : gl.BACK); }
  }

  function clear() {
    const value = draw?.clear;
    if (!value) return;
    let mask = 0;
    if (value.color) {
      gl.colorMask(true, true, true, true);
      gl.clearColor(value.color[0], value.color[1], value.color[2], value.color[3]);
      mask |= gl.COLOR_BUFFER_BIT;
    }
    if (value.depth) { gl.depthMask(true); mask |= gl.DEPTH_BUFFER_BIT; }
    if (mask) gl.clear(mask);
  }

  function bindProgram(ctx: PassExecutionContext, target: PackTarget | null) {
    gl.useProgram(program!);
    // ABI resolution describes the complete destination, never its clipped rows.
    const width = ctx.data.width, height = ctx.data.height;
    ctx.data.width = target?.current.width ?? ctx.frame.width;
    ctx.data.height = target?.current.height ?? ctx.frame.height;
    try { bind!(ctx.data); }
    finally { ctx.data.width = width; ctx.data.height = height; }
    for (let i = 0; i < inputs.length; i++) {
      const input = inputs[i]!;
      if (input.location === null) continue;
      const targetInput = input.kind === "target" ? ctx.targets.targets.get(input.name) : null;
      let surface = targetInput?.current;
      if (targetInput?.spec.pingPong) {
        // While tiled work occupies back, history falls back to the promoted
        // image rather than exposing a partially baked frame.
        surface = input.previous && !partialBakes.has(targetInput) ? targetInput.current : targetInput.previous;
        if (targetInput === target) {
          // Fullscreen writers draw into current; mesh appends to previous.
          // Both spellings must avoid the attached framebuffer.
          surface = spec.type === "mesh"
            ? (partialBakes.has(targetInput) ? undefined : targetInput.current) : targetInput.previous;
        }
      } else if (targetInput === target) surface = undefined;
      const texture = targetInput ? surface?.texture :
        input.kind === "texture" ? ctx.textures.get(input.name) :
        input.kind === "sim" ? ctx.sim?.outputTexture(input.name as "field" | "trail") : null;
      gl.activeTexture(gl.TEXTURE0 + input.unit);
      gl.bindTexture(gl.TEXTURE_2D, texture ?? null);
      gl.uniform1i(input.location, input.unit);
    }
    gl.activeTexture(gl.TEXTURE0);
    gl.bindVertexArray(options.mesh?.vao ?? null);
  }

  function issueDraw() {
    const mesh = options.mesh;
    if (spec.type === "mesh" && mesh) {
      if (mesh.indexType === null) gl.drawArraysInstanced(mesh.mode, 0, mesh.count, mesh.instances);
      else gl.drawElementsInstanced(mesh.mode, mesh.count, mesh.indexType, 0, mesh.instances);
    } else gl.drawArrays(gl.TRIANGLES, 0, 3);
    result.drawCalls++;
  }

  const skyState = {};
  return {
    spec, lifecycle, inputSignature,
    execute(ctx) {
      result.drawCalls = 0; result.complete = true;
      if (spec.type === "sim") return result;
      if (spec.type === "ws-sky") {
        ctx.data.sky = ctx.sky?.binding() ?? null;
        if (spec.draw && ctx.sky && ctx.view) {
          bindTarget(ctx);
          state(skyState); ctx.sky.drawBackdrop(ctx.view);
          result.drawCalls = 1;
        }
        return result;
      }
      if (spec.type === "ws-precip") {
        if (!ctx.sky || !ctx.view) return result;
        for (let i = 0; i < 3; i++) {
          if (cameraExpressions[i]) camera[i] = bank.evaluate(cameraExpressions[i]!);
          if (lensExpressions[i]) lens[i] = bank.evaluate(lensExpressions[i]!);
        }
        bindTarget(ctx);
        state(skyState);
        if (ctx.sky.drawPrecipitation(ctx.view, precipOptions)) result.drawCalls = 1;
        return result;
      }
      const target = bindTarget(ctx);
      if (spec.type === "tiled") partialBakes.add(target!);
      if (spec.type !== "tiled" || tile === 0) clear();
      state(draw!);
      bindProgram(ctx, target);
      if (spec.type === "tiled") {
        const start = ctx.now(), columns = spec.tiles[0], rows = spec.tiles[1], count = columns * rows;
        if (tile === 0) bakingMatrix.set(ctx.data.camera.uViewProj);
        if (tiledLocation !== null) gl.uniformMatrix4fv(tiledLocation, false, previousMatrix);
        gl.enable(gl.SCISSOR_TEST);
        const width = target!.current.width, height = target!.current.height;
        do {
          const x = tile % columns, y = Math.floor(tile / columns);
          const left = Math.floor(x * width / columns), bottom = Math.floor(y * height / rows);
          gl.scissor(left, bottom, Math.floor((x + 1) * width / columns) - left,
            Math.floor((y + 1) * height / rows) - bottom);
          issueDraw(); tile++;
        } while (tile < count && ctx.now() - start < (spec.budgetMs ?? 2));
        gl.disable(gl.SCISSOR_TEST);
        result.complete = tile === count;
        if (result.complete) { partialBakes.delete(target!); target!.swap(); previousMatrix.set(bakingMatrix); tile = 0; }
      } else { issueDraw(); if (spec.type !== "mesh") target?.swap(); }
      return result;
    },
    reset() {
      tile = 0; identity(previousMatrix); bakingMatrix.fill(0);
      result.drawCalls = 0; result.complete = true; lifecycle.invalidate();
    },
    snapshotState() { return { tile, previousMatrix: previousMatrix.slice(), bakingMatrix: bakingMatrix.slice() }; },
    restoreState(state) {
      tile = state.tile; previousMatrix.set(state.previousMatrix); bakingMatrix.set(state.bakingMatrix);
    },
  };
}
