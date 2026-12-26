import { GL3_COMMON_HEADER as HEADER, GL3_FRAG_HELPERS as FINISH } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';
import { MEADOW_TERR_GLSL, MEADOW_WIND_GLSL, MEADOW_PALETTE_GLSL } from '../companion-stage/shader-meadow.ts';
import { axis, falls } from './ground-alps-terrain.ts';

// Azimuth of the valley axis in the gallery's sky. Light vectors turn into
// the valley on the host, sky lookup turns the viewing ray back out here.
export const HEADING = 1.04;
export const SKY = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + MEADOW_TERR_GLSL + `
out vec4 outColor;
void main() {
  vec3 ray = viewRay(viewQ() + F * uParallax.zw, meadowTilt(uWin.w));
  const float c = cos(${HEADING}), s = sin(${HEADING});
  ray.xz = mat2(c, -s, s, c) * ray.xz;
  // The tall window looks high enough to see the ends of thin cirrus
  // stretched into vertical lines. Fade those wisps into clear skylight
  // in elevation space, leaving the opaque cloud deck and stars intact.
  vec3 d = vec3(ray.xy,-ray.z);
  vec4 baked = sampleBakedSkyRGBA(d);
  float clear = ss(.29,.36,d.y) * ss(.31,.08,baked.a) * (1. - clamp(uAtmosphereExt.x,0.,1.));
  vec3 air = cloudSkyGradient(d,clamp(dot(d,uSunDir),-1.,1.));
  vec3 sky = max(mix(baked.rgb,air,clear),vec3(0.)) * max(uSkyTint.w,.25);
  sky = mix(uStageFog.rgb, sky, ss(-0.01, .094, ray.y));
  sky = mix(sky, uStageFog.rgb, (.09 + .28 * ss(.46,.12,uKeyDir.y) * ss(.58,.0,ray.y)) * (1. - uMisc.y));
  outColor = finish(sky);
  gl_FragDepth = 1.0;
}
`;

const LIGHT = `
// Orthographic sun projection. span = depth along valley at map centre,
// half width in metres. Both cascades share the same depth scale.
// Receivers must sample in the projection that wrote the shadow maps.
// uKeyDir still tracks the current sun or moon for surface lighting.
uniform vec3 uShadowDir;
vec3 towardsSun(vec3 point, vec2 span, vec3 dir) {
  vec3 across = normalize(vec3(dir.z, 0., -dir.x));
  vec3 up = cross(dir, across);
  vec3 d = point - vec3(0.,0.,span.x);
  return vec3(dot(d, across)/span.y, dot(d, up)/span.y, -dot(d, dir)/23000.);
}
`;

const VERT = HEADER + MEADOW_TERR_GLSL + LIGHT + `
uniform vec2 uShadowSpan;
out vec3 vPos, vN;
out vec4 vData;
void place(vec3 p) {
  vPos = p;
  if (uShadowSpan.y > 0.) gl_Position = vec4(towardsSun(p, uShadowSpan, uShadowDir), 1.);
  else gl_Position = projectWin(p, meadowCam(uWin.w), meadowTilt(uWin.w), 16., 24000.);
}
`;
export const LAND = VERT + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec3 aNormal;
layout(location=2) in vec4 aData;
layout(location=3) in vec2 aBand;
out vec2 vBand;
void main() { vBand = aBand; vN = aNormal; vData = aData; place(aPos); }
`;
// For cached plants store the phase of gustAt at the root and project
// the middle of its excursion. Depth casters keep their time-zero pose.
const foliage = (cached: boolean) => VERT + MEADOW_WIND_GLSL + `
out float vPhase;
float bendAt(vec2 root) {
  float along = windAlong(root);
  vPhase = fract((along * .55 + 1.4 * sin(root.x * .31)) / 6.2831853);
  if (${cached} && uShadowSpan.y == 0.) return .5;
  return gustAt(along,root.x);
}
`;
export const spruce = (cached: boolean) => foliage(cached) + `
layout(location=0) in vec4 aVert;
layout(location=1) in vec4 aTree;
layout(location=2) in vec4 aVar;
void main() {
  float distant = ss(515., 1170., aTree.z);
  float t = aVert.y, id = aVar.y, radius = aVar.x * (1. + .33 * distant);
  float twist = hash21(aTree.xz);
  float angle = 6.283 * id + t * (2.0 + 3.6 * twist);
  vec2 spoke = mat2(cos(angle),sin(angle),-sin(angle),cos(angle)) * aVert.xz;
  float needle = hash21(spoke * 14.15 + vec2(t, id));
  float bend = bendAt(aTree.xz);
  vec2 sway = WIND * (.13 + .41 * bend) + vec2(.7 * twist - .35, id - .5);
  vec3 p = aTree.xyz;
  p.xz += spoke * radius * (.77 + .47 * needle) + t * t * sway;
  p.y += aTree.w * (t + .033 * (needle - .5) * length(spoke));
  vec3 crown = normalize(vec3(spoke.x, .23 + .31 * needle, spoke.y));
  vec3 slope = vec3(aVar.z,sqrt(max(.04,1. - dot(aVar.zw,aVar.zw))),aVar.w);
  vN = mix(crown, slope, .94 * distant);
  vData = vec4(t, aVert.w, id, distant);
  place(p);
}
`;
export const tussock = (cached: boolean) => foliage(cached) + `
layout(location=0) in vec3 aBlade;
layout(location=1) in vec4 aRoot;
layout(location=2) in vec4 aSlope;
void main() {
  float t = aBlade.y, tuft = aBlade.z;
  float a = hash21(aRoot.xz) * 6.283 + tuft * 2.4;
  vec2 dir = vec2(cos(a),sin(a));
  float gust = bendAt(aRoot.xz);
  vec3 p = aRoot.xyz;
  p.xz += dir * ((.13 + .3 * t) * tuft + aBlade.x * .105);
  p.xz += WIND * t * t * (.12 + .34 * gust);
  p.y += (.4 + .41 * aSlope.w - .1 * abs(tuft)) * t - .09;
  vN = normalize(aSlope.xyz + vec3(dir.x,0.,dir.y) * .07);
  vData = vec4(t, aRoot.w, 0., 0.);
  place(p);
}
`;
export const FALL = VERT + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec2 aUv;
void main() { vN = vec3(0.,1.,0.); vData = vec4(aUv, 0., 0.); place(aPos); }
`;
export const DEPTH = '#version 300 es\nprecision highp float;\nvoid main() {}';

