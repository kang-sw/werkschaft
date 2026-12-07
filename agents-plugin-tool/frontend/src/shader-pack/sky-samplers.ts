import type { ShaderPackSkyBinding } from "./frame-data.ts";
import { uniformLocations } from "./glsl-uniforms.ts";

/** Reserved in every program, even without ws-sky: native layers 0..3, shadow 4,
 * blue noise 5, noise volume 6. Pack target/texture/sim inputs start at 11; previous layers/shadow occupy 7..10.
 * uWsSkyAtlas / uCloudLayer0 exposes the current target.
 * sampleWsSky / cloudLayerFetch provides the crossfaded path.
 */
export const WS_SKY_UNITS = { first: 0, atlas: 0, shadow: 4, blueNoise: 5, noise3D: 6, prevFirst: 7, count: 11 } as const;
const SAMPLERS = ["uCloudLayer0", "uCloudLayer1", "uCloudLayer2", "uCloudLayer3",
  "uCloudShadowMap", "uWsBlueNoise", "uWsNoise3D",
  "uCloudPrev0", "uCloudPrev1", "uCloudPrev3", "uCloudShadowPrev"] as const;
interface Textures { dummy2D: WebGLTexture; dummy3D: WebGLTexture; blueNoise: WebGLTexture }
const contexts = new WeakMap<WebGL2RenderingContext, Textures>();

/** Deterministic toroidal best-candidate ranking; each sparse prefix distributes
 * samples with blue-noise spacing. Setup-only 16x16 R8 tile, shared per context.
 */
function blueNoiseTile(): Uint8Array {
  const size = 16, count = size * size, tile = new Uint8Array(count);
  const occupied = new Uint8Array(count), points = new Uint16Array(count);
  let seed = 0x51f15e;
  const random = () => { seed ^= seed << 13; seed ^= seed >>> 17; seed ^= seed << 5; return seed >>> 0; };
  for (let rank = 0; rank < count; rank++) {
    let best = -1, bestDistance = -1;
    for (let candidate = 0; candidate < 24; candidate++) {
      let p = random() % count;
      while (occupied[p]) p = (p + 1) % count;
      let distance = size * size;
      for (let i = 0; i < rank; i++) {
        const q = points[i]!;
        const dx0 = Math.abs((p % size) - (q % size)), dy0 = Math.abs((p >> 4) - (q >> 4));
        const dx = Math.min(dx0, size - dx0), dy = Math.min(dy0, size - dy0);
        distance = Math.min(distance, dx * dx + dy * dy);
      }
      if (distance > bestDistance) { bestDistance = distance; best = p; }
    }
    occupied[best] = 1; points[rank] = best; tile[best] = rank;
  }
  return tile;
}

function textures(gl: WebGL2RenderingContext): Textures {
  const existing = contexts.get(gl);
  // Recreating programs after context restore also recreates these textures.
  if (existing && gl.isTexture(existing.dummy2D)) return existing;
  const handles: WebGLTexture[] = [];
  const make = () => {
    const t = gl.createTexture();
    if (!t) throw new Error("Sky sampler texture allocation failed");
    handles.push(t);
    return t;
  };
  const active = gl.getParameter(gl.ACTIVE_TEXTURE) as number;
  gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.noise3D);
  const previous2D = gl.getParameter(gl.TEXTURE_BINDING_2D) as WebGLTexture | null;
  const previous3D = gl.getParameter(gl.TEXTURE_BINDING_3D) as WebGLTexture | null;
  try {
    const made = { dummy2D: make(), dummy3D: make(), blueNoise: make() };
    const setup = (target: number, texture: WebGLTexture) => {
      gl.bindTexture(target, texture);
      gl.texParameteri(target, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
      gl.texParameteri(target, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
      gl.texParameteri(target, gl.TEXTURE_WRAP_S, gl.REPEAT);
      gl.texParameteri(target, gl.TEXTURE_WRAP_T, gl.REPEAT);
    };
    setup(gl.TEXTURE_2D, made.dummy2D);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array([0, 0, 0, 255]));
    setup(gl.TEXTURE_3D, made.dummy3D);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_WRAP_R, gl.REPEAT);
    gl.texImage3D(gl.TEXTURE_3D, 0, gl.RGBA8, 1, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array([0, 0, 0, 255]));
    setup(gl.TEXTURE_2D, made.blueNoise);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, 16, 16, 0, gl.RED, gl.UNSIGNED_BYTE, blueNoiseTile());
    contexts.set(gl, made);
    return made;
  } catch (error) {
    for (const texture of handles) gl.deleteTexture(texture);
    throw error;
  } finally {
    gl.bindTexture(gl.TEXTURE_2D, previous2D);
    gl.bindTexture(gl.TEXTURE_3D, previous3D);
    gl.activeTexture(active);
  }
}

