import { makeProgram } from "../scenery/sky-gl.ts";
import type { SkyEnvironmentFrame } from "../scenery/types.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";
import { precipitationActive } from "./sky-adapter.ts";
import type { Frame } from "./renderer.ts";

export const PRECIP_VERT = GL3_COMMON_HEADER + `
uniform vec4 uPrecip;
uniform vec2 uWind;
uniform vec3 uCam;
uniform vec3 uLens; // tilt, near, far
out vec2 vUv;
out float vAlpha;
void main() {
  vec2 corners[6] = vec2[6](vec2(-1,-1), vec2(1,-1), vec2(1,1),
    vec2(-1,-1), vec2(1,1), vec2(-1,1));
  vec2 q = corners[gl_VertexID];
  float seed = float(gl_InstanceID) + 1.0;
  // additive recurrence: the shared cell hash repeats every 50 integer seeds
  vec3 r3 = fract(seed * vec3(0.8191725, 0.6710436, 0.5497005));
  float a = r3.x, b = r3.y;
  float z = 1.5 + 40.0 * r3.z;
  bool snow = uPrecip.x > 1.5;
  float speed = snow ? 1.6 : 19.0;
  float fall = uTime * speed;
  vec3 pos = uCam + vec3((a - 0.5) * 35.0, mod(b * 24.0 - fall, 24.0) - 8.0, z);
  pos.x += sin(uTime * 0.6 + seed) * (snow ? 0.35 : 0.02);
  pos.xz += uWind * mod(b * 3.0 + uTime, 3.0) * 0.10;
  float radius = snow ? 0.025 + 0.018 * a : 0.009;
  vec3 side = vec3(radius, 0.0, 0.0);
  vec3 along = snow ? vec3(0.0, radius, 0.0) : vec3(-uWind.x * 0.003, 0.21, -uWind.y * 0.003);
  pos += side * q.x + along * q.y;
  gl_Position = projectWin(pos, uCam, uLens.x, uLens.y, uLens.z);
  vUv = q;
  vAlpha = uPrecip.y * (1.0 - ss(24.0, 42.0, z)) * (snow ? 0.8 : 0.48);
}
`;
export const PRECIP_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + `
uniform vec4 uPrecip; // type, intensity, lightning, night
in vec2 vUv;
in float vAlpha;
out vec4 outColor;
void main() {
  float shape = uPrecip.x > 1.5 ? 1.0 - ss(0.25, 1.0, length(vUv))
    : (1.0 - ss(0.2, 1.0, abs(vUv.x))) * (1.0 - abs(vUv.y) * 0.5);
  float alpha = shape * vAlpha;
  if (alpha < 0.005) discard;
  vec3 light = uAmb * 0.65 + uKeyCol * 0.4
    + mix(vec3(0.16), vec3(0.04, 0.06, 0.11), uPrecip.w) + uPrecip.z * vec3(0.6, 0.7, 1.0);
  outColor = vec4(finish(light).rgb, alpha);
}
`;

export function createStagePrecip(gl: WebGL2RenderingContext) {
  const p = makeProgram(gl, PRECIP_VERT, PRECIP_FRAG, "left-precip");
  const vao = gl.createVertexArray();
  if (!vao) { gl.deleteProgram(p.program); throw new Error("Stage precipitation allocation failed"); }
  // Positions and corners use gl_InstanceID/gl_VertexID: no particle buffers.
  const names = ["uRes", "uDpr", "uTime", "uWin", "uProjection", "uPrecip", "uWind", "uCam", "uLens", "uAmb", "uKeyCol"] as const;
  const u = Object.fromEntries(names.map(name => [name, gl.getUniformLocation(p.program, name)]));
  return {
    render(frame: Frame, e: SkyEnvironmentFrame, count: number, depth: boolean,
      camera: [number, number, number], lens: [number, number, number]) {
      if (!precipitationActive(e)) return;
      if (depth) gl.enable(gl.DEPTH_TEST); else gl.disable(gl.DEPTH_TEST);
      gl.depthFunc(gl.LEQUAL);
      gl.depthMask(false);
      gl.disable(gl.CULL_FACE);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
      gl.useProgram(p.program);
      gl.bindVertexArray(vao);
      gl.uniform2f(u.uRes!, frame.w, frame.h);
      gl.uniform1f(u.uDpr!, frame.dpr);
      gl.uniform1f(u.uTime!, frame.time);
      gl.uniform4f(u.uWin!, ...frame.win);
      gl.uniform4f(u.uProjection!, ...frame.projection);
      gl.uniform4f(u.uPrecip!, e.precipType, e.precipIntensity, e.lightning, e.nightFactor);
      gl.uniform2f(u.uWind!, e.windVec[0], -e.windVec[1]);
      gl.uniform3f(u.uCam!, ...camera);
      gl.uniform3f(u.uLens!, ...lens);
      gl.uniform3f(u.uAmb!, ...e.ambientColor);
      gl.uniform3f(u.uKeyCol!, ...e.keyCol);
      gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, count);
      gl.disable(gl.BLEND);
      gl.depthMask(true);
    },
    dispose() { gl.deleteVertexArray(vao); gl.deleteProgram(p.program); },
  };
}
