import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from '../companion-stage/shader-common.ts';
import { MEADOW_TERR_GLSL } from '../companion-stage/shader-meadow.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';

// The long axis of the lake points just north of the evening sun.
export const HEADING = .215;
const CAMERA = MEADOW_TERR_GLSL + `
uniform vec4 uIce;
uniform highp int uPass;
const float mirrorScale = .934;
vec4 lakeProject(vec3 p) {
  if (uPass == 1) p.y = -p.y;
  vec4 clip = projectWin(p,meadowCam(uWin.w),meadowTilt(uWin.w),.75,18000.);
  if (uPass == 1) clip.xy *= mirrorScale;
  return clip;
}
`;
const LIGHT = `
vec3 sunSpace(vec3 p) {
  vec3 right = normalize(vec3(uKeyDir.z,0.,-uKeyDir.x));
  vec3 up = cross(uKeyDir,right);
  vec3 v = p - vec3(0.,0.,9.);
  return vec3(dot(v,right)/14.,dot(v,up)/12.,-dot(v,uKeyDir)/35.);
}
vec3 plan(vec3 p) { return vec3(p.x/10.,(p.z-9.)/10.,-p.y); }
`;
const COLOUR = `
out vec4 outColor;
float dusk() { return ss(.54,.16,uKeyDir.y)*(1.-uMisc.y); }
vec3 skylight() {
  return mix(uAmb, uAmb.g * vec3(1.03,1.39,2.39), dusk()*.84);
}
vec3 expose(vec3 col) {
  // Preserve the shoulder of snow and the thin amber edge of the cloud bank.
  vec3 radiance = max(col,vec3(0.));
  return pow(aces(radiance*(.91+.17*dusk()+.31*uMisc.y)),vec3(.91-.10*uMisc.y));
}
vec4 outputLight(vec3 col) {
  if (uPass == 1) return vec4(max(col,0.)/(1.+max(col,0.)),1.);
  vec2 q = (gl_FragCoord.xy / uRes - vec2(.5,.54)) * vec2(1.,.92);
  vec3 colour = expose(col + uWeatherEnv.w * vec3(.29,.35,.48));
  colour *= 1.-.135*ss(.32,.8,length(q));
  return vec4(colour + (hash21(gl_FragCoord.xy)-.5)/255.,1.);
}
`;

