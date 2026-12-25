// Gallery pasture alone uses these variants of the stage meadow. Specialize
// the existing passes so their projection, wind and lighting stay in sync.
import * as meadow from '../companion-stage/shader-meadow.ts';

const TERRAIN = meadow.MEADOW_TERR_GLSL + 'uniform float uSpring;\n';

function springPalette(source: string) {
  return source.replace(meadow.MEADOW_TERR_GLSL, TERRAIN).replace('  meadowPalette();', `
  meadowPalette();
  if (uSpring > 0.0) {
    float newLeaf = uSpring * (1.0 - pSeason.x);
    float wet = 1.0 - 0.27 * uWeatherEnv.x;
    pDeep  = mix(pDeep,  vec3(0.095, 0.295, 0.090) * wet, newLeaf);
    pMid   = mix(pMid,   vec3(0.280, 0.570, 0.100) * wet, newLeaf);
    pCrest = mix(pCrest, vec3(0.645, 0.865, 0.175) * wet, newLeaf);
    pGold  = mix(pGold,  vec3(0.760, 0.810, 0.140) * wet, newLeaf);
  }`);
}

export const BASE_VERT = springPalette(meadow.MEADOW_BASE_VERT);
export const GRASS_VERT = springPalette(meadow.MEADOW_GRASS_VERT);

// The painterly folds already have patch and tuft noise. Scatter small
// rotated dabs anchored to the slope. Edge coverage spans a pixel even
// in portrait. Apply after the wind sheen to keep the petals from flashing
// and preserve the other seasons' terrain lighting arithmetic.
export const BASE_FRAG = meadow.MEADOW_BASE_FRAG.replace(meadow.MEADOW_TERR_GLSL, TERRAIN)
  .replace('  return aerial(col, th, z);', `
  if (uSpring > 0.0 && z < 74.0 && ad > 2.5) {
    vec2 bed = mat2(0.8, 0.6, -0.6, 0.8) * vec2(th, -DROP / z) * 83.0;
    float seed = hash21(floor(bed) + 0.5);
    vec2 off = fract(bed) - 0.5 + 0.59 * (fract(seed * vec2(27.3, 71.7)) - 0.5);
    off.y *= 1.35;
    float width = mix(0.13, 0.27, fract(seed * 41.9));
    float dab = edge(width - length(off), 90.0 * px);
    float mass = ss(0.32, 0.67, patchy + 0.38 * (tuft - 0.5));
    float spray = dab * ss(0.87, 0.98, seed + 0.56 * mass) * ss(74.0, 34.0, z);
    vec3 flower = mix(vec3(1.0, 0.75, 0.05), vec3(1.0, 0.99, 0.87), step(0.48, fract(17.3 * seed)));
    vec3 mauve = mix(vec3(0.59, 0.34, 0.95), vec3(1.0, 0.48, 0.67), fract(53.1 * seed));
    flower = mix(flower, mauve, ss(0.57, 0.68, vn(at * 15.0)));
    col = mix(col, flower * groundLight(0.32 + 0.74 * L, sh),
      uSpring * spray * (1.0 - scrub) * (1.0 - lane) * (1.0 - snow));
  }
  return aerial(col, th, z);`);

// A scattering of blossom on the hedgerows. The tall cypresses stay dark.
export const CYPRESS_VERT = springPalette(meadow.MEADOW_CYPRESS_VERT)
  .replace('  alb *= mix(', `
  if (uSpring > 0.0 && aVar.z > 0.5) {
    float blossom = step(0.86, aVar.x) * ss(0.25, 0.74, t + 0.4 * (tier - 0.5));
    alb = mix(alb, mix(vec3(0.92, 0.33, 0.50), vec3(1.0, 0.86, 0.77), tier), uSpring * blossom);
  }
  alb *= mix(`);

// Let the existing foreground cups open just above the windblown grass.
export const FLOWER_VERT = meadow.MEADOW_FLOWER_VERT.replace(meadow.MEADOW_TERR_GLSL, TERRAIN)
  .replace('  vec3 wp =', `
  p *= 1.0 + uSpring * (0.56 + 0.41 * aInstVar.z);
  vec3 wp =`)
  .replace('  petal = mix(', `
  wp.y += 0.094 * uSpring;
  vec3 fresh = k < 0.38 ? vec3(1.0, 0.77, 0.06) : k < 0.75 ? vec3(1.0, 0.98, 0.89)
    : k < 0.88 ? vec3(0.68, 0.43, 1.0) : vec3(1.0, 0.44, 0.64);
  petal = mix(petal, fresh * 1.35, uSpring);
  petal = mix(`);
