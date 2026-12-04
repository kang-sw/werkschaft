// Linear HDR is Reinhard-packed into ordinary, filterable RGBA8 render targets.
export const SKY_WIDTH = 512;
export const SKY_HEIGHT = 256;
export const SHADOW_SIZE = 256;
export const CLOUD_ALT = 1800.0;
export const SHADOW_WORLD_SPAN = 4000.0;

export const CLOUD_GLSL_SAMPLERS = `
vec3 decodeSkyHDR(vec3 enc) {
  return enc / max(vec3(0.004), vec3(1.0) - enc);
}
vec2 skyDirToUV(vec3 dir) {
  vec3 d = normalize(dir);
  float phi = atan(d.x, -d.z);
  float u = fract(phi / 6.28318530718 + 0.5);
  float elev = asin(clamp(d.y, 0.0, 1.0));
  float v = sqrt(clamp(elev / 1.57079632679, 0.0, 1.0));
  return vec2(u, v);
}
vec3 sampleSky(sampler2D skyTex, vec3 dir) {
  return decodeSkyHDR(texture(skyTex, skyDirToUV(dir)).rgb);
}
float sampleCloudShadow(sampler2D shadowTex, vec3 worldPos,
    vec3 sunDir, vec2 shadowUvOffset) {
  float sy = max(sunDir.y, 0.12);
  float t = (1800.0 - worldPos.y) / sy;
  vec2 hitXZ = worldPos.xz + sunDir.xz * t;
  vec2 suv = hitXZ / 4000.0 + shadowUvOffset;
  return texture(shadowTex, suv).r;
}
`;

const VERTEX = `#version 300 es
precision highp float;
out vec2 v_uv;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  v_uv = p;
  gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0);
}
`;

// Both passes use this exact field. Every horizontal frequency is an integer
// multiple of 1/4000; even erosion and cirrus therefore survive REPEAT wrapping.
const FIELD = `
precision highp float;
precision highp sampler3D;
uniform sampler3D u_noise;
uniform float u_bakeTime;
uniform vec3 u_bakeSunDir;
uniform float u_bakeCloudCover;
uniform vec2 u_bakeWindOffset;
uniform vec3 u_sunColor;
uniform vec3 u_skyZenith;
uniform vec3 u_skyHorizon;
uniform vec3 u_ambientColor;
uniform vec3 u_cameraPos;
uniform float u_night;
in vec2 v_uv;
out vec4 outColor;
const float PI = 3.14159265359;
const float SPAN = 4000.0;
const float BOTTOM = 1500.0;
const float TOP = 3200.0;
const float EXTINCTION = 0.0026;
const float DIFFUSE_EXPOSURE = 0.72;
vec3 fieldCoord(vec3 p) {
  return vec3((p.x + u_bakeWindOffset.x) / SPAN,
              p.y / SPAN, (p.z + u_bakeWindOffset.y) / SPAN);
}
float cloudDensityFiltered(vec3 p, float footprint) {
  float h = (p.y - BOTTOM) / (TOP - BOTTOM);
  if (h <= 0.0 || h >= 1.0 || u_bakeCloudCover <= 0.001) return 0.0;
  vec3 q = fieldCoord(p);
  float lod = log2(max(1.0, footprint) / 125.0);
  vec4 body = textureLod(u_noise, q, max(0.0, lod));
  float weather = textureLod(u_noise, vec3(q.x, 0.37, q.z), 0.0).a;
  float tower = mix(0.62, 1.0, body.a);
  float profile = smoothstep(0.0, 0.095, h)
                * (1.0 - smoothstep(tower * 0.40, tower, h));
  float fine = textureLod(u_noise, q * 3.0 + vec3(0.17, 0.0, 0.31), max(0.0, lod + 1.585)).g;
  float micro = textureLod(u_noise, q * 6.0, max(0.0, lod + 2.585)).b;
  float shape = body.r * 0.76 + body.g * 0.24;
  float threshold = mix(0.69, 0.28, u_bakeCloudCover)
                  + (weather - 0.5) * 0.18;
  float edge = (1.0 - fine) * 0.065 + (1.0 - micro) * 0.022;
  float d = smoothstep(threshold + 0.012, threshold + 0.145,
    shape - (1.0 - profile) * 0.31 - edge);
  return d * profile * smoothstep(0.0, 0.10, u_bakeCloudCover);
}
float cloudDensity(vec3 p) {
  return cloudDensityFiltered(p, 1.0);
}
float cirrusDensity(vec3 p) {
  vec3 q = fieldCoord(p);
  float ribbons = texture(u_noise, q * vec3(2.0, 1.0, 9.0)).r;
  float flecks = texture(u_noise, q * vec3(5.0, 2.0, 15.0)).g;
  float strands = 0.5 + 0.5 * sin((q.x * 3.0 + q.z * 11.0) * 6.28318530718
    + ribbons * 5.0);
  return smoothstep(0.48, 0.72, ribbons * 0.75 + flecks * 0.25)
       * mix(0.35, 1.0, strands) * mix(0.20, 0.70, u_bakeCloudCover);
}
float hash21(vec2 p) {
  vec3 p3 = fract(vec3(p.xyx) * 0.1031);
  p3 += dot(p3, p3.yzx + 33.33);
  return fract((p3.x + p3.y) * p3.z);
}
`;

