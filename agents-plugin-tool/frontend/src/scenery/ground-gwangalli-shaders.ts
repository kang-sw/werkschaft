import { GL3_COMMON_HEADER as HEADER } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS, TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';

export const HEADING = -.16;
export const EYE = 415;
export const VIEW = `
uniform vec4 uParallax;
vec4 projectBay(vec3 p) {
  return projectWin(p,vec3(uParallax.xy,0.),0.,64.,15000.);
}
vec3 rgb(float value) {
  int c = int(value);
  return vec3(c>>16,(c>>8)&255,c&255)/255.;
}
`;

const LIGHT = `
uniform vec4 uSeason;
uniform vec3 uLight;
vec3 lightSpace(vec3 p) {
  vec3 horizontal = normalize(vec3(uLight.z,0.,-uLight.x));
  vec3 up = cross(uLight,horizontal);
  vec3 v = p-vec3(0.,100.,2010.);
  return vec3(dot(v,horizontal)/2200., dot(v,up)/1730.,-dot(v,uLight)/4700.);
}
`;
const VERT = HEADER + VIEW + LIGHT + `
uniform int uPass;
layout(location=0) in vec3 aPos;
layout(location=1) in vec3 aNormal;
out vec3 vWorld, vN;
vec3 facingSides(vec3 center,mat3 basis) {
  if(uPass==2) return vec3(1.);
  vec3 eye=vec3(uParallax.x,uPass==1 ? -uParallax.y : uParallax.y,0.);
  return step(vec3(0.),(eye-center)*basis)*2.-1.;
}
void place(vec3 p) {
  vWorld = p;
  if(uPass==2) gl_Position = vec4(lightSpace(p),1.);
  else gl_Position = projectBay(vec3(p.x,uPass==1 ? -p.y : p.y,p.z));
}
`;
export const DEPTH = `#version 300 es
precision highp float;
void main() {}
`;
const SURFACE = HEADER + STAGE_WEATHER_UNIFORMS + LIGHT + `
in vec3 vWorld, vN;
uniform highp sampler2DShadow uDepth;
out vec4 outColor;
float night() { return ss(.14,.87,uMisc.y); }
float gold() { return ss(.49,.12,uKeyDir.y)*(1.-night())*(1.-uAtmosphereExt.y); }
float sun(vec3 n) {
  vec3 p = lightSpace(vWorld+n*.81);
  float r = max(abs(p.x),abs(p.y));
  if (r>=1. || uMisc.y>=.87) return 1.;
  float v = texture(uDepth,p*.5+.5-vec3(0.,0.,.00011));
  return mix(v,1.,ss(.9,1.,r));
}
vec3 forest(float f) {
  vec3 spring = mix(vec3(.31,.48,.134),vec3(.74,.83,.42),f);
  spring = mix(spring,vec3(1.,.75,.84),ss(.64,.8,f));
  vec3 summer = mix(vec3(.021,.117,.055),vec3(.26,.511,.083),f);
  vec3 fall = mix(vec3(.32,.139,.062),vec3(1.,.59,.098),f);
  vec3 frost = mix(vec3(.14,.15,.19),vec3(.6,.52,.45),f);
  return uSeason.x*spring+uSeason.y*summer+uSeason.z*fall+uSeason.w*frost;
}
vec4 shade(vec3 paint,vec3 n,float occlusion,vec3 glow) {
  if(vWorld.y<0.) discard;
  float z = vWorld.z;
  float dark = night(), warm = gold();
  float high = ss(3000.,6680.,z);
  float cloud = uAtmosphereExt.y;
  paint *= (1.-.22*uWeatherEnv.x);
  paint = mix(paint,vec3(.96,.99,1.),ss(.07,.82,uWeatherEnv.y*max(0.,n.y)));
  vec3 ambient = mix(vec3(.53,.511,.48)+.22*uAmb,vec3(.617,.489,.472),warm)*(1.-.31*cloud);
  ambient = mix(ambient,vec3(.069,.089,.157),dark);
  vec3 direct = (.171+.063*warm)*uKeyCol*sun(n)*max(0.,dot(n,uKeyDir))*(1.-dark);
  vec3 season = vec3(1.) + uSeason.w*vec3(-.116,-.018,.142)+uSeason.z*vec3(.124,.018,-.073);
  vec3 col = paint*(ambient*occlusion+direct)*mix(season,vec3(1.),dark);
  col += dark*glow;
  float d = max(0.,z-531.)*(.000106+.000056*uSeason.y+.000041*uSeason.x+.000057*high);
  d = mix(d,.000064*z+.32*high,dark)+(.000104*cloud+.00123*uAtmosphereExt.x)*z;
  vec3 haze = mix(vec3(.585,.726,.823),vec3(.999,.653,.461),warm);
  haze = mix(haze,uStageFog.rgb,.75*cloud);
  haze = mix(haze,vec3(.098,.132,.271)+vec3(.064,.052,.058)*high,dark);
  haze = mix(haze,uStageFog.rgb,ss(.42,.92,uAtmosphereExt.x));
  col = mix(haze,col,exp(-d)) + vec3(.39,.51,.77)*uWeatherEnv.w;
  return vec4(col,1.);
}
`;

