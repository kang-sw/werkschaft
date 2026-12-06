import { PACK_LIMITS } from "./manifest-types.ts";
import type { MeshGeometryFile, MeshInstanceFile, MeshTopology } from "./manifest-types.ts";
import type { PackQuality } from "./targets.ts";

/** The vertex budget limits vertices × drawn instances, with one complete mesh
 * as the minimum. Quality changes never truncate topology or reject a live mesh.
 */
export const MESH_BUDGETS = {
  low: { vertices: 16_384, instances: 4_096 },
  balanced: { vertices: 32_768, instances: 8_192 },
  high: { vertices: 65_536, instances: 16_384 },
} as const;
export interface MeshBuildOptions { quality?: PackQuality; instances?: number }
export interface BuiltMesh {
  /** Canonical ABI: aPos vec3 @0, aNormal vec3 @1, aUv vec2 @2,
   * interleaved with a 32-byte stride. Indexed files use widths[k] @k.
   * Instance attributes continue after the vertex attributes, divisor 1.
   * Points have no attributes: position is derived from gl_VertexID.
   */
  vertices: Float32Array; widths: readonly number[]; indices?: Uint16Array | Uint32Array;
  instanceData?: Float32Array; instanceWidths?: readonly number[];
  vertexCount: number; count: number; instances: number; requestedInstances: number;
  mode: "triangles" | "points";
}

export function meshInstanceCount(vertexCount: number, requested: number, quality: PackQuality): number {
  const budget = MESH_BUDGETS[quality];
  return Math.max(1, Math.min(Math.floor(requested), budget.instances, Math.floor(budget.vertices / vertexCount)));
}

function integer(value: unknown, min: number, max: number, name: string): number {
  if (typeof value !== "number" || !Number.isInteger(value) || value < min || value > max) throw new Error("Invalid mesh " + name);
  return value;
}
function finish(vertices: Float32Array, widths: readonly number[], indices: Uint16Array | Uint32Array | undefined,
  vertexCount: number, options: MeshBuildOptions, mode: BuiltMesh["mode"] = "triangles"): BuiltMesh {
  if (vertexCount > PACK_LIMITS.maxMeshVertices) throw new Error("Mesh exceeds the 65,536 vertex cap");
  const requestedInstances = integer(options.instances ?? 1, 1, Number.MAX_SAFE_INTEGER, "instances");
  return { vertices, widths, indices, vertexCount, count: indices?.length ?? vertexCount,
    requestedInstances, instances: meshInstanceCount(vertexCount, requestedInstances, options.quality ?? "balanced"), mode };
}

/** WebGL2 reserves 65535 as the fixed restart sentinel for ushort elements.
 * JSON indices remain in the uint16 range; widen only the GPU representation.
 */
function elementData(indices: number[]): Uint16Array | Uint32Array {
  return indices.some(index => index === 65_535) ? new Uint32Array(indices) : new Uint16Array(indices);
}

/** Canonical unit topologies: grid in XZ [-.5,.5]; billboard in XY [-.5,.5];
 * blade/ribbon XY, y=0..1; box centred unit cube; sphere radius .5; cylinder
 * radius .5, y=-.5..+.5. Normals and triangle winding face outwards.
 */