const SKY_FRAGMENT = `#version 300 es
${FIELD}
float phaseHG(float mu, float g) {
  return (1.0 - g * g) / pow(max(0.03, 1.0 + g * g - 2.0 * g * mu), 1.5);
}
float lightTransmittance(vec3 p) {
  // Five expanding sunward samples cover both the detailed edge and the core.
  float tau = 0.0;
  float distanceAlong = 45.0;
  float stepLength = 85.0;
  for (int j = 0; j < 5; ++j) {
    tau += cloudDensity(p + u_bakeSunDir * distanceAlong) * stepLength;
    distanceAlong += stepLength;
    stepLength *= 1.8;
  }
  return exp(-tau * EXTINCTION);
}
vec3 atmosphere(vec3 dir, float mu) {
  float altitude = 1.0 - exp(-max(dir.y, 0.0) * 5.0);
  vec3 sky = mix(u_skyHorizon, u_skyZenith, altitude) * DIFFUSE_EXPOSURE;
  float rayleigh = 0.75 * (1.0 + mu * mu);
  sky += u_skyZenith * rayleigh * 0.065 * (1.0 - u_night) * DIFFUSE_EXPOSURE;
  float haze = exp(-max(dir.y, 0.0) * 17.0);
  sky += u_skyHorizon * haze * 0.14 * DIFFUSE_EXPOSURE;
  float mie = phaseHG(mu, 0.82);
  sky += u_sunColor * mie * 0.013 * mix(1.0, 0.25, u_night);
  sky += u_sunColor * exp((mu - 1.0) * 650.0) * mix(0.65, 0.19, u_night);
  float disk = smoothstep(cos(0.012), cos(0.008), mu);
  float lunarMottle = 0.86 + 0.14 * sin(dir.x * 1900.0) * sin(dir.z * 1600.0);
  sky += u_sunColor * disk * mix(18.0, lunarMottle * 2.8, u_night);
  if (u_night > 0.01) {
    // Azimuth cells wrap as integers at both ends of the panorama.
    vec2 cells = v_uv * vec2(1536.0, 768.0);
    vec2 starCell = floor(cells);
    starCell.x = mod(starCell.x, 1536.0);
    float seed = hash21(starCell);
    vec2 center = vec2(hash21(starCell + 19.0), hash21(starCell + 71.0));
    float star = exp(-dot(fract(cells) - center, fract(cells) - center) * 95.0);
    float twinkle = 0.72 + 0.28 * sin(u_bakeTime * 0.7 + seed * 311.0);
    vec3 starTint = mix(vec3(0.57, 0.72, 1.0), vec3(1.0, 0.81, 0.60), seed);
    sky += starTint * star * step(0.9955, seed) * twinkle * 2.2
         * smoothstep(0.03, 0.28, dir.y) * u_night;
    float band = exp(-pow((dir.x * 0.6 + dir.y * 0.3 + dir.z * 0.7) * 5.0, 2.0));
    sky += vec3(0.011, 0.014, 0.028) * band * u_night;
  }
  return sky;
}
void main() {
  float phi = (v_uv.x - 0.5) * 6.28318530718;
  float elev = (v_uv.y * v_uv.y) * 1.57079632679;
  vec3 dir = vec3(sin(phi) * cos(elev), sin(elev), -cos(phi) * cos(elev));
  float mu = clamp(dot(dir, u_bakeSunDir), -1.0, 1.0);
  vec3 clearSky = atmosphere(dir, mu);
  vec3 behind = clearSky;
  float cirrusOpacity = 0.0;
  if (dir.y > 0.025) {
    vec3 cp = u_cameraPos + dir * ((6000.0 - u_cameraPos.y) / dir.y);
    cirrusOpacity = (1.0 - exp(-cirrusDensity(cp) * 0.40 / max(0.22, dir.y)))
                  * smoothstep(0.025, 0.18, dir.y);
    vec3 cirrusLight = (u_skyHorizon * 0.65 + u_sunColor * mix(0.32, 0.12, u_night))
                    * DIFFUSE_EXPOSURE;
    behind = mix(behind, cirrusLight, cirrusOpacity);
  }
  vec3 radiance = vec3(0.0);
  float transmission = 1.0;
  float safeY = max(dir.y, 0.0001);
  float enter = max(0.0, (BOTTOM - u_cameraPos.y) / safeY);
  float leave = min(65000.0, (TOP - u_cameraPos.y) / safeY);
  float pathLength = max(0.0, leave - enter);
  float ds = pathLength / 36.0;
  float jitter = mix(0.34, 0.66, hash21(floor(gl_FragCoord.xy)));
  float dualPhase = phaseHG(mu, 0.63) * 0.78 + phaseHG(mu, -0.25) * 0.22;
  for (int i = 0; i < 36; ++i) {
    if (pathLength <= 0.0 || transmission < 0.012) break;
    float distanceAlong = enter + (float(i) + jitter) * ds;
    vec3 p = u_cameraPos + dir * distanceAlong;
    float d = cloudDensityFiltered(p, max(1.0, ds * 0.65));
    if (d > 0.008) {
      float sunTransmission = lightTransmittance(p);
      float powder = 1.0 - exp(-d * 2.8);
      float h = clamp((p.y - BOTTOM) / (TOP - BOTTOM), 0.0, 1.0);
      vec3 ambient = mix(u_ambientColor * 0.45 + u_skyHorizon * 0.035,
                         u_skyZenith * 0.50 + u_ambientColor * 0.28, h);
      float multiple = 0.006 + 0.018 * (1.0 - sunTransmission);
      float silver = pow(max(mu, 0.0), 44.0) * powder * sunTransmission;
      vec3 direct = u_sunColor * mix(1.0, 0.28, u_night)
        * (sunTransmission * (0.12 * DIFFUSE_EXPOSURE + dualPhase * 0.22)
           * mix(0.65, 1.25, powder) + multiple * DIFFUSE_EXPOSURE + silver * 0.45);
      vec3 source = ambient * DIFFUSE_EXPOSURE + direct;
      // Long slant paths join the marine aerosol layer without a hard shelf.
      float aerial = exp(-distanceAlong * 0.000030);
      source = mix(u_skyHorizon * 1.05 * DIFFUSE_EXPOSURE, source, aerial);
      float opacity = 1.0 - exp(-d * EXTINCTION * ds);
      radiance += transmission * opacity * source;
      transmission *= 1.0 - opacity;
    }
  }
  vec3 result = radiance + transmission * behind;
  float horizonFade = smoothstep(0.012, 0.065, dir.y);
  result = mix(clearSky, result, horizonFade);
  result = max(result, vec3(0.0));
  float opacity = (1.0 - transmission * (1.0 - cirrusOpacity)) * horizonFade;
  outColor = vec4(result / (vec3(1.0) + result), opacity);
}
`;

