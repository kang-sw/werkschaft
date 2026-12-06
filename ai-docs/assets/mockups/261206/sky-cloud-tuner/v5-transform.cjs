// Mockup-only v5 transforms; legacy programs remain selected by the live uniforms.
module.exports=(s,name)=>{
if(name==='sky-base.ts') {
 s=s.replace('function previewUnit(unit: SkyUnit) {','function previewUnit(unit: SkyUnit) { if(unit.index===2&&globalThis.skyTune.unifiedCloudFbo&&!globalThis.skyTune.baseline) return;');
 s=s.replace('(u.index===2||u.index===3)', '(u.index===0||u.index===2||u.index===3)');
 s=s.replace("const u=gl.getUniformLocation(program,'uFix');", "const v5=gl.getUniformLocation(program,'uV5'); if(v5) gl.uniform3f(v5,on&&t.unifiedCloudFbo?1:0,on&&t.cirrusRefactor?t.cirrusAmount:0,on&&t.cirrusRefactor?t.cirrusSparsity:0); const u=gl.getUniformLocation(program,'uFix');");
 s=s.replace('if(u) { const snap=', 'if(u && !(globalThis.skyTune.unifiedCloudFbo&&!globalThis.skyTune.baseline&&u.index===2)) { const snap=');
 s=s.replace('gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);','if(unit.index===2&&globalThis.skyTune.unifiedCloudFbo&&!globalThis.skyTune.baseline) return;\n    gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);');
}
if(name==='sky-shaders-contract.ts'){
 s=s.replace('uniform vec2 uV4;', 'uniform vec3 uV5;\nuniform vec2 uV4;');
 s=s.replace('for (int i = 0; i < 4; ++i) {','for (int i = 0; i < 4; ++i) {\n    if(uV5.x>0.5 && i==2) continue;');
 // No elevation-dependent cloud alpha window or procedural deck in unified mode.
 s=s.replace('uV4.x);','(uV5.x>0.5?0.0:uV4.x));');
 s=s.replace('col = mix(col, deckCol, deckAlpha);','if(uV5.x<0.5) col = mix(col, deckCol, deckAlpha);');
 s=s.replace('s *= mix(1.0,smoothstep(-0.012,0.115,d.y),uV4.x);','if(uV5.x<0.5) s *= mix(1.0,smoothstep(-0.012,0.115,d.y),uV4.x);');
}
if(name==='sky-shaders-bake.ts'){
 let i=s.indexOf('export const PUFF_FRAGMENT'),j=s.indexOf('export const CIRRUS_FRAGMENT'),p=s.slice(i,j);
 p=p.replace('uniform vec2 uV4;', 'uniform vec3 uV5;\nuniform vec2 uV4;');
 p=p.replace('if ((!haveN || overhead) && dens > 0.18)', 'if ((!haveN || (overhead && !unified)) && dens > 0.18)');
 p=p.replace('sunT *= mix(uSunScale, 1.0,', 'sunT *= mix(unified ? 1.0 : uSunScale, 1.0,');
 p=p.replace('bool overhead =','bool unified = uV5.x>0.5;\n  bool overhead =');
 p=p.replace('float t = tIn +', 'if(unified) {rStart=0.0;rEnd=50000.0;tIn=max(0.0,tAtAltitude(uLocal.x-20.0,dir.y));tOut=min(50000.0,tAtAltitude(slabTop,dir.y));}\n  float t = tIn +');
 p=p.replace('uFix.z > 0.5 ? jitter', 'uFix.z > 0.5 && !unified ? jitter');
 p=p.replace('float fp = max(5.0, t * uTexelRad);', `float nextT=t;
    if(unified) {
      float n=float(uQuality.x);
      float a=float(it)/n,b=float(it+1)/n;
      float span=max(0.0,tOut-tIn);
      float ta=tIn+span*(exp(3.0*a)-1.0)/(exp(3.0)-1.0);
      nextT=tIn+span*(exp(3.0*b)-1.0)/(exp(3.0)-1.0);
      t=0.5*(ta+nextT);
    }
    float fp = max(5.0, t * uTexelRad);`);
 p=p.replace('vec2 pXZ = overhead ?', 'vec2 pXZ = (unified || overhead) ?');
 p=p.replace('float bigMask =','if(unified) wr=1.0-smoothstep(32000.0,50000.0,t);\n    float bigMask =');
 p=p.replace('if(overhead) { sFieldA','if(unified || overhead) { sFieldA');
 p=p.replace('if(overhead) { N', 'if(unified || overhead) { N');
 p=p.replace('float ds = clamp(edge * 0.7 + run * 0.2, 18.0 / fs, 420.0 / fs);','float ds = unified ? 2.0*(nextT-t) : clamp(edge * 0.7 + run * 0.2, 18.0 / fs, 420.0 / fs);');
 p=p.replace('if (uFix.z > 0.5) ds', 'if (uFix.z > 0.5 && !unified) ds');
 p=p.replace('uTune.x * smoothstep','(unified?0.0:uTune.x) * smoothstep');
 p=p.replace('vec4 S = vec4(sunT, g, rim, 1.0) * exp(-hazeOD(t, dir.y));','vec4 S = vec4(sunT, g, rim, 1.0) * (unified ? exp(-t/18000.0) : exp(-hazeOD(t, dir.y)));');
 p=p.replace('t += ds;', 't = unified ? nextT : t+ds;').replace('t += max(d / fs * 0.6, max(fp * 0.5, 8.0));','t = unified ? nextT : t+max(d / fs * 0.6, max(fp * 0.5, 8.0));');
 p=p.replace('uAlphaScale * (overhead ?', 'uAlphaScale * ((unified || overhead) ?');
 s=s.slice(0,i)+p+s.slice(j);
 i=s.indexOf('export const CIRRUS_FRAGMENT'); j=s.indexOf('export const SHADOW_FRAGMENT');
 p=s.slice(i,j).replace('uniform vec4 uCirrus;', 'uniform vec3 uV5;\nuniform vec4 uCirrus;');
 p=p.replace('float shear = r / 9000.0;', `bool organic=uV5.y>0.0;
  vec2 w=vec2(textureLod(uNoise,vec3(X*0.7,0.19,r/21000.0),2.0).b,
              textureLod(uNoise,vec3(X*0.9,0.73,r/17000.0),2.0).b)-0.5;
  float shear = organic ? w.x*2.0 : r/9000.0;
  if(organic) {X+=w.y*0.38;r+=w.x*4200.0;}`);
 p=p.replace('X * 12.0','X * (organic?5.5:12.0)').replace('r / 1750.0','r / (organic?3800.0:1750.0)').replace('n1 * 0.62 + n2 * 0.38','organic ? n1*0.80+n2*0.20 : n1*0.62+n2*0.38');
 p=p.replace('a = clamp(a *', `if(organic) {
    float cluster=textureLod(uNoise,vec3(X*0.5+uSeedOffset.x,0.37,r/18000.0+uSeedOffset.z),1.0).b;
    float sparse=uV5.z;
    a=smoothstep(mix(0.48,0.70,sparse),0.88,strands)
      *smoothstep(mix(0.40,0.64,sparse),0.82,field)
      *smoothstep(0.30,0.64,cluster)*uCirrus.x*0.85*uV5.y;
  }
  a = clamp(a *`);
 s=s.slice(0,i)+p+s.slice(j);
}
return s;
};
