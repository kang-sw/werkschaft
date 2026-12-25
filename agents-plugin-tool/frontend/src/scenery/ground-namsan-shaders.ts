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

const SURFACE = LIGHT + `
uniform highp sampler2DShadow uDepth;
#ifdef TREE_RELIEF
vec3 vPos;
#else
in vec3 vPos, vN;
#endif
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
  vec3 spring = mix(vec3(.117,.226,.129),vec3(.708,.825,.316),f);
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
  vec3 diffuse = mix(vec3(.702,.632,.553)+uAmb*.234,vec3(.55,.438,.479),gold());
  diffuse *= 1.-.24*uAtmosphereExt.y;
  diffuse = mix(diffuse,vec3(.041,.055,.099)+uAmb*.33,night());
  vec3 beam = uKeyCol*(.152+.086*gold())*sun*max(0.,dot(n,uKeyDir));
  return albedo*(diffuse*occlusion+beam);
}
vec4 finishCity(vec3 col) {
  float z = vPos.z;
  float farCity = ss(4700.,9250.,z);
  float oldTown = ss(340.,1550.,z);
  float daylight = .000149+.000123*oldTown-.000111*ss(1790.,3700.,z)+.000129*ss(4350.,7600.,z);
  float nocturnal = .000058+.000077*ss(970.,3010.,z)+farCity*.000114;
  float d = mix(daylight,nocturnal,night()) + .000078*uAtmosphereExt.y + .00145*uAtmosphereExt.x;
  vec3 haze = mix(vec3(.596,.635,.734),vec3(.753,.809,.873),ss(3810.,8300.,z));
  // The back ranges approach the colour of the shared horizon.
  haze = mix(haze,vec3(.607,.692,.757),ss(8270.,10450.,z));
  haze = mix(haze,vec3(.634,.731,.798),ss(11100.,14700.,z));
  haze = mix(haze,vec3(.93,.555,.391),gold());
  haze = mix(haze,uStageFog.rgb,uAtmosphereExt.y*.68);
  haze = mix(haze,vec3(.104,.127,.232)+vec3(.099,.048,.014)*farCity,night());
  // Hold the colour in the near masonry and foliage, then lose it through
  // the basin. Compress sunlit plaster before it clips to featureless white.
  vec3 luma = vec3(dot(col,vec3(.2126,.7152,.0722)));
  vec3 day = mix(col,luma,.025+.198*ss(1030.,6510.,z));
  vec3 excess = max(day-.822,vec3(0.));
  day -= excess*excess/(excess+.256);
  col = mix(day,col,night());
  col = mix(col,haze,1.-exp(-max(0.,z-235.)*d*(1.-.39*night())));
  col += uWeatherEnv.w*vec3(.29,.37,.54);
  return vec4(col,1.);
}
`;