const SHADOW_FRAGMENT = `#version 300 es
${FIELD}
void main() {
  // Sampling the map later adds the live phase. Removing the frozen phase here
  // lets shadows advect continuously even between the completed sky snapshots.
  vec2 anchor = v_uv * SPAN - u_bakeWindOffset;
  float sy = max(u_bakeSunDir.y, 0.12);
  float ds = (TOP - BOTTOM) / (20.0 * sy);
  float column = 0.0;
  for (int i = 0; i < 20; ++i) {
    float y = mix(BOTTOM, TOP, (float(i) + 0.5) / 20.0);
    vec2 xz = anchor + u_bakeSunDir.xz * ((y - 1800.0) / sy);
    column += cloudDensity(vec3(xz.x, y, xz.y)) * ds;
  }
  float wisps = 0.0;
  for (int j = 0; j < 4; ++j) {
    float y = 5700.0 + (float(j) + 0.5) * 150.0;
    vec2 xz = anchor + u_bakeSunDir.xz * ((y - 1800.0) / sy);
    wisps += cirrusDensity(vec3(xz.x, y, xz.y)) * 0.10 / sy;
  }
  // A vertical-equivalent extinction keeps very low-sun slant paths readable
  // instead of saturating the entire repeated map into one deep shadow.
  float tau = column * EXTINCTION * sy + wisps * sy;
  float transmittance = max(0.22, exp(-tau));
  float normalizedColumn = clamp(column / 1700.0, 0.0, 1.0);
  float warmFill = (1.0 - transmittance) * mix(0.54, 0.20, u_night);
  outColor = vec4(transmittance, normalizedColumn, warmFill, 1.0);
}
`;

