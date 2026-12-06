// Mockup-only in-memory transforms. Run from repo root with frontend esbuild installed.
const fs=require('fs'),path=require('path');
const root=process.cwd(),src=root+'/agents-plugin-tool/frontend/src',out=root+'/ai-docs/assets/mockups/261206/sky-cloud-tuner';
const esbuild=require(require.resolve('esbuild',{paths:[root+'/agents-plugin-tool/frontend', process.env.SKY_TUNER_NODE_MODULES || root+'/agents-plugin-tool/frontend']}));
const entry=`export {mount} from '${src}/gallery-scenery.ts'; export {PUFF_FRAGMENT} from '${src}/scenery/sky-shaders-bake.ts';`;
esbuild.build({stdin:{contents:entry,resolveDir:root,loader:'ts'},bundle:true,format:'esm',outfile:out+'/sky-tuner-engine.mjs',plugins:[{name:'tuner',setup(b){b.onLoad({filter:/scenery\/(sky-base|sky-bake-setup|sky-shaders-bake|sky-shaders-contract|scenery-host)\.ts$/},a=>{let s=fs.readFileSync(a.path,'utf8');const name=path.basename(a.path);
if(name==='sky-shaders-bake.ts') {s += '\n' + s.slice(s.indexOf('export const PUFF_FRAGMENT'),s.indexOf('export const CIRRUS_FRAGMENT')).replace('PUFF_FRAGMENT','BASELINE_PUFF');let i=s.indexOf('export const PUFF_FRAGMENT'),j=s.indexOf('export const CIRRUS_FRAGMENT');let p=s.slice(i,j);p=p.replace('uniform float uSunScale;','uniform float uSunScale;\nuniform vec4 uTune;\nuniform vec3 uTuneExtra;');p=p.replace('float rFadeIn = uRings[0].w;','float rFadeIn = uRings[0].w * uTune.y;').replace('float rFadeOut = uRings[0].w;','float rFadeOut = uRings[0].w * uTune.y;').replace('rFadeOut = uRings[j].w;','rFadeOut = uRings[j].w * uTune.y;');p=p.replace('float bigMask =',`float warpedRh = rh + (big - 0.5) * uTune.z * rFadeOut * 2.0;
    wr = smoothstep(rStart, rStart + rFadeIn, warpedRh) * (1.0 - smoothstep(rEnd - rFadeOut, rEnd, warpedRh));
    float bigMask =`);p=p.replace('float edgeF = edge * fs;','float edgeF = edge * fs * (1.0 + uTune.w * 2.0);');p=p.replace('float dens = clamp(-d / edgeF, 0.0, 1.0) * wr;','float dens = clamp(-d / edgeF, 0.0, 1.0) * wr * uTuneExtra.x * (1.0 - uTune.w * smoothstep(slabTop - 500.0, slabTop, y));');p=p.replace('vec4 S = vec4(sunT, g, rim, 1.0)', 'sunT *= mix(uSunScale, 1.0, uTune.x * smoothstep(rEnd - rFadeOut, rEnd, rh));\n      vec4 S = vec4(sunT, g, rim, 1.0)');p=p.replace('acc.r *= uSunScale;','acc *= uTuneExtra.y;');s=s.slice(0,i)+p+s.slice(j);}
if(name==='sky-bake-setup.ts') s=s.replace('i === 3 ? P.nearSun : 1','i === 3 ? globalThis.skyTune.nearSun : 1').replace('const P = setCommon(prog, unit, snap, q);\n      const pOff',`const P = setCommon(prog, unit, snap, q);
      const t = globalThis.skyTune;
      if(u.uTune) gl.uniform4f(u.uTune, i === 3 ? t.sunBlend : 0, t.fadeScale, t.noiseWarp, t.softness);
      if(u.uTuneExtra) gl.uniform3f(u.uTuneExtra, t.density, i === 3 ? t.balance : 2-t.balance, 0);
      const pOff`);
if(name==='sky-base.ts') {s="import {BASELINE_PUFF} from './sky-shaders-bake.ts';\n"+s;s=s.replace('function stepBake(dtSec:',`const baselinePuff = runInitSync(compileProgramSteps(gl,FULLSCREEN_VERTEX,BASELINE_PUFF,'baseline puff')); res.programs.push(baselinePuff); let tunedPuff = res.puff;
  globalThis.skyTuner = {debug:()=>res.units.map(u=>u && [u.index,u.w,u.h]), fingerprint() {const saved=saveGL(gl); try {return res.units.filter(u=>u && (u.index===2||u.index===3)).map(u=>{gl.bindFramebuffer(gl.FRAMEBUFFER,u.B.fbo); const p=new Uint8Array(u.w*u.h*4);gl.readPixels(0,0,u.w,u.h,gl.RGBA,gl.UNSIGNED_BYTE,p); let hash=2166136261,nonzero=0;for(const v of p){hash=Math.imul(hash^v,16777619);if(v)nonzero++;}return {hash:hash>>>0,nonzero};});}finally{restoreGL(gl,saved);}}, source: PUFF_FRAGMENT, bakeMs:0, revision:0, compile(source) {
 const next = runInitSync(compileProgramSteps(gl, FULLSCREEN_VERTEX, source, 'PUFF_FRAGMENT'));
 const old=tunedPuff; tunedPuff=next; res.programs.push(next); if(old!==baselinePuff) {res.programs.splice(res.programs.indexOf(old),1); gl.deleteProgram(old.program);} this.rebake();
}, rebake() {res.puff=globalThis.skyTune.baseline ? baselinePuff : tunedPuff; const saved=saveGL(gl), start=performance.now(); try {for(const c of SAVE_CAPS) gl.disable(gl[c]); gl.colorMask(true,true,true,true); gl.bindVertexArray(res.vao); bindNoise(); for(const u of res.units) if(u && (u.index===2 || u.index===3)) {previewUnit(u); u.stage=null;} gl.readPixels(0,0,1,1,gl.RGBA,gl.UNSIGNED_BYTE,new Uint8Array(4)); this.bakeMs=performance.now()-start; this.revision++;} finally {restoreGL(gl,saved);} }};
  function stepBake(dtSec:`);}
if(name==='scenery-host.ts') s=s.replaceAll('sky.setRuntimeBlend(s)', 'sky.setRuntimeBlend(undefined)').replace('const mode = idle ? 6 : 30','const mode = globalThis.skyTune.fps').replace('yaw: (base.yaw ?? 0) + yaw, pitch: (base.pitch ?? 0) + pitch','yaw: globalThis.skyTune.yaw * DEG, pitch: globalThis.skyTune.pitch * DEG');

if(name==='sky-shaders-contract.ts') {
 s=s.replace('uniform float uCloudsEnabled;', 'uniform vec4 uFix;\nuniform float uCloudsEnabled;');
 s=s.replace('float period = CLOUD_LAYER_PERIOD[i];','float period = i == 3 && uFix.y > 0.5 ? 6.28318530718 : CLOUD_LAYER_PERIOD[i];');
 s=s.replace('float v = (el - el0) / (CLOUD_LAYER_EL1[i] - el0);', 'float v = (el - el0) / ((i == 3 && uFix.y > 0.5 ? 1.57079632679 : CLOUD_LAYER_EL1[i]) - el0);');
 s=s.replace('if (v <= 0.0 || v >= 1.0) return vec4(0.0);','if (v <= 0.0 || (v >= 1.0 && !(i == 3 && uFix.y > 0.5))) return vec4(0.0);\n  if(i == 3 && uFix.y > 0.5) v = min(v, 1.0 - 0.5 / float(textureSize(uCloudLayer3, 0).y));');
 s=s.replace('abs(d.y) > 0.9995','(uFix.x < 0.5 && abs(d.y) > 0.9995)').replace('float az = atan(d.x, -d.z);','float az = uFix.x > 0.5 && length(d.xz) < 1e-5 ? 0.0 : atan(d.x, -d.z);');
}
if(name==='sky-shaders-bake.ts') {
 let i=s.indexOf('export const PUFF_FRAGMENT'), j=s.indexOf('export const CIRRUS_FRAGMENT'), p=s.slice(i,j);
 p=p.replace('uniform vec4 uTune;', 'uniform vec4 uFix;\nuniform vec4 uTune;');
 p=p.replace('float rStart = uRings[0].x;', 'bool overhead = uFix.y > 0.5 && uElRange.y > 1.5;\n  float rStart = overhead ? 0.0 : uRings[0].x;');
 p=p.replace('rStart / ce);','(rStart <= 0.0 ? 0.0 : rStart / max(ce, 1e-7)));');
 p=p.replace('float t = tIn;', 'float jitter = fract(52.9829189 * fract(dot(gl_FragCoord.xy + uSeedOffset.xy * 91.0, vec2(0.06711056,0.00583715))));\n  float t = tIn + (uFix.z > 0.5 ? jitter * 18.0 / fs : 0.0);');
 p=p.replace('vec2 pXZ = r2 * (rh * kRad);', 'vec2 pXZ = overhead ? dir.xz * t : r2 * (rh * kRad);');
 p=p.replace('float bigMask =', 'if(overhead) wr = 1.0 - smoothstep(rEnd-rFadeOut,rEnd,warpedRh);\n    float bigMask =');
 p=p.replace('float edgeF =', 'if(overhead) { sFieldA = uSunW * fs; sFieldB = sFieldA; wB = 0.0; muA = dot(dir,uSunW); }\n    float edgeF =');
 p=p.replace('haveN = true;', 'if(overhead) { N = normalize(gN); vL = dir; sLA = uSunW; }\n        haveN = true;');
 p=p.replace('if (!haveN && dens > 0.18)', 'if ((!haveN || overhead) && dens > 0.18)');
 p=p.replace('if (inCloud && T > 0.015 && t <= tOut)', 'if (uFix.z < 0.5 && inCloud && T > 0.015 && t <= tOut)');
 p=p.replace('if (!haveN', 'if (!haveN');
 p=p.replace('if ((!haveN', 'if (uFix.z > 0.5) ds = min(ds, max(0.0,tOut-t));\n      if ((!haveN');
 p=p.replace('uAlphaScale * topFade()', 'uAlphaScale * (overhead ? 1.0 : topFade())');
 s=s.slice(0,i)+p+s.slice(j);
}
if(name==='sky-bake-setup.ts') {
 s=s.replace('L.period);', '(unit.index === 3 && globalThis.skyTune.fixOverheadVolume && !globalThis.skyTune.baseline ? Math.PI*2 : L.period));');
 s=s.replace('L.el[1]!', '(unit.index === 3 && globalThis.skyTune.fixOverheadVolume && !globalThis.skyTune.baseline ? Math.PI/2 : L.el[1]!)');
 s=s.replace('i === 3 ? globalThis.skyTune.nearSun : 1', 'i === 3 ? (globalThis.skyTune.baseline ? P.nearSun : (globalThis.skyTune.fixSunBalance ? globalThis.skyTune.nearSun : P.nearSun)) : 1');
}
if(name==='sky-base.ts') {
 s=s.replace('function runBakes() {','function runBakes() { if(globalThis.skyTune.playing === false) return;');
 s=s.replace('function advanceClocks(dt: number) {','function advanceClocks(dt: number) { if(globalThis.skyTune.playing === false) dt=0;');
 s=s.replace('const baselinePuff = runInitSync', `const nativeUse = gl.useProgram.bind(gl);
 gl.useProgram = program => { nativeUse(program); if(!program) return; const t=globalThis.skyTune, on=!t.baseline; const u=gl.getUniformLocation(program,'uFix'); if(u) gl.uniform4f(u, on&&t.fixZenithCap?1:0,on&&t.fixOverheadVolume?1:0,on&&t.fixMarchBounds?1:0,on&&t.fixSunBalance?1:0); };
 const baselinePuff = runInitSync`);

 s=s.replace('if(u && (u.index===2 || u.index===3)) {previewUnit(u); u.stage=null;}', `if(u) { const snap=makeSnap(u.index,params.quality,0); setupUnit(u,snap,QUALITY[params.quality] || QUALITY.balanced); drawTiles(u,u.B,0,u.tiles); u.snap=snap; u.fade=1; u.stage=null; } cold=false; presetChanged=false; compositionDirty=false; pendingPreviews=[]; ready=true;`);

}

if(name==='sky-base.ts') s=s.replace("const u=gl.getUniformLocation(program,'uFix');", "const sculpt=gl.getUniformLocation(program,'uSculpt'); if(sculpt) {const c=globalThis.skyCoverage||0;gl.uniform1f(sculpt,on&&t.overcastSculpt ? ((x)=>x*x*(3-2*x))(Math.max(0,Math.min(1,(c-0.50)/0.45))) : 0);} const v4=gl.getUniformLocation(program,'uV4'); if(v4) gl.uniform2f(v4,on&&t.horizonDissolve?1:0,on&&t.overcastSculpt?1:0); const u=gl.getUniformLocation(program,'uFix');");
if(name==='sky-shaders-contract.ts') {
 s=s.replace('uniform vec4 uFix;', 'uniform vec2 uV4;\nuniform vec4 uFix;');
 s=s.replace('float cov = uCloudMacro.x;', 'float cov = uCloudMacro.x;\n  float sculpt = uV4.y * smoothstep(0.50,0.95,cov);\n  vec3 aerial = col;');
 s=s.replaceAll('float realW = uStyleWeights.x;', 'float sculptLight = uV4.y * smoothstep(0.50,0.95,uCloudMacro.x);\n  float realW = uStyleWeights.x;');
 s=s.replace('vec3 amb = mix(ambBot, ambTop, g)', 'ambBot *= mix(vec3(1.0),vec3(0.52,0.65,0.85),sculptLight);\n  vec3 amb = mix(ambBot, ambTop, g)');
 s=s.replace('mix(1.0, 0.36, uAtmosphereExt.y)', 'mix(1.0,mix(0.36,0.92,sculptLight),uAtmosphereExt.y)').replace('mix(1.0, 0.32, uAtmosphereExt.y)', 'mix(1.0,mix(0.32,0.85,sculptLight),uAtmosphereExt.y)');
 s=s.replace('vec2 warp = vec2(', 'domeP *= mix(1.0,1.65,sculpt);\n    vec2 warp = vec2(');
 s=s.replace('float dy = max(d.y, 0.042);', 'float dy = mix(max(d.y,0.042),sqrt(d.y*d.y+0.13),sculpt);');
 s=s.replace('float softEdge =', 'thresh = mix(thresh,0.43,sculpt);\n    billow += sculpt*(0.12*(1.0-abs(midM*2.0-1.0))-0.10);\n    float softEdge =');
 s=s.replace('smoothstep(-0.02, 0.055, d.y)', 'mix(smoothstep(-0.02,0.055,d.y),smoothstep(0.0087,0.131,d.y),uV4.x)');
 s=s.replace('vec3 ambTop = uCloudAmbTop * (1.12 + 0.16 * paintW);', 'ambBot *= mix(vec3(1.0),vec3(0.66,0.76,0.91),sculpt);\n    vec3 ambTop = uCloudAmbTop * (1.12 + 0.16 * paintW);');
 s=s.replace('mix(1.0, 0.28, ovc)', 'mix(1.0,mix(0.28,0.82,sculpt),ovc)').replace('mix(0.88, 0.18, ovc)', 'mix(0.88,mix(0.18,0.82,sculpt),ovc)');
 s=s.replace('col = mix(col, deckCol, deckAlpha);','deckCol = mix(deckCol,aerial,uV4.x*(1.0-smoothstep(0.0087,0.131,d.y)));\n    col = mix(col, deckCol, deckAlpha);');
 s=s.replace('s *= layerFade;', 's *= mix(layerFade,1.0,sculpt);\n    s *= mix(1.0,smoothstep(-0.012,0.115,d.y),uV4.x);');
}
if(name==='sky-shaders-bake.ts') {
 s=s.replaceAll('uniform float uBank;', 'uniform vec2 uV4;\nuniform float uBank;');
 s=s.replace('el > 0.05','el > mix(0.05,0.14,uV4.x)').replace('dir.y < 0.025','dir.y < mix(0.025,0.001,uV4.x)');
 s=s.replace('float aa = 0.0026;', 'float aa = mix(0.0026,0.015,uV4.x);').replace('smoothstep(0.025, 0.16, dir.y)','smoothstep(mix(0.025,0.001,uV4.x),0.16,dir.y)');
 s=s.replace('float coalesce = uMacroParams.z;', 'float coalesce = mix(uMacroParams.z,min(uMacroParams.z,0.35),uSculpt);');
 s=s.replace('uniform vec4 uMacroParams;', 'uniform float uSculpt;\nuniform vec4 uMacroParams;');
 let i=s.indexOf('export const PUFF_FRAGMENT'),j=s.indexOf('export const CIRRUS_FRAGMENT'),p=s.slice(i,j);
 p=p.replace('mix(1.0, 1.65, uMacroParams.z)', 'mix(1.0,1.65,mix(uMacroParams.z,min(uMacroParams.z,0.30),uSculpt))');
 p=p.replace('uniform vec4 uFix;','uniform vec2 uV4;\nuniform vec4 uFix;');
 p=p.replace('float coalesce = uMacroParams.z;', 'float coalesce = mix(uMacroParams.z,min(uMacroParams.z,0.35),uV4.y*uTuneExtra.z);');
 s=s.slice(0,i)+p+s.slice(j);
}
if(name==='sky-bake-setup.ts') {
 s=s.replace('const P = setCommon(prog, unit, snap, q);','globalThis.skyCoverage=snap.coverage; const P = setCommon(prog, unit, snap, q);');
 s=s.replace('t.balance, 0)', 't.balance, smoothstep(0.50,0.95,snap.coverage))');
 s=s.replace('gl.uniform4fv(u.uRings!, cfg.ringData!)', 'gl.uniform4fv(u.uRings!, (i===2 && globalThis.skyTune.horizonDissolve && !globalThis.skyTune.baseline) ? new Float32Array(Array.from(cfg.ringData!, (v,k)=>k%4===1?50000:k%4===3?16000:v)) : cfg.ringData!)');
}
s=require('./v5-transform.cjs')(s,name);
s=require('./v6-transform.cjs')(s);
if(name==='sky-base.ts') s=s.replace("const v5=gl.getUniformLocation", "const spread=gl.getUniformLocation(program,'uOverheadSpread'); if(spread) gl.uniform1f(spread,on?(t.overheadSpread||0):0); const v5=gl.getUniformLocation");
return {contents:s,loader:'ts'};});}}]});
