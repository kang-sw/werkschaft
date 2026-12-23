import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, STAGE_WEATHER_UNIFORMS, STAGE_WEATHER_HELPERS } from "./sky-adapter.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";
import { horizon } from "./window-geometry.ts";
import { CITY_AVENUE, CITY_CAMERA, CITY_LAMPS, CITY_TREES, CITY_STYLE as S } from "./geometry-city.ts";
import type { Frame } from "./renderer.ts";

const float = (n: number) => Number.isInteger(n) ? `${n}.0` : String(n);

// Shift the lens up instead of heavily pitching the camera. A gentle vertical
// convergence retains the scale of the nearby façades. On very narrow rails
// limit horizontal magnification so both spires stay inside the window.
export const CITY_CAM_GLSL = `
const vec2 CITY_CLIP = vec2(${float(CITY_CAMERA.near)}, ${float(CITY_CAMERA.far)});
vec3 cityEye(){ return vec3(0.0, ${float(CITY_CAMERA.eye)} + ${float(CITY_CAMERA.climb)} * uWin.w, 0.0); }
vec3 cityLens(){
  float tall = uRes.y / uDpr / uWin.y;
  float rise = ${float(CITY_CAMERA.horizon)} + ${float(CITY_CAMERA.lift)} * uWin.w;
  float fy = tall * ${float(CITY_CAMERA.focal)};
  return vec3(clamp(fy, F, F * ${float(CITY_CAMERA.maxZoom)}), fy, rise * tall - HOR);
}
vec4 cityProject(vec3 p){
  vec3 v = p - cityEye(), lens = cityLens();
  return projectWin(vec3(v.xy * lens.xy / F, v.z + ${float(CITY_CAMERA.convergence)} * v.y), vec3(0.0), lens.z, CITY_CLIP.x, CITY_CLIP.y);
}
vec3 cityRay(vec2 q){
  vec3 lens = cityLens();
  vec2 v = (q - vec2(0.0, lens.z)) / lens.xy;
  return normalize(vec3(v, 1.0 - ${float(CITY_CAMERA.convergence)} * v.y));
}
float avenueX(float z){ return ${float(CITY_AVENUE.x)} + ${float(CITY_AVENUE.lean)} * z + ${float(CITY_AVENUE.sway)} * sin(${float(CITY_AVENUE.rate)} * z + ${float(CITY_AVENUE.phase)}); }
`;

/** Rain and snow use the stage's shifted lens: the same eye, with the horizon in the same place. */
export function cityPrecipView(frame: Frame): { camera: [number, number, number]; lens: [number, number, number] } {
  const elev = frame.win[3], tall = frame.h / frame.dpr / frame.win[1];
  return {
    camera: [0, CITY_CAMERA.eye + CITY_CAMERA.climb * elev, 0],
    lens: [(CITY_CAMERA.horizon + CITY_CAMERA.lift * elev) * tall - horizon, CITY_CAMERA.near, CITY_CAMERA.far],
  };
}

/** One grade for every city pass: blues turn teal, and low sun warms the air without dyeing the towers. */
const CITY_LIGHT_GLSL = `
const vec3 LUMA = vec3(0.2126, 0.7152, 0.0722);
vec3 cityTone(vec3 c){ float over = max(c.b - c.g, 0.0); return vec3(c.r * 0.97, c.g + 0.08 * over, c.b - 0.60 * over); }
// 1 while the sun is near the horizon, read from how much redder than blue the haze is.
float cityLow(){ return ss(0.15, 0.60, 1.0 - uStageFog.b / max(uStageFog.r, 1e-3)); }
// 1 in the blue hour, once that sun has set: the air cools while the horizon still glows.
float cityBlue(){ return cityLow() * ss(0.10, 0.45, uMisc.y); }
vec3 cityHaze(){
  vec3 c = cityTone(uStageFog.rgb); float l = dot(c, LUMA);
  c = mix(c, l * mix(vec3(1.02, 0.94, 0.78), vec3(1.42, 1.80, 1.86), cityBlue()), 0.96 * cityLow());
  return c + vec3(0.019, 0.042, 0.085) * uMisc.y * (1.0 - cityLow());
}
// Mist glows warm towards a low sun and turns slate away from it.
vec3 cityHaze(vec2 way, vec2 sun){
  float k = ss(0.84, 1.0, dot(normalize(way), normalize(sun + vec2(1e-4))));
  return cityHaze() * mix(vec3(1.0), mix(vec3(0.76, 0.96, 1.06), mix(vec3(1.16, 1.0, 0.82), vec3(1.28, 1.0, 0.88), cityBlue()), k), cityLow());
}
vec3 cityAmbient(){
  vec3 c = cityTone(uAmb);
  return mix(c, dot(c, LUMA) * vec3(0.74, 1.05, 1.10), 0.78) * (1.0 + 0.35 * uAtmosphereExt.y + 0.70 * cityLow() + 0.45 * uMisc.y);
}
vec3 cityKey(){ return uKeyCol * (1.0 - 0.55 * uAtmosphereExt.y); }
// How much of the city has its lights on.
float cityLamps(){ return clamp(max(max(uMisc.y, 0.42 * cityLow() + 0.50 * cityBlue()), max(0.44 * uAtmosphereExt.y, 0.66 * uWeatherEnv.z)) + 0.12, 0.0, 1.0); }
vec3 cityAir(vec3 col, vec3 haze, float dist, float y){
  float k = dist * 0.019 * (1.0 + 0.36 * uAtmosphereExt.y + 1.6 * uAtmosphereExt.x) * mix(1.12, 0.84, ss(0.0, 30.0, y));
  return mix(col, haze, 1.0 - exp(-k * k)) + vec3(0.42, 0.52, 0.76) * uWeatherEnv.w * 0.55;
}
`;

