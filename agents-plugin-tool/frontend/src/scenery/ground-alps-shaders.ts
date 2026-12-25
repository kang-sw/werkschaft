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
vec3 towardsSun(vec3 point, vec2 span) {
  vec3 across = normalize(vec3(uKeyDir.z, 0., -uKeyDir.x));
  vec3 up = cross(uKeyDir, across);
  vec3 d = point - vec3(0.,0.,span.x);
  return vec3(dot(d, across)/span.y, dot(d, up)/span.y, -dot(d, uKeyDir)/23000.);
}
`;

const VERT = HEADER + MEADOW_TERR_GLSL + LIGHT + `
uniform vec2 uShadowSpan;
out vec3 vPos, vN;
out vec4 vData;
void place(vec3 p) {
  vPos = p;
  if (uShadowSpan.y > 0.) gl_Position = vec4(towardsSun(p, uShadowSpan), 1.);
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
export const SPRUCE = VERT + MEADOW_WIND_GLSL + `
layout(location=0) in vec4 aVert;
layout(location=1) in vec4 aTree;
layout(location=2) in vec4 aVar;
void main() {
  float t = aVert.y, id = aVar.y, radius = aVar.x;
  float twist = hash21(aTree.xz);
  float angle = 6.283 * id + t * (2.0 + 3.6 * twist);
  vec2 spoke = mat2(cos(angle),sin(angle),-sin(angle),cos(angle)) * aVert.xz;
  float needle = hash21(spoke * 14.15 + vec2(t, id));
  float bend = gustAt(windAlong(aTree.xz),aTree.x);
  vec2 sway = WIND * (.13 + .41 * bend) + vec2(.7 * twist - .35, id - .5);
  vec3 p = aTree.xyz;
  p.xz += spoke * radius * (.77 + .47 * needle) + t * t * sway;
  p.y += aTree.w * (t + .033 * (needle - .5) * length(spoke));
  float distant = ss(505., 1860., aTree.z);
  vec3 crown = normalize(vec3(spoke.x, .23 + .31 * needle, spoke.y));
  vec3 slope = vec3(aVar.z,sqrt(max(.04,1. - dot(aVar.zw,aVar.zw))),aVar.w);
  vN = mix(crown, slope, .82 * distant);
  vData = vec4(t, aVert.w, id, distant);
  place(p);
}
`;
export const TUSSOCK = VERT + MEADOW_WIND_GLSL + `
layout(location=0) in vec3 aBlade;
layout(location=1) in vec4 aRoot;
layout(location=2) in vec4 aSlope;
void main() {
  float t = aBlade.y, tuft = aBlade.z;
  float a = hash21(aRoot.xz) * 6.283 + tuft * 2.4;
  vec2 dir = vec2(cos(a),sin(a));
  float gust = gustAt(windAlong(aRoot.xz),aRoot.x);
  vec3 p = aRoot.xyz;
  p.xz += dir * ((.13 + .3 * t) * tuft + aBlade.x * .105);
  p.xz += WIND * t * t * (.12 + .34 * gust);
  p.y += (.4 + .41 * aSlope.w - .1 * abs(tuft)) * t - .09;
  vN = normalize(aSlope.xyz + vec3(dir.x,0.,dir.y) * .07);
  vData = vec4(t, aRoot.w, aSlope.w, gust);
  place(p);
}
`;
export const FALL = VERT + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec2 aUv;
void main() { vN = vec3(0.,1.,0.); vData = vec4(aUv, 0., 0.); place(aPos); }
`;
export const DEPTH = '#version 300 es\nprecision highp float;\nvoid main() {}';

const FRAG = HEADER + STAGE_WEATHER_UNIFORMS + FINISH + LIGHT + `
in vec3 vPos, vN;
in vec4 vData;
out vec4 outColor;
uniform highp sampler2DShadow uValleyMap, uRangeMap;
uniform vec2 uValleySpan, uRangeSpan;
float visibility(vec3 n) {
  vec3 close = towardsSun(vPos + 1.6 * n, uValleySpan);
  float inner = 1. - ss(.86,.98,max(abs(close.x),abs(close.y)));
  vec3 farP = towardsSun(vPos + 5.5 * n, uRangeSpan);
  float farLight = texture(uRangeMap, farP * .5 + vec3(.5,.5,.49989));
  farLight = mix(farLight, 1., ss(.94, .99, max(abs(farP.x),abs(farP.y))));
  return mix(farLight, texture(uValleyMap, close * .5 + vec3(.5,.5,.499966)), inner);
}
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

// Keep the wet channels tied to the same hanging valleys as the water mesh.
const wetChannels = falls.map(({ side, z, width }) =>
  `ss(${(width * 4.8).toFixed(1)},${(width * 1.5).toFixed(1)},abs(p.y - ${z}. + 9. * (joint - .5)))` +
  ` * step(0.,${side}. * (p.x - ${axis(z).toFixed(1)}))`).join(' + ');

const TURF = MEADOW_WIND_GLSL + `
vec3 hillside(vec2 p, float growth) {
  float sweep = sweepAt(windAlong(p),windAcross(p));
  float tuft = vn(p * vec2(.039,.076));
  float comb = ss(585.,240.,p.y) * vn(vec2(windAlong(p) * .082,windAcross(p) * .28));
  float swath = ss(.18,.85,growth + .24 * (tuft - .5) + .17 * sweep - .24 * comb);
  return mix(vec3(.086,.235,.025),vec3(.54,.704,.084),swath) * uSeasonTint.rgb;
}
`;

export const TERRAIN = FRAG + TURF + `
in vec2 vBand;
void main() {
  vec3 n = normalize(vN);
  vec2 p = vPos.xz;
  float y = vPos.y, up = n.y, forest = vData.x;
  float sunny = visibility(n);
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
  float chalk = .37 * joint + .16 * bed + .31 * veins + .16 * grain;
  float seep = ss(.36,.13,joint + .21 * (runnel - .5)) + .61 * (1. - vData.y);
  float iron = ss(.22,.84, vn(vec2(cut.x * .008, h * .013)) + .19 * (grain - .5));
  vec3 limestone = mix(vec3(.338,.393,.415),vec3(.68,.572,.42),iron);
  vec3 stone = mix(limestone,vec3(.068,.095,.119),min(1.,seep)) * (.46 + 1.14 * chalk - .32 * split);
  float lichen = ss(.05,.48,up) * ss(.63,.25,joint) * ss(.81,.32,bed);
  float ledge = ss(.14,.37,up) * ss(.55,.23,runnel) * ss(.61,.37,bed) * ss(.4,.9,vBand.x);
  stone = mix(stone,vec3(.091,.171,.037),max(lichen,ledge) * ss(1530.,457.,y));
  float wet = clamp(${wetChannels},0.,1.) * ss(.0,.79,vBand.x);
  stone = mix(stone,vec3(.032,.066,.072) * (.42 + 1.4 * chalk),.92 * wet);
  stone *= mix(1.14,.58,ss(-40.,900.,y));
  float bench = ss(.0,-1.,vBand.x);
  float turf = ss(.27,.64,up + .13 * (chalk - .5) - .29 * vBand.x) * ss(1430.,750.,y - 225. * joint);
  turf = mix(turf, 1., bench * ss(1310.,880.,y) * ss(.0,.24,up));
  float scree = ss(.25,.84,vBand.y + .22 * (grain - .5));
  turf *= 1. - scree;
  stone = mix(stone,vec3(.375,.33,.243) * (.46 + grain), scree);
  float field = hash21(floor(vec2((vData.w + .14 * p.y) * .011,(p.y + .32 * p.x) * .008)));
  float bottom = ss(204.,135.,abs(vData.w));
  float growth = fbm3(p * .0084);
  float light = mix(growth,field,bottom * .62);
  vec3 grass = hillside(p, light);
  vec3 albedo = mix(stone,grass,turf);
  vec3 undergrowth = mix(vec3(.03,.098,.04),vec3(.098,.217,.05),growth);
  albedo = mix(albedo,undergrowth,ss(.08,.86,forest));
  float lane = 1. - ss(3., 5. + .4 * fwidth(vData.w),abs(vData.w));
  float river = 1. - ss(5., 7. + .35 * fwidth(vData.z),abs(vData.z));
  float spur = ss(60.,80.,p.x) * ss(236.,182.,p.x) * ss(485.,448.,p.y);
  float track = p.y - (387. + (p.x - 90.) * .27 + 4. * sin(.11 * p.x));
  float path = spur * ss(3.7,1.,abs(track));
  albedo = mix(albedo,vec3(.55,.44,.31),max(lane,.85 * path));
  albedo = mix(albedo,vec3(.14,.415,.51) * (.78 + grain * .68),river);
  albedo *= 1. - .26 * uWeatherEnv.x;
  // Snow fills hollows and gentler faces first. Steep arêtes stay bare.
  float cap = ss(1210.,1790.,y + (up - .57) * 845. + (joint - .5) * 280.);
  float cornice = ss(.13,.41,1. - vData.y) * ss(870.,1500.,y) * ss(.32,.71,up);
  float snow = max(max(cap * ss(.32,.62,up),cornice),uWeatherEnv.y * ss(.13,.73,up));
  albedo = mix(albedo,vec3(.93,.98,1.05),snow);
  outColor = aerial(shade(albedo,n,vData.y,sunny * mix(1.,vData.y,spur)));
}
`;

export const SWARD = FRAG + TURF + `
void main() {
  vec3 n = normalize(vN);
  float t = vData.x;
  vec3 root = hillside(vPos.xz,fbm3(vPos.xz * .0084));
  vec3 deep = root * vec3(.69,.84,.89);
  vec3 tip = mix(root,vec3(.68,.74,.124) * uSeasonTint.rgb,.32 + .22 * vData.z);
  vec3 blade = mix(deep,tip,ss(.12,.97,t)) * (.89 + .19 * vData.w);
  vec3 grass = mix(blade,root,.5 + .5 * ss(99.,332.,vPos.z));
  grass = mix(grass,vec3(.86,.92,.97),uWeatherEnv.y);
  outColor = aerial(shade(grass,n,(.9 + .1 * t) * vData.y,visibility(n) * vData.y));
}
`;
export const NEEDLES = FRAG + `
void main() {
  vec3 n = normalize(vN);
  float t = vData.x, id = vData.z, distant = vData.w;
  float foliage = ss(.05,1.,t);
  float sun = visibility(n);
  vec3 pine = mix(vec3(.023,.112,.052),vec3(.148,.314,.059),id * id);
  pine *= (.68 + foliage * 1.07) * (.48 + .7 * vData.y);
  // Broad changes of colour follow the stands, while individual crowns
  // still break the silhouette and catch light on their upper boughs.
  float grove = fbm3(vPos.xz * .009);
  vec3 canopy = mix(vec3(.023,.103,.046),vec3(.143,.279,.052),ss(.21,.86,grove));
  pine = mix(pine,canopy * (.83 + .36 * foliage),distant) * uSeasonTint.rgb;
  pine = mix(pine, vec3(.83,.87,.93), uWeatherEnv.y * ss(.39,1.,n.y));
  if (vData.y < 0.) pine = vec3(.091,.053,.03);
  vec3 col = shade(pine,n,mix(.58 + .42 * t,.91,distant),sun);
  outColor = aerial(col);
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
  vec3 foam = uAmb * 1.94 + uKeyCol * .44 * visibility(vN);
  outColor = vec4(aerial(foam * (.89 + .36 * froth)).rgb,alpha);
}
`;

export const LOOKOUT = HEADER + STAGE_WEATHER_UNIFORMS + MEADOW_TERR_GLSL + `
vec3 pDeep, pMid, pCrest, pGold, pSnow, pLane, pKey, pSky, pMist, pSlate;
vec4 pSeason;
` + MEADOW_PALETTE_GLSL + `
layout(location=0) in vec2 aRoot;
out vec3 vColor;
void main() {
  meadowPalette();
  vColor = knollCol(aRoot);
  vec3 p = vec3(aRoot.x, meadowH(aRoot), aRoot.y);
  gl_Position = projectWin(p, meadowCam(uWin.w), meadowTilt(uWin.w), ZNEAR, ZFAR);
}
`;
