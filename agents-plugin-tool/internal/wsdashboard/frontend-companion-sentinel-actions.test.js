"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
function load() {
 const context = vm.createContext({window:{WsCompanion:{}},URLSearchParams,console});
 for (const name of ["vrm-variants","vrm-pose-beats","vrm-pose","vrm-ik","vrm-clip","clip-v2","rig-studio-model"])
  vm.runInContext(fs.readFileSync(path.join(__dirname,"assets/dashboard-companion-"+name+".js"),"utf8"),context);
 return context.window.WsCompanion;
}
const keys = ["reaction","sleepy","dizzy","dizzy_shake","dizzy_recover","annoyed_tap","phone_browse","phone_facedown_merong"];
for (const key of keys) {
 for (const v2 of [false,true]) test(key+" preserves "+(v2?"v2":"v1")+" action catalog and Studio item",()=>{
  const C=load();
  const entry={key,description:"Old authored action",expose:true,expose_to_agent:true,kind:"clip",file:"clips/"+key+".clip.json"};
  const manifest=v2?{clips_v2:{actions:[entry]}}:{actions:[entry]};
  const items=new Map();
  C.rigStudio.mergeManifestIntoItems(items,manifest);
  const item=items.get(key);
  assert.ok(item,key);
  assert.equal(item.isSentinel,false);
  assert.equal(item.saved,true);
  assert.equal(item.description,entry.description);
  assert.equal(item.expose_to_agent,true);
  assert.equal(item.kind,v2?"clip-v2":"clip");
  const pack={manifest,actions:manifest.actions};
  const selection=C.clipV2.selection(pack,C.clipV2.catalog(manifest),key,"");
  assert.equal(selection.source,"actions");
  assert.equal(selection.key,key);
  // Playback must not mistake the action for an override of its namesake state.
  const stateSelection=C.clipV2.selection(pack,C.clipV2.catalog(manifest),"",key);
  if (stateSelection) assert.equal(stateSelection.ref,"std:motion/"+key);
  else assert.equal(stateSelection,null);
 });
}
test("original seven sentinel names remain reserved in Studio and v2 action catalog",()=>{
 const C=load();
 for(const key of C.vrmSentinels.RESERVED_SENTINEL_KEYS) {
  const manifest={clips_v2:{actions:[{key}]}},items=new Map();
  C.rigStudio.mergeManifestIntoItems(items,manifest);
  assert.equal(items.has(key),false);
  assert.equal(C.clipV2.catalog(manifest).actions[key],undefined);
 }
});
