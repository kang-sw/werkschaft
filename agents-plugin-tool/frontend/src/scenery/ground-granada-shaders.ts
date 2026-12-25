import { GL3_COMMON_HEADER as HEADER, GL3_FRAG_HELPERS as HELPERS } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';
import { EYE } from './ground-granada-land.ts';
import { PAVING, SHOP, STONE, TILE, TOWER, WALL } from './ground-granada-town.ts';

export const HEADING = .095;
export const SKY = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + `
uniform vec4 uParallax;
out vec4 outColor;
void main() {
  vec3 ray = viewRay(viewQ() + F * uParallax.zw, 0.);
  const float c = cos(${HEADING}), s = sin(${HEADING});
  ray.xz = mat2(c,-s,s,c) * ray.xz;
  outColor = finish(sampleStageSkyLinear(ray));
  gl_FragDepth = 1.;
}
`;

const LENS = `
uniform vec4 uParallax;
vec4 projectTown(vec3 p) {
  return projectWin(p, vec3(uParallax.x, ${EYE}. + uParallax.y, 0.), 0., 1., 10000.);
}
`;
// Shadow coordinates depend on the light alone. The camera and season
// may move independently between updates of the depth map.
const SUN = `
uniform vec3 uShadowDir;
vec3 sunSpace(vec3 p) {
  vec3 r = normalize(vec3(uShadowDir.z, 0., -uShadowDir.x));
  vec3 d = p - vec3(0., 58., 472.);
  return vec3(dot(r,d), dot(cross(uShadowDir,r),d), -dot(uShadowDir,d)) / vec3(790., 790., 1150.);
}
`;
const BASE = HEADER + LENS + SUN + `
layout(location=0) in vec3 aPosition;
layout(location=1) in vec3 aNormal;
uniform float uCasting;
out vec3 vPosition, vNormal;
flat out vec4 vData;
out vec2 vUV;
void place(vec3 point, vec3 normal, vec4 data, vec2 uv) {
  vPosition = point;
  vNormal = normal;
  vData = data;
  vUV = uv;
  gl_Position = uCasting > .5 ? vec4(sunSpace(point),1.) : projectTown(point);
}
`;
export const LAND = BASE + `
void main() { place(aPosition,aNormal,vec4(0.),vec2(0.)); }
`;
export const TOWN = BASE + `
layout(location=2) in vec4 aData;
layout(location=3) in vec2 aUV;
void main() { place(aPosition,aNormal,aData,aUV); }
`;
export const TREE = BASE + `
layout(location=2) in vec4 aRoot;
layout(location=3) in vec4 aShape;
void main() {
  float c = cos(aShape.y), s = sin(aShape.y);
  mat2 spin = mat2(c,-s,s,c);
  vec3 offset = aPosition;
  offset.x += (.48 - aShape.z) * aPosition.y;
  offset.xz = spin * offset.xz * aShape.x;
  offset.y *= aRoot.w;
  vec3 n = aNormal;
  n.xz = spin * n.xz;
  place(aRoot.xyz + offset,n,aShape,aPosition.xy);
}
`;
export const DEPTH = `#version 300 es
precision highp float;
void main() {}
`;

