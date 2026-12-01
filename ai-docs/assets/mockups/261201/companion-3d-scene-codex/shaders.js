export const noise = /* glsl */`
float hash(vec3 p){p=fract(p*.3183099+vec3(.1,.2,.3));p*=17.;return fract(p.x*p.y*p.z*(p.x+p.y+p.z));}
float noise3(vec3 p){vec3 i=floor(p),f=fract(p);f=f*f*(3.-2.*f);return mix(mix(mix(hash(i),hash(i+vec3(1,0,0)),f.x),mix(hash(i+vec3(0,1,0)),hash(i+vec3(1,1,0)),f.x),f.y),mix(mix(hash(i+vec3(0,0,1)),hash(i+vec3(1,0,1)),f.x),mix(hash(i+vec3(0,1,1)),hash(i+vec3(1,1,1)),f.x),f.y),f.z);}
float fbm(vec3 p){float s=0.,a=.55;for(int i=0;i<4;i++){s+=a*noise3(p);p=p*2.07+vec3(11.7,3.9,8.2);a*=.48;}return s;}
`;
export const worldVertex = /* glsl */`
varying vec3 vWorld,vNormal,vLocal; varying vec2 vUv;
void main(){vUv=uv;vLocal=position;vec4 p=modelMatrix*vec4(position,1.);vWorld=p.xyz;vNormal=normalize(mat3(modelMatrix)*normal);gl_Position=projectionMatrix*viewMatrix*p;}
`;
export const lighting = /* glsl */`
uniform float uTime,uStyle,uWarm,uBlue;uniform vec3 uSun,uSky;varying vec3 vWorld,vNormal,vLocal;varying vec2 vUv;
vec3 lit(vec3 albedo,vec3 normal,float ao){float nl=dot(normal,uSun);float soft=mix(max(nl,0.),smoothstep(-.2,.45,nl)*.88,uStyle*.6);vec3 sun=mix(vec3(1.05,.92,.74),vec3(1.35,.58,.22),uWarm);sun=mix(sun,vec3(.38,.48,.91),uBlue);vec3 hemi=mix(vec3(.045,.065,.09),vec3(.19,.29,.41),normal.y*.5+.5);hemi=mix(hemi,vec3(.12,.18,.36),uBlue);vec3 col=albedo*(hemi*ao+sun*soft);float rim=pow(1.-max(dot(normal,normalize(cameraPosition-vWorld)),0.),3.);col+=vec3(.48,.67,.8)*rim*.12*uStyle;float fog=1.-exp(-length(cameraPosition-vWorld)*.00065);return mix(col,uSky*.44,fog);}
`;
export const stoneFragment = /* glsl */`${noise}${lighting}
uniform float uRock;
void main(){vec3 n=normalize(vNormal);vec2 uv=abs(n.y)>.65?vWorld.xz:vec2(vWorld.x+vWorld.z,vWorld.y);vec2 b=uv*vec2(.9,1.7);b.x+=mod(floor(b.y),2.)*.5;vec2 f=fract(b);float mortar=(1.-smoothstep(.012,.035,min(min(f.x,1.-f.x),min(f.y,1.-f.y))));float grain=fbm(vWorld*3.3),pits=step(.78,noise3(vWorld*34.));float bands=sin(vWorld.y*18.+noise3(vWorld*2.)*4.)*.03;float block=hash(vec3(floor(b),0.));vec3 base=mix(vec3(.43,.30,.17),vec3(.72,.56,.36),grain*.7+block*.3);base*=1.-mortar*.28;base-=pits*.16+bands;float dirt=fbm(vWorld*.4);base*=.77+.27*dirt;vec3 rock=mix(vec3(.16,.24,.25),vec3(.52,.54,.49),grain);rock=mix(rock,vec3(.16,.24,.09),smoothstep(.55,.8,grain)*smoothstep(.1,.7,n.y));base=mix(base,rock,uRock);float ao=.75+.25*smoothstep(0.,2.,vWorld.y);gl_FragColor=vec4(lit(base,n,ao),1.);}
`;
export const mountainFragment = /* glsl */`${noise}${lighting}
void main(){vec3 n=normalize(vNormal);float strata=sin(vWorld.y*.42+noise3(vWorld*.06)*5.);float grain=fbm(vWorld*.23);vec3 base=mix(vec3(.038,.065,.095),vec3(.19,.21,.23),grain);base*=.65+.35*strata;float seams=pow(abs(sin(vWorld.y*.82+noise3(vWorld*.045)*3.)),22.);base*=1.-seams*.28;float slope=1.-n.y;float snow=smoothstep(65.,105.,vWorld.y+grain*14.-slope*35.);snow*=smoothstep(.08,.75,n.y+noise3(vWorld*.4)*.22);base=mix(base,vec3(.72,.83,.94),snow);float crevice=smoothstep(.08,.7,grain);vec3 col=lit(base,n,.67+.33*crevice);float haze=1.-exp(-length(vWorld-cameraPosition)*.0008);col=mix(col,uSky*.38,haze);gl_FragColor=vec4(col,1.);}
`;
export const skyVertex = /* glsl */`varying vec3 vDir;void main(){vDir=position;vec4 p=projectionMatrix*viewMatrix*modelMatrix*vec4(position,1.);gl_Position=p.xyww;}`;
export const skyFragment = /* glsl */`${noise}
varying vec3 vDir;uniform vec3 uSun,uSky;uniform float uTime,uWarm,uBlue,uStyle;
float density(vec3 p){float h=(p.y-95.)/70.;float shape=smoothstep(0.,.22,h)*(1.-smoothstep(.5,1.,h));vec3 q=p*.017+vec3(uTime*.003,0.,0.);float cluster=noise3(q*.32);float n=fbm(q);return max(0.,(n-.48+(.5-cluster)*.3)*4.5)*shape*smoothstep(.49,.66,cluster);}
void main(){vec3 rd=normalize(vDir);float h=max(rd.y,0.);vec3 zen=mix(vec3(.012,.115,.42),vec3(.14,.25,.51),uWarm);zen=mix(zen,vec3(.018,.037,.14),uBlue);vec3 horizon=mix(vec3(.35,.61,.89),vec3(1.12,.62,.36),uWarm);horizon=mix(horizon,vec3(.27,.34,.58),uBlue);vec3 col=mix(horizon,zen,pow(h,.42));float sd=max(dot(rd,uSun),0.);col+=mix(vec3(1.,.83,.55),vec3(.7,.53,.91),uBlue)*(pow(sd,36.)*.6+pow(sd,900.)*9.);col+=vec3(1.5,1.25,.9)*smoothstep(.99965,.99985,sd)*(1.-uBlue*.8);
if(rd.y>.012){float stepSize=6./max(rd.y,.12);vec3 p=rd*(95./max(rd.y,.025));float trans=1.;vec3 cloud=vec3(0.);for(int i=0;i<14;i++){float den=density(p);if(den>.005){float shade=exp(-density(p+uSun*26.)*7.6);vec3 light=mix(vec3(.28,.43,.66),vec3(1.45,1.47,1.38),shade);light=mix(light,light*vec3(1.24,.78,.48),uWarm*.7);light=mix(light,vec3(.25,.34,.6)+light*.25,uBlue);float silver=pow(sd,10.)*exp(-den*4.)*.75;float a=1.-exp(-den*stepSize*.055);cloud+=(light+silver)*a*trans;trans*=1.-a;}p+=rd*stepSize;}col=col*trans+cloud;float rays=pow(max(0.,sin(atan(rd.x-uSun.x,rd.z-uSun.z)*34.+1.8)),12.)*pow(sd,18.)*.09;col+=vec3(1.1,.91,.65)*rays;}
float star=pow(hash(floor(rd*1200.)),180.)*smoothstep(.05,.4,rd.y)*uBlue;col+=star*1.5;gl_FragColor=vec4(col,1.);}
`;
export const waterVertex = /* glsl */`
uniform float uTime;uniform mat4 uReflectionMatrix;varying vec3 vWorld;varying vec4 vReflect;
void main(){vec3 p=position;p.z+=sin(p.x*.6+uTime)*.025+sin(p.y*.8-uTime*.6)*.018;vec4 w=modelMatrix*vec4(p,1.);vWorld=w.xyz;vReflect=uReflectionMatrix*w;gl_Position=projectionMatrix*viewMatrix*w;}
`;
export const waterFragment = /* glsl */`${noise}
uniform sampler2D uReflection;uniform float uTime,uStyle,uWarm,uBlue;uniform vec3 uSun,uSky;varying vec3 vWorld;varying vec4 vReflect;
float wave(vec2 p){return sin(p.x*2.8+sin(p.y*1.7+uTime*.65)*1.5+uTime)*.07+sin(p.y*6.1-p.x*1.3-uTime*1.1)*.025+sin(p.x*12.+p.y*7.+uTime*1.7)*.009;}
void main(){vec2 p=vWorld.xz;float e=.04;float w=wave(p);vec3 n=normalize(vec3((w-wave(p+vec2(e,0.)))/e*.27,1.,(w-wave(p+vec2(0.,e)))/e*.27));vec3 view=normalize(cameraPosition-vWorld);float fres=.035+.965*pow(1.-max(dot(n,view),0.),4.);vec2 uv=vReflect.xy/vReflect.w;uv+=n.xz*.013;vec3 refl=texture2D(uReflection,clamp(uv,vec2(.002),vec2(.998))).rgb;float deep=1.-smoothstep(-160.,-25.,vWorld.z);vec3 body=mix(vec3(.025,.49,.43),vec3(.012,.24,.29),deep);body=mix(body,body*vec3(1.1,.81,.73),uWarm);body*=1.-uBlue*.65;vec3 col=mix(body,refl,clamp(fres*.85+.12,.1,.94));float sparkle=pow(max(dot(reflect(-uSun,n),view),0.),mix(350.,1150.,uStyle));float dots=pow(max(0.,sin(p.x*31.+uTime)*sin(p.y*37.-uTime*1.6)),20.);col+=vec3(3.8,3.5,2.6)*sparkle*(.55+dots);float shore=smoothstep(-35.,-8.,vWorld.z);float foam=smoothstep(.85,.97,fbm(vec3(p*1.5,uTime*.2)))*shore*.28;col+=foam*vec3(.5,.9,.78);gl_FragColor=vec4(col,1.);}
`;
export const foliageVertex = /* glsl */`
uniform float uTime;varying vec3 vWorld,vNormal;varying vec2 vUv;
void main(){vUv=uv;vec3 p=position;p.x+=sin(uTime*.7+p.y*1.7+instanceMatrix[3].x)*.04*p.y;vec4 w=modelMatrix*instanceMatrix*vec4(p,1.);vWorld=w.xyz;vNormal=normalize(mat3(modelMatrix*instanceMatrix)*normal);gl_Position=projectionMatrix*viewMatrix*w;}
`;
export const foliageFragment = /* glsl */`${noise}
uniform float uWarm,uBlue,uStyle;uniform vec3 uSun,uSky;varying vec3 vWorld,vNormal;varying vec2 vUv;
void main(){vec3 n=normalize(vNormal);float light=max(dot(n,uSun),0.);float needle=noise3(vWorld*30.);vec3 base=mix(vec3(.023,.085,.065),vec3(.16,.28,.10),vUv.y*.45+light*.5);vec3 col=base*(.6+light*1.6+needle*.25);col+=vec3(.28,.37,.11)*pow(max(dot(normalize(cameraPosition-vWorld),-uSun),0.),3.)*.25;col=mix(col,col*vec3(1.3,.84,.6),uWarm);col*=1.-uBlue*.5;float fog=1.-exp(-length(vWorld-cameraPosition)*.00085);gl_FragColor=vec4(mix(col,uSky*.65,fog),1.);}
`;
export const glassFragment = /* glsl */`${noise}
${lighting}
void main(){vec3 view=normalize(cameraPosition-vWorld);float f=pow(1.-abs(dot(view,normalize(vNormal))),4.);float streak=pow(max(0.,sin(vUv.x*28.+vUv.y*3.)),45.)*.14;float cloud=fbm(vec3(vUv*5.,1.));vec3 col=mix(vec3(.14,.39,.49),vec3(.81,.94,1.2),f);col+=streak+cloud*.1;gl_FragColor=vec4(col,.025+f*.25+streak*.2);}
`;
export const quadVertex = `varying vec2 vUv;void main(){vUv=uv;gl_Position=vec4(position.xy,0.,1.);}`;
export const blurFragment = /* glsl */`
uniform sampler2D tInput;uniform vec2 uStep;uniform float uThreshold;varying vec2 vUv;
vec3 readC(vec2 uv){vec3 c=texture2D(tInput,uv).rgb;return c*max(0.,max(c.r,max(c.g,c.b))-uThreshold)/max(.001,max(c.r,max(c.g,c.b)));}
void main(){vec3 c=readC(vUv)*.227027;c+=(readC(vUv+uStep*1.384615)+readC(vUv-uStep*1.384615))*.316216;c+=(readC(vUv+uStep*3.230769)+readC(vUv-uStep*3.230769))*.070270;gl_FragColor=vec4(c,1.);}
`;
export const postFragment = /* glsl */`
uniform sampler2D tScene,tBloom;uniform float uStyle,uWarm,uBlue,uTime;uniform vec2 uResolution;varying vec2 vUv;
vec3 aces(vec3 x){return clamp((x*(2.51*x+.03))/(x*(2.43*x+.59)+.14),0.,1.);}
void main(){vec3 c=texture2D(tScene,vUv).rgb;vec3 bloom=texture2D(tBloom,vUv).rgb;c+=bloom*(.13+uStyle*.22);c*=1.12;c=mix(c,c*vec3(1.045,1.015,.99),uStyle);c=aces(c);float lum=dot(c,vec3(.2126,.7152,.0722));c=mix(vec3(lum),c,1.+uStyle*.12);c+=vec3(-.012,.004,.018)*(1.-smoothstep(.1,.7,lum))*uStyle;float vignette=1.-.2*pow(length((vUv-.5)*vec2(1.,.8)),1.6);c*=vignette;float grain=fract(sin(dot(gl_FragCoord.xy,vec2(12.9898,78.233)))*43758.5453)-.5;c=pow(max(c,0.),vec3(1./2.2))+grain*.003;gl_FragColor=vec4(c,1.);}
`;