// Exact box filter of a repeating stripe: the share of [x - w/2, x + w/2] inside the middle of
// each unit cell, \`gap\` of which is border. It fades to the mean instead of aliasing.
const STRIPE_GLSL = `
float stripeSum(float x, float gap){ return floor(x) * (1.0 - gap) + clamp(fract(x) - 0.5 * gap, 0.0, 1.0 - gap); }
float stripe(float x, float w, float gap){ return clamp((stripeSum(x + 0.5 * w, gap) - stripeSum(x - 0.5 * w, gap)) / w, 0.0, 1.0); }
`;

// Snow in a working city is never a whitewash: ploughs and feet clear the ways, wind strips open
// surfaces and banks what is left against anything that stands up. `stageSurface` can only cover evenly,
// so every city pass asks it for bare material and lays its own drifts on top.
const SNOW_GLSL = `
const vec3 SNOW = vec3(0.52, 0.60, 0.645);
// Lit snow: fuller where the drift is deep, and it carries the glow of a low sun that dark roofs swallow.
vec3 snowTone(float deep){ return SNOW * (0.76 + 0.40 * deep) * (1.0 + 0.22 * cityLow()); }
// Drifts combed by one wind, 0..1 around a half, in ground coordinates. Detail finer than a pixel fades to its mean.
float drift(vec2 p, float px){
  if (uWeatherEnv.y < 0.01) return 0.0;
  vec2 q = vec2(0.82 * p.x + 0.57 * p.y, 0.82 * p.y - 0.57 * p.x);
  float broad = vn(q * vec2(0.55, 1.8)), comb = mix(0.5, vn(q * vec2(1.7, 5.4) + 7.3), ss(0.22, 0.06, px)), grain = mix(0.5, vn(q * vec2(7.0, 15.0) + 3.1), ss(0.08, 0.02, px));
  return 0.5 + 1.30 * (0.50 * broad + 0.32 * comb + 0.18 * grain - 0.5);
}
// Share of a spot lying white. hold: 0 blown bare, 1 sheltered. Deeper snow lowers the bar, and edges thin out to a dusting.
float lying(float hold, float px){
  float bar = mix(0.86, 0.44, uWeatherEnv.y), soft = 0.17 + 0.5 * min(px, 0.4);
  return ss(0.01, 0.15, uWeatherEnv.y) * mix(0.16 * uWeatherEnv.y, 0.92, ss(bar - soft, bar + soft, hold));
}
`;

// Expand at bundle initialization so a pixel only needs a handful of min operations.
const nearestRow = (rows: readonly number[]) => rows.map(z => `abs(z - ${float(z)})`).reduce((a, b) => `min(${a}, ${b})`);