const fragment = (input: 'in' | '') => HEADER + STAGE_WEATHER_UNIFORMS + FINISH + LIGHT + `
${input} vec3 vPos, vN;
${input} vec4 vData;
out vec4 outColor;
uniform highp sampler2DShadow uValleyMap, uRangeMap;
uniform vec2 uValleySpan, uRangeSpan;
uniform vec3 uRangeDir, uPreviousDir;
uniform highp sampler2DShadow uPreviousMap;
uniform float uPreviousWeight, uSpring;
vec3 newGrowth(vec3 grass) {
  return grass * (1. + uSpring * vec3(.14,.12,.84));
}
float visibilityAt(vec3 p, vec3 n) {
  vec3 close = towardsSun(p + 1.6 * n, uValleySpan, uShadowDir);
  float inner = 1. - ss(.86,.98,max(abs(close.x),abs(close.y)));
  vec3 farP = towardsSun(p + 5.5 * n, uRangeSpan, uRangeDir);
  float farLight = texture(uRangeMap, farP * .5 + vec3(.5,.5,.49989));
  farLight = mix(farLight, 1., ss(.94, .99, max(abs(farP.x),abs(farP.y))));
  vec3 bias = vec3(.5,.5,.499966);
  float valleyLight = texture(uValleyMap, close * .5 + bias);
  if (uPreviousWeight > 0.) {
    vec3 old = towardsSun(p + 1.6 * n, uValleySpan, uPreviousDir);
    valleyLight = mix(valleyLight,texture(uPreviousMap,old * .5 + bias),uPreviousWeight);
  }
  return mix(farLight, valleyLight, inner);
}
float visibility(vec3 n) { return visibilityAt(vPos, n); }
float sunset() { return (1. - ss(.13,.47,uKeyDir.y)) * (1. - uMisc.y); }
vec3 shade(vec3 albedo, vec3 n, float ao, float sun) {
  float direct = max(dot(n,uKeyDir),0.);
  float low = sunset();
  vec3 light = mix(uKeyCol,vec3(dot(uKeyCol,vec3(.3,.59,.11))),.19 + .15 * low);
  vec3 diffuse = mix(uAmb, uAmb.g * vec3(.54,.94,1.42), .58 + .26 * low);
  vec3 bounce = diffuse * (.52 + .24 * n.y + .4 * uAtmosphereExt.y);
  return albedo * (bounce * ao + light * (.24 + .075 * low) * direct * sun);
}
vec4 aerial(vec3 radiance) {
  float z = length(vPos);
  float low = sunset(), fog = uAtmosphereExt.x, overcast = uAtmosphereExt.y;
  float valley = 1. - ss(0., 1700., vPos.y);
  float density = (.000052 + valley * .000059 + .000008 * low + .00009 * overcast)
    * uStageFog.w / .00285 + .00046 * fog;
  vec3 blue = mix(uAmb * vec3(.63,.95,1.09),uStageFog.rgb, .29 + .35 * overcast);
  // Blue skylight still scatters in the shadow of the wall at sunset.
  vec3 twilight = mix(uAmb * vec3(.64,1.12,1.46), uStageFog.rgb, .12 + .3 * ss(1900.,11000.,z));
  vec3 hazeCol = mix(mix(blue, uStageFog.rgb, .19 * ss(5000.,12500.,z)), twilight, low);
  vec3 lit = mix(radiance, hazeCol, 1. - exp(-density * z));
  return finish(lit + uWeatherEnv.w * vec3(.29,.35,.48));
}
`;

const FRAG = fragment('in');

// Keep the wet channels tied to the same hanging valleys as the water mesh.
const wetChannels = falls.map(({ side, z, width }) =>
  `ss(${(width * 4.8).toFixed(1)},${(width * 1.5).toFixed(1)},abs(p.y - ${z}. + 9. * (joint - .5)))` +
  ` * step(0.,${side}. * (p.x - ${axis(z).toFixed(1)}))`).join(' + ');