/** Setup-only marker lets a failed revision release only a newly created trio. */
export function skySamplerCacheMarker(gl: WebGL2RenderingContext): object | null { return contexts.get(gl) ?? null; }
export function releaseSkySamplerTexturesSince(gl: WebGL2RenderingContext, marker: object | null): void {
  if (contexts.has(gl) && contexts.get(gl) !== marker) disposeSkySamplerTextures(gl);
}
/** Context loss invalidates the trio without permitting delete calls. */
export function forgetSkySamplerTextures(gl: WebGL2RenderingContext): void { contexts.delete(gl); }

/** Explicit teardown for a host that owns the GL context; safe on context loss.
 * Dispose the host's programs before calling this. Restore constructs new binders.
 */
export function disposeSkySamplerTextures(gl: WebGL2RenderingContext): void {
  const t = contexts.get(gl);
  if (!t) return;
  gl.deleteTexture(t.dummy2D); gl.deleteTexture(t.dummy3D); gl.deleteTexture(t.blueNoise);
  contexts.delete(gl);
}

/** Program must be current. Caches locations and creates fallback textures once.
 * A sky callback must bind the current and previous native units and must not allocate input units.
 */
export function createSkySamplerBinder(gl: WebGL2RenderingContext, program: WebGLProgram) {
  const t = textures(gl);
  const locations = uniformLocations(gl, program, SAMPLERS);
  const enabled = gl.getUniformLocation(program, "uWsSkyEnabled");
  const clouds = gl.getUniformLocation(program, "uCloudsEnabled");
  const fade = gl.getUniformLocation(program, "uCloudFade");
  return (sky: ShaderPackSkyBinding | null): void => {
    // Always replace old slot textures, including when a live reload removes ws-sky.
    for (let unit = 0; unit < 5; unit++) {
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(gl.TEXTURE_2D, t.dummy2D);
    }
    for (let unit = WS_SKY_UNITS.prevFirst; unit < WS_SKY_UNITS.count; unit++) {
      gl.activeTexture(gl.TEXTURE0 + unit);
      gl.bindTexture(gl.TEXTURE_2D, t.dummy2D);
    }
    sky?.bindSamplers(program, WS_SKY_UNITS.first, WS_SKY_UNITS.prevFirst);
    if (!sky && fade !== null) gl.uniform4f(fade, 1, 1, 1, 1);
    gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.blueNoise);
    gl.bindTexture(gl.TEXTURE_2D, t.blueNoise);
    gl.activeTexture(gl.TEXTURE0 + WS_SKY_UNITS.noise3D);
    gl.bindTexture(gl.TEXTURE_3D, sky?.getNoiseTexture() ?? t.dummy3D);
    for (let i = 0; i < SAMPLERS.length; i++) {
      const loc = locations[SAMPLERS[i]!]!;
      if (loc !== null) gl.uniform1i(loc, i);
    }
    if (enabled !== null) gl.uniform1f(enabled, sky ? 1 : 0);
    if (!sky && clouds !== null) gl.uniform1f(clouds, 0);
    gl.activeTexture(gl.TEXTURE0);
  };
}
