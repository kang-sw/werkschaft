import * as S from './shaders.js';
export function buildWorlds(T, uniforms) {
 const material = (fragmentShader, extra = {}, vertexShader = S.worldVertex) => new T.ShaderMaterial({ vertexShader, fragmentShader, uniforms: { ...uniforms, ...extra }, side: T.DoubleSide });
 const stone=material(S.stoneFragment,{uRock:{value:0}}), rock=material(S.stoneFragment,{uRock:{value:1}}), mountain=material(S.mountainFragment);
 const steel=new T.MeshStandardMaterial({color:0x82959c,metalness:.88,roughness:.26});
 const darkSteel=new T.MeshStandardMaterial({color:0x28363d,metalness:.85,roughness:.36});
 const warmLight=new T.MeshBasicMaterial({color:new T.Color(2.4,1.48,.61)});
 const skyMat=material(S.skyFragment,{},S.skyVertex);skyMat.side=T.BackSide;skyMat.depthWrite=false;
 const matrix=new T.Matrix4(), object=new T.Object3D();
 const rand=(x)=>{const s=Math.sin(x*127.1+311.7)*43758.5453;return s-Math.floor(s);};
 function mesh(geo,mat,parent,x=0,y=0,z=0){const m=new T.Mesh(geo,mat);m.position.set(x,y,z);parent.add(m);return m;}
 class Batch {
  constructor(){this.positions=[];this.uvs=[];this.indices=[];}
  add(geometry, transform){const g=geometry.clone();if(transform)g.applyMatrix4(transform);const p=g.attributes.position,u=g.attributes.uv,offset=this.positions.length/3;this.positions.push(...p.array);for(let i=0;i<p.count;i++)this.uvs.push(u?u.getX(i):0,u?u.getY(i):0);if(g.index)for(const n of g.index.array)this.indices.push(n+offset);else for(let i=0;i<p.count;i++)this.indices.push(i+offset);g.dispose();}
  box(x,y,z,w,h,d,ry=0){object.position.set(x,y,z);object.rotation.set(0,ry,0);object.scale.set(w,h,d);object.updateMatrix();this.add(new T.BoxGeometry(1,1,1),object.matrix);}
  finish(mat,parent){const g=new T.BufferGeometry();g.setAttribute('position',new T.Float32BufferAttribute(this.positions,3));g.setAttribute('uv',new T.Float32BufferAttribute(this.uvs,2));g.setIndex(this.indices);g.computeVertexNormals();return mesh(g,mat,parent);}
 }
 function baseScene(){const scene=new T.Scene();const sky=mesh(new T.SphereGeometry(2500,48,24),skyMat,scene);sky.frustumCulled=false;sky.renderOrder=-10;const hemi=new T.HemisphereLight(0x9acbff,0x3a3b28,2.1);scene.add(hemi);const sun=new T.DirectionalLight(0xffe3ac,3.2);sun.position.set(-50,80,25);scene.add(sun);return {scene,hemi,sun};}
 function arcBand(batch,rx,rz,y,height,width,start=0,end=Math.PI*2){const segments=Math.ceil((end-start)*35);for(let i=0;i<segments;i++){const a=start+(end-start)*(i+.5)/segments;const da=(end-start)/segments;batch.box(Math.sin(a)*rx,y,Math.cos(a)*rz,Math.hypot(rx*Math.cos(a),rz*Math.sin(a))*da*1.025,height,width,Math.atan2(rz*Math.sin(a),rx*Math.cos(a)));}}
 function archedBay(width,height,depth){const s=new T.Shape();s.moveTo(-width/2,0);s.lineTo(width/2,0);s.lineTo(width/2,height);s.lineTo(-width/2,height);s.closePath();const a=width*.34,stem=height*.49,hole=new T.Path();hole.moveTo(-a,.02);hole.lineTo(-a,stem);hole.absarc(0,stem,a,Math.PI,0,true);hole.lineTo(a,.02);hole.closePath();s.holes.push(hole);return new T.ExtrudeGeometry(s,{depth,bevelEnabled:true,bevelSize:.04,bevelThickness:.04,bevelSegments:1,curveSegments:18});}
 function curveBay(g,theta,rx,rz,y){const out=g.clone(),p=out.attributes.position;for(let i=0;i<p.count;i++){const x=p.getX(i),z=p.getZ(i),a=theta+x/((rx+rz)*.5);p.setXYZ(i,Math.sin(a)*(rx+z),p.getY(i)+y,Math.cos(a)*(rz+z));}out.computeVertexNormals();return out;}
 const rome=baseScene(),ruins=new Batch(),detail=new Batch(),copper=new Batch();
 // Two actual ring walls; each opening goes all the way through the masonry.
 for(const ring of [{rx:45,rz:34,n:72,outer:false},{rx:49,rz:38,n:78,outer:true}]){
  const bayWidth=Math.PI*2*(ring.rx+ring.rz)*.5/ring.n;
  const arch=archedBay(bayWidth,6.25,ring.outer?1.7:1.25);
  for(let j=0;j<ring.n;j++){const a=j/ring.n*Math.PI*2;
   const heightLimit=ring.outer?(Math.sin(a*2.2)>.12?4:2):3;
   for(let level=0;level<heightLimit;level++){
    if(ring.outer&&level===3&&rand(j)> .65)continue;
    const g=curveBay(arch,a,ring.rx,ring.rz,level*7.05);ruins.add(g);g.dispose();
    const pillarA=a+bayWidth/((ring.rx+ring.rz)*.5)*.5;
    const px=Math.sin(pillarA)*(ring.rx-.2),pz=Math.cos(pillarA)*(ring.rz-.2);
    object.position.set(px,level*7.05+3.05,pz);object.rotation.set(0,pillarA,0);object.scale.set(1,1,1);object.updateMatrix();
    detail.add(new T.CylinderGeometry(.21,.27,5.85,10),object.matrix);
    detail.box(px,level*7.05+.28,pz,.72,.42,.72,pillarA);detail.box(px,level*7.05+6.03,pz,.8,.3,.8,pillarA);
   }
   // Broken cap stones produce a staggered, weathered skyline.
   if(ring.outer){const a2=a+.015,y=heightLimit*7.05;detail.box(Math.sin(a2)*ring.rx,y+rand(j)*.6,Math.cos(a2)*ring.rz,1.8,.45+rand(j+8)*.7,1.9,a2);}
  }
  arch.dispose();
  for(let l=0;l<(ring.outer?4:3);l++)arcBand(detail,ring.rx,ring.rz,l*7.05+6.52,.55,2.1);
  if(!ring.outer)arcBand(detail,ring.rx-.35,ring.rz-.35,21.4,.35,2.3);
 }

 const vaults=new Batch();for(let j=0;j<72;j++){const a=j/72*Math.PI*2;for(let l=0;l<2;l++)vaults.box(Math.sin(a)*48,l*7.05+2.65,Math.cos(a)*37,3.6,5.15,.15,a);}
 const vaultMat=material(S.stoneFragment.replace('lit(base,n,ao)','lit(base,n,ao)*.12'),{uRock:{value:0}});vaults.finish(vaultMat,rome.scene);
 ruins.finish(stone,rome.scene);detail.finish(stone,rome.scene);
 const arenaMat=new T.MeshStandardMaterial({color:0x8d7651,roughness:1});
 const arena=mesh(new T.CircleGeometry(1,120),arenaMat,rome.scene,0,-.6,0);arena.rotation.x=-Math.PI/2;arena.scale.set(37,25,1);
 const seating=new Batch();for(let i=0;i<15;i++)arcBand(seating,27+i*.98,18+i*.84,.4+i*.38,.45,.85);seating.finish(stone,rome.scene);
 const maze=new Batch();for(let row=-7;row<=7;row++){const z=row*2.25;const width=Math.sqrt(Math.max(0.,1-z*z/330))*48;maze.box(0,.55,z,width,1.6,.55);for(let col=-5;col<=5;col++){const x=col*4.2;if(Math.abs(x)<width*.48&&rand(row*31+col)>.23)maze.box(x,.8,z+.9,.48,2.1,2.2);}}
 // Reconstructed wooden arena walkway and hypogeum corridors.
 maze.finish(stone,rome.scene);const walkway=new Batch();for(let i=0;i<45;i++)walkway.box(8,1.95,-18+i*.8,5.5,.12,.74);walkway.finish(new T.MeshStandardMaterial({color:0x8a6943,roughness:.85}),rome.scene);
 for(let j=0;j<55;j++){const a=rand(j*4)*Math.PI*2;const r=12+rand(j*3)*18;object.position.set(Math.sin(a)*r,.2,Math.cos(a)*r*.7);object.rotation.set(rand(j)*2,rand(j+2)*3,0);object.scale.set(.3+rand(j+2)*1.6,.3+rand(j+3)*.7,.3+rand(j+4)*1.2);object.updateMatrix();copper.add(new T.IcosahedronGeometry(1,1),object.matrix);}copper.finish(stone,rome.scene);
 // The cabin is local to the moving viewpoint; the external shaft remains anchored.
 const cabin=new T.Group();rome.scene.add(cabin);const frame=new Batch();
 const glass=material(S.glassFragment);glass.transparent=true;glass.depthWrite=false;
 const cylinder=new T.CylinderGeometry(4.4,4.4,5.5,80,1,true,-Math.PI*.44,Math.PI*.88);const window=mesh(cylinder,glass,cabin,0,1.9,0);window.rotation.y=Math.PI;
 for(const x of [-2.75,2.75]){frame.box(x,1.7,-3.5,.16,6.2,.19);frame.box(x*.97,-.9,-3.5,.26,.26,.35);}
 for(const y of [-1.05,4.62]){const curve=new T.CatmullRomCurve3(Array.from({length:49},(_,i)=>{const a=(i/48-.5)*Math.PI*.88;return new T.Vector3(Math.sin(a)*4.4,y,-Math.cos(a)*4.4);}));mesh(new T.TubeGeometry(curve,72,.065,8,false),steel,cabin);}
 // Curved handrail in front and the subtle lower glass skirting.
 const handCurve=new T.CatmullRomCurve3(Array.from({length:49},(_,i)=>{const a=(i/48-.5)*Math.PI*.88;return new T.Vector3(Math.sin(a)*4.18,-.78,-Math.cos(a)*4.18);}));mesh(new T.TubeGeometry(handCurve,80,.043,10,false),steel,cabin);
 frame.box(-2.75,.1,-3.5,.1,2.3,.1);frame.box(2.75,.1,-3.5,.1,2.3,.1);
 frame.finish(steel,cabin);
 const floor=mesh(new T.CircleGeometry(4.3,80),darkSteel,cabin,0,-1.65,0);floor.rotation.x=-Math.PI/2;
 const grating=new Batch();for(let i=-22;i<=22;i++)grating.box(i*.17,-1.6,0,.016,.015,7.1);grating.finish(steel,cabin);
 const panel=mesh(new T.BoxGeometry(.48,1.15,.13),darkSteel,cabin,2.15,.6,-3.5);panel.rotation.y=-.3;
 const display=new T.CanvasTexture(makeDisplay());const indicator=mesh(new T.PlaneGeometry(.31,.38),new T.MeshBasicMaterial({map:display}),cabin,2.14,.84,-3.41);indicator.rotation.y=-.3;
 for(let i=0;i<3;i++){const b=mesh(new T.CylinderGeometry(.041,.041,.025,16),i===1?warmLight:steel,cabin,2.14,.6-i*.17,-3.41);b.rotation.x=Math.PI/2;}
 const shaft=new Batch();for(const x of [-3.2,3.2]){shaft.box(x,14,25.2,.14,37,.18);shaft.box(x,14,25.62,.05,37,.05);for(let y=-3;y<34;y+=3.5)shaft.box(x,y,25.4,.7,.12,.65);}
 shaft.finish(darkSteel,rome.scene);
 const counter=mesh(new T.BoxGeometry(.42,3.4,.52),steel,rome.scene,-3.38,19,25.6);
 function makeDisplay(level='L1'){const c=document.createElement('canvas');c.width=128;c.height=160;const ctx=c.getContext('2d');ctx.fillStyle='#13212a';ctx.fillRect(0,0,128,160);ctx.fillStyle='#bbdecf';ctx.font='48px monospace';ctx.textAlign='center';ctx.fillText(level,64,90);ctx.font='20px monospace';ctx.fillText('↑',64,135);return c;}
 function updateDisplay(e){const l='L'+(e<.34?1:e<.67?2:3);if(indicator.userData.level===l)return;indicator.userData.level=l;display.image=makeDisplay(l);display.needsUpdate=true;}
 const lake=baseScene();
 // A deterministic ridged field preserves a crisp, irregular ten-peak silhouette.
 const peaks=[[-158,76,-168],[-123,104,-195],[-88,91,-218],[-56,121,-239],[-19,106,-253],[19,128,-260],[54,111,-246],[91,121,-226],[125,98,-205],[163,78,-178]];

 function n2(x,z){const ix=Math.floor(x),iz=Math.floor(z),f=x-ix,g=z-iz,u=f*f*(3-2*f),v=g*g*(3-2*g);const a=rand(ix*31+iz*97),b=rand((ix+1)*31+iz*97),c=rand(ix*31+(iz+1)*97),d=rand((ix+1)*31+(iz+1)*97);return (a+(b-a)*u)*(1-v)+(c+(d-c)*u)*v;}
 function terrain(x,z){let h=-7;const wx=x+(n2(x*.03,z*.03)-.5)*17,wz=z+(n2(x*.02+100,z*.025)-.5)*17;for(const [px,ph,pz] of peaks){const dx=(wx-px)/39,dz=(wz-pz)/55,ang=Math.atan2(dz,dx),dist=Math.hypot(dx,dz);const ridge=.77+Math.sin(ang*5+px)*.13+Math.sin(ang*9)*.045;h=Math.max(h,ph*Math.pow(Math.max(0,1-dist*ridge),.86));}let r=0,a=1,sum=0,weight=1;for(let i=0;i<6;i++){const f=.035*2**i;let v=1-Math.abs(n2(wx*f,wz*f)*2-1);v*=v*weight;weight=Math.min(1,v*2);r+=v*a;sum+=a;a*=.5;}return h+(r/sum-.52)*43*Math.min(1,Math.max(0,h)/24);}

 const terrainGeo=new T.PlaneGeometry(440,310,320,225);terrainGeo.rotateX(-Math.PI/2);terrainGeo.translate(0,0,-217);const pp=terrainGeo.attributes.position;for(let i=0;i<pp.count;i++)pp.setY(i,terrain(pp.getX(i),pp.getZ(i)));terrainGeo.computeVertexNormals();mesh(terrainGeo,mountain,lake.scene);
 const shore=new T.PlaneGeometry(480,220,160,75);shore.rotateX(-Math.PI/2);shore.translate(0,0,-104);const sp=shore.attributes.position;
 function shoreHeight(x,z){return Math.max(-3,Math.pow(Math.abs(x)/68,1.7)*8+Math.sin(z*.026)*5+Math.sin(x*.08+z*.04)*1.7-7)+(z> -20?Math.max(0,(z+20)*.24):0);}
 for(let i=0;i<sp.count;i++)sp.setY(i,shoreHeight(sp.getX(i),sp.getZ(i)));shore.computeVertexNormals();mesh(shore,rock,lake.scene);
 const waterUniforms={uReflection:{value:null},uReflectionMatrix:{value:new T.Matrix4()}};const waterMat=material(S.waterFragment,waterUniforms,S.waterVertex);const water=mesh(new T.PlaneGeometry(420,390,170,170),waterMat,lake.scene,0,.08,-180);water.rotation.x=-Math.PI/2;
 const treeBatch=new Batch();
 for(let tier=0;tier<11;tier++){const y=.65+tier*.43,r=(1-tier/12)*.98;const geo=new T.BufferGeometry(),p=[],uv=[],ix=[];const n=18;for(let j=0;j<=n;j++){const a=j/n*Math.PI*2,scallop=1+Math.sin(j*2.7+tier)*.16;for(const [radius,yy] of [[r*.12,y+.75],[r*scallop,y-.12-rand(tier*22+j)*.18],[r*.32,y-.24]]){p.push(Math.cos(a)*radius,yy,Math.sin(a)*radius);uv.push(j/n,yy/5.5);}}for(let j=0;j<n;j++)for(let k=0;k<2;k++){let q=j*3+k;ix.push(q,q+3,q+1,q+1,q+3,q+4);}geo.setAttribute('position',new T.Float32BufferAttribute(p,3));geo.setAttribute('uv',new T.Float32BufferAttribute(uv,2));geo.setIndex(ix);geo.computeVertexNormals();treeBatch.add(geo);geo.dispose();}
 const tg=new T.BufferGeometry();tg.setAttribute('position',new T.Float32BufferAttribute(treeBatch.positions,3));tg.setAttribute('uv',new T.Float32BufferAttribute(treeBatch.uvs,2));tg.setIndex(treeBatch.indices);tg.computeVertexNormals();
 const trees=new T.InstancedMesh(tg,material(S.foliageFragment,{},S.foliageVertex),850);const trunks=new T.InstancedMesh(new T.CylinderGeometry(.045,.12,4.8,6),new T.MeshStandardMaterial({color:0x3b3427,roughness:1}),850);
 for(let i=0;i<850;i++){const z=-12-rand(i*5+2)*172;const side=i%2?1:-1;const shoreline=46+Math.max(0,-z-80)*.16;const x=side*(shoreline+rand(i*7+3)*78);const y=shoreHeight(x,z);const scale=.58+rand(i*9)*1.05;object.position.set(x,y,z);object.rotation.set(0,rand(i)*6.28,0);object.scale.setScalar(scale);object.updateMatrix();trees.setMatrixAt(i,object.matrix);object.position.y+=2.2*scale;object.updateMatrix();trunks.setMatrixAt(i,object.matrix);}
 lake.scene.add(trees,trunks);
 // Foreground stones have displaced, rounded granite profiles and weathered seams.
 const stones=new Batch();for(let i=0;i<34;i++){const x=(rand(i*17)-.5)*86,z=-5-rand(i*13)*15;const g=new T.SphereGeometry(1,18,12),p=g.attributes.position;for(let j=0;j<p.count;j++){const x=p.getX(j),y=p.getY(j),z=p.getZ(j),n=.87+.15*Math.sin(x*9+z*6)*Math.cos(y*8)+.08*Math.sin(z*16);p.setXYZ(j,x*n,y*n,z*n);}g.computeVertexNormals();object.position.set(x,shoreHeight(x,z)+.4,z);object.rotation.set(rand(i)*.8,rand(i+9)*6,rand(i+4)*.4);object.scale.set(1.2+rand(i)*3.9,.6+rand(i+1)*1.9,1.2+rand(i+2)*2.8);object.updateMatrix();stones.add(g,object.matrix);g.dispose();}stones.finish(rock,lake.scene);
 const woodMat=material(`${S.noise}${S.lighting}void main(){float grain=sin(vLocal.y*6.+fbm(vWorld*2.)*2.);vec3 c=mix(vec3(.34,.31,.23),vec3(.73,.72,.58),grain*.22+.65);gl_FragColor=vec4(lit(c,normalize(vNormal),.8),1.);}`);
 const logs=new T.Group();lake.scene.add(logs);for(let i=0;i<5;i++){const log=mesh(new T.CylinderGeometry(.15,.22,6+rand(i)*5,16,12),woodMat,logs,-22+i*9,1.2,-8-rand(i)*4);log.rotation.set(1.45,.4+i*.6,.9+i*.4);const branch=mesh(new T.CylinderGeometry(.045,.1,2.1,10),woodMat,log,.2,1.1,0);branch.rotation.z=-.9;}
 // Sunlit suspended particles are camera-depth-aware real 3D points.
 function motes(world,range){const p=[];for(let i=0;i<130;i++)p.push((rand(i*3)-.5)*range,rand(i*4)*25,10-rand(i*7)*70);const g=new T.BufferGeometry();g.setAttribute('position',new T.Float32BufferAttribute(p,3));const m=new T.ShaderMaterial({uniforms,transparent:true,depthWrite:false,blending:T.AdditiveBlending,vertexShader:`uniform float uTime;varying float vFade;void main(){vec3 p=position;p.x+=sin(uTime*.17+p.y)*1.3;p.y+=sin(uTime*.2+p.x)*.9;vec4 v=modelViewMatrix*vec4(p,1.);gl_Position=projectionMatrix*v;gl_PointSize=clamp(32./-v.z,1.,4.);vFade=clamp(-v.z/5.,0.,1.);}`,fragmentShader:`varying float vFade;void main(){float d=length(gl_PointCoord-.5)*2.;gl_FragColor=vec4(1.4,1.1,.63,(1.-smoothstep(.1,1.,d))*.4*vFade);}`});world.scene.add(new T.Points(g,m));}
 motes(rome,65);motes(lake,75);
 return {rome,lake,cabin,counter,water,waterUniforms,updateDisplay,materials:{steel,darkSteel},rand};
}
export function buildCompanion(T){
 const scene=new T.Scene(),root=new T.Group(),avatarRoot=new T.Group();scene.add(root,avatarRoot);
 const skin=new T.MeshToonMaterial({color:0xf2c5b0}),hair=new T.MeshToonMaterial({color:0x233c52}),coat=new T.MeshToonMaterial({color:0x758b91}),white=new T.MeshToonMaterial({color:0xe2ded1}),ink=new T.MeshBasicMaterial({color:0x192b3c});
 const add=(g,m,x,y,z,sx=1,sy=1,sz=1)=>{const o=new T.Mesh(g,m);o.position.set(x,y,z);o.scale.set(sx,sy,sz);root.add(o);return o;};
 const sphere=new T.SphereGeometry(1,40,28);
 add(sphere,coat,0,.55,0,.47,.5,.24);add(sphere,coat,-.45,.54,.03,.19,.29,.21).rotation.z=-.35;add(sphere,coat,.45,.54,.03,.19,.29,.21).rotation.z=.35;
 add(new T.CylinderGeometry(.085,.11,.25,24),skin,0,1.04,.02);
 const head=add(sphere,skin,0,1.37,.015,.255,.323,.232);const p=head.geometry.clone();const pos=p.attributes.position;for(let i=0;i<pos.count;i++){if(pos.getY(i)<0)pos.setX(i,pos.getX(i)*(.7+.3*(pos.getY(i)+1)));}p.computeVertexNormals();head.geometry=p;
 add(sphere,hair,0,1.46,-.07,.281,.34,.245);
 // Glossy almond eyes, warm cheeks and a small sculpted nose.
 for(const side of [-1,1]){add(sphere,white,side*.105,1.39,.218,.073,.034,.018);add(sphere,ink,side*.104,1.389,.234,.025,.032,.009);add(sphere,new T.MeshBasicMaterial({color:0xe1f4f3}),side*.098,1.401,.241,.008,.01,.004);add(sphere,new T.MeshToonMaterial({color:0xdca296}),side*.16,1.285,.19,.044,.016,.008);add(sphere,skin,side*.25,1.35,-.005,.036,.065,.043);}
 add(sphere,skin,0,1.315,.244,.026,.04,.033);add(sphere,new T.MeshBasicMaterial({color:0x9a655f}),0,1.235,.219,.046,.008,.009);
 for(let i=0;i<15;i++){const x=(i-7)*.039;const curve=new T.CatmullRomCurve3([new T.Vector3(x*.6,1.72,.03),new T.Vector3(x,1.64,.18),new T.Vector3(x*1.1+.035,1.47-Math.sin(i*1.8)*.06,.22)]);add(new T.TubeGeometry(curve,16,.035+(i%3)*.006,6,false),hair,0,0,0);}
 for(const side of [-1,1]){const curve=new T.CatmullRomCurve3([new T.Vector3(side*.22,1.6,.05),new T.Vector3(side*.26,1.33,.04),new T.Vector3(side*.23,1.08,.02)]);add(new T.TubeGeometry(curve,20,.048,8,false),hair,0,0,0);}
 add(new T.BoxGeometry(.065,.48,.024),white,0,.73,.235);for(const s of [-1,1])add(sphere,skin,s*.29,.32,.32,.14,.045,.08);
 const desk=new T.Group();scene.add(desk);const top=new T.Mesh(new T.BoxGeometry(1.75,.07,.7),new T.MeshStandardMaterial({color:0x575a55,roughness:.7}));top.position.set(0,.25,.25);desk.add(top);
 const laptop=new T.Mesh(new T.BoxGeometry(.88,.48,.035),new T.MeshStandardMaterial({color:0x202c36,metalness:.45,roughness:.3}));laptop.position.set(0,.46,.54);laptop.rotation.x=-.12;desk.add(laptop);const logo=new T.Mesh(new T.CircleGeometry(.034,32),new T.MeshBasicMaterial({color:0xb1cbd2}));logo.position.set(0,.46,.563);logo.rotation.x=-.12;desk.add(logo);
 const hemi=new T.HemisphereLight(0xabcfff,0x71614c,2.3),sun=new T.DirectionalLight(0xffdfb5,2.5),rim=new T.DirectionalLight(0xa3d9f3,3);sun.position.set(-3,4,4);rim.position.set(2,3,-3);scene.add(hemi,sun,rim);return {scene,root,avatarRoot,desk,hemi,sun,rim};
}
