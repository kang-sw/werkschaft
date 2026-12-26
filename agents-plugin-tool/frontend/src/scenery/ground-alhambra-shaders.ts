import { GL3_COMMON_HEADER } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';
import { material as M } from './ground-alhambra-mesh.ts';

export const HEADING = 1.84;
export const MIRROR_MARGIN = .969;
const VIEW = `
uniform vec4 uParallax;
uniform highp int uMirrorPass;
const float margin = ${MIRROR_MARGIN};
vec3 eye() { return vec3(uParallax.xy,0.); }
vec4 project(vec3 p) {
  if (uMirrorPass == 1) p.y = -p.y;
  vec4 h = projectWin(p,eye(),0.,.15,100.);
  if (uMirrorPass == 1) h.xy *= margin;
  return h;
}
`;
const LIGHT = `
uniform vec3 uShadowDir;
vec3 sunSpace(vec3 p) {
  vec3 r = normalize(vec3(uShadowDir.z,0.,-uShadowDir.x));
  vec3 v = p-vec3(0.,6.,31.);
  return vec3(dot(v,r)/25.,dot(v,cross(uShadowDir,r))/19.,-dot(v,uShadowDir)/43.);
}
`;

// Far-plane depth in the vertex stage lets the GPU reject occluded
// fragments before sampling the sky, including over reused mirror depth.
export const SKY_VERT = `#version 300 es
layout(location=0) in vec2 aPos;
void main(){ gl_Position = vec4(aPos,1.,1.); }
`;
export const SKY = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + VIEW + `
uniform vec2 uTarget;
out vec4 outColor;
void main() {
  vec2 xy = 2.*gl_FragCoord.xy/uTarget-1.;
  if (uMirrorPass == 1) xy /= margin;
  vec3 ray = normalize(vec3((xy-uProjection.zw)/uProjection.xy,1.));
  if (uMirrorPass == 1) ray.y = -ray.y;
  const float c = cos(${HEADING}), s = sin(${HEADING});
  ray.xz = mat2(c,-s,s,c)*ray.xz;
  vec3 sky = sampleStageSkyLinear(ray);
  outColor = vec4(pow(aces(sky),vec3(.92)),1.);
}
`;
export const DEPTH_VERT = GL3_COMMON_HEADER + LIGHT + `
layout(location=0) in vec3 aPosition;
void main(){ gl_Position = vec4(sunSpace(aPosition),1.); }
`;
export const DEPTH_FRAG = GL3_COMMON_HEADER + 'void main(){}';

export const COURT_VERT = GL3_COMMON_HEADER + VIEW + `
layout(location=0) in vec3 aPosition;
layout(location=1) in vec3 aNormal;
layout(location=2) in vec3 aColor;
layout(location=3) in float aMaterial;
layout(location=4) in vec2 aUV;
layout(location=5) in float aAO;
out vec3 vPosition,vNormal,vColor;
flat out highp int vMaterial;
void main() {
  vPosition = aPosition; vNormal = aNormal;
  vColor = aColor*aAO;
  vMaterial = int(aMaterial);
  gl_Position = project(aPosition);
}
`;

