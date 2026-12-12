// Chromium contract for the shared card, portal and hosted composer wiring.
const assert = require('node:assert/strict');
const fs = require('node:fs'), path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { assetBundle, pillsMarkup } = require('./composer-meter-fixture.cjs');
const A = n => fs.readFileSync(path.join(__dirname, '../assets', n), 'utf8');
const B = assetBundle(), out = process.argv[2] || '/tmp/harness-popover-shots';
const choices = { harnesses: [
 {harness:'claude',available:true,harness_switch:true,models:Array.from({length:40},(_,i)=>({id:'model-'+i})),efforts:['low','medium','high']},
 {harness:'codex',available:true,harness_switch:true,models:[{id:'target-model',provider:'vendor'}],efforts:['low','high']},
 {harness:'offline',available:false,harness_switch:true,models:[],efforts:[]},
 {harness:'werk',available:true,harness_switch:false,models:[{id:'werk-model'},{id:'werk-other'}],efforts:[],model_providers:['router']}
]};
const perm=A('dashboard-lead-permissions.js');
const helpers=perm.slice(perm.indexOf('  function leadModelKey('),perm.indexOf('  function leadOptions('));
const leads=A('dashboard-leads.js');
const composer=leads.slice(leads.indexOf('  var composerTrigger'),leads.indexOf('  if (typeof onSessionReset',leads.indexOf('  var composerTrigger')));
const prelude=`
var doc=document,root=document.documentElement,rid="sess1",leadActions=new Set(),supChoices=null,leadEpoch=0;
var lead={st:{id:rid,lead:true,can_control:true,backend:"claude",model:"model-0",effort:"high",status:"idle"}};
var busy=false,seq=0;
function $(id){return document.getElementById(id);}
function mk(tag,cls,text){var el=document.createElement(tag);if(cls)el.className=cls;if(text!=null)el.textContent=text;return el;}
function rpBtn(cls,text){var el=mk("button",cls,text);el.type="button";return el;}
function rpId(){return "field-"+(++seq);}
function gIcon(n){var svg=document.createElementNS("http://www.w3.org/2000/svg","svg"),use=document.createElementNS(svg.namespaceURI,"use");svg.setAttribute("class","i");use.setAttribute("href","#l-"+(n==="chev"?"chevron-down":n));svg.appendChild(use);return svg;}
function luIcon(n){return gIcon(n);}
function permHarness(k){return k;}
function supHarness(k){return supChoices && supChoices.harnesses.find(h=>h.harness===k);}
function leadGone(st){return st.status==="closed" || st.status==="handed_off";}
function leadWorking(){return busy;}
function leadErr(status,txt){return txt || "HTTP "+status;}
function toast(){}
function leadFetch(){}
function leadDraw(){composerSync(lead.st);}
function leadChoices(done){fetch("/support/choices").then(r=>r.json()).then(v=>{supChoices=v;done();});}
function railPost(url,body,done){fetch(url,{method:"POST",body:JSON.stringify(body)}).then(async r=>{var txt=await r.text();done(r.status,JSON.parse(txt),txt);});}
`;
function html(theme,compact){
 return '<!doctype html><html data-theme="'+theme+'" '+(compact?'data-compact="1"':'')+' data-can-edit-settings="1"><head><style>'+B.css+
 'body{margin:0;background:var(--wb-bg);color:var(--wb-fg);font:12px var(--wb-sans)} .fixture-composer{position:fixed;bottom:12px;left:12px;right:12px} #rail-host{width:356px;max-width:100%}</style></head><body>'+B.sprite+
 '<button id="outside">Outside</button><div id="rail-host"></div><div class="fixture-composer cfoot">'+pillsMarkup({model:'model-0',effort:'high',canEdit:true})+'<button id="after">After</button></div></body></html>';
}
async function mount(page,theme,compact){
 const posts=[];let st={id:'sess1',lead:true,can_control:true,backend:'claude',model:'model-0',effort:'high',status:'idle'};
 await (page.page ? page.page() : page).route('http://selector.test/**',async route=>{
  const req=route.request(),url=new URL(req.url());let body=choices;
  if(req.method()==='POST'){const payload=req.postDataJSON();posts.push({path:url.pathname,body:payload});st={...st,...payload,backend:payload.harness||st.backend};body=st;}
  await route.fulfill({contentType:'application/json',body:JSON.stringify(body)});
 });
 await page.goto('http://selector.test/');await page.setContent(html(theme,compact));
 await page.evaluate(en=>{window.wsT=(k,...a)=>(en[k]||k).replace(/\{(\d+)\}/g,(_,i)=>a[i]);},B.en);
 await page.addScriptTag({content:prelude+helpers+A('dashboard-harness-switch.js')+A('dashboard-lead-hero.js')+A('dashboard-harness-popover.js')+composer});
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
(async()=>{
 fs.mkdirSync(out,{recursive:true});const browser=await chromium.launch({headless:true});
 try{
  for(const theme of ['dark','light']){
   const ref=await browser.newPage({viewport:{width:1400,height:1000}});
   await ref.goto(pathToFileURL(path.resolve(__dirname,'../../../../ai-docs/assets/mockups/261201/rail-context-menu-redesign/index.html')).href);
   await ref.evaluate(t=>document.documentElement.dataset.theme=t,theme);
   await ref.locator('.rm-hs-bar').first().waitFor();
   await ref.locator('.rm-hs-bar').first().locator('..').screenshot({path:path.join(out,'reference-'+theme+'.png')});await ref.close();
   for(const [surface,w,h] of [['main',1280,800],['compact',360,640],['companion',320,640]]){
    const top=await browser.newPage({viewport:{width:w,height:h}});let page=top;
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
    await page.locator('.lmenu-model-trig').click();await within(page.locator('.lmenu-model-pop'),w,h);
    assert.equal(await page.locator('.lmenu-model-list').evaluate(e=>e.scrollHeight>e.clientHeight),true);
    await top.keyboard.press('Escape');assert.equal(await portal.isVisible(),true);
    await top.keyboard.press('Escape');assert.equal(await portal.isVisible(),false);
    assert.equal(await trigger.evaluate(e=>document.activeElement===e),true);
    await trigger.click();await page.locator('.lmenu-model-trig').click();await page.locator('[data-model-id="model-1"]').click();
    await page.waitForFunction(()=>lead.st.model==='model-1');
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
    await page.locator('#outside').click();assert.equal(await portal.isVisible(),false);
    assert.equal(await trigger.evaluate(e=>document.activeElement===e),true);
    await trigger.click();await page.locator('.lmenu-q').focus();await top.keyboard.press('Shift+Tab');assert.equal(await portal.isVisible(),false);
    assert.equal(await page.locator('#after').evaluate(e=>document.activeElement===e),true);
    // The same composer adapter serves Main, Compact and Companion.
    for (const backend of ['werk', 'claude']) {
     await page.evaluate(backend=>{lead.st.backend=backend;lead.st.model=backend==='werk'?'werk-other':'model-0';leadDraw();},backend);
     await emblemState(page,backend,backend==='werk'?'"Wk"':'"Cl"');
     await trigger.click();await page.locator('.lmenu-model-trig').click();
     assert.equal(await page.locator('[data-model-id=""]').count(),backend==='werk'?0:1,backend+' default model option');
     if(backend==='werk') {
      await page.locator('[data-model-id="werk-model"]').click();
      await page.waitForFunction(()=>lead.st.model==='werk-model');
      assert.deepEqual(posts.at(-1).body,{model:'werk-model'});
     } else await top.keyboard.press('Escape');
     await top.keyboard.press('Escape');
    }
    await page.evaluate(()=>{lead.st.is_child=true;leadDraw();});assert.equal(await trigger.isDisabled(),true);
    await page.evaluate(()=>{lead.st.is_child=false;lead.st.can_control=false;leadDraw();});assert.equal(await trigger.isDisabled(),true);
    assert.match(await trigger.getAttribute('title'),/host machine/);
    await page.evaluate(()=>{lead.st.can_control=true;lead.st.status='closed';leadDraw();});assert.equal(await trigger.isVisible(),false);
    assert.deepEqual(errors,[]);await top.close();
   }
   const page=await browser.newPage({viewport:{width:1280,height:800}});await mount(page,theme,false);
   await page.evaluate(()=>{var card=lmenuHero(composerAdapter);document.getElementById('rail-host').appendChild(card.el);card.open(false);window.__railCard=card;});
   await page.locator('#rail-host [data-hs-target="codex"]').waitFor();
   await page.locator('#rail-host .lmenu-hero').screenshot({path:path.join(out,'rail-'+theme+'.png')});
   const mutations=await page.evaluate(()=>{var obs=new MutationObserver(()=>{});obs.observe(__railCard.el,{subtree:true,attributes:true,childList:true,characterData:true});__railCard.draw();var rs=obs.takeRecords();obs.disconnect();return rs.map(r=>[r.type,r.attributeName,r.target.className]);});
   assert.deepEqual(mutations,[],'unchanged real DOM redraw records zero mutations');await page.close();
  }
  console.log('Shared portal Chromium contracts passed; captures in '+out);
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
