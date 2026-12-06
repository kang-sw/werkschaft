// Mockup-only v6 elevation balance and cirrus domain warp.
module.exports=s=>{
 const begin=s.indexOf('export const PUFF_FRAGMENT');
 const end=s.indexOf('export const SHADOW_FRAGMENT');
 if(begin<0 || end<0) return s;
 const before=s.slice(0,begin),after=s.slice(end);
 s=s.slice(begin,end);
 s=s.split("uniform vec3 uV5;").join("uniform float uOverheadSpread;\nuniform vec3 uV5;");
 s=s.split("  float slabTop =").join("  float elevSpread = smoothstep(0.16, 0.68, dir.y) * (1.0 - 0.45 * smoothstep(0.84, 0.99, dir.y));\n  float ovBoost = (unified ? clamp(uOverheadSpread, 0.0, 1.5) : 0.0) * elevSpread;\n  float ovLift = 1.0 + 0.12 * ovBoost * smoothstep(0.25, 0.65, dir.y);\n  float slabTop =");
 s=s.split("uLocal.y * mix(1.0,1.65,").join("uLocal.y * ovLift * mix(1.0,1.65,");
 s=s.split("    // Keep shape continuous;").join("    bigMask = mix(bigMask, smoothstep(0.15, 0.44, big), clamp(0.75 * ovBoost, 0.0, 0.92));\n    // Keep shape continuous;");
 s=s.split("float edgeF = edge * fs * (1.0 + uTune.w * 2.0);").join("float edgeF = edge * fs * (1.0 + uTune.w * 2.0) * mix(1.0, 1.28, clamp(0.75 * ovBoost, 0.0, 1.0));");
 s=s.split("    // Fade extinction directly:").join("    // Fade extinction directly:");
 s=s.split(" * wr * uTuneExtra.x *").join(" * wr * mix(1.0, 1.28, clamp(0.75 * ovBoost, 0.0, 1.0)) * uTuneExtra.x *");
 s=s.split("    float cluster=textureLod(uNoise,vec3(X*0.5+uSeedOffset.x,0.37,r/18000.0+uSeedOffset.z),1.0).b;").join("    vec2 mw = vec2(\n      textureLod(uNoise, vec3(X * 0.22, 0.11, r / 26000.0), 1.0).b,\n      textureLod(uNoise, vec3(X * 0.31 + 4.7, 0.67, r / 23000.0 + 2.3), 1.0).b\n    ) - 0.5;\n    float cluster = textureLod(uNoise, vec3(X * 0.5 + mw.x * 0.95 + uSeedOffset.x, 0.37, r / 18000.0 + mw.y * 0.95 + uSeedOffset.z), 1.0).b;\n    field = textureLod(uNoise, vec3(X + mw.x * 0.7 + 0.3 + uSeedOffset.x * 0.7, 0.41, r / 60000.0 + mw.y * 0.7 + uSeedOffset.z * 0.7), 2.0).b;");
 s=s.split("smoothstep(0.30,0.64,cluster)").join("smoothstep(0.22,0.76,cluster)");
 return before+s+after;
};
