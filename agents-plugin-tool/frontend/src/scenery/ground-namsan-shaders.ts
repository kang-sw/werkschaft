import { GL3_COMMON_HEADER as HEADER } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';
import { EYE } from './ground-namsan-land.ts';

export const HEADING = .94;
export const SKY = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + `
out vec4 outColor;
void main() {
  vec2 q = (gl_FragCoord.xy/uRes*2.-1.-uProjection.zw)/uProjection.xy;
  vec3 ray = normalize(vec3(q,1.));
  const float c = cos(${HEADING}), s = sin(${HEADING});
  ray.xz = mat2(c,-s,s,c)*ray.xz;
  vec3 sky = sampleStageSkyLinear(ray);
  vec3 air = mix(uStageFog.rgb,vec3(.056,.065,.135),uMisc.y);
  sky = mix(air,sky,ss(-.018,.074,ray.y));
  sky += uMisc.y * vec3(.078,.032,.015)*exp(-max(0.,ray.y)*28.);
  outColor = vec4(pow(aces(max(vec3(0.),sky)),vec3(.92)),1.);
  gl_FragDepth = 1.;
}
`;

const LIGHT = `
uniform vec3 uShadowDir;
uniform vec4 uSeason;
uniform vec4 uParallax;
const float eye = ${EYE}.;
vec3 sunView(vec3 p) {
  vec3 right = normalize(vec3(uShadowDir.z,0.,-uShadowDir.x));
  vec3 up = cross(uShadowDir,right);
  vec3 v = p - vec3(0.,70.,1420.);
  return vec3(dot(v,right)/1350.,dot(v,up)/1140.,-dot(v,uShadowDir)/2900.);
}
`;
const VERT = HEADER + LIGHT + `
uniform bool uCaster;
out vec3 vPos, vN;
void place(vec3 p) {
  vPos = p;
  vec3 cam = vec3(uParallax.xy+vec2(0.,eye),0.);
  gl_Position = uCaster ? vec4(sunView(p),1.) : projectWin(p,cam,0.,24.,20000.);
}
`;
export const DEPTH = `#version 300 es
precision highp float;
void main() {}
`;

const SHADE = HEADER + STAGE_WEATHER_UNIFORMS + LIGHT + `
uniform highp sampler2DShadow uDepth;
in vec3 vPos, vN;
out vec4 outColor;
float night() { return ss(.13,.81,uMisc.y); }
float gold() { return ss(.48,.14,uKeyDir.y)*(1.-night())*(1.-uAtmosphereExt.y); }
float visibility(vec3 n) {
  vec3 p = sunView(vPos+n*.59);
  float r = max(abs(p.x),abs(p.y));
  if (r >= 1.) return 1.;
  float lit = texture(uDepth,p*.5+.5-vec3(0.,0.,.00012));
  return mix(lit,1.,ss(.94,1.,r));
}
vec3 forest(float f, float blossom) {
  vec3 spring = mix(vec3(.206,.279,.097),vec3(.869,.878,.152),f);
  spring = mix(spring,vec3(1.,.81,.84),blossom);
  vec3 summer = mix(vec3(.047,.176,.117),vec3(.32,.58,.111),f);
  vec3 autumn = mix(vec3(.58,.091,.047),vec3(1.,.76,.107),f);
  autumn = mix(vec3(.16,.24,.083),autumn,ss(.03,.23,f));
  vec3 winter = mix(vec3(.163,.112,.11),vec3(.52,.434,.35),f);
  return spring*uSeason.x + summer*uSeason.y + autumn*uSeason.z + winter*uSeason.w;
}
vec3 illuminate(vec3 albedo, vec3 n, float sun, float occlusion, float snow) {
  albedo *= 1.-uWeatherEnv.x*.26;
  albedo = mix(albedo,vec3(.99,1.,1.04),ss(.04,.79,uWeatherEnv.y*snow));
  vec3 diffuse = mix(vec3(.661,.608,.561)+uAmb*.234,vec3(.55,.438,.479),gold());
  diffuse *= 1.-.24*uAtmosphereExt.y;
  diffuse = mix(diffuse,vec3(.041,.055,.099)+uAmb*.33,night());
  vec3 beam = uKeyCol*(.152+.086*gold())*sun*max(0.,dot(n,uKeyDir));
  return albedo*(diffuse*occlusion+beam);
}
vec4 finishCity(vec3 col) {
  float z = vPos.z;
  float farCity = ss(4700.,9250.,z);
  float d = .000058 + .000077*ss(970.,3010.,z) + farCity*.000114 + .000078*uAtmosphereExt.y + .00145*uAtmosphereExt.x;
  vec3 haze = mix(vec3(.427,.545,.696),vec3(.785,.853,.947),farCity);
  haze = mix(haze,vec3(.93,.555,.391),gold());
  haze = mix(haze,uStageFog.rgb,uAtmosphereExt.y*.68);
  haze = mix(haze,vec3(.104,.127,.232)+vec3(.099,.048,.014)*farCity,night());
  col = mix(col,haze,1.-exp(-max(0.,z-235.)*d*(1.-.39*night())));
  col += uWeatherEnv.w*vec3(.29,.37,.54);
  return vec4(col,1.);
}
`;