export const COAST = VERT + `
void main() { vN=aNormal; place(aPos); }
`;
export const COAST_FRAG = SURFACE + `
void main() {
  vec3 n = normalize(vN);
  vec2 p = vWorld.xz+vec2(.32,.17)*vWorld.y;
  float crown = fbm3(p*.094), stand = fbm4(p*.009);
  float f = clamp(.93*stand+.81*crown-.365,0.,1.);
  vec3 pine = mix(forest(f),vec3(.073,.226,.162),.71*ss(.51,.79,stand));
  float slope = ss(.03,.91,dot(n,uKeyDir));
  pine *= (.6+.35*crown)*(.59+.41*slope);
  float park = max(ss(.32,.68,stand),ss(9.,80.,vWorld.y));
  vec3 land = mix(vec3(.285,.281,.27),pine,park);
  if (vWorld.z<2000. && vWorld.y<4.98) land=vec3(.89,.78,.63);
  n = normalize(n+vec3(crown-.5,0.,vn(p*.17)-.5)*1.18*park);
  outColor = shade(land,n,.87,vec3(.17,.079,.027)*(1.-park)*crown);
}
`;

export const TREE = VERT + `
layout(location=2) in float aLeaf;
layout(location=3) in vec4 aSite;
layout(location=4) in vec2 aVar;
out vec2 vLeaf;
void main() {
  vN=aNormal;
  vLeaf=vec2(aLeaf,aVar.x);
  vec3 q = aPos;
  if(aLeaf>0.) q.xz*=1.-.46*uSeason.w;
  place(aSite.xyz+q*aSite.w*vec3(1.,.8+.54*aVar.y,1.));
}
`;
const CROWN = `
in vec2 vLeaf;
float foliage() {
  float noise=vn(vN.xy*6.+vN.z*1.5+vLeaf.y*71.);
  if(vLeaf.x>0. && length(vN*vec3(1.,1.,.5))>.51+.24*noise) discard;
  return noise;
}
`;
export const TREE_DEPTH = HEADER + `
in vec3 vN;
` + CROWN + `
void main() { foliage(); }
`;
export const TREE_FRAG = SURFACE + CROWN + `
void main() {
  float tint=foliage();
  vec3 leaf = vLeaf.x>0. ? forest(vLeaf.y)*(.64+.52*tint) : vec3(.199,.136,.105);
  outColor=shade(leaf,normalize(vN),.84,vec3(0.));
}
`;

