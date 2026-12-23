import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, STAGE_WEATHER_UNIFORMS, STAGE_WEATHER_HELPERS } from "./sky-adapter.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";
import { focalLength, horizon } from "./window-geometry.ts";
import { CITY_AVENUE, CITY_CAMERA, CITY_DOME, CITY_SHORE, CITY_STREETS } from "./geometry-city.ts";
import type { Frame } from "./renderer.ts";

const float = (n: number) => Number.isInteger(n) ? `${n}.0` : String(n);

/** The hovering eye looks down with a real pitch, so towers splay outwards instead of standing parallel. */
export const CITY_CAM_GLSL = `
const vec2 CITY_CLIP = vec2(${float(CITY_CAMERA.near)}, ${float(CITY_CAMERA.far)});
vec3 cityEye(){ return vec3(0.0, ${float(CITY_CAMERA.eye)} + ${float(CITY_CAMERA.climb)} * uWin.w, 0.0); }
// Lens centre, then sine and cosine of the pitch. The horizon keeps its place in a frame of any shape.
vec3 cityLens(){
  float tall = uRes.y / uDpr / uWin.y;
  return vec3(0.5 * tall - HOR, normalize(vec2((${float(CITY_CAMERA.gaze)} + ${float(CITY_CAMERA.lift)} * uWin.w) * tall, F)));
}
vec4 cityProject(vec3 p){
  vec3 v = p - cityEye(), lens = cityLens();
  return projectWin(vec3(v.x, lens.z * v.y + lens.y * v.z, lens.z * v.z - lens.y * v.y), vec3(0.0), lens.x, CITY_CLIP.x, CITY_CLIP.y);
}
vec3 cityRay(vec2 q){
  vec3 lens = cityLens(); float y = q.y - lens.x;
  return normalize(vec3(q.x, y * lens.z - F * lens.y, y * lens.y + F * lens.z));
}
float avenueX(float z){ return ${float(CITY_AVENUE.x)} + ${float(CITY_AVENUE.lean)} * z + ${float(CITY_AVENUE.sway)} * sin(${float(CITY_AVENUE.rate)} * z + ${float(CITY_AVENUE.phase)}); }
`;