export function buildTopology(topology: Exclude<MeshTopology, "indexed">, params: Record<string, unknown> = {},
  options: MeshBuildOptions = {}): BuiltMesh {
  const data: number[] = [], indices: number[] = [];
  const vertex = (x: number, y: number, z: number, nx: number, ny: number, nz: number, u: number, v: number) => {
    data.push(x, y, z, nx, ny, nz, u, v); return data.length / 8 - 1;
  };
  function patch(nx: number, ny: number, point: (u: number, v: number) => number[], reverse = false) {
    for (let y = 0; y <= ny; y++) for (let x = 0; x <= nx; x++) {
      const u = x / nx, v = y / ny, p = point(u, v);
      vertex(p[0]!, p[1]!, p[2]!, p[3]!, p[4]!, p[5]!, u, v);
    }
    for (let y = 0; y < ny; y++) for (let x = 0; x < nx; x++) {
      const a = y * (nx + 1) + x, b = a + 1, c = a + nx + 1, d = c + 1;
      indices.push(...(reverse ? [a, c, b, b, c, d] : [a, b, c, b, d, c]));
    }
  }
  if (topology === "points") {
    const count = integer(params.count, 1, PACK_LIMITS.maxMeshInstances, "point count");
    return finish(new Float32Array(), [], undefined, count, options, "points");
  }
  if (topology === "grid") {
    const cells = params.cells;
    if (!Array.isArray(cells) || cells.length !== 2) throw new Error("Invalid mesh grid cells");
    const x = integer(cells[0], 1, 255, "grid x"), y = integer(cells[1], 1, 255, "grid y");
    patch(x, y, (u, v) => [u - 0.5, 0, v - 0.5, 0, 1, 0], true);
  } else if (topology === "billboard" || topology === "blade" || topology === "ribbon") {
    const segments = topology === "billboard" ? 1 : integer(params.segments ?? 1, 1, 64, "segments");
    patch(1, segments, (u, v) => [u - 0.5, v - (topology === "billboard" ? 0.5 : 0), 0, 0, 0, 1]);
  } else if (topology === "sphere") {
    const segments = params.segments;
    if (!Array.isArray(segments) || segments.length !== 2) throw new Error("Invalid mesh sphere segments");
    const lon = integer(segments[0], 3, 128, "longitude"), lat = integer(segments[1], 2, 64, "latitude");
    patch(lon, lat, (u, v) => {
      const phi = u * Math.PI * 2, theta = v * Math.PI;
      const x = Math.sin(theta) * Math.cos(phi), y = Math.cos(theta), z = Math.sin(theta) * Math.sin(phi);
      return [x * 0.5, y * 0.5, z * 0.5, x, y, z];
    });
  } else if (topology === "cylinder") {
    const segments = integer(params.segments, 3, 128, "cylinder segments");
    patch(segments, 1, (u, v) => {
      const angle = u * Math.PI * 2, x = Math.cos(angle), z = Math.sin(angle);
      return [x * 0.5, v - 0.5, z * 0.5, x, 0, z];
    }, true);
    if (params.caps !== false) for (const sign of [-1, 1]) {
      const center = vertex(0, sign * 0.5, 0, 0, sign, 0, 0.5, 0.5);
      for (let i = 0; i <= segments; i++) {
        const angle = i / segments * Math.PI * 2, x = Math.cos(angle) * 0.5, z = Math.sin(angle) * 0.5;
        vertex(x, sign * 0.5, z, 0, sign, 0, x + 0.5, z + 0.5);
      }
      for (let i = 0; i < segments; i++) {
        const a = center + 1 + i, b = a + 1;
        indices.push(...(sign > 0 ? [center, b, a] : [center, a, b]));
      }
    }
  } else if (topology === "box") {
    const faces = [
      [[1, 0, 0], [0, 0, -1], [0, 1, 0]], [[-1, 0, 0], [0, 0, 1], [0, 1, 0]],
      [[0, 1, 0], [1, 0, 0], [0, 0, -1]], [[0, -1, 0], [1, 0, 0], [0, 0, 1]],
      [[0, 0, 1], [1, 0, 0], [0, 1, 0]], [[0, 0, -1], [-1, 0, 0], [0, 1, 0]],
    ];
    for (const [normal, axisU, axisV] of faces) {
      const base = data.length / 8;
      for (const [u, v] of [[0, 0], [1, 0], [0, 1], [1, 1]]) {
        const p = normal!.map((n, k) => n * 0.5 + axisU![k]! * (u! - 0.5) + axisV![k]! * (v! - 0.5));
        vertex(p[0]!, p[1]!, p[2]!, normal![0]!, normal![1]!, normal![2]!, u!, v!);
      }
      indices.push(base, base + 1, base + 2, base + 1, base + 3, base + 2);
    }
  } else throw new Error("Unknown mesh topology");
  return finish(new Float32Array(data), [3, 3, 2], elementData(indices), data.length / 8, options);
}

function checkData(file: MeshInstanceFile): number {
  if (!file.widths.length || file.widths.length > 8 || file.widths.some(w => !Number.isInteger(w) || w < 1 || w > 4)) throw new Error("Invalid mesh attribute widths");
  const stride = file.widths.reduce((sum, w) => sum + w, 0), count = file.data.length / stride;
  if (!Number.isInteger(count) || count < 1 || file.data.some(n => !Number.isFinite(n))) throw new Error("Invalid mesh attribute data");
  return count;
}

