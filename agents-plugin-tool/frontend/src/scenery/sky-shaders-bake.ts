import {AIR_LOOKUP} from './sky-shaders-air.ts';
import { MAX_HEROES, MAX_LOBES } from './sky-shaders-contract.ts';

export const NOISE_FRAGMENT = `#version 300 es
precision highp float;
precision highp int;
uniform float uSlice;
uniform float uSize;
out vec4 outColor;

uvec3 pcg3d(uvec3 v) {
  v = v * 1664525u + 1013904223u;
  v.x += v.y * v.z; v.y += v.z * v.x; v.z += v.x * v.y;
  v ^= v >> 16u;
  v.x += v.y * v.z; v.y += v.z * v.x; v.z += v.x * v.y;
  return v;
}
vec3 rand3(vec3 cell, float period, uint seed) {
  vec3 w = mod(cell, period);
  uvec3 h = pcg3d(uvec3(ivec3(w + 0.5)) + uvec3(seed * 101u, seed * 7919u + 3u, seed * 3571u + 5u));
  return vec3(h & uvec3(0xffffffu)) / 16777216.0;
}
float worley(vec3 p, float period, uint seed) {
  vec3 x = p * period;
  vec3 i = floor(x);
  vec3 f = x - i;
  float best = 8.0;
  for (int dz = -1; dz <= 1; ++dz)
  for (int dy = -1; dy <= 1; ++dy)
  for (int dx = -1; dx <= 1; ++dx) {
    vec3 o = vec3(float(dx), float(dy), float(dz));
    vec3 v = o + 0.08 + rand3(i + o, period, seed) * 0.84 - f;
    best = min(best, dot(v, v));
  }
  return sqrt(best);
}
float corner(vec3 i, vec3 f, vec3 o, float period, uint seed) {
  vec3 g = rand3(i + o, period, seed) * 2.0 - 1.0;
  return dot(normalize(g + vec3(1e-4)), f - o);
}
float gnoise(vec3 p, float period, uint seed) {
  vec3 x = p * period;
  vec3 i = floor(x);
  vec3 f = x - i;
  vec3 u = f * f * f * (f * (f * 6.0 - 15.0) + 10.0);
  float a = corner(i, f, vec3(0, 0, 0), period, seed);
  float b = corner(i, f, vec3(1, 0, 0), period, seed);
  float c = corner(i, f, vec3(0, 1, 0), period, seed);
  float d = corner(i, f, vec3(1, 1, 0), period, seed);
  float e = corner(i, f, vec3(0, 0, 1), period, seed);
  float g = corner(i, f, vec3(1, 0, 1), period, seed);
  float h = corner(i, f, vec3(0, 1, 1), period, seed);
  float k = corner(i, f, vec3(1, 1, 1), period, seed);
  return mix(mix(mix(a, b, u.x), mix(c, d, u.x), u.y),
             mix(mix(e, g, u.x), mix(h, k, u.x), u.y), u.z);
}
void main() {
  vec3 p = vec3(gl_FragCoord.xy / uSize, uSlice);
  float cells = 1.0 - worley(p,4.0,1u);
  float fine = 1.0 - worley(p,8.0,2u);
  float gradient = gnoise(p,2.0,5u) + 0.45*gnoise(p,4.0,6u);
  // Horizontal curl of a periodic scalar potential, cached in BA.
  vec3 e = vec3(1.0/uSize,0,0);
  vec2 curl = vec2(gnoise(p+e.yyx,4.0,7u)-gnoise(p-e.yyx,4.0,7u),
                   gnoise(p-e,4.0,7u)-gnoise(p+e,4.0,7u)) * uSize/12.0;
  outColor = clamp(vec4(0.29 + 0.67*gradient + 0.45*cells,
                        0.62*cells + 0.38*fine, 0.5+curl),0.0,1.0);
}`;

