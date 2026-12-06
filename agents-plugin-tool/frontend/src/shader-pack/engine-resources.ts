import type { ShaderPackSource } from "./contract-types.ts";
import type { MeshGeometryFile, MeshInstanceFile, ShaderPackManifest } from "./manifest-types.ts";
import { buildIndexedMesh, buildTopology, createMeshBuffers } from "./topology.ts";
import type { BuiltMesh, MeshBuffers } from "./topology.ts";
import type { PackQuality, TargetPlan, TargetSet } from "./targets.ts";
import { createTargetSet } from "./targets.ts";
import { createLensWaterV3 } from "./sim/lens-water-v3.ts";
import type { SimPreset } from "./sim/types.ts";

export interface EngineResources {
  targets: TargetSet;
  meshes: Map<string, MeshBuffers>;
  quad: MeshBuffers;
  textures: Map<string, WebGLTexture>;
  sim: SimPreset | null;
}

/** Compare allocation shape, not the manifest object (which also holds shaders). */
export function targetSignature(plan: TargetPlan): string {
  return JSON.stringify([plan.scale, plan.simWidth, plan.simHeight,
    plan.targets.map(t => [t.name, t.spec, t.width, t.height, t.format])]);
}

export function uploadPackTextures(gl: WebGL2RenderingContext, source: ShaderPackSource,
  into: Map<string, WebGLTexture>): void {
  for (const [name, spec] of Object.entries(source.manifest.textures ?? {})) {
    const texture = gl.createTexture();
    if (!texture) throw new Error("Pack texture allocation failed: " + spec.file);
    into.set(name, texture);
    const image = source.images[spec.file];
    if (!image) throw new Error("Decoded pack texture missing: " + spec.file);
    gl.bindTexture(gl.TEXTURE_2D, texture);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, gl.RGBA, gl.UNSIGNED_BYTE, image);
    const nearest = spec.filter === "nearest";
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, spec.mipmap
      ? nearest ? gl.NEAREST_MIPMAP_NEAREST : gl.LINEAR_MIPMAP_LINEAR : nearest ? gl.NEAREST : gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, nearest ? gl.NEAREST : gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, spec.wrap === "repeat" ? gl.REPEAT : gl.CLAMP_TO_EDGE);
    if (spec.mipmap) gl.generateMipmap(gl.TEXTURE_2D);
    if (gl.getError() !== gl.NO_ERROR) throw new Error("Pack texture upload failed: " + spec.file);
  }
}

function fullscreen(): BuiltMesh {
  return { vertices: new Float32Array([-1, -1, 3, -1, -1, 3]), widths: [2],
    vertexCount: 3, count: 3, instances: 1, requestedInstances: 1, mode: "triangles" };
}

/** A candidate borrows only the old targets/sim. Failure retires everything it
 * owns; success transfers those borrows before the old revision is retired. */
export function allocateResources(gl: WebGL2RenderingContext, source: ShaderPackSource,
  plan: TargetPlan, quality: PackQuality, old: EngineResources | null): EngineResources {
  let targets: TargetSet | null = null, quad: MeshBuffers | null = null, sim: SimPreset | null = null;
  const meshes = new Map<string, MeshBuffers>(), textures = new Map<string, WebGLTexture>();
  try {
    targets = old && targetSignature(old.targets.plan) === targetSignature(plan)
      ? old.targets : createTargetSet(gl, plan);
    quad = createMeshBuffers(gl, fullscreen());
    for (const p of source.manifest.passes) {
      if (p.type !== "mesh") continue;
      const built = p.topology === "indexed"
        ? buildIndexedMesh(JSON.parse(source.text[p.geometry!]!) as MeshGeometryFile,
          p.instanceData ? JSON.parse(source.text[p.instanceData]!) as MeshInstanceFile : undefined,
          { quality, instances: p.instances })
        : buildTopology(p.topology, p.topologyParams, { quality, instances: p.instances });
      meshes.set(p.id, createMeshBuffers(gl, built));
    }
    uploadPackTextures(gl, source, textures);
    const preset = simId(source.manifest);
    if (preset) {
      sim = old?.sim?.id === preset ? old.sim : createLensWaterV3(gl);
      if (sim !== old?.sim) sim.ensure(targets.plan.simWidth, targets.plan.simHeight);
    }
    if (gl.getError() !== gl.NO_ERROR) throw new Error("Pack resource allocation failed");
    return { targets, meshes, quad, textures, sim };
  } catch (error) {
    for (const mesh of meshes.values()) mesh.dispose();
    quad?.dispose();
    for (const texture of textures.values()) gl.deleteTexture(texture);
    if (targets && targets !== old?.targets) targets.dispose();
    if (sim && sim !== old?.sim) sim.dispose();
    throw error;
  }
}

export function simId(manifest: ShaderPackManifest): string | null {
  return manifest.passes.find(p => p.type === "sim")?.preset ?? null;
}

export function disposeResources(gl: WebGL2RenderingContext, resources: EngineResources,
  keep: EngineResources | null = null): void {
  for (const mesh of resources.meshes.values()) mesh.dispose();
  resources.quad.dispose();
  for (const texture of resources.textures.values()) gl.deleteTexture(texture);
  if (resources.targets !== keep?.targets) resources.targets.dispose();
  if (resources.sim !== keep?.sim) resources.sim?.dispose();
}
