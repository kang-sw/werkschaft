import assert from "node:assert/strict";
import test from "node:test";
import {readFileSync} from "node:fs";
import {runInNewContext} from "node:vm";
import * as lib from "./index.ts";
import type { BuiltinScenarioTable } from "./types.ts";
type Any = any;
const assets = new URL("../../../../internal/wsdashboard/assets/",import.meta.url);
for (const mode of ["none","legacy-null","legacy-body","update"]) {
 test("host notification cues precede script routing: "+mode,async()=>{
  for (const gate of ["on","off","disabled"]) {
   const C:Any={own:(o:Any,k:string)=>o&&Object.hasOwn(o,k)?o[k]:undefined,record:(v:Any)=>!!v&&typeof v==="object"&&!Array.isArray(v),clamp:(v:number,a:number,b:number)=>Math.min(b,Math.max(a,v))};
   const globals={window:{WsCompanion:C},Date,console,performance,AbortController};
   for(const name of ["builtins","scenarios","state-machine","stage-signals"]) runInNewContext(readFileSync(new URL("dashboard-companion-"+name+".js",assets),"utf8"),globals);
   const pops:Any[]=[],events:Any[]=[],batches:Any[]=[];
   const overrides:BuiltinScenarioTable=gate==="disabled"?{mail_send:{disabled:true}}:{};
   const table=lib.mergeScenarioTable((globals.window as Any).WsCompanionBuiltins.scenarios,overrides);
   assert.equal(table["mail_send"]?.disabled,gate==="disabled"?true:undefined);
   const runner=C.scenarioRunner(overrides);
   const mixer={base:{clip:"wave",seq:1}};
   let applied: Any = null;
   const mixerCalls: Any[] = [];
   const S:Any={runner,now:1,guards:{},state:{routeKind:"session"},posture:{activity:"idle"},lastBusy:0,view:{pose:"stand"},model:{manifest:{notifications:{auto_cues:gate!=="off"}}},rig:{pop:(p:Any)=>pops.push({...p}), setMixerState:(state:Any)=>{applied=state;mixerCalls.push(state);}},pairs:C.signalPairs(),doc:{},mixer};
   const host={contract:()=>mode==="update"?"update":"legacy",state:()=>({status:"active"}),isUpdateActive:()=>mode==="update",queueEvent:(e:Any)=>batches.push(e),async onEvent(e:Any){events.push(e);return {intent:mode==="legacy-body"?{pose:"stand",priority:20,durationMs:1000}:null};}};
   const wrap=mode!=="none"?C.stateMachine.wrapRunner(S,runner,{lib,host,table,catalog:lib.scriptCatalog({}, {})}):null;
   C.stateMachine.isUpdateActive = () => mode === "update";
   if(wrap) assert.deepEqual(Array.from(wrap.ctx().notifications.disabled),gate==="disabled"?["mail_sent"]:[]);
   S.rig.setMixerState(mixer);
   const signals=C.stageSignals.create(S,{isVrm:()=>false,markVrmActivity(){},schedule(){}});
   for(const kind of ["mail.send","mail.recv","subagent.spawn","subagent.done"]) signals.receiveSignal({kind,source:"brain"});
   await new Promise<void>(resolve=>setImmediate(resolve));
   assert.equal(pops.length,mode==="update"||gate==="off"?0:gate==="disabled"?3:4);
   assert.equal(applied,mixer);
   assert.deepEqual(mixerCalls,[mixer], "notification arrivals never call rig.setMixerState");
   assert.deepEqual(mixer,{base:{clip:"wave",seq:1}});
   if(mode==="update"){
    assert.equal(batches.length,5);assert.equal(runner.tick(1),null);assert.equal(events.length,0);
    assert.equal(batches.filter(e=>e.kind==="mail:received").length,1);
    const script = runInNewContext(readFileSync(new URL("companion/default-pack/state-machine.js",assets),"utf8").replace(/^export function update/m,"function update") + ";update", {});
    const ctx = {...wrap.ctx(), brain:{phase:"working"}, ui:{clockMs:Date.UTC(2026,11,7,12)}};
    script(0,[],ctx);
    const out = script(0,batches,ctx);
    const ids = Array.from(out?.spawns ?? [], (s:Any)=>s.assetId);
    assert.deepEqual(ids,gate==="off"?[]:gate==="disabled"?["mail_new","agent_spawn","agent_done"]:["mail_sent","mail_new","agent_spawn","agent_done"]);
    const unread = script(0,[{kind:"messenger:unread",payload:{unreadCount:9}}],ctx);
    assert.ok(!unread?.spawns?.some((s:Any)=>s.assetId==="mail_new"));
   }
   if(mode.startsWith("legacy")) assert.equal(events.length,3, "mail.send has no legacy translation");
   wrap?.unwrap();
  }
 });
}
