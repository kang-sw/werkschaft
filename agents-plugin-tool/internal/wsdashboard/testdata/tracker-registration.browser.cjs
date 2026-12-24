'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const root = path.resolve(__dirname, '..');
const read = name => fs.readFileSync(path.join(root, 'assets', name), 'utf8');
const fullAdapter = read('dashboard-tracker.js');
const adapter = fullAdapter.slice(0, fullAdapter.indexOf('  // The drawer hangs from the header'));
const palette = read('dashboard-tracker-palette.js');
const nudge = palette.slice(palette.indexOf('  function trackerNudge('));
const dictionary = JSON.parse(fs.readFileSync(path.join(root, '../wsi18n/tables/en.json'), 'utf8'));
const css = readAssetSource('wswhiteboard', 'page.css') + readAssetSource('wsdashboard', 'dashboard.css') +
  readAssetSource('wsdashboard', 'tracker.css') + readAssetSource('wsdashboard', 'ext-chat-drawer.css');
const script = 'window.wsT=(k,...a)=>(' + JSON.stringify(dictionary) + '[k]||k).replace(/\\{(\\d+)\\}/g,(_,i)=>a[+i]??"");window.wsTn=wsT;' +
  readAssetSource('wswhiteboard', 'layout-phase.js') + readAssetSource('wswhiteboard', 'activity-lease.js') + readAssetSource('wsdashboard', 'tracker.js') +
  // sessionAuxiliaryReady (dashboard-session-scope.js) admits tracker reads after
  // the first session paint; this fixture starts post-admission, so it always admits.
  '\nvar doc=document, compact=false;function shStage(fn){fn()}function shHolding(){return false}function sessionAuxiliaryReady(){return true}\n' + read('dashboard-animation.js') +
  adapter + nudge +
  '\nfunction tkMount(){if(tkApi)return;tkApi=WsTracker.mount(tkAdapter,{header:document.getElementById("head"),qsSlot:document.getElementById("slot"),pageParent:document.getElementById("main"),onRender(){syncSpinnerPhases(document.getElementById("tkhandles"))}});' +
  'const external=document.createElement("span");external.className="ec-handles";external.innerHTML=\'<button id="external" class="tk-handle">Chat</button>\';document.getElementById("tkhandles").insertBefore(external,document.getElementById("tkadd"));window.external=external;}tkReload();';
const html = '<!doctype html><html data-theme="dark"><head><style>' + css + '</style></head><body><header id="head" style="height:50px"><span id="slot"></span></header><main id="main"></main>' +
  '<span id="unrelated" style="background:var(--ws-sp8);width:14px;height:14px"></span><script>' + script.replace(/<\/script/gi, '<\\/script') + '</script></body></html>';
const job = extra => ({job_id:'j1', store_id:'new', label:'New tracker', state:'running', stage:'init', started_at:new Date(Date.now()-65000).toISOString(),
 updated_at:new Date().toISOString(), error:'', cancellable:true, ...extra});