export function buildIndexedMesh(geometry: MeshGeometryFile, instances?: MeshInstanceFile,
  options: MeshBuildOptions = {}): BuiltMesh {
  const count = checkData(geometry);
  if (count > PACK_LIMITS.maxMeshVertices) throw new Error("Mesh exceeds the 65,536 vertex cap");
  if (!geometry.indices.length || geometry.indices.length % 3 !== 0 || geometry.indices.some(i => !Number.isInteger(i) || i < 0 || i >= count || i > 65_535)) throw new Error("Invalid uint16 mesh indices");
  const instanceCount = instances ? checkData(instances) : options.instances ?? 1;
  const built = finish(new Float32Array(geometry.data), [...geometry.widths], elementData(geometry.indices), count,
    { ...options, instances: instanceCount });
  if (instances) {
    built.instanceData = new Float32Array(instances.data);
    built.instanceWidths = [...instances.widths];
  }
  return built;
}

export interface MeshBuffers {
  readonly vao: WebGLVertexArrayObject;
  readonly buffers: readonly WebGLBuffer[];
  readonly mode: number; readonly count: number; readonly indexType: number | null;
  readonly instances: number;
  setQuality(quality: PackQuality): void;
  dispose(): void;
  /** Retain CPU geometry while dropping invalid handles without GL calls. */
  onContextLost(): void;
  rebuild(gl?: WebGL2RenderingContext): void;
}

/** Retains CPU geometry for context restoration; no per-frame uploads. */
export function createMeshBuffers(context: WebGL2RenderingContext, built: BuiltMesh): MeshBuffers {
  let gl = context, vao: WebGLVertexArrayObject | null = null, instances = built.instances;
  const buffers: WebGLBuffer[] = [];
  function dispose() {
    for (const b of buffers) gl.deleteBuffer(b);
    if (vao) gl.deleteVertexArray(vao);
    buffers.length = 0; vao = null;
  }
  function allocate() {
    vao = gl.createVertexArray();
    if (!vao) throw new Error("Mesh vertex array allocation failed");
    try {
      gl.bindVertexArray(vao);
      let location = 0;
      function upload(target: number, data: Float32Array | Uint16Array | Uint32Array) {
        const buffer = gl.createBuffer();
        if (!buffer) throw new Error("Mesh buffer allocation failed");
        buffers.push(buffer); gl.bindBuffer(target, buffer); gl.bufferData(target, data, gl.STATIC_DRAW);
      }
      function attributes(data: Float32Array, widths: readonly number[], divisor: number) {
        if (!widths.length) return;
        upload(gl.ARRAY_BUFFER, data);
        const stride = widths.reduce((sum, w) => sum + w, 0) * 4;
        let offset = 0;
        for (const width of widths) {
          gl.enableVertexAttribArray(location); gl.vertexAttribPointer(location, width, gl.FLOAT, false, stride, offset);
          gl.vertexAttribDivisor(location, divisor); location++; offset += width * 4;
        }
      }
      attributes(built.vertices, built.widths, 0);
      if (built.instanceData) attributes(built.instanceData, built.instanceWidths!, 1);
      if (built.indices) upload(gl.ELEMENT_ARRAY_BUFFER, built.indices);
    } catch (error) { dispose(); throw error; }
    finally { gl.bindVertexArray(null); gl.bindBuffer(gl.ARRAY_BUFFER, null); }
  }
  allocate();
  return {
    get vao() { if (!vao) throw new Error("Mesh buffers are disposed"); return vao; }, buffers,
    get mode() { return built.mode === "points" ? gl.POINTS : gl.TRIANGLES; }, count: built.count,
    get indexType() { return built.indices instanceof Uint32Array ? gl.UNSIGNED_INT : built.indices ? gl.UNSIGNED_SHORT : null; }, get instances() { return instances; },
    setQuality(quality) { instances = meshInstanceCount(built.vertexCount, built.requestedInstances, quality); },
    dispose,
    onContextLost() { buffers.length = 0; vao = null; },
    rebuild(restored = gl) { buffers.length = 0; vao = null; gl = restored; allocate(); },
  };
}