// Sample the same pools of colour on the crowns and the ground glimpsed
// between them. Much of the light in a distant stand reaches it from above
// the tree tops. Retain the shadows of intervening ridges in that sample.
const GROVE = `
vec3 woodland(vec2 p) {
  vec2 q = vec2(p.x + .37 * p.y, p.y - .31 * p.x);
  float grove = .7 * vn(q * vec2(.012,.019)) + .3 * vn(q * vec2(.031,.049));
  return mix(vec3(.022,.092,.042),vec3(.119,.257,.057),ss(.16,.86,grove));
}
`;
const CANOPY = `
float canopyLight(vec3 n, float sun, float weight) {
  float above = visibilityAt(vPos + vec3(0.,23.,0.),n);
  return mix(sun,above,.7 * weight);
}
`;

const GRASS = `
vec2 meadowBase(vec2 p, float growth) {
  float tuft = vn(p * vec2(.039,.076));
  float comb = ss(585.,240.,p.y) * vn(vec2(windAlong(p) * .082,windAcross(p) * .28));
  float swath = growth + .24 * (tuft - .5) - .24 * comb;
  // Ribbon-like bands of light break across the grass on the spur in gusts.
  vec2 blades = vec2(windAlong(p),windAcross(p));
  float clump = fbm3(blades * vec2(.089,.206));
  float wisps = vn(blades * vec2(.29,.91) + 1.7 * clump);
  float glint = .38 * growth + .46 * clump + .16 * tuft - .12 * comb + .19 * (wisps - .5);
  return vec2(swath,glint);
}
`;
const SWEEP = `
vec3 meadowColour(vec2 p, vec2 base, float sweep) {
  float hill = ss(540.,292.,p.y);
  float swath = ss(.18,.85,base.x + .17 * sweep);
  float glint = ss(.13,.86,base.y + .17 * sweep);
  vec3 field = mix(vec3(.086,.235,.025),vec3(.54,.704,.084),swath);
  vec3 local = mix(vec3(.057,.172,.042),vec3(.63,.749,.077),glint);
  return mix(field,local,hill);
}
`;

// The normal uses both hemispheres, including the undersides of overhangs.
// Store occlusion and a material tag with it in the second RGBA8 target.
const MATERIAL = HEADER + `
in vec3 vPos, vN;
in vec4 vData;
layout(location=0) out vec4 material;
layout(location=1) out vec4 surface;
void storeSurface(vec3 n, float ao, float tag) {
  vec2 oct = n.xz / dot(abs(n),vec3(1.));
  if (n.y < 0.) oct = (1. - abs(oct.yx)) * mix(vec2(-1.),vec2(1.),step(vec2(0.),oct));
  surface = vec4(.5 + .5 * oct,ao,tag / 255.);
}
`;
const ROCK = `
in vec2 vBand;
void main() {
  vec3 n = normalize(vN);
  vec2 p = vPos.xz;
  float y = vPos.y, up = n.y, forest = vData.x;
  // Beds dip into the valley. Erosion streaks cut vertically across them.
  float h = y + .19 * p.y + 37. * vn(p * .006) + 5. * vn(p * .039);
  vec2 cut = vec2(p.y + .074 * y + 15. * vn(vec2(p.y/83.,y/137.)), y);
  float joint = fbm3(cut * vec2(.045,.004));
  float bed = vn(vec2(cut.x * .026, h * .049));
  float along = .65 * p.x + .78 * cut.x;
  float runnel = vn(vec2(along * .083, h * .014));
  float veins = vn(vec2((along + 6. * runnel) * .184, h * .019));
  float split = ss(.21,.07,bed) * ss(.45,.72,joint);
  float grain = vn((p + vec2(.66,.88) * y) * .42);
  float chalk = .17 * joint + .2 * bed + .49 * veins + .14 * grain;
  // Fine vertical streaks below the ledges. Only the actual falls have
  // saturated rock. Elsewhere the exposed limestone stays pale even when wet.
  float drain = p.y + .024 * y + 3. * vn(vec2(p.y * .029,y * .009));
  float seep = ss(.46,.15,vn(vec2(drain * .18,y * .004))) * (.46 + .54 * runnel);
  float iron = ss(.13,.89, vn(vec2(cut.x * .008, h * .013)) + .19 * (grain - .5));
  vec3 limestone = mix(vec3(.358,.404,.427),vec3(.63,.547,.441),iron);
  vec3 stone = limestone * (.67 + .74 * chalk - .16 * split - .21 * seep);
  float lichen = ss(.05,.48,up) * ss(.63,.25,joint) * ss(.81,.32,bed);
  float ledge = ss(.14,.37,up) * ss(.55,.23,runnel) * ss(.61,.37,bed) * ss(.4,.9,vBand.x);
  stone = mix(stone,vec3(.091,.171,.037),max(lichen,ledge) * ss(1530.,457.,y));
  float wet = clamp(${wetChannels},0.,1.) * ss(.0,.79,vBand.x);
  stone = mix(stone,vec3(.032,.066,.072) * (.42 + 1.4 * chalk),.92 * wet);
  stone *= mix(1.14,.58,ss(-40.,900.,y));
  float bench = ss(.0,-1.,vBand.x);
  float turf = ss(.27,.64,up + .13 * (chalk - .5) - .29 * vBand.x) * ss(1430.,750.,y - 225. * joint);
  turf = mix(turf, 1., bench * ss(1310.,880.,y) * ss(.0,.24,up));
  // Break the noses along the vertical joints and tilted bedding. Shade
  // the two sides of a fracture differently, leaving the wet chutes alone.
  float wall = ss(.12,.86,vBand.x) * (1. - wet) * ss(.66,.14,up);
  if (wall > 0.) {
    float block = .71 * joint + .29 * runnel;
    float face = ss(.44,.53,block) - .5;
    float seam = ss(.069,.008,abs(block - .46)) * ss(.19,.58,bed);
    float bedding = bed + .27 * (joint - .5) + .14 * (veins - .5);
    float lip = ss(.15,.03,abs(bedding - .49)) * ss(.33,.74,runnel);
    float recess = ss(.12,.02,abs(bedding - .33)) * ss(.29,.66,joint);
    stone *= 1. + wall * (.19 * face + .15 * lip - .29 * seam - .18 * recess);
    n = normalize(n + wall * vec3(0.,.21 * lip - .17 * recess,.52 * face));
  }

  // The drainage band also clears trees. Narrow its head under the
  // chute, then let gravel spread and coarse blocks collect downslope.
  if (vBand.y > 0.) {
    float runout = ss(150.,22.,y + 486. - .032 * p.y);
    float debris = vn(p * .084);
    float chute = vn(vec2(p.y * .041 + .002 * p.x, p.x * .009));
    float extent = vBand.y + .29 * (chute - .5) + .23 * (debris - .5);
    float scree = ss(.52,.88,extent + .35 * runout);
    float stones = mix(grain,debris,.17 + .44 * runout);
    vec3 gravel = vec3(.408,.356,.279) * (.34 + .88 * stones + .34 * chute);
    turf *= 1. - scree;
    stone = mix(stone,gravel,scree);
    n = normalize(n + scree * (debris - .5) * vec3(.87,0.,.74));
  }
`;