/** The depth test leaves the sky and the strip of street between buildings. */
export const CITY_BASE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
out vec4 outColor;
const float KERB = ${float(CITY_AVENUE.half)};
const vec3 LAMP = vec3(1.0, 0.55, 0.21);
void main(){
  vec3 rd = cityRay(viewQ()), ro = cityEye(), haze = cityHaze(rd.xz, stageSunDir().xz);
  if (rd.y >= -0.001) {
    vec3 sky = sampleStageSkyLinear(vec3(rd.x, max(rd.y, 0.002), rd.z));
    float bank = exp(-max(rd.y, 0.0) * mix(1.44, 0.76, uAtmosphereExt.y));
    // High thin cloud catches the sun above the roofs. The main sky,
    // including stars and weather transitions, comes from the stage bake.
    vec2 az = rd.xy / max(rd.z, 0.1);
    float veil = ss(0.39, 0.87, 0.67 * vn(az * vec2(7.0, 11.0)) + 0.33 * vn(az * 21.0));
    sky += (0.25 + 0.46 * veil) * cityAmbient() + 0.46 * haze * cityLow();
    sky += uGlow * cityLow() * ss(1.3, 0.25, az.y) * (0.45 + 0.74 * veil);
    outColor = finish(mix(sky, haze * 1.54, bank));
    return;
  }
  float t = ro.y / -rd.y;
  vec2 p = rd.xz * t;
  float x = p.x - avenueX(p.y), way = abs(x), z = p.y;
  vec2 px = clamp(fwidth(vec2(x, z)), 0.0001, 1.0);
  float lamps = cityLamps(), snow = uWeatherEnv.y, wet = uWeatherEnv.x;
  float sidewalk = ss(KERB - px.x, KERB + px.x, way);
  float line = ss(0.009 + px.x, 0.009 - px.x, abs(x));
  float dash = stripe(z / 0.64, px.y / 0.64, 0.58);
  float kerb = ss(0.012 + px.x, 0.012 - px.x, abs(way - KERB + 0.058));
  float grate = stripe((z + x * 0.34) * 11.0, (px.y + px.x * 0.34) * 11.0, 0.76);
  float zebra = stripe(x * 10.0, px.x * 10.0, 0.45) * ss(0.21 + px.y, 0.21 - px.y, abs(z - 5.0));
  float paint = mix(line * dash + kerb + 0.68 * grate * ss(0.54, 0.57, x), 0.74 * zebra, ss(0.42, 0.27, abs(z - 5.0)));
  float joint = stripe(z * 3.0, px.y * 3.0, 0.046) * stripe(x * 4.0, px.x * 4.0, 0.046);
  float stain = vn(p * vec2(6.0, 2.0)) + 0.4 * vn(p * 28.0);
  float grain = (hash21(floor(p * 310.0)) - 0.5) * ss(0.085, 0.008, px.y);
  vec3 road = mix(vec3(0.115, 0.128, 0.145) + 0.035 * grain, vec3(0.21, 0.22, 0.21) * (0.70 + 0.30 * joint), sidewalk);
  road = mix(road, mix(vec3(0.68, 0.68, 0.63), vec3(0.82, 0.52, 0.14), kerb), paint * (1.0 - sidewalk));
  road = stageSurface(road * (0.72 + 0.42 * stain), 0.0);
  if (snow > 0.01) {
    float wheel = stripe((x + 0.032 * (stain - 0.7)) / 0.30, px.x / 0.30, 0.39);
    float path = ss(0.2, 0.065, abs(way - 0.99));
    float hold = drift(p * 3.0, px.y) + 0.18 * (stain - 0.72) + 0.23 * sidewalk + 0.35 * kerb
      - 0.33 * wheel * (1.0 - sidewalk) - 0.29 * path;
    road = mix(road, snowTone(hold) * (0.76 + 0.3 * stain), lying(hold, px.y));
  }
  vec3 light = cityAmbient() * (0.82 - 0.22 * sidewalk) + cityKey() * 0.065 + vec3(0.15, 0.25, 0.36) * lamps;
  vec3 col = road * light;
  // Light catches on the wet wheel tracks, broken up along their length.
  float puddle = ss(0.17, 0.93, stain) * (0.14 + 0.8 * wet);
  float reflectance = puddle * (1.0 - 0.8 * sidewalk) * ss(0.27, 0.02, -rd.y);
  col = mix(col, haze * 0.75, reflectance * (1.0 - ss(0.12, 0.57, way)));
  float pools = vn(vec2(z * 0.86, 2.0 + sign(x)));
  float streak = vn(vec2(x * 17.0 + stain, z * 0.55));
  vec3 colour = mix(LAMP, vec3(0.12, 0.64, 0.92), ss(0.28, 0.8, pools));
  col += colour * lamps * lamps * (0.044 + 0.68 * (0.12 + reflectance) * streak) * exp(-4.5 * abs(way - 0.53)) * (0.41 + pools);
  // Soft contact shadows under the parked cars and pools beneath the street lights.
  col *= 1.0 - 0.48 * ss(0.21, 0.08, abs(x + 0.54)) * ss(2.4, 2.88, z) * ss(10.7, 9.6, z);
  float along = ${nearestRow(CITY_LAMPS)};
  vec2 lamp = vec2(way - 0.58, along * 0.68);
  col += LAMP * lamps * lamps * exp(-8.0 * dot(lamp, lamp)) * (0.12 + 0.21 * stain);
  // Soft shadow under the crowns, a tight contact patch around each post.
  if (way > KERB - 0.24) {
    float tree = ${nearestRow(CITY_TREES)};
    vec2 root = vec2(way - 0.96, tree);
    vec2 post = vec2(way - 0.79, along);
    float ground = min(dot(root, root), dot(post, post));
    float shade = exp(-5.2 * dot(root, root)) * (0.74 + 0.35 * stain) * ss(0.44, 0.69, way);
    float edge = ss(0.014 + px.x, 0.001, abs(way - KERB));
    col += LAMP * lamps * lamps * sidewalk * (0.012 + 0.14 * streak) * pools;
    col *= (1.0 - 0.46 * shade - 0.32 * edge) * (1.0 - 0.86 * exp(-112.0 * ground));
    col *= 1.0 - sidewalk * (0.29 * (1.0 - joint) + 0.48 * ss(0.96, 1.42, way));
  }
  outColor = finish(cityAir(col, haze, t, 0.0));
}
`;

export const CITY_BLDG_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec4 aCorner;
layout(location = 1) in vec3 aNorm;
layout(location = 2) in vec4 aInstPos;  // x, base y, z, height
layout(location = 3) in vec4 aInstDims; // width, depth, seed, style
layout(location = 4) in vec4 aInstForm; // yaw, chamfer
out vec3 vWorld;
out vec2 vFace;
flat out vec4 vFill;
flat out vec3 vAir;
flat out vec3 vSun;
flat out vec4 vGrid;  // bay and floor counts, frame widths
flat out vec3 vWall;
flat out vec3 vN;
flat out vec4 vBox;  // face length, height, seed, style
void main(){
  float cut = aInstForm.y;
  vec2 halfSize = 0.5 * aInstDims.xy;
  vec2 local = aCorner.xz * (halfSize - cut * vec2(1.0 - aCorner.w, aCorner.w));
  if (aInstDims.w == ${float(S.windscreen)}) local *= mix(vec2(1.0), vec2(0.84, 0.65), aCorner.y);
  float y = aCorner.y * aInstPos.w;
  float s = sin(aInstForm.x), c = cos(aInstForm.x);
  vWorld = aInstPos.xyz + vec3(local.x * c + local.y * s, y, -local.x * s + local.y * c);
  vN = vec3(aNorm.x * c + aNorm.z * s, aNorm.y, aNorm.z * c - aNorm.x * s);
  vec2 right = vec2(-aNorm.z, aNorm.x), centre = sign(aNorm.xz) * (halfSize - 0.5 * cut);
  float reach = abs(aNorm.x * aNorm.z) > 0.1 ? 0.7071 * cut : abs(dot(halfSize, right)) - cut;
  vFace = vec2(dot(local - centre, right) + reach, y);
  vBox = vec4(max(0.001, 2.0 * reach), aInstPos.w, aInstDims.zw);
  // Keep foliage continuous across the cut corners. Give soffits a coordinate
  // from the wall to the lip, so the overhang can shade its own underside.
  if (aInstDims.w == ${float(S.foliage)}) {
    float slope = aInstPos.x / aInstPos.z;
    vFace.x = dot(local, vec2(1.0, -slope)) / (halfSize.x + abs(slope) * halfSize.y);
  } else if (abs(aNorm.y) > 0.5) {
    vFace = local / halfSize;
  }
  // Sky irradiance and the direction of the haze barely vary across a lot.
  float lamps = cityLamps();
  vFill = vec4(cityAmbient(), lamps);
  vAir = cityHaze(aInstPos.xz, uSunDir.xz);
  vSun = cityKey() * max(dot(uKeyDir, vN), 0.0);
  // Fit whole bays to each face once, including the narrow corner faces.
  float seed = vBox.z, style = vBox.w;
  bool spire = style == ${float(S.spire)}, pier = style == ${float(S.pier)};
  bool office = spire || pier;
  bool apartment = style == ${float(S.apartment)};
  vec2 grid = vec2(0.26, 0.36), gap = vec2(0.10, 0.24);
  vec3 wall = vec3(0.080, 0.14, 0.18);
  if (style == ${float(S.fins)}) {
    grid.x = 0.21; gap = vec2(0.39, 0.29); wall = vec3(0.49, 0.49, 0.44);
  } else if (style == ${float(S.ribbon)}) {
    grid.x = 0.32; gap = vec2(0.08, 0.43); wall = vec3(0.30, 0.34, 0.35);
  } else if (style == ${float(S.masonry)}) {
    grid.x = 0.39; gap = vec2(0.34, 0.49); wall = mix(vec3(0.46, 0.24, 0.17), vec3(0.62, 0.56, 0.47), seed);
  } else if (apartment) {
    grid.x = 0.34; gap = vec2(0.20, 0.19); wall = vec3(0.48, 0.49, 0.46);
  } else if (office) {
    grid = vec2(0.32, 0.34); gap = spire ? vec2(0.046, 0.21) : vec2(0.16, 0.26);
    wall = vec3(0.66, 0.78, 0.82);
  }
  vec2 count = max(vec2(1.0), floor(vBox.xy / grid + 0.5));
  vGrid = vec4(count, gap);
  vWall = wall;
  gl_Position = cityProject(vWorld);
}
`;