export const SKY = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + CAMERA + COLOUR + `
uniform vec2 uMirrorSize;
void main() {
  vec2 q = viewQ();
  if (uPass == 1) {
    vec2 fc = ((gl_FragCoord.xy/uMirrorSize-.5)/mirrorScale+.5)*uRes;
    q = vec2((fc.x-.5*uWin.x)/uWin.y,fc.y/uWin.y-HOR);
  }
  vec3 ray = viewRay(q + F*uParallax.zw,meadowTilt(uWin.w));
  if (uPass == 1) ray.y = -ray.y;
  const float c = cos(${HEADING}), s = sin(${HEADING});
  ray.xz = mat2(c,-s,s,c) * ray.xz;
  vec3 dir = vec3(ray.xy,-ray.z);
  float sun = max(0.,dot(dir,uSunDir)), h = max(0.,ray.y);
  vec4 baked = sampleBakedSkyRGBA(dir);
  float cirrus = ss(.26,.42,h)*ss(.35,.08,baked.a)*(1.-uAtmosphereExt.y);
  vec3 clear = cloudSkyGradient(dir,sun);
  vec3 sky = max(vec3(0.),mix(baked.rgb,clear,cirrus))*max(.25,uSkyTint.w);
  float low = dusk() * (1.-.85*uAtmosphereExt.y);
  // Low layers are already in the range shadow as the high ice clouds light up.
  vec3 cool = mix(vec3(.37,.51,.74),vec3(.096,.21,.51),ss(.09,.72,h));
  float amber = exp(-h*6.4)*(.09+.91*pow(sun,6.));
  vec3 twilight = mix(cool,vec3(1.61,.64,.265),amber);
  vec3 cloud = sky * vec3(.66,.77,.95);
  float high = ss(.051,.268,h);
  vec3 tint = mix(vec3(.32,.28,.48),vec3(1.26,.68,.65),high);
  twilight += cloud * (.32+.22*high) + tint*(.06+.71*high)*baked.a;
  twilight += vec3(1.25,.42,.094)*pow(sun,36.)*exp(-h*6.);
  float band = h+.034*ray.x+.009*vn(ray.xz*8.);
  twilight += vec3(1.07,.24,.016)*pow(sun,6.)*exp(-abs(band-.054)*58.);
  twilight += vec3(.22,.23,.21)*pow(sun,6.)*high;
  vec2 plane = ray.xz / (h+.041) + .00021*uWindVec.xy*uTime;
  vec2 streak = vec2(plane.x+.66*plane.y,plane.y-.15*plane.x);
  float shear = fbm4(streak*vec2(.8,1.45));
  float vapour = fbm4(streak*vec2(2.4,4.2)+shear*3.1);
  float strands = fbm3(streak*vec2(4.8,14.)-vapour*4.3);
  float veil = ss(.34,.75,.39*shear+.43*vapour+.18*strands)*high;
  float deck = ss(.39,.68,shear+.28*(vapour-.5))*ss(.067,.13,h);
  twilight *= 1.-.29*deck;
  twilight += vec3(.061,.093,.18)*deck;
  twilight += vec3(.71,.55,.35)*ss(.13,.34,h)*ss(.3,.85,sun)*ss(.26,.58,vapour);
  twilight += vec3(1.04,.83,.71)*veil*(.11+1.23*pow(sun,3.));
  sky = mix(sky,twilight,low);
  sky = mix(uStageFog.rgb,sky,ss(-.025,.062,h));
  outColor = outputLight(sky);
  gl_FragDepth = 1.;
}
`;