// Evaluate the wall at live pixel positions to preserve ledges and streaks.
// This strip is below the snow line and clear of the river and paths. Only
// its grassy shelves need the distant meadow colour and moving highlights.
export const CLIFF = FRAG + CANOPY + GROVE + MEADOW_WIND_GLSL + SWEEP + ROCK + `
  vec3 albedo = stone;
  if (turf > 0.) {
    float swath = fbm3(p * .0084) + .24 * (vn(p * vec2(.039,.076)) - .5);
    vec3 grass = meadowColour(p,vec2(swath,0.),sweepAt(windAlong(p),windAcross(p)));
    albedo = mix(stone,newGrowth(grass) * uSeasonTint.rgb,turf);
  }
  float cover = ss(.02,.65,forest);
  float sun = visibility(n);
  if (cover > 0.) {
    albedo = mix(albedo,.73 * woodland(p) * uSeasonTint.rgb,cover);
    sun = canopyLight(n,sun,cover);
  }
  float snow = uWeatherEnv.y * ss(.13,.73,up);
  albedo = mix(albedo * (1. - .26 * uWeatherEnv.x),vec3(.93,.98,1.05),snow);
  outColor = aerial(shade(albedo,n,vData.y,sun));
}
`;

const landscape = MATERIAL + GROVE + MEADOW_WIND_GLSL + GRASS + SWEEP + ROCK + `
  float field = hash21(floor(vec2((vData.w + .14 * p.y) * .011,(p.y + .32 * p.x) * .008)));
  float bottom = ss(204.,135.,abs(vData.w));
  float growth = fbm3(p * .0084);
  float light = mix(growth,field,bottom * .62);
  vec2 base = meadowBase(p,light);
  vec3 grass = meadowColour(p,base,.22);
  vec3 albedo = mix(stone,grass,turf);
  float cover = ss(.02,.65,forest);
  vec3 undergrowth = .73 * woodland(p);
  albedo = mix(albedo,undergrowth,cover);
  float lane = 1. - ss(3., 5. + .4 * fwidth(vData.w),abs(vData.w));
  float river = 1. - ss(5., 7. + .35 * fwidth(vData.z),abs(vData.z));
  float spur = ss(60.,80.,p.x) * ss(236.,182.,p.x) * ss(485.,448.,p.y);
  float track = p.y - (387. + (p.x - 90.) * .27 + 4. * sin(.11 * p.x));
  float path = spur * ss(3.7,1.,abs(track));
  albedo = mix(albedo,vec3(.55,.44,.31),max(lane,.85 * path));
  albedo = mix(albedo,vec3(.14,.415,.51) * (.78 + grain * .68),river);
  // Snow fills hollows and gentler faces first. Steep arêtes stay bare.
  float cap = ss(1210.,1790.,y + (up - .57) * 845. + (joint - .5) * 280.);
  float cornice = ss(.13,.41,1. - vData.y) * ss(870.,1500.,y) * ss(.32,.71,up);
  float snow = max(cap * ss(.32,.62,up),cornice);
  float meadow = turf * (1. - cover) * (1. - max(lane,.85 * path)) * (1. - river);
  // Open grass stores the two wind responses instead of an albedo.
  // Mixed rock/woodland stores tint and cover in two base-15 digits.
  float tint = meadow + cover * (1. - max(lane,.85 * path)) * (1. - river);
  float tag = round(tint * 14.) + 15. * round(cover * 14.);
  if (meadow > .98) {
    tag = 225.;
    albedo = vec3(base,spur);
  }
  storeSurface(n,vData.y,tag);
  material = vec4(albedo,snow);
`;
export const TERRAIN = landscape + '}';

