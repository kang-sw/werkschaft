'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const {EventEmitter}=require('node:events');
const {attachCompanionShortcut}=require('../electron/companion-shortcut.cjs');
const {DASHBOARD}=require('../electron/ipc-channels.cjs');
for (const platform of ['win32','linux','darwin']) test(`native companion shortcut on ${platform} suppresses DOM delivery`,()=>{
  const contents=new EventEmitter(), sent=[];
  attachCompanionShortcut(contents,{send:channel=>sent.push(channel)},platform);
  const emit=input=>{
    let prevented=false, domCalls=0;
    contents.emit('before-input-event',{preventDefault(){prevented=true;}},input);
    // Chromium only delivers keydown when before-input-event is not canceled.
    if (!prevented) domCalls++;
    return {prevented,domCalls};
  };
  const one={type:'keyDown',control:true,key:'1',code:'Digit1'};
  assert.deepEqual(emit(one),{prevented:true,domCalls:0});
  assert.deepEqual(sent,[DASHBOARD.COMPANION_SHORTCUT]);
  for (const extra of [{key:'2',code:'Digit2'},{alt:true},{shift:true},{control:false,alt:true},{type:'keyUp'},{key:' ',code:'Space'}]) assert.equal(emit({...one,...extra}).prevented,false);
  assert.equal(sent.length,1);
  assert.equal(emit({...one,control:false,meta:true}).prevented,platform==='darwin');
});
