import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');
const { readAssetSource } = require('../internal/wsdashboard/testdata/asset-source.cjs');
import fs from 'node:fs';
import assert from 'node:assert/strict';
import { applyDefaultTimeouts } from '../internal/wstestutil/js/testwait.mjs';
const root = new URL('../', import.meta.url);
const read = p => fs.readFileSync(new URL(p, root), 'utf8');
const browser = await chromium.launch({headless:true});
try {
for (const theme of ['dark','light']) {
 const page = await browser.newPage({viewport:{width:1700,height:900},colorScheme:theme});
 applyDefaultTimeouts(page);
 const writes=[]; let id='brain-a', lateOff=null;
 await page.route('http://fixture/**', async route => {
  const url=new URL(route.request().url());
  if(url.pathname==='/') return route.fulfill({contentType:'text/html',body:'<html data-shell data-sysopen><body><div id="rail"><div id="rail-companion-slot"></div></div></body></html>'});
  let body={};
  if(url.pathname==='/api/companion/brain') body={replyId:id};
  if(url.pathname.endsWith('/binding')) { const mode=route.request().postDataJSON().binding_mode; const rid=url.pathname.split('/')[4]; writes.push({rid,mode}); let returnedRid=rid; if(lateOff && mode==='unbound') { lateOff.enter(); returnedRid=await lateOff.response; } body={entry:{session_reply_id:returnedRid,binding_mode:mode}}; }
  if(url.pathname.endsWith('/status')) body={connection_state:theme==='dark'?'disconnected':'connected',paired_count:0};
  return route.fulfill({json:body});
 });
 await page.goto('http://fixture/');
 await page.evaluate(theme=>document.documentElement.dataset.theme=theme,theme);
 for(const css of ['dashboard-companion.css','dashboard-companion-messenger-host.css']) await page.addStyleTag({content:read('internal/wsdashboard/assets/'+css)});
 await page.addStyleTag({content:`:root {--wb-card:${theme==='dark'?'#1e2024':'#eee'};--wb-fg:${theme==='dark'?'#eee':'#222'};--wb-primary:#68a;} #rail {width:300px;} #rail-companion-slot {height:180px;position:relative;}`});
 await page.evaluate(strings=>{ window.wsT=k=>strings[k]||k; window.WsCompanion={}; window.shell=false;window.$=()=>null;window.q=()=>[];window.railEl=null;window.rp=null;window.toast=()=>{}; },JSON.parse(read('internal/wsi18n/tables/en.json')));
 await page.addScriptTag({content:read('internal/wsdashboard/assets/confirm.js')});
 await page.addScriptTag({content:read('internal/wsdashboard/assets/dashboard-frontend-capture.js')});
 await page.addScriptTag({content:read('internal/wsdashboard/assets/dashboard-remote-chat.js')});
 await page.addScriptTag({content:read('internal/wsdashboard/assets/generated/companion-remote-toggle.mjs')});
 await page.addScriptTag({content:read('internal/wsdashboard/assets/generated/companion-launcher-classic.mjs')});
 await page.addScriptTag({content:read('internal/wsdashboard/assets/dashboard-companion-messenger-host.js')});
 await page.evaluate(()=>{WsCompanion.stageInternals={tOr:window.wsT};});
 const stageSource=readAssetSource('wsdashboard', 'dashboard-companion-stage.js');
 await page.addScriptTag({content:stageSource.slice(0,stageSource.indexOf('  function mount(config'))+' C.testCreateStage = createStageDom; })(window.WsCompanion);'});
 await page.evaluate(()=> { window.entry=WsCompanion.messengerEntry({openSettings(){}});entry.refresh(); const abort=new AbortController();window.stage=WsCompanion.testCreateStage(document,{signal:abort.signal},{openSettings(){},onOpenSettings(){}});document.querySelector('#rail-companion-slot').append(stage.node);stage.dock.hidden=false;stage.grip.hidden=false;stage.grip.style.cssText='--companion-slot-top:100px;--companion-slot-width:300px';stage.dock.style.cssText='--companion-slot-top:100px;--companion-slot-height:80px'; });

 const twin=page.locator('.ws-companion-entry .ws-companion-remote');
 const dock=page.locator('.ws-companion-dock .ws-companion-remote');
 await page.evaluate(()=>{window.fed=[]; mountedRemoteChat={broker:{listHosts:()=>[{is_local:true,host_id:'local'}],receive:async(host,frame)=>{fed.push(frame);rcDirectory(frame.upsert);}},refreshServe:async()=>{}};rcHost=document.createElement('div');});
 await twin.click(); await page.locator('dialog .pbtn').first().click(); assert.equal(writes.length,0);
 await twin.click();await page.locator('dialog').waitFor();await page.keyboard.press('Escape');await page.locator('dialog').waitFor({state:'detached'});assert.equal(writes.length,0);
 await twin.click();await page.locator('dialog .go').click();await page.waitForFunction(()=>document.querySelector('.ws-companion-remote')?.getAttribute('aria-pressed')==='true');
 assert.equal(await page.evaluate(()=>fed.at(-1).upsert[0].binding_mode),'remote_bound');
 assert.equal(await dock.getAttribute('aria-pressed'),'true');await page.locator('.ws-companion-remote-note').waitFor();
 await dock.click();await page.waitForFunction(()=>document.querySelector('.ws-companion-remote')?.getAttribute('aria-pressed')==='false');assert.equal(await page.locator('dialog').count(),0);
 await page.evaluate(()=>rcDirectory([{session_reply_id:'brain-a',binding_mode:'remote_bound'}]));assert.equal(await twin.getAttribute('aria-pressed'),'true');
 await page.evaluate(()=>document.dispatchEvent(new CustomEvent('ws-companion-brain-state',{detail:{replyId:''}})));assert.equal(await twin.getAttribute('aria-pressed'),'true');
 id='brain-b';await twin.click();await page.waitForFunction(()=>!document.querySelector('.ws-companion-remote').disabled);assert.deepEqual(writes.at(-1),{rid:'brain-b',mode:'unbound'});
 id='brain-c';await page.evaluate(()=>document.dispatchEvent(new CustomEvent('ws-companion-brain-state',{detail:{replyId:'brain-c'}})));await twin.click();await page.locator('dialog .go').click();await page.waitForFunction(()=>!document.querySelector('.ws-companion-remote').disabled);assert.equal(writes.at(-1).rid,'brain-c');
 // Hold an OFF response at the handoff boundary, then forward it to the new Brain.
 let entered,release;
 const offEntered=new Promise(resolve=>{entered=resolve;});
 lateOff={enter:entered,response:new Promise(resolve=>{release=resolve;})};
 await twin.click();await offEntered;
 await page.evaluate(()=>{document.dispatchEvent(new CustomEvent('ws-companion-brain-state',{detail:{replyId:'brain-d'}}));rcDirectory([{session_reply_id:'brain-d',binding_mode:'remote_bound'}]);});
 release('brain-d');
 await page.waitForFunction(()=>!document.querySelector('.ws-companion-remote').disabled);
 assert.equal(await twin.getAttribute('aria-pressed'),'false');assert.equal(await dock.getAttribute('aria-pressed'),'false');
 assert.equal(await page.evaluate(()=>wsRemoteBinding.get('brain-c')),undefined);
 assert.equal(await page.evaluate(()=>wsRemoteBinding.get('brain-d')),'unbound');
 assert.equal(await page.evaluate(()=>fed.at(-1).upsert[0].session_reply_id),'brain-d');
 lateOff=null;
 const grip=await page.locator('.ws-companion-resize').boundingBox();
 const dr=await dock.boundingBox(),gr=await page.locator('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)').boundingBox();assert.ok(dr&&gr&&dr.x>=gr.x+gr.width);assert.ok(grip&&dr.y>=grip.y+grip.height);
 const a=await twin.boundingBox(),g=await page.locator('.ws-companion-entry button.ws-companion-entry-gear:not(.ws-companion-remote)').boundingBox();assert.ok(a&&g&&a.x>=g.x+g.width);
 await page.setViewportSize({width:1000,height:900});await page.waitForFunction(()=>entry.place()==='float');assert.equal(await twin.isVisible(),false);assert.equal(await page.locator('.ws-companion-entry button.ws-companion-entry-gear:not(.ws-companion-remote)').isVisible(),false);
 await page.setViewportSize({width:1700,height:900});await page.evaluate(()=>document.documentElement.setAttribute('data-rail-collapsed','true'));await page.waitForFunction(()=>entry.place()==='float');assert.equal(await twin.isVisible(),false);assert.equal(await page.locator('.ws-companion-entry button.ws-companion-entry-gear:not(.ws-companion-remote)').isVisible(),false);
 await page.evaluate(()=>document.documentElement.setAttribute('data-home-rail',''));await page.waitForFunction(()=>entry.place()==='rail');assert.equal(await twin.isVisible(),true);assert.equal(await page.locator('.ws-companion-entry button.ws-companion-entry-gear:not(.ws-companion-remote)').isVisible(),true);
 await page.close();

 // Reload scenarios with persisted remote_bound Brain and Messenger unopened.
 for (const mode of ['passive-sse', 'shell-init', 'click-before-sse']) {
  const reload = await browser.newPage({viewport:{width:1700,height:900},colorScheme:theme});
  applyDefaultTimeouts(reload);
  const reloadWrites=[]; let brainFetches=0; const activeId='brain-'+mode;
  await reload.route('http://fixture/**', async route => {
   const url=new URL(route.request().url());
   if(url.pathname==='/') return route.fulfill({contentType:'text/html',body:'<html data-shell data-sysopen><body><div id="rail"><div id="rail-companion-slot"></div></div></body></html>'});
   let body={};
   if(url.pathname==='/api/companion/brain') { brainFetches++; body={replyId:activeId}; }
   if(url.pathname==='/api/remote/sessions') body={entries:[{session_reply_id:activeId,binding_mode:'remote_bound'}]};
   if(url.pathname.endsWith('/binding')) { const bmode=route.request().postDataJSON().binding_mode; const rid=url.pathname.split('/')[4]; reloadWrites.push({rid,mode:bmode}); body={entry:{session_reply_id:rid,binding_mode:bmode}}; }
   return route.fulfill({json:body});
  });
  await reload.goto('http://fixture/');
  await reload.evaluate(([t,m,rid])=>{
   document.documentElement.dataset.theme=t;
   window.WsCompanion={}; window.shell=false; window.$=()=>null; window.q=()=>[]; window.railEl=null; window.rp=null; window.toast=()=>{};
   if(m==='shell-init') window.wsCompanionRemoteInit={replyId:rid,enabled:true};
  },[theme,mode,activeId]);
  await reload.evaluate(strings=>{ window.wsT=k=>strings[k]||k; },JSON.parse(read('internal/wsi18n/tables/en.json')));
  await reload.addScriptTag({content:read('internal/wsdashboard/assets/confirm.js')});
  await reload.addScriptTag({content:read('internal/wsdashboard/assets/dashboard-frontend-capture.js')});
  await reload.addScriptTag({content:read('internal/wsdashboard/assets/dashboard-remote-chat.js')});
  await reload.addScriptTag({content:read('internal/wsdashboard/assets/generated/companion-remote-toggle.mjs')});
  await reload.addScriptTag({content:read('internal/wsdashboard/assets/generated/companion-launcher-classic.mjs')});
  await reload.addScriptTag({content:read('internal/wsdashboard/assets/dashboard-companion-messenger-host.js')});
  await reload.evaluate(()=>{WsCompanion.stageInternals={tOr:window.wsT};});
  await reload.addScriptTag({content:stageSource.slice(0,stageSource.indexOf('  function mount(config'))+' C.testCreateStage = createStageDom; })(window.WsCompanion);'});
  await reload.evaluate(()=>{ window.entry=WsCompanion.messengerEntry({openSettings(){}}); entry.refresh(); const abort=new AbortController(); window.stage=WsCompanion.testCreateStage(document,{signal:abort.signal},{openSettings(){},onOpenSettings(){}}); document.querySelector('#rail-companion-slot').append(stage.node); stage.dock.hidden=false; });
  const rt=reload.locator('.ws-companion-entry .ws-companion-remote'), rd=reload.locator('.ws-companion-dock .ws-companion-remote');
  if(mode==='passive-sse') {
   await reload.evaluate(async rid=>{ document.dispatchEvent(new CustomEvent('ws-companion-brain-unread',{detail:{replyId:rid,unread:0}})); await wsRemoteBinding.refresh(); },activeId);
   assert.equal(brainFetches,0);
   assert.equal(await rt.getAttribute('aria-pressed'),'true');
   assert.equal(await rd.getAttribute('aria-pressed'),'true');
  } else if(mode==='shell-init') {
   assert.equal(brainFetches,0);
   assert.equal(await rt.getAttribute('aria-pressed'),'true');
   assert.equal(await rd.getAttribute('aria-pressed'),'true');
  }
  await rt.click();
  await reload.waitForFunction(()=>!document.querySelector('.ws-companion-remote').disabled);
  assert.equal(await reload.locator('dialog').count(),0);
  assert.deepEqual(reloadWrites,[{rid:activeId,mode:'unbound'}]);
  assert.equal(await rt.getAttribute('aria-pressed'),'false');
  assert.equal(await rd.getAttribute('aria-pressed'),'false');
  assert.equal(brainFetches,mode==='passive-sse'?0:1);
  await reload.close();
 }
 console.log(theme+': confirmation/cancel/Escape, immediate/forwarded disable, reload hydration, shared directory sync, clear/lazy resolution, handoff, hint, twins and geometry PASS');
}
} finally { await browser.close(); }