// The bake and MSAA cover different subpixels. Fill the wall in the bake
// too, but let the live wall supply its own depth. Here permanent snow is
// always zero, so the alpha channel can carry the original terrain tag.
export const CLIFF_MATERIAL = landscape + `
  material.a = surface.a;
  surface.a = 226. / 255.;
}
`;

const BLADES = `
vec4 blades(vec2 base, float t, float ao) {
  vec3 n = normalize(vN);
  vec2 p = vPos.xz;
  vec3 root = newGrowth(meadowColour(p,base,sweepAt(windAlong(p),windAcross(p)))) * uSeasonTint.rgb;
  vec3 blade = root * mix(vec3(.86,.92,.94),vec3(1.27,1.14,1.),ss(.12,.97,t));
  vec3 grass = mix(blade,root,.37 + .63 * ss(99.,332.,vPos.z));
  grass = mix(grass,vec3(.86,.92,.97),uWeatherEnv.y);
  return aerial(shade(grass,n,ao,visibility(n) * ao));
}
`;
export const SWARD = FRAG + MEADOW_WIND_GLSL + GRASS + SWEEP + BLADES + `
void main() {
  outColor = blades(meadowBase(vPos.xz,fbm3(vPos.xz * .0084)),vData.x,vData.y);
}
`;
export const SWARD_MATERIAL = MATERIAL + MEADOW_WIND_GLSL + GRASS + `
in float vPhase;
void main() {
  storeSurface(vN,vData.y,253.);
  material = vec4(meadowBase(vPos.xz,fbm3(vPos.xz * .0084)),vData.x,vPhase);
}
`;
const PINE = `
vec4 needles() {
  vec3 n = normalize(vN);
  float t = vData.x, id = vData.z, distant = vData.w;
  float foliage = ss(.05,1.,t);
  float sun = visibility(n);
  vec3 pine = mix(vec3(.023,.112,.052),vec3(.148,.314,.059),id * id);
  pine *= (.68 + foliage * 1.07) * (.48 + .7 * vData.y);
  // Broad changes of colour follow the stands, while individual crowns
  // still break the silhouette and catch light on their upper boughs.
  vec3 canopy = woodland(vPos.xz) * uSeasonTint.rgb * (.77 + .52 * foliage);
  pine = mix(pine * uSeasonTint.rgb,canopy,distant);
  sun = canopyLight(n,sun,distant);
  pine = mix(pine, vec3(.83,.87,.93), uWeatherEnv.y * ss(.39,1.,n.y));
  if (vData.y < 0.) pine = vec3(.091,.053,.03);
  vec3 col = shade(pine,n,mix(.58 + .42 * t,.91,distant),sun);
  return aerial(col);
}
`;
export const NEEDLES = FRAG + GROVE + CANOPY + PINE + `
void main() { outColor = needles(); }
`;

export const BOUGH_MATERIAL = MATERIAL + `
in float vPhase;
void main() {
  storeSurface(vN,1.,254.);
  material = vec4(vData.x, (vData.y + 1.) / 2.25, vData.z,vPhase);
}
`;
export const FOREST_MATERIAL = MATERIAL + `
void main() {
  storeSurface(vN,1.,255.);
  material = vec4(vData.x, (vData.y + 1.) / 2.25, vData.zw);
}
`;