export const SHORE_VERT = GL3_COMMON_HEADER + CAMERA + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec3 aNormal;
out vec3 vPos, vNormal;
void main() {
  vPos = aPos;
  vNormal = aNormal;
  gl_Position = lakeProject(aPos);
}
`;
const FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + STAGE_WEATHER_UNIFORMS + CAMERA + COLOUR;

export const SHORE_FRAG = FRAG + `
in vec3 vPos, vNormal;
void main() {
  if (vPos.y < 0.) discard;
  vec3 n = normalize(vNormal);
  float h = vPos.y, low = dusk(), z = length(vPos);
  float veins = fbm3(vec2(vPos.x*.023+h*.013, vPos.z*.005));
  float wall = ss(.26,.79,abs(n.x)+.35*abs(n.z)+.24*(veins-.54));
  float snow = ss(43.,210.,h+58.*veins-48.*uIce.z)*(1.-wall*.88);
  float sun = max(0.,dot(n,uKeyDir));
  float spill = clamp(n.y+.21*n.x,.21,1.);
  vec3 rock = mix(vec3(.041,.091,.146),vec3(.14,.204,.25),veins);
  vec3 surface = mix(rock,vec3(.77,.88,1.06), snow);
  vec3 col = surface * (skylight() * (.24+.65*spill)
    + mix(uKeyCol,uKeyCol.g*vec3(1.,1.,1.15),.65*low)*sun*.19);
  float valley = 1.-ss(0.,310.,h);
  float density = (.000054+.000069*valley)*uStageFog.w/.003 + .00009*uAtmosphereExt.y + .0009*uAtmosphereExt.x;
  vec3 distant = mix(skylight()*vec3(.66,1.05,1.34), uStageFog.rgb, .12+.14*valley);
  distant = mix(distant,vec3(.21,.399,.66),low*.43*(1.-uAtmosphereExt.y));
  distant = mix(distant,uStageFog.rgb,ss(.0,.87,uAtmosphereExt.x));
  col = mix(col,distant,1.-exp(-density*z));
  outColor = outputLight(col);
}
`;

// Main, mirror, key depth and overhead height passes use the same displaced
// positions. Melt around each original centre. No re-seeding across seasons.
export const ICE_VERT = GL3_COMMON_HEADER + CAMERA + LIGHT + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec3 aNormal;
layout(location=2) in vec4 aCell;
layout(location=3) in vec4 aData;
out vec3 vPos, vNormal;
out vec4 vData;
out float vSeed;
void main() {
  float radius = aCell.z, seed = aCell.w;
  vec2 d = aPos.xz - aCell.xy;
  float nearBank = ss(10.,3.,aCell.y);
  float erosion = uIce.z*(1.42-.58*nearBank+.55*seed-.42*ss(.10,.48,radius));
  float scale = max(0.,1.-erosion-uIce.w*(.31+.63*seed+.41*(1.-nearBank)));
  vec2 pancake = radius * aData.w * d / max(.00001,length(d));
  d = mix(d,pancake,.88*uIce.w);
  float thickness = max(.04,1.-.89*uIce.w-.47*uIce.z-.83*uIce.x);
  thickness *= .86+.14*uIce.y;
  float rim = ss(.71,.95,aData.w)*.009*uIce.w*ss(.02,.21,scale);
  float y = aPos.y*thickness*ss(0.,.24,scale) + rim - .005*(1.-ss(.01,.14,scale));
  // Bury the last ridges progressively under the continuous winter cover.
  float bank = ss(.09,.38,aCell.z)*ss(.0,.46,aCell.x/aCell.y+.2);
  y -= ss(.78,1.,uIce.x)*(.022-.013*bank);
  vec2 xz = aCell.xy + scale*d;
  vPos = vec3(xz.x,y,xz.y);
  vNormal = vec3(aNormal.x*thickness,aNormal.y*max(scale,.01),aNormal.z*thickness);
  vData = aData;
  vSeed = seed;
  if (uPass == 2) gl_Position = vec4(sunSpace(vPos),1.);
  else if (uPass == 3) gl_Position = vec4(plan(vPos),1.);
  else gl_Position = lakeProject(vPos);
}
`;
export const DEPTH = '#version 300 es\nprecision highp float;\nvoid main() {}';

const CONTACT = LIGHT + `
uniform highp sampler2DShadow uShadow;
uniform highp sampler2D uHeight;
float directAt(vec3 p, vec3 n) {
  vec3 uv = sunSpace(p+.009*n);
  float w = ss(1.,.86,max(abs(uv.x),abs(uv.y)));
  uv = .5*uv + vec3(.5,.5,.49985);
  vec2 d = vec2(.00049,0.);
  float vis = texture(uShadow,uv);
  vis += texture(uShadow,uv+d.xyy)+texture(uShadow,uv-d.xyy);
  vis += texture(uShadow,uv+d.yxy)+texture(uShadow,uv-d.yxy);
  return mix(1.,vis*.2,w);
}
// Integrate the solid angle of nearby raised edges. The shorter taps keep
// the wet contact line dark under both diffuse light and the low sun.
float occlusion(vec3 p, vec3 n) {
  vec2 q = plan(p+.006*n).xy;
  float bound = ss(1.,.9,max(abs(q.x),abs(q.y)));
  vec2 d = vec2(.00082,0.);
  float ao = 0.;
  for (int i=0;i<20;i++) {
    float h = 1.-2.*texture(uHeight,q*.5+.5+d).r;
    float range = length(d)*20.;
    ao += ss(.0,1.24,(h-p.y-.005)/range);
    d = mat2(-.832,.762,-.762,-.832)*d;
  }
  return clamp(1.-ao*.077*bound,.17,1.);
}
`;

