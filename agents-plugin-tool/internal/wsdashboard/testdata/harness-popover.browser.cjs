// Chromium contract for the shared card, portal and hosted composer wiring.
const assert = require('node:assert/strict');
const fs = require('node:fs'), path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { popup, option, openModel, closedModel } = require('./model-picker-browser-helpers.cjs');
const { composerScripts, assetBundle, pillsMarkup } = require('./composer-meter-fixture.cjs');
const A = n => fs.readFileSync(path.join(__dirname, '../assets', n), 'utf8');
const B = assetBundle(), out = process.argv[2] || '/tmp/harness-popover-shots';
const choices = { harnesses: [
 {harness:'claude',available:true,harness_switch:true,models:Array.from({length:40},(_,i)=>({id:'model-'+i})),efforts:['low','medium','high']},
 {harness:'codex',available:true,harness_switch:true,models:[{id:'target-model',provider:'vendor'}],efforts:['low','high']},
 {harness:'offline',available:false,harness_switch:true,models:[],efforts:[]},
 {harness:'werk',available:true,harness_switch:false,models:[{id:'werk-model'},{id:'werk-other'}],efforts:[],model_providers:['router']}
]};
const prelude=`
var rid="sess1",leadEpoch=0;
var lead={st:{id:rid,lead:true,can_control:true,backend:"claude",model:"model-0",effort:"high",status:"idle"}};
var busy=false,seq=0;
function $(id){return document.getElementById(id);}
function mk(tag,cls,text){var el=document.createElement(tag);if(cls)el.className=cls;if(text!=null)el.textContent=text;return el;}
function rpBtn(cls,text){var el=mk("button",cls,text);el.type="button";return el;}
function rpId(){return "field-"+(++seq);}
function gIcon(n){var svg=document.createElementNS("http://www.w3.org/2000/svg","svg"),use=document.createElementNS(svg.namespaceURI,"use");svg.setAttribute("class","i");use.setAttribute("href","#l-"+(n==="chev"?"chevron-down":n));svg.appendChild(use);return svg;}
function luIcon(n){return gIcon(n);}
function leadGone(st){return st.status==="closed" || st.status==="handed_off";}
function leadWorking(){return busy;}
function leadErr(status,txt){return txt || "HTTP "+status;}
function toast(){}
function leadFetch(){}
function leadDraw(){composerSync(lead.st);}
function railPopPlace(){}
function railArchiveTarget(id,st){
 const child=!!st.is_child;
 return {dm:{rid:id,section:st.hidden?"arch":"active",hosted:!!st.lead,child},name:st.label||id,child,reason:child?"js.rail.archive.child":"",busy:false};
}
var lastRead;
function tkFetch(url,_o,done){lastRead=fetch(url).then(async r=>done(r.status,await r.json()));}
function railPost(url,body,done){fetch(url,{method:"POST",body:JSON.stringify(body)}).then(async r=>{var txt=await r.text();done(r.status,JSON.parse(txt),txt);});}
`;
function html(theme,compact){
 return '<!doctype html><html data-theme="'+theme+'" '+(compact?'data-compact="1"':'')+' data-can-edit-settings="1"><head><style>'+B.css+
 'body{margin:0;background:var(--wb-bg);color:var(--wb-fg);font:12px var(--wb-sans)} .fixture-composer{position:fixed;bottom:12px;left:12px;right:12px} #rail-host{width:356px;max-width:100%}</style></head><body>'+B.sprite+
 '<button id="outside">Outside</button><div id="rail-host"></div><div class="fixture-composer cfoot">'+pillsMarkup({model:'model-0',effort:'high',canEdit:true})+'<button id="after">After</button></div></body></html>';
}
async function mount(page,theme,compact,catalog=choices){
 const posts=[];let st={id:'sess1',lead:true,can_control:true,backend:'claude',model:'model-0',effort:'high',status:'idle'};
 await (page.page ? page.page() : page).route('http://selector.test/**',async route=>{
  const req=route.request(),url=new URL(req.url());let body=catalog;
  if(url.pathname==='/agents/sess1') body=st;
  if(url.pathname==='/computer-use.mjs') return route.fulfill({contentType:'text/javascript',body:'export function mountComputerUseToggle(){return {sync(){}}}'});
  if(req.method()==='POST'){const payload=req.postDataJSON();posts.push({path:url.pathname,body:payload});st={...st,...payload,backend:payload.harness||st.backend};body=st;}
  await route.fulfill({contentType:'application/json',body:JSON.stringify(body)});
 });
 await page.goto('http://selector.test/');await page.setContent(html(theme,compact));
 await page.evaluate(en=>{window.wsT=(k,...a)=>(en[k]||k).replace(/\{(\d+)\}/g,(_,i)=>a[i]);},B.en);
 await page.addScriptTag({content:B.pickerJs});
 await page.addScriptTag({content:composerScripts(prelude)});
 return posts;
}
async function within(loc,w,h){const b=await loc.boundingBox();assert(b&&b.x>=7&&b.y>=7&&b.x+b.width<=w-7&&b.y+b.height<=h-7,JSON.stringify(b));}
async function emblemState(page,backend,label){
 const s=await page.locator('#composer-harness .hud-emblem').evaluate(e=>({cls:e.className,text:e.textContent,h:e.getAttribute('data-h'),before:getComputedStyle(e,'::before').content}));
 const cls=s.cls.split(/\s+/);
 assert.ok(cls.includes('hud-emblem')&&cls.includes('hb'),'emblem pairs the geometry hook with the canonical badge: '+s.cls);
 assert.equal(s.text,'','the label renders from .hb[data-h]::before, not text');
 assert.equal(s.h,backend,'data-h tracks the session backend');
 assert.equal(s.before,label,'the canonical table renders the label');
}
async function checkLongRow(page, trigger, id, edge, theme) {
 const search=await openModel(page,trigger);
 const selected=option(page,id);
 assert.equal(await selected.getAttribute('aria-selected'),'true');
 assert.equal(await selected.locator('.ws-model-check').isVisible(),true);
 const row=await selected.evaluate(el=>{
  const bounds=selector=>el.querySelector(selector).getBoundingClientRect();
  const primary=bounds('.ws-model-primary'), badge=bounds('.ws-model-badge'), check=bounds('.ws-model-check');
  const secondary=el.querySelector('.ws-model-secondary');
  const range=document.createRange();
  range.selectNodeContents(secondary);
  return {
   gap:check.left-Math.max(primary.right,badge.right),
   inset:el.getBoundingClientRect().right-check.right,
   below:secondary.getBoundingClientRect().top>=Math.max(primary.bottom,badge.bottom,check.bottom),
   wraps:range.getClientRects().length>1,
   overflow:[el,secondary,el.parentElement].some(node=>node.scrollWidth>node.clientWidth+1)
  };
 });
 assert.ok(row.gap>0 && row.inset>=0 && row.inset<24 && row.below && !row.overflow,JSON.stringify(row));
 const box=await popup(page).boundingBox(), anchor=await trigger.boundingBox();
 const width=page.viewportSize().width;
 assert.ok(box.x>=11.5 && box.x+box.width<=width-11.5,JSON.stringify(box));
 if(edge==='narrow'){
  assert.ok(Math.abs(box.width-(width-24))<1,'narrow viewport uses the full cap');
 } else {
  assert.ok(box.width>Math.max(320,anchor.width) && box.width<width-24,'intrinsic content expands the list');
  if(edge==='right') assert.ok(box.x<anchor.x && Math.abs(box.x+box.width-(width-12))<1,'shift only enough to keep the right margin');
  else assert.ok(Math.abs(box.x-anchor.x)<1,'expand from the trigger left edge');
 }
 assert.equal(row.wraps,edge==='narrow','wrap only at the viewport cap');
 await page.screenshot({path:path.join(out,'openrouter-'+edge+'-'+theme+'.png'),animations:'disabled'});
 await search.press('Escape');
 await closedModel(page,trigger);
}

