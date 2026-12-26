import { GL3_COMMON_HEADER as HEADER } from '../companion-stage/shader-common.ts';
import { STAGE_WEATHER_UNIFORMS } from '../companion-stage/sky-adapter.ts';
import { VIEW } from './ground-gwangalli-shaders.ts';
import { mulberry32 } from './math-utils.ts';
import { QUAD } from './ground-pasture-draw.ts';
import type { PastureDrawKit, PastureScene } from './ground-pasture-draw.ts';
import type { Frame } from '../companion-stage/renderer.ts';

// Wall clock, including after suspension or a worker remount. The show has
// no simulation history. The same clock instant reproduces a whole volley.
export const SHOW = { periodSeconds: 600, durationSeconds: 60 } as const;
export function showTime(ms: number, night: number, reduced: boolean) {
  const t = (ms%(SHOW.periodSeconds*1000))/1000;
  return !reduced && night>=.8 && t>=0 && t<SHOW.durationSeconds ? t : null;
}

export const barges = Array.from({ length:18 }, (_,i): [number,number] => {
  if (i>=13) {
    const z=3140+75*Math.sin(i);
    return [z*(-.348+(i-13)*.061),z];
  }
  const z=i>=10 ? 2140+(i-10)*71 : i===8 ? 3030 : 2740+Math.sin(i*1.82)*143;
  return [z*(i>=10 ? .151+(i-10)*.056 : -.392+i*.043),z];
});
const SHELLS = barges.length;
export const STARS = 80;
const SEGMENTS = 7;
const colors = [0xff1736,0xffb938,0x74ffd8,0x5c71ff,0xff3e85,0xfffaf1,0xb268ff,0xff5026];
const INTERVAL = 4.6;

// Two rows of barges. Separate heights keep the small secondary salutes
// below the crowns of the big shells.
export function volley(seconds: number, data = new Float32Array(SHELLS*8)) {
  for(let i=0; i<SHELLS; i++) {
    const shift = (i*7%13)*.149 + (i%3===0 ? .93 : .62);
    const n = Math.floor((seconds-shift)/INTERVAL);
    const random = mulberry32(1581+n*103+i);
    const right = i>=10 && i<13, low = i===12;
    const [x,z] = barges[i]!;
    const y = i>=13 ? 231+random()*134 : low ? 126 : right ? 227+random()*113 : 281+random()*189;
    const size = (right ? 76 : 82)+random()*61;
    const birth = n*INTERVAL+shift;
    const age = birth<0 || birth>SHOW.durationSeconds-4.1 ? -5 : seconds-birth-1.46;
    const hue = i>=13 && (i+n)%2 ? 0xff143b : colors[(n*3+i*5+Math.floor(random()*3)+8)%colors.length]!;
    const k = i*8;
    data[k]=x; data[k+1]=y; data[k+2]=z; data[k+3]=age;
    data[k+4]=low ? 68 : size; data[k+5]=hue; data[k+6]=(i+n+4)%4; data[k+7]=random();
  }
  return data;
}

const COMMON = HEADER + VIEW + `
uniform vec4 uShell[${2*SHELLS}];
uniform vec2 uDrift;
out vec2 vQ;
out vec3 vColor;
`;

// Ribbon vertices sample successive points of a damped ballistic path.
// Four children of each crossette share the same parent until separation.
const SPARK = COMMON + `
out float vPhase;
const int stars=${STARS};
vec3 flight(vec3 dir,vec3 kick,float radius,float t,float drag) {
  vec3 v = dir*radius*(1.-exp(-drag*t));
  v+=kick*radius*max(0.,t-.57)*.457;
  v.y-=t*t*18.;
  v.xz+=uDrift*t;
  return v;
}
void main() {
  int slot=gl_InstanceID/stars, index=gl_InstanceID%stars;
  vec4 origin=uShell[2*slot], style=uShell[2*slot+1];
  float age=origin.w;
  bool rising=age<0., willow=style.z==2., split=style.z==3.;
  vec2 seed=vec2(float(index),style.w*114.);
  float life=(willow?2.81:2.26)-.44*hash21(seed);
  // The first star leaves a fading launch column after ignition.
  bool column=index==0;
  if(age< -1.46 || age>=life || (rising && !column) || (column && age>.67)) {
    gl_Position=vec4(2.,2.,2.,1.);
    return;
  }
  int vertex=gl_VertexID%6;
  float side=vertex==0 || vertex==3 || vertex==5 ? -1. : 1.;
  float u=float(gl_VertexID/6+(vertex==2 || vertex>=4 ? 1 : 0))/${SEGMENTS}.;
  vec2 base=vec2(float(split ? index/4 : index),seed.y);
  float theta=(base.x+hash21(base)*.62)*6.2831853/float(split ? stars/4 : stars);
  float z=hash21(base+1.8)*1.82-.91;
  vec3 dir=vec3(cos(theta),sin(theta),z);
  dir.xy*=sqrt(1.-z*z);
  float offset=float(index%4)*1.5708+hash21(base-14.)*1.57;
  vec3 kick=split ? vec3(cos(offset),sin(offset),0.) : vec3(0.);
  float radius=style.x*(.86+.25*hash21(base-3.));
  float drag=willow ? 1.51 : 2.13;
  float trail=willow ? 1.91 : style.z==0. ? .59 : 1.13;
  float t=max(.0,age-u*min(trail,age*.96));
  vec3 p=origin.xyz+flight(dir,kick,radius,t,drag);
  vec3 vel=flight(dir,kick,radius,t+.014,drag)-p+origin.xyz;
  if(column) {
    float f=clamp(1.+age/1.46,0.,1.);
    p.y=5.+(origin.y-5.)*f*(1.39-.39*f)*(1.-u*.89);
    vel=vec3(0.,1.,0.);
  }
  vec2 axis=normalize(vel.xy-vel.z*(p.xy-uParallax.xy)/p.z+vec2(1e-5));
  gl_Position=projectBay(p);
  gl_Position.xy+=vec2(-axis.y,axis.x)*side*(1.55-.48*u)*gl_Position.w*2./uRes;
  float fade=ss(life,life*.72,age);
  vec3 hue=rgb(style.y);
  if(willow) hue=mix(hue,vec3(1.,.58,.19),ss(.1,1.15,age));
  if(index%6==0) hue=mix(hue,vec3(1.),.82);
  vColor=column ? vec3(1.,.714,.351) : hue;
  float shimmer=.86+.14*sin(32.*age+seed.x*31.);
  vColor*=fade*shimmer*(column ? ss(-1.46,-1.24,age)*ss(.67,.0,age) : ss(.0,.15,age)*ss(2.84,1.32,age));
  vQ=vec2(side,u);
  vPhase=column ? 0. : 1.;
}
`;
const SPARK_FRAG = HEADER + STAGE_WEATHER_UNIFORMS + `
in vec2 vQ;
in vec3 vColor;
in float vPhase;
out vec4 outColor;
void main() {
  float x=abs(vQ.x), u=vQ.y;
  float energy=2.14*exp(-14.*x*x)+.39*exp(-4.*x*x);
  energy*=pow(1.-u,mix(1.35,.53,vPhase));
  vec3 c=vColor*energy+vec3(.45)*dot(vColor,vec3(.3))*exp(-u*19.-x*6.);
  outColor=vec4(c*exp(-2.51*uAtmosphereExt.x),0.);
}
`;

