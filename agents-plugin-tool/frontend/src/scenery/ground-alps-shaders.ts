import { GL3_COMMON_HEADER as HEADER, GL3_FRAG_HELPERS as FINISH } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';
import { MEADOW_TERR_GLSL, MEADOW_WIND_GLSL, MEADOW_PALETTE_GLSL } from '../companion-stage/shader-meadow.ts';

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
  float angle = 6.283 * id + t * (2.0 + 3.6 * aVar.z);
  vec2 spoke = mat2(cos(angle),sin(angle),-sin(angle),cos(angle)) * aVert.xz;
  float needle = hash21(spoke * 14.15 + vec2(t, id));
  float bend = gustAt(windAlong(aTree.xz),aTree.x);
  vec2 sway = WIND * (.13 + .41 * bend) + vec2(.7 * aVar.z - .35, id - .5);
  vec3 p = aTree.xyz;
  p.xz += spoke * radius * (.77 + .47 * needle) + t * t * sway;
  p.y += aTree.w * (t + .033 * (needle - .5) * length(spoke));
  vN = normalize(vec3(spoke.x, .23 + .31 * needle, spoke.y));
  vData = vec4(t, aVert.w, id, aVar.w);
  place(p);
}
`;
export const TUSSOCK = VERT + MEADOW_WIND_GLSL + `
layout(location=0) in vec3 aBlade;
layout(location=1) in vec4 aRoot;
layout(location=2) in vec4 aSlope;
void main() {
  float t = aBlade.y, tuft = aBlade.z;
  float a = aRoot.w * 6.283 + tuft * 2.4;
  vec2 dir = vec2(cos(a),sin(a));
  float gust = gustAt(windAlong(aRoot.xz),aRoot.x);
  vec3 p = aRoot.xyz;
  p.xz += dir * ((.13 + .3 * t) * tuft + aBlade.x * .105);
  p.xz += WIND * t * t * (.12 + .34 * gust);
  p.y += (.4 + .41 * aSlope.w - .1 * abs(tuft)) * t - .09;
  vN = normalize(aSlope.xyz + vec3(dir.x,0.,dir.y) * .18);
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

export const TERRAIN = FRAG + MEADOW_WIND_GLSL + `
in vec2 vBand;
void main() {
  vec3 n = normalize(vN);
  vec2 p = vPos.xz;
  float y = vPos.y, up = n.y, forest = vData.x;
  float sunny = visibility(n);
  // Beds dip into the valley. Erosion streaks cut vertically across them.
  float h = y + .19 * p.y + 19. * vn(p * .011);
  vec2 cut = vec2(p.y + .07 * y + 6. * vn(vec2(p.y/70.,y/90.)), y);
  float joint = fbm3(cut * vec2(.056,.005));
  float bed = vn(vec2(p.y * .014, h * .084));
  float split = ss(.22,.025,bed) * ss(.34,.75,joint);
  float grain = vn((p + vec2(.66,.88) * y) * .42);
  float chalk = .51 * joint + .26 * bed + .23 * grain;
  float runoff = ss(.42,.19, joint) + .52 * (1. - vData.y);
  float iron = ss(.29,.73, vn(vec2(cut.x * .008, h * .013)) + .26 * (grain - .5));
  vec3 limestone = mix(vec3(.46,.508,.544),vec3(.71,.538,.355),iron);
  vec3 stone = mix(limestone,vec3(.083,.104,.126),min(1.,runoff)) * (.6 + .97 * chalk - .42 * split);
  float lichen = ss(.17,.6,up) * ss(.32,.59,joint) * ss(.7,.27,bed);
  stone = mix(stone,vec3(.18,.201,.054),lichen * ss(1530.,457.,y));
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
  vec3 grass = mix(vec3(.097,.258,.029),vec3(.53,.71,.084),ss(.16,.88,light));
  grass *= .88 + .19 * grain + .14 * sweepAt(windAlong(p),windAcross(p));
  grass *= uSeasonTint.rgb;
  vec3 albedo = mix(stone,grass,turf);
  albedo = mix(albedo,vec3(.036,.116,.041),ss(.08,.86,forest));
  float lane = 1. - ss(3., 5. + .4 * fwidth(vData.w),abs(vData.w));
  float river = 1. - ss(5., 7. + .35 * fwidth(vData.z),abs(vData.z));
  albedo = mix(albedo,vec3(.55,.44,.31),lane);
  albedo = mix(albedo,vec3(.14,.415,.51) * (.78 + grain * .68),river);
  albedo *= 1. - .26 * uWeatherEnv.x;
  // Snow fills hollows and gentler faces first. Steep arêtes stay bare.
  float cap = ss(1210.,1790.,y + (up - .57) * 845. + (joint - .5) * 280.);
  float cornice = ss(.13,.41,1. - vData.y) * ss(870.,1500.,y) * ss(.32,.71,up);
  float snow = max(max(cap * ss(.32,.62,up),cornice),uWeatherEnv.y * ss(.13,.73,up));
  albedo = mix(albedo,vec3(.93,.98,1.05),snow);
  outColor = aerial(shade(albedo,n,vData.y,sunny));
}
`;

export const SWARD = FRAG + `
void main() {
  vec3 n = normalize(vN);
  vec3 base = mix(vec3(.064,.186,.032), vec3(.205,.357,.053),vData.y);
  vec3 tip = mix(vec3(.285,.58,.089),vec3(.65,.74,.097),vData.z);
  vec3 grass = mix(base,tip,ss(.0,.93,vData.x)) * uSeasonTint.rgb;
  grass = mix(grass * (.86 + .22 * vData.w),vec3(.86,.92,.97),uWeatherEnv.y);
  outColor = aerial(shade(grass,n,.72 + .28 * vData.x,visibility(n)));
}
`;
export const NEEDLES = FRAG + `
void main() {
  vec3 n = normalize(vN);
  float t = vData.x, id = vData.z;
  float foliage = ss(.05,1.,t);
  float sun = visibility(n);
  vec3 pine = mix(vec3(.023,.112,.052),vec3(.148,.314,.059),id * id);
  pine *= uSeasonTint.rgb * (.68 + foliage * 1.07) * (.48 + .7 * vData.y);
  pine = mix(pine, vec3(.83,.87,.93), uWeatherEnv.y * ss(.39,1.,n.y));
  if (vData.y < 0.) pine = vec3(.091,.053,.03);
  vec3 col = shade(pine,n,.58 + .42 * t,sun);
  outColor = aerial(col);
}
`;
export const HOUSES = FRAG + `
void main() {
  vec3 n = normalize(vN);
  vec3 paint = mix(vData.rgb, vec3(.88,.91,.97), ss(.47,.81,n.y) * uWeatherEnv.y);
  outColor = aerial(shade(paint,n,.85,visibility(n)));
}
`;
export const WATER = FRAG + `
void main() {
  float t = vData.y, x = vData.x;
  float flow = vn(vec2(x * 3. + .21 * sin(t * 19.), sqrt(max(t,0.)) * 16. - uTime * 3.7));
  float alpha = ss(1.,.07,abs(x + .14 * sin(t * 13.))) * (.69 + .47 * flow) * ss(1.,.68,t);
  vec3 spray = uAmb * 1.68 + uKeyCol * .34 * visibility(vN);
  outColor = vec4(aerial(spray).rgb,alpha);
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
