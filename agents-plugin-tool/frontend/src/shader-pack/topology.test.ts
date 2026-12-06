import assert from "node:assert/strict";
import test from "node:test";
import { buildTopology, buildIndexedMesh, createMeshBuffers, MESH_BUDGETS } from "./topology.ts";
import type { BuiltMesh } from "./topology.ts";
import type { MeshGeometryFile, MeshTopology } from "./manifest-types.ts";
import { recordingGL } from "./testing/recording-gl.ts";

test("context loss drops mesh handles with zero GL calls and rebuild retains CPU geometry", () => {
  const r = recordingGL(), mesh = createMeshBuffers(r.gl, buildTopology("box"));
  r.reset(); mesh.onContextLost(); assert.equal(r.calls.length, 0); assert.equal(mesh.buffers.length, 0);
  assert.throws(() => mesh.vao, /disposed/);
  mesh.rebuild(); assert.equal(mesh.buffers.length, 2); assert.equal(r.calls.filter(c => c.name.startsWith("delete")).length, 0);
  mesh.dispose();
});

const cases: Array<[Exclude<MeshTopology, "indexed" | "points">, Record<string, unknown>, number, number]> = [
  ["grid", { cells: [3, 2] }, 12, 36], ["blade", { segments: 3 }, 8, 18],
  ["ribbon", { segments: 4 }, 10, 24], ["billboard", {}, 4, 6], ["box", {}, 24, 36],
  ["sphere", { segments: [8, 4] }, 45, 192], ["cylinder", { segments: 8, caps: false }, 18, 48],
  ["cylinder", { segments: 8, caps: true }, 38, 96],
];
function assertWinding(mesh: BuiltMesh) {
  for (let i = 0; i < mesh.indices!.length; i += 3) {
    const a = mesh.indices![i]! * 8, b = mesh.indices![i + 1]! * 8, c = mesh.indices![i + 2]! * 8, v = mesh.vertices;
    const ab = [v[b]! - v[a]!, v[b + 1]! - v[a + 1]!, v[b + 2]! - v[a + 2]!];
    const ac = [v[c]! - v[a]!, v[c + 1]! - v[a + 1]!, v[c + 2]! - v[a + 2]!];
    const cross = [ab[1]! * ac[2]! - ab[2]! * ac[1]!, ab[2]! * ac[0]! - ab[0]! * ac[2]!, ab[0]! * ac[1]! - ab[1]! * ac[0]!];
    // Use the triangle's summed normals; a pole vertex can have zero-area triangles.
    const dot = cross.reduce((sum, n, k) => sum + n * (v[a + 3 + k]! + v[b + 3 + k]! + v[c + 3 + k]!), 0);
    assert.ok(dot >= -1e-7, "triangle winding follows its outward normal");
  }
}

for (const [topology, params, vertices, indices] of cases) test(`${topology} ${JSON.stringify(params)} counts, canonical ABI and winding`, () => {
  const built = buildTopology(topology, params);
  assert.equal(built.vertexCount, vertices); assert.equal(built.vertices.length, vertices * 8);
  assert.equal(built.count, indices); assert.equal(built.indices!.length, indices);
  assert.ok(built.indices instanceof Uint16Array); assert.deepEqual(built.widths, [3, 3, 2]);
  for (const index of built.indices!) assert.ok(index < vertices);
  for (let i = 0; i < vertices; i++) {
    const offset = i * 8;
    assert.ok(Math.abs(Math.hypot(...built.vertices.subarray(offset + 3, offset + 6)) - 1) < 1e-6);
    assert.ok(built.vertices[offset + 6]! >= 0 && built.vertices[offset + 6]! <= 1);
    assert.ok(built.vertices[offset + 7]! >= 0 && built.vertices[offset + 7]! <= 1);
  }
  assertWinding(built);
  const r = recordingGL(), buffers = createMeshBuffers(r.gl, built);
  const attrs = r.calls.filter(c => c.name === "vertexAttribPointer").map(c => c.args);
  assert.deepEqual(attrs, [[0, 3, r.gl.FLOAT, false, 32, 0], [1, 3, r.gl.FLOAT, false, 32, 12], [2, 2, r.gl.FLOAT, false, 32, 24]]);
  assert.equal(buffers.indexType, r.gl.UNSIGNED_SHORT); assert.equal(buffers.mode, r.gl.TRIANGLES);
  assert.equal(buffers.count, indices); buffers.dispose();
});