export const ICE_FRAG = FRAG + CONTACT + `
in vec3 vPos, vNormal;
in vec4 vData;
in float vSeed;
void main() {
  if (vPos.y < 0.) discard;
  vec3 n = normalize(vNormal);
  float wet = ss(.022,.001,vPos.y)*(1.-uIce.x);
  float sun = directAt(vPos,n), ao = occlusion(vPos,n);
  float low = dusk(), up = max(0.,n.y);
  vec2 p = vPos.xz + vec2(vSeed*3.,-vSeed);
  float crystal = vn(p*147.);
  float flakes = fbm3(p*19.);
  float wind = fbm3(vec2(p.x*3.3+p.y,p.y*13.4));
  float cover = vData.x + .33*uIce.x - .46*uIce.w - .41*uIce.z + .28*uWeatherEnv.y;
  float frost = ss(.27,.71,cover + .35*(wind-.5) + .33*(flakes-.5));
  float snow = frost*ss(.11,.83,vData.z + .35*(flakes-.5));
  snow = mix(snow,1.,uIce.x*uIce.x);
  float ndl = max(0.,dot(n,uKeyDir));
  vec3 key = mix(uKeyCol,vec3(uKeyCol.g),low*.42)*sun;
  vec3 soft = skylight() * (.51+.65*up+.19*uAtmosphereExt.y) * (1.+.52*low);
  vec3 cap = vec3(.87,.94,1.04)*(soft*ao+key*ndl*(.154-.023*low));
  cap *= .95 + .061*wind+.045*crystal+.025*(flakes-.5);
  float seam = fbm3(vec2((p.x+.74*p.y)*49.+vPos.y*9.,vPos.y*64.));
  float split = fbm3(p*vec2(16.,29.)+vec2(14.,52.)*vPos.y);
  float facet = ss(.31,.73,split+.37*(seam-.5));
  float glaze = (1.-snow)*ss(.41,.84,vData.z);
  vec3 eye = meadowCam(uWin.w);
  if (uPass == 1) eye.y = -eye.y;
  vec3 view = normalize(eye-vPos);
  float grazing = pow(1.-abs(clamp(dot(view,n),-1.,1.)),4.);
  float scatter = (.46+.76*vData.y+.23*seam) * (.87+.13*up);
  vec3 glass = skylight() * vec3(.2,.62,.76) * scatter;
  float transmitted = max(0.,dot(-n,uKeyDir));
  glass += vec3(.036,.102,.134)*transmitted*(.35+.65*sun)*(1.-uMisc.y);
  glass += skylight()*vec3(.26,.32,.23)*ss(.54,.86,vData.y)*(.76+.35*facet);
  glass *= .79+.31*facet;
  // Blue light transmitted through the side gives way to the colour of
  // the cloud deck on a wet, upward-facing plane.
  vec3 lacquer = mix(skylight()*vec3(.45,.59,.72),uStageFog.rgb,.13*low);
  glass = mix(glass,lacquer,glaze*.88);
  glass += uAmb*vec3(.49,.57,.72)*(.17+grazing)*up;
  glass += key*(.035+.07*up)*ndl*vec3(.46,.74,.92);
  glass += skylight()*vec3(.08,.26,.37)*ss(.63,.83,seam)*vData.y*(1.-glaze);
  glass *= (.55+.45*ao)*(1.-wet*.42);
  float rime = ss(.41,.88,facet)*ss(.6,.94,vData.y);
  vec3 col = mix(glass,cap,max(snow,.51*rime*cover));
  vec3 crust = skylight()*(.79+.21*up+.06*flakes)
    + uKeyCol*sun*max(.0,.75*uKeyDir.y+.25*ndl)*.20;
  col = mix(col,crust*mix(.8,1.,ao),uIce.x);
  col *= .89+.11*ao;
  float haze = 1.-exp(-vPos.z*(.00068+.004*uAtmosphereExt.x));
  outColor = outputLight(mix(col,uStageFog.rgb,haze));
}
`;

export const LAKE_HEADER = FRAG + CONTACT;