export const LAND = VERT + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec3 aNormal;
layout(location=2) in vec2 aKind;
out vec2 vKind;
void main() {
  vN = aNormal;
  vKind = aKind;
  place(aPos);
}
`;
export const LAND_FRAG = SHADE + `
in vec2 vKind;
void main() {
  vec3 n = normalize(vN);
  float sun = visibility(n), kind = vKind.x, tone = vKind.y;
  float snow = max(n.y,0.);
  vec3 surface, lamp = vec3(0.);
  if (kind < .5) {
    float park = max(ss(.04,.37,tone),ss(.51,.73,fbm3(vPos.xz*.017))) * ss(1370.,940.,vPos.z);
    surface = mix(vec3(.206,.202,.196),forest(.43,0.),park);
    surface *= .76+.36*vn(vPos.xz*.25);
    lamp = vec3(.36,.157,.039)*night()*(1.-park)*(.42+.61*vn(.127*vPos.xz));
  } else if (kind < 1.5) {
    // Mottled deciduous forest over the folded terrain. Sample the finer
    // scales along the slope, preserving the same canopy under the pan.
    vec2 p = vPos.xz + vPos.y*vec2(.12,.47);
    float grove = fbm4(p*.012);
    float crown = fbm3(p*.138);
    float f = clamp(1.32*grove+.79*crown-.75,0.,1.);
    surface = forest(f,.57*ss(.735,.91,grove));
    float slope = ss(.0,.26,-n.z+.35*n.x);
    surface *= (.53+.65*crown)*(.58+.42*ss(55.,220.,vPos.y))*(1.-.19*slope);
    sun *= 1.-.64*slope;
    n = normalize(n+vec3(crown-.5,0.,vn(p*.26)-.5)*.83);
    snow *= .28+.78*crown;
  } else if (kind < 2.5) {
    vec2 block = vec2((vPos.x+vPos.z)*.77, vPos.y*1.45);
    block.x += .5*mod(floor(block.y),2.);
    vec2 edge = abs(fract(block)-.5);
    float joints = ss(.36,.5,max(edge.x,edge.y));
    surface = vec3(.865,.793,.658)*tone*(.88+.28*hash21(floor(block))-.17*joints);
    float spot = .5+.5*cos(.285*(vPos.z+vPos.x));
    lamp = vec3(.749,.367,.104)*tone*night()*(.31+.64*spot)*(.81+.24*joints);
  } else if (kind < 3.5) {
    surface = vec3(.93,.79,.59);
    lamp = vec3(.91,.587,.28)*night()*(.64+.26*cos(.285*(vPos.z+vPos.x)));
  } else if (kind < 4.5) {
    surface = vec3(1.,.976,.93)*tone;
    if (vPos.z > 4000.) {
      vec3 tint = mix(vec3(.083,.71,1.), vec3(1.,.53,.14),ss(338.,359.,vPos.y));
      lamp = tint*(.32+tone)*night();
    }
  } else if (kind < 5.5) {
    surface = mix(vec3(.83,.125,.045),vec3(.93),ss(.36,.72,tone));
    lamp = (vec3(.91,.039,.02)*ss(.71,.28,tone)+.24*surface)*night();
  } else {
    surface = vec3(.97,.87,.67);
    lamp = vec3(2.,1.41,.47)*night();
  }
  outColor = finishCity(illuminate(surface,n,sun,1.,snow)+lamp);
}
`;

export const TREE = VERT + `
layout(location=0) in vec3 aPos;
layout(location=1) in vec3 aN;
layout(location=2) in float aLeaf;
layout(location=3) in vec4 aRoot;
layout(location=4) in vec4 aVar;
out vec3 vTree;
void main() {
  float a = aVar.x*6.283;
  mat2 spin = mat2(cos(a),sin(a),-sin(a),cos(a));
  vec3 p = aPos;
  float bare = ss(.43+.33*aVar.z,.99,uSeason.w);
  p -= aN*vec3(1.,1.2,1.)*aLeaf*bare;
  p.xz *= (.62+.46*aVar.y);
  p.xz = spin*p.xz;
  vTree = vec3(aVar.z,aVar.w,step(.001,aLeaf));
  vN = vec3(spin*aN.xz,aN.y).xzy;
  place(aRoot.xyz+p*aRoot.w);
}
`;
export const TREE_FRAG = SHADE + `
in vec3 vTree;
void main() {
  vec3 n = normalize(vN);
  float sun = visibility(n);
  vec2 p = vPos.xy+vPos.z*vec2(.19,.82);
  float leaf = vn(1.84*p);
  float f = clamp(.78*vTree.x+.5*leaf-.157,0.,1.);
  vec3 bark = vec3(.266,.193,.11);
  vec3 surface = mix(bark,forest(f,ss(.935,.958,vTree.y)),vTree.z);
  surface *= (.69+.45*leaf+.078*n.y) * mix(1.,.56,ss(1400.,3000.,vPos.z));
  outColor = finishCity(illuminate(surface,n,sun,.87+.28*n.y,max(n.y,0.)));
}
`;

export const CITY = VERT + `
layout(location=0) in vec3 aCorner;
layout(location=1) in vec3 aNormal;
layout(location=2) in vec4 aOrigin;
layout(location=3) in vec4 aSize;
layout(location=4) in vec4 aStyle;
flat out vec3 vPaint, vDeck;
flat out vec4 vLot;
out vec3 vLocal;
vec3 rgb(float packedColor) {
  return mod(floor(packedColor/vec3(65536.,256.,1.)),256.)/255.;
}
void main() {
  mat2 turn = mat2(aStyle.x,aStyle.y,-aStyle.y,aStyle.x);
  vec3 corner = aCorner*aSize.xyz;
  vN = vec3(turn*aNormal.xz,aNormal.y).xzy;
  vLocal = corner;
  vPaint = rgb(aStyle.z);
  vDeck = rgb(aStyle.w);
  vLot = vec4(aOrigin.w,aSize.w,aSize.y,dot(abs(aNormal.xz),aSize.zx));
  corner.xz = turn*corner.xz;
  place(aOrigin.xyz+corner);
}
`;

export const CITY_FRAG = SHADE + `
flat in vec3 vPaint, vDeck;
flat in vec4 vLot;
in vec3 vLocal;
// Coverage of a repeating centred strip over a pixel footprint.
float band(float x, float fill, float dx) {
  float d = max(dx,.0001);
  vec2 ends = x+.5*fill+vec2(-.5,.5)*d;
  vec2 area = floor(ends)*fill+min(fract(ends),vec2(fill));
  return (area.y-area.x)/d;
}
void main() {
  vec3 n = normalize(vN);
  float sun = visibility(n);
  float type = vLot.x, seed = vLot.y;
  float nightLight = night();
  vec3 col;
  if (type == 6.) {
    col = vec3(1.,.87,.54)*(1.+nightLight);
  } else if (n.y > .5) {
    float roofing = .9+.14*vn(vLocal.xz*.73);
    if (type == 7.) roofing *= .76+.22*band(vLocal.x*1.67,.66,fwidth(vLocal.x*1.67));
    col = illuminate(vDeck*roofing,n,sun,1.,n.y);
    col += uWeatherEnv.x*vec3(.06,.07,.099)*sun;
  } else if (type < .5) {
    col = illuminate(vPaint,n,sun,.87,0.);
  } else {
    bool house = type == 1., flats = type == 2., glass = type == 4.;
    float along = abs(n.z)>abs(n.x)?vLocal.x:vLocal.z;
    float width = house ? 2.5+1.63*seed : flats ? 2.94 : 1.64+1.13*seed;
    float floors = max(1.,round(vLot.z/(type<=2.?3.04:3.86)));
    float columns = max(1.,round(vLot.w/width));
    vec2 uv = vec2(along/vLot.w*columns+.5*columns, vLocal.y/vLot.z*floors);
    vec2 aa = fwidth(uv);
    vec2 cell = floor(uv);
    float room = hash21(cell + floor(seed*611.) + vec2(11.,13.));
    float row = hash21(vec2(floor(seed*675.),cell.y));
    float blind = hash21(vec2(cell.x,floor(seed*973.)));
    float wx = house ? .42+.21*seed : flats ? .49 : type==5. ? .54 : glass ? .941 : .58+.29*seed;
    float wy = house ? .38+.17*blind : flats ? .412 : glass ? .859 : type==5. ? .74 : .41+.22*seed;
    float pane = band(uv.x+.5,wx,aa.x)*band(uv.y+.5,wy,aa.y);
    float rim = band(uv.y,.084,aa.y);
    float scale = ss(1.25,.27,max(aa.x,aa.y));
    float occ = mix(.49,1.095,ss(.0,.69,vLocal.y/vLot.z));
    vec3 paint = glass ? mix(vPaint,vec3(.76,.8,.8),.36*step(.4,seed)) : vPaint;
    vec3 concrete = illuminate(paint,n,sun,occ,0.);
    concrete *= 1.06-.16*rim-.11*blind+.083*row;
    if (flats || house) {
      concrete *= 1.-.23*band(uv.y-.15,.095,aa.y)-.083*band(uv.x-.08,.19,aa.x);
      concrete += vec3(.15,.135,.117)*band(uv.y-.25,.11,aa.y)*(1.-nightLight);
    }
    vec3 toEye = normalize(vec3(uParallax.xy+vec2(0.,eye),0.)-vPos);
    vec3 reflected = reflect(-toEye,n);
    float skyline = ss(.21,.85,vLocal.y/vLot.z+.12*(blind-.5));
    float level = mix(.69,1.19,skyline)+(.26*(room-.5)+.28*(row-.5))*scale;
    vec3 tint = glass ? vPaint : mix(vec3(.066,.102,.15),vec3(.27,.37,.49),seed);
    vec3 window = tint*(.59+.31*sun+.31*abs(n.x))*level;
    window += vec3(.19,.17,.163)*ss(.82,.99,room)*scale;
    if (glass) {
      window += vec3(.29,.32,.34)*ss(.37,1.,skyline)*ss(.27,.76,seed)*(.92+.06*row);
      window *= .91+.19*row-.23*rim;
    }
    window *= mix(vec3(1.),vec3(.53,.44,.4),gold());
    window *= 1.-.84*nightLight;
    float shine = max(0.,dot(reflected,uKeyDir));
    window += sun*uKeyCol*pow(shine,58.)*(.085+.55*gold())*(.44+.56*level);
    float occupied = .054+seed*.179+.101*step(.78,row);
    float lit = mix(occupied*.59,step(1.-occupied,room),scale)*nightLight;
    vec3 interior = mix(vec3(1.,.652,.286),vec3(.75,.883,1.),ss(.59,.88,blind+.21*(seed-.5)));
    window += interior*lit*(.69+.67*row);
    col = mix(concrete,window,pane);
    if (type>=3.) col += vec3(.078,.07,.054)*rim*(1.-nightLight);
    col += vec3(.36,.154,.037)*nightLight*exp(-.14*abs(vLocal.y-4.));
  }
  outColor = finishCity(col);
}
`;
