const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function companion(globals = {}) {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController, ...globals });
  for (const name of ["builtins", "scenes", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage-bay", "stage"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8"), context);
  }
  return context.window.WsCompanion;
}


const guards = {routeKind: "session", pose: "stand", idleMs: 0};
const cues = [["subagent.spawn", "agent_spawn"], ["subagent.done", "agent_done"], ["mail.send", "mail_sent"], ["mail.recv", "mail_new"]];
test("Studio notification cues preserve directed holds through a mail burst", () => {
 const r = companion().scenarioRunner(), seen = [];
 r.direct({ms:1000,expression:"happy"}, 0, 1000);
 const directed = r.tick(0);
 for (const [event,id] of cues) {
  r.cue(event, 1, guards, c => seen.push({...c}));
  assert.equal(r.tick(1), directed);
  assert.deepEqual(seen.at(-1), {id, at:"laptop"});
 }
 for (let n=2;n<8;n++) { r.cue("mail.recv", n, guards, () => {}); assert.equal(r.tick(n),directed); }
});
test("Studio cue guards, cooldowns, reset and disable work", () => {
 const r = companion().scenarioRunner({mail_send:{cooldownMs:500,when:{pose:"stand"}}}), seen=[];
 const pop = c => seen.push(c);
 r.cue("mail.send",0,{...guards,pose:"perched"},pop); assert.equal(seen.length,0);
 r.cue("mail.send",0,guards,pop);
 r.clear(); r.cue("mail.send",499,guards,pop); assert.equal(seen.length,1);
 r.cue("mail.send",500,guards,pop); assert.equal(seen.length,2);
 r.reset(); r.cue("mail.send",501,guards,pop); assert.equal(seen.length,3);
 const disabled=companion().scenarioRunner({mail_send:{disabled:true}});
 disabled.cue("mail.send",0,guards,()=>assert.fail("disabled cue"));
 assert.equal(disabled.scenario("mail_send"),null);
});
test("directed cue alone has no slot; paired body fields take a slot and also pop", () => {
 const C=companion(),r=C.scenarioRunner(),pops=[];
 const S={runner:r,model:{renderer:"vrm"},now:0,activeRid:"s",rig:{pop:c=>{pops.push({...c});return "pop:"+c.id;}},doc:{},vrmRailVisible:true};
 const signals=C.stageSignals.create(S,{markVrmActivity(){},schedule(){}});
 assert.equal(signals.command({sessionId:"s",scenario:"mail_send"}),true);
 assert.equal(r.tick(0),null); assert.deepEqual(pops,[{id:"mail_sent",at:"laptop"}]);
 signals.command({sessionId:"s",scenario:"mail_send",pose:"stand"});
 assert.equal(r.tick(0).entry.id,"mail_send"); assert.equal(pops.length,2);
 const custom=C.scenarioRunner({mail_send:{durationMs:400}});
 assert.equal(C.directedCommand({scenario:"mail_send"},{},custom).beats.length,1);
});