const COMPOSITE_FRAGMENT = `#version 300 es
precision highp float;
uniform sampler2D u_source;
in vec2 v_uv;
out vec4 outColor;
void main() {
  outColor = texture(u_source, v_uv);
}
`;

// A small packed periodic volume replaces hundreds of ALU noise instructions
// in each light sample. Feature points and every value lattice wrap exactly.
function makeNoiseVolume(gl) {
  const size = 32;
  const bytes = new Uint8Array(size * size * size * 4);
  const wrap = (v, n) => ((v % n) + n) % n;
  const hash = (x, y, z, n, seed = 0) => {
    let h = Math.imul(wrap(x, n) + 17, 374761393)
      ^ Math.imul(wrap(y, n) + 71, 668265263)
      ^ Math.imul(wrap(z, n) + 113 + seed, 1274126177);
    h = Math.imul(h ^ (h >>> 13), 1274126177);
    return ((h ^ (h >>> 16)) >>> 0) / 4294967295;
  };
  const smooth = t => t * t * t * (t * (t * 6 - 15) + 10);
  const lerp = (a, b, t) => a + (b - a) * t;
  const value = (x, y, z, n) => {
    x *= n; y *= n; z *= n;
    const ix = Math.floor(x), iy = Math.floor(y), iz = Math.floor(z);
    const fx = smooth(x - ix), fy = smooth(y - iy), fz = smooth(z - iz);
    const plane = dz => lerp(
      lerp(hash(ix, iy, iz + dz, n), hash(ix + 1, iy, iz + dz, n), fx),
      lerp(hash(ix, iy + 1, iz + dz, n), hash(ix + 1, iy + 1, iz + dz, n), fx), fy);
    return lerp(plane(0), plane(1), fz);
  };
  const worley = (x, y, z, n) => {
    x *= n; y *= n; z *= n;
    const ix = Math.floor(x), iy = Math.floor(y), iz = Math.floor(z);
    let nearest = 3;
    for (let dz = -1; dz <= 1; dz++) for (let dy = -1; dy <= 1; dy++) {
      for (let dx = -1; dx <= 1; dx++) {
        const cx = ix + dx, cy = iy + dy, cz = iz + dz;
        const px = cx + 0.12 + hash(cx, cy, cz, n, 3) * 0.76 - x;
        const py = cy + 0.12 + hash(cx, cy, cz, n, 13) * 0.76 - y;
        const pz = cz + 0.12 + hash(cx, cy, cz, n, 29) * 0.76 - z;
        nearest = Math.min(nearest, px * px + py * py + pz * pz);
      }
    }
    return Math.max(0, 1 - Math.sqrt(nearest) * 0.92);
  };
  let index = 0;
  for (let z = 0; z < size; z++) for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const px = (x + 0.5) / size, py = (y + 0.5) / size, pz = (z + 0.5) / size;
      const body = value(px, py, pz, 4) * 0.24
        + worley(px, py, pz, 4) * 0.62 + value(px, py, pz, 8) * 0.14;
      bytes[index++] = Math.round(body * 255);
      bytes[index++] = Math.round(worley(px, py, pz, 8) * 255);
      bytes[index++] = Math.round(value(px, py, pz, 16) * 255);
      bytes[index++] = Math.round(value(px, py, pz, 2) * 255);
    }
  }
  const texture = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_3D, texture);
  gl.texImage3D(gl.TEXTURE_3D, 0, gl.RGBA8, size, size, size, 0,
    gl.RGBA, gl.UNSIGNED_BYTE, bytes);
  gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
  gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T, gl.TEXTURE_WRAP_R]) {
    gl.texParameteri(gl.TEXTURE_3D, axis, gl.REPEAT);
  }
  gl.generateMipmap(gl.TEXTURE_3D);
  gl.bindTexture(gl.TEXTURE_3D, null);
  return texture;
}