const DARK = `
float lamps() { return ss(.09, .24, uMisc.y); }
`;
const LIT = HEADER + HELPERS + STAGE_WEATHER_UNIFORMS + SUN + DARK + `
in vec3 vPosition, vNormal;
flat in vec4 vData;
in vec2 vUV;
uniform vec4 uSeasons; // spring, summer, autumn, winter
uniform highp sampler2DShadow uShade;
uniform highp sampler2D uLanterns;
out vec4 outColor;
float visibility(vec3 p, vec3 n) {
  if (p.z > 1000.) return 1.;
  vec3 q = sunSpace(p + .42*n + .19*uShadowDir) * .5 + .5;
  vec2 du = vec2(.58,0.) / vec2(textureSize(uShade,0));
  return .25 * (texture(uShade,q+du.xyy) + texture(uShade,q-du.xyy)
    + texture(uShade,q+du.yxy) + texture(uShade,q-du.yxy));
}
vec3 sodium(vec3 p, vec3 n) {
  vec4 lamp = texture(uLanterns, p.xz / vec2(1536.,768.) + vec2(.5,0.));
  vec3 d = lamp.xyz - p;
  float d2 = dot(d,d);
  float cone = ss(4.5,-1.,-d.y);
  float energy = (1. - ss(64.,196.,d2)) * lamp.w / (4. + d2);
  return vec3(1.,.459,.14) * energy * 39. * (.22+.78*max(0.,dot(n,d)*inversesqrt(.01+d2))) * (1.-.82*cone);
}
void surface(vec3 colour, float ao, float powder, vec3 emission) {
  vec3 n = normalize(vNormal), p = vPosition;
  float night = uMisc.y, lit = lamps(), blue = ss(.08,.25,night);
  float overcast = uAtmosphereExt.y;
  float snow = clamp(powder * ss(.32,.88,n.y),0.,1.);
  colour = mix(colour,vec3(.91,.94,1.),snow);
  float facing = max(0.,dot(n,uKeyDir));
  float direct = visibility(p,n) * facing * (1.-.74*overcast);
  vec3 ambient = mix(uAmb * vec3(1.35,1.11,.74), vec3(.311,.368,.57), blue);
  ambient = mix(ambient,vec3(.082,.106,.185),ss(.39,1.,night));
  ambient *= .91 + .2*n.y + .12*n.x - .08*n.z;
  vec3 indirect = ambient * ao * (1.-.25*overcast);
  vec3 light = indirect + direct * uKeyCol * mix(.32,.24,night) * (1.-.57*blue);
  // Diffuse blue skylight in the streets where the direct sun is hidden.
  light += ao * vec3(.046,.056,.086) * (1.-ss(.55,.99,night));
  vec3 colourLit = colour * light;
  if (lit > 0. && p.z < 760.) colourLit += lit * (emission + colour * sodium(p,n));
  float range = max(0.,length(p)-150.);
  float fog = 1. - exp(-range * (.059*uStageFog.w + .0025*uAtmosphereExt.x));
  vec3 air = mix(uStageFog.rgb, vec3(.53,.404,.60), blue*(1.-ss(.45,1.,night)));
  vec3 radiance = mix(colourLit, air, fog * .88) + vec3(.43,.51,.76)*uWeatherEnv.w;
  vec3 exposed = pow(aces(max(radiance,vec3(0.))),vec3(.84));
  vec2 screen = gl_FragCoord.xy/uRes - .5;
  outColor = vec4(exposed * (1.-.33*dot(screen,screen)),1.);
}
`;

export const HILL = LIT + `
void main() {
  vec3 p = vPosition;
  float texture1 = fbm4(p.xz * .055);
  float stones = fbm3(p.xz * .63);
  float grain = .53 * texture1 + .47 * stones;
  vec3 dry = uSeasons.x * vec3(.32,.42,.12) + uSeasons.y * vec3(.63,.41,.18)
    + uSeasons.z * vec3(.525,.255,.091) + uSeasons.w * vec3(.38,.316,.26);
  vec3 earth = mix(dry,vec3(.105,.123,.055),ss(.52,.77,grain));
  earth *= (.5 + .7*stones) * (1.-.32*uWeatherEnv.x);
  float snow = uWeatherEnv.y * ss(.25,.72,grain);
  if (p.z > 1800.) {
    earth = vec3(.22,.187,.24) * (.67+grain);
    snow = (uSeasons.w + .73*uSeasons.x) * ss(210.,325.,p.y + 148.*(texture1-.5));
  }
  surface(earth,.84,snow,vec3(0.));
}
`;

export const LEAVES = LIT + `
void main() {
  vec3 p = vPosition;
  float shade = vData.z, evergreen = vData.w;
  float fleck = fbm3((p.xy + p.z * vec2(.58,.49)) * 2.);
  vec3 base = uSeasons.x * vec3(.155,.31,.067) + uSeasons.y * vec3(.16,.199,.072)
    + uSeasons.z * mix(vec3(.16,.165,.05), vec3(.62,.188,.031), ss(.3,.95,shade))
    + uSeasons.w * vec3(.14,.147,.099);
  vec3 col = mix(base, vec3(.047,.085,.045), evergreen);
  if (vUV.y < .085) col = vec3(.165,.092,.055);
  col *= (.48 + .79*shade) * (.36+1.13*fleck) * (1.-.31*uWeatherEnv.x);
  surface(col, .61+.42*vUV.y, .39*uWeatherEnv.y, vec3(0.));
}
`;

