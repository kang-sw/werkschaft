// One fullscreen forward pass. All geometry, water, glass and map previews share it.
import {
  SKY_WIDTH, SKY_HEIGHT, SHADOW_SIZE, CLOUD_ALT, SHADOW_WORLD_SPAN,
  CLOUD_GLSL_SAMPLERS, createCloudBaker,
} from './clouds.js';

const VERTEX = `#version 300 es
precision highp float;
out vec2 v_uv;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  v_uv = p;
  gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0);
}`;

const FRAGMENT = `#version 300 es
precision highp float;
${CLOUD_GLSL_SAMPLERS}
in vec2 v_uv;
out vec4 outColor;
uniform sampler2D u_skyTex;
uniform sampler2D u_shadowTex;
uniform vec2 u_resolution, u_pointer, u_windDir, u_shadowUvOffset;
uniform vec3 u_sunDir, u_sunColor, u_ambientColor;
uniform float u_time, u_waveChop, u_windSpeed, u_exposure;
uniform bool u_terrace, u_debug;
uniform vec4 u_tileRect;
const float PI_O = 3.14159265359;

float hash21(vec2 p) { return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453); }
vec3 film(vec3 x) { return clamp((x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14), 0.0, 1.0); }
vec2 turn(vec2 p, float a) { return mat2(cos(a), -sin(a), sin(a), cos(a)) * p; }

// Four coherent long swells displace the intersection; the shading adds four
// progressively filtered capillary bands. Filtering follows the pixel footprint.
float waveHeight(vec2 p) {
  float h = 0.0;
  float k = 0.057;
  float a = 0.64 * (0.40 + u_waveChop);
  for (int i = 0; i < 4; i++) {
    vec2 d = turn(u_windDir, float(i) * 1.37 - 0.55);
    float ph = dot(p, d) * k + u_time * sqrt(9.81 * k) * (0.62 + u_windSpeed * 0.022);
    h += a * (sin(ph) + 0.17 * sin(2.0 * ph));
    a *= 0.47;
    k *= 1.93;
  }
  return h;
}
vec3 waveNormal(vec2 p, float distanceToEye, out float crest) {
  vec2 slope = vec2(0.0);
  float k = 0.057;
  float a = 0.64 * (0.40 + u_waveChop);
  float curvature = 0.0;
  float footprint = max(0.025, distanceToEye * 2.8 / u_resolution.y);
  for (int i = 0; i < 8; i++) {
    vec2 d = turn(u_windDir, float(i) * 1.37 - 0.55);
    float ph = dot(p, d) * k + u_time * sqrt(9.81 * k) * (0.62 + u_windSpeed * 0.022);
    ph += smoothstep(3.0, 6.0, float(i)) * sin(dot(p, turn(d, 0.93)) * k * 0.43 + u_time * 0.8) * 0.52;
    float band = exp(-k * k * footprint * footprint * 0.65);
    slope += d * a * k * (cos(ph) + 0.34 * cos(2.0 * ph)) * band;
    curvature += sin(ph) * a * k * band;
    a *= i < 3 ? 0.47 : 0.60;
    k *= 1.93;
  }
  // Fine wind ripples keep the sunpath alive without sparkling at the horizon.
  float rip = exp(-footprint * footprint * 9.0);
  slope += turn(u_windDir, 0.8) * sin(dot(p, turn(u_windDir, 0.8)) * 12.0 + u_time * 5.0) * 0.055 * rip;
  crest = smoothstep(0.10, 0.29, curvature) * u_waveChop;
  return normalize(vec3(-slope.x, 1.0, -slope.y));
}

float sunGlitter(vec3 n, vec3 v, float roughness) {
  vec3 h = normalize(v + u_sunDir);
  float nh = max(dot(n, h), 0.0);
  float nv = max(dot(n, v), 0.001);
  float nl = max(dot(n, u_sunDir), 0.001);
  float a2 = pow(roughness, 4.0);
  float den = nh * nh * (a2 - 1.0) + 1.0;
  float d = a2 / max(PI_O * den * den, 0.000001);
  float k = pow(roughness + 1.0, 2.0) / 8.0;
  float g = (nv / (nv * (1.0 - k) + k)) * (nl / (nl * (1.0 - k) + k));
  float f = 0.02 + 0.98 * pow(1.0 - max(dot(v, h), 0.0), 5.0);
  return min(34.0, d * g * f / max(4.0 * nv, 0.002));
}

vec3 ocean(vec3 ro, vec3 rd) {
  if (rd.y >= -0.00025) return sampleSky(u_skyTex, rd);
  float t = min(180000.0, -ro.y / rd.y);
  // Newton refinement of the displaced plane is deliberately confined to
  // resolvable swells; very distant water converges to its mean plane.
  for (int i = 0; i < 4; i++) {
    vec3 p = ro + rd * t;
    float h = waveHeight(p.xz) * exp(-t * 0.00035);
    t = max(0.1, t + (h - p.y) / min(-0.025, rd.y));
  }
  vec3 p = ro + rd * t;
  float crest;
  vec3 n = waveNormal(p.xz, t, crest);
  vec3 v = -rd;
  float fresnel = 0.02 + 0.98 * pow(1.0 - max(dot(n, v), 0.0), 5.0);
  vec3 refl = reflect(rd, n);
  refl.y = max(0.003, refl.y);
  vec3 sky = sampleSky(u_skyTex, normalize(refl));
  float cloud = sampleCloudShadow(u_shadowTex, p, u_sunDir, u_shadowUvOffset);
  float direct = mix(0.20, 1.0, cloud);
  float daylight = smoothstep(0.25, 3.0, max(u_sunColor.r, u_sunColor.b));
  vec3 deep = mix(vec3(0.003, 0.012, 0.031), vec3(0.006, 0.064, 0.085), daylight);
  vec3 turquoise = vec3(0.008, 0.42, 0.32);
  float nl = max(dot(n, u_sunDir), 0.0);
  float transmission = pow(max(dot(-v, normalize(u_sunDir + n * 0.42)), 0.0), 3.0);
  vec3 body = deep * (0.7 + u_ambientColor * 2.0);
  body += turquoise * u_sunColor * (0.027 + nl * 0.035 + transmission * 0.15 + crest * 0.12) * direct;
  body *= mix(vec3(0.36, 0.57, 0.82), vec3(1.0), cloud);
  float roughness = mix(0.125 + u_waveChop * 0.10, 0.31, smoothstep(250.0, 4000.0, t));
  float glint = sunGlitter(n, v, roughness);
  vec3 color = body * (1.0 - fresnel) + sky * fresnel * vec3(0.68, 0.84, 0.83);
  color += u_sunColor * glint * direct * 0.90;
  float foam = crest * smoothstep(0.77, 0.94, sin(dot(p.xz, vec2(2.7, 3.6)) + u_time * 1.1) * 0.5 + 0.5);
  foam *= exp(-t * 0.0025) * 0.18;
  color += (u_ambientColor * 0.6 + u_sunColor * direct * 0.055) * foam;
  vec3 horizon = sampleSky(u_skyTex, normalize(vec3(rd.x, 0.008, rd.z)));
  float fog = 1.0 - exp(-t * 0.00021);
  return mix(color, horizon * 0.91, clamp(fog, 0.0, 1.0));
}

struct Hit { float t; vec3 n; int material; };
void boxHit(vec3 ro, vec3 rd, vec3 c, vec3 b, int mat, inout Hit hit) {
  vec3 inv = 1.0 / (sign(rd) * max(abs(rd), vec3(0.000001)) + vec3(0.00000001));
  vec3 t0 = (c - b - ro) * inv;
  vec3 t1 = (c + b - ro) * inv;
  vec3 lo = min(t0, t1), hi = max(t0, t1);
  float nearT = max(max(lo.x, lo.y), lo.z);
  float farT = min(min(hi.x, hi.y), hi.z);
  if (nearT > 0.0 && nearT < farT && nearT < hit.t) {
    hit.t = nearT;
    vec3 q = (ro + rd * nearT - c) / b;
    vec3 aq = abs(q);
    hit.n = aq.x > aq.y && aq.x > aq.z ? vec3(sign(q.x), 0.0, 0.0) :
      (aq.y > aq.z ? vec3(0.0, sign(q.y), 0.0) : vec3(0.0, 0.0, sign(q.z)));
    hit.material = mat;
  }
}
float railShadow(vec3 p) {
  float travel = (-3.85 - p.z) / u_sunDir.z;
  if (travel <= 0.0) return 1.0;
  vec3 q = p + u_sunDir * travel;
  float rail = 1.0 - smoothstep(0.035, 0.085, abs(q.y - 12.55));
  float post = 1.0 - smoothstep(0.024, 0.060, abs(mod(q.x, 1.80) - 0.90));
  post *= step(11.45, q.y) * step(q.y, 12.55);
  return 1.0 - max(rail, post) * 0.80;
}
vec3 terraceColor(vec3 p, vec3 n, vec3 rd, int mat) {
  float cloud = sampleCloudShadow(u_shadowTex, p, u_sunDir, u_shadowUvOffset);
  float direct = mix(0.20, 1.0, cloud);
  float nl = max(dot(n, u_sunDir), 0.0);
  vec3 ambient = u_ambientColor * (0.22 + n.y * 0.16);
  vec3 base;
  float shine = 0.0;
  if (mat == 1) {
    // Large travertine slabs: seams have physical floor perspective.
    vec2 grid = p.xz / vec2(1.45, 0.72);
    grid.x += mod(floor(grid.y), 2.0) * 0.5;
    vec2 edge = min(fract(grid), 1.0 - fract(grid));
    vec2 aa = max(fwidth(grid) * 0.8, vec2(0.002));
    float seams = min(smoothstep(0.004, 0.004 + aa.x, edge.x), smoothstep(0.006, 0.006 + aa.y, edge.y));
    float veins = sin(p.x * 16.0 + sin(p.z * 7.0) * 3.0) * 0.013;
    float grain = hash21(floor(p.xz * 180.0)) * 0.025;
    base = vec3(0.34, 0.28, 0.21) * (0.9 + veins + grain) * mix(0.58, 1.0, seams);
    direct *= railShadow(p);
    // Warm interior bounce remains visible in the moonlit preset.
    ambient += vec3(0.14, 0.065, 0.024) * exp(p.z * 0.27) * (0.35 + 0.65 * step(u_sunColor.r, 1.0));
  } else if (mat == 2) {
    base = vec3(0.026, 0.031, 0.034);
    shine = 1.0;
  } else {
    float streak = sin(p.y * 43.0 + sin(p.z * 8.0)) * 0.012;
    base = vec3(0.27, 0.255, 0.23) + streak;
    ambient *= 0.82;
  }
  vec3 col = base * (ambient + u_sunColor * nl * direct * 0.13);
  vec3 r = reflect(rd, n);
  float f = 0.04 + 0.96 * pow(1.0 - max(dot(n, -rd), 0.0), 5.0);
  col += sampleSky(u_skyTex, normalize(vec3(r.x, max(0.01, r.y), r.z))) * f * (0.16 + shine * 0.30);
  col += u_sunColor * pow(max(dot(reflect(-u_sunDir, n), -rd), 0.0), 100.0) * direct * (shine * 0.85 + 0.025);
  return col;
}

vec3 scene(vec3 ro, vec3 rd) {
  Hit h = Hit(1.0e8, vec3(0.0), 0);
  float span = max(1.0, u_resolution.x / u_resolution.y * 2.35 * 3.12 / 2.6);
  if (u_terrace) {
    float ft = (11.4 - ro.y) / rd.y;
    vec3 fp = ro + rd * ft;
    if (ft > 0.0 && fp.z >= -4.12 && fp.z < 2.0 && abs(fp.x) < span * 2.0) h = Hit(ft, vec3(0.0, 1.0, 0.0), 1);
    boxHit(ro, rd, vec3(0.0, 11.44, -4.02), vec3(span * 2.0, 0.07, 0.11), 3, h);
    boxHit(ro, rd, vec3(0.0, 12.55, -3.85), vec3(span * 2.0, 0.033, 0.055), 2, h);
    boxHit(ro, rd, vec3(0.0, 11.53, -3.85), vec3(span * 2.0, 0.018, 0.025), 2, h);
    for (int i = -8; i <= 8; i++) {
      boxHit(ro, rd, vec3((float(i) + 0.5) * 1.8, 12.02, -3.85), vec3(0.023, 0.53, 0.028), 2, h);
    }
    boxHit(ro, rd, vec3(-span, 15.15, -3.12), vec3(0.17, 3.75, 0.23), 3, h);
    boxHit(ro, rd, vec3( span, 15.15, -3.12), vec3(0.17, 3.75, 0.23), 3, h);
    boxHit(ro, rd, vec3(0.0, 17.85, -3.12), vec3(span, 0.14, 0.25), 3, h);
  }
  vec3 backgroundRay = rd;
  if (u_terrace && h.material == 0) {
    float glassT = (-3.845 - ro.z) / rd.z;
    vec3 glassP = ro + rd * glassT;
    if (glassT > 0.0 && glassP.y > 11.55 && glassP.y < 12.51) {
      // A thin sheet gives a restrained optical offset, using the same ocean evaluation.
      backgroundRay = normalize(rd + vec3(sin(glassP.x * 0.6) * 0.0009, -0.0018, 0.0));
    }
  }
  vec3 color = h.material > 0 ? terraceColor(ro + rd * h.t, h.n, rd, h.material) : ocean(ro, backgroundRay);
  if (u_terrace) {
    float gt = (-3.845 - ro.z) / rd.z;
    vec3 gp = ro + rd * gt;
    if (gt > 0.0 && gt < h.t && gp.y > 11.55 && gp.y < 12.51 && abs(gp.x) < span * 2.0) {
      float f = 0.04 + 0.96 * pow(1.0 - abs(rd.z), 5.0);
      vec3 glassSky = sampleSky(u_skyTex, reflect(rd, vec3(0.0, 0.0, 1.0)));
      color = color * vec3(0.90, 0.965, 0.96) * (1.0 - f) + glassSky * f * 0.65;
      float edge = exp(-min(gp.y - 11.55, 12.51 - gp.y) * 130.0);
      color += vec3(0.08, 0.17, 0.16) * edge;
    }
  }
  return color;
}
void main() {
  vec2 uv = v_uv * 2.0 - 1.0;
  // Fixed world-space screen, moving eye: a true asymmetric portal frustum.
  vec3 ro = vec3(u_pointer.x * 1.6, 14.0 + u_pointer.y * 0.7, 0.0);
  vec3 screen = vec3(uv.x * (u_resolution.x / u_resolution.y) * 2.35, 13.97 + uv.y * 2.35, -2.6);
  vec3 rd = normalize(screen - ro);
  vec3 color = scene(ro, rd);
  bool tileEdge = false;
  if (u_debug) {
    float w = min(0.30, 230.0 / u_resolution.x);
    float sh = w * u_resolution.x / u_resolution.y * 0.5;
    vec2 org = vec2(0.025, 0.055);
    vec2 q = (v_uv - org) / vec2(w, sh);
    if (all(greaterThanEqual(q, vec2(0.0))) && all(lessThanEqual(q, vec2(1.0)))) {
      color = decodeSkyHDR(texture(u_skyTex, q).rgb);
      vec2 a = u_tileRect.xy, b = a + u_tileRect.zw;
      vec2 px = vec2(2.0) / (u_resolution * vec2(w, sh));
      bool insideTile = all(greaterThanEqual(q, a)) && all(lessThanEqual(q, b));
      tileEdge = insideTile && (q.x < a.x + px.x || q.x > b.x - px.x || q.y < a.y + px.y || q.y > b.y - px.y);
    }
    vec2 so = org + vec2(0.0, sh + 0.018);
    vec2 sq = (v_uv - so) / vec2(w, sh);
    if (all(greaterThanEqual(sq, vec2(0.0))) && all(lessThanEqual(sq, vec2(1.0)))) {
      float shadow = texture(u_shadowTex, fract(sq + u_shadowUvOffset)).r;
      color = mix(vec3(0.008, 0.025, 0.06), vec3(0.62, 0.80, 0.83), shadow);
    }
  }
  color = pow(film(max(color, vec3(0.0)) * u_exposure), vec3(1.0 / 2.2));
  color += (hash21(gl_FragCoord.xy) - 0.5) / 255.0;
  if (tileEdge) color = vec3(0.25, 0.94, 0.92);
  outColor = vec4(color, 1.0);
}`;

