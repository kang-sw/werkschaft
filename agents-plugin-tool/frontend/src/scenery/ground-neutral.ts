import type { GroundAdapter, GroundCameraDefaults, SkyCameraState, SkyBaseGroundView } from './types.ts';
// Swappable Ground Scenario B: Cloud-Tuning Calibration Ground (1 Draw Call).
// Proves the ground-agnostic Sky & Cloud Base contract in complete isolation:
// clean matte horizon plane with anti-aliased distance rings + calm reflective center disc,
// consuming live sampleCloudShadow(worldXZ) and sampleBakedSkyRGBA(reflectDir) directly.

import { compileProgram } from './math-utils.ts';
import { SKY_BASE_GLSL } from './sky-shaders.ts';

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

float nHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}

float nNoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(nHash(i), nHash(i + vec2(1.0, 0.0)), u.x),
             mix(nHash(i + vec2(0.0, 1.0)), nHash(i + vec2(1.0, 1.0)), u.x), u.y);
}

vec2 neutralRainRipples(vec2 p, float scale, float t, float seedOff) {
  vec2 gp = p * scale;
  vec2 cell = floor(gp);
  vec2 f = fract(gp);
  vec2 acc = vec2(0.0);
  for (int dy = -1; dy <= 1; ++dy) {
    for (int dx = -1; dx <= 1; ++dx) {
      vec2 nb = cell + vec2(float(dx), float(dy));
      float h1 = nHash(nb + seedOff);
      float h2 = nHash(nb * 1.41 + seedOff + 13.7);
      float phase = fract(t * (1.35 + 0.7 * h1) + h2);
      vec2 center = vec2(dx, dy) + vec2(0.22 + 0.56 * h1, 0.22 + 0.56 * h2);
      vec2 dv = f - center;
      float d = length(dv);
      float ring = d - phase * 0.45;
      float env = exp(-ring * ring * 135.0) * (1.0 - phase) * smoothstep(0.0, 0.10, phase);
      acc += (dv / max(d, 0.015)) * (cos(ring * 36.0) * env);
    }
  }
  return acc;
}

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

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float rainInt = uWeatherEnv.z;
  float lightning = uWeatherEnv.w;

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

  // Soft powdery snow dusting on calibration floor in snow/winter (preserves distance markings).
  float snowPatch = snowCov * smoothstep(0.35 - snowCov * 0.32, 0.86 - snowCov * 0.25, nNoise(p.xz * 0.025) * 0.6 + nNoise(p.xz * 0.09) * 0.4);
  matteAlb = mix(matteAlb, vec3(0.76, 0.81, 0.88), snowPatch * 0.82);

  // Rain wetness darkens porous slate and adds subtle reflective wet sheen.
  float dryWet = wetness * (1.0 - snowPatch);
  matteAlb *= mix(1.0, 0.62, dryWet * 0.85);

  float ndl = max(uSunDir.y, 0.0);
  vec3 matteLit = matteAlb * (uSunColor * (ndl * cloudSh * 0.42) + uAmbientColor * 0.74);

  vec2 fw = fwidth(p.xz);
  float fwm = max(fw.x, fw.y);
  vec2 rippleG = vec2(0.0);
  if (rainInt > 0.01) {
    float rAtten = 1.0 / (1.0 + fwm * 0.45);
    rippleG = (neutralRainRipples(p.xz, 0.28, uWindVec.w, 5.1) * 0.08
             + neutralRainRipples(p.xz, 0.54, uWindVec.w * 1.22, 23.4) * 0.05) * rainInt * rAtten;
  }
  vec3 n = normalize(vec3(-rippleG.x, 1.0, -rippleG.y));
  vec3 R = reflect(-V, n);
  vec3 skyRefl = sampleBakedSkyRGBA(normalize(vec3(R.x, abs(R.y), R.z))).rgb;
  float NdV = max(dot(n, V), 0.0);

  if (dryWet > 0.01) {
    float wetF = clamp(0.06 + 0.52 * pow(1.0 - NdV, 4.0), 0.0, 0.68) * dryWet;
    matteLit = mix(matteLit, skyRefl * 0.72, wetF);
  }
  if (lightning > 0.001) {
    matteLit += matteAlb * vec3(0.50, 0.62, 0.92) * (lightning * 0.48);
  }

  // Calm reflective center disc (radius 34m) reflecting sampleBakedSkyRGBA directly for sky/cloud tuning.
  float discMask = 1.0 - smoothstep(33.2, 34.0, r);
  vec3 col = matteLit;
  if (discMask > 0.001) {
    float F = clamp(0.18 + 0.82 * pow(1.0 - NdV, 4.0), 0.0, 1.0);
    vec3 darkMirror = vec3(0.032, 0.036, 0.044) * (uSunColor * ndl * cloudSh * 0.3 + uAmbientColor * 0.6);
    vec3 discCol = mix(darkMirror, skyRefl, F);
    if (rainInt > 0.01) {
      discCol += uAmbientColor * clamp(length(rippleG) * 14.0, 0.0, 1.0) * rainInt * 0.35;
    }
    if (snowCov > 0.25) {
      float rimFrost = smoothstep(26.0, 33.8, r) * snowCov * 0.45;
      discCol = mix(discCol, vec3(0.74, 0.80, 0.88) * uAmbientColor * 0.85, rimFrost);
    }
    // Crisp specular solar/moon glint on mirror disc.
    float rs = max(dot(R, uSunDir), 0.0);
    float glintScale = mix(1.0, 0.22, uAtmosphereExt.y * 0.85);
    discCol += uSunColor * (pow(rs, 600.0) * 16.0 + pow(rs, 160.0) * 3.5 * uAtmosphereExt.z)
             * cloudSh * smoothstep(0.0, 0.08, uSunDir.y) * glintScale;
    if (lightning > 0.001) discCol += vec3(0.45, 0.58, 0.88) * (lightning * (0.22 + 0.48 * F));
    col = mix(matteLit, discCol, discMask);
  }

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

export function createNeutralGround(gl: WebGL2RenderingContext): GroundAdapter {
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

  function getCameraDefaults(): GroundCameraDefaults {
    return {
      eye: [0, 14.0, 0],
      yaw: 0,
      pitch: -0.08, // elevated gentle view showing calibration rings, mirror disc, and vast sky
      fovYDeg: 50,
    };
  }

  function render(camera: SkyCameraState, skyBase: SkyBaseGroundView) {
    if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0 };
    const env = skyBase.getEnvironmentState();
    gl.enable(gl.DEPTH_TEST);
    gl.depthMask(true);
    gl.depthFunc(gl.LESS);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    skyBase.bindSamplers(gl, prog.program, 0);
    gl.uniformMatrix4fv(prog.u.uViewProj ?? null, false, camera.viewProj);
    gl.uniform3fv(prog.u.uCamPos ?? null, camera.eye);
    gl.uniform3fv(prog.u.uSunColor ?? null, env.sunColor);
    gl.uniform3fv(prog.u.uAmbientColor ?? null, env.ambientColor);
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
    getCameraDefaults,
    getGrassCount: () => 0,
    render,
    dispose,
  };
}