export const HOUSES = LIT + `
void main() {
  vec3 p = vPosition, base = vData.rgb, emission = vec3(0.);
  int finishId = int(vData.w+.5);
  vec2 uv = vUV, edge = max(fwidth(uv),vec2(.003));
  vec2 coord = p.xy + vec2(.16,.87) * p.z;
  float wear = fbm3(coord*.59);
  float grit = vn(coord*4.);
  float wet = uWeatherEnv.x, snow = uWeatherEnv.y;
  float ao = 1.;
  if (finishId == ${TILE}) {
    // Barrel tiles. Fade the fluting before it beats against the pixel grid.
    vec2 course = uv * vec2(3.6,2.47);
    float varied = mix(.5,hash21(floor(course)),ss(1.6,.4,edge.x*3.6));
    float channels = cos(6.283*course.x) * ss(.98,.32,edge.x * 3.6);
    float overlap = ss(.73,.99,fract(course.y)) * ss(1.,.38,edge.y * 2.47);
    float patina = vn(vec2(uv.x*1.58,uv.y*.81));
    base *= (.49 + .38*varied + .22*wear + .44*patina + .18*channels - .37*overlap) * (1.-.51*wet);
    base += vec3(.035,.05,.066) * patina * (1.-wet);
    snow *= ss(.14,.51,wear);
  } else if (finishId == ${PAVING}) {
    base *= (.69 + .32*grit)*(1.-.45*wet);
  } else if (finishId >= ${WALL} && abs(vNormal.y) < .1) {
    float store = finishId == ${SHOP} && uv.y < 1. ? 1. : 0.;
    float church = finishId == ${TOWER} ? 1. : 0.;
    float palace = finishId == ${STONE} ? 1. : 0.;
    vec2 style = floor(vData.rg*241.);
    float seed = hash21(floor(uv) + style + vec2(3.76,1.79));
    vec2 cell = fract(uv);
    vec2 span = vec2(.125+.077*hash21(style), .21+.096*hash21(style.yx)) + vec2(.132,.117)*store - vec2(.051,.086)*palace - vec2(.065,.109)*church;
    vec2 offset = abs(cell - vec2(.5,.47-store*.063));
    vec2 win = 1.-smoothstep(span-edge*.46,span+edge*.46,offset);
    float pane = win.x * win.y * ss(.05,.08,seed+church+store);
    float lintel = ss(.48,.07,edge.y)*ss(.065,.02,abs(cell.y-.77))*ss(.27,.15,offset.x);
    base *= 1.-lintel*.27;
    vec2 frame = 1.-smoothstep(span+.052-edge*.46,span+.052+edge*.46,offset);
    float beam = ss(.96,.99,cell.y)*ss(.27,.05,edge.y);
    base *= (.84+.20*wear+.073*grit) * (1.-.25*beam);
    base *= 1.-.26*frame.x*frame.y;
    vec3 glass = mix(vec3(.056,.049,.063),vec3(.235,.281,.318),ss(.52,.73,seed));
    base = mix(base,glass,pane);
    ao = (.62+.38*ss(0.,2.,uv.y)) * (1.-.31*ss(.84,1.,cell.y)*ss(.5,.12,edge.y));
    float on = ss(.864 - store*.51,.914-store*.51,seed);
    vec3 bulbs = mix(vec3(1.48,.46,.093), vec3(1.58,1.08,.61), hash21(floor(uv)+.34));
    emission = bulbs * on * (pane + frame.x * frame.y * .12);
    if (church > 0.) {
      float beam = .74 + .26*cos(p.x*.99+p.z*.47);
      emission += vec3(1.73,.562,.062) * beam * (1.-pane) * (.82-.39*vNormal.x);
    }
  } else {
    base *= .83 + .28*wear;
    if (finishId == ${TOWER}) emission = vec3(.77,.26,.065);
  }
  surface(base,ao,snow,emission);
}
`;

// Optical scatter around the actual lamp position, depth-tested against
// the same geometry as the street. The size of the core stays sub-metre.
export const FLARE = HEADER + LENS + `
layout(location=0) in vec2 aCorner;
layout(location=1) in vec4 aLamp;
out vec2 vOffset;
out float vPower;
void main() {
  vec4 clip = projectTown(aLamp.xyz);
  float radius = max(6., uWin.y * 5. / aLamp.z);
  vOffset = aCorner;
  vPower = aLamp.w;
  clip.xy += aCorner * (2.*radius/uRes) * clip.w;
  gl_Position = clip;
}
`;
export const HALO = HEADER + DARK + `
in vec2 vOffset;
in float vPower;
out vec4 outColor;
void main() {
  float d = length(vOffset);
  vec2 axis = abs(mat2(.82,.572,-.572,.82)*vOffset);
  float ray = exp(-min(axis.x,axis.y)*45.) * exp(-4.3*d);
  float halo = exp(-4.7*d) * .56 + ray * .41;
  vec3 col = vec3(1.,.581,.207) * halo * 1.44 + vec3(1.,.91,.63) * 1.74 * exp(-17.*d);
  outColor = vec4(col * lamps() * vPower * ss(1.,.67,d),0.);
}
`;