test("points use gl_VertexID and an empty VAO with no attributes or buffers", () => {
  const mesh = buildTopology("points", { count: 1024 });
  assert.equal(mesh.vertexCount, 1024); assert.equal(mesh.count, 1024);
  assert.equal(mesh.vertices.length, 0); assert.equal(mesh.indices, undefined);
  const r = recordingGL(), buffers = createMeshBuffers(r.gl, mesh);
  assert.equal(buffers.mode, r.gl.POINTS); assert.equal(buffers.indexType, null);
  assert.equal(r.calls.filter(c => c.name === "createBuffer").length, 0);
  assert.equal(r.calls.filter(c => c.name === "vertexAttribPointer").length, 0);
  buffers.dispose();
});

test("indexed geometry and instances use consecutive attribute locations, stride and divisors", () => {
  const geometry = { widths: [3, 2], data: [0, 0, 0, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1], indices: [0, 1, 2] };
  const instanceFile = { widths: [4, 1], data: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] };
  const mesh = buildIndexedMesh(geometry, instanceFile);
  assert.equal(mesh.vertexCount, 3); assert.equal(mesh.instances, 2); assert.ok(mesh.indices instanceof Uint16Array);
  const r = recordingGL(), buffers = createMeshBuffers(r.gl, mesh);
  assert.deepEqual(r.calls.filter(c => c.name === "vertexAttribPointer").map(c => c.args), [
    [0, 3, r.gl.FLOAT, false, 20, 0], [1, 2, r.gl.FLOAT, false, 20, 12],
    [2, 4, r.gl.FLOAT, false, 20, 0], [3, 1, r.gl.FLOAT, false, 20, 16],
  ]);
  assert.deepEqual(r.calls.filter(c => c.name === "vertexAttribDivisor").map(c => c.args), [[0, 0], [1, 0], [2, 1], [3, 1]]);
  assert.ok(r.calls.some(c => c.name === "bindBuffer" && c.args[0] === r.gl.ELEMENT_ARRAY_BUFFER));
  assert.equal(r.uploads.length, 3); buffers.dispose();
});

test("quality caps drawn instances by vertices and instance budget while retaining geometry", () => {
  const r = recordingGL();
  for (const quality of ["low", "balanced", "high"] as const) {
    const box = buildTopology("box", {}, { quality, instances: 20000 });
    assert.equal(box.instances, Math.floor(MESH_BUDGETS[quality].vertices / 24));
    const point = buildTopology("points", { count: 1 }, { quality, instances: 20000 });
    assert.equal(point.instances, MESH_BUDGETS[quality].instances);
  }
  const built = buildTopology("grid", { cells: [255, 255] }, { quality: "low", instances: 50 });
  assert.equal(built.vertexCount, 65536); assert.equal(built.instances, 1);
  const mesh = buildTopology("billboard", {}, { quality: "high", instances: 20000 });
  const buffers = createMeshBuffers(r.gl, mesh);
  r.reset(); buffers.setQuality("low"); assert.equal(buffers.instances, 4096);
  buffers.setQuality("high"); assert.equal(buffers.instances, 16384); assert.equal(r.calls.length, 0);
  buffers.dispose();
});

test("index 65535 widens only the GPU indices to avoid WebGL2 primitive restart", () => {
  const geometry: MeshGeometryFile = { widths: [1], data: new Array<number>(65536).fill(0), indices: [0, 1, 65535] };
  for (const mesh of [buildTopology("grid", { cells: [255, 255] }), buildIndexedMesh(geometry)]) {
    assert.ok(mesh.indices instanceof Uint32Array);
    const r = recordingGL(), buffers = createMeshBuffers(r.gl, mesh);
    assert.equal(buffers.indexType, r.gl.UNSIGNED_INT);
    r.gl.drawElements(buffers.mode, buffers.count, buffers.indexType!, 0);
    assert.ok(r.calls.some(c => c.name === "drawElements" && c.args[2] === r.gl.UNSIGNED_INT));
    buffers.dispose();
  }
  assert.throws(() => buildIndexedMesh({ ...geometry, data: [...geometry.data, 0] }), /65,536/);
  assert.throws(() => buildIndexedMesh({ ...geometry, indices: [0, 1, 65536] }), /uint16/);
});

test("mesh buffers restore from retained CPU data without deleting handles from lost context", () => {
  const r = recordingGL(), buffers = createMeshBuffers(r.gl, buildTopology("box"));
  const previous = buffers.vao, restored = recordingGL();
  buffers.rebuild(restored.gl); assert.notEqual(buffers.vao, previous);
  assert.equal(restored.uploads.length, 2);
  assert.equal(restored.calls.filter(c => c.name.startsWith("delete")).length, 0);
  buffers.dispose(); buffers.dispose();
  assert.equal(restored.calls.filter(c => c.name === "deleteBuffer").length, 2);
  assert.equal(restored.calls.filter(c => c.name === "deleteVertexArray").length, 1);
});
