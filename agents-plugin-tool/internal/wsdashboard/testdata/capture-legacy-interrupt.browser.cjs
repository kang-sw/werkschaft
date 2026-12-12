'use strict';
const assert=require('node:assert/strict');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const {fixture,complete,held,controls}=require('./capture-legacy-interrupt-helpers.browser.cjs');
const cfg=JSON.parse(process.argv[2]);

const cases={
 async protected(f){
  let w=await f.open();await f.input(w,'protected text');await f.save(w);await f.apply(w);await f.save(w);
  const original=(await f.snap(w)).protected.row.active;complete(original);await w.close();
  const old=await f.old();assert.equal((await f.snap(old)).text,'');
  await f.input(old,'legacy save');await f.save(old);await old.close();
  await f.legacySession({text:'legacy unrelated send',keepText:'legacy independent draft'});
  w=await f.open();let state=await f.snap(w);complete(state.protected.row.active);
  assert.deepEqual(state.protected.row.active.draft.capsules,original.draft.capsules);
  assert.deepEqual(state.protected.row.active.images,original.images);
  assert.ok(state.protected.row.held.some(v=>v.active.draft.text==='legacy independent draft'));
  assert.ok(!state.text.includes('legacy independent draft'),'independent text never silently merges');
  assert.equal(f.posts.length,1);assert.equal(f.posts[0].body.text,'legacy unrelated send');
 },
 async entry_b(f){
  const old=await f.old();await old.close();await f.entry();
  const w=await f.open(),s=await f.snap(w);
  complete(s.protected.row.active);assert.equal(s.protected.row.handoff,'done');
  assert.deepEqual(s.protected.row.held,[]);assert.equal(s.local,null);assert.equal(s.regular.row?.active||null,null);
  assert.equal(s.capsules.length,1);assert.equal(s.images.length,1);assert.equal(f.posts.length,0);
 },
 async entry_show(f){
  await f.entry();const old=await f.old(),before=await f.snap(old);
  assert.equal(before.protected.row.handoff,'pending');assert.equal(before.text,'stale autosave');
  assert.equal(await old.frame.locator('.wsc-capture-label').count(),0);
  await old.close();
  const w=await f.open(),s=await f.snap(w);
  // This pinned renderer's show-only lifecycle leaves supersedes identical.
  // Positive equality is case (b), even though the old UI displayed the text.
  complete(s.protected.row.active);assert.deepEqual(s.protected.row.held,[]);
  assert.equal(s.capsules.length,1);assert.equal(s.images.length,1);
  f.trace({event:'show-only-classification',outcome:'b',reason:'supersedes unchanged'});
  assert.equal(f.posts.length,0);
 },
 async entry_edit(f){await entryAction(f,'edit');},
 async entry_discard(f){await entryAction(f,'discard');},
 async entry_send(f){await entryAction(f,'send');},
 async failed_first(f){
  let w=await f.open();await f.input(w,'durable regular before quota');await f.save(w);
  const before=await f.snap(w);
  await w.frame.evaluate(()=>legacyInterrupt.fail=true);await f.apply(w);await f.save(w,false);
  assert.equal(await w.frame.evaluate(()=>legacyInterrupt.unsaved()),true);
  const failed=await f.snap(w);assert.deepEqual(failed.regular,before.regular);assert.deepEqual(failed.local,before.local);
  await f.kill(w);
  const old=await f.old();assert.equal((await f.snap(old)).text,'durable regular before quota');await f.save(old);await old.close();
  w=await f.open();assert.equal((await f.snap(w)).text,'durable regular before quota');
  assert.equal(f.posts.length,0);
  f.trace({event:'durability-limit',detail:'failed first commit preserves regular data; uncommitted capture exists only in lost renderer memory'});
 },
 async failed_update(f){
  let w=await f.open();await f.input(w,'durable protected');await f.save(w);await f.apply(w);await f.save(w);
  const original=(await f.snap(w)).protected.row.active;complete(original);
  await w.frame.evaluate(()=>legacyInterrupt.fail=true);await f.input(w,'unsaved update '+(await f.snap(w)).text);
  await f.save(w,false);assert.equal(await w.frame.evaluate(()=>legacyInterrupt.unsaved()),true);
  assert.deepEqual((await f.snap(w)).protected.row.active,original);await f.kill(w);
  await f.legacySession();w=await f.open();const state=await f.snap(w);
  complete(state.protected.row.active);assert.deepEqual(state.protected.row.active.draft,original.draft);
  assert.deepEqual(state.protected.row.active.images,original.images);
 },
 async lost_ack(f){
  let w=await f.open();await f.input(w,'unknown protected send');await f.save(w);await f.apply(w);await f.save(w);
  const original=(await f.snap(w)).protected.row.active;const entered=f.hold();
  await w.frame.locator('#csend').click();await entered;
  const before=await f.snap(w),deliveries=Object.values(before.protected.row.deliveries);
  assert.equal(deliveries.length,1);assert.equal(deliveries[0].state,'unknown');
  await f.kill(w);f.release();
  await f.legacySession();
  w=await f.open();const peer=await f.open();await f.save(w);await f.save(peer);
  for(const page of [w,peer]){
   const s=await f.snap(page),values=Object.values(s.protected.row.deliveries);
   assert.equal(values.length,1);assert.equal(values[0].state,'unknown');
   assert.equal(s.outbox.length,1);assert.equal(s.outbox[0].paused,true);
   assert.deepEqual(values[0].back.inline.capsules,original.draft.capsules);
   assert.deepEqual(values[0].pics[0].blob,original.images[0].blob);
   assert.equal(values[0].pics[0].n,original.images[0].n);
   assert.equal(Object.keys(s.regular.row?.deliveries||{}).length,0);
  }
  assert.equal(f.posts.length,2,'one uncertain capture send and one unrelated legacy send');
  assert.equal(f.posts.filter(p=>p.body.text.includes('<ws:capture card="window"')).length,1);
 },
 async exit_before(f){
  const original=await f.retiring('retiring');const old=await f.old(),s=await f.snap(old);
  assert.equal(s.protected.row.handoff,'retiring');assert.equal(s.local,null);assert.equal(s.text,'');
  assert.equal(s.regular.row?.active||null,null);await old.close();
  const w=await f.open(),restored=await f.snap(w);assert.deepEqual(held(restored).active.draft,original.draft);
  assert.ok(restored.protected.row.held.some(v=>v.active.draft.text.includes('transfer text')&&!v.active.draft.text.includes('[capture:window]')));
  await controls(w);assert.equal(f.posts.length,0);
 },
 async exit_after(f){
  await f.retiring('transferred');
  // Reopen new before a historical rewrite can drop captureTransfer.
  const w=await f.open(),s=await f.snap(w);
  assert.equal(s.protected.row,null);assert.equal(s.text.trim(),'transfer text');
  assert.equal(s.capsules.length,0);assert.equal(s.images.length,0);await w.close();
  const old=await f.old();assert.equal((await f.snap(old)).text.trim(),'transfer text');
  await f.save(old);await old.close();
  const reopened=await f.open(),end=await f.snap(reopened);
  assert.equal(end.text.trim(),'transfer text');assert.equal(end.protected.row,null);assert.equal(f.posts.length,0);
 },
 async exit_newer(f){await exitLegacy(f,'retiring','edit');},
 async exit_rewrite(f){await exitLegacy(f,'transferred','edit');},
 async exit_send(f){await exitLegacy(f,'transferred','send');},
 async held_durable(f){
  await f.entry();const old=await f.old();await f.input(old,'legacy first independent');await f.save(old);await old.close();
  let w=await f.open(),before=await f.snap(w),capture=held(before);await controls(w);
  const identity={id:capture.id,key:capture.active.versionKey,active:capture.active};
  await w.close();await f.legacySession();
  w=await f.open();const after=await f.snap(w),again=held(after);await controls(w);
  assert.deepEqual({id:again.id,key:again.active.versionKey,active:again.active},identity,'held key, capsule key and bytes survive old writer');
  assert.equal(f.posts.length,1);assert.equal(f.posts[0].legacy,true);
  // Exercise Edit, then Keep of the retained independent source, then Discard
  // with its actual hold confirmation. No action sends anything.
  await w.frame.locator('.wcr-item[data-recovery="'+again.id+'"] .wcr-edit').click();
  await w.frame.waitForFunction(()=>!document.getElementById('composer').inert);
  complete((await f.snap(w)).protected.row.active);
  const regular=w.frame.locator('.wcr-item[data-source="regular"] .wcr-keep').first();
  await regular.click();await w.frame.waitForFunction(()=>!document.getElementById('composer').inert);
  const discard=w.frame.locator('.wcr-item').filter({hasText:'[capture:window]'}).locator('.wcr-discard').first();
  // The version summary may show a human label instead of the raw anchor.
  const button=await discard.count()?discard:w.frame.locator('.wcr-item[data-source="protected"] .wcr-discard').first();
  const removed=await button.elementHandle();
  await button.focus();await w.page.keyboard.down('Space');
  await button.locator('..').locator('.d-hold-ready').waitFor();await w.page.keyboard.up('Space');
  await w.frame.waitForFunction(el=>!el.isConnected,removed);
  await w.frame.waitForFunction(()=>!document.getElementById('composer').inert);
  await w.close();w=await f.open();
  const discarded=await f.snap(w);
  assert.ok(!discarded.protected.row?.held.some(v=>v.active.draft.capsules?.some(c=>c.kind==='capture')),'explicit discard stays discarded after reopen');
  assert.ok(discarded.text.includes('legacy first independent'),'Keep preserves independent draft');
  assert.equal(f.posts.length,1);
 },
 async mixed_cancel(f){
  let w=await f.open();await f.input(w,'cancelled protected send');await f.save(w);await f.apply(w);await f.save(w);
  const ack=await f.send(w);
  const id=await w.frame.evaluate(async id=>{legacyInterrupt.pauseCancel();return legacyInterrupt.cancelDurable(id);},ack.id);
  assert.equal(id,ack.id);const protectedCancel=(await f.snap(w)).protected;
  assert.equal(protectedCancel.cancels.length,1);await f.kill(w);
  const old=await f.old();assert.equal((await f.snap(old)).text,'');
  await f.input(old,'legacy ordinary cancelled');const ordinary=await f.send(old);
  const response=old.page.waitForResponse(r=>r.request().method()==='POST'&&r.url().endsWith('/cancel'));
  await old.frame.locator('[data-cancel="'+ordinary.id+'"]').click();assert.equal((await response).status(),200);
  await old.frame.waitForFunction(()=>document.getElementById('ctext').value.includes('legacy ordinary cancelled'));
  await f.save(old);await old.close();
  w=await f.open();await w.frame.waitForFunction(()=>document.getElementById('ctext').wsc.snapshot().some(c=>c.kind==='capture'));
  await f.save(w);let s=await f.snap(w);complete(s.protected.row.active);
  assert.equal(s.protected.row.active.draft.text.split('legacy ordinary cancelled').length-1,1,'ordinary return restored once beside cancelled capture');
  const peer=await f.open();await f.save(peer);await f.save(w);s=await f.snap(peer);
  complete(s.protected.row.active);assert.equal(s.text.split('legacy ordinary cancelled').length-1,1);assert.equal(s.images.length,1);assert.equal(s.capsules.length,1);
  assert.deepEqual(s.outbox,[]);assert.equal(Object.keys(s.regular.row?.deliveries||{}).length,0);
  assert.equal(Object.keys(s.protected.row.deliveries||{}).length,0);
  assert.equal(s.protected.cancels.length,0,'protected journal consumed once');
  assert.equal(s.regular.cancels.length,0,'ordinary journal consumed once');
  assert.equal(f.posts.length,2,'only the two explicitly requested original sends');
 }
};
async function entryAction(f,action){
 await f.entry();const old=await f.old(),before=await f.snap(old);
 assert.equal(before.text,'stale autosave');assert.equal(before.protected.row.handoff,'pending');
 if(action==='edit')await f.input(old,'newer legacy version');
 if(action==='discard')await f.input(old,''); // Select all + delete through the real contenteditable.
 if(action==='send')await f.send(old);else await f.save(old);
 await old.close();
 const w=await f.open(),s=await f.snap(w);held(s);await controls(w);
 if(action==='edit')assert.ok(s.protected.row.held.some(v=>v.active.draft.text==='newer legacy version'));
 assert.equal(f.posts.length,action==='send'?1:0);
 if(action==='send')assert.equal(f.posts[0].body.text,'stale autosave');
}
async function exitLegacy(f,point,action){
 const original=await f.retiring(point),old=await f.old(),before=await f.snap(old);
 assert.equal(before.protected.row.handoff,'retiring');
 if(point==='transferred'){assert.equal(before.text.trim(),'transfer text');f.trace({event:'legacy-loaded-transfer',markerRetained:!!before.local.captureTransfer});}
 else assert.equal(before.text,'');
 if(action==='edit'){await f.input(old,'newer uncorrelated legacy row');await f.save(old);
  assert.equal((await f.snap(old)).local.captureTransfer,undefined);
 }else await f.send(old);
 await old.close();
 const w=await f.open(),s=await f.snap(w),capture=held(s);await controls(w);
 assert.deepEqual(capture.active.draft,original.draft);assert.deepEqual(capture.active.images,original.images);
 assert.ok(s.protected.row.held.some(v=>v.active.draft.text.includes('transfer text')&&!v.active.draft.text.includes('[capture:window]')));
 if(action==='edit')assert.ok(s.protected.row.held.some(v=>v.active.draft.text==='newer uncorrelated legacy row'));
 assert.equal(f.posts.length,action==='send'?1:0);
}
(async()=>{
 assert.ok(cases[cfg.case],'known independently selectable case');
 const browser=await chromium.launch({headless:true});
 try{await fixture(browser,cfg,cases[cfg.case]);}finally{await browser.close();}
})().catch(error=>{console.error(error.stack||error);process.exitCode=1;});