export const CITY_BLDG_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + STAGE_WEATHER_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
in vec3 vWorld;
in vec2 vFace;
flat in vec4 vFill;
flat in vec3 vAir;
flat in vec3 vSun;
flat in vec4 vGrid;
flat in vec3 vWall;
flat in vec3 vN;
flat in vec4 vBox;
out vec4 outColor;
const vec3 AMBER = vec3(1.0, 0.54, 0.21);
const vec3 ICE = vec3(0.19, 0.74, 1.0);

vec3 signColour(float seed){
  return seed < 0.34 ? vec3(0.96, 0.13, 0.046) : seed < 0.67 ? ICE : vec3(1.0, 0.59, 0.13);
}

// Closely spaced bays merge into ribbons at a distance. Solid banding lands
// on the same floor grid as the lit rooms, including around the cut corners.
vec3 facade(vec3 rd, vec3 light, vec3 air, float lamps){
  float seed = vBox.z, style = vBox.w;
  bool office = style == ${float(S.spire)} || style == ${float(S.pier)};
  bool apartment = style == ${float(S.apartment)};
  vec2 count = vGrid.xy, gap = vGrid.zw;
  vec2 st = vFace * count / vBox.xy;
  vec2 w = clamp(fwidth(st), 1e-3, 24.0);
  float glassX = stripe(st.x, w.x, gap.x), glassY = stripe(st.y, w.y, gap.y);
  float sharp = 1.0 - ss(0.45, 1.1, max(w.x, w.y));
  vec2 cell = floor(st);
  float room = mix(0.5, hash21(cell + seed * 59.0), sharp);
  float floorSeed = hash21(vec2(cell.y, seed * 35.0));
  float lit = ss(0.59, 0.70, floorSeed * 0.58 + hash21(floor(st * vec2(0.34, 1.0)) + seed * 41.0) * 0.42);
  float ndv = max(-dot(rd, vN), 0.0);
  float fres = 0.12 + 0.65 * pow(1.0 - ndv, 3.0);
  // Reflections of the opposite skyline, slightly skewed in each pane.
  float ridge = 0.36 + 0.32 * hash21(vec2(floor(vFace.x * 1.24), seed * 19.0));
  float sky = ss(ridge - 0.04, ridge + 0.05, rd.y + 0.13 * (room - 0.5));
  vec3 mirror = mix(light * 0.21, air * 0.45 + cityTone(uZen) * 0.82, sky);
  vec3 glass = vec3(0.025, 0.058, 0.078) * light + mirror * fres * vec3(0.54, 0.89, 1.12);
  glass *= 0.67 + 0.6 * room;
  vec3 body = stageSurface(vWall, 0.0) * light;
  if (office) {
    float edge = min(vFace.x, vBox.x - vFace.x);
    float rim = 1.0 - ss(0.045, 0.095, edge);
    float belt = 1.0 - stripe(st.y / 13.0, w.y / 13.0, 0.075);
    glass = mix(glass, air * vec3(0.10, 0.44, 0.78) * (0.65 + 0.3 * room), 0.58);
    // A dark neighbour is reflected as one silhouette across several bays.
    float reflection = sky * stripe(st.x * 0.25 - 0.035 * st.y, w.x * 0.25 + w.y * 0.035, 0.80);
    glass *= (0.74 + 0.26 * abs(vN.z)) * (0.82 + 0.31 * floorSeed - 0.25 * reflection);
    body *= 0.65 + 0.45 * abs(vN.z);
    glass += ICE * lamps * (0.024 + 0.26 * belt + 0.44 * rim);
    body += ICE * lamps * (0.045 + 0.32 * rim);
    // A trussed service floor and a band of silver just below the crown.
    float service = ss(0.88 + w.y, 0.88 - w.y, abs(st.y - count.y + 10.0));
    float truss = stripe((st.x + st.y * 1.32) / 2.0, (w.x + w.y * 1.32) / 2.0, 0.16);
    glass = mix(glass, body, service * (1.0 - truss));
    float crown = ss(count.y - 3.1, count.y - 2.9, st.y);
    glass += ICE * lamps * crown * 0.29;
    glassY = mix(glassY, 1.0, crown * 0.76);
  } else {
    // Shadow under the lintel and along one reveal.
    float recess = stripe(st.y + 0.09, w.y, gap.y + 0.06) * stripe(st.x - 0.04, w.x, gap.x + 0.08);
    glass *= 0.46 + 0.67 * recess;
    glass += light * vec3(0.07, 0.094, 0.1) * stripe(st.x * 2.0, w.x * 2.0, 0.86);
    float curtain = stripe(st.x - 0.26, w.x, 0.76);
    glass += light * 0.09 * curtain * ss(0.44, 0.85, room);
    float seam = stripe(st.y + 0.15, w.y, 0.065);
    body *= (0.54 + 0.46 * seam) * (0.83 + 0.19 * glassY + 0.13 * room);
    body += air * (0.03 + 0.09 * ss(0.0, 0.32, ndv)) * (1.0 - seam);
    if (apartment) {
      body *= 0.53 + 0.47 * ss(0.0, 0.7, fract(st.y));
      glass += air * vec3(0.12, 0.21, 0.28) * sky;
    }
  }
  vec3 glow = mix(AMBER, vec3(0.72, 0.91, 1.0), ss(0.54, 0.95, floorSeed) * (office ? 0.88 : 0.56));
  // Diffuse light on the lintel and a glancing highlight on the lower sill.
  vec2 sub = fract(st);
  float sill = ss(0.085 + w.y, 0.0, abs(sub.y - gap.y * 0.5)) * sharp;
  float shade = ss(0.0, 0.32, 1.0 - sub.y) * ss(0.0, 0.19, sub.x);
  float blinds = stripe(st.y + 0.14, w.y, 0.51);
  vec3 roomLight = glow * lamps * lamps * lit * (0.22 + 1.20 * room);
  glass += roomLight * (0.26 + blinds * 0.57 + sub.y * 0.30);
  glass *= mix(1.0, 0.38 + 0.62 * shade, sharp);
  body += (light * 0.16 + roomLight * 0.42) * sill;
  if (apartment) {
    float occlusion = 1.0 - ss(0.65, 1.05, sub.y);
    body *= 0.46 + 0.54 * occlusion;
    glass *= 0.58 + 0.42 * occlusion;
  }
  return mix(body, glass, glassX * glassY);
}

