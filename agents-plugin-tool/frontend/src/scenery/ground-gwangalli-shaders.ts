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
export const TREE_FRAG = SURFACE + `
in vec2 vLeaf;
void main() {
  vec3 leaf = vLeaf.x>0. ? forest(vLeaf.y) : vec3(.199,.136,.105);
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
  vec3 q = aPos*aSize.xyz;
  q.xz = turn*q.xz;
  vN=aNormal;
  vN.xz=turn*aNormal.xz;
  vWall=vec4(aSite.w,aSize.w,aPos.y,abs(aNormal.x));
  vPaint=rgb(aNormal.y>.9 ? aStyle.w : aStyle.z);
  float width = abs(aNormal.x)>.5 ? aSize.z : aSize.x;
  vec2 cells = max(vec2(1.),round(vec2(width,aSize.y)/vec2(aSite.w>2.5 ? 2.4 : 3.65,3.17)));
  vGrid=vec2(dot(aPos.xz,abs(aNormal.zx))+.5,aPos.y)*cells;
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
  vN=mat3(side,dir,up)*aNormal;
  vStyle=vec4(rgb(aStyle.x),aStyle.y);
  place(mix(aStart.xyz,aEnd.xyz,aPos.y)+side*aPos.x*aStart.w+up*aPos.z*aEnd.w);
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
vec3 sea(vec2 uv,vec3 ray,float z) {
  vec2 p=vec2(uParallax.x+ray.x*z,z);
  vec2 st=p*vec2(.041,.37);
  float a=vn(st+uTime*vec2(.17,.43));
  float b=vn(st*vec2(.42,.59)-uTime*vec2(.13,.27));
  float chop=.68*a+.32*b-.5;
  float night=ss(.14,.87,uMisc.y);
  vec2 d=vec2(.018*(b-.5),.068*chop)*(1.+uWeatherEnv.z);
  vec4 reflection=texture(uMirror,uv+d)*.36;
  for(int i=1;i<=3;i++) {
    vec2 offset=vec2(.00128,.008)*float(i);
    reflection+=.107*(texture(uMirror,uv+d+offset)+texture(uMirror,uv+d-offset));
  }
  vec3 sky=skyAt(normalize(vec3(ray.x,-ray.y,1.)));
  vec3 water=mix(vec3(.048,.365,.461),vec3(.041,.056,.136),night);
  water+=uSeason.w*vec3(.072,.025,.008)*(1.-night);
  float warm=ss(.51,.11,uKeyDir.y)*(1.-night)*(1.-uAtmosphereExt.y);
  water=mix(water,vec3(.359,.26,.319),warm);
  water=mix(water,uStageFog.rgb,.42*uAtmosphereExt.y);
  vec3 body=water*(.69+.21*chop)+sky*(.331+.203*chop);
  vec3 reflected=reflection.rgb*mix(vec3(.63,.76,.82),vec3(1.35,1.19,1.22),night);
  vec3 col=mix(body,body*(1.-reflection.a)+reflected,.58+night*.35);
  vec3 slope=normalize(vec3((b-.5)*.12,1.,chop*.28));
  vec3 sun=reflect(normalize(ray),slope);
  float spec=pow(max(0.,dot(sun,uKeyDir)),557.);
  col+=spec*uKeyCol*.169;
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
