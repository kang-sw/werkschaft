import { GL3_COMMON_HEADER as HEADER, GL3_FRAG_HELPERS as HELPERS } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';
import { EYE, HALF_VIEW } from './ground-granada-land.ts';
import { CELL, DATUM, FIELD_DEPTH, FIELD_WIDTH, PAVING, PLINTH, SHOP, STONE, TAPIA, TILE, TOWER, WALL } from './ground-granada-town.ts';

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
layout(location=4) in vec3 aExtent;
flat out vec3 vExtent;
void main() {
  vExtent = aExtent;
  place(aPosition,aNormal,aData,aUV);
}
`;
const CROWN = BASE + `
layout(location=2) in vec4 aRoot;
layout(location=3) in vec4 aShape;
void grow() {
  float c = cos(aShape.y), s = sin(aShape.y);
  mat2 spin = mat2(c,-s,s,c);
  vec3 offset = aPosition;
  offset.x += (.48 - aShape.z) * aPosition.y;
  if (aShape.w < .5) {
    // Break the circular silhouette into uneven, spreading branches.
    offset.z *= .79 + .43 * aShape.z;
    offset.y += .11 * offset.x * sin(offset.z * 3. + aShape.y);
  }
  offset.xz = spin * offset.xz * aShape.x;
  offset.y *= aRoot.w;
  vec3 n = aNormal;
  n.xz = spin * n.xz;
  place(aRoot.xyz + offset,n,aShape,aPosition.xy);
}
`;
export const TREE = CROWN + 'void main() { grow(); }';

// The eye moves horizontally and vertically, never along the optical axis.
// Pack three intervals of ray slopes vertically. Each has its own range of
// reciprocal depths so that a nearer grove can uncover a farther one.
const GROVES = `
vec4 grove(int id) {
  // Bottom, top, vertical atlas offset, initial distance in metres.
  if (id == 0) return vec4(-.57,-.32,.57,101.);
  if (id == 1) return vec4(-.46,-.13,.72,236.);
  return vec4(-.24,.14,.84,455.);
}
`;
export const CAPTURE = CROWN + GROVES + `
flat out vec2 vLimits;
void main() {
  grow();
  vec4 band = grove(aRoot.z < 165. ? 0 : aRoot.z < 315. ? 1 : 2);
  vLimits = band.xy;
  vec3 p = vPosition - vec3(0.,${EYE}.,0.);
  gl_Position = vec4(p.x / ${HALF_VIEW}, 2.*p.y + (2.*band.z-1.)*p.z, p.z-128., p.z);
}
`;
export const MATERIAL = HEADER + `
in vec3 vPosition, vNormal;
flat in vec4 vData;
in vec2 vUV;
flat in vec2 vLimits;
out vec4 outColor;
void main() {
  float slope = (vPosition.y - ${EYE}.) / vPosition.z;
  if (slope < vLimits.x || slope > vLimits.y) discard;
  vec3 n = vNormal / dot(abs(vNormal),vec3(1.));
  vec2 oct = n.z < 0. ? (1.-abs(n.yx)) * mix(vec2(-1.),vec2(1.),step(vec2(0.),n.xy)) : n.xy;
  outColor = vec4(.5+.5*oct,(vUV.y+.45)/1.6,(round(vData.z*127.)+128.*vData.w)/255.);
}
`;
export const GROVE_VIEW = HEADER + GROVES + `
layout(location=0) in vec2 aCorner;
flat out vec4 vBand;
void main() {
  vec4 band = grove(2-gl_InstanceID);
  float slope = mix(band.x-.015,band.y+.015,.5+.5*aCorner.y);
  vBand = band;
  gl_Position = vec4(aCorner.x,slope*uProjection.y+uProjection.w,0.,1.);
}
`;
export const DEPTH = `#version 300 es
precision highp float;
void main() {}
`;

const DARK = `
float lamps() { return ss(.09, .24, uMisc.y); }
`;
const LIGHT = HEADER + HELPERS + STAGE_WEATHER_UNIFORMS + SUN + DARK + `
uniform vec4 uSeasons; // spring, summer, autumn, winter
uniform highp sampler2DShadow uShade;
uniform highp sampler2D uLanterns;
uniform highp sampler2D uMasonry;
out vec4 outColor;
float obstruction(vec3 p, vec2 delta) {
  vec2 uv = (p.xz + delta) / vec2(${FIELD_WIDTH * CELL}.,${FIELD_DEPTH * CELL}.) + vec2(.5,0.);
  float roof = texture(uMasonry,uv).r * 255. - ${DATUM}.;
  return ss(-.6,3.8,roof - p.y);
}
float enclosure(vec3 p, vec3 n) {
  // Look out over the nearest two walls of the alley. On paving, sample
  // all around the footing so evening contact persists after sunset.
  if (p.z < 160. || p.z > 715.) return 1.;
  vec2 d = n.xz, s = vec2(-d.y,d.x);
  if (abs(n.y) < .1) {
    float flank = obstruction(p,1.8*d+2.1*s) + obstruction(p,1.8*d-2.1*s);
    return 1. - .19*flank - .22*obstruction(p,4.2*d) - .11*obstruction(p,7.5*d);
  }
  vec2 e = vec2(1.35,0.);
  vec4 sides = vec4(obstruction(p,e), obstruction(p,-e), obstruction(p,e.yx), obstruction(p,-e.yx));
  return max(.18,1. - .19*dot(sides,vec4(1.)) - .27*max(max(sides.x,sides.y),max(sides.z,sides.w)));
}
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
  float energy = (1. - ss(64.,196.,d2)) * lamp.w / (7. + d2);
  return vec3(1.,.459,.14) * energy * 39. * (.22+.78*max(0.,dot(n,d)*inversesqrt(.01+d2))) * (1.-.82*cone);
}
void shadeSurface(vec3 p, vec3 n, vec3 colour, float ao, float powder, vec3 emission) {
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
  if (p.z > 1800.) {
    float distanceFog = mix(.61,.86,ss(3400.,6100.,p.z));
    fog *= mix(distanceFog,1.,ss(.03,.31,uAtmosphereExt.x));
  }
  vec3 radiance = mix(colourLit, air, fog * .88) + vec3(.43,.51,.76)*uWeatherEnv.w;
  vec3 exposed = pow(aces(max(radiance,vec3(0.))),vec3(.84));
  vec2 screen = gl_FragCoord.xy/uRes - .5;
  outColor = vec4(exposed * (1.-.33*dot(screen,screen)),1.);
}
`;

const LIT = LIGHT + `
in vec3 vPosition, vNormal;
flat in vec4 vData;
in vec2 vUV;
void surface(vec3 colour, float ao, float powder, vec3 emission) {
  shadeSurface(vPosition,normalize(vNormal),colour,ao,powder,emission);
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
  // Worn stone paths give way to dry scrub at the upper edge of town.
  float path = ss(165.,205.,p.z) * ss(646.,509.,p.z + 90.*(texture1-.5));
  vec2 course = p.xz * vec2(1.31,2.27);
  course.x += .5*mod(floor(course.y),2.);
  float cobble = vn(floor(course)) * ss(1.21,.38,fwidth(course.x));
  earth = mix(earth,vec3(.377,.326,.276)*(.86+.29*cobble),path * .93);
  earth *= (.5 + .7*stones) * (1.-.32*uWeatherEnv.x);
  float snow = uWeatherEnv.y * ss(.25,.72,grain);
  if (p.z > 1800.) {
    float flanks = .78 + .42*vNormal.x + .15*texture1;
    earth = vec3(.185,.16,.225) * flanks;
    snow = (uSeasons.w + .73*uSeasons.x) * ss(206.,299.,p.y + 148.*(texture1-.5));
  }
  float shade = enclosure(p,normalize(vNormal));
  earth *= mix(vec3(.54,.56,.38),vec3(1.),ss(.31,.78,shade + .15*stones));
  surface(earth,.84*shade,snow,vec3(0.));
}
`;

export const LEAVES = LIGHT + `
uniform vec4 uParallax;
uniform highp sampler2D uCrownDepth, uCrownMaterial;
flat in vec4 vBand;
void foliage(vec3 p, vec4 data) {
  vec2 oct = 2.*data.xy-1.;
  vec3 n = vec3(oct,1.-abs(oct.x)-abs(oct.y));
  n.xy -= clamp(-n.z,0.,1.)*mix(vec2(-1.),vec2(1.),step(vec2(0.),oct));
  float height = data.z*1.6-.45;
  float pair = round(255.*data.w);
  float shade = mod(pair,128.)/127., evergreen = step(128.,pair);
  vec2 cluster = p.xy + p.z * vec2(.58,.49);
  float fleck = fbm3(cluster * 2.);
  float leaf = vn(cluster * 8.);
  vec3 base = uSeasons.x * vec3(.155,.31,.067) + uSeasons.y * vec3(.16,.199,.072)
    + uSeasons.z * mix(vec3(.16,.165,.05), vec3(.62,.188,.031), ss(.3,.95,shade))
    + uSeasons.w * vec3(.14,.147,.099);
  vec3 col = mix(base, vec3(.047,.085,.045), evergreen);
  if (height < .085) col = vec3(.165,.092,.055);
  col *= (.48 + .79*shade) * (.26+1.19*fleck) * (1.-.31*uWeatherEnv.x);
  col += vec3(.14,.153,.096) * ss(.48,.84,fleck) * leaf * height * (1.-evergreen);
  shadeSurface(p,normalize(n),col,.48+.55*height,.39*uWeatherEnv.y,vec3(0.));
}
void main() {
  vec2 ray = (2.*gl_FragCoord.xy/uRes-1.-uProjection.zw)/uProjection.xy;
  vec2 scale = vec2(1./${2 * HALF_VIEW},1.);
  vec2 uv = ray*scale + vec2(.5,vBand.z);
  vec2 shift = uParallax.xy * scale;
  if (ray.y < vBand.x-.009 || ray.y > vBand.y+.009) discard;
  // Start inside this grove, then reproject by each surface's own depth.
  vec2 size = vec2(textureSize(uCrownDepth,0));
  float depth = texture(uCrownDepth,uv+shift/vBand.w).r;
  // At a silhouette the first ray can miss. Check adjacent depths
  // in the same band before falling back to its nominal distance.
  if (depth >= 1. && dot(shift,shift) > 0.) {
    for (int i=1; i<=3; i++) {
      vec2 offset = shift * (.093 * float(i) / vBand.w);
      vec2 mid = uv + shift/vBand.w;
      float d = min(texture(uCrownDepth,mid+offset).r,texture(uCrownDepth,mid-offset).r);
      if (d < 1.) { depth = d; break; }
    }
  }
  vec2 centre = uv + shift * (depth < 1. ? (1.-depth)/64. : 1./vBand.w);
  vec2 origin = floor(centre*size)+.5;
  // The kernel covers roughly one output pixel. Pick the surface
  // nearest its centre for depth so a single leaf cannot lift an
  // entire patch of far hillside in front of an intervening roof.
  float radius = clamp(2.*size.y/(uRes.y*uProjection.y)*.58,1.,1.5);
  float best = 0., weight = 0., coverage = 0., z = 0.;
  vec2 hit = vec2(0.);
  for (int j=-1; j<=1; j++) for (int i=-1; i<=1; i++) {
    vec2 at = (origin+vec2(i,j))/size;
    if (at.y < vBand.x+vBand.z || at.y > vBand.y+vBand.z) continue;
    float d = texture(uCrownDepth,at).r;
    // Clamp lateral correction at discontinuities. The far side of
    // an overlapping branch has no samples in the reference view.
    vec2 correction = d < 1. ? (uv + shift*((1.-d)/64.) - centre)*size : vec2(0.);
    vec2 delta = abs((at-centre)*size - clamp(correction,vec2(-.35),vec2(.35)));
    vec2 kernel = max(vec2(0.),radius-delta);
    float w = kernel.x*kernel.y;
    weight += w;
    if (d >= 1.) continue;
    coverage += w;
    if (w > best) {
      best = w;
      z = 64./(1.-d);
      hit = at;
    }
  }
  if (best <= 0.) discard;
  vec3 p = vec3(ray,1.)*z + vec3(uParallax.x,${EYE}.+uParallax.y,0.);
  foliage(p,texture(uCrownMaterial,hit));
  gl_FragDepth = depthFromVz(z,1.,10000.);
  outColor *= coverage/weight;
}
`;

export const HOUSES = LIT + `
flat in vec3 vExtent;
uniform vec4 uParallax;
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
    vec2 paving = uv * vec2(2.1,3.4);
    paving.x += .5*mod(floor(paving.y),2.);
    vec2 seam = abs(fract(paving)-.5);
    float joint = ss(.37,.49,max(seam.x,seam.y))*ss(.76,.29,edge.x);
    base *= (.67 + .34*grit - .21*joint)*(1.-.45*wet);
    ao = max(.26,enclosure(p,vNormal));
  } else if (finishId == ${PLINTH} || finishId == ${TAPIA}) {
    float limestone = step(.78,fract(p.y*2.21)) * ss(1.,.31,fwidth(p.y));
    base *= (.66+.42*wear+.11*grit)*(1.-.18*wet);
    if (finishId == ${PLINTH}) base *= .82-.21*limestone;
    ao = max(.29,enclosure(p,vNormal)) * (.53+.47*ss(.08,.88,uv.y));
  } else if (finishId >= ${WALL} && abs(vNormal.y) < .1) {
    float store = finishId == ${SHOP} && uv.y < 1. ? 1. : 0.;
    float church = finishId == ${TOWER} ? 1. : 0.;
    float palace = finishId == ${STONE} ? 1. : 0.;
    vec2 style = floor(vData.rg*241.) + vec2(vExtent.z, floor(vNormal.x*6.));
    float seed = hash21(floor(uv) + style + vec2(3.76,1.79));
    float variation = hash21(style + floor(uv).yx + 13.);
    float door = (uv.y < 1. && floor(uv.x) == floor(hash21(style)*vExtent.x)) ? 1. : 0.;
    door *= 1.-max(church,palace);
    vec2 cell = fract(uv);
    vec2 boundary = min(uv,vExtent.xy-uv);
    float eave = vExtent.y-uv.y;
    float domestic = 1.-max(church,palace);
    float bay = mod(vExtent.z*7. + floor(uv.x)*3. + floor(uv.y)*11.,17.);
    float openBay = max(step(3.,bay),max(max(store,door),max(church,palace)));
    vec2 span = vec2(.119+.052*hash21(style), .196+.081*hash21(style.yx))
      + vec2(.093,.065)*store - vec2(.033,.068)*palace - vec2(.048,.097)*church;
    span = mix(span,vec2(.184,.347),door);
    span.x *= .85 + .26*variation;
    vec2 offset = cell - vec2(.5,mix(.495,.359,door)-store*.022);
    vec2 dist = abs(offset);
    vec2 opening = 1.-smoothstep(span-edge*.43,span+edge*.43,dist);
    float reveal = opening.x*opening.y*openBay;
    // Project a recessed pane through the near jamb. Its shadowed head
    // stays fixed while the visible side changes with the viewing angle.
    vec3 eye = vec3(uParallax.x,${EYE}.+uParallax.y,0.);
    vec3 view = normalize(eye-p);
    float side = dot(view,vec3(vNormal.z,0.,-vNormal.x));
    vec2 recess = offset - .113*vec2(side,view.y)/max(.55,dot(view,vNormal));
    vec2 glassEdge = 1.-smoothstep(span-.022-edge*.31,span-.022+edge*.31,abs(recess));
    float pane = reveal * glassEdge.x * glassEdge.y;
    float sill = ss(.064+.3*edge.y,.0,abs(offset.y+span.y+.026))*ss(span.x+.082,span.x,dist.x)*openBay;
    float bar = 1.-ss(.0,.028+edge.x*.33,abs(recess.x));
    float shade = ss(.18-.28*variation,.21-.28*variation,recess.y)*ss(.42,.09,edge.y);
    vec3 glass = mix(vec3(.047,.035,.029), vec3(.186,.212,.227), ss(.51,.79,seed));
    glass = mix(glass,base*.39,shade);
    glass = mix(glass,vec3(.11,.073,.053),bar*ss(.29,.07,edge.x));
    float grille = ss(.38,.76,variation)*ss(.22,.029,edge.x);
    float reja = grille * (.51+.49*cos(recess.x*76.));
    glass = mix(glass,vec3(.147,.071,.021),door);
    float drip = ss(.0,-.14,offset.y+span.y)*ss(.084,.027,abs(dist.x-span.x));
    float streaks = vn(vec2(uv.x*21.,uv.y*1.54));
    base *= (.81+.24*wear+.12*grit) * (1.-.31*drip*streaks*openBay);
    base *= mix(vec3(.5,.434,.361),vec3(1.),ss(.16,.22,uv.y)) * vec3(1.07,1.025,.996);
    float shadow = ss(.46+.16*wear,.056,eave);
    base *= 1.-domestic*(.46*shadow+.12*streaks*ss(.75,.21,eave));
    base *= 1.+domestic*.38*ss(.062+.38*edge.x,.0,boundary.x);
    float head = ss(-.08,.13,offset.y);
    base *= 1. - (.49+.31*head)*reveal;
    base += vec3(.41,.327,.213) * sill * (1.-door);
    base = mix(base,glass*(1.-.67*reja),pane);
    ao = (.53+.47*ss(.0,1.16,uv.y)) * max(.32,enclosure(p,vNormal));
    float on = ss(.853 - store*.63,.907-store*.63,seed)*(1.-.83*door);
    vec3 bulbs = mix(vec3(1.48,.46,.093), vec3(1.58,1.08,.61), hash21(floor(uv)+.34));
    float throughGlass = (1.-.64*shade)*(1.-.53*bar*ss(.27,.05,edge.x))*(1.-.81*reja);
    emission = bulbs * on * (pane*throughGlass + reveal*.16);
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