function makeProgram(gl, fragment) {
  const shaders = [];
  const program = gl.createProgram();
  try {
    for (const [type, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, fragment]]) {
      const shader = gl.createShader(type);
      shaders.push(shader);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
        throw new Error(`Cloud shader: ${gl.getShaderInfoLog(shader)}`);
      }
      gl.attachShader(program, shader);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
      throw new Error(`Cloud program: ${gl.getProgramInfoLog(program)}`);
    }
    const uniforms = {};
    const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS);
    for (let i = 0; i < count; i++) {
      const name = gl.getActiveUniform(program, i).name;
      uniforms[name] = gl.getUniformLocation(program, name);
    }
    return { program, uniforms };
  } catch (error) {
    gl.deleteProgram(program);
    throw error;
  } finally {
    for (const shader of shaders) gl.deleteShader(shader);
  }
}

function makeTarget(gl, width, height, shadow) {
  const texture = gl.createTexture();
  const fbo = gl.createFramebuffer();
  gl.bindTexture(gl.TEXTURE_2D, texture);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, width, height, 0,
    gl.RGBA, gl.UNSIGNED_BYTE, null);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.REPEAT);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, shadow ? gl.REPEAT : gl.CLAMP_TO_EDGE);
  gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0);
  if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
    gl.deleteFramebuffer(fbo);
    gl.deleteTexture(texture);
    throw new Error('Cloud RGBA8 framebuffer is incomplete');
  }
  return { texture, fbo, width, height };
}

const clamp = (x, low, high) => Math.max(low, Math.min(high, x));
const finite = (x, fallback) => Number.isFinite(x) ? x : fallback;
function vector(value, fallback) {
  return [0, 1, 2].map(i => finite(value?.[i], fallback[i]));
}

/**
 * No extensions or dependencies. Call once per rendered frame, after selecting
 * a WebGL2 context. Colors are linear RGB; time and dt (or deltaTime) are seconds.
 * options: tileGrid=16|32, tilesPerFrame=1|2, cycleLeadSeconds, forceAll.
 * tileGrid and tilesPerFrame also accept the host's live params controls.
 * bakeMs measures CPU submission time, deliberately without a GPU-stalling finish.
 */
