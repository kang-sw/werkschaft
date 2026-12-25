import { LAKE_HEADER } from './ground-thaw-shaders.ts';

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
  float end = ss(-.05,.04,t)*ss(1.05,.89,t);
  float coverage = end*min(1.,width/pixel);
  float r = max(pixel*.68,width*.58);
  return coverage * vec2(ss(r*1.38,r*.32,abs(s)),ss(r,.0,abs(s-width)));
}

void main() {
  vec3 eye = meadowCam(uWin.w);
  vec3 ray = viewRay(viewQ()+F*uParallax.zw,meadowTilt(uWin.w));
  if (ray.y>=0.) discard;
  float dist = min(20000.,-eye.y/ray.y);
  vec3 hit = eye+dist*ray;
  gl_FragDepth = depthFromVz(hit.z,.75,18000.);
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
  vec3 body = skylight() * vec3(.18,.40,.61) * (.46+.54*sun);
  vec3 water = mix(body,reflected * vec3(.82,.91,.985),fresnel);
  float mist = ss(6.,31.,dist);
  vec3 horizon = mix(uStageFog.rgb,skylight()*vec3(1.06,1.28,1.45),.46+.36*dusk());
  water = mix(water,horizon,mist*.51);
  vec3 toSky = reflect(ray,normalize(vec3(slope.x,1.,slope.y)));
  float shine = pow(max(0.,dot(toSky,uKeyDir)),1300.);
  water += uKeyCol*sun*shine*(.19+.27*ripple);
  water *= (.27+.73*ao)*mix(.82,1.,sun);
  // Black ice terminates at a saw-toothed fracture line. In winter the
  // growth front moves offshore, almost welding the plates together.
  float ridge = .49-.194*p.y + .11*sin(2.5*p.y)+.04*sin(9.2*p.y);
  float front = min(ridge-p.x,11.9+.37*p.x-p.y);
  float grain = fbm3(p*28.);
  float frost = fbm3(q*vec2(3.7,15.));
  float edge = front + .23*(fbm4(p*2.)-.5) + .06*(grain-.5);
  float freeze = pow(uIce.x,1.6);
  edge += freeze*(1.1+.943*p.y+.69*max(p.x,0.)+2.5*freeze);
  edge -= 5.*uIce.z+1.04*uIce.w;
  float feather = clamp(fwidth(front)*.48,.013,.24);
  float sheet = ss(-feather,feather,edge);
  float lead = abs(p.y-9.3-.54*p.x-.34*sin(p.x*1.7)-.24*(frost-.5));
  sheet *= 1.-ss(.75,1.,uIce.x)*ss(.094,.031,lead)*ss(-1.4,.25,p.x);
  vec2 splitP = p + .012*(grain-.5)+.018*(fbm3(p*3.)-.5);
  vec2 lines = fracture(splitP,vec2(-3.04,3.52),vec2(-1.58,8.43),.014)
    + fracture(splitP,vec2(-1.58,8.43),vec2(-.78,9.91),.008)
    + fracture(splitP,vec2(-1.59,8.41),vec2(-4.95,9.86),.009)
    + fracture(splitP,vec2(-2.63,4.88),vec2(-1.,5.37),.007)
    + fracture(splitP,vec2(-1.,5.37),vec2(-.48,6.34),.018)
    + fracture(splitP,vec2(-.88,2.21),vec2(-1.,5.37),.011)
    + fracture(splitP,vec2(-.88,2.21),vec2(.48,4.37),.009)
    + fracture(splitP,vec2(-.06,3.52),vec2(1.49,6.21),.019)
    + fracture(splitP,vec2(1.49,6.21),vec2(5.2,7.02),.016)
    + fracture(splitP,vec2(1.49,6.21),vec2(.43,11.04),.011)
    + fracture(splitP,vec2(-1.2,3.34),vec2(-.27,4.24),.005)
    + fracture(splitP,vec2(-.27,4.24),vec2(.43,3.98),.006)
    + fracture(splitP,vec2(-2.53,4.73),vec2(-1.19,3.32),.006)
    + fracture(splitP,vec2(-1.48,8.49),vec2(-.35,14.31),.02);
  vec2 bubbles = p*41.;
  float air = ss(.193,.04,length(fract(bubbles)-.5))*ss(.75,.97,hash21(floor(bubbles)));
  float scratches = ss(.71,.84,vn(q*vec2(2.,117.)));
  vec3 clearIce = skylight()*vec3(.44,.62,.78)*(.83+.16*frost+.16*grain+.11*scratches+.33*air);
  vec3 sheen = blurred(uv+(grain-.5)*.002,vec2(.0004,.0039));
  vec3 slab = mix(clearIce,sheen,clamp(.15+fresnel*.84+.05*frost,0.,.94));
  float white = ss(.32,.83,uIce.x+frost*.18+.16*uWeatherEnv.y);
  float ridgeLine = p.y+.32*p.x + .71*fbm3(p*.82) + .12*grain;
  float drift = fbm4(vec2(.46*p.x,1.11*ridgeLine)+.18*frost);
  float scour = fbm3(vec2(1.28*p.x+.19*p.y,4.73*ridgeLine+1.4*drift));
  float resolved = ss(.28,.032,fwidth(ridgeLine));
  scour = mix(.5,scour,resolved);
  vec3 snow = skylight()*(.91+.21*drift)+uKeyCol*uKeyDir.y*.19*sun;
  snow *= .73+.33*ss(3.,16.,p.y)+.22*ss(.32,.69,drift)+.12*scour;
  snow += (scour-.44)*uKeyCol*.014*ss(11.,3.,p.y);
  slab = mix(slab,snow*(.904+.11*frost+.08*grain),white);
  slab *= ao*(.63+.37*sun);
  float exposed = 1.-white*ss(.42,.74,drift)*.57;
  slab *= 1.-.62*min(lines.x,1.)*exposed;
  slab += skylight()*(.44*lines.y*exposed+.24*ss(.048,.004,abs(edge)));
  float haze = 1.-exp(-dist*(.00029+.004*uAtmosphereExt.x));
  vec3 col = mix(water,slab,sheet);
  outColor = outputLight(mix(col,mix(horizon,uStageFog.rgb,uAtmosphereExt.x),haze));
}
`;