// Precompute the integer samples used by the two low-frequency fbm3
// layers. RG8 holds the whole and fractional parts of 255*hash so that
// bilinear filtering followed by a dot product approximates vn().
const LATTICE = 'const vec2 origin = vec2(1024.,256.);';
export const BAKE = GL3_COMMON_HEADER + LATTICE + `
out vec4 outColor;
void main() {
  float t = hash21(floor(gl_FragCoord.xy)-origin)*255.;
  outColor = vec4(floor(t)/255., fract(t),0.,1.);
}
`;
const FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + VIEW;
export const COURT_FRAG = FRAG + LIGHT + LATTICE + `
in vec3 vPosition,vNormal,vColor;
flat in highp int vMaterial;
uniform highp sampler2DShadow uShadow;
uniform highp sampler2D uLattice;
uniform vec3 uSeason;
out vec4 outColor;

float grainAt(vec2 p) {
  vec2 f = fract(p);
  vec2 q = floor(p)+f*f*(3.-2.*f);
  vec2 value = textureLod(uLattice,(q+origin+.5)/vec2(textureSize(uLattice,0)),0.).rg;
  return dot(value,vec2(1.,1./255.));
}

float patina(vec2 p) {
  float v = 0., a = .5;
  for (int i=0;i<3;i++) {
    v += a*grainAt(p);
    p = ROT*p+3.1;
    a *= .5;
  }
  return v/.875;
}

float sunlight(vec3 p,vec3 n) {
  vec3 q = sunSpace(p+.021*n)*.5+.5;
  if (max(abs(q.x-.5),abs(q.y-.5))>.499) return 1.;
  q.z -= .00019;
  vec2 t = .59/vec2(textureSize(uShadow,0));
  return .25*(texture(uShadow,q+vec3(t,0.))+texture(uShadow,q-vec3(t,0.))
    +texture(uShadow,q+vec3(-t.x,t.y,0.))+texture(uShadow,q+vec3(t.x,-t.y,0.)));
}

// Curved sebka strapwork with paired ridges, a central rosette and eight
// pointed stars. Keep the finest grooves filtered at gallery scale.
float carving(vec2 p,float width) {
  // Register the repeating unit to each bay so changes in scale land
  // behind the pilasters. The broad central bay has the largest motifs.
  float bay = sign(p.x)*floor((abs(p.x)+1.2)/3.2);
  float centre = 3.2*bay+.4*sign(bay);
  float detail = 1.+.141*abs(bay)+.133*hash21(vec2(bay,1.87));
  vec2 q = (p-vec2(centre,0.))*vec2(2.14,1.774)*detail;
  q.x += .051*sin(12.566*q.y);
  vec2 a = abs(fract(q)-.5);
  float d = a.x+a.y-.5;
  float ridge = ss(.078+width,.016,abs(d));
  float cut = ss(.051+width,.003,abs(abs(d)-.103));
  float oct = max(max(a.x,a.y),.7071*(a.x+a.y));
  float star = min(max(a.x,a.y),.7071*(a.x+a.y));
  float petal = ss(.063+width,.008,abs(star-.159));
  float hole = ss(.084+width,.01,oct);
  float incised = .5+.5*cos(49.*q.x)*cos(48.*q.y);
  float finial = ss(.055+width,.003,abs(length(a-.211)-.106));
  return .821+.239*ridge-.172*cut+.203*petal-.343*hole+.112*incised-.135*finial;
}

vec3 zellige(vec2 p,float width) {
  vec2 q = p*4.084;
  vec2 d = abs(fract(q)-.5);
  float a = max(d.x,d.y), b = (d.x+d.y)*.7071;
  float star = ss(.243+width,.222-width,min(a,b));
  float tessera = ss(.71,.94,d.x+d.y);
  float glaze = hash21(floor(q));
  vec3 ink = mix(vec3(.103,.124,.183),vec3(.099,.33,.276),step(.74,glaze));
  return mix(mix(vec3(.92,.84,.664),ink,star),vec3(.412,.221,.093),tessera);
}

// Centre, height, horizontal slope and intensity of one uplight, in
// portico coordinates. The cone broadens as it climbs the plaster.
float uplight(vec2 p, vec4 fixture) {
  vec2 q = p-fixture.xy;
  q.x = (q.x-q.y*fixture.z)/(.93+.23*max(q.y,0.));
  q.y *= .751;
  return fixture.w*exp(-dot(q,q));
}

// Warm fixtures directed up the gallery wall. The deep central passage
// receives only the spill. Under the vault the inner lip catches the light.
vec3 flood(vec3 p, vec3 n) {
  float x = abs(p.x);
  float hall = ss(30.12,33.7,p.z)*ss(7.18,6.41,p.y);
  float gate = ss(2.,2.87,x);
  float wall = ss(11.39,11.82,x)*ss(31.8,29.1,p.z);
  float lip = ss(29.68,29.93,p.z)*ss(30.487,30.201,p.z);
  // Only recessed walls and the inner lip receive direct beams.
  float beam = 0., inside = 0.;
  if (hall>0. || lip>0.) {
    bool left = p.x<0.;
    vec2 panel = vec2(x,p.y);
    beam = uplight(panel,left ? vec4(3.773,2.082,.117,.716) : vec4(4.184,2.312,-.198,.961))
         + uplight(panel,left ? vec4(6.59,2.53,-.12,.748) : vec4(7.179,2.377,.18,.636))
         + uplight(panel,left ? vec4(10.617,2.671,.31,1.134) : vec4(10.271,2.3,-.23,1.17));
  }
  if (hall>0.) {
    float wash = (.863+beam+.092*ss(6.,2.45,p.y))*ss(1.22,1.99,p.y);
    wash += .515*ss(2.12,1.39,p.y);
    wash *= .946+.062*cos(1.07*p.x);
    wash *= .883+.14*ss(3.85,6.31,x)+.095*ss(2.,4.88,p.y);
    wash += .068*sin(1.52*p.x+p.y*.5);
    wash += .385*ss(8.85,11.57,x)*ss(1.51,2.233,p.y);
    float entry = .231+.274*ss(1.721,5.62,p.y);
    entry += .311*ss(.109,.271,p.x+.091*sin(p.y*2.))*ss(5.068,4.89,p.y)*ss(36.,35.,p.z);
    entry += .305*ss(37.,39.,p.z)*ss(2.,3.57,p.y);
    entry += .186*ss(38.,40.,p.z)*ss(2.9,1.42,p.y);
    entry *= 1.-.59*ss(34.,34.1,p.z)*ss(36.,35.,p.z);
    inside = mix(entry,wash,gate)*ss(45.,37.1,p.z);
  }
  float arch = .668+.136*cos(.317*p.x)+.041*sin(1.721*x+1.);
  arch *= .936+.235*max(0.,-n.y)+.514*max(0.,n.z)+.223*n.x*sin(p.x*1.91);
  float soffit = lip*(.405+.656*gate)*(.45+.55*max(0.,-n.y));
  arch += soffit*(.874+.302*beam+.123*sin(p.x*1.191));
  arch *= 1.-.179*ss(6.1,6.795,p.y);
  arch += .082*ss(3.17,4.5,p.y)*ss(7.,5.,p.y)*ss(2.75,1.9,x);
  float upper = .571-.253*ss(8.75,13.27,p.y)+.039*cos(.535*p.x);
  float amount = mix(mix(arch,inside,hall),upper,ss(6.936,8.166,p.y));
  amount = mix(amount,.276+.842*ss(25.361,30.2,p.z)*ss(6.4,1.35,p.y),wall);
  amount *= .68+.32*ss(.07,1.1,p.y);
  vec3 lampColor = mix(vec3(1.,.697,.443),vec3(1.,.813,.667),ss(.991,1.961,amount));
  lampColor -= vec3(0.,.055,.151)*soffit;
  return amount*lampColor;
}

void main() {
  vec3 p = vPosition, n = normalize(vNormal);
  int mat = vMaterial;
  vec2 uv = abs(n.x)>.78 ? p.zy : p.xy;
  if (abs(n.y)>.79) uv = p.xz;
  float scale = length(fwidth(uv));
  // Fine grain can extend beyond the lattice on the long side walls.
  vec2 fine = uv*31.6;
  float grain = fine.x < 511. && fine.y < 1023. ? grainAt(fine) : vn(fine);
  float wear = patina(uv*.812+grainAt(uv*4.5)*.29);
  vec3 albedo = vColor * (.778+.307*wear+.116*grain);
  albedo *= 1.-.14*ss(.669,.871,patina(uv*3.614))-.07*grainAt(uv*vec2(.31,1.327));
  float cavity = 1.;
  float night = ss(.065,.92,uMisc.y);
  float exterior = ss(30.61,29.57,p.z);
  float greenery = 0., interior = 0.;
  if (mat == ${M.relief}) {
    float relief = carving(uv,min(.12,scale*1.09));
    // Worn patches lose their high ridges and expose the ochre base.
    float worn = ss(.503,.779,wear+.19*(grain-.5));
    albedo *= mix(vec3(relief),vec3(.901,.846,.782),worn*.847);
    if (p.z<30.2 && p.y>6.311) albedo *= .88+.17*sin(p.x*32.)*sin(p.y*32.);
  } else if (mat == ${M.mosaic}) {
    albedo = zellige(uv,min(.25,scale*1.62))*(.74+.4*grain);
  } else if (mat == ${M.earth}) {
    vec2 blocks = uv*vec2(.491,1.218);
    float seam = ss(.07,.0,abs(fract(blocks.y+.084*wear)-.5));
    albedo *= .77+.243*wear+.196*grainAt(uv*3.37)-.116*seam+.071*hash21(floor(blocks));
    float limewash = ss(.654,.78,wear+.152*(grain-.5));
    albedo += vec3(.141,.135,.117)*limewash;
  } else if (mat == ${M.cedar}) {
    albedo *= .721+.43*vn(uv*vec2(57.,2.));
  } else if (mat == ${M.screen}) {
    vec2 cells = abs(fract(uv*8.131)-.5);
    float bars = ss(.122,.013,abs(cells.x+cells.y-.5));
    albedo *= .361+1.137*bars;
    // The pierced door panels admit more light than the side galleries.
    float depth = ss(39.,40.,p.z);
    float glow = .714+.188*sin(1.781*p.x+p.y)+.089*grain+.122*cos(2.4*uv.x+1.8*p.y);
    interior = (1.-.791*bars)*glow*(.203+.241*depth)*ss(9.,6.,p.y);
  } else if (mat == ${M.marble}) {
    albedo *= .892+.15*vn(vec2(p.x+p.z+.24*p.y,p.y*.42)*18.);
    cavity *= .865+.135*ss(.144,.433,p.y);
  } else if (mat == ${M.myrtle}) {
    greenery = 1.;
    albedo *= uSeason*(.444+.81*grain+.398*grainAt(p.zy*9.73));
    cavity *= .51+.49*ss(.187,1.25,p.y);
  } else if (mat == ${M.stone}) {
    vec2 joint = abs(fract(uv*1.432)-.5);
    albedo *= .833-.256*ss(.463,.49,max(joint.x,joint.y));
  }
  // Keep recessed plaster dry. Only exposed upward ledges collect snow.
  float wet = uWeatherEnv.x*max(exterior,ss(6.8,7.4,p.y));
  albedo *= 1.-.223*wet;
  float catchment = 0.;
  if (mat == ${M.merlon} || mat == ${M.roof})
    catchment = ss(-.18,.61,n.y)+.28*ss(.5,.99,-n.z);
  if (mat == ${M.myrtle}) catchment = ss(.966,1.092,p.y+.064*grain);
  float frost = ss(.147,.794,uWeatherEnv.y*catchment*(.79+.51*grain));
  albedo = mix(albedo,vec3(.927,.962,1.),frost);

  // Night is uniform across the whole draw. During twilight both
  // sources contribute. At either endpoint skip the unused lighting.
  vec3 sunlightColor = vec3(0.), lamps = vec3(0.);
  if (night < 1.) {
    float deep = ss(30.03,34.467,p.z)*ss(7.16,6.501,p.y);
    cavity *= 1.-.327*deep-.214*ss(34.28,39.47,p.z)*ss(6.,5.,p.y);
    cavity *= 1.-.326*ss(6.244,6.799,p.y)*ss(7.335,6.832,p.y);
    float shadow = sunlight(p,n);
    float diffuse = max(dot(n,uKeyDir),0.);
    float sky = .736+.241*n.y;
    float cloud = uAtmosphereExt.y;
    vec3 indirect = (.537*uAmb+vec3(.359,.296,.227))*(sky+.187*cloud);
    indirect *= mix(vec3(1.),uSeason,.29)*cavity;
    vec3 direct = uKeyCol*(.205*diffuse*shadow*(1.-.85*cloud));
    vec3 bounce = vec3(.161,.111,.067)*deep*ss(37.,33.,p.z);
    sunlightColor = albedo*(indirect+direct+bounce);
    if (wet>0.) {
      vec3 view = normalize(eye()-p);
      float sheen = pow(max(dot(n,normalize(view+uKeyDir)),0.),18.);
      sunlightColor += wet*(.176*sheen*shadow*uKeyCol+.087*max(0.,n.y)*uAmb);
    }
  }
  if (night > 0.) {
    vec3 warm = flood(p,n);
    warm *= mix(1.,.245,greenery);
    if (mat == ${M.stone}) warm *= .25+.623*ss(19.,30.,p.z);
    if (mat == ${M.roof}) warm *= .541+.65*max(dot(n,normalize(vec3(-.53,.641,-.42))),0.);
    if (mat == ${M.cedar}) warm *= .647;
    warm *= 1.-.286*ss(8.414,11.862,abs(p.x))*ss(29.497,29.7,p.z)*ss(31.,30.,p.z);
    if (mat == ${M.marble}) warm *= .648+.404*max(-n.x,0.)+.268*ss(.64,.07,p.y);
    lamps = albedo*(warm+uAmb*.108+vec3(.025,.01,.007));
    lamps += vec3(1.,.543,.233)*interior;
  }
  vec3 col = mix(sunlightColor,lamps,night);
  col += vec3(.49,.63,.96)*uWeatherEnv.w;
  col = mix(col,uStageFog.rgb,(.022+uAtmosphereExt.x*.538)*ss(14.,46.,p.z));
  // Roll off the limestone highlights without washing out the unlit doorway.
  vec3 peak = max(col-.738,vec3(0.));
  col = min(col,vec3(.738))+peak/(1.+3.069*peak);
  outColor = vec4(col,1.);
}
`;