export function createCloudBaker(gl) {
  if (!gl || typeof gl.texImage3D !== 'function') throw new Error('Cloud baker requires WebGL2');
  const targets = [];
  const programs = [];
  let noise = null, vao = null;
  let skyPrev, skyNext, skyBlended, shadowPrev, shadowNext, shadowBlended;
  let skyProgram, shadowProgram, compositeProgram;
  try {
    gl.activeTexture(gl.TEXTURE0);
    noise = makeNoiseVolume(gl);
    skyProgram = makeProgram(gl, SKY_FRAGMENT); programs.push(skyProgram);
    shadowProgram = makeProgram(gl, SHADOW_FRAGMENT); programs.push(shadowProgram);
    compositeProgram = makeProgram(gl, COMPOSITE_FRAGMENT); programs.push(compositeProgram);
    const target = (w, h, shadow = false) => {
      const result = makeTarget(gl, w, h, shadow); targets.push(result); return result;
    };
    skyPrev = target(SKY_WIDTH, SKY_HEIGHT);
    skyNext = target(SKY_WIDTH, SKY_HEIGHT);
    skyBlended = target(SKY_WIDTH, SKY_HEIGHT);
    shadowPrev = target(SHADOW_SIZE, SHADOW_SIZE, true);
    shadowNext = target(SHADOW_SIZE, SHADOW_SIZE, true);
    shadowBlended = target(SHADOW_SIZE, SHADOW_SIZE, true);
    vao = gl.createVertexArray();
  } catch (error) {
    for (const p of programs) gl.deleteProgram(p.program);
    for (const t of targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.texture); }
    if (noise) gl.deleteTexture(noise);
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.activeTexture(gl.TEXTURE0);
  }

  let initialized = false, disposed = false;
  let tilesDone = 0, tilesTotal = 32, cycleCount = 0, blend = 0;
  let blendApplied = 0, snapshot = null, lastPreset;
  let lastTime = null, frameSeconds = 1 / 60;
  let phase = [0, 0];
  let lastTileRect = [0, 0, 1, 1];

  function snapshotParams(params, time, lead, velocity) {
    const night = params.preset === 'moonlit-sea' ? 1 : 0;
    const sunDir = vector(params.sunDir, [-0.45, 0.32, -0.83]);
    const length = Math.hypot(...sunDir) || 1;
    const fallbackSun = night ? [0.58, 0.69, 1.0] : [1.0, 0.79, 0.55];
    return {
      time: time + lead,
      sunDir: sunDir.map(v => v / length),
      cloudCover: clamp(finite(params.cloudCover, 0.50), 0, 1),
      windOffset: [phase[0] + velocity[0] * lead, phase[1] + velocity[1] * lead],
      sunColor: vector(params.sunColor, fallbackSun),
      skyZenith: vector(params.skyZenith, night ? [0.008, 0.015, 0.045] : [0.12, 0.33, 0.67]),
      skyHorizon: vector(params.skyHorizon, night ? [0.035, 0.055, 0.095] : [0.87, 0.70, 0.48]),
      ambientColor: vector(params.ambientColor, night ? [0.028, 0.042, 0.08] : [0.27, 0.39, 0.56]),
      cameraPos: vector(params.cameraPos, [0, 7, 0]),
      night,
    };
  }

  function bindSnapshot(program, params) {
    gl.useProgram(program.program);
    const u = program.uniforms;
    if (u.u_noise != null) gl.uniform1i(u.u_noise, 0);
    if (u.u_bakeTime != null) gl.uniform1f(u.u_bakeTime, params.time);
    if (u.u_bakeCloudCover != null) gl.uniform1f(u.u_bakeCloudCover, params.cloudCover);
    if (u.u_night != null) gl.uniform1f(u.u_night, params.night);
    if (u.u_bakeWindOffset != null) gl.uniform2fv(u.u_bakeWindOffset, params.windOffset);
    for (const [name, val] of [
      ['u_bakeSunDir', params.sunDir], ['u_sunColor', params.sunColor],
      ['u_skyZenith', params.skyZenith], ['u_skyHorizon', params.skyHorizon],
      ['u_ambientColor', params.ambientColor], ['u_cameraPos', params.cameraPos],
    ]) if (u[name] != null) gl.uniform3fv(u[name], val);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_3D, noise);
  }

  function renderTarget(target, rect) {
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);
    gl.viewport(0, 0, target.width, target.height);
    if (rect) {
      gl.enable(gl.SCISSOR_TEST);
      gl.scissor(Math.round(rect[0] * target.width), Math.round(rect[1] * target.height),
        Math.round(rect[2] * target.width), Math.round(rect[3] * target.height));
    } else gl.disable(gl.SCISSOR_TEST);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }

  function bakePair(sky, shadow, params, rect) {
    gl.disable(gl.BLEND);
    bindSnapshot(skyProgram, params); renderTarget(sky, rect);
    bindSnapshot(shadowProgram, params); renderTarget(shadow, rect);
  }

  function composite(weight) {
    if (weight <= 0) return;
    gl.disable(gl.SCISSOR_TEST);
    gl.useProgram(compositeProgram.program);
    gl.uniform1i(compositeProgram.uniforms.u_source, 0);
    gl.activeTexture(gl.TEXTURE0);
    // Constant-alpha blending reads the existing destination legally, without
    // framebuffer feedback or a fourth texture. Only completed Prev is sampled.
    if (weight >= 1) gl.disable(gl.BLEND);
    else {
      gl.enable(gl.BLEND);
      gl.blendEquation(gl.FUNC_ADD);
      gl.blendColor(0, 0, 0, weight);
      gl.blendFunc(gl.CONSTANT_ALPHA, gl.ONE_MINUS_CONSTANT_ALPHA);
    }
    gl.bindTexture(gl.TEXTURE_2D, skyPrev.texture); renderTarget(skyBlended);
    gl.bindTexture(gl.TEXTURE_2D, shadowPrev.texture); renderTarget(shadowBlended);
    gl.disable(gl.BLEND);
  }

  function stepBake(params = {}, options = {}) {
    if (disposed) throw new Error('Cloud baker has been disposed');
    const started = performance.now();
    if (gl.isContextLost()) return currentState(0);
    const savedViewport = gl.getParameter(gl.VIEWPORT);
    if (!savedViewport || gl.isContextLost()) return currentState(performance.now() - started);
    const saved = {
      viewport: savedViewport, program: gl.getParameter(gl.CURRENT_PROGRAM),
      vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING), colorMask: gl.getParameter(gl.COLOR_WRITEMASK),
      blendColor: gl.getParameter(gl.BLEND_COLOR),
      blendSrcRGB: gl.getParameter(gl.BLEND_SRC_RGB), blendDstRGB: gl.getParameter(gl.BLEND_DST_RGB),
      blendSrcAlpha: gl.getParameter(gl.BLEND_SRC_ALPHA), blendDstAlpha: gl.getParameter(gl.BLEND_DST_ALPHA),
      blendEquationRGB: gl.getParameter(gl.BLEND_EQUATION_RGB),
      blendEquationAlpha: gl.getParameter(gl.BLEND_EQUATION_ALPHA),
    };
    const capabilities = [gl.BLEND, gl.DEPTH_TEST, gl.CULL_FACE, gl.STENCIL_TEST, gl.RASTERIZER_DISCARD];
    const enabled = capabilities.map(cap => gl.isEnabled(cap));
    let shadowUvOffset;
    try {
      for (const cap of capabilities) gl.disable(cap);
      gl.colorMask(true, true, true, true);
      gl.bindVertexArray(vao);
      const time = finite(params.time, started * 0.001);
      const elapsed = lastTime == null ? 0 : Math.max(0, time - lastTime);
      const dt = clamp(finite(params.dt ?? params.deltaTime ?? 0, 0), 0, 0.25);
      if (elapsed > 0 && elapsed < 0.25) frameSeconds += (elapsed - frameSeconds) * 0.07;
      lastTime = time;
      const wind = params.windDir;
      const wx = finite(wind?.[0], 0.94);
      const wz = finite(wind?.[wind.length >= 3 ? 2 : 1], 0.34);
      const windLength = Math.hypot(wx, wz) || 1;
      const windSpeed = finite(params.windSpeed, 12);
      const velocity = [wx / windLength * windSpeed, wz / windLength * windSpeed];
      phase = [phase[0] + velocity[0] * dt, phase[1] + velocity[1] * dt];
      // Keep phase bounded, including after days in an open browser tab.
      phase = phase.map(x => ((x % SHADOW_WORLD_SPAN) + SHADOW_WORLD_SPAN) % SHADOW_WORLD_SPAN);
      shadowUvOffset = phase.map(x => x / SHADOW_WORLD_SPAN);
      const requestedGrid = (options.tileGrid ?? params.tileGrid) === 16 ? 16 : 32;
      const tileBudget = clamp(Math.floor(finite(options.tilesPerFrame
        ?? params.tilesPerFrame ?? 1, 1)), 1, 2);
      if (params.preset !== lastPreset || requestedGrid !== tilesTotal) initialized = false;
      lastPreset = params.preset;
      if (!initialized || options.forceAll) {
        tilesTotal = requestedGrid;
        const current = snapshotParams(params, time, 0, velocity);
        bakePair(skyPrev, shadowPrev, current, null);
        composite(1);
        initialized = true;
        tilesDone = 0; blend = 0; blendApplied = 0; snapshot = null;
        lastTileRect = [0, 0, 1, 1];
      } else {
        if (tilesDone === 0) {
          // The new snapshot is displayed over the cycle AFTER it is baked.
          // Predict two cycle durations to compensate for this pipeline latency.
          const lead = Math.max(0, finite(options.cycleLeadSeconds,
            2 * tilesTotal / tileBudget * clamp(frameSeconds, 1 / 144, 1 / 20)));
          snapshot = snapshotParams(params, time, lead, velocity);
        }
        const columns = tilesTotal === 16 ? 4 : 8;
        for (let tile = 0; tile < tileBudget && tilesDone < tilesTotal; tile++) {
          const col = tilesDone % columns, row = Math.floor(tilesDone / columns);
          lastTileRect = [col / columns, row / 4, 1 / columns, 1 / 4];
          bakePair(skyNext, shadowNext, snapshot, lastTileRect);
          tilesDone++;
        }
        const progress = tilesDone / tilesTotal;
        blend = progress * progress * (3 - 2 * progress);
        // Incremental weights reproduce a smooth interpolation from the image
        // at cycle start to the complete snapshot; unfinished tiles stay private.
        const weight = (blend - blendApplied) / Math.max(0.000001, 1 - blendApplied);
        composite(weight);
        blendApplied = blend;
        if (tilesDone === tilesTotal) {
          [skyPrev, skyNext] = [skyNext, skyPrev];
          [shadowPrev, shadowNext] = [shadowNext, shadowPrev];
          tilesDone = 0; blend = 0; blendApplied = 0; cycleCount++;
        }
      }
    } finally {
      // The caller always receives the default framebuffer and texture unit 0.
      gl.disable(gl.SCISSOR_TEST);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, null);
      gl.bindTexture(gl.TEXTURE_3D, null);
      if (!gl.isContextLost()) {
        gl.bindVertexArray(saved.vao);
        gl.useProgram(saved.program);
        gl.viewport(...saved.viewport);
        if (saved.colorMask) gl.colorMask(...saved.colorMask);
        if (saved.blendColor) gl.blendColor(...saved.blendColor);
        gl.blendFuncSeparate(saved.blendSrcRGB, saved.blendDstRGB, saved.blendSrcAlpha, saved.blendDstAlpha);
        gl.blendEquationSeparate(saved.blendEquationRGB, saved.blendEquationAlpha);
        capabilities.forEach((cap, i) => enabled[i] ? gl.enable(cap) : gl.disable(cap));
      }
    }
    return currentState(performance.now() - started, shadowUvOffset);
  }

  function currentState(bakeMs, shadowUvOffset = phase.map(x => x / SHADOW_WORLD_SPAN)) {
    return {
      skyTex: skyBlended.texture, shadowTex: shadowBlended.texture, shadowUvOffset,
      bakeMs, tilesDone, tilesTotal, cycleCount, blend,
      lastTileRect: [...lastTileRect],
    };
  }

  function invalidate() {
    initialized = false;
    tilesDone = 0; blend = 0; blendApplied = 0; snapshot = null;
  }
  function dispose() {
    if (disposed) return;
    for (const t of targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.texture); }
    for (const p of programs) gl.deleteProgram(p.program);
    gl.deleteTexture(noise);
    gl.deleteVertexArray(vao);
    disposed = true;
  }
  return { stepBake, invalidate, dispose };
}
