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
// Keep the lookup basis paired with its depth map as uKeyDir moves.
uniform vec3 uShadowDir;
vec3 sunSpace(vec3 p) {
  vec3 right = normalize(vec3(uShadowDir.z,0.,-uShadowDir.x));
  vec3 up = cross(uShadowDir,right);
  vec3 v = p - vec3(0.,0.,9.);
  return vec3(dot(v,right)/14.,dot(v,up)/12.,-dot(v,uShadowDir)/35.);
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

// A perspective strip centred on the water plane. An angular horizontal
// axis covers the entire mesh, including the mirror's guard band. The
// vertical coordinate is height / forward range, measured from the lake.
const SHORE_VIEW = `
const float shoreAngle = 1.33;
const float shoreTop = .1;
const float shoreNear = 3000.;
`;
export const SHORE_VERT = GL3_COMMON_HEADER + SHORE_VIEW + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec3 aNormal;
out vec3 vPos, vNormal;
void main() {
  vPos = aPos;
  vNormal = aNormal;
  float x = atan(aPos.x / aPos.z) / shoreAngle;
  gl_Position = vec4(x * aPos.z, 2.*aPos.y/shoreTop - aPos.z, aPos.z - 2.*shoreNear, aPos.z);
}
`;

export const SHORE_FRAG = GL3_COMMON_HEADER + `
in vec3 vPos, vNormal;
out vec4 outColor;
void main() {
  float veins = fbm3(vec2(vPos.x*.023+vPos.y*.013, vPos.z*.005));
  outColor = vec4(normalize(vNormal).xz*.5+.5,veins,1.);
}
`;

const SHORE = SHORE_VIEW + `
uniform highp sampler2D uShore;
uniform highp sampler2D uShoreDepth;
vec2 shoreUV(vec2 slope) {
  return vec2(.5+.5*atan(slope.x)/shoreAngle,slope.y/shoreTop);
}
float shoreZ(vec2 uv, float fallback) {
  float d = textureLod(uShoreDepth,uv,0.).r;
  return d < 1. ? shoreNear/(1.-d) : fallback;
}
void resolveShore(vec2 slope) {
  // Reproject from the actual eye on either side of the mirror. Start
  // near the bank at the waterline and near the divide at the skyline.
  vec2 eye = meadowCam(uWin.w).xy;
  if (uPass == 1) eye.y = -eye.y;
  float guess = mix(5000.,8500.,ss(.0,.03,slope.y));
  float range = shoreZ(shoreUV(slope + eye/guess), guess);
  vec2 uv = shoreUV(slope + eye/range);
  if (uv.x < 0. || uv.x > 1.) return;
  range = shoreZ(uv,range);
  vec3 vPos = vec3(slope*range + eye,range);
  if (vPos.y < 0.) return;
  vec4 material = textureLod(uShore,uv,0.);
  if (uPass == 0 && slope.y > .002) {
    // Restore the ridge's subpixel coverage without filtering the face
    // twice. The mirror is already filtered by the water pass.
    vec2 pixel = vec2(.5/(shoreAngle*(1.+slope.x*slope.x)),1./shoreTop)/(F*uWin.y);
    vec2 d = vec2(.125,.375)*pixel, e = vec2(-.375,.125)*pixel;
    vec4 mean = .25*(textureLod(uShore,uv+d,0.) + textureLod(uShore,uv-d,0.)
                  + textureLod(uShore,uv+e,0.) + textureLod(uShore,uv-e,0.));
    material = mix(mean,material,ss(.72,1.,mean.a)*material.a);
  }
  if (material.a <= 0.) return;
  vec2 horizontal = material.rg * (2./material.a) - 1.;
  vec3 n = vec3(horizontal.x, sqrt(max(0.,1.-dot(horizontal,horizontal))), horizontal.y);
  float h = vPos.y, low = dusk(), z = length(vPos);
  float veins = material.b / material.a;
  float steep = abs(n.x) + .48*abs(n.z);
  float wall = ss(.155,.57,steep+.27*(veins-.51));
  float toe = ss(122.,15.,h);
  float snow = (1.-wall*.87)*(.98-.14*toe-.18*uIce.z);
  float sun = max(0.,dot(n,uKeyDir));
  float spill = clamp(n.y+.23*n.x,.21,1.);
  vec3 rock = mix(vec3(.036,.086,.143),vec3(.12,.19,.265),veins);
  vec3 surface = mix(rock,vec3(.91,1.,1.13),snow);
  vec3 col = surface * (skylight() * (.26+.71*spill)
    + mix(uKeyCol,uKeyCol.g*vec3(1.,1.,1.15),.74*low)*sun*(.135+.085*low));
  col *= .975+.086*veins-.26*toe*ss(.0,.14,steep);
  float valley = ss(410.,0.,h);
  float density = (.00003+.000052*valley)*uStageFog.w/.003 + .00009*uAtmosphereExt.y + .0009*uAtmosphereExt.x;
  vec3 distant = mix(skylight()*vec3(.68,.97,1.25),uStageFog.rgb,.15+.2*valley);
  distant = mix(distant,vec3(.201,.46,.73),low*.78*(1.-uAtmosphereExt.y));
  distant = mix(distant,uStageFog.rgb,ss(.0,.87,uAtmosphereExt.x));
  col = mix(col,distant,1.-exp(-density*z));
  // The same camera-space depth as the original mesh. The water pass
  // then covers the bank only where it crosses the ray first.
  gl_FragDepth = (18000./(18000.-.75))*(1.-.75/range);
  outColor = mix(outColor,outputLight(col),material.a);
}
`;

export const SKY = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + CAMERA + COLOUR + SHORE + `
uniform vec2 uMirrorSize;
uniform highp sampler2D uReflectedIce;
void main() {
  vec2 q = viewQ();
  if (uPass == 1) {
    // Composite before the water filters the mirror, keeping the
    // original subpixel contact between the ice and moving clouds.
    vec4 ice = texelFetch(uReflectedIce,ivec2(gl_FragCoord.xy),0);
    if (ice.a > 0.) {
      outColor = ice;
      gl_FragDepth = 1.;
      return;
    }
    vec2 fc = ((gl_FragCoord.xy/uMirrorSize-.5)/mirrorScale+.5)*uRes;
    q = vec2((fc.x-.5*uWin.x)/uWin.y,fc.y/uWin.y-HOR);
  }
  vec3 ray = viewRay(q + F*uParallax.zw,meadowTilt(uWin.w));
  if (uPass == 1) ray.y = -ray.y;
  vec2 slope = ray.xy / ray.z;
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
  if (slope.y > -.0005 && slope.y < shoreTop) resolveShore(slope);
}
`;

const FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + STAGE_WEATHER_UNIFORMS + CAMERA + COLOUR;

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
  // A raft of new ice expands as nearby pancakes weld together. Preserve
  // part of the original fracture and let the rim follow its eroded outline.
  float cluster = vn(aCell.xy*1.81);
  float loss = .49+.49*seed+.41*(1.-nearBank)-.44*ss(.38,.86,cluster);
  loss += nearBank*ss(.12,.45,radius)*.39;
  float erosion = uIce.z*(1.42-.52*nearBank+.62*seed-.37*ss(.10,.48,radius));
  float scale = max(0.,1.-erosion-uIce.w*loss);
  vec2 dir = d / max(.00001,length(d));
  float roll = .87+.29*vn(dir*1.82+seed*41.)+.16*(dir.x*dir.y);
  vec2 pancake = radius * aData.w * dir * roll;
  d = mix(d,pancake,(.54+.25*seed)*uIce.w);
  // The last grounded fragments lose their corners and melt faster
  // along pockets of weak ice. Vary retreat along the perimeter, with
  // the same radial retreat through the whole thickness of the wall.
  float thaw = ss(.45,1.,uIce.z);
  if (thaw > 0.) {
    float scallop = vn(dir*4.3+seed*26.);
    vec2 rounded = mix(d,pancake,.39)*(.56+.3*scallop);
    rounded.x += rounded.y*(.58-1.5*seed);
    rounded.y *= .54+.42*cluster;
    rounded *= .61+.39*ss(.0,.16,seed);
    d = mix(d,rounded,thaw);
  }
  float thickness = max(.04,1.-1.09*uIce.w-.47*uIce.z-.83*uIce.x);
  thickness *= .86+.14*uIce.y;
  float melt = ss(.0,.49,scale);
  float ridge = ss(.57,.91,aData.w)*ss(.45,.95,aData.y);
  float rim = ridge*(.009+.018*seed)*uIce.w*ss(.0,.33,scale)*ss(.0,.14,radius);
  float y = aPos.y*thickness*melt + rim - .005*(1.-ss(.01,.14,scale));
  y *= 1.-thaw*(.19+.25*ss(.54,1.,aData.w));
  // The pressure bank remains visible longest under the winter cover.
  float bank = ss(.09,.38,aCell.z)*ss(.0,.46,aCell.x/aCell.y+.2);
  y += ss(.72,1.,uIce.x)*(.038*bank-.024-.078*ss(9.,19.,aCell.y));
  vec2 xz = aCell.xy + scale*d;
  vPos = vec3(xz.x,y,xz.y);
  vNormal = vec3(aNormal.x*thickness,aNormal.y*max(scale,.01),aNormal.z*thickness);
  vNormal.xz -= dir*ridge*uIce.w*.18*aNormal.y;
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
  float wet = ss(.025,.001,vPos.y)*(1.-uIce.x);
  float sun = directAt(vPos,n), ao = occlusion(vPos,n);
  float low = dusk(), up = max(0.,n.y);
  vec2 p = vPos.xz + vec2(vSeed*3.,-vSeed);
  float crystal = vn(p*147.);
  float flakes = fbm3(p*19.);
  float wind = fbm3(vec2(p.x*3.3+p.y,p.y*13.4));
  // Wind cuts across neighbouring plates, stripping exposed crests
  // clean and leaving a thin broken skin of snow in their lee.
  vec2 drift = vec2(vPos.x-.22*vPos.z,vPos.z+.22*vPos.x);
  float scud = fbm3(drift*vec2(1.87,2.6)+vSeed);
  float scour = fbm4(drift*vec2(2.7,6.8)+.78*scud+.23*wind);
  float streak = vn(vec2(drift.x*3.6,drift.y*31.+2.5*scour));
  float cover = vData.x+.33*uIce.x-.81*uIce.w-.63*uIce.z+.28*uWeatherEnv.y;
  float film = cover+.31*(scour-.5)+.38*(scud-.5)+.12*(streak-.5)+.15*(flakes-.5);
  float frost = ss(.33,.825,film-.135*ss(.79,.99,vData.w));
  float snow = frost*ss(.58,.95,vData.z+.25*(flakes-.5));
  snow = mix(snow,1.,uIce.x*uIce.x);
  float rim = ss(.76,.97,vData.w)*ss(.43,.93,vData.y);
  snow = max(snow,uIce.w*rim*(.23+.32*wind+.19*flakes));
  float ndl = max(0.,dot(n,uKeyDir));
  vec3 key = mix(uKeyCol,vec3(uKeyCol.g),low*.72)*sun;
  vec3 soft = skylight() * (.51+.65*up+.19*uAtmosphereExt.y) * (1.+.52*low);
  vec3 cap = vec3(.87,.94,1.04)*(soft*ao+key*ndl*(.154-.023*low));
  cap *= .826+.071*wind+.055*crystal+.12*scour+.052*streak+.056*(flakes-.5);
  cap *= .87+.064*vSeed+.09*ss(.995,.62,vData.w)+.045*ss(.0,.087,vPos.y);
  float seam = fbm3(vec2((p.x+.74*p.y)*49.+vPos.y*9.,vPos.y*64.));
  float split = fbm3(p*vec2(16.,29.)+vec2(14.,52.)*vPos.y);
  float facet = ss(.31,.73,split+.37*(seam-.5));
  float glaze = (1.-snow)*ss(.51,.92,vData.z);
  vec3 eye = meadowCam(uWin.w);
  if (uPass == 1) eye.y = -eye.y;
  vec3 view = normalize(eye-vPos);
  float grazing = pow(1.-abs(clamp(dot(view,n),-1.,1.)),4.);
  float scatter = (.46+.76*vData.y+.23*seam) * (.87+.13*up);
  vec3 glass = skylight() * vec3(.155,.53,.69) * scatter;
  float transmitted = max(0.,dot(-n,uKeyDir));
  glass += vec3(.036,.102,.134)*transmitted*(.35+.65*sun)*(1.-uMisc.y);
  glass += skylight()*vec3(.19,.28,.215)*ss(.54,.86,vData.y)*(.76+.35*facet);
  glass *= .79+.31*facet;
  // Blue light transmitted through the side gives way to the colour of
  // the cloud deck on a wet, upward-facing plane.
  vec3 lacquer = skylight()*vec3(.42,.59,.69)*(.92+.052*facet+.063*wind);
  glass = mix(glass,lacquer,glaze*.88);
  glass += skylight()*vec3(.33,.46,.58)*(.17+grazing)*up;
  glass += skylight()*vec3(.13,.17,.21)*glaze*ss(.71,.97,crystal);
  glass += key*(.024+.035*up)*ndl*vec3(.36,.68,.92);
  glass += skylight()*vec3(.08,.26,.37)*ss(.63,.83,seam)*vData.y*(1.-glaze);
  glass *= (.55+.45*ao)*(1.-wet*.32);
  float rime = ss(.41,.88,facet)*ss(.6,.94,vData.y);
  vec3 col = mix(glass,cap,max(snow,.20*rime*cover));
  col *= 1.-wet*.23*(1.-uIce.w);
  vec3 crust = skylight()*(.79+.21*up+.06*flakes)
    + uKeyCol*sun*max(.0,.75*uKeyDir.y+.25*ndl)*.20;
  col = mix(col,crust*mix(.8,1.,ao),uIce.x);
  // Wet, exposed cuts on the thin glass plates pick up the colour
  // of the underlying sheet. Diffuse fill settles the offshore seams.
  float clear = ss(.34,.12,vData.x)*ss(4.,3.,vPos.z)*ss(.0,-.35,vPos.x)*uIce.y;
  col = mix(col,lacquer,.28*clear*(1.-glaze)+.21*uIce.z);
  float fill = ss(4.6,8.5,vPos.z)*ss(0.,.34,vPos.x/vPos.z)*uIce.y;
  col = mix(col,skylight()*vec3(.57,.76,.94),.115*fill);
  col *= .89+.11*ao;
  float haze = 1.-exp(-vPos.z*(.00068+.004*uAtmosphereExt.x));
  outColor = outputLight(mix(col,uStageFog.rgb,haze));
}
`;

export const LAKE_HEADER = FRAG + CONTACT;