export const FOREST = fragment('') + MEADOW_TERR_GLSL + MEADOW_WIND_GLSL + SWEEP + BLADES + GROVE + CANOPY + PINE + `
vec4 terrain(vec4 m, float ao, float tag) {
  vec2 p = vPos.xz;
  float cover = floor(tag / 15.);
  float tint = (tag - 15. * cover) / 14.;
  float direct = visibility(vN);
  vec3 albedo;
  if (tag == 225.) {
    albedo = newGrowth(meadowColour(p,m.rg,sweepAt(windAlong(p),windAcross(p)))) * uSeasonTint.rgb;
    direct *= mix(1.,ao,m.b);
  } else {
    albedo = m.rgb * mix(vec3(1.),uSeasonTint.rgb,tint);
    if (uSpring > 0.) albedo = mix(albedo,newGrowth(albedo),max(0.,tint - cover / 14.));
    if (cover > 0.) direct = canopyLight(vN,direct,cover / 14. * ss(515.,1170.,p.y));
  }
  float snow = max(m.a,uWeatherEnv.y * ss(.13,.73,vN.y));
  // Keep the permanent cap in the bake. Raise the thaw line through
  // exposed slopes first, leaving drifts in concave folds (low AO).
  if (uSpring > 0. && vPos.y > 300.) {
    float drift = vn(p * vec2(.011,.018) + .003 * vPos.y);
    float height = vPos.y + 710. * (1. - ao) + 530. * (drift - .5) + 286. * (vN.y - .65);
    float line = mix(1560.,705.,uSpring);
    float patchSnow = ss(line - 85.,line + 72.,height) * ss(.34,.72,vN.y) * ss(300.,510.,vPos.y);
    snow = max(snow,patchSnow * ss(0.,.51,uSpring));
  }
  albedo = mix(albedo * (1. - .26 * uWeatherEnv.x),vec3(.93,.98,1.05),snow);
  return aerial(shade(albedo,vN,ao,direct));
}
uniform highp sampler2D uForestMaterial, uForestDepth, uSurface;
uniform vec2 uForestScale;
float inverseZ(float d) {
  // Inverse of projectWin with zNear = 16 and zFar = 24000.
  return (1. - d) / 16. + d / 24000.;
}
// Blend the cubic B-spline and Catmull-Rom kernels. The broader footprint
// on foliage suppresses shimmer. Limestone and snow need the narrower
// reconstruction to keep the fine lines of the original MSAA ridges.
vec4 weights(float f, float sharp) {
  vec4 x = vec4(1.+f,f,1.-f,2.-f);
  vec4 t = 2. - x;
  vec4 cubic = vec4(-.5*t.x*t.x*(x.x-1.), 1.+x.y*x.y*(1.5*x.y-2.5), 1.+x.z*x.z*(1.5*x.z-2.5), -.5*t.w*t.w*(x.w-1.));
  vec4 spline = vec4(t.x*t.x*t.x, 4.+x.y*x.y*(3.*x.y-6.), 4.+x.z*x.z*(3.*x.z-6.), t.w*t.w*t.w)/6.;
  return mix(spline,cubic,sharp);
}
// Evaluate the same kernel at each moving sample's displaced position.
// A crown tip follows its own root even where two trees overlap.
float movingWeight(vec2 delta) {
  vec2 x = min(vec2(2.),abs(delta));
  vec2 t = 2. - x;
  vec2 cubic = mix(1.+x*x*(1.5*x-2.5),-.5*t*t*(x-1.),step(vec2(1.),x));
  vec2 spline = mix(4.+x*x*(3.*x-6.),t*t*t,step(vec2(1.),x))/6.;
  vec2 w = mix(spline,cubic,.63);
  return w.x * w.y;
}
void main() {
  vec2 size = vec2(textureSize(uForestDepth,0));
  vec2 rate = size * uForestScale / uRes;
  vec2 focal = .5 * uRes * uProjection.xy;
  vec2 centre = .5 * size + (gl_FragCoord.xy - .5 * uRes + focal * uParallax.zw) * rate;
  // First undo the pan, then recover the subpixel translation of the eye.
  float d = texelFetch(uForestDepth,ivec2(centre),0).r;
  centre += focal * rate * uParallax.xy * inverseZ(d);
  centre = clamp(centre,vec2(1.5),size - 1.51);
  vec2 origin = floor(centre - .5);
  float nearest = 1., strongest = 0.;
  vec4 total = vec4(0.), dominant = vec4(0.);
  // Shade before resolving, since adjacent texels often belong to
  // different crowns, sometimes kilometres apart.
  vec2 f = fract(centre - .5);
  vec4 wx = weights(f.x,.65), wy = weights(f.y,.65);
  vec4 rockX = weights(f.x,1.19), rockY = weights(f.y,1.19);
  float weightSum = 0.;
  for (int y = 0; y < 4; ++y) for (int x = 0; x < 4; ++x) {
    float weight = wx[x] * wy[y];
    vec2 sampleAt = origin + vec2(x,y) - .5;
    ivec2 texel = ivec2(sampleAt);
    float depth = texelFetch(uForestDepth,texel,0).r;
    if (depth >= 1.) { weightSum += weight; continue; }
    vec4 m = texelFetch(uForestMaterial,texel,0);
    vec4 s = texelFetch(uSurface,texel,0);
    float tag = round(s.a * 255.);
    bool wall = tag == 226.;
    if (wall) {
      tag = round(m.a * 255.);
      m.a = 0.;
    }
    if (tag < 10.) weight = rockX[x] * rockY[y];
    float z = 1. / inverseZ(depth);
    vec2 ndc = (sampleAt / size - .5) * 2. / uForestScale;
    vec2 ray = (ndc - uProjection.zw) / uProjection.xy - uParallax.zw;
    ray.y -= meadowTilt(uWin.w) / F;
    vPos = vec3(ray,1.) * z + vec3(0.,meadowEye(uWin.w),0.);
    if (tag == 253. || tag == 254.) {
      float height = tag == 254. ? m.r : m.b;
      float gust = gustAt(m.a * (6.2831853 / .55),0.) - .5;
      // Reprojection hides motion between needles inside a texel. Give
      // the middle boughs a larger share of tip travel, keeping the trunk
      // fixed. Grass retains the vertex shader's quadratic response.
      float rest = 1. - height;
      float reach = tag == 254. ? (1. - rest * rest * rest) * .68 : height * height * .34;
      vec2 shift = WIND * reach * gust;
      vPos.xz += shift;
      vec2 motion = focal * rate * (vec2(shift.x,0.) - ray * shift.y) / vPos.z;
      // Keep the footprint inside the gather at very high pixel densities.
      motion /= max(1.,length(motion));
      // Ensure that separating tips still have a sample to fill the gap.
      weight = max(.01 * weight,movingWeight(sampleAt - centre + motion));
    }
    weightSum += weight;
    vec2 oct = 2. * s.rg - 1.;
    vN = vec3(oct.x,1. - abs(oct.x) - abs(oct.y),oct.y);
    vN.xz -= sign(vN.xz) * max(0.,-vN.y);
    vN = normalize(vN);
    vec4 color;
    if (tag >= 254.) {
      vData = vec4(m.r,2.25 * m.g - 1.,m.b,tag == 255. ? m.a : 0.);
      color = needles();
    } else if (tag == 253.) {
      color = blades(m.rg,m.b,s.b);
    } else {
      color = terrain(m,s.b,tag);
    }
    total += color * weight;
    // A grazing sample should not mask live roofs or waterfalls.
    if (weight > strongest) {
      nearest = wall ? 1. : depth;
      strongest = weight;
      dominant = color;
    }
  }
  if (strongest == 0.) discard;
  gl_FragDepth = .5 + .5 * nearest;
  // Where two branches bend apart, fill missing coverage from the
  // dominant surface so the sky cannot flash through the hillside.
  outColor = (total + dominant * max(0.,.5 - weightSum)) / max(.5,weightSum);
}
`;
export const HOUSES = FRAG + `
void main() {
  vec3 n = normalize(vN);
  vec3 paint = mix(vData.rgb, vec3(.88,.91,.97), ss(.47,.81,n.y) * uWeatherEnv.y);
  float lamps = vData.w * max(uMisc.y, .34 * sunset());
  vec3 warm = vec3(1.65,.69,.175) * (lamps + .027 * uMisc.y * paint.r);
  float textureLight = .74 + .39 * vn((vPos.xz + vPos.y * vec2(.58,1.)) * .73);
  outColor = aerial(shade(paint * textureLight,n,.91,visibility(n)) + warm);
}
`;
export const WATER = FRAG + `
void main() {
  float t = vData.y, x = vData.x;
  vec2 flow = vec2(x * 4. + .18 * sin(t * 19.), sqrt(max(t,0.)) * 16. - uTime * 3.7);
  float froth = vn(flow);
  float stream = abs(x + .09 * sin(t * 13.) + .2 * (froth - .5));
  float core = ss(.58,.16,stream) * (.67 + .51 * froth) * ss(.89,.42,t);
  float spray = ss(1.,.1,abs(x)) * ss(.1,.96,t) * (.19 + 1.03 * fbm3(flow * .65));
  float alpha = min(1.,core + spray) * ss(1.,.87,t);
  float sun = visibility(vN);
  vec3 foam = uAmb * 1.94 + uKeyCol * .44 * sun;
  // Under moonlight the spray receives the same diffuse light as the wall.
  foam = mix(foam, shade(vec3(.76,.88,.98),vN,1.,sun), ss(.04,.93,uMisc.y));
  outColor = vec4(aerial(foam * (.89 + .36 * froth)).rgb,alpha);
}
`;