function compile(gl, type, source) {
  const shader = gl.createShader(type);
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const message = gl.getShaderInfoLog(shader);
    gl.deleteShader(shader);
    throw new Error(`바다 셰이더 컴파일: ${message}`);
  }
  return shader;
}

export function createOceanRenderer(gl) {
  const vs = compile(gl, gl.VERTEX_SHADER, VERTEX);
  const fs = compile(gl, gl.FRAGMENT_SHADER, FRAGMENT);
  const program = gl.createProgram();
  gl.attachShader(program, vs);
  gl.attachShader(program, fs);
  gl.linkProgram(program);
  gl.deleteShader(vs);
  gl.deleteShader(fs);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    const message = gl.getProgramInfoLog(program);
    gl.deleteProgram(program);
    throw new Error(`바다 셰이더 링크: ${message}`);
  }
  const vao = gl.createVertexArray();
  const names = ['skyTex', 'shadowTex', 'resolution', 'pointer', 'windDir', 'shadowUvOffset', 'sunDir', 'sunColor', 'ambientColor', 'time', 'exposure', 'waveChop', 'windSpeed', 'terrace', 'debug', 'tileRect'];
  const u = Object.fromEntries(names.map(name => [name, gl.getUniformLocation(program, `u_${name}`)]));
  const timer = gl.getExtension('EXT_disjoint_timer_query_webgl2');
  const pending = [];
  let gpuMs = null;
  let disposed = false;
  return {
    maps: { sky: [SKY_WIDTH, SKY_HEIGHT], shadow: SHADOW_SIZE, altitude: CLOUD_ALT, span: SHADOW_WORLD_SPAN },
    render(params, cloudState) {
      if (disposed) return { cpuMs: 0.0, gpuMs };
      const start = performance.now();
      // Never finish()/readPixels() in the interactive frame loop.
      if (timer && pending.length) {
        const q = pending[0];
        if (gl.getQueryParameter(q, gl.QUERY_RESULT_AVAILABLE)) {
          if (!gl.getParameter(timer.GPU_DISJOINT_EXT)) gpuMs = gl.getQueryParameter(q, gl.QUERY_RESULT) / 1e6;
          gl.deleteQuery(pending.shift());
        }
      }
      const query = timer && pending.length < 5 ? gl.createQuery() : null;
      if (query) gl.beginQuery(timer.TIME_ELAPSED_EXT, query);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, params.width, params.height);
      gl.disable(gl.SCISSOR_TEST);
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.BLEND);
      gl.colorMask(true, true, true, true);
      gl.useProgram(program);
      gl.bindVertexArray(vao);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, cloudState.skyTex);
      gl.uniform1i(u.skyTex, 0);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, cloudState.shadowTex);
      gl.uniform1i(u.shadowTex, 1);
      gl.uniform2f(u.resolution, params.width, params.height);
      gl.uniform2fv(u.pointer, params.pointer);
      gl.uniform2fv(u.windDir, params.windDir);
      gl.uniform2fv(u.shadowUvOffset, cloudState.shadowUvOffset);
      gl.uniform3fv(u.sunDir, params.sunDir);
      gl.uniform3fv(u.sunColor, params.sunColor);
      gl.uniform3fv(u.ambientColor, params.ambientColor);
      gl.uniform1f(u.time, params.time);
      gl.uniform1f(u.exposure, { 'golden-hour': 0.40, 'clear-noon': 0.62, 'sunset-swell': 0.45, 'moonlit-sea': 1.15 }[params.preset] ?? 0.5);
      gl.uniform1f(u.waveChop, params.waveChop);
      gl.uniform1f(u.windSpeed, params.windSpeed);
      gl.uniform1i(u.terrace, params.showTerrace ? 1 : 0);
      gl.uniform1i(u.debug, params.showDebugMaps ? 1 : 0);
      const rect = cloudState.lastTileRect;
      let r = Array.isArray(rect) || ArrayBuffer.isView(rect) ? Array.from(rect) : rect ? [rect.x, rect.y, rect.width ?? rect.w, rect.height ?? rect.h] : [0, 0, 0, 0];
      if (r.some(v => v > 1)) r = [r[0] / SKY_WIDTH, r[1] / SKY_HEIGHT, r[2] / SKY_WIDTH, r[3] / SKY_HEIGHT];
      gl.uniform4fv(u.tileRect, r);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      if (query) {
        gl.endQuery(timer.TIME_ELAPSED_EXT);
        pending.push(query);
      }
      return { cpuMs: performance.now() - start, gpuMs };
    },
    dispose() {
      disposed = true;
      pending.forEach(q => gl.deleteQuery(q));
      gl.deleteVertexArray(vao);
      gl.deleteProgram(program);
    },
  };
}