async function refreshedComposer(browser,theme) {
 const page=await browser.newPage({viewport:{width:1280,height:800}});
 applyDefaultTimeouts(page);
 const errors=[];
 page.on('pageerror',e=>errors.push(e.message));
 const model='openai/gpt-6.2-extended-context-reasoning-preview-2026-12-17-release-candidate';
 const id='openrouter/'+model;
 const label='OpenAI: GPT-6.2 Zenith Extended Context Reasoning Preview';
 const pi={harness:'pi-rpc',available:true,harness_switch:true,models:[{id:'prior'}],efforts:['low','high']};
 const werk={...pi,harness:'werk',model_providers:['openrouter'],models:[{id:'prior',provider:'openrouter'}]};
 const catalog={harnesses:[choices.harnesses[0],pi,werk]};
 const posts=await mount(page,theme,false,catalog);
 await page.addScriptTag({content:A('dashboard-settings-combobox.js')});
 await page.locator('#composer-harness').click();
 await page.locator('[data-hs-target="pi-rpc"]').click();
 const trigger=page.locator('#harness-popover .lmenu-model-trig');
 await trigger.press('z');
 const search=popup(page).locator('.ws-model-search');
 assert.equal(await search.inputValue(),'z','typeahead starts from the button');
 await search.pressSequentially('enith');
 await popup(page).locator('.ws-model-empty').waitFor();

 // Hold an old same-account GET across the refresh. Wait for its callback
 // after the new rows render so a stale overwrite cannot escape detection.
 const url='http://selector.test/support/choices';
 const old=JSON.stringify(catalog);
 let release;
 const gate=new Promise(resolve=>{release=resolve;});
 await page.route(url,async route=>{
  await gate;
  await route.fulfill({contentType:'application/json',body:old});
 },{times:1});
 await Promise.all([
  page.waitForRequest(url),
  page.evaluate(()=>{composerAdapter.load(harnessPopoverDraw);window.olderRead=lastRead;})
 ]);
 await page.route(url+'/refresh',async route=>{
  assert.equal(route.request().method(),'POST');
  const entry={id,display_name:label,thinking:true,efforts:['low','high']};
  pi.models.push(entry);
  werk.models.push({...entry,id:model,provider:'openrouter'});
  await route.fulfill({json:{ok:true}});
 });
 // The companion refresh control is separate work. Use the existing POST
 // client and then the hosted composer's actual generation-guarded loader.
 try {
  assert.equal(await page.evaluate(()=>WsSettingsCombobox.reloadModels()),'success');
  await page.evaluate(()=>{composerAdapter.load(harnessPopoverDraw);return lastRead;});
 } finally {
  release();
 }
 await page.evaluate(()=>window.olderRead);
 assert.equal(await page.evaluate(()=>supHarness('pi-rpc').models.at(-1).id),id);
 assert.equal(await search.inputValue(),'zenith');
 const result=option(page,id);
 assert.equal(await popup(page).getByRole('option').count(),1);
 assert.equal(await result.locator('.ws-model-primary').textContent(),label);
 assert.equal(await result.locator('.ws-model-secondary').textContent(),id);
 assert.equal(await search.getAttribute('aria-activedescendant'),await result.getAttribute('id'));
 // The new account only offers high effort for this model. The choices
 // must come from the new GET even though the model ID has not changed.
 pi.models.at(-1).efforts=['high'];
 await Promise.all([
  page.waitForRequest(url),
  page.evaluate(()=>{document.dispatchEvent(new Event('ws-account-changed'));return lastRead;})
 ]);
 assert.equal(await search.inputValue(),'zenith','account reload preserves the live query');
 assert.equal(await search.evaluate(e=>e===document.activeElement),true);
 await page.keyboard.press('Enter');
 await closedModel(page,trigger);
 assert.equal(await trigger.textContent(),label);
 assert.ok((await trigger.getAttribute('title')).includes(id));
 assert.equal(await page.locator('[data-effort-stop="low"]').count(),0,'use the refreshed model effort list');
 await page.locator('[data-effort-stop="high"]').click();
 assert.deepEqual(posts,[],'stage the switch until confirmed');

 await checkLongRow(page,trigger,id,'wide',theme);
 await page.evaluate(()=>{
  document.querySelector('.fixture-composer').style.left='auto';
  harnessPopoverPlace();
 });
 await checkLongRow(page,trigger,id,'right',theme);
 await page.setViewportSize({width:360,height:720});
 await page.waitForFunction(()=>document.getElementById('harness-popover').getBoundingClientRect().right<=353);
 await checkLongRow(page,trigger,id,'narrow',theme);
 await page.locator('[data-hs-submit]').click();
 await page.waitForFunction(()=>lead.st.backend==='pi-rpc');
 assert.deepEqual(posts,[{path:'/agents/sess1/harness',body:{harness:'pi-rpc',model:id,effort:'high'}}]);

 // Pi encodes its provider in the ID. Werk carries it in a separate field.
 await page.locator('[data-hs-target="werk"]').click();
 await openModel(page,trigger);
 await option(page,model).click();
 await page.locator('[data-effort-stop="high"]').click();
 await page.locator('[data-hs-submit]').click();
 await page.waitForFunction(()=>lead.st.backend==='werk');
 assert.equal(posts.length,2);
 assert.deepEqual(posts[1],{path:'/agents/sess1/harness',body:{harness:'werk',provider:'openrouter',model,effort:'high'}});
 assert.deepEqual(errors,[]);
 await page.close();
}
(async()=>{
 fs.mkdirSync(out,{recursive:true});const browser=await chromium.launch({headless:true});
 try{
  for(const theme of ['dark','light']){
   await refreshedComposer(browser,theme);
   const ref=await browser.newPage({viewport:{width:1400,height:1000}});
   applyDefaultTimeouts(ref);
   await ref.goto(pathToFileURL(path.resolve(__dirname,'../../../../ai-docs/assets/mockups/261201/rail-context-menu-redesign/index.html')).href);
   await ref.evaluate(t=>document.documentElement.dataset.theme=t,theme);
   await ref.locator('.rm-hs-bar').first().waitFor();
   await ref.locator('.rm-hs-bar').first().locator('..').screenshot({path:path.join(out,'reference-'+theme+'.png')});await ref.close();
   for(const [surface,w,h] of [['main',1280,800],['compact',360,640],['companion',320,640]]){
    const top=await browser.newPage({viewport:{width:w,height:h}});let page=top;
    applyDefaultTimeouts(top);
    if(surface==='companion'){await top.setContent('<iframe style="border:0;width:320px;height:640px;position:fixed;inset:0"></iframe>');page=await(await top.locator('iframe').elementHandle()).contentFrame();}
    const errors=[];top.on('pageerror',e=>{errors.push(e.message);console.error('PAGE ERROR',e.message);});
    const posts=await mount(page,theme,surface!=='main');
    const trigger=page.locator('#composer-harness'),portal=page.locator('#harness-popover');
    await emblemState(page,'claude','"Cl"');
    await trigger.click();await page.locator('[data-hs-target="codex"]').waitFor();
    assert.equal(await page.locator('[data-hs-target]').count(),2);await within(portal,w,h);
    assert.equal(await portal.evaluate(e=>e.parentElement===document.body),true);
    if(surface!=='companion'){
     await top.setViewportSize({width:w,height:h-100});
     await page.waitForFunction(limit=>document.getElementById("harness-popover").getBoundingClientRect().bottom<=limit-7,h-100);await within(portal,w,h-100);
     await portal.evaluate(e=>{e.scrollTop=e.scrollHeight;});assert.equal(await portal.isVisible(),true);
     await top.setViewportSize({width:w,height:h});
     await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(resolve)));
    }
    await portal.screenshot({path:path.join(out,surface+'-'+theme+'.png')});
    const model=portal.locator('.lmenu-model-trig');
    const search=await openModel(page,model);
    await within(popup(page),w,h);
    assert.equal(await popup(page).locator('.ws-model-list').evaluate(e=>e.scrollHeight>e.clientHeight),true);
    for(const [key,id] of [['End','model-39'],['ArrowUp','model-38'],['Home',''],['ArrowDown','model-0']]){
     await search.press(key);
     const active=await option(page,id).getAttribute('id');
     assert.ok(active);
     assert.equal(await search.getAttribute('aria-activedescendant'),active);
     assert.equal(await model.getAttribute('aria-activedescendant'),active);
     assert.equal(await option(page,'model-0').getAttribute('aria-selected'),'true');
    }
    await top.keyboard.press('Escape');await closedModel(page,model);
    assert.equal(await portal.isVisible(),true);
    await top.keyboard.press('Escape');assert.equal(await portal.isVisible(),false);
    assert.equal(await trigger.evaluate(e=>document.activeElement===e),true);
    await trigger.click();await openModel(page,model);
    await top.keyboard.press('ArrowDown');await top.keyboard.press('Enter');
    await page.waitForFunction(()=>lead.st.model==='model-1');
    await closedModel(page,model);
    await page.locator('[data-effort="low"]').click();await page.waitForFunction(()=>lead.st.effort==='low');
    assert.deepEqual(posts.map(p=>p.body),[{model:'model-1'},{effort:'low'}]);
    await page.locator('[data-hs-target="codex"]').click();assert.equal(posts.length,2);
    await page.evaluate(()=>{busy=true;harnessPopoverDraw();});assert.equal(await page.locator('[data-hs-submit]').isDisabled(),true);
    assert.equal(await page.locator('.lmenu-model-trig').isEnabled(),true);
    await page.evaluate(()=>{busy=false;harnessPopoverDraw();});await page.locator('[data-hs-submit]').click();
    await page.waitForFunction(()=>lead.st.backend==='codex');
    assert.deepEqual(posts[2],{path:'/agents/sess1/harness',body:{harness:'codex'}});
    await page.waitForFunction(()=>document.querySelector('#composer-harness .hud-emblem').getAttribute('data-h')==='codex');
    await emblemState(page,'codex','"Co"');
    await openModel(page,model);
    await page.locator('#outside').click();assert.equal(await portal.isVisible(),false);
    assert.equal(await page.locator('.ws-model-pop').count(),0);
    assert.equal(await trigger.evaluate(e=>document.activeElement===e),true);
    await trigger.click();await page.locator('.lmenu-q').focus();await top.keyboard.press('Shift+Tab');assert.equal(await portal.isVisible(),false);
    assert.equal(await page.locator('#after').evaluate(e=>document.activeElement===e),true);
    // The same composer adapter serves Main, Compact and Companion.
    for (const backend of ['werk', 'claude']) {
     await page.evaluate(backend=>{lead.st.backend=backend;lead.st.model=backend==='werk'?'werk-other':'model-0';leadDraw();},backend);
     await emblemState(page,backend,backend==='werk'?'"Wk"':'"Cl"');
     await trigger.click();await openModel(page,model);
     assert.equal(await option(page,'').count(),backend==='werk'?0:1,backend+' default model option');
     if(backend==='werk') {
      await option(page,'werk-model').click();
      await page.waitForFunction(()=>lead.st.model==='werk-model');
      assert.deepEqual(posts.at(-1).body,{model:'werk-model'});
     } else await top.keyboard.press('Escape');
     await top.keyboard.press('Escape');
    }
    await trigger.click();await openModel(page,model);
    await page.evaluate(()=>{lead.st.is_child=true;leadDraw();});assert.equal(await trigger.isDisabled(),true);
    assert.equal(await page.locator('.ws-model-pop').count(),0,'losing control tears down the picker');
    assert.equal(await page.evaluate(()=>lmenuLayer),null);
    await page.evaluate(()=>{lead.st.is_child=false;lead.st.can_control=false;leadDraw();});assert.equal(await trigger.isDisabled(),true);
    assert.match(await trigger.getAttribute('title'),/host machine/);
    await page.evaluate(()=>{lead.st.can_control=true;lead.st.status='closed';leadDraw();});assert.equal(await trigger.isVisible(),false);
    assert.deepEqual(errors,[]);await top.close();
   }
   const page=await browser.newPage({viewport:{width:1280,height:800}});
   applyDefaultTimeouts(page);
   const errors=[];
   page.on('pageerror',e=>{errors.push(e.message);console.error('PAGE ERROR',e.message);});
   const railPosts=await mount(page,theme,false);
   await page.evaluate(()=>{
    const sess=rpSessMake(true);
    rp.P={sess};
    document.getElementById('rail-host').appendChild(sess.el);
    sess.open(rid);
   });
   await page.locator('#rail-host [data-hs-target="codex"]').waitFor();
   await page.locator('#rail-host .lmenu-hero').screenshot({path:path.join(out,'rail-'+theme+'.png')});
   const mutations=await page.evaluate(()=>{var obs=new MutationObserver(()=>{});obs.observe(rp.P.sess.el.querySelector('.lmenu-hero'),{subtree:true,attributes:true,childList:true,characterData:true});rp.P.sess.draw();var rs=obs.takeRecords();obs.disconnect();return rs.map(r=>[r.type,r.attributeName,r.target.className]);});
   assert.deepEqual(mutations,[],'unchanged real DOM redraw records zero mutations');
   const model=page.locator('#rail-host .lmenu-model-trig');
   const legacy=page.locator('#rail-host .spopts button[role="combobox"]');
   assert.equal(await legacy.count(),1);
   assert.equal(await legacy.isVisible(),false,'only the hero presents model choices');
   await openModel(page,model);
   assert.equal(await page.evaluate(()=>rp.P.sess.back()),true);
   await closedModel(page,model);
   await openModel(page,model);
   await option(page,'model-1').click();
   await page.waitForFunction(()=>rp.P.sess.st.model==='model-1');
   await closedModel(page,model);
   assert.equal(await legacy.evaluate(e=>e.value),'model-1','legacy field tracks the hero');
   assert.deepEqual(railPosts,[{path:'/agents/sess1/settings',body:{model:'model-1'}}]);
   await openModel(page,model);
   await page.evaluate(()=>rp.P.sess.close());
   assert.equal(await page.locator('.ws-model-pop').count(),0);
   assert.equal(await page.evaluate(()=>lmenuLayer),null);
   assert.deepEqual(errors,[]);await page.close();
  }
  console.log('Shared portal Chromium contracts passed; captures in '+out);
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