const field = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler3D;
precision highp sampler2D;
uniform sampler3D uNoise;
uniform vec2 uRes;
uniform vec3 uLight;
uniform float uBase;
uniform float uScroll;
uniform vec3 uSeedOffset;
uniform vec4 uMacroParams; // coverage, deck, coalescence, cirrus
uniform ivec3 uQuality;
uniform float uSculpt;
out vec4 outColor;

vec2 rotateXZ(vec2 v, float a) {
  float c = cos(a), s = sin(a);
  return mat2(c,s,-s,c)*v;
}

// All passes (including sun rays and ground shadows) use these same
// density functions. Only the sub-voxel erosion octaves drop out at distance.
vec4 weatherNoise(vec3 p, float scale, float lod) {
  return textureLod(uNoise, p*scale + uSeedOffset, lod);
}
float erosion(vec3 p, float lod) {
  p.y -= uScroll;
  vec4 warp = weatherNoise(p,1.0/4000.0,lod);
  p.xz += (warp.ba-0.5)*295.0;
  vec4 n = weatherNoise(p,1.0/2000.0,lod);
  float billow = 0.42*warp.g + 0.35*n.g + 0.23*n.r;
  if (uQuality.z > 0 && lod < 1.5) {
    vec4 f = weatherNoise(p,1.0/500.0,lod+0.25);
    billow += (0.16*f.g+0.08*f.r-0.115) * (1.0-smoothstep(0.5,1.5,lod));
  }
  return billow;
}
float mergeD(float a, float b, float radius) {
  float h = max(0.0, radius-abs(a-b));
  return min(a,b)-h*h*(0.25/radius);
}
`;

const towers = `
uniform int uHeroCount;
uniform vec4 uHeroA[${MAX_HEROES}]; // world xz, ceiling, bounding radius
uniform vec4 uHeroB[${MAX_HEROES}]; // first lobe, count, turbulence, flat base altitude
uniform vec4 uHeroC[${MAX_HEROES}]; // sheet altitude, radius, half-thickness, enabled
uniform vec4 uLobes[${MAX_LOBES}];