function view() {
 return {store:{name:'new',label:'New tracker',remote:null},viewer:{member:'me',stream:'me.pc',isMember:true,admin:true},now:new Date().toISOString(),
 sync:{online:true,unpushed:[],wikiWarnings:[]}, members:{me:{id:'me',name:'Me',leads:[],keys:[],revoked:[],profile:{given:'Me'}}},
 priority:{names:['Normal'],default:0},attachments:{max_bytes:1000000},labels:[],clones:[],admins:['me'],rolesProblems:[],heads:{},
 items:{},assignments:{},requests:{},rules:{},comments:{},events:[],notices:[],itemOrder:[],html:{items:{},comments:{}},
 stats:{events:0,commits:0,flagged:0,concurrent:0},my:{badge:[],assignments:[],given:[],team:[],created:[],received:{pending:[],answered:[],sent:[]},
 today:{work:[],pending:[],confirms:[]},requests:{incoming:[],outgoing:[]},related:{cc:[],mentioned:[],closed:[]},ccNotices:[]}};
}
async function main() {
 const browser=await chromium.launch({headless:true});
 try {
 const page=await browser.newPage({viewport:{width:1280,height:900}}), errors=[], calls=[], held=[];
 page.on('pageerror',e=>errors.push(e.message));
 let jobs=[], stores=[], rev=1, hold=false, refuseCancel=false, firstStart='';
 const list=()=>({rev, stores, jobs});
 const answer=(route,data,status=200)=>route.fulfill({status,contentType:'application/json',body:JSON.stringify(data)});
 await page.route('http://tracker.test/**',async route=>{
  const url=new URL(route.request().url()); calls.push({path:url.pathname,body:route.request().postData()?route.request().postDataJSON():null});
  if(url.pathname==='/')return route.fulfill({contentType:'text/html',body:html});
  if(url.pathname==='/tracker/stores'){if(hold){held.push(route);return;}return answer(route,list());}
  if(url.pathname==='/tracker/profiles')return answer(route,{profiles:[],last:-1});
  if(url.pathname==='/tracker/register'){jobs=[job()];firstStart=jobs[0].started_at;rev++;hold=true;return answer(route,jobs[0],202);}
  if(url.pathname.endsWith('/cancel')){
   if(refuseCancel){jobs=[{...jobs[0],stage:'publish',cancellable:false}];rev++;return answer(route,{error:'Already publishing'},409);}
   jobs=[{...jobs[0],state:'cancelled',cancellable:false,updated_at:new Date().toISOString()}];rev++;return answer(route,jobs[0]);
  }
  if(url.pathname.endsWith('/retry')){jobs=[job({job_id:'j2'})];rev++;return answer(route,jobs[0],202);}
  if(url.pathname.endsWith('/dismiss')){jobs=[];rev++;return route.fulfill({status:204});}
  if(url.pathname.endsWith('/summary'))return route.fulfill({status:404});
  if(url.pathname.endsWith('/view'))return answer(route,{view:view(),seen:{badge:[],read:[]}});
  if(url.pathname.endsWith('/check') || url.pathname.endsWith('/seen') || url.pathname.endsWith('/sync'))return answer(route,{});
  return route.fulfill({status:404});
 });
 await page.goto('http://tracker.test/');
 await page.locator('#tkadd').waitFor();
 await page.locator('#tkadd').click();
 await page.locator('#tkdlg[open]').waitFor();
 await page.locator('#tkdlg [name=sid]').fill('new');
 await page.locator('#tkdlg [name=given]').fill('Me');
 await page.locator('#tkdlg button[type=submit]').click();
 await page.waitForFunction(()=>!document.getElementById('tkdlg').open && document.querySelector('.tk-job'));
 assert(hold && held.length===1,'modal closes and job handle renders while snapshot is blocked');
 assert.equal(await page.locator('#tktoast').isVisible(),false,'accepted registration has no premature success toast');
 const metrics=await page.locator('.tk-job-spin').evaluate(el=>{const s=getComputedStyle(el);return {background:s.backgroundImage,mask:s.maskImage,timing:s.animationTimingFunction,duration:s.animationDuration,delay:s.animationDelay};});
 assert.match(metrics.background,/conic-gradient/);assert.notEqual(metrics.mask,'none');assert.equal(metrics.timing,'steps(8)');assert.equal(metrics.duration,'1s');assert.notEqual(metrics.delay,'0s');
 await page.addStyleTag({content:':root { --ws-sp8: initial; }'});
 assert.equal(await page.locator('#unrelated').evaluate(el=>getComputedStyle(el).backgroundImage),'none','root fallback disabled for scoped-token regression');
 assert.match(await page.locator('.tk-job-spin').evaluate(el=>getComputedStyle(el).backgroundImage),/conic-gradient/,'tracker spinner paints without any global token');
 assert.equal(await page.evaluate(()=>external===document.querySelector('.ec-handles')),true);
 const handle=page.locator('.tk-job-handle');
 await handle.focus();await handle.press('ArrowDown');
 await page.locator('.tk-job-pop:popover-open').waitFor();
 assert.equal(await page.locator('.tk-job-cancel').evaluate(el=>el===document.activeElement),true,'keyboard enters accessible action');
 assert.match(await page.locator('.tk-job-elapsed').textContent(),/0:01:/);
 const before=await page.locator('.tk-job-elapsed').textContent();
 await page.waitForFunction(old=>document.querySelector('.tk-job-elapsed').textContent!==old,before);
 await page.keyboard.press('Escape');
 await page.waitForFunction(()=>!document.querySelector('.tk-job-pop').matches(':popover-open'));
 hold=false;for(const route of held.splice(0))await answer(route,list());
 await page.waitForFunction(()=>!tkBusy);
 async function update(patch){jobs=[{...jobs[0],...patch}];rev++;await page.evaluate(r=>trackerNudge(r),rev);}
 await update({stage:'verify'});
 await page.waitForFunction(()=>document.querySelector('.tk-job-stage').textContent==='Verifying history and signatures');
 await page.locator('#external').focus();
 await handle.hover();await page.locator('.tk-job-pop:popover-open').waitFor();
 await page.locator('.tk-job-cancel').hover();
 assert.equal(await page.locator('.tk-job-pop').evaluate(el=>el.matches(':popover-open')),true,'mouse can cross the gap into hover actions');
 await page.evaluate(()=>{window.savedJob=document.querySelector('.tk-job');window.savedExternal=document.querySelector('.ec-handles')});
 await update({stage:'absorb'});
 await page.waitForFunction(()=>document.querySelector('.tk-job-stage').textContent==='Absorbing references');
 assert.equal(await page.evaluate(()=>savedJob===document.querySelector('.tk-job') && savedExternal===document.querySelector('.ec-handles')),true,'stage changes preserve handles and external chat nodes');
 await page.reload();await page.locator('.tk-job').waitFor();
 assert.equal(await page.evaluate(()=>tkAdapter.jobs()[0].started_at),firstStart,'page reload restores original timing');
 await page.locator('.tk-job-handle').focus();await page.locator('.tk-job-handle').press('ArrowDown');
 refuseCancel=true;
 await page.locator('.tk-job-cancel').click();
 await page.waitForFunction(()=>document.querySelector('.tk-job-cancel').hidden && document.querySelector('.tk-job-stage').textContent==='Publishing membership');
 assert.match(await page.locator('.tk-job-action-error').textContent(),/Already publishing/);
 await update({stage:'finalize',cancellable:true});
 await page.waitForFunction(()=>document.querySelector('.tk-job-stage').textContent==='Finalizing');
 assert.equal(await page.locator('.tk-job-cancel').isVisible(),false,'finalize hides cancel even with stale cancellable flag');
 await update({state:'failed',error:'SSH stalled after publication',cancellable:false});
 await page.waitForFunction(()=>document.querySelector('.tk-job').getAttribute('data-state')==='failed');
 assert.equal(await page.locator('.tk-job-spin').isVisible(),false);
 assert.equal(await page.locator('.tk-job-error').textContent(),'SSH stalled after publication');
 await page.locator('.tk-job-retry').click();
 await page.waitForFunction(()=>document.querySelector('.tk-job').getAttribute('data-job-id')==='j2');
 assert(calls.some(c=>c.path==='/tracker/register/jobs/j1/retry'));
 assert.equal(calls.filter(c=>c.path==='/tracker/register').length,1,'retry sends job action with retained same-key request');
 await page.locator('.tk-job-handle').focus();await page.locator('.tk-job-handle').press('ArrowDown');
 refuseCancel=false;await page.locator('.tk-job-cancel').click();
 await page.waitForFunction(()=>document.querySelector('.tk-job').getAttribute('data-state')==='cancelled');
 await page.locator('.tk-job-dismiss').click();await page.waitForFunction(()=>!document.querySelector('.tk-job'));
 jobs=[job({job_id:'j3'})];rev++;await page.evaluate(r=>trackerNudge(r),rev);await page.locator('.tk-job').waitFor();
 stores=[{id:'new',label:'New tracker'}];jobs=[];rev++;
 await page.locator('.tk-job-handle').focus();await page.evaluate(r=>trackerNudge(r),rev);
 await page.locator('#tkh-new').waitFor();
 assert.equal(await page.locator('.tk-job').count(),0);
 await page.locator('#tkh-new').click();await page.waitForFunction(()=>document.getElementById('tkdrawer').classList.contains('open'));
 await page.emulateMedia({reducedMotion:'reduce'});
 jobs=[job({job_id:'j4',store_id:'other'})];rev++;await page.evaluate(r=>trackerNudge(r),rev);await page.locator('.tk-job-spin').waitFor();
 assert.equal(await page.locator('.tk-job-spin').evaluate(el=>getComputedStyle(el).animationPlayState),'paused');
 await page.emulateMedia({reducedMotion:'no-preference'});
 await page.evaluate(()=>document.documentElement.setAttribute('data-animation-paused',''));
 assert.equal(await page.locator('.tk-job-spin').evaluate(el=>getComputedStyle(el).animationPlayState),'paused');
 assert.equal(await page.locator('#tkhandles > #tkadd').count(),1);
 assert.deepEqual(errors,[]);
 console.log(JSON.stringify({chromium:browser.version(),metrics,checks:'admission before snapshot, scoped spinner, keyboard, live stage/elapsed, reload, cancel boundary 409, post-publication failure/retry, cancel/dismiss, ready transition, reduced/paused motion, external handles'}));
 } finally {await browser.close();}
}
main().catch(e=>{console.error(e);process.exitCode=1});