const KNOLL = HEADER + STAGE_WEATHER_UNIFORMS + MEADOW_TERR_GLSL + `
vec3 pDeep, pMid, pCrest, pGold, pSnow, pLane, pKey, pSky, pMist, pSlate;
vec4 pSeason;
uniform float uSpring;
` + MEADOW_PALETTE_GLSL + `
void lookoutPalette() {
  meadowPalette();
  pDeep *= 1. + uSpring * vec3(.48,.28,.07);
  pMid *= 1. + uSpring * vec3(.39,.26,.71);
  pCrest *= 1. + uSpring * vec3(.02,.16,.94);
  pGold *= 1. + uSpring * vec3(-.14,.12,1.48);
}
`;
export const LOOKOUT = KNOLL + `
layout(location=0) in vec2 aRoot;
out vec3 vColor;
void main() {
  lookoutPalette();
  vColor = knollCol(aRoot);
  vec3 p = vec3(aRoot.x, meadowH(aRoot), aRoot.y);
  gl_Position = projectWin(p, meadowCam(uWin.w), meadowTilt(uWin.w), ZNEAR, ZFAR);
}
`;

// The lookout uses the meadow's five-triangle blade. Fold its two
// shoulders towards the tip and catch the light on just the facing edge.
export const LOOKOUT_GRASS = KNOLL + MEADOW_WIND_GLSL + `
layout(location=0) in vec3 aVert;
layout(location=1) in vec4 aPos;
layout(location=2) in vec4 aVar;
out vec3 vColor;
void main() {
  lookoutPalette();
  float t = aVert.y, hue = aVar.z, seed = aVar.w, dist = aPos.y;
  vec2 root = aPos.xy;
  vec3 eye = meadowCam(uWin.w);
  float melt = ss(2.8,8.,dist - 4.2 * uWin.w + 2.4 * (hue - .5) - 5.2 * ss(.8,.98,hue));
  float height = aPos.z * (1. + .5 * uWin.w) * (1. - melt) * (1. - .45 * pSeason.y);
  float width = aPos.w * (1. + .12 * dist) * (1. - .45 * melt) * (1. - t * (.97 - .39 * seed));
  float along = windAlong(root), gust = gustAt(along,root.x);
  float flutter = sin(uTime * 3.8 + seed * 28. + along * 1.8);
  float bend = (aVar.y + .22 + .24 * pSeason.x + .52 * gust + .039 * flutter) * t * t;
  vec2 right = vec2(cos(aVar.x),-sin(aVar.x)), face = vec2(-right.y,right.x);
  vec3 p = vec3(root.x,meadowH(root) - .03 + height * t * max(.45,1. - .32 * bend * bend),dist);
  p.xz += right * (aVert.x * width + (.5 - seed) * height * .18 * t * t)
        + face * (aVert.z * width * .42 + bend * height * .35) + WIND * (bend * height * .72);

  vec3 alb = mix(pDeep * mix(.62,1.10,pSeason.x), mix(pMid,pCrest,.35 * hue),ss(.05,.70,t));
  alb = mix(alb,mix(pCrest,pGold,.5 * hue),.62 * ss(.55,1.,t));
  float frost = max(pSeason.x * .34 * ss(.30,1.,t),pSeason.y * (.62 + .30 * t));
  alb = mix(alb,pSnow,frost);
  float side = .5 + .5 * dot(normalize(vec3(face.x,.9,face.y)),uKeyDir);
  vec3 col = alb * groundLight(t * (.30 + .62 * side) + .26 * ss(2.,8.,dist) + .10 * pSeason.x,.92);
  float back = max(dot(normalize(p - eye),uKeyDir),0.);
  float rim = max(0.,dot(right,uKeyDir.xz) * aVert.x);
  float tip = ss(.42,1.,t) * (.13 + .58 * seed) + .94 * aVert.z * rim;
  col += pKey * alb * (t * t * (.25 + 1.5 * back * back * back) + tip * (1. - uMisc.y) * ss(8.,4.,dist)) * (1. - frost);
  vColor = air(mix(col,knollCol(root),max(melt,.85 * ss(.36,0.,t))),pMist,dist);
  gl_Position = projectWin(p,eye,meadowTilt(uWin.w),ZNEAR,ZFAR);
}
`;