float towerDensity(vec3 p, float lod) {
  if (p.y < uBase-190.0) return 0.0;
  float best = -1.0;
  for (int j=0; j<uHeroCount; ++j) {
    vec4 bounds = uHeroA[j];
    vec3 q = p - vec3(bounds.x,0.0,bounds.y);
    if (p.y > bounds.z || dot(q.xz,q.xz) > bounds.w*bounds.w) continue;
    // Each cloud condenses at its own altitude: flat below, open sky beneath.
    vec4 shape = uHeroB[j];
    float bottom = p.y-shape.w;
    if (bottom < -190.0) continue;
    float d = 1e6;
    for (int k=int(shape.x); k<int(shape.x+shape.y); ++k) {
      vec4 l = uLobes[k];
      d = mergeD(d,length(q-l.xyz)-l.w,340.0);
    }
    vec4 cap = uHeroC[j];
    if (cap.w > 0.5) {
      vec2 e = vec2(length(q.xz)/cap.y,(p.y-cap.x)/cap.z);
      d = mergeD(d,(length(e)-1.0)*cap.z,440.0);
    }
    float amp = shape.z;
    if (d > amp*0.45+150.0) continue;
    float noise = erosion(p,lod);
    float edge = max(d + amp*(0.56-noise)*1.54, -bottom + (0.50-noise)*380.0);
    best = max(best,smoothstep(-40.0,90.0,-edge)*(0.44+noise));
  }
  return max(best,0.0)*smoothstep(0.14,0.34,uMacroParams.x);
}
`;

/** Depth of the low cloud field. Deeper slabs extrude into columns that streak radially overhead. */
const LOW_DEPTH = '1400.0';
const billows = `
float lowDensity(vec3 p, float lod) {
  float h = (p.y-uBase)/${LOW_DEPTH};
  if (h < -0.1 || h > 1.0) return 0.0;
  vec4 cell = weatherNoise(vec3(p.x,0.0,p.z),1.0/16000.0,0.0);
  vec3 q = p;
  q.xz += 630.0*(cell.ba-0.5);
  vec4 cluster = weatherNoise(q,1.0/8000.0,lod);
  float cover = uMacroParams.x + 0.17*uMacroParams.y;
  float shape = 0.48*cell.r + 0.28*cluster.r + 0.24*cluster.g
              + 0.48*(cover-0.5) - 0.035*uSculpt;
  float floorH = -0.05 + (cluster.r-0.5)*0.18;
  float top = 0.18 + 0.74*cell.r + 0.15*uMacroParams.z;
  float profile = smoothstep(floorH,floorH+0.14,h)*(1.0-smoothstep(top*0.35,top,h));
  float core = shape - 0.615 - 0.34*(1.0-profile);
  if (core < -0.22 || profile <= 0.0) return 0.0;
  float relief = erosion(q,lod);
  float edge = core + 0.58*(relief-0.47);
  // Scalloped underside: a layered deck rolls instead of ending in a flat ceiling.
  profile *= smoothstep(floorH,floorH+0.20,h-0.62*(0.60-relief));
  float deck = smoothstep(0.72,1.0,cover)*smoothstep(-0.10,0.43,h)*profile;
  return max(0.12*deck,smoothstep(0.0,0.10,edge)*profile);
}
`;

const projection = `
uniform float uPeriod;
uniform float uBakedPhase;
uniform vec2 uElRange;
uniform float uRefAltitude;
uniform float uTexelRad;
uniform sampler2D uSkyView;
uniform vec3 uSunW;
uniform vec3 uAir;
uniform float uEncoded;
uniform float uAirEncoded;
${AIR_LOOKUP}
vec3 direction(out vec2 pixel) {
  pixel = gl_FragCoord.xy;
  pixel.x = mod(pixel.x + uBakedPhase*uRes.x,uRes.x);
  // Unwrapped: a forward window keeps following the drift past its own span.
  float az = (gl_FragCoord.x/uRes.x-0.5+uBakedPhase)*uPeriod;
  float row = pixel.y/uRes.y;
  float el = mix(uElRange.x,uElRange.y,row/(2.0-row));
  return vec3(sin(az)*cos(el),sin(el),-cos(az)*cos(el));
}
vec3 localLight(vec3 v) {
  vec2 xz = rotateXZ(v.xz,uBakedPhase*uPeriod);
  return vec3(xz.x,v.y,xz.y);
}
float grain(vec2 p) { return fract(52.982*fract(dot(p,vec2(0.06711,0.00584)))); }
vec4 storeCloud(vec3 L, float T, vec2 pixel) {
  if (uEncoded > 0.5) {
    float dither = (grain(pixel)-0.5)/255.0;
    return vec4(sqrt(max(L,vec3(0.0))/16.0)+dither,T+dither);
  }
  return vec4(L,T);
}
float hgLobe(float mu, float g) {
  return (1.0-g*g)*pow(max(0.001,1.0+g*g-2.0*g*mu),-1.5);
}
`;

function volume(hero: boolean) {
  return field + (hero ? towers : billows) + projection + `