vec3 material(vec3 rd, vec3 light, vec3 air, float lamps){
  float seed = vBox.z, style = vBox.w;
  vec2 uv = vFace / vBox.xy;
  if (abs(vN.y) > 0.5) {
    if (style == ${float(S.foliage)}) discard;
    if (style == ${float(S.car)} || style == ${float(S.windscreen)}) {
      vec3 enamel = mix(vec3(0.072, 0.12, 0.15), vec3(0.59, 0.62, 0.69), seed);
      float edge = ss(0.54, 0.92, abs(vFace.x));
      return light * mix(enamel, SNOW, 0.5 * uWeatherEnv.y) * (1.05 - 0.52 * edge) + air * 0.16;
    }
    if (vN.y < 0.0) {
      if (style == ${float(S.lamp)}) return AMBER * (0.35 + 3.5 * lamps);
      float lip = abs(vFace.x);
      float lightStrip = ss(0.14, 0.025, abs(lip - 0.87));
      float warm = mix(0.035, 0.22, ss(1.6, 0.9, vWorld.y));
      return (light * 0.17 + AMBER * lamps * warm) * (0.33 + 0.8 * lip + lightStrip * 0.7);
    }
    float hold = drift(vWorld.xz * 4.0, 0.02);
    return mix(stageSurface(vec3(0.16, 0.17, 0.17), 0.0), snowTone(hold), lying(hold, 0.02)) * light;
  }
  if (style == ${float(S.foliage)}) {
    // A rounded crown, broken up by clumps of leaves. Vary the snow on
    // individual tips and catch the light from the pavement along the rim.
    vec2 q = vec2(vFace.x, 2.0 * uv.y - 1.0);
    vec2 p = q + seed * vec2(47.0, 23.0);
    float clump = vn(p * vec2(3.6, 4.5));
    float leaf = vn(p * vec2(12.0, 16.0));
    float tip = mix(0.5, hash21(floor(p * 35.0)), ss(0.9, 0.15, fwidth(q.y) * 12.0));
    float mass = 1.0 - dot(q, q) + 0.85 * (clump - 0.59) + 0.45 * (leaf - 0.57);
    if (mass + 0.21 * (tip - 0.5) < 0.0) discard;
    float rim = ss(0.65, 0.03, mass);
    float sunward = clamp(0.5 + dot(q, vec2(0.23, 0.42)) + (clump - 0.5) * 0.54, 0.0, 1.0);
    vec3 green = mix(vec3(0.025, 0.070, 0.054), vec3(0.16, 0.38, 0.18), sunward * sunward);
    float dust = lying(0.67 * sunward + 0.42 * leaf + 0.09 * tip - 0.26, 0.06);
    vec3 colour = mix(stageSurface(green, 0.0), SNOW, dust);
    colour *= light * (0.32 + 0.69 * leaf + 0.29 * tip);
    return colour + vec3(1.0, 0.65, 0.22) * lamps * rim * (0.012 + 0.12 * tip * leaf);
  }
  if (style == ${float(S.shop)}) {
    vec2 st = vFace * vec2(2.3 + seed * 1.6, 2.18), w = max(fwidth(st), vec2(0.001));
    float bay = floor(st.x / 2.0);
    float open = hash21(vec2(bay, seed * 17.0));
    float tint = hash21(vec2(bay + 0.31, seed * 51.0));
    float pane = stripe(st.x, w.x, 0.09);
    float edge = stripe(st.x / 2.0, w.x * 0.5, 0.12);
    // Recessed display behind sash and stone piers. Cool reflections share
    // the glass with warm shelving and narrow lights under the transom.
    vec2 back = st + vec2(rd.z * sign(vN.x) * 0.38, 0.085);
    float goods = hash21(floor(back * vec2(5.0, 4.0)) + seed);
    float shelf = stripe(back.y * 4.0, w.y * 4.0, 0.14);
    float reveal = ss(0.03, 0.21, 0.5 - abs(fract(st.x / 2.0) - 0.5));
    vec3 inside = mix(AMBER, vec3(0.69, 0.88, 1.0), tint * tint * tint);
    inside *= (0.2 + 0.75 * lamps) * (0.14 + goods * goods * shelf) * (0.23 + 0.77 * reveal);
    inside *= ss(0.02, 0.27, uv.y) * (0.12 + 0.88 * ss(0.31, 0.74, open));
    inside += air * (0.06 + 0.33 * uv.y) + ICE * lamps * goods * 0.04;
    float trim = stripe(st.y * 2.0, w.y * 2.0, 0.065);
    vec3 stone = light * (0.22 + 0.1 * tint) * (0.34 + 0.66 * trim);
    vec3 col = mix(stone, mix(air * 0.12, inside, pane * trim), edge);
    float glow = lamps * (0.31 + 0.69 * open);
    float band = ss(0.44, 0.47, uv.y) * ss(0.62, 0.60, uv.y);
    vec3 neon = signColour(tint);
    float stripeLight = ss(0.018, 0.003, abs(uv.y - 0.448));
    float slats = stripe(st.x * 9.0, w.x * 9.0, 0.57);
    vec3 fascia = neon * (0.16 + glow) * (0.34 + 0.41 * slats * ss(0.08, 0.04, abs(uv.y - 0.54)));
    col = mix(col, fascia, edge * band);
    col += edge * glow * (neon * (0.15 * exp(-14.0 * abs(uv.y - 0.51))) + AMBER * stripeLight);
    return col * (0.3 + 0.7 * ss(0.0, 0.095, uv.y)) * ss(1.04, 0.72, uv.y);
  }
  if (style == ${float(S.balcony)}) {
    float rail = stripe(vFace.x * 64.0, max(0.001, fwidth(vFace.x) * 64.0), 0.21);
    float slit = ss(0.34, 0.41, uv.y) * ss(0.98, 0.90, uv.y);
    vec3 ceramic = stageSurface(vec3(0.53, 0.55, 0.53), 0.0) * light + vec3(0.025, 0.046, 0.068) * lamps;
    ceramic *= 0.5 + 0.43 * ss(0.0, 0.41, uv.y) + 0.32 * ss(0.90, 1.0, uv.y);
    ceramic += light * uWeatherEnv.y * ss(0.91, 0.98, uv.y) * 0.36;
    return mix(ceramic, light * 0.05 + air * 0.04, slit * (0.53 + 0.47 * rail));
  }
  if (style == ${float(S.sign)}) {
    vec2 q = abs(uv - 0.5), w = max(fwidth(uv), vec2(0.001));
    float rim = max(q.x * 0.89, q.y);
    float bars = stripe(uv.y * 6.0, w.y * 6.0, 0.44);
    float lines = stripe((uv.x + uv.y * 2.0) * 2.0, (w.x + w.y * 2.0) * 2.0, 0.39);
    float emblem = ss(0.31, 0.23, q.x) * ss(0.4, 0.34, q.y) * bars * lines;
    vec3 ink = mix(signColour(seed), vec3(1.0, 0.95, 0.81), emblem);
    ink *= (0.61 + 1.59 * lamps) * (1.12 - rim);
    return mix(light * 0.11, ink, ss(0.46, 0.39, rim));
  }
  if (style == ${float(S.metal)}) {
    float glint = ss(0.23, 0.04, abs(uv.x - 0.32));
    return light * (0.041 + 0.095 * glint) + AMBER * glint * lamps * 0.064 * ss(0.37, 0.59, vWorld.y);
  }
  if (style == ${float(S.windscreen)}) {
    float pillar = stripe(uv.x * 2.0, max(fwidth(uv.x) * 2.0, 0.001), 0.09);
    float glass = mix(pillar, 1.0, abs(vN.z)) * ss(0.92, 0.76, uv.y);
    vec3 mirror = air * (0.06 + uv.y * 0.27 + 0.14 * ss(0.54, 0.61, uv.x - uv.y * 0.11));
    return mix(light * seed * 0.64, mirror, glass);
  }
  if (style == ${float(S.car)}) {
    float edge = abs(uv.x - 0.5);
    float grille = ss(0.28, 0.23, edge) * ss(0.25, 0.18, abs(uv.y - 0.46)) * abs(vN.z);
    float beam = ss(0.24, 0.30, edge) * ss(0.15, 0.08, abs(uv.y - 0.68));
    vec3 body = light * mix(vec3(0.056, 0.10, 0.13), vec3(0.6, 0.64, 0.68), seed) * ss(0.0, 0.6, uv.y);
    vec3 trim = air * 0.11 + light * ss(0.09, 0.02, abs(uv.y - 0.3)) * 0.28;
    body *= 0.7 + 0.38 * ss(0.50, 0.84, uv.y);
    return mix(body, trim, grille) + beam * (air + AMBER * lamps) * abs(vN.z);
  }
  if (style == ${float(S.lamp)}) {
    float strip = ss(0.55, 0.21, uv.y) * ss(0.51, 0.36, abs(uv.x - 0.5));
    return mix(light * 0.085, vec3(1.0, 0.81, 0.52) * (0.5 + 2.7 * lamps), strip);
  }
  return facade(rd, light, air, lamps);
}
void main(){
  vec3 rel = vWorld - cityEye();
  float dist = length(rel), lamps = vFill.a;
  vec3 rd = rel / dist, air = vAir;
  float open = ss(-0.8, 8.5, vWorld.y);
  vec3 light = vFill.rgb * (0.68 + 0.71 * open) + vSun * ss(2.2, 6.2, vWorld.y);
  light += vec3(0.087, 0.16, 0.27) * lamps;
  light += air * (0.18 + 0.19 * open) * (0.65 + 0.35 * vN.x);
  // Cool shade at street level and a warm wash from the shop windows.
  float bounce = lamps * lamps * ss(1.45, 0.0, vWorld.y);
  light += AMBER * bounce * (0.29 + 0.17 * abs(vN.x));
  vec3 col = material(rd, light, air, lamps);
  air += vec3(0.16, 0.105, 0.073) * bounce;
  outColor = finish(cityAir(col, air, dist, vWorld.y));
}
`;

export const CITY_BRIDGE_VERT = GL3_COMMON_HEADER + CITY_CAM_GLSL + `
layout(location = 0) in vec4 aRing;
layout(location = 1) in vec3 aNorm;
layout(location = 2) in vec4 aInstPos;
out vec3 vWorld;
out vec3 vNorm;
out vec2 vArc;
void main(){
  vWorld = aInstPos.xyz + aRing.xyz;
  vNorm = aNorm;
  vArc = vec2(aRing.x, aRing.w);
  gl_Position = cityProject(vWorld);
}
`;

export const CITY_BRIDGE_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + STAGE_WEATHER_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
in vec3 vWorld;
in vec3 vNorm;
in vec2 vArc;
out vec4 outColor;
void main(){
  vec3 normal = normalize(vNorm), air = cityHaze(), rel = vWorld - cityEye();
  vec2 st = vArc * vec2(3.2, 23.0);
  vec2 w = max(fwidth(st), vec2(0.001));
  float ribs = stripe(st.x, w.x, 0.21), panes = stripe(st.y, w.y, 0.084);
  float lamps = cityLamps(), up = ss(-0.95, 0.21, normal.y);
  vec3 light = cityAmbient() * (0.36 + 1.46 * up) + cityKey() * max(dot(normal, uKeyDir), 0.0);
  float hold = normal.y * drift(vWorld.xz, 0.04);
  vec3 frame = mix(stageSurface(vec3(0.49, 0.62, 0.67), 0.0), SNOW, lying(hold, 0.04)) * light;
  vec3 glass = air * vec3(0.14, 0.40, 0.62) * (0.28 + up);
  float band = exp(-5.0 * abs(normal.y + 0.32));
  glass += vec3(1.0, 0.62, 0.24) * lamps * band * (0.35 + 0.68 * hash21(floor(st)));
  vec3 col = mix(frame, glass, ribs * panes);
  col *= 0.67 + 0.42 * up;
  col += vec3(0.15, 0.66, 1.0) * lamps * (0.11 + 0.76 * (1.0 - ribs)) * (0.44 + up);
  outColor = finish(cityAir(col, air, length(rel), vWorld.y));
}
`;