export const POOL_VERT = GL3_COMMON_HEADER + VIEW + `
layout(location=0) in vec2 aXZ;
out vec2 vWater;
void main() {
  vWater = aXZ;
  gl_Position = project(vec3(aXZ.x,0.,aXZ.y));
}
`;
export const POOL_FRAG = FRAG + `
in vec2 vWater;
uniform sampler2D uReflection;
uniform vec2 uBreeze;
out vec4 outColor;
void main() {
  vec2 water = vWater;
  vec2 uv = gl_FragCoord.xy/uRes;
  float rain = uWeatherEnv.z;
  float wind = ss(2.,14.,length(uBreeze));
  vec2 flow = water*vec2(1.634,3.85)-uTime*uBreeze*.262;
  vec2 drift = vec2(vn(flow),vn(flow+vec2(18.,11.)))-.5;
  // Jitter drop centres, then filter the rings where the pool recedes.
  vec2 grid = water*1.75;
  float resolved = ss(.84,.033,length(fwidth(grid)));
  vec2 seed = floor(grid);
  vec2 d = fract(grid)-.5-.24*(vec2(hash21(seed+4.15),hash21(seed-1.3))-.5);
  float age = fract(uTime*1.831+hash21(seed));
  float ring = length(d)-age*.364;
  vec2 drops = d*sin(ring*46.)*ss(.147,.0,abs(ring))*(1.-age)*resolved;
  vec2 delta = (.0042*drift*wind*(.2+.8*resolved)+.064*drops*rain)*vec2(.56,1.);
  vec2 tex = .5+margin*(uv+delta-.5);
  vec3 mirror = texture(uReflection,tex).rgb;
  float graze = eye().y/length(vec3(water.x-eye().x,eye().y,water.y));
  float reflected = .919-.357*ss(.032,.529,graze);
  vec3 body = mix(vec3(.042,.22,.213),vec3(.028,.018,.01),uMisc.y);
  outColor = vec4(mix(body,mirror,reflected)+.176*length(drops)*rain,1.);
}
`;
