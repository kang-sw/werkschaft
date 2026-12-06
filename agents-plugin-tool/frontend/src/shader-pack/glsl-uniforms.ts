import type { ParamSpec } from "./manifest-types.ts";
import type { ShaderPackFrameData, UniformLayout } from "./frame-data.ts";

/** bool params use GLSL bool and uniform1i; color params use vec3. */
export function paramDeclarations(params: UniformLayout["params"] = {}): string {
  return Object.entries(params).map(([name, spec]) =>
    `uniform ${spec.type === "color" ? "vec3" : spec.type} uParam_${name};`).join("\n");
}

/** Construct after manifest validation; locations and declaration traversal are setup-only. */
export function createParamSimBinder(gl: WebGL2RenderingContext, program: WebGLProgram, layout: UniformLayout) {
  const params = Object.entries(layout.params ?? {}).map(([name, spec]) =>
    ({ name, spec, location: gl.getUniformLocation(program, "uParam_" + name) }));
  const sims = (layout.simUniforms ?? []).map(name =>
    ({ name, location: gl.getUniformLocation(program, name) }));
  return (data: ShaderPackFrameData): void => {
    for (const p of params) {
      if (p.location === null) continue;
      const v = data.params[p.name] ?? p.spec.default;
      switch (p.spec.type) {
        case "float": gl.uniform1f(p.location, v as number); break;
        case "int": case "bool": gl.uniform1i(p.location, Number(v)); break;
        case "vec2": gl.uniform2fv(p.location, v as number[]); break;
        case "vec3": case "color": gl.uniform3fv(p.location, v as number[]); break;
        case "vec4": gl.uniform4fv(p.location, v as number[]); break;
      }
    }
    for (const s of sims) {
      if (s.location === null) continue;
      const v = data.simUniforms[s.name];
      if (!v) { gl.uniform4f(s.location, 0, 0, 0, 0); continue; }
      switch (v.length) {
        case 1: gl.uniform1fv(s.location, v); break;
        case 2: gl.uniform2fv(s.location, v); break;
        case 3: gl.uniform3fv(s.location, v); break;
        case 4: gl.uniform4fv(s.location, v); break;
      }
    }
  };
}

/** Exact SIM_PRESETS v1 values are vec4; declaration belongs to pack GLSL. */
export type ParamDefinitions = Readonly<Record<string, ParamSpec>>;

export function uniformLocations(gl: WebGL2RenderingContext, program: WebGLProgram, names: readonly string[]) {
  const locations: Record<string, WebGLUniformLocation | null> = {};
  for (const name of names) locations[name] = gl.getUniformLocation(program, name);
  return locations;
}