// Open the existing cups into crocuses and primroses above the grass.
// The same stem motion and dormancy as the meadow keep them out of snow.
export const FLOWERS = KNOLL + MEADOW_WIND_GLSL + `
layout(location=0) in vec3 aVert;
layout(location=1) in vec4 aPos;
layout(location=2) in vec4 aVar;
out vec3 vColor;
void main() {
  meadowPalette();
  float elev = uWin.w;
  vec2 xz = aPos.xy;
  float gust = gustAt(windAlong(xz),xz.x);
  // The blades draw down towards the crest. Lower the far flowers with
  // them so there is always grass beneath the cup to hide its stem.
  float near = 1. - ss(3.6,6.7,xz.y + .34 * aVar.z);
  float lift = uSpring * ((.78 * aPos.z + .072 + .048 * aVar.z) * near - aPos.z);
  float bend = .14 + .34 * gust + .06 * sin(uTime * 3.1 + aVar.z * 20.);
  float sway = bend * aPos.z;
  float c = cos(aVar.x), s = sin(aVar.x);
  float bloom = (1. - pSeason.x) * (1. - .75 * pSeason.z) * (1. - ss(4.5,8.,xz.y - 2.5 * elev));
  bloom *= 1. + uSpring * (.34 + .57 * aVar.z);
  // Widen the petal bases and vary the inclination of each cup.
  vec3 p = vec3(aVert.x * c - aVert.z * s,aVert.y,aVert.x * s + aVert.z * c) * aPos.w * bloom;
  p.xz *= 1. + .42 * uSpring * (1. - step(.6,length(aVert.xz)));
  p.y += uSpring * (p.z * (.09 + .39 * aVar.z) + .27 * s * p.x);
  vec3 wp = vec3(xz.x + WIND.x * sway + p.x,meadowH(xz) + aPos.z + p.y,xz.y + WIND.y * sway + p.z);
  // Offset the bloom vertically so opening it leaves the meadow wind unchanged.
  wp.y += lift;
  float k = aVar.y;
  vec3 petal = k < .48 ? vec3(.42,.30,.72) : k < .80 ? vec3(.86,.66,.12) : vec3(.80,.78,.72);
  petal = mix(vec3(.80,.60,.12),petal,ss(.18,.45,length(aVert.xz)));
  petal *= 1. + uSpring * vec3(.75,.72,.98);
  vColor = petal * (.65 + .35 * clamp(aVert.y * 2.5 + .5,0.,1.)) * groundLight(.62,.9);
  gl_Position = projectWin(wp,meadowCam(elev),meadowTilt(elev),ZNEAR,ZFAR);
}
`;