/** Small additive halos around the actual fixtures, on the same depth buffer. */
export const CITY_LIGHT_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec2 aQuad;
layout(location = 1) in vec4 aInstPos;
layout(location = 2) in vec4 aInstVar;
out vec2 vUv;
flat out vec3 vCol;
void main(){
  float lamps = cityLamps();
  float pulse = ss(0.5, 0.95, cos(uTime * 2.5 + aInstVar.y * 6.28));
  vCol = aInstVar.x > 0.5 ? vec3(1.0, 0.09, 0.04) * pulse : vec3(1.0, 0.66, 0.34);
  vCol *= lamps * lamps;
  vUv = aQuad;
  gl_Position = cityProject(aInstPos.xyz);
  gl_Position.xy += aQuad * aInstPos.w * 2.0 * cityLens().x * uWin.y * uDpr / uRes;
}
`;

export const CITY_LIGHT_FRAG = GL3_COMMON_HEADER + `
in vec2 vUv;
flat in vec3 vCol;
out vec4 outColor;
void main(){
  float r2 = dot(vUv, vUv);
  float shape = exp(-r2 * 72.0) + 0.27 * exp(-r2 * 4.0) * max(0.0, 1.0 - r2);
  outColor = vec4(vCol * shape, 1.0);
}
`;