export const CITY = VERT + `
layout(location=2) in vec4 aSite;
layout(location=3) in vec4 aSize;
layout(location=4) in vec4 aStyle;
out vec4 vWall;
out vec3 vPaint;
out vec2 vGrid;
void main() {
  mat2 turn = mat2(aStyle.x,aStyle.y,-aStyle.y,aStyle.x);
  mat3 basis=mat3(aStyle.x,0.,aStyle.y, 0.,1.,0., -aStyle.y,0.,aStyle.x);
  vec3 sides=facingSides(aSite.xyz+vec3(0.,aSize.y*.5,0.),basis);
  vec3 pos=aPos*sides;
  pos.y+=(1.-sides.y)*.5;
  vec3 q = pos*aSize.xyz;
  q.xz = turn*q.xz;
  vN=basis*(aNormal*sides);
  vWall=vec4(aSite.w,aSize.w,pos.y,abs(aNormal.x));
  vPaint=rgb(vN.y>.9 ? aStyle.w : aStyle.z);
  float width = abs(aNormal.x)>.5 ? aSize.z : aSize.x;
  vec2 cells = max(vec2(1.),round(vec2(width,aSize.y)/vec2(aSite.w>2.5 ? 2.4 : 3.65,3.17)));
  vGrid=vec2(dot(pos.xz,abs(aNormal.zx))+.5,pos.y)*cells;
  place(aSite.xyz+q);
}
`;
export const CITY_FRAG = SURFACE + `
in vec4 vWall;
in vec3 vPaint;
in vec2 vGrid;
void main() {
  vec3 n=normalize(vN);
  float kind=vWall.x, id=vWall.y, h=vWall.z;
  float ao=.68+.32*ss(.0,.43,h);
  vec3 surface=vPaint*(.91+.09*vn((vWorld.xz+vWorld.y)*.52));
  vec3 glow=vec3(0.);
  if(kind>.5 && abs(n.y)<.1) {
    vec2 tile=floor(vGrid), q=abs(fract(vGrid)-.5);
    float pane=hash21(tile+id*69.);
    float floorLight=hash21(vec2(tile.y,id*37.));
    float office=step(2.5,kind);
    float edge=step(.5,vWall.w)*(1.-office);
    vec2 halfSize=mix(vec2(.341-.13*edge,.294),vec2(.437,.39),office);
    vec2 fw=min(vec2(.24),.41*fwidth(vGrid));
    vec2 aperture=1.-smoothstep(halfSize-fw,halfSize+fw,q);
    float window=aperture.x*aperture.y;
    vec3 glass=mix(vec3(.089,.146,.206),vPaint,office*.67);
    glass*=.58+.421*pane+.23*floorLight;
    glass+=office*vec3(.23,.259,.304)*ss(.45,1.,h);
    surface=mix(surface,glass,window);
    float lit=ss(.68,.76,pane+.38*(floorLight-.57)+.29*(id-.4));
    vec3 light=mix(vec3(1.,.64,.29),vec3(.59,.839,1.),ss(.26,.71,hash21(tile*7.12+id)));
    glow=window*light*lit*(.74+.67*floorLight);
    glow+=vec3(.099,.17,.282)*office*window*(.29+.35*floorLight);
    glow+=vec3(.49,.269,.098)*ss(.29,.01,h)*id;
    if(kind>3.5) glow+=vec3(.21,.517,.96)*ss(.47,.497,q.x)*.76;
  }
  outColor=shade(surface,n,ao,glow);
}
`;

export const BEAM = VERT + `
layout(location=2) in vec4 aStart;
layout(location=3) in vec4 aEnd;
layout(location=4) in vec2 aStyle;
out vec4 vStyle;
void main() {
  vec3 dir=normalize(aEnd.xyz-aStart.xyz);
  vec3 side=abs(dir.y)>.9999 ? vec3(1.,0.,0.) : normalize(vec3(-dir.z,0.,dir.x));
  vec3 up=cross(side,dir);
  mat3 basis=mat3(side,dir,up);
  vec3 sides=facingSides(.5*(aStart.xyz+aEnd.xyz),basis);
  vec3 pos=aPos*sides;
  pos.y+=(1.-sides.y)*.5;
  vN=basis*(aNormal*sides);
  vStyle=vec4(rgb(aStyle.x),aStyle.y);
  place(mix(aStart.xyz,aEnd.xyz,pos.y)+side*pos.x*aStart.w+up*pos.z*aEnd.w);
}
`;
export const BEAM_FRAG = SURFACE + `
in vec4 vStyle;
void main() { outColor=shade(vStyle.rgb,normalize(vN),1.,vStyle.rgb*vStyle.a); }
`;