/** Rain and snow use the stage's shifted lens: the same eye, with the horizon in the same place. */
export function cityPrecipView(frame: Frame): { camera: [number, number, number]; lens: [number, number, number] } {
  const elev = frame.win[3], tall = frame.h / frame.dpr / frame.win[1];
  return {
    camera: [0, CITY_CAMERA.eye + CITY_CAMERA.climb * elev, 0],
    lens: [(0.5 + CITY_CAMERA.gaze + CITY_CAMERA.lift * elev) * tall - horizon, CITY_CAMERA.near, CITY_CAMERA.far],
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
  return c + vec3(0.034, 0.048, 0.046) * uMisc.y * (1.0 - cityLow());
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
  float k = dist * 0.0086 * (1.0 + 0.36 * uAtmosphereExt.y + 1.6 * uAtmosphereExt.x) * mix(1.12, 0.84, ss(0.0, 30.0, y));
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

/** Sky, harbour and streets. Drawn last at the far depth, so only pixels no tower covers are shaded. */
export const CITY_BASE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
out vec4 outColor;
const float SHORE = ${float(CITY_SHORE)};
const vec3 LAMP = vec3(1.0, 0.56, 0.20);
vec3 citySky(vec3 rd, vec3 haze){
  vec3 sky = sampleStageSkyLinear(vec3(rd.x, max(rd.y, 0.002), rd.z));
  // The mist bank the skyline stands in: thick at the waterline, gone above the towers.
  float bank = exp(-max(rd.y, 0.0) * mix(9.0, 6.0, uAtmosphereExt.y)), blue = cityBlue();
  sky = mix(sky, cityTone(sky), 0.7 * bank);
  sky = mix(sky, dot(sky, LUMA) * mix(vec3(1.10, 1.0, 0.86), vec3(0.74, 1.10, 1.34), blue), cityLow() * mix(0.35, 0.88, blue));
  return mix(sky, haze, 0.90 * bank * bank + 0.10 * bank);
}
float crossStreet(float b){
  float d = 1e3;
${CITY_STREETS.map(b => `  d = min(d, abs(b - ${float(+b.toFixed(2))}));`).join("\n")}
  return d;
}
void main(){
  vec3 rd = cityRay(viewQ()), ro = cityEye(), sun = stageSunDir(), haze = cityHaze(rd.xz, sun.xz);
  float night = uMisc.y, lamps = cityLamps(), low = cityLow();
  // Light pooled over the roofs, and the sun's own warmth in the mist.
  haze += LAMP * 0.05 * lamps * night + uGlow * low * (1.0 - cityBlue()) * 0.16 * pow(max(dot(rd, sun), 0.0), 6.0);
  vec3 col;
  if (rd.y >= 0.0) {
    col = citySky(rd, haze);
    float az = rd.x / rd.z;
    // The far shore: a low peninsula that thins out to open water.
    float land = 0.050 * (fbm3(vec2(az * 6.5 + 1.7, 8.1)) - 0.40);
    col = mix(col, haze * vec3(0.60, 0.72, 0.75), 0.60 * ss(land + 0.0016, land - 0.0016, rd.y));
  } else {
    float t = ro.y / max(-rd.y, 1e-4);
    vec3 p = ro + rd * t;
    float px = pxWorld(t);
    float shore = SHORE - ${float(CITY_AVENUE.lean)} * p.x + 2.5 * sin(p.x * 0.07) + 1.5 * sin(p.x * 0.19 + 1.0);
    if (p.z > shore) {
      float fade = 1.0 / (1.0 + 40.0 * px * px / max(-rd.y, 0.02));
      vec2 ripple = (vec2(vn(p.xz * vec2(0.9, 2.2) + uTime * vec2(0.10, 0.22)), vn(p.xz * vec2(1.3, 3.1) - uTime * vec2(0.16, 0.12))) - 0.5) * fade;
      vec3 r = normalize(vec3(rd.x + 0.05 * ripple.x, -rd.y + 0.10 * abs(ripple.y) + 0.02, rd.z));
      float fres = 0.08 + 0.88 * pow(1.0 - max(-rd.y, 0.0), 5.0);
      col = mix(cityAmbient() * vec3(0.10, 0.22, 0.23), citySky(vec3(r.x, 0.55 * r.y, r.z), haze) * vec3(0.94, 1.02, 1.02), min(fres + 0.42, 1.0));
      // Wind lanes and a wake or two keep the sheet from reading as more mist.
      col *= 0.80 + 0.34 * vn(vec2(p.x * 0.018 + 3.0, p.z * 0.085)) + 0.10 * (ripple.x + ripple.y);
      // Broad glitter under a low sun, and quay lights drawn out on night water.
      float path = pow(max(dot(r, sun), 0.0), 60.0);
      col += uSunCol * path * 0.5 * (0.5 + ripple.x + ripple.y);
      col += LAMP * max(night, 0.6 * low) * 0.34 * ss(30.0, 0.0, p.z - shore) * ss(0.45, 0.95, vn(vec2(p.x * 0.42, 3.0 + p.z * 0.02)));
      outColor = finish(mix(cityAir(col, haze, 0.42 * t, 0.0), haze, ss(260.0, 1500.0, t)));
      return;
    } else {
      float a = p.x - avenueX(p.z), b = p.z + ${float(CITY_AVENUE.lean)} * a;
      a = p.x - avenueX(b);
      float way = abs(a), cross = crossStreet(b), snow = uWeatherEnv.y, wet = uWeatherEnv.x * (1.0 - snow), bank = 0.0;
      float inAvenue = 1.0 - ss(${float(CITY_AVENUE.half - 0.1)}, ${float(CITY_AVENUE.half + 0.3)}, way);
      float grime = fbm3(p.xz * 0.9);
      vec3 road = stageSurface(vec3(0.088, 0.098, 0.100) * (0.7 + 0.6 * grime), 0.0);
      // Dashed lanes, a double centre line and zebra crossings, each filtered to its own pixels.
      float lane = 1.0 - stripe(a / 0.58 + 0.5, px / 0.58, 0.10);
      float dash = stripe(b / 0.9, px / 0.9 * 1.6, 0.55);
      float paint = lane * mix(dash, 1.0, step(way, 0.2)) * inAvenue * step(way, 1.5) * ss(0.9, 1.1, cross);
      float zebra = stripe(a / 0.24, px / 0.24, 0.5) * inAvenue * ss(0.98, 1.06, cross) * ss(1.36, 1.28, cross);
      road = mix(road, vec3(0.42, 0.46, 0.45), (0.32 * paint + 0.40 * zebra) * (1.0 - 0.30 * snow));
      if (snow > 0.01) {
        // Ploughed: wheels keep two dark wet strips in every lane, slush greys the rest, and the blade leaves banks at the kerbs.
        bool avenue = way < ${float(CITY_AVENUE.half + 0.1)};
        // Seen this flat, a pixel covers more street away from the eye than across it.
        float pxDeep = px / max(-rd.y, 0.10), u = avenue ? a : cross, v = avenue ? b : a, pxU = avenue ? px : pxDeep;
        float wheel = stripe(u / 0.29, pxU / 0.29, 0.44) * (avenue ? 1.0 : ss(1.0, 0.9, cross));
        float slush = ss(0.28, 0.80, mix(0.5, vn(vec2(u * 3.4, v * 0.55)), ss(0.30, 0.10, pxU)) + 0.35 * (grime - 0.4)) * (1.0 - 0.82 * wheel);
        road = mix(road, vec3(0.20, 0.225, 0.235), 0.62 * snow * slush * (1.0 - 0.6 * zebra));
        float ragged = mix(0.5, vn(vec2(v * 1.9, 5.0)), ss(0.50, 0.18, avenue ? pxDeep : px)), size = 0.07 + 0.17 * ragged * snow, width = size + 0.7 * pxU;
        float kerbside = avenue ? (way - ${float(CITY_AVENUE.half + 0.02)}) / width : (cross - 0.96) / width;
        bank = exp(-kerbside * kerbside) * size / width * (avenue ? ss(0.95, 1.25, cross) : ss(${float(CITY_AVENUE.half + 0.1)}, ${float(CITY_AVENUE.half + 0.5)}, way)) * ss(0.12, 0.35, ragged + 0.3 * snow) * ss(0.01, 0.3, snow);
        if (!avenue && cross > 1.0) bank = max(bank, 0.55 * lying(drift(p.xz, pxDeep), pxDeep));
        road = mix(road, SNOW * (0.56 + 0.70 * grime), 0.90 * bank);
        wet = max(wet, 0.50 * snow * (0.35 + 0.65 * wheel) * (1.0 - bank));
      }
      float open = mix(0.42, 0.62, inAvenue) + 0.4 * ss(100.0, SHORE, p.z);
      col = road * (cityAmbient() * open + cityKey() * 0.10 * (1.0 - low));
      // Shop fronts and street lamps: warm spill that beads along the kerbs and pools at the junctions.
      float bead = 0.5 + 0.5 * sin(b * 2.4 + 1.7 * sin(b * 0.31));
      float kerb = exp(-2.2 * abs(way - ${float(CITY_AVENUE.half)})) * mix(0.35 + 0.9 * bead * bead, 0.65, ss(0.35, 1.2, px * 2.4));
      float pool = vn(vec2(b * 0.55, 4.0 + 0.3 * a));
      float spill = inAvenue * (0.10 + 0.26 * pool) + 0.44 * kerb + 0.40 * exp(-1.1 * cross) * (0.3 + 1.1 * vn(vec2(a * 0.5, 7.0)));
      col += LAMP * spill * lamps * lamps * (0.08 + 0.24 * lamps) * (0.65 + 0.7 * grime + 0.8 * bank);
      // Pools from paired street lights bring the markings out below the eye.
      float near = ss(33.0, 10.0, b) * lamps * lamps;
      col += near * vec3(0.12, 0.14, 0.15) * (0.14 + 0.45 * paint + 0.52 * zebra) * (0.55 + pool);
      float along = mod(b + 0.8 * sign(a) + 1.5, 3.0) - 1.5;
      vec2 toLamp = vec2(way - ${float(CITY_AVENUE.half - 0.05)}, along);
      float radius = dot(toLamp, toLamp);
      col += near * LAMP * ss(0.78, 1.12, cross) * (0.10 / (0.13 + radius * 5.0) + 1.3 * exp(-240.0 * radius));
      // Wet asphalt mirrors the strip of sky and smears every lamp towards the eye.
      float sheen = wet * (0.30 + 0.70 * ss(0.25, 0.75, grime));
      col = mix(col, haze * 0.80, sheen * (0.14 + 0.6 * pow(1.0 + rd.y, 3.0)));
      float smear = vn(vec2(a * 2.3 + 0.8 * grime, b * 0.42)) * (0.35 + 0.65 * vn(vec2(a * 0.7 + 9.0, b * 0.9)));
      col += LAMP * sheen * lamps * (inAvenue * 0.75 * smear * smear + 0.16 * kerb);
    }
    col = cityAir(col, haze, t, 0.0);
  }
  outColor = finish(col);
}
`;

export const CITY_BLDG_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec4 aCorner;  // corner x, height share, corner z, axis the chamfer cuts along
layout(location = 1) in vec3 aNorm;
layout(location = 2) in vec4 aInstPos;   // x, base y, z, height
layout(location = 3) in vec4 aInstDims;  // width, depth, seed, style
layout(location = 4) in vec4 aInstForm;  // yaw, chamfer, roof slant, mean height around it
layout(location = 5) in vec4 aInstPlant; // rooftop plant: centre and half size in the roof's frame
layout(location = 6) in vec4 aInstShade; // largest neighbour towards the sun: x, z, half width, height
out vec3 vWorld;
out vec4 vFace;        // along the wall, up the wall, roof-frame x and z
flat out vec3 vN;
// Slots cost more here than arithmetic does, so walls and roofs share theirs.
flat out vec4 vBox;    // walls: window pattern level along and up, half length; roofs: half width, half depth, chamfer; base y
flat out vec4 vGrid;   // walls: bay width, floor height, pier share, spandrel share; roofs: rooftop plant
flat out vec4 vInfo;   // seed, style, canopy, share of rooms lit
flat out vec4 vShade;
flat out vec4 vWall;   // albedo; walls: gloss, roofs: yaw
// The whole block lies past the left or right edge of the frame. A narrow rail shows a third of the
// layout, so this is worth testing before any of the shading set-up below.
bool offstage(){
  vec3 v = aInstPos.xyz - cityEye(), lens = cityLens();
  float foot = lens.z * v.z - lens.y * v.y, side = uProjection.x * v.x, reach = 0.75 * (aInstDims.x + aInstDims.y) * (uProjection.x + 1.0);
  vec2 w = vec2(foot, foot - lens.y * (aInstPos.w + abs(aInstForm.z))), cx = side + uProjection.z * w;
  vec2 right = cx - w, left = -cx - w;
  return min(right.x, right.y) > reach || min(left.x, left.y) > reach;
}
void main(){
  gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
  if (offstage()) return;
  vec2 halfSize = 0.5 * aInstDims.xy;
  float cut = aInstForm.y, seed = aInstDims.z, style = floor(aInstDims.w + 0.5);
  vec2 local = aCorner.xz * (halfSize - cut * vec2(1.0 - aCorner.w, aCorner.w));
  float h = aInstPos.w, y = aCorner.y * (h + aInstForm.z * local.y / halfSize.y);
  float s = sin(aInstForm.x), c = cos(aInstForm.x);
  vWorld = vec3(aInstPos.x + local.x * c + local.y * s, aInstPos.y + y, aInstPos.z - local.x * s + local.y * c);
  vN = vec3(aNorm.x * c + aNorm.z * s, aNorm.y, aNorm.z * c - aNorm.x * s);
  if (aNorm.y < 0.5 && dot(vWorld - cityEye(), vN) > 0.0) return;
  // Walls are measured from their own centre line, so bays always meet the corners evenly.
  vec2 right = vec2(-aNorm.z, aNorm.x), centre = sign(aNorm.xz) * (halfSize - 0.5 * cut);
  float reach = abs(aNorm.x * aNorm.z) > 0.1 ? 0.7071 * cut : abs(dot(halfSize, right)) - cut;
  vFace = vec4(dot(local - centre, right), y, local);
  vShade = aInstShade;

  float tint = fract(seed * 13.7), kind = fract(seed * 71.3);
  vec4 grid = vec4(0.30, 0.36, 0.10, 0.30);
  vec4 wall = vec4(mix(vec3(0.030, 0.046, 0.050), vec3(0.060, 0.080, 0.084), tint), 0.85);
  if (style > 0.5) { grid = vec4(0.36, 0.38, 0.46, 0.20); wall = vec4(mix(vec3(0.27, 0.31, 0.31), vec3(0.42, 0.44, 0.42), tint), 0.0); }
  if (style > 1.5) { grid = vec4(0.46, 0.37, 0.07, 0.50); wall = vec4(mix(vec3(0.075, 0.095, 0.098), vec3(0.24, 0.27, 0.27), tint * tint), 0.12); }
  if (style > 2.5) { grid = vec4(0.40, 0.42, 0.46, 0.44); wall = vec4(mix(vec3(0.15, 0.17, 0.17), vec3(0.36, 0.34, 0.30), tint), 0.0); }
  if (style > 3.5) wall = vec4(mix(vec3(0.13, 0.15, 0.155), vec3(0.32, 0.34, 0.335), tint), 0.0);
  if (style > 4.5) wall = vec4(0.13, 0.145, 0.145, 0.0);
  if (style > 5.5) wall = vec4(0.30, 0.32, 0.33, 0.0);
  if (style > 6.5) wall = vec4(mix(vec3(0.15, 0.174, 0.178), vec3(0.34, 0.37, 0.37), tint), 0.0);
  if (style > 7.5) { grid = vec4(0.62, 0.60, 0.12, 0.30); wall = vec4(0.10, 0.115, 0.118, 0.3); }
  grid.xy *= 0.88 + 0.26 * kind;
  grid.x = 2.0 * reach / max(1.0, floor(2.0 * reach / grid.x + 0.5));
  grid.y = h / max(1.0, floor(h / grid.y + 0.5));

  // Offices empty floor by floor: some towers glow, others are nearly dark.
  // Masonry blocks stay calm beside the glass ones.
  float busy = mix(0.12, 0.56, fract(seed * 37.9)) * (style > 7.5 ? 1.5 : style > 2.5 ? 0.62 : style > 0.5 && style < 1.5 ? 0.38 : 1.0);
  vInfo = vec4(seed, style, aInstForm.w, busy * mix(0.45, 1.0, cityLamps()));
  // Pattern level per wall: once a window is smaller than a pixel, groups of windows switch together.
  vec3 mid = vec3(aInstPos.x, aInstPos.y + 0.6 * h, aInstPos.z) - cityEye();
  float far = length(mid), facing = max(abs(dot(mid, vN)) / far, 0.08), px = far / (F * uWin.y * uDpr);
  vec2 level = max(vec2(0.0), log2(px * vec2(1.1 / facing, 1.5) / grid.xy));
  bool roof = aNorm.y > 0.5;
  vBox = vec4(roof ? vec3(halfSize, cut) : vec3(level, reach), aInstPos.y);
  vGrid = roof ? aInstPlant : grid;
  vWall = vec4(wall.rgb, roof ? aInstForm.x : wall.a);
  gl_Position = cityProject(vWorld);
}
`;

export const CITY_BLDG_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + STAGE_WEATHER_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
in vec3 vWorld;
in vec4 vFace;
flat in vec3 vN;
flat in vec4 vBox;
flat in vec4 vGrid;
flat in vec4 vInfo;
flat in vec4 vShade;
flat in vec4 vWall;
out vec4 outColor;
vec3 ambient, air;  // sky light and mist for this frame, set once in main
float lamps;

// Shadow of one upright box along the light: where the ray to the sun crosses it below its top.
float boxShadow(vec2 from, float y, vec2 dir, float rise, vec4 box, float top, float soft){
  vec2 inv = 1.0 / (dir + vec2(1e-4)), n = (box.xy - from) * inv, k = abs(inv) * box.zw;
  float enter = max(n.x - k.x, n.y - k.y), leave = min(n.x + k.x, n.y + k.y);
  return ss(0.0, soft, leave - max(enter, 0.0)) * ss(0.0, soft, top - y - rise * max(enter, 0.0));
}
// Direct light: the one big neighbour casts its real outline, the rest of the block a soft line.
float sunlight(vec3 p){
  float clear = vInfo.z - 6.5 * uKeyDir.y / length(uKeyDir.xz) + 1.6 * (fract(vInfo.x * 5.3) - 0.5);
  float open = ss(clear - 1.6, clear + 1.6, p.y);
  return open * (1.0 - 0.94 * boxShadow(p.xz, p.y, uKeyDir.xz, uKeyDir.y, vShade.xyzz, vShade.w, 0.35));
}
// Whether a run of windows is lit, at one pattern level. Whole floors switch, broken into tenancies.
float tenancy(vec2 cell, vec2 level){
  vec2 step2 = exp2(level);
  float row = floor(cell.y / step2.y);
  float rowHash = hash21(vec2(row + 0.37, vInfo.x * 91.0 + 7.0 * level.y));
  float run = (3.0 + floor(6.0 * fract(rowHash * 7.9))) * step2.x;
  float part = floor((cell.x + floor(rowHash * 23.0)) / run);
  float roll = hash21(vec2(part * 1.31 + row * 0.173, vInfo.x * 53.0 + vN.x * 3.1 + row * 0.71));
  return step(roll, vInfo.w * (0.25 + 1.9 * rowHash * rowHash));
}
float edgeDistance(vec2 p){
  vec2 q = vBox.xy - abs(p);
  return min(min(q.x, q.y), (q.x + q.y - vBox.z) * 0.7071);
}

vec3 wallColour(vec3 rd, float dist, float sun, float open){
  vec3 n = vN;
  float style = vInfo.y, ndv = max(-dot(rd, n), 0.0), ndl = max(dot(n, uKeyDir), 0.0);
  vec3 light = ambient * open + cityKey() * ndl * sun;
  vec2 st = vec2((vFace.x + vBox.z) / vGrid.x, vFace.y / vGrid.y);
  vec2 w = clamp(fwidth(st), 1e-3, 24.0);
  if (style > 3.5 && style < 7.5) {
    // Plant rooms, coolers and masts: louvres, nothing behind them.
    float slat = style < 4.5 ? stripe(vFace.y / 0.11, clamp(fwidth(vFace.y) / 0.11, 1e-3, 24.0), 0.45) : 0.6;
    return stageSurface(vWall.rgb, 0.0) * mix(0.55, 1.12, slat) * light;
  }
  float glassX = stripe(st.x, w.x, vGrid.z), glassY = stripe(st.y, w.y, vGrid.w);
  // Solid crown under the roof line and a dark joint where a setback begins.
  float lid = ss(0.0, max(0.10, dist * 0.004), vFace.y - 0.0) ;
  float pane = glassX * glassY * lid;
  vec2 cell = floor(st), in2 = fract(st);
  float sharp = 1.0 - ss(0.45, 1.1, max(w.x, w.y));
  float room = hash21(cell + vec2(vInfo.x * 43.0, vN.x * 17.0));

  // Glass: every pane hangs a little out of true, so what it mirrors breaks up from pane to pane.
  vec3 along = vec3(-n.z, 0.0, n.x);
  vec2 tilt = (vec2(room, fract(room * 57.3)) - 0.5) * 0.055 * sharp;
  vec3 r = reflect(rd, normalize(n + along * tilt.x + vec3(0.0, tilt.y, 0.0)));
  float across = max(dot(r, n), 0.08), gap = 7.0 + 3.0 * fract(vInfo.x * 3.7);
  vec3 hit = vWorld + r * (gap / across);
  float lane = dot(hit, along) / 4.6 + vInfo.x * 31.0;
  float ridge = vInfo.z * (0.55 + 1.0 * hash21(vec2(floor(lane), vInfo.x * 11.0)));
  float sky = ss(-0.4, 0.4, (hit.y - ridge) / (0.35 + 0.02 * dist));
  vec3 above = mix(air, cityTone(uZen) * 1.4 + air * 0.35, ss(-0.05, 0.6, r.y));
  vec3 town = (ambient * vec3(0.20, 0.27, 0.28) + cityKey() * vec3(0.018, 0.028, 0.030) * (1.0 - cityLow())) * (0.6 + 0.8 * fract(floor(lane) * 0.37)) + air * 0.07;
  town += vec3(1.0, 0.50, 0.17) * lamps * 0.10 * stripe(hit.y / 0.42, 0.4 + dist * 0.02, 0.5) * step(0.45, hash21(vec2(floor(lane * 2.0), floor(hit.y * 0.7))));
  vec3 mirror = mix(town, above, sky) * vec3(0.74, 1.0, 1.05);
  float fres = 0.13 + 0.80 * pow(1.0 - ndv, 4.0);
  float glint = pow(max(dot(r, uKeyDir), 0.0), 48.0) * sun;
  // Low sun rakes along the canyon and gilds every wall that is turned towards it.
  vec2 way = normalize(uKeyDir.xz + vec2(1e-4));
  float graze = cityLow() * sun * ss(0.0, 0.30, ndl) * (0.35 + 0.65 * pow(max(dot(normalize(rd.xz), way), 0.0), 3.0));
  vec3 gloss = mirror * fres + cityKey() * (glint * 0.55 + graze * 0.085);

  vec3 body = stageSurface(vWall.rgb, 0.0) * light * (1.0 - 0.25 * uWeatherEnv.x) + gloss * vWall.a * 0.75;
  vec3 glass = vec3(0.018, 0.034, 0.038) * light + gloss;

  // Rooms: the ceiling lights catch the back wall, and the floor in front of it falls darker.
  vec2 level = floor(vBox.xy), blend = fract(vBox.xy);
  float lit = tenancy(cell, level);
  if (max(blend.x, blend.y) > 0.01 && max(vBox.x, vBox.y) > 0.0) lit = mix(lit, tenancy(cell, level + ceil(blend)), max(blend.x, blend.y));
  float mood = fract(room * 29.7), vacancy = mix(0.78, step(0.14, fract(room * 13.1)) * (0.28 + 1.25 * mood * mood), sharp);
  float depth = clamp(-rd.y / max(ndv, 0.05) * 0.9, 0.0, 0.85);
  float inside = mix(0.80, mix(0.42, 1.12, ss(depth - 0.12, depth + 0.12, in2.y)), 1.0 - ss(0.12, 0.40, w.y));
  float hue = hash21(vec2(floor(cell.y / 3.0), vInfo.x * 19.0));
  vec3 amber = mix(vec3(1.0, 0.45, 0.13), vec3(1.0, 0.72, 0.40), hue * hue);
  // Whole floors dim together: cleaners, night shifts, half-drawn blinds.
  float floorMood = hash21(vec2(floor(cell.y / exp2(level.y)) * 1.7, vInfo.x * 29.0));
  float gain = lamps * (0.55 + 0.75 * lamps) * (style > 7.5 ? 1.4 : mix(0.55, 1.30, floorMood));
  body += amber * lit * gain * 0.055;
  vec3 col = mix(body, glass * (1.0 - 0.6 * lit * lamps) + amber * lit * vacancy * inside * gain, pane);
  // Lobbies and shops light the pavement and the lowest floors.
  float street = exp(-1.3 * vWorld.y) * (0.5 + 0.8 * hash21(vec2(floor(vFace.x * 0.8), vInfo.x * 7.0)));
  return col + vec3(1.0, 0.50, 0.17) * street * lamps * lamps * 0.32;
}

vec3 roofColour(vec3 rd, float dist, float sun, float open){
  float style = vInfo.y, seed = vInfo.x;
  vec2 p = vFace.zw;
  float px = dist / (F * uWin.y * uDpr) / max(-rd.y, 0.12);
  // Tar, gravel and grimy coping scatter a high sun rather than glare like a clean slab.
  vec3 direct = cityKey() * uKeyDir.y * sun * 0.70;
  // Nearer roofs pick up the cool sky and the amber light of neighbouring windows.
  float near = ss(36.0, 12.0, vWorld.z) * uMisc.y;
  vec3 skyFill = ambient * open + near * vec3(0.082, 0.185, 0.215);
  vec3 light = skyFill + direct;
  float wet = uWeatherEnv.x * (1.0 - uWeatherEnv.y);
  if (style > 5.5 && style < 7.5) {
    // Coolers: a dark fan behind a pale shroud.
    float reach = min(vBox.x, vBox.y), away = length(p) / reach, soft = px / reach;
    float fan = ss(0.78 + soft, 0.78 - soft, away) * step(6.5, style) * ss(1.2, 0.5, soft);
    float hub = ss(0.24 + soft, 0.24 - soft, away);
    // Running fans blow themselves clear; the shroud keeps a cap of snow on its sheltered side.
    float capped = lying(drift(vWorld.xz * 1.6, px) + 0.5 * (fract(seed * 9.7) - 0.45), px) * (1.0 - 0.94 * ss(1.0 + soft, 0.80, away) * step(6.5, style));
    return mix(stageSurface(vWall.rgb * mix(1.08, mix(0.22, 0.75, hub), fan), 0.0), snowTone(0.6), 0.85 * capped) * light;
  }
  if (style > 4.5 && style < 5.5) {
    // Pavement: slabs, a planted strip, and light from the shop fronts it surrounds.
    float edge = edgeDistance(p), joint = stripe(p.x / 0.3, px / 0.3, 0.14) * stripe(p.y / 0.3, px / 0.3, 0.14);
    vec3 slab = stageSurface(vWall.rgb * (0.70 + 0.2 * joint) * (0.7 + 0.6 * vn(p * 0.6 + seed * 31.0)), 0.0);
    if (uWeatherEnv.y > 0.01) {
      // Feet keep a path along the kerb and around the rotunda; drifts lie between, thin enough for the joints to show.
      float ring = distance(vWorld.xz, vec2(${float(CITY_DOME.x)}, ${float(CITY_DOME.z)})) - ${float(+(CITY_DOME.base * 1.16).toFixed(3))};
      float path = max(ss(0.26, 0.36, edge) * ss(0.86, 0.70, edge), ss(0.80, 0.62, ring)), blown = drift(vWorld.xz, px);
      float heap = exp(-7.0 * edge) + 0.8 * exp(-abs(ring - 0.95) * 4.0) * step(0.0, ring);
      float lie = lying(blown + 0.38 * heap - 0.34 * path, px);
      slab = mix(slab, snowTone(blown) * mix(0.70, 1.0, joint), 0.90 * lie);
    }
    float bead = vn(p * 0.75 + seed * 60.0);
    vec3 col = slab * light * 0.70;
    col = mix(col, air * 0.5, wet * 0.16);
    return col + vec3(1.0, 0.54, 0.19) * lamps * lamps * 0.30 * (0.22 + 0.78 * exp(-1.6 * edge)) * (0.25 + 0.75 * bead);
  }
  if (vGrid.w < -0.5) {
    // A raked glass crown: framed panes that catch the open sky.
    float edge = edgeDistance(p), rim = 1.0 - ss(0.13 - px, 0.13 + px, edge);
    float pane = stripe(p.x / 0.44, clamp(px / 0.44, 1e-3, 24.0), 0.14) * stripe(p.y / 0.60, clamp(px / 0.60, 1e-3, 24.0), 0.12);
    float cell = hash21(floor(p / vec2(0.44, 0.60)) + seed * 7.0);
    vec3 glass = vec3(0.020, 0.036, 0.040) * light + mix(air, cityTone(uZen) * 1.5 + air * 0.3, 0.55) * (0.13 + 0.05 * cell);
    // Raked glass sheds its snow: a dusting on the bars, a trace of frost on the panes.
    vec3 frame = mix(stageSurface(vec3(0.17, 0.198, 0.203), 0.0), SNOW, 0.34 * uWeatherEnv.y) * light;
    glass = mix(glass, SNOW * light, 0.10 * uWeatherEnv.y);
    return mix(mix(frame * 0.6, glass, pane), frame * 1.1, rim);
  }
  // The deck lies below its parapet: follow the ray down and see whether the rim or its inner face is in the way.
  const float RIM = 0.17, DEEP = 0.24;
  float s = sin(vWall.a), c0 = cos(vWall.a);
  mat2 turn = mat2(c0, s, -s, c0);
  vec2 look = turn * rd.xz, toSun = turn * uKeyDir.xz;
  float edge = edgeDistance(p), rim = 1.0 - ss(RIM - px, RIM + px, edge);
  vec2 deck = p + look * (DEEP / max(-rd.y, 0.10));
  float inner = edgeDistance(deck), face = 1.0 - ss(RIM - px, RIM + px, inner);
  float shaded = 1.0 - ss(RIM - 0.05, RIM + 0.05, edgeDistance(deck + toSun * (DEEP / max(uKeyDir.y, 0.08))));
  shaded = max(shaded, step(0.01, vGrid.z) * boxShadow(deck, 0.0, toSun, uKeyDir.y, vGrid, 0.86, 0.12));
  vec2 off = abs(deck - vGrid.xy) - vGrid.zw;
  float crease = min(ss(0.0, 0.55, inner - RIM), mix(1.0, ss(-0.05, 0.75, length(max(off, 0.0))), step(0.01, vGrid.z)));

  // Weathered membrane: broad stains, welded seams, a few skylights.
  float stain = vn(deck * 0.75 + seed * 40.0), fine = vn(deck * 4.3 + seed * 17.0);
    // Tar and gravel, darkest where water stands; every membrane sheet has aged a little differently.
  vec3 base = mix(vec3(0.062, 0.077, 0.081), vec3(0.150, 0.171, 0.172), sqrt(fract(seed * 23.1)));
  float sheet = hash21(floor(vec2(deck.x / 0.9 + seed * 5.0, deck.y / 2.3 + seed * 9.0)) + seed * 13.0);
  float gravel = vn(deck * 15.0) - 0.5, bleached = ss(0.55, 0.80, vn(deck * vec2(1.5, 0.45) + seed * 71.0));
  base *= (0.46 + 0.92 * stain) * (0.80 + 0.40 * fine) * (0.86 + 0.26 * sheet) * (1.0 + 0.55 * gravel * ss(0.06, 0.02, px)) * (1.0 + 0.40 * bleached);
  float seam = stripe(deck.x / 0.9 + seed * 5.0, px / 0.9, 0.05);
  base *= mix(0.72, 1.0, seam);
  float swept = 0.0;
  if (vGrid.z > 0.01 && style < 3.5) {
    // Paler walkway pads around the plant room and a duct run to the edge.
    float walk = length(max(off, 0.0));
    float pads = ss(0.30 - px, 0.30 + px, walk) * ss(0.62 + px, 0.62 - px, walk);
    base = mix(base, base * 1.30 + 0.012, pads * 0.7);
    float line = deck.y - vGrid.y - 0.45 * vGrid.w, side = step(0.0, off.x);
    base = mix(base, base * 0.55, side * ss(0.19 + px, 0.19 - px, abs(line + 0.10)));
    float duct = side * ss(0.10 + px, 0.10 - px, abs(line));
    base = mix(base, vec3(0.21, 0.238, 0.243), duct);
    swept = 0.20 * pads + 0.30 * duct;
  }
  float ponding = wet * ss(0.42, 0.60, stain + 0.15 * fine);
  // Drifts gather in the corners, along the parapet and against the plant room; open gravel is blown bare.
  float blown = drift(vWorld.xz + rd.xz * (DEEP / max(-rd.y, 0.10)), px);
  vec2 nook = max(vBox.xy - abs(deck) - RIM, 0.0);
  float hold = blown + 0.30 * exp(-1.9 * (nook.x + nook.y)) + 0.20 * exp(-3.2 * max(inner - RIM, 0.0)) + 0.16 * (1.0 - crease) + 0.16 * (fine - 0.5) - swept;
  float lie = lying(hold - 0.04, px) * (style > 3.5 && style < 4.5 ? 0.14 : 1.0);
  vec3 floorCol = mix(stageSurface(base, 0.0), snowTone(blown), lie) * (skyFill * mix(0.50, 1.0, crease) + direct * (1.0 - 0.9 * shaded));
  floorCol = mix(floorCol, air * 0.75, ponding * (0.25 + 0.6 * pow(1.0 + rd.y, 2.0)));
  if (style > 3.5 && style < 4.5) {
    // The plant room is open to the sky: a louvred deck with a row of large extract fans along it.
    vec2 g = vec2(deck.x / 0.78, deck.y / 0.78), c = vec2(fract(g.x) - 0.5, g.y);
    float w = px / 0.78, away = length(c), row = ss(0.62, 0.50, abs(g.y)), whole = step(abs(floor(g.x) + 0.5) * 0.78 + 0.33 + RIM, vBox.x);
    floorCol *= mix(0.62 + 0.5 * stripe(deck.y / 0.17, clamp(px / 0.17, 1e-3, 24.0), 0.4), 0.9, row);
    floorCol *= mix(1.0, 0.36 + 0.10 * abs(sin(3.0 * atan(c.y, c.x))) + 0.35 * ss(0.10 + w, 0.10 - w, away), ss(0.38 + w, 0.38 - w, away) * ss(1.0, 0.4, w) * whole);
  } else if (fract(seed * 61.7) > 0.62) {
    vec2 g = (deck - vGrid.xy * -0.8) / vec2(0.62, 0.40);
    vec2 c = floor(g);
    float grid = step(abs(c.x + 0.5), 2.0) * step(abs(c.y + 0.5), 1.0) * ss(0.2, 0.3, inner - RIM);
    float light2 = stripe(g.x, px / 0.62, 0.42) * stripe(g.y, px / 0.40, 0.42) * grid;
    // A dark upstand frames each skylight, and the warm glass keeps itself clear of snow.
    floorCol = mix(floorCol, vec3(0.035, 0.042, 0.045) * light, 0.85 * stripe(g.x, px / 0.62, 0.24) * stripe(g.y, px / 0.40, 0.16) * grid);
    floorCol = mix(floorCol, air * 0.22 + vec3(1.0, 0.62, 0.28) * lamps * lamps * 1.1, light2 * 0.9);
  }
  // Recessed service lights cast a short wash across the gravel.
  vec2 fixture = abs(deck) - vec2(vBox.x - 0.29, vBox.y * 0.55);
  float pool = dot(fixture, fixture);
  floorCol += near * mix(vec3(1.0, 0.53, 0.20), vec3(0.34, 0.75, 0.85), step(0.57, fract(seed * 17.3)))
    * step(0.44, fract(seed * 11.6)) * (0.15 * exp(-6.0 * pool) + 0.62 * exp(-185.0 * pool));
  // Wind scours the coping: it stays dark, with a broken line of snow where a drift runs over it.
  vec3 cap = mix(stageSurface(mix(vWall.rgb, vec3(0.170, 0.196, 0.200), 0.76), 0.0), snowTone(blown), 0.62 * lying(blown - 0.06, px)) * light;
  vec3 liner = stageSurface(vWall.rgb * 0.7 + 0.06, 0.0) * (skyFill * 0.75 + cityKey() * sun * 0.18);
  vec3 col = mix(floorCol, liner, face);
  // A few towers wash their parapet with light.
  col += vec3(1.0, 0.58, 0.24) * step(0.70, fract(seed * 47.3)) * lamps * lamps * 0.42 * exp(-4.5 * max(inner - RIM, 0.0)) * (1.0 - rim);
  return mix(col, cap, rim);
}

void main(){
  vec3 rel = vWorld - cityEye();
  float dist = length(rel);
  vec3 rd = rel / dist;
  ambient = cityAmbient(); lamps = cityLamps();
  air = cityHaze(rel.xz, uSunDir.xz) + vec3(1.0, 0.56, 0.20) * 0.05 * lamps * uMisc.y;
  // Sky seen from inside the canyon, then the crease where a part meets the roof it stands on.
  float open = mix(0.26, 1.0, ss(-1.0, vInfo.z * 1.15 + 1.5, vWorld.y));
  float sun = sunlight(vWorld);
  vec3 col;
  if (vN.y > 0.5) col = roofColour(rd, dist, sun, mix(open, 1.0, 0.35));
  else col = wallColour(rd, dist, sun, open * (vBox.w > 0.2 ? mix(0.55, 1.0, ss(0.0, 0.5, vFace.y)) : 1.0));
  outColor = finish(cityAir(col, air + uGlow * cityLow() * (1.0 - cityBlue()) * 0.16 * pow(max(dot(rd, uSunDir), 0.0), 6.0), dist, vWorld.y));
}
`;

/** The rotunda has its own lathe mesh and a small shader: glazed diagrid skirt, pale rim, dark recessed dome. */
export const CITY_DOME_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec4 aRing;  // local position, part + share of a turn
layout(location = 1) in vec3 aNorm;
layout(location = 2) in vec4 aInstPos;
out vec3 vLocal;
out vec3 vNorm;
out float vTurn;
flat out float vPart;
flat out vec4 vAmb;
flat out vec3 vAir;
flat out vec3 vRel;
void main(){
  vPart = floor(aRing.w * 0.5);
  vTurn = aRing.w - 2.0 * vPart;
  vLocal = aRing.xyz; vNorm = aNorm;
  vAmb = vec4(cityAmbient(), cityLamps());
  vAir = cityHaze(aInstPos.xz, uSunDir.xz);
  vRel = aInstPos.xyz - cityEye();
  gl_Position = cityProject(aInstPos.xyz + aRing.xyz * aInstPos.w);
}
`;
export const CITY_DOME_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + STAGE_WEATHER_HELPERS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + STRIPE_GLSL + SNOW_GLSL + `
in vec3 vLocal;
in vec3 vNorm;
in float vTurn;
flat in float vPart;
flat in vec4 vAmb;
flat in vec3 vAir;
flat in vec3 vRel;
out vec4 outColor;
const vec3 LAMP = vec3(1.0, 0.52, 0.18);
vec3 mirror(vec3 r){
  float ridge = 0.34 + 0.30 * vn(vec2(atan(r.x, r.z) * 4.0, 1.7));
  vec3 above = mix(vAir, cityTone(uZen) * 1.6 + vAir * 0.45, ss(0.2, 0.95, r.y));
  return mix(vAmb.rgb * vec3(0.16, 0.21, 0.22) + LAMP * vAmb.a * 0.05, above * vec3(0.76, 1.0, 1.05), ss(ridge - 0.05, ridge + 0.05, r.y));
}
void main(){
  vec3 rel = vRel + vLocal, n = normalize(vNorm);
  float dist = length(rel), radius = length(vLocal.xz);
  vec3 rd = rel / dist;
  float fres = 0.10 + 0.80 * pow(1.0 - max(-dot(rd, n), 0.0), 4.0);
  float sun = 0.55 * (1.0 - cityLow()), ndl = max(dot(n, uKeyDir), 0.0);
  vec3 light = vAmb.rgb * 0.80 + cityKey() * ndl * sun, col;
  float blown = drift(vLocal.xz * 1.3 + 11.0, dist / (F * uWin.y * uDpr));
  if (vPart < 0.5) {
    // Diagrid: two families of leaning struts over dark glass, lobby light behind the lowest panes.
    float up = vLocal.y / ${float(CITY_DOME.height)};
    vec2 g = vec2(vTurn * 44.0 + up * 3.0, vTurn * 44.0 - up * 3.0), w = clamp(fwidth(g), 1e-3, 24.0);
    float glass = stripe(g.x, w.x, 0.20) * stripe(g.y, w.y, 0.20);
    float cell = hash21(floor(g) + 0.5);
    vec3 pane = vec3(0.016, 0.030, 0.034) * light + mirror(reflect(rd, normalize(n + 0.10 * (vec3(cell, fract(cell * 31.0), fract(cell * 77.0)) - 0.5)))) * (fres + 0.10);
    pane += LAMP * vAmb.a * (0.20 + 0.7 * vAmb.a) * (exp(-4.5 * up) * (0.35 + 0.75 * cell) + 0.10 * step(0.66, cell));
    col = mix(stageSurface(vec3(0.150, 0.180, 0.185), 0.0) * light, pane, glass);
  } else if (vPart < 1.5) {
    col = mix(stageSurface(vLocal.y < 0.5 ? vec3(0.17, 0.19, 0.19) : vec3(0.25, 0.28, 0.283), 0.0), snowTone(blown), 0.75 * lying(blown + (vLocal.y < 0.5 ? 0.08 : -0.06), 0.02)) * light;
    if (vLocal.y < 0.5) col += LAMP * vAmb.a * vAmb.a * 0.15;
  } else if (vPart < 2.5) {
    col = vec3(0.10, 0.115, 0.12) * light + LAMP * vAmb.a * vAmb.a * 0.20;
  } else {
    // Dome: concentric steps and ribs in dark glass, an oculus lit from below.
    float px = max(fwidth(radius), 1e-3), ring = radius / 0.36;
    float groove = stripe(ring, px / 0.36, 0.16);
    float rib = stripe(vTurn * 24.0, clamp(fwidth(vTurn) * 24.0, 1e-3, 24.0), 0.07);
    vec3 step2 = normalize(n + vec3(vLocal.x, 0.0, vLocal.z) / max(radius, 0.05) * 0.20 * (fract(ring) - 0.5));
    vec3 pane = stageSurface(vec3(0.030, 0.044, 0.048), 0.0) * light + mirror(reflect(rd, step2)) * (0.10 + 0.85 * fres);
    float bars = 1.0 - groove * mix(1.0, rib, ss(0.35, 0.7, radius));
    col = mix(pane, stageSurface(vec3(0.17, 0.20, 0.205), 0.0) * light, bars);
    // Smooth warm glass sheds; a crescent stays in the lee of the rim and thin lines along the steps.
    float lee = dot(vLocal.xz, vec2(-0.57, 0.82)) / ${float(CITY_DOME.rim)};
    float lie = lying(blown + 0.34 * lee + 0.18 * bars + 0.30 * exp(-3.5 * (${float(+(CITY_DOME.rim * 0.88).toFixed(3))} - radius)) - 0.20, px) * ss(0.40, 1.0, radius);
    col = mix(col, snowTone(blown) * light, 0.88 * lie);
    col += LAMP * vAmb.a * vAmb.a * (0.75 * ss(0.30 + px, 0.30 - px, radius) + 0.22 * exp(-3.0 * radius));
    col *= 0.62 + 0.38 * ss(0.0, 0.5, ${float(CITY_DOME.rim * 0.88)} - radius);
  }
  outColor = finish(cityAir(col, vAir, dist, vLocal.y));
}
`;

/** Additive sprites: aviation beacons, traffic lying flat on its street, and steam. */
export const CITY_LIGHT_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + CITY_CAM_GLSL + CITY_LIGHT_GLSL + `
layout(location = 0) in vec2 aQuad;      // -1..1 quad
layout(location = 1) in vec4 aInstPos;   // beacon and steam: x, y, z, size; traffic: lane, height, start, width
layout(location = 2) in vec4 aInstVar;   // kind (0 beacon, 1 and 2 avenue, 3 and 4 cross street, 5 steam), speed, phase, span
out vec2 vUv;
flat out vec4 vCol;                      // colour, kind
flat out float vSeed;
vec3 street(float a, float b, float y){ return vec3(avenueX(b) + a, y, b - ${float(CITY_AVENUE.lean)} * a); }
void main(){
  float kind = aInstVar.x, night = uMisc.y, lamps = cityLamps(), focal = F * uWin.y;
  vec3 at = aInstPos.xyz, eye = cityEye();
  float size = aInstPos.w;
  vUv = aQuad; vSeed = aInstVar.w;
  if (kind > 0.5 && kind < 4.5) {
    bool avenue = kind < 2.5, away = kind < 1.5 ? false : kind < 2.5 ? true : kind > 3.5;
    float dir = away ? 1.0 : -1.0, span = aInstVar.w;
    float s = fract(aInstVar.z + dir * uTime * aInstVar.y / span), run = aInstPos.z + s * span;
    float stretch = mix(0.30, 0.95, max(night, 0.7 * lamps));
    float reach = run + dir * (aQuad.y - 1.0) * stretch;
    vec3 p = avenue ? street(aInstPos.x, reach, aInstPos.y) : street(reach, aInstPos.x, aInstPos.y);
    float px = distance(p, eye) / (focal * uDpr), wide = max(size, 0.75 * px);
    p += (avenue ? vec3(1.0, 0.0, -${float(CITY_AVENUE.lean)}) : vec3(${float(CITY_AVENUE.lean)}, 0.0, 1.0)) * aQuad.x * wide;
    // Ends of the run fade out, so a car never pops when its lap restarts.
    float fade = ss(0.0, 0.05, s) * ss(1.0, 0.95, s) * exp(-distance(p, eye) * 0.011) * (size / wide);
    vCol = vec4((away ? vec3(1.0, 0.13, 0.07) : vec3(1.0, 0.86, 0.64)) * fade * mix(0.35, 1.25, lamps), kind);
    gl_Position = cityProject(p);
    return;
  }
  float glow;
  if (kind < 0.5) {
    float pulse = fract(uTime * 0.36 + aInstVar.z);
    glow = (ss(0.0, 0.10, pulse) * ss(0.42, 0.14, pulse) * 0.85 + 0.10) * lamps * exp(-distance(at, eye) * 0.006);
    vCol = vec4(vec3(1.0, 0.16, 0.10) * glow, kind);
  } else {
    // Each puff rises, leans with the breeze, swells and thins to nothing before it starts again.
    float t = fract(aInstVar.z + uTime * aInstVar.y);
    float draught = 0.45 + size;
    at += draught * vec3(1.5 * t * t + 0.16 * sin(5.0 * t + 6.0 * aInstVar.w), 4.2 * t - 0.9 * t * t, -0.1 * t);
    size *= 0.50 + 1.7 * t;
    glow = ss(0.0, 0.16, t) * pow(1.0 - t, 1.5);
    vCol = vec4((dot(cityHaze(), LUMA) * vec3(0.84, 0.95, 0.96) * 0.42 + vec3(1.0, 0.62, 0.30) * 0.05 * lamps * night + 0.02) * glow, kind);
  }
  vec4 clip = cityProject(at);
  clip.xy += aQuad * size * 2.0 * focal / (uRes / uDpr);
  gl_Position = clip;
}
`;

export const CITY_LIGHT_FRAG = GL3_COMMON_HEADER + `
in vec2 vUv;
flat in vec4 vCol;
flat in float vSeed;
out vec4 outColor;
void main(){
  float r2 = dot(vUv, vUv), shape;
  if (vCol.a > 4.5) {
    float body = max(0.0, 1.0 - r2);
    float wisp = 0.6 * vn(vUv * vec2(1.9, 1.3) + vSeed * 37.0) + 0.4 * vn(vUv * vec2(4.2, 2.8) - vSeed * 19.0);
    shape = body * ss(0.28, 0.80, wisp + 0.18 * body);
  } else if (vCol.a > 0.5) {
    // A lamp at the front of the quad and the streak it leaves behind.
    float lane = max(0.0, 1.0 - vUv.x * vUv.x), back = 0.5 + 0.5 * vUv.y;
    shape = lane * (0.55 * back * back * back + 0.9 * ss(0.62, 0.86, vUv.y) * ss(1.0, 0.90, vUv.y));
  } else {
    if (r2 > 1.0) discard;
    shape = exp(-r2 * 9.0) + 0.30 * (1.0 - r2) * exp(-r2 * 2.5);
  }
  outColor = vec4(vCol.rgb * shape, 1.0);
}
`;
