import { getWorlds, patchSettings, readAvatar } from './mock-api.js';
import { buildWorlds, buildCompanion } from './scenes.js';
import { quadVertex, blurFragment, postFragment } from './shaders.js';
const $ = id => document.getElementById(id);
let runtime;
try {
 runtime = await import('./companion-vrm-runtime.mjs').catch(() => import('../../../../agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs')).catch(() => import('../../../../../agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs'));
 await start(runtime);
} catch (error) {
 console.error(error);$('boot').replaceChildren(Object.assign(document.createElement('p'),{textContent:'This world could not start. Use a WebGL2 browser and serve the folder from a local web server. '+error.message}));
}
async function start({ THREE:T, GLTFLoader, VRMLoaderPlugin, VRMUtils }) {
 const response=await getWorlds();if(response.error)throw new Error(response.error.message);
 let state=response.data.settings;const worldsInfo=response.data.scenes;
 const reduced=matchMedia('(prefers-reduced-motion: reduce)').matches;if(reduced)state=(await patchSettings({autoRide:false})).data;
 const canvas=$('scene'),gl=canvas.getContext('webgl2',{antialias:true,alpha:false,powerPreference:'high-performance'});if(!gl)throw new Error('WebGL2 is not available.');
 const renderer=new T.WebGLRenderer({canvas,context:gl,antialias:true});renderer.setPixelRatio(Math.min(devicePixelRatio,1.5));renderer.outputColorSpace=T.LinearSRGBColorSpace;renderer.toneMapping=T.NoToneMapping;renderer.autoClear=false;
 const uniforms={uTime:{value:0},uStyle:{value:state.style},uWarm:{value:0},uBlue:{value:0},uSun:{value:new T.Vector3(-.42,.67,.5).normalize()},uSky:{value:new T.Color(.47,.68,.87)}};
 const worlds=buildWorlds(T,uniforms),comp=buildCompanion(T);
 const camera=new T.PerspectiveCamera(48,1,.1,4000),reflectionCamera=new T.PerspectiveCamera(48,1,.1,4000),compCamera=new T.PerspectiveCamera(35,1,.1,50);
 const target=new T.Vector3(),position=new T.Vector3(),look=new T.Vector3(),up=new T.Vector3(0,1,0);
 const renderOptions={type:T.HalfFloatType,format:T.RGBAFormat,minFilter:T.LinearFilter,magFilter:T.LinearFilter,depthBuffer:true};
 const sceneTarget=new T.WebGLRenderTarget(1,1,renderOptions),bloomA=new T.WebGLRenderTarget(1,1,{...renderOptions,depthBuffer:false}),bloomB=bloomA.clone(),reflection=new T.WebGLRenderTarget(768,432,renderOptions);
 worlds.waterUniforms.uReflection.value=reflection.texture;
 const postScene=new T.Scene(),postCamera=new T.OrthographicCamera(-1,1,1,-1,0,1);
 const blur=new T.ShaderMaterial({vertexShader:quadVertex,fragmentShader:blurFragment,depthTest:false,depthWrite:false,uniforms:{tInput:{value:sceneTarget.texture},uStep:{value:new T.Vector2()},uThreshold:{value:1.05}}});
 const post=new T.ShaderMaterial({vertexShader:quadVertex,fragmentShader:postFragment,depthTest:false,depthWrite:false,uniforms:{...uniforms,tScene:{value:sceneTarget.texture},tBloom:{value:bloomB.texture},uResolution:{value:new T.Vector2()}}});
 const quad=new T.Mesh(new T.PlaneGeometry(2,2),post);quad.frustumCulled=false;postScene.add(quad);
 let width=1,height=1,vrm=null,frameId=0,frame=0,elapsed=0,last=performance.now(),elevation=state.elevation,ridePhase=Math.acos(1-2*state.elevation),dragging=false,dragX=0,dragY=0,orbitX=0,orbitY=0,zoom=1,pointerX=0,pointerY=0,uiLast=0,toastTimer=0;
 function toast(message){$('toast').textContent=message;$('toast').classList.add('show');clearTimeout(toastTimer);toastTimer=setTimeout(()=>$('toast').classList.remove('show'),3500);}
 function resize(){const r=$('viewport').getBoundingClientRect();width=Math.max(1,r.width);height=Math.max(1,r.height);renderer.setSize(width,height,false);camera.aspect=width/height;camera.updateProjectionMatrix();const dpr=renderer.getPixelRatio();sceneTarget.setSize(Math.round(width*dpr),Math.round(height*dpr));bloomA.setSize(Math.max(1,Math.round(width*dpr/3)),Math.max(1,Math.round(height*dpr/3)));bloomB.setSize(bloomA.width,bloomA.height);post.uniforms.uResolution.value.set(width*dpr,height*dpr);reflection.setSize(Math.min(960,Math.round(width)),Math.min(640,Math.round(height)));compCamera.aspect=camera.aspect;compCamera.updateProjectionMatrix();}
 new ResizeObserver(resize).observe($('viewport'));resize();
 function select(container,key,value){for(const el of container.querySelectorAll('[data-'+key+']')){const active=el.dataset[key]===value;el.classList.toggle('active',active);el.setAttribute('aria-pressed',String(active));}}
 function sync(){const info=worldsInfo.find(w=>w.id===state.scene);$('title').innerHTML=info.title;$('location').textContent=info.location;$('description').innerHTML=info.description;$('sceneSubtitle').textContent=info.subtitle;$('sceneNumber').textContent=info.number;$('dockWorld').textContent=info.name;
 select(document,'scene',state.scene);select($('times'),'time',state.time);select($('angles'),'angle',state.angle);
 $('rideControls').hidden=state.scene!=='rome';$('ride').textContent=state.autoRide?'Ⅱ Pause ride':'▷ Play ride';$('ride').setAttribute('aria-pressed',String(state.autoRide));$('companion').checked=state.companion;$('parallax').checked=state.parallax;$('styleValue').textContent=Math.round(state.style*100)+'% anime';$('experience').classList.toggle('docked',state.docked);$('layout').querySelector('span').textContent=state.docked?'Cinematic view':'Dock preview';
 uniforms.uStyle.value=state.style;resize();}
 async function update(patch){const r=await patchSettings(patch);if(r.error){toast(r.error.message);return;}state=r.data;sync();}
 for(const el of document.querySelectorAll('[data-scene]'))el.addEventListener('click',()=>{orbitX=orbitY=0;zoom=1;update({scene:el.dataset.scene});});
 for(const el of document.querySelectorAll('[data-time]'))el.addEventListener('click',()=>update({time:el.dataset.time}));
 for(const el of document.querySelectorAll('[data-angle]'))el.addEventListener('click',()=>{orbitX=orbitY=0;zoom=1;update({angle:el.dataset.angle});});
 $('style').oninput=e=>{state.style=Number(e.target.value)/100;uniforms.uStyle.value=state.style;$('styleValue').textContent=e.target.value+'% anime';};$('style').onchange=()=>update({style:state.style});
 $('elevation').oninput=e=>{const next=Number(e.target.value)/100;ridePhase=Math.acos(1-2*next);state.elevation=next;state.autoRide=false;$('ride').textContent='▷ Play ride';$('ride').setAttribute('aria-pressed','false');};$('elevation').onchange=()=>update({elevation:state.elevation,autoRide:false});
 $('ride').onclick=()=>update({autoRide:!state.autoRide,elevation:state.elevation});
 $('companion').onchange=e=>update({companion:e.target.checked});$('parallax').onchange=e=>update({parallax:e.target.checked});
 let wideCompanion=false;
 function toggleDock(){if(!state.docked)wideCompanion=state.companion;update({docked:!state.docked,companion:!state.docked?true:wideCompanion});}
 $('layout').onclick=toggleDock;$('undock').onclick=toggleDock;
 function toggleHud(){const hidden=$('hud').classList.toggle('hidden');$('hudToggle').setAttribute('aria-expanded',String(!hidden));$('hud').inert=hidden;}
 $('hudToggle').onclick=toggleHud;document.addEventListener('keydown',e=>{if(e.key.toLowerCase()==='h'&&!['INPUT','SELECT','TEXTAREA'].includes(e.target.tagName))toggleHud();if(e.key==='Escape'&&state.docked)toggleDock();});
 canvas.addEventListener('pointerdown',e=>{dragging=true;dragX=e.clientX;dragY=e.clientY;canvas.setPointerCapture(e.pointerId);});
 canvas.addEventListener('pointermove',e=>{if(dragging){orbitX=Math.max(-.65,Math.min(.65,orbitX+(e.clientX-dragX)*.002));orbitY=Math.max(-.3,Math.min(.35,orbitY+(e.clientY-dragY)*.0015));dragX=e.clientX;dragY=e.clientY;}pointerX=e.offsetX/width-.5;pointerY=e.offsetY/height-.5;});
 canvas.addEventListener('pointerup',()=>dragging=false);canvas.addEventListener('pointercancel',()=>dragging=false);canvas.addEventListener('pointerleave',()=>{pointerX=pointerY=0;});canvas.addEventListener('wheel',e=>{e.preventDefault();zoom=Math.max(.75,Math.min(1.3,zoom+e.deltaY*.0004));},{passive:false});
 let loadGeneration=0;
 async function loadAvatar(file){const generation=++loadGeneration;$('avatarStatus').textContent='Reading local avatar…';$('upload').disabled=true;const data=await readAvatar(file);if(data.error){$('avatarStatus').textContent=data.error.message;$('upload').disabled=false;return;}
  try {const bytes=data.data.bytes,view=new DataView(bytes);if(bytes.byteLength<20||view.getUint32(0,true)!==0x46546c67)throw new Error('Use a self-contained binary VRM.');const jsonLength=view.getUint32(12,true);const json=JSON.parse(new TextDecoder().decode(new Uint8Array(bytes,20,jsonLength)));for(const entry of [...(json.images||[]),...(json.buffers||[])])if(entry.uri&&!entry.uri.startsWith('data:'))throw new Error('This avatar references external assets. Export a self-contained VRM.');
   const manager=new T.LoadingManager();manager.setURLModifier(url=>{if(url.startsWith('blob:')||url.startsWith('data:'))return url;throw new Error('External avatar resources are disabled.');});const loader=new GLTFLoader(manager);loader.register(parser=>new VRMLoaderPlugin(parser));const gltf=await loader.parseAsync(bytes,'');const next=gltf.userData.vrm;if(!next)throw new Error('The file does not contain a VRM humanoid.');if(generation!==loadGeneration){VRMUtils.deepDispose(next.scene);return;}VRMUtils.rotateVRM0(next);
   if(vrm){comp.avatarRoot.remove(vrm.scene);VRMUtils.deepDispose(vrm.scene);}vrm=next;const box=new T.Box3().setFromObject(vrm.scene),size=box.getSize(new T.Vector3());const scale=1.7/Math.max(size.y,.01);vrm.scene.scale.setScalar(scale);vrm.scene.position.set(-(box.min.x+box.max.x)*.5*scale,-box.min.y*scale,0);for(const [side,sign] of [['left',1],['right',-1]]){const arm=vrm.humanoid.getNormalizedBoneNode(side+'UpperArm');if(arm)arm.rotation.z=sign*-1.12;const lower=vrm.humanoid.getNormalizedBoneNode(side+'LowerArm');if(lower)lower.rotation.y=sign*-.4;}
   comp.avatarRoot.add(vrm.scene);comp.root.visible=false;await update({companion:true});$('avatarStatus').textContent=data.data.name+' · loaded locally';toast('Your companion is here.');
  }catch(error){console.warn(error);$('avatarStatus').textContent=error.message;toast('Could not load this avatar: '+error.message);}finally{if(generation===loadGeneration)$('upload').disabled=false;}
 }
 $('upload').onclick=()=>$('file').click();$('file').onchange=e=>{if(e.target.files[0])loadAvatar(e.target.files[0]);e.target.value='';};
 let dragDepth=0;document.addEventListener('dragover',e=>{e.preventDefault();});document.addEventListener('dragenter',e=>{if(e.dataTransfer?.types.includes('Files')){e.preventDefault();dragDepth++;$('viewport').classList.add('dragover');}});document.addEventListener('dragleave',()=>{if(--dragDepth<=0){dragDepth=0;$('viewport').classList.remove('dragover');}});document.addEventListener('drop',e=>{e.preventDefault();dragDepth=0;$('viewport').classList.remove('dragover');if(e.dataTransfer.files[0])loadAvatar(e.dataTransfer.files[0]);});
 function setCamera(dt,instant=false){const par=state.parallax&&!reduced?pointerX*.035:0,tilt=state.parallax&&!reduced?pointerY*.012:0;const angle=state.angle;camera.fov=(state.docked?48:angle==='detail'?38:48)*zoom;camera.updateProjectionMatrix();
  if(state.scene==='rome'){position.set(0,4.5+elevation*17,30);target.set(-5+(orbitX+par)*52,(4.5+elevation*17)+(angle==='up'?15:angle==='detail'?-6:-3)+(orbitY+tilt)*45,-22);worlds.cabin.position.set(0,position.y,30);worlds.counter.position.y=27-elevation*17;worlds.updateDisplay(elevation);}
  else{position.set(angle==='detail'?12:0,angle==='detail'?6:8,angle==='detail'?3:14);target.set((orbitX+par)*200,angle==='up'?75:31+(orbitY+tilt)*130,-165);}
  if(instant){camera.position.copy(position);look.copy(target);}else{camera.position.lerp(position,1-Math.exp(-dt*5));look.lerp(target,1-Math.exp(-dt*5));}if(state.scene==='rome')worlds.cabin.position.copy(camera.position);camera.up.copy(up);camera.lookAt(look);camera.updateMatrixWorld();
  compCamera.position.set(state.docked?0:-.3,1.35,state.docked?2.95:3.6);compCamera.lookAt(0,state.docked?1.04:1.1,0);compCamera.updateMatrixWorld();
 }
 const bias=new T.Matrix4().set(.5,0,0,.5,0,.5,0,.5,0,0,.5,.5,0,0,0,1);
 function drawReflection(){reflectionCamera.copy(camera);reflectionCamera.position.y=.16-camera.position.y;reflectionCamera.up.set(0,-1,0);reflectionCamera.lookAt(look.x,.16-look.y,look.z);reflectionCamera.updateMatrixWorld();const clip=new T.Plane(new T.Vector3(0,1,0),-.1).applyMatrix4(reflectionCamera.matrixWorldInverse),cp=new T.Vector4(clip.normal.x,clip.normal.y,clip.normal.z,clip.constant),q=new T.Vector4(),pr=reflectionCamera.projectionMatrix.elements;q.set((Math.sign(cp.x)+pr[8])/pr[0],(Math.sign(cp.y)+pr[9])/pr[5],-1,(1+pr[10])/pr[14]);cp.multiplyScalar(2/cp.dot(q));pr[2]=cp.x;pr[6]=cp.y;pr[10]=cp.z+1;pr[14]=cp.w;worlds.waterUniforms.uReflectionMatrix.value.copy(bias).multiply(reflectionCamera.projectionMatrix).multiply(reflectionCamera.matrixWorldInverse);worlds.water.visible=false;renderer.setRenderTarget(reflection);renderer.clear();renderer.render(worlds.lake.scene,reflectionCamera);worlds.water.visible=true;}
 function draw(dt){frame++;uniforms.uTime.value=reduced?0:elapsed;
  const warm=state.time==='golden'?1:0,blue=state.time==='blue'?1:0,a=1-Math.exp(-dt*3);uniforms.uWarm.value+=(warm-uniforms.uWarm.value)*a;uniforms.uBlue.value+=(blue-uniforms.uBlue.value)*a;const w=uniforms.uWarm.value,b=uniforms.uBlue.value;
  uniforms.uSun.value.set(-.42,.67-w*.46,.5).normalize();uniforms.uSky.value.setRGB(.47+w*.23-b*.28,.68-w*.22-b*.4,.87-w*.4-b*.4);
  if(state.autoRide&&state.scene==='rome'){ridePhase+=dt*.105;state.elevation=(1-Math.cos(ridePhase))*.5;}
  elevation+=(state.elevation-elevation)*(1-Math.exp(-dt*3.5));setCamera(dt);
  const world=worlds[state.scene];world.sun.intensity=3.2-w*.5-b*2.3;world.sun.color.setRGB(1,.89-w*.35,.72-w*.42+b*.2);world.sun.position.copy(uniforms.uSun.value).multiplyScalar(100);world.hemi.intensity=2.1-b*.9;
  comp.sun.color.copy(world.sun.color);comp.sun.intensity=world.sun.intensity;comp.hemi.intensity=world.hemi.intensity;comp.rim.color.setRGB(.5+w*.5,.75-w*.2,1.-w*.4);
  if(state.scene==='lake'&&(frame%2===0||frame<3))drawReflection();
  renderer.setRenderTarget(sceneTarget);renderer.clear();renderer.render(world.scene,camera);
  if(state.companion){renderer.clearDepth();comp.root.visible=!vrm;if(vrm){vrm.update(dt);vrm.expressionManager?.setValue('blink',Math.pow(Math.max(0,Math.sin(elapsed*.56)),70));}comp.root.rotation.y=reduced?0:Math.sin(elapsed*.3)*.025;renderer.render(comp.scene,compCamera);}
  quad.material=blur;blur.uniforms.tInput.value=sceneTarget.texture;blur.uniforms.uThreshold.value=1.05;blur.uniforms.uStep.value.set(1/sceneTarget.width,0);renderer.setRenderTarget(bloomA);renderer.clear();renderer.render(postScene,postCamera);
  blur.uniforms.tInput.value=bloomA.texture;blur.uniforms.uThreshold.value=0;blur.uniforms.uStep.value.set(0,2/bloomA.height);renderer.setRenderTarget(bloomB);renderer.clear();renderer.render(postScene,postCamera);
  quad.material=post;renderer.setRenderTarget(null);renderer.clear();renderer.render(postScene,postCamera);
  if(elapsed-uiLast>.12){uiLast=elapsed;if(document.activeElement!==$('elevation'))$('elevation').value=state.elevation*100;$('meters').textContent=(4.5+elevation*17).toFixed(1)+' m';$('rideStatus').textContent=state.autoRide?(Math.sin(ridePhase)>=0?'Ascending · L'+(elevation<.34?1:elevation<.67?2:3):'Descending · L'+(elevation<.34?1:elevation<.67?2:3)):'Manual elevation';}
 }
 function tick(now){if(document.hidden){frameId=0;return;}const dt=Math.min((now-last)/1000,.05);last=now;elapsed+=dt;draw(dt);frameId=requestAnimationFrame(tick);}
 document.addEventListener('visibilitychange',()=>{if(document.hidden){cancelAnimationFrame(frameId);frameId=0;}else if(!frameId){last=performance.now();frameId=requestAnimationFrame(tick);}});
 canvas.addEventListener('webglcontextlost',e=>{e.preventDefault();cancelAnimationFrame(frameId);toast('Graphics context paused. Reload to restore this world.');});
 sync();setCamera(.016,true);await renderer.compileAsync(worlds.rome.scene,camera);await renderer.compileAsync(worlds.lake.scene,camera);await renderer.compileAsync(comp.scene,compCamera);drawReflection();draw(.016);$('boot').hidden=true;last=performance.now();frameId=requestAnimationFrame(tick);
 // Read-only diagnostics for local verification; no storage or external services.
 window.companionDiagnostics=()=>({ready:true,scene:state.scene,settings:{...state},width,height,webgl2:renderer.capabilities.isWebGL2??true,geometries:renderer.info.memory
.geometries,programs:renderer.info.programs.length,vrmLoaded:!!vrm,halfFloat:sceneTarget.texture.type===T.HalfFloatType,sceneCount:2});
}