export const LAMP = HEADER + VIEW + `
uniform int uPass;
layout(location=0) in vec2 aCorner;
layout(location=1) in vec4 aSource;
layout(location=2) in vec2 aPower;
out vec2 vQ;
out vec3 vLight;
void main() {
  vec3 p=aSource.xyz;
  if(uPass==1) p.y=-p.y;
  gl_Position=projectBay(p-vec3(0.,0.,1.5));
  gl_Position.xy+=aCorner*aPower.x*uProjection.xy;
  vQ=aCorner;
  vLight=rgb(aSource.w)*aPower.y;
}
`;
export const LAMP_FRAG = HEADER + STAGE_WEATHER_UNIFORMS + `
in vec2 vQ;
in vec3 vLight;
out vec4 outColor;
void main() {
  float r=length(vQ);
  float star=exp(-min(abs(vQ.x),abs(vQ.y))*52.-r*6.);
  float power=1.65*exp(-r*r*169.)+.49*exp(-r*4.8)+.54*star;
  outColor=vec4(vLight*power*ss(.14,.87,uMisc.y)*exp(-.0012*uAtmosphereExt.x/gl_FragCoord.w),0.);
}
`;

// Colour and depth come from the exact current eye. Alpha is coverage,
// so the live sky and waves still move behind the cached geometry.
export const BAY = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + VIEW + `
uniform sampler2D uCity, uMirror;
uniform highp sampler2D uZ;
uniform vec4 uSeason;
out vec4 outColor;
vec3 skyAt(vec3 ray) {
  const float c=cos(${HEADING}), s=sin(${HEADING});
  ray.xz=mat2(c,-s,s,c)*ray.xz;
  vec3 sky=sampleStageSkyLinear(ray);
  vec3 air=mix(uStageFog.rgb,vec3(.044,.053,.127),uMisc.y);
  sky=mix(air,sky,ss(-.018,.095,ray.y));
  sky+=uMisc.y*vec3(.095,.042,.019)*exp(-max(0.,ray.y)*26.);
  float bank=ss(.42,.92,uAtmosphereExt.x)*ss(.17,.02,ray.y);
  return mix(pow(aces(sky),vec3(.91)),uStageFog.rgb,bank);
}
// Project a pixel onto the sea plane. Fade the short waves before their
// crests alias, including when a small viewport looks across the far bay.
float wave(vec2 p,float scale,float footprint,vec2 drift) {
  return (vn(p/scale+uTime*drift)-.5)*ss(1.55,.42,footprint/scale);
}
vec3 sea(vec2 uv,vec3 ray,float z) {
  vec2 p=vec2(uParallax.x+ray.x*z,z);
  float footprint=2.*z*z/(uParallax.y*uProjection.y*uRes.y);
  float swell=wave(p,94.,footprint,vec2(.021,.048));
  vec2 crosswind=mat2(.8,-.6,.6,.8)*p+26.*swell;
  float a=wave(crosswind,35.,footprint,vec2(.064,-.093));
  float b=wave(p+vec2(13.*a,18.*swell),16.,footprint,vec2(-.04,.18));
  float c=wave(crosswind,7.5,footprint,vec2(-.18,-.29));
  float ripples=wave(vec2(p.x*.72+p.y*.14,p.y+8.*a),10.,footprint,vec2(.14,.26));
  float chop=.29*swell+.56*a+.64*b+.6*c+.74*ripples;
  float night=ss(.14,.87,uMisc.y), cloud=uAtmosphereExt.y;
  float rough=1.+uWeatherEnv.z;
  vec3 view=normalize(ray);
  // The reflected structures have coverage alpha. Smear mostly in
  // elevation and keep the contact at the foot of each pier legible.
  vec2 shift=vec2(.0069*(a-b+.78*c),.018*chop)*rough;
  vec2 center=uv+shift*uProjection.xy*.5;
  vec2 blur=vec2(.00032,.00142+.00237*night)*uProjection.xy*rough;
  vec4 mirror=texture(uMirror,center)*.25;
  for(int i=1;i<=3;i++) {
    vec2 delta=blur*float(i);
    mirror+=.125*(texture(uMirror,center+delta)+texture(uMirror,center-delta));
  }

  vec3 light=stageSunDir();
  const float co=cos(${HEADING}), si=sin(${HEADING});
  light.xz=mat2(co,si,-si,co)*light.xz;
  float warm=ss(.55,.14,light.y)*(1.-night)*(1.-cloud);
  vec3 deep=mix(vec3(.003,.241,.314),vec3(.027,.123,.182),warm);
  deep+=uSeason.w*vec3(.072,.025,.008);
  deep=mix(deep,uStageFog.rgb,.37*cloud);
  deep=mix(deep,vec3(.019,.036,.086),night);
  // Rough water averages a broad patch of sky. Bias the steep reflected
  // rays toward the bright horizon, preserving the colour of the low sun.
  float elevation=mix(-view.y,.087,.63+.28*warm)+shift.y*3.;
  vec3 sky=skyAt(normalize(vec3(ray.x+shift.x,elevation,1.)));
  float az=dot(normalize(view.xz),vec2(light.z,-light.x));
  float facing=max(0.,dot(view.xz,light.xz));
  float haze=facing*exp(-42.*az*az);
  sky=mix(sky,uStageFog.rgb,.16*warm);
  sky+=vec3(.25,.14,.049)*warm*haze;
  float grazing=clamp(1.+view.y+.052*chop,0.,1.);
  float fresnel=.021+.979*pow(grazing,5.);
  vec3 surface=mirror.rgb*(1.-.26*warm)+sky*(1.-mirror.a);
  surface=mix(surface,sky,.13+warm*(.12+.17*haze));
  float amount=.144+fresnel+warm*(.064+.69*view.y+.085*haze);
  vec3 col=mix(deep,surface,clamp(amount,0.,1.));
  col+=chop*(.046+.045*warm)*(1.-night);
  col=mix(col,deep*.84+mirror.rgb*vec3(1.09,1.,1.06)+sky*.24*(1.-mirror.a),night);

  // The key light crosses towards the moon during dusk. The path of
  // sun glitter stays under the solar azimuth as the sunlight fades.
  float across=(az+.032*(a-b))/(.018-.04*view.y);
  float along=(-view.y-light.y-.16*chop)/.118;
  float sparkle=ss(-.07,.29,chop+.65*b+.49*c)+.105;
  float path=facing*exp(-across*across-along*along)*sparkle;
  col+=path*uSunCol*.236*(1.-.42*mirror.a)*ss(.52,.08,uMisc.y)*(1.-cloud);
  float fog=ss(0.,1.,uAtmosphereExt.x)*.9;
  fog=mix(fog,1.-exp(-.00123*z*uAtmosphereExt.x),ss(.42,.92,uAtmosphereExt.x));
  col=mix(col,uStageFog.rgb,fog);
  return col;
}
void main() {
  vec2 uv=gl_FragCoord.xy/uRes;
  vec2 q=(uv*2.-1.-uProjection.zw)/uProjection.xy;
  vec4 city=texture(uCity,uv);
  gl_FragDepth=texture(uZ,uv).r;
  if(city.a<.999) {
    vec3 ray=vec3(q,1.);
    float z=uParallax.y/max(-q.y,.0001);
    vec3 color=z>14000. ? skyAt(normalize(ray)) : sea(uv,ray,z);
    city.rgb+=color*(1.-city.a);
    if(z<14000.) gl_FragDepth=min(gl_FragDepth,depthFromVz(z,64.,15000.));
  }
  outColor=vec4(city.rgb,1.);
}
`;