// The second quad is the footprint of the flash on the water. Its depth
// follows the water plane, so buildings, bridge and piers occlude the light.
const FLASH = COMMON + `
layout(location=0) in vec2 aCorner;
out vec3 vPulse;
flat out int vWater;
void main() {
  int k=gl_InstanceID/2;
  vec4 origin=uShell[k*2], style=uShell[k*2+1];
  float t=origin.w;
  vWater=gl_InstanceID%2;
  if(t<0. || t>2.96) { gl_Position=vec4(2.,2.,2.,1.); return; }
  vec3 p=origin.xyz;
  float r=style.x*(.69+.81*ss(.0,1.5,t));
  if(vWater==1) {
    p.xy=vec2(p.x,-91.)+aCorner*r*vec2(1.24,2.27);
  } else {
    p.xz+=uDrift*t*2.6;
    p.xy+=aCorner*r;
  }
  gl_Position=projectBay(p);
  vPulse=vec3(t,style.w,style.x);
  vQ=aCorner;
  vColor=rgb(style.y);
}
`;
const FLASH_FRAG = HEADER + VIEW + STAGE_WEATHER_UNIFORMS + `
in vec2 vQ;
in vec3 vColor, vPulse;
flat in int vWater;
out vec4 outColor;
void main() {
  float t=vPulse.x, r=length(vQ), flash=exp(-t*6.7), fade=ss(2.96,.5,t);
  vec3 c=mix(vColor,vec3(1.),flash*.34);
  gl_FragDepth=gl_FragCoord.z;
  if(vWater==1) {
    float slope=(1.-2.*gl_FragCoord.y/uRes.y+uProjection.w)/uProjection.y;
    float z=uParallax.y/max(.0001,slope);
    if(z>1./gl_FragCoord.w) discard;
    gl_FragDepth=depthFromVz(z,64.,15000.)-.000001;
    float wave=vn(vec2(vQ.x*8.,z*.371+t*.37)+vPulse.y);
    float x=vQ.x+.236*(wave-.5);
    c*=(.17+1.06*wave*wave)*exp(-abs(x)*5.7)*ss(1.,.26,r)*(fade+2.6*flash)*ss(0.,60.,1./gl_FragCoord.w-z);
  } else {
    float haze=fbm3(vQ*3.9+vPulse.y*31.+t*.194);
    c=c*(.42*flash+.246*fade)*exp(-r*r*3.6)
      +(.59*c+.41)*ss(1.,.28,r)*haze*(.39*flash+.161*fade);
  }
  outColor=vec4(c*exp(-2.51*uAtmosphereExt.x),0.);
}
`;

export function fireworkPass(kit: PastureDrawKit, gl: WebGL2RenderingContext, scene: PastureScene) {
  const shells = new Float32Array(SHELLS*8);
  function bind(p: WebGLProgram) {
    const source = gl.getUniformLocation(p,'uShell[0]'), wind = gl.getUniformLocation(p,'uDrift');
    return () => {
      gl.uniform4fv(source,shells);
      gl.uniform2f(wind,...scene.env!.windVec);
    };
  }
  const flash = kit.pass(FLASH,FLASH_FRAG,[[QUAD,[2]]],6,SHELLS*2,undefined,undefined,bind);
  const trails = kit.pass(SPARK,SPARK_FRAG,[],SEGMENTS*6,STARS*SHELLS,undefined,undefined,bind);
  return (frame: Frame, seconds: number) => {
    volley(seconds,shells);
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.ONE,gl.ONE);
    gl.depthMask(false);
    flash(frame);
    trails(frame);
    gl.disable(gl.BLEND);
    gl.depthMask(true);
    return 2;
  };
}
