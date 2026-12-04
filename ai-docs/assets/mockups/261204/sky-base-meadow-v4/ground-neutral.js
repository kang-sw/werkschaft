// Swappable Ground Scenario B: Cloud-Tuning Calibration Ground (1 Draw Call).
// Proves the ground-agnostic Sky & Cloud Base contract in complete isolation:
// clean matte horizon plane with anti-aliased distance rings + calm reflective center disc,
// consuming live sampleCloudShadow(worldXZ) and sampleBakedSkyRGBA(reflectDir) directly.

import { compileProgram } from './math-utils.js';
import { SKY_BASE_GLSL } from './sky-base.js';

const NEUTRAL_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
void main() {
  vWorld = aPos;
  gl_Position = uViewProj * vec4(aPos, 1.0);
}`;

const NEUTRAL_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
out vec4 oFrag;

float ringLine(float r, float radius, float width) {
  float d = abs(r - radius);
  float fw = max(fwidth(r), 0.05);
  return 1.0 - smoothstep(width, width + fw * 1.6, d);
}

void main() {
  vec3 p = vWorld;
  vec3 toC = uCamPos - p;
  float dist = length(toC);
  vec3 V = toC / max(dist, 1e-4);
  vec3 n = vec3(0.0, 1.0, 0.0);

  // Center calibration pad sits directly ahead at (0, 0, -55) so distance rings & mirror disc read cleanly.
  vec2 rel = p.xz - vec2(0.0, -55.0);
  float r = length(rel);
  float cloudSh = sampleCloudShadow(p.xz);

  // Clean neutral matte slate-stone calibration surface.
  float gridFade = 1.0 - smoothstep(600.0, 4800.0, dist);
  vec2 g250 = abs(fract(rel / 250.0 - 0.5) - 0.5) / max(fwidth(rel / 250.0), vec2(1e-4));
  float gridLine = (1.0 - smoothstep(0.6, 1.8, min(g250.x, g250.y))) * 0.16 * gridFade;

  float rings = 0.0;
  rings = max(rings, ringLine(r, 34.0, 0.25));
  rings = max(rings, ringLine(r, 100.0, 0.45) * 0.85);
  rings = max(rings, ringLine(r, 250.0, 0.85) * 0.72);
  rings = max(rings, ringLine(r, 500.0, 1.5) * 0.62);
  rings = max(rings, ringLine(r, 1000.0, 2.8) * 0.50);
  rings = max(rings, ringLine(r, 2500.0, 6.0) * 0.36);

  // Subtle cross-axis markers (N/S/E/W) outside the mirror disc.
  float axisMask = smoothstep(34.0, 38.0, r) * (1.0 - smoothstep(900.0, 2600.0, r));
  float axX = (1.0 - smoothstep(0.3, 0.3 + max(fwidth(rel.x), 0.05) * 1.5, abs(rel.x))) * 0.28 * axisMask;
  float axZ = (1.0 - smoothstep(0.3, 0.3 + max(fwidth(rel.y), 0.05) * 1.5, abs(rel.y))) * 0.28 * axisMask;

  // Neutral matte albedo that reveals live cloud shadows cleanly without color bias.
  vec3 matteAlb = vec3(0.26, 0.27, 0.285);
  vec3 markCol = vec3(0.56, 0.60, 0.68);
  matteAlb = mix(matteAlb, markCol, clamp(rings * 0.65 + gridLine + max(axX, axZ), 0.0, 0.85));

  float ndl = max(uSunDir.y, 0.0);
  vec3 matteLit = matteAlb * (uSunColor * (ndl * cloudSh * 0.42) + uAmbientColor * 0.74);

  // Calm reflective center disc (radius 34m) reflecting sampleBakedSkyRGBA directly for sky/cloud tuning.
  float discMask = 1.0 - smoothstep(33.2, 34.0, r);
  vec3 col = matteLit;
  if (discMask > 0.001) {
    float NdV = max(dot(n, V), 0.0);
    float F = clamp(0.18 + 0.82 * pow(1.0 - NdV, 4.0), 0.0, 1.0);
    vec3 R = reflect(-V, n);
    vec3 skyRefl = sampleBakedSkyRGBA(normalize(vec3(R.x, abs(R.y), R.z))).rgb;
    vec3 darkMirror = vec3(0.032, 0.036, 0.044) * (uSunColor * ndl * cloudSh * 0.3 + uAmbientColor * 0.6);
    vec3 discCol = mix(darkMirror, skyRefl, F);
    // Crisp specular solar glint on mirror disc.
    float rs = max(dot(R, uSunDir), 0.0);
    discCol += uSunColor * pow(rs, 600.0) * 16.0 * cloudSh * smoothstep(0.0, 0.08, uSunDir.y);
    col = mix(matteLit, discCol, discMask);
  }

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

export function createNeutralGround(gl) {
  const prog = compileProgram(gl, NEUTRAL_VS, NEUTRAL_FS, 'neutral-ground');
  const S = 14000;
  const verts = new Float32Array([
    -S, 0, -S,
     S, 0, -S,
     S, 0,  S,
    -S, 0, -S,
     S, 0,  S,
    -S, 0,  S,
  ]);
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vbo = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
  gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);
  gl.bindVertexArray(null);

  let disposed = false;

  function getDefaultCamera() {
    return {
      eye: [0, 14.0, 0],
      yaw: 0,
      pitch: -0.08, // elevated gentle view showing calibration rings, mirror disc, and vast sky
      fovYDeg: 50,
    };
  }

  function render(camera, skyBase) {
    if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = skyBase.getEnvironmentState();
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    gl.depthFunc(gl.LESS);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    skyBase.bindSamplers(gl, prog.program, 0);
    gl.uniformMatrix4fv(prog.u.uViewProj, false, camera.viewProj);
    gl.uniform3fv(prog.u.uCamPos, camera.eye);
    gl.uniform3fv(prog.u.uSunColor, env.sunColor);
    gl.uniform3fv(prog.u.uAmbientColor, env.ambientColor);
    gl.bindVertexArray(vao);
    gl.drawArrays(gl.TRIANGLES, 0, 6);
    gl.bindVertexArray(null);
    return { drawCalls: 1, grassInstances: 0 };
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    if (!gl.isContextLost()) {
      gl.deleteVertexArray(vao);
      gl.deleteBuffer(vbo);
      gl.deleteProgram(prog.program);
    }
  }

  return {
    id: 'neutral',
    label: '구름 캘리브레이션',
    setQuality() {},
    getDefaultCamera,
    getGrassCount: () => 0,
    render,
    dispose,
  };
}