const SHADE = HEADER + STAGE_WEATHER_UNIFORMS + SURFACE;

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
    float grove = fbm4(p*.011);
    float crown = fbm3(p*.141);
    float f = clamp(1.25*grove+.69*crown-.39,0.,1.);
    float pine = ss(.49,.74,fbm3(p*.012+grove))*.81;
    surface = mix(forest(f,.32*ss(.78,.93,grove)),vec3(.137,.241,.164),pine);
    float slope = ss(-.33,.41,dot(n,uKeyDir)-.34);
    // Give each small stand a crown highlight and shaded side, with
    // broader shadows at the foot of each ridge.
    float edge = ss(.31,.63,crown);
    float canopy = .722+.24*edge+.23*vn(p*.33);
    surface *= canopy*(.655+.35*ss(56.,205.,vPos.y))*(.73+.349*slope);
    surface *= mix(1.,.59,night());
    sun *= (.16+.51*slope)*edge;
    n = normalize(n+vec3(crown-.5,0.,vn(p*.26)-.5)*1.26);
    snow *= .28+.78*crown;
  } else if (kind < 2.5) {
    vec2 block = vec2((vPos.x+vPos.z)*.77, vPos.y*1.45);
    block.x += .5*mod(floor(block.y),2.);
    vec2 edge = abs(fract(block)-.5);
    float joints = ss(.36,.5,max(edge.x,edge.y));
    float moss = ss(.46,.78,fbm3(vPos.xy*.31+vPos.z*.18));
    surface = mix(vec3(.882,.849,.773),vec3(.478,.477,.354),moss*.62)
      * tone*(.91+.31*hash21(floor(block))-.21*joints);
    float spot = .5+.5*cos(.285*(vPos.z+vPos.x));
    lamp = vec3(.749,.367,.104)*tone*night()*(.31+.64*spot)*(.81+.24*joints);
  } else if (kind < 3.5) {
    surface = vec3(.739,.667,.538)*(.79+.26*vn(vPos.xz*1.3));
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
layout(location=5) in vec4 aTile;
layout(location=6) in vec4 aBounds;
out vec4 vTree;
void main() {
  float a = aVar.x*6.283;
  mat2 spin = mat2(cos(a),sin(a),-sin(a),cos(a));
  vec3 p = aPos;
  float bare = ss(.43+.33*aVar.z,.99,uSeason.w);
  p -= aN*vec3(1.,1.2,1.)*aLeaf*bare;
  // Perturb the whole branching structure, including the winter forks.
  float spread = .51+.82*aVar.y;
  p.xz *= vec2(spread,1.26-.45*aVar.z);
  p.xz += p.y*p.y*(aVar.xw-.5)*.47;
  p.y *= 1.+.38*dot(p.xz,aVar.wy-.5);
  p.xz = spin*p.xz;
  vTree = vec4(aVar.z,aVar.w,step(.001,aLeaf),p.y);
  vN = vec3(spin*aN.xz,aN.y).xzy;
  if (uCaster) {
    place(aRoot.xyz+p*aRoot.w);
  } else {
    vec2 centre = aRoot.xy-vec2(0.,eye);
    vec2 rest = (p.xy*aRoot.z-centre*p.z)/(aRoot.z+p.z*aRoot.w);
    vec2 uv = (rest-aBounds.xy)/aBounds.zw;
    gl_Position = vec4(2.*(aTile.xy+uv*aTile.zw)/uRes-1.,p.z,1.);
  }
}
`;
export const TREE_MATERIAL = `#version 300 es
precision highp float;
in vec4 vTree;
in vec3 vN;
out vec4 outColor;
void main() { outColor = vec4(normalize(vN)*.5+.5,vTree.z); }
`;

export const CROWN = VERT + `
layout(location=0) in vec2 aCorner;
layout(location=1) in vec4 aRoot;
layout(location=2) in vec4 aVar;
layout(location=3) in vec4 aTile;
layout(location=4) in vec4 aBounds;
flat out vec4 vRoot, vTile;
flat out vec2 vTint, vScale;
out vec2 vUv;
void main() {
  vRoot = aRoot;
  vTile = aTile;
  vScale = aTile.zw/aBounds.zw;
  vTint = aVar.zw;
  vUv = aCorner;
  vec2 p = aBounds.xy+aCorner*aBounds.zw;
  place(aRoot.xyz+vec3(aRoot.w*p,0.));
}
`;

export const TREE_FRAG = HEADER + STAGE_WEATHER_UNIFORMS + '\n#define TREE_RELIEF\n' + SURFACE + `
flat in vec4 vRoot, vTile;
flat in vec2 vTint, vScale;
in vec2 vUv;
uniform highp sampler2D uTreeNormal, uTreeDepth;
float readDepth(vec2 at) {
  if (any(lessThan(at,vec2(0.))) || any(greaterThanEqual(at,vTile.zw))) return 1.;
  return texelFetch(uTreeDepth,ivec2(vTile.xy+at),0).r;
}
void main() {
  vec2 scale = vScale;
  vec2 pixel = scale*vRoot.z/(vRoot.w*.5*uRes*uProjection.xy);
  vec2 uv = vUv*vTile.zw;
  // A sample at depth z shifts relative to the root plane as the eye moves.
  float pz = readDepth(uv)*2.-1.;
  if (pz < 1.) uv -= scale*uParallax.xy*pz/(vRoot.z+vRoot.w*pz);
  vec4 material = vec4(0.);
  float depth = 0., coverage = 0.;
  const vec2 taps[4] = vec2[4](vec2(-1,-3),vec2(3,-1),vec2(-3,1),vec2(1,3));
  for (int i=0; i<4; ++i) {
    vec2 q = uv+pixel*taps[i]*.125;
    float d = readDepth(q);
    if (d >= 1.) continue;
    material += texelFetch(uTreeNormal,ivec2(vTile.xy+q),0);
    depth += d;
    coverage++;
  }
  if (coverage == 0.) discard;
  material /= coverage;
  float z = vRoot.z+vRoot.w*(2.*depth/coverage-1.);
  vec2 ray = (gl_FragCoord.xy/uRes*2.-1.-uProjection.zw)/uProjection.xy;
  vPos = vec3(ray*z+uParallax.xy+vec2(0.,eye),z);
  gl_FragDepth = depthFromVz(z,24.,20000.);
  vec4 vTree = vec4(vTint,material.w,(vPos.y-vRoot.y)/vRoot.w);
  vec3 n = normalize(material.xyz*2.-1.);
  float sun = visibility(n);
  vec2 p = vPos.xy+vPos.z*vec2(.19,.82);
  float leaf = fbm3(1.23*p);
  float f = clamp(.77*vTree.x+.63*leaf-.19,0.,1.);
  vec3 bark = vec3(.239,.187,.13);
  vec3 surface = mix(bark,forest(f,.79*ss(.968,.988,vTree.y)),vTree.z);
  float light = ss(.24,1.,vTree.w);
  float cavity = .56+.44*light+.15*n.y;
  surface *= .58+.69*leaf+.054*n.y;
  float ridge = ss(1400.,3000.,vPos.z);
  // Adjacent trees occlude the low sun on densely wooded slopes.
  sun *= (.39+.57*light)*(1.-.38*ridge);
  outColor = finishCity(illuminate(surface,n,sun,cavity,max(n.y,0.)));
  // Overlapping bare branches often cover different subpixels. Compensate
  // for the correlated hardware coverage masks in dense leafless stands.
  outColor.a = min(1.,coverage*.25+(1.-material.w)*.115);
}
`;

const BLOCK = `
layout(location=2) in vec4 aOrigin;
layout(location=3) in vec4 aSize;
layout(location=4) in vec4 aStyle;
flat out vec3 vPaint, vDeck;
flat out vec4 vLot;
out vec3 vLocal;
vec3 rgb(float packedColor) {
  return mod(floor(packedColor/vec3(65536.,256.,1.)),256.)/255.;
}
void block(vec3 aCorner, vec3 aNormal) {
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

export const CITY = VERT + BLOCK + `
layout(location=0) in vec3 aCorner;
layout(location=1) in vec3 aNormal;
void main() { block(aCorner,aNormal); }
`;

// A convex block presents at most one face per axis. Turn the three
// instanced quads toward the translated eye in the lot's local frame.
export const FACADES = VERT + BLOCK + `
layout(location=0) in vec3 aQuad;
void main() {
  vec3 eyeDelta = vec3(uParallax.xy+vec2(0.,eye),0.)-aOrigin.xyz;
  vec2 local = mat2(aStyle.x,-aStyle.y,aStyle.y,aStyle.x)*eyeDelta.xz;
  if (aQuad.z < 1.5) {
    vec2 axis = aQuad.z < .5 ? vec2(0.,sign(local.y)) : vec2(sign(local.x),0.);
    vec2 p = axis*.5 + vec2(-axis.y,axis.x)*aQuad.x;
    block(vec3(p.x,aQuad.y,p.y),vec3(axis.x,0.,axis.y));
  } else {
    float top = step(aSize.y*.5,eyeDelta.y);
    block(vec3(aQuad.x,top,aQuad.y-.5),vec3(0.,top*2.-1.,0.));
  }
}
`;

// Curtain wall reflections use the same baked sky and weather as the backdrop.
export const CITY_FRAG = TERRESTRIAL_SKY_HEADER + SURFACE + `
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
  } else if (type == 8.) {
    float rib = band(vLocal.y*3.7,.21,fwidth(vLocal.y*3.7));
    col = illuminate(vPaint*(1.-.24*rib),n,sun,.93,max(0.,n.y));
  } else if (type == 9.) {
    vec2 fan = vec2(vLocal.x,vLocal.y-vLot.z*.5)/vLot.z;
    float grille = ss(.43,.31,length(fan))*(1.-abs(n.y));
    float fins = band(vLocal.y*5.4,.42,fwidth(vLocal.y*5.4));
    col = illuminate(vPaint*(1.-(.49-.23*fins)*grille),n,sun,.9,max(0.,n.y));
  } else if (n.y > .5) {
    float roofing = .72+.33*fbm3(vPos.xz*.54)+.11*vn(vLocal.xz*2.6);
    if (type == 7.) {
      roofing *= .78+.22*band(vLocal.x*2.1,.69,fwidth(vLocal.x*2.1));
      roofing *= 1.-.17*band(vLocal.z*1.49,.19,fwidth(vLocal.z*1.49));
    }
    col = illuminate(vDeck*roofing,n,sun,.91,n.y);
    col += uWeatherEnv.x*vec3(.06,.07,.099)*sun;
  } else if (type < .5) {
    col = illuminate(vPaint,n,sun,.87,0.);
  } else {
    bool house = type == 1., flats = type == 2., glass = type == 4.;
    float along = abs(n.z)>abs(n.x)?vLocal.x:vLocal.z;
    float width = house ? 2.36+1.93*seed : flats ? 2.56+seed : 1.43+1.19*seed;
    float floors = max(1.,round(vLot.z/(type<=2.?3.04:3.86)));
    float columns = max(1.,round(vLot.w/width));
    vec2 uv = vec2(along/vLot.w*columns+.5*columns, vLocal.y/vLot.z*floors);
    vec2 aa = fwidth(uv);
    vec2 cell = floor(uv);
    float room = hash21(cell + floor(seed*611.) + vec2(11.,13.));
    float row = hash21(vec2(floor(seed*675.),cell.y));
    float blind = hash21(vec2(cell.x,floor(seed*973.)));
    float scale = ss(1.25,.27,max(aa.x,aa.y));
    float wx = flats ? .49 : type==5. ? .54 : glass ? .94 : .53+.35*seed;
    float wy = flats ? .48 : glass ? .87 : type==5. ? .74 : .36+.34*seed;
    if (type == 3.) {
      // Older slab offices alternate ribbon glazing with punched openings.
      if (seed > .67) { wx = .96; wy = .53; }
      if (seed < .21) { wx = .465; wy = .737; }
    }
    // A stairwell interrupts the living-room bays on apartment slabs.
    // On older offices narrower end bays frame the continuous glazing.
    float endBay = min(cell.x,columns-1.-cell.x);
    if (flats) {
      float stair = floor(columns*(.26+.48*seed));
      bool service = cell.x == stair || blind < .13;
      wx = service ? .217 : .48+.29*blind;
      wy = service ? .34 : .418+.16*seed;
    } else if (type == 3. && endBay < 1. && seed > .3) {
      wx *= .54;
    }
    vec2 offset = vec2(0.);
    if (house) {
      // Mix stairwell lights, picture windows and blank party walls. Use
      // bay-stable offsets so adjacent floors still share structural axes.
      wx = .23+.43*blind+.11*room;
      wy = .28+.24*seed+.14*row;
      offset = vec2((blind-.5)*.23,(row-.5)*.15);
      if (blind < .11 || room < .096) wx = 0.;
    }
    vec2 centre = uv+.5+offset;
    float pane = band(centre.x,wx,aa.x)*band(centre.y,wy,aa.y);
    float rim = band(uv.y,.091,aa.y);
    float elevation = vLocal.y/vLot.z;
    float occ = mix(.43,1.045,ss(.0,.76,elevation));
    vec3 paint = glass ? mix(vPaint,vec3(.76,.8,.8),.36*step(.4,seed)) : vPaint;
    vec3 concrete = illuminate(paint,n,sun,occ,0.);
    float day = (1.-nightLight)*(1.-gold())*(1.-uAtmosphereExt.y);
    // Warm reflected light from adjacent sunlit facades and flat roofs.
    concrete *= 1.+day*sun*vec3(.323,.26,.178)*(.48+.54*elevation);
    float stain = fbm3(vec2(along*1.12,vLocal.y*.17)+seed*97.);
    concrete *= 1.01-.16*rim-.095*blind+.073*row;
    if (flats || house) {
      if (flats) {
        float repair = hash21(floor(cell/vec2(3.,4.))+seed);
        concrete *= 1.+day*(vec3(.189,.158,.104)+.176*(repair-.5));
      }
      concrete *= .78+.34*stain-.19*band(uv.y-.15,.095,aa.y)-.081*band(uv.x-.08,.19,aa.x);
      float sill = band(centre.x,wx+.11,aa.x)*band(centre.y+wy*.5,.074,aa.y);
      concrete += vec3(.15,.135,.117)*sill*(1.-nightLight);
      if (vPaint.r-vPaint.b > .125) {
        float course = band(vLocal.y*3.7,.19,fwidth(vLocal.y*3.7));
        concrete *= .96+.095*course+.087*(vn(vec2(along*2.3,vLocal.y*3.7))-.5);
      }
    }
    vec3 toEye = normalize(vec3(uParallax.xy+vec2(0.,eye),0.)-vPos);
    vec3 reflected = reflect(-toEye,n);
    float skyline = ss(.21,.85,vLocal.y/vLot.z+.12*(blind-.5));
    float level = mix(.69,1.19,skyline)+(.26*(room-.5)+.28*(row-.5))*scale;
    vec3 tint = glass ? vPaint : mix(vec3(.103,.127,.154),vec3(.346,.39,.423),seed);
    vec3 window = tint*(.61+.28*sun+.29*abs(n.x))*level;
    window += vec3(.27,.251,.227)*ss(.69,.98,room)*scale;
    if (glass) {
      // Slightly canted insulated spandrels catch the sky above the opposite
      // roofline. Rotate the reflection into the shared sky's coordinates.
      const float c = cos(${HEADING}), s = sin(${HEADING});
      vec3 ray = reflected;
      ray.xz = mat2(c,-s,s,c)*ray.xz;
      ray.y += .114+.19*elevation+.018*(room-.5)*scale;
      vec3 env = sampleStageSkyLinear(normalize(ray));
      env = env/(.38+env);
      float mirror = skyline*(.085+.64*seed)*(.64+.33*sun);
      if (vPaint.b < .34) mirror *= .46;
      window = mix(window,env*mix(vec3(.66,.78,.88),vec3(1.),seed),mirror);
      float mullion = max(band(uv.x,.065,aa.x),band(uv.y,.073,aa.y));
      window *= .869+.22*row-.25*mullion-.19*rim;
      window += day*sun*vec3(.166,.146,.119)*band(uv.x+.11,.077,aa.x);
      if (seed < .37) window *= 1.-.22*band(uv.y-.23,.34,aa.y);
    } else if (type == 3.) {
      float frame = band(uv.x*2.,.078,aa.x*2.);
      window += (.39-.2*row)*frame*paint;
      window *= .84+.22*row+.17*blind;
    } else if (flats || house) {
      float divider = band(centre.x,.051,aa.x)*step(.43,wx);
      window = mix(window,paint*.79,divider);
      // Curtains soften the upper floors and break up long ranks of panes.
      float veil = ss(.57,.84,room+.12*(row-.5))*day*skyline;
      window = mix(window,vec3(.794,.717,.606),.42*veil);
      window *= .84+.33*room;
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
    if (type>=3.) col += vec3(.103,.091,.077)*rim*(1.-nightLight);
    if (glass && vPaint.b < .34) col *= 1.-.37*day*band(uv.y-.25,.57,aa.y);
    col += vec3(.36,.154,.037)*nightLight*exp(-.14*abs(vLocal.y-4.));
  }
  outColor = finishCity(col);
}
`;