#define density ${hero ? 'towerDensity' : 'lowDensity'}
const bool tower = ${hero};
float opticalDepth(vec3 p, vec3 light) {
  float tau = 0.0;
  float width = tower ? 85.0 : 52.0;
  float t = 0.0;
  for (int j=0; j<uQuality.y; ++j) {
    tau += width*density(p+(t+0.5*width)*light,0.45+float(j)*0.6);
    t += width;
    width *= 1.58;
    if (tau > 2850.0) break;
  }
  return min(tau,2850.0) * (tower ? 0.0038 : 0.0052);
}
void main() {
  vec2 pixel;
  vec3 dir = direction(pixel);
  float y = max(0.001,dir.y);
  float start = max(0.0,(uBase-210.0-uRefAltitude)/y);
  float end = min(tower ? 39000.0 : 27000.0,(uBase+(tower ? 12500.0 : ${LOW_DEPTH})-uRefAltitude)/y);
  ${hero ? `{
    // Restrict to the union of the projected bounds. The fixed number of
    // strata always covers the entire interval, even at grazing angles.
    float first = end, last = start;
    float a = max(dot(dir.xz,dir.xz),1e-6);
    for (int j=0;j<uHeroCount;++j) {
      vec4 b = uHeroA[j];
      float mid = dot(dir.xz,b.xy)/a;
      float delta = mid*mid+(b.w*b.w-dot(b.xy,b.xy))/a;
      if (delta < 0.0) continue;
      float halfSpan = sqrt(delta);
      float near = max(mid-halfSpan,(uHeroB[j].w-190.0-uRefAltitude)/y);
      float far = min(mid+halfSpan,(b.z-uRefAltitude)/y);
      if (near >= far) continue;
      first = min(first,near);
      last = max(last,far);
    }
    start = max(start,first);
    end = min(end,last);
  }` : ''}
  float visible = smoothstep(0.025,0.105,dir.y);
  if (tower) visible *= 1.0-smoothstep(uElRange.y-0.12,uElRange.y,asin(clamp(dir.y,0.0,1.0)));
  // A broken low field ends below the upper sky, where it is seen from underneath and smears
  // into upright streaks; formations and cirrus own that part. Closed decks stay whole.
  else visible *= 1.0-(1.0-smoothstep(0.50,0.74,uMacroParams.x+0.17*uMacroParams.y))*smoothstep(0.34,0.47,dir.y);
  if (start >= end || visible <= 0.0) { outColor = vec4(0,0,0,1); return; }
  vec3 light = localLight(uLight);
  float mu = clamp(dot(dir,light),-1.0,1.0);
  float phase = 0.77*hgLobe(mu,0.72)+0.23*hgLobe(mu,-0.29);
  float rim = hgLobe(mu,0.87);
  float night = smoothstep(0.08,1.0,uAir.z);
  vec3 air = skyRadiance(uSkyView,dir,localLight(uSunW),uAirEncoded);
  vec3 zenith = skyRadiance(uSkyView,vec3(0,1,0),uSunW,uAirEncoded);
  vec3 direct = directLight(uSkyView,uBase*0.001+1.2);
  vec3 bounce = direct*vec3(0.13,0.092,0.056);
  vec3 diffuse = (zenith*0.51 + vec3(0.12,0.17,0.24)*(1.0-0.93*night));
  // Texel jitter is baked in and magnified on a large display, so only the coarse preview uses it.
  int taps = uQuality.z > 0 ? (tower ? 2 : 4) : 1;
  float jitter = taps > 1 ? 0.0 : (grain(pixel)-0.5)*0.29;
  vec3 L = vec3(0.0), scatter = vec3(0.0);
  float T = 1.0, unlit = 1.0;
  float count = float(uQuality.x);
  for (int i=0; i<uQuality.x; ++i) {
    float f = float(i)/count;
    float s = tower ? f : f*(0.42+0.58*f);
    float ds = (end-start)/count * (tower ? 1.0 : 0.42+1.16*f+0.58/count);
    float t = mix(start,end,s), fine = ds/float(taps);
    // Average the stride and light it at its centre of mass. A single sample skips whole
    // billows on long rays and combs the thin edges into horizontal strata.
    float lod = max(0.0,log2(max(t*uTexelRad*0.032,fine*0.012)));
    float rho = 0.0, mass = 0.0;
    for (int k=0; k<taps; ++k) {
      float at = t + (float(k)+0.5+jitter)*fine;
      float r = density(dir*at + vec3(0,uRefAltitude,0),lod);
      rho += r;
      mass += r*at;
    }
    if (rho <= 0.0001) continue;
    t = mass/rho;
    rho /= float(taps);
    vec3 p = dir*t + vec3(0,uRefAltitude,0);
    float a = 1.0-exp(-rho*(tower ? 0.0054 : 0.0075)*ds);
    // Relight once enough new opacity has gathered to show. Thin strides share the last light.
    unlit += T*a;
    if (unlit > (tower ? 0.10 : 0.05)) {
      unlit = 0.0;
      float height = clamp((p.y-uBase)/(tower ? 5200.0 : 1000.0),0.0,1.0);
      float tau = opticalDepth(p,light);
      float beer = exp(-tau);
      float powder = 1.0-exp(-rho*3.2);
      float sun = beer*(0.74+0.41*phase+0.038*rim)*(1.0+0.55*powder)
                + 0.58*exp(-0.28*tau)*(1.0+0.15*phase) + 0.22*exp(-0.08*tau);
      vec3 ambient = diffuse*(0.68+0.98*height)*(0.74+0.26*beer) + bounce*(1.0-height);
      // Thickness-dependent skylight keeps a storm ceiling sculpted even
      // when the directional source is almost fully obscured.
      float shelter = density(p + vec3(0,340,0),max(1.5,lod));
      float ambientOcclusion = (0.75+0.58*exp(-2.4*shelter))
        * mix(1.0,0.62+0.72*exp(-0.14*tau),uAir.y);
      scatter = ambient*ambientOcclusion + direct*sun*(1.0-0.78*uAir.y);
      scatter = mix(scatter,dot(scatter,vec3(0.21,0.72,0.07))*vec3(0.84,0.93,1.06),uAir.y*0.52);
    }
    vec2 coord = vec2(0.5+191.0*min(t/48000.0,1.0),96.5+30.0*sqrt(y));
    vec3 tr = textureLod(uSkyView,coord/vec2(192,128),0.0).rgb;
    L += T*a*mix(air,scatter,tr);
    T *= 1.0-a;
    // The last percent is spread over what is already there, not left as a window to the sun.
    if (T < 0.01) { L /= 1.0-T; T = 0.0; break; }
  }
  outColor = storeCloud(L*visible,mix(1.0,T,visible),pixel);
}`;
}
export const HERO_FRAGMENT = volume(true);
export const PUFF_FRAGMENT = volume(false);

// The atlas is several display pixels per texel, too coarse to hold a filament. It stores the
// smooth fields the compositor draws strands from instead: distance along the wind, the strand
// coordinate, its slope per radian, and one minus the thickness of the ice.
export const CIRRUS_FRAGMENT = field + projection + `
uniform float uCirrus;
// Grid laid along the wind. At most one cell in five holds a sweep, and never two that touch,
// because strands of different sweeps would cross.
const vec2 CELL = vec2(0.95,0.37);
vec4 roll(vec2 c) {
  vec4 h = fract((c.xyxy+floor(uSeedOffset.xzxz*89.0)+61.0)*vec4(0.1031,0.1030,0.0973,0.1099));
  h += dot(h,h.wzxy+33.33);
  return fract((h.xxyz+h.yzzw)*h.zywx);
}
// Ice falling from a hooked head: strands fan out behind it, run downwind and draw together again.
// The sweep bends the strand coordinate itself, so detail always follows the local shear, and
// counts it from its own axis: near zero a half float still resolves the finest strands.
void sweep(vec2 p, vec4 h, inout float along, inout float strand, inout float thick) {
  float x = p.x/mix(1.15,1.85,h.x)+0.5, up = clamp(1.0-x,0.0,1.35);
  float girth = mix(0.15,0.30,h.y);
  float v = (p.y-(h.z < 0.5 ? -0.28 : 0.28)*up*up)
    /(girth*(0.30+0.70*smoothstep(0.0,0.42,x)-0.35*smoothstep(0.42,1.1,x)));
  float hold = (1.0-smoothstep(0.5,0.7,abs(x-0.5)))*(1.0-smoothstep(1.0,1.8,abs(v)));
  strand = mix(strand,v*girth,hold);
  along += hold*(2.0*h.w-1.0);
  if (x <= 0.0 || x >= 1.0 || abs(v) >= 1.0) return;
  vec4 ragged = weatherNoise(vec3(0.6*v,0.4*x,h.w+uScroll*0.000125),1.0,1.0);
  float body = (1.0-v*v)*(1.0-v*v)*smoothstep(0.0,0.28,x-0.22*ragged.g)
    *(1.0-smoothstep(0.30,1.0,x+0.45*(0.7-ragged.r)));
  thick = 1.0-(1.0-thick)*(1.0-min(0.96,1.35*body)*(0.6+0.4*smoothstep(0.35,0.7,ragged.r)));
}
void main() {
  vec2 pixel;
  vec3 d = direction(pixel);
  // A domed sheet. The flat one runs off as 1/y and stacks its streaks into scanlines.
  // The wind crosses the view: seen end on, a sweep would hang like a curtain.
  vec2 q = rotateXZ(d.xz/(d.y+0.32),0.42);
  q.y += 0.09*sin(1.9*q.x+6.2832*uSeedOffset.x);
  float along = q.x, strand = q.y, thick = 0.0;
  vec2 home = floor(q/CELL);
  for (int j=-1; j<=1; ++j)
  for (int i=-1; i<=1; ++i) {
    vec2 cell = home+vec2(i,j);
    if (mod(cell.x+2.0*cell.y+floor(5.0*uSeedOffset.y),5.0) > 0.5) continue;
    vec4 h = roll(cell);
    if (fract(7.0*h.w+h.y) > 0.95*uMacroParams.w) continue;
    sweep(q-(cell+0.5+0.3*(h.wx-0.5))*CELL,h,along,strand,thick);
  }
  thick *= min(1.0,1.5*uCirrus)*smoothstep(0.04,0.20,d.y)*(1.0-uAir.y)*(1.0-0.6*uAir.z)
    *smoothstep(0.05,0.30,uMacroParams.x);
  // Radians per texel, with the row warp of direction().
  float open = 2.0-gl_FragCoord.y/uRes.y;
  vec2 step = vec2(uPeriod*sqrt(max(1e-4,1.0-d.y*d.y))/uRes.x,
    2.0*(uElRange.y-uElRange.x)/(open*open*uRes.y));
  float slope = length(vec2(dFdx(strand),dFdy(strand))/step);
  vec4 fields = vec4(along,strand,slope,1.0-thick);
  outColor = uEncoded > 0.5 ? vec4(along/8.0+0.5,strand+0.5,slope/16.0,fields.w) : fields;
}`;

export const SHADOW_FRAGMENT = field + towers + billows + `
uniform float uShadowExtentM;
uniform vec2 uShadowPhase;
void main() {
  vec2 uv = gl_FragCoord.xy/uRes - 0.5;
  vec2 origin = uv * uShadowExtentM;
  float y = max(uLight.y,0.035);
  vec2 tau = vec2(0.0);
  int count = uQuality.x;
  for (int i=0; i<count; ++i) {
    float f = (float(i)+0.5)/float(count);
    float high = uBase-200.0+11500.0*f;
    float low = uBase-210.0+(${LOW_DEPTH}+210.0)*f;
    vec2 h = rotateXZ(origin+uLight.xz*(high/y),6.2831853*uShadowPhase.x);
    vec2 l = rotateXZ(origin+uLight.xz*(low/y),6.2831853*uShadowPhase.y);
    tau.x += towerDensity(vec3(h.x,high,h.y),1.1)*11500.0*0.0054;
    tau.y += lowDensity(vec3(l.x,low,l.y),1.1)*(${LOW_DEPTH}+210.0)*0.0075;
  }
  outColor = vec4(exp(-tau/(float(count)*y)),1.0,1.0);
}`;
