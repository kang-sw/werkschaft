import { LAKE_HEADER } from './ground-thaw-shaders.ts';

// Use the same depth at the waterline when resolving plate coverage.
// Snow relief moves this plane and stays in the direct rendering path.
const WATER_HIT = `
  vec3 eye = meadowCam(uWin.w);
  vec3 ray = viewRay(viewQ()+F*uParallax.zw,meadowTilt(uWin.w));
  if (ray.y>=0.) discard;
  float dist = min(20000.,-eye.y/ray.y);
  vec3 hit = eye+dist*ray;
  gl_FragDepth = depthFromVz(hit.z,.75,18000.);
`;

export const WATER_DEPTH = LAKE_HEADER + `
void main() {
  ${WATER_HIT}
  outColor = vec4(0.);
}
`;

export const WATER = LAKE_HEADER + `
uniform highp sampler2D uMirror;

vec3 reflection(vec2 uv) {
  vec3 sampleCol = texture(uMirror,uv).rgb;
  return sampleCol / max(vec3(.006),1.-sampleCol);
}
vec3 blurred(vec2 uv, vec2 dx) {
  vec3 light = reflection(uv)*.2;
  for (int i=1;i<=4;i++) {
    vec2 d = float(i)*dx;
    light += .10 * (reflection(uv+d)+reflection(uv-d));
  }
  return light;
}

// The black fracture is bordered by a finer, offset white line of trapped
// air. Integrate each across its pixel footprint at grazing angles.
vec2 fracture(vec2 p, vec2 a, vec2 b, float width) {
  vec2 delta = b-a;
  float t = dot(p-a,delta)/dot(delta,delta);
  float s = dot(p-a,normalize(vec2(-delta.y,delta.x)));
  float pixel = max(.001,fwidth(s));
  float end = ss(-.015,.018,t)*ss(1.023,.971,t);
  float coverage = end*min(1.,1.45*width/pixel);
  float r = max(pixel*.68,width*.58);
  return coverage * vec2(ss(r*1.38,r*.32,abs(s)),ss(1.28*r,.0,abs(s-1.62*r)));
}

// Pressure ridges interrupt the wind-polished surface. Snow piles up on
// the downwind side in long tapering tongues. All lengths are in metres.
float snowHeight(vec2 p) {
  vec2 wind = vec2(p.x-.19*p.y,p.y+.19*p.x);
  float swell = fbm3(wind*vec2(.41,1.13));
  float crest = p.x+.37*p.y-1.61+.47*(swell-.5)+.09*(vn(p*6.)-.5);
  float ridge = .048*exp(-abs(crest)*7.)+.022*exp(-abs(crest-.31)*9.);
  float cut = wind.y+.54*swell+.31*vn(wind*.65);
  float drift = fbm3(vec2(.69*wind.x,2.68*cut));
  float comb = vn(vec2(1.92*wind.x,9.3*cut+drift*1.23));
  return .011+ridge*(.24+1.21*drift)+.035*swell+.024*ss(.41,.78,drift)+.006*comb;
}

// Search from the exposed side of the drift. At grazing angles a steep
// bank can intersect the ray more than once. Keep the nearest crossing.
float snowSurface(vec2 base, vec2 slope) {
  float top = .18;
  float bottom = 0.;
  for (int i=1;i<=18;i++) {
    float h = .18-float(i)*.01;
    if (snowHeight(base+slope*h)>h) {
      bottom = h;
      break;
    }
    top = h;
  }
  for (int i=0;i<6;i++) {
    float h = .5*(top+bottom);
    if (snowHeight(base+slope*h)>h) bottom = h;
    else top = h;
  }
  return .5*(top+bottom);
}

float grease(vec2 p) {
  vec2 q = plan(vec3(p.x,0.,p.y)).xy;
  vec2 offset = vec2(.003,0.);
  float mass = 0.;
  for (int i=0;i<19;i++) {
    float h = 1.-2.*texture(uHeight,q*.5+.5+offset).r;
    mass += ss(.0,.021,h);
    offset = mat2(-.853,.781,-.781,-.853)*offset;
  }
  return ss(1.,.86,max(abs(q.x),abs(q.y)))*mass/19.;
}

void main() {
  ${WATER_HIT}
  vec2 p = hit.xz;
  vec2 uv = (gl_FragCoord.xy/uRes-.5)*mirrorScale+.5;
  float ao = occlusion(hit,vec3(0.,1.,0.)), sun = directAt(hit,vec3(0.,1.,0.));
  // Capillary waves on the water between the windbreaks of the pack.
  float t = uTime*.29;
  vec2 q = vec2(p.x+.27*p.y,p.y-.14*p.x);
  float fetch = ss(3.,24.,p.y);
  float swell = vn(q*vec2(2.,8.)+vec2(.3*t,t));
  float ripple = vn(q*vec2(3.8,17.)+vec2(-t,1.8*t));
  float wave = swell+.54*ripple+.21*vn(q*vec2(22.,39.)-t)-.875;
  float chop = (.0015 + .005*fetch+.012*uWeatherEnv.z)*ss(0.,.6,ao)*ss(210.,55.,dist);
  vec2 slope = vec2(.27*(ripple-.5),wave)*chop;
  vec2 offset = uProjection.xy * slope;
  vec3 reflected = blurred(uv+offset,vec2(.14,1.)*chop*.18);
  float fresnel = .021+.96*pow(1.-abs(ray.y),5.);
  // At sunset the cold body of the lake goes grey. Let the grazing
  // reflection carry the peach and lavender of the low cloud deck.
  float low = dusk();
  vec3 body = mix(skylight()*vec3(.18,.40,.61),uAmb.g*vec3(.43,.56,.82),low)*(.92+.08*sun);
  vec3 tint = mix(vec3(.82,.91,.985),vec3(.98,.95,.96),low);
  vec3 water = mix(body,reflected*tint,fresnel);
  float mist = ss(6.,31.,dist);
  vec3 horizon = mix(uStageFog.rgb,skylight()*vec3(1.06,1.28,1.45),.46+.36*dusk());
  water = mix(water,horizon,mist*.37);
  vec3 toSky = reflect(ray,normalize(vec3(slope.x,1.,slope.y)));
  float shine = pow(max(0.,dot(toSky,uKeyDir)),1300.);
  water += uKeyCol*sun*shine*(.19+.27*ripple);
  // Floes shadow the direct glint and subsurface light. Darkening the
  // mirrored cloud deck here casts long opaque wedges across open water.
  water *= .35+.65*ao;

  float white = ss(.32,.91,uIce.x+.12*uWeatherEnv.y);
  float depth = white*ss(32.,9.,dist);
  vec2 footprint = vec2(dFdx(p.x),dFdy(p.y));
  float stepSize = max(.012,length(footprint)*.59);
  vec2 stepX = vec2(stepSize,0.);
  float level = .045;
  if (depth > 0.) {
    vec2 slopeSnow = depth*ray.xz/ray.y;
    level = snowSurface(p,slopeSnow);
    p += slopeSnow*level;
  }
  // Black ice terminates at a saw-toothed fracture line. In winter the
  // growth front moves offshore, almost welding the plates together.
  float ridge = .51-.18*p.y + .11*sin(2.5*p.y)+.04*sin(9.2*p.y);
  float front = min(ridge-p.x,11.9+.37*p.x-p.y);
  vec2 wind = vec2(p.x-.19*p.y,p.y+.19*p.x);
  float grain = fbm3(p*28.);
  float drift = fbm4(wind*vec2(.48,1.61));
  float groove = wind.y+.18*drift+.063*vn(wind*2.);
  float scour = fbm3(vec2(1.04*wind.x,groove*9.4));
  float dust = ss(.38,.76,drift+.41*(scour-.5)+.24*(grain-.5));
  float frost = fbm3(q*vec2(3.7,15.));
  float edge = front + .23*(fbm4(p*2.)-.5) + .06*(grain-.5);
  float freeze = pow(uIce.x,1.6);
  // Once the near leads close, the boundary is the offshore ice edge.
  // Extending the local fracture planes all the way to the horizon would
  // leave a long triangular spike as the weather turns colder.
  float shoal = fbm3(p*vec2(.053,.076));
  float offshore = 10.+freeze*(17.+136.*freeze*freeze);
  float apron = offshore*(.78+.47*shoal)-p.y+.14*p.x+1.5*(frost-.5);
  edge += freeze*(1.1+.87*p.y+.69*max(p.x,0.)+2.5*freeze);
  edge = mix(edge,apron,ss(.28,.66,freeze));
  edge -= 5.*uIce.z+1.04*uIce.w;
  float feather = clamp(fwidth(edge)*.48,.009,mix(.24,6.,freeze))+uIce.w*.18;
  float sheet = ss(-feather,feather,edge);
  water *= 1.-.31*ss(.091,.003,abs(edge))*(1.-uIce.w);
  float lead = abs(p.y-9.3-.54*p.x-.34*sin(p.x*1.7)-.24*(frost-.5));
  sheet *= 1.-ss(.75,1.,uIce.x)*ss(.132,.031,lead)*ss(-1.4,.25,p.x);
  vec2 splitP = p + .006*(grain-.5)+.012*(fbm3(p*3.)-.5);
  vec2 lines = fracture(splitP,vec2(-3.04,3.52),vec2(-1.58,8.43),.014)
    + fracture(splitP,vec2(-1.58,8.43),vec2(-.78,9.91),.008)
    + fracture(splitP,vec2(-1.59,8.41),vec2(-4.95,9.86),.009)
    + fracture(splitP,vec2(-2.636,4.88),vec2(-1.,5.37),.005)
    + fracture(splitP,vec2(-1.,5.37),vec2(-.48,6.34),.018)
    + fracture(splitP,vec2(-.88,2.21),vec2(-1.,5.37),.011)
    + fracture(splitP,vec2(-.88,2.21),vec2(.48,4.37),.009)
    + fracture(splitP,vec2(-.06,3.52),vec2(1.49,6.21),.019)
    + fracture(splitP,vec2(1.49,6.21),vec2(5.2,7.02),.016)
    + fracture(splitP,vec2(1.49,6.21),vec2(.43,11.04),.011)
    + fracture(splitP,vec2(-1.2,3.34),vec2(-.27,4.24),.009)
    + fracture(splitP,vec2(-.27,4.24),vec2(.43,3.98),.006)
    + fracture(splitP,vec2(-2.681,4.73),vec2(-1.2,3.34),.006)
    + fracture(splitP,vec2(-1.48,8.49),vec2(-.35,14.31),.02)
    + fracture(splitP,vec2(-.76,2.61),vec2(-.951,4.09),.005)
    + fracture(splitP,vec2(-1.86,2.63),vec2(-.91,3.09),.007);
  vec2 bubbles = p*41.;
  float air = ss(.193,.04,length(fract(bubbles)-.5))*ss(.75,.97,hash21(floor(bubbles)));
  float scratches = ss(.62,.82,vn(vec2(wind.x*3.4,groove*78.)));
  float resolved = ss(.18,.02,stepSize);
  float textureIce = .76+.36*grain+.098*frost+resolved*(.097*scratches+.29*air);
  float ndl = max(0.,uKeyDir.y);
  vec3 key = mix(uKeyCol,vec3(uKeyCol.g),dusk()*.43)*sun;
  vec3 clearIce = (skylight()*vec3(.67,.86,.94)*textureIce+key*ndl*.052)*(.53+.47*ss(2.4,5.9,p.y));
  vec3 sheen = blurred(uv+(grain-.5)*.006,vec2(.002,.0078));
  vec3 slab = mix(clearIce,sheen,min(.56,.053+fresnel*.31+.045*frost+dusk()*.19*ss(3.1,7.,p.y)));
  vec3 powder = skylight()*vec3(.96,1.,1.08)+key*ndl*.16;
  slab = mix(slab,powder,(.038+.37*dust+.13*scratches*dust)*resolved);
  if (uIce.w > 0.) {
    float clumps = grease(p);
    float suspension = ss(13.,4.,p.y)*ss(-.19,.4,p.x+.16*p.y);
    float concentration = clumps+.24*suspension+.24*(scour-.5)+.23*(grain-.5);
    float slush = ss(.036,.57,concentration)*ss(.19,.81,uIce.w);
    float needles = vn(vec2(wind.x*11.,groove*83.+scour*2.));
    float frazil = ss(.47,.86,grain+.48*(needles-.5)+.13*(frost-.5));
    vec3 greaseIce = mix(clearIce*.76,powder,.14*dust+.47*frazil);
    water = mix(water,greaseIce,slush*.79);
  }
  if (white > 0.) {
    vec3 surface = vec3(p.x,depth*level,p.y);
    float light = directAt(surface,vec3(0.,1.,0.));
    float dx = snowHeight(p+stepX)-snowHeight(p-stepX);
    float dz = snowHeight(p+stepX.yx)-snowHeight(p-stepX.yx);
    vec3 n = normalize(vec3(-dx*depth,2.*stepSize,-dz*depth));
    vec3 diffuse = skylight()*vec3(.98,1.04,1.11)*(.86+.31*ss(.02,.085,mix(.045,level,depth)));
    vec3 snow = diffuse + mix(uKeyCol,vec3(uKeyCol.g),dusk()*.46)*light*max(0.,dot(n,uKeyDir))*.16;
    ao = mix(ao,occlusion(surface,n),white);
    snow *= 1.+resolved*(.09*(scour-.5)+.12*(grain-.5)+.12*(dust-.5));
    slab = mix(slab,snow,white);
    gl_FragDepth = depthFromVz(hit.z*(1.-depth*level/eye.y),.75,18000.);
  }
  slab *= ao;
  float exposed = 1.-white*(.61+.383*dust);
  slab *= 1.-.66*min(lines.x,1.)*exposed;
  slab += powder*(.37*min(lines.y,1.)*exposed+.091*ss(.035,.004,abs(edge)));
  float haze = 1.-exp(-dist*(.000069+.004*uAtmosphereExt.x));
  vec3 col = mix(water,slab,sheet);
  col = mix(col,mix(horizon,uStageFog.rgb,uAtmosphereExt.x),haze);
  // At grazing incidence the bank and its reflection meet within
  // a pixel. Sample just inside the reflection so filtering across the
  // mirror horizon cannot draw a bright step at the land/water cutoff.
  if (hit.z > 1800. && white < 1.) {
    vec2 inward = vec2(0.,1./float(textureSize(uMirror,0).y));
    col = mix(col,reflection(uv-inward),.82*ss(1800.,4400.,hit.z)*(1.-white));
  }
  outColor = outputLight(col);
}
`;
