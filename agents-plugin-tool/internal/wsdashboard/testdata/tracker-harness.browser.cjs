// Real Tracker composer, adapter and shared card in a narrow drawer.
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts}=require('../../wstestutil/js/testwait.cjs');
const {popup,option,openModel,closedModel}=require('./model-picker-browser-helpers.cjs');
const {assetBundle}=require('./composer-meter-fixture.cjs');
const {readAssetSource}=require('./asset-source.cjs');
const B=assetBundle(),A=n=>fs.readFileSync(path.join(__dirname,'../assets',n),'utf8');
const tracker=readAssetSource('wswhiteboard','layout-phase.js')+readAssetSource('wswhiteboard','activity-lease.js')+readAssetSource('wsdashboard','tracker.js');
const trackerCss=readAssetSource('wsdashboard','tracker.css');
const out=process.argv[2]||'/tmp/harness-popover-shots';
const choices={harnesses:[
 {harness:'alpha',available:true,models:[{id:'one'},{id:'no-think',thinking:false}],efforts:['low','high']},
 {harness:'beta',available:true,models:[{id:'two'}],efforts:['low','high']},
 {harness:'offline',available:false,error:'missing',models:[],efforts:[]}
]};
(async()=>{
 fs.mkdirSync(out,{recursive:true});const browser=await chromium.launch({headless:true});
 try{
  for(const theme of ['dark','light']){
   const page=await browser.newPage({viewport:{width:360,height:640}}),posts=[],errors=[];
   applyDefaultTimeouts(page);
   let selection={harness:'alpha',model:'one',effort:'high'},conversation={id:'old',backend:'alpha',model:'one',effort:'high',lead:true,can_control:true};
   page.on('pageerror',e=>errors.push(e.message));
   await page.route('http://tracker.test/**',async route=>{
    const req=route.request(),pathname=new URL(req.url()).pathname;
    if(req.method()==='POST'){
     const body=req.postDataJSON();posts.push({path:pathname,body});
     if(body.harness){selection={harness:body.harness,model:body.model||'',effort:body.effort||''};conversation={id:'new',backend:selection.harness,model:selection.model,effort:selection.effort};}
     else {selection={...selection,...body};conversation={...conversation,...body};}
     return route.fulfill({contentType:'application/json',body:JSON.stringify({selection,conversation})});
    }
    if(pathname==='/support/choices') return route.fulfill({contentType:'application/json',body:JSON.stringify(choices)});
    if(pathname==='/support/stores/store%2Fa') return route.fulfill({contentType:'application/json',body:JSON.stringify({selection,conversation})});
    return route.fulfill({contentType:'text/html',body:'<!doctype html>'});
   });
   await page.goto('http://tracker.test/');
   await page.setContent('<!doctype html><html data-theme="'+theme+'"><style>'+B.css+
    'body{margin:0;background:var(--wb-bg);color:var(--wb-fg)}'+trackerCss+'#tkdrawer{position:fixed;bottom:12px;left:20px;width:320px;height:400px}#tkdrawer .tk-dr-clip{height:400px!important;visibility:visible!important}#tkdrawer .tk-dr-body{height:380px!important;min-height:380px!important;overflow:visible!important}.tk[hidden],dialog.tk:not([open]){display:none!important}.tk .supslot{height:100%}</style><body>'+B.sprite+
    '<header id="head" style="height:50px"><span id="slot"></span></header><main id="main"></main><button id="outside" style="position:fixed;left:12px;bottom:12px">Outside</button></body></html>');
   await page.evaluate(en=>{window.wsT=(k,...a)=>(en[k]||k).replace(/\{(\d+)\}/g,(_,i)=>a[i]);},B.en);
   await page.addScriptTag({content:B.pickerJs});
   await page.addScriptTag({content:`
var doc=document,inputMode="enter",seq=0,tkOrder=["store/a"];
function $(id){return doc.getElementById(id);}
function q(sel,el){return Array.prototype.slice.call((el||doc).querySelectorAll(sel));}
function mk(tag,cls,text){var e=doc.createElement(tag);if(cls)e.className=cls;if(text!=null)e.textContent=text;return e;}
function rpBtn(cls,text){var e=mk("button",cls,text);e.type="button";return e;}
function rpId(){return "field-"+(++seq);}
function luIcon(n){var e=doc.createElementNS("http://www.w3.org/2000/svg","svg"),u=doc.createElementNS(e.namespaceURI,"use");e.setAttribute("class","i");u.setAttribute("href","#l-"+n);e.appendChild(u);return e;}
function gIcon(n){return luIcon(n==="chev"?"chevron-down":n);}
function permHarness(k){return k;}
function subBadge(){}
function resetEntries(box){box.textContent="";}
function tkErrText(status,v){return v.error||String(status);}
function tkFetch(url,body,done){fetch(url,body?{method:"POST",body:JSON.stringify(body)}:undefined).then(async r=>done(r.status,await r.json()));}
window.WebSocket=undefined;
`+A('dashboard-compact-composer.js')+A('dashboard-lead-hero.js')+A('dashboard-harness-popover.js')+A('dashboard-tracker-support.js')+`
var compact=false;function shStage(fn){fn()}function shHolding(){return false}
`+tracker+`
window.__setSupChoices=function(v){supChoices=v};
window.__getSupChat=function(id){return supChats[id]||null};
var trackerView=function(){return {store:{name:'store/a',label:'Store A',remote:null},viewer:{member:'me',stream:'me.pc',isMember:true,admin:true},now:new Date().toISOString(),sync:{online:true,unpushed:[],wikiWarnings:[]},members:{me:{id:'me',name:'Me',leads:[],keys:[],revoked:[],profile:{given:'Me'}}},priority:{names:['Normal'],default:0},attachments:{max_bytes:1000000},labels:[],clones:[],admins:['me'],rolesProblems:[],heads:{},items:{},assignments:{},requests:{},rules:{},comments:{},events:[],notices:[],itemOrder:[],html:{items:{},comments:{}},stats:{events:0,commits:0,flagged:0,concurrent:0},my:{badge:[],assignments:[],given:[],team:[],created:[],received:{pending:[],answered:[],sent:[]},today:{work:[],pending:[],confirms:[]},requests:{incoming:[],outgoing:[]},related:{cc:[],mentioned:[],closed:[]},ccNotices:[]}}};
window.tkAdapter={stores:function(){return ['store/a']},view:function(){return trackerView()},error:function(){return ''},seen:function(){return {badge:{},read:{}}},markSeen:function(){},check:function(id,done){if(done)done()},sync:function(id,done){if(done)done({pushed:0})},detail:function(){return true},onChange:function(){},caps:{origin:false,attach:false,addMember:false},ext:supExt(),wiki:false};
window.tkApi=WsTracker.mount(window.tkAdapter,{header:document.getElementById('head'),qsSlot:document.getElementById('slot'),pageParent:document.getElementById('main'),drawerHeight:function(){return 400}});window.tkApi.openStore('store/a');`});
   await page.locator('#tkbody .ptab[data-tab="chat"]').waitFor();
   await page.locator('#tkbody .ptab[data-tab="chat"]').click();
   await page.locator('#tkbody .supslot[data-store="store/a"] .supchat').waitFor();
   await page.waitForFunction(()=>window.__getSupChat&&window.__getSupChat('store/a')?.loaded);
   await page.evaluate(({choices})=>{
    window.__setSupChoices(choices);
    window.__chat=window.__getSupChat('store/a');
    var wsm=document.createElement('div');wsm.className='wsm-pop';wsm.style.cssText='position:fixed;left:4px;top:4px;width:24px;height:24px;z-index:99';wsm.textContent='@';document.body.appendChild(wsm);
   },{choices});
   const harness=page.locator('.cc-harness'),model=page.locator('.cc-model'),portal=page.locator('#harness-popover'),drawer=page.locator('#tkdrawer');
   const drawerOpen=async label=>assert.equal(await drawer.evaluate(e=>e.classList.contains('open')),true,label);
   await drawerOpen('the real WsTracker drawer is open before composer interaction');await harness.dispatchEvent('click');assert.deepEqual(errors,[]);await page.locator('[data-hs-target="offline"]').waitFor();await drawerOpen('opening #harness-popover keeps the Tracker drawer open');
   assert.equal(await page.locator('[data-hs-target="offline"]').isDisabled(),true);
   assert.match(await page.locator('[data-hs-target="offline"]').getAttribute('title'),/offline/);
   let box=await portal.boundingBox();assert(box.x>=7&&box.x+box.width<=353&&box.y>=7&&box.y+box.height<=633);
   await portal.screenshot({path:path.join(out,'tracker-'+theme+'.png')});
   await model.dispatchEvent('click');assert.equal(await portal.isVisible(),true,'second toolbar button owns the same shared portal');await drawerOpen('clicking the portaled harness popover opener keeps the drawer open');
   const picker=portal.locator('.lmenu-model-trig');
   const search=await openModel(page,picker);
   await search.press('Escape');
   await closedModel(page,picker);
   await drawerOpen('nested Escape keeps the Tracker drawer open');
   await openModel(page,picker);
   await drawerOpen('opening the portaled model dropdown keeps the drawer open');
   await popup(page).screenshot({path:path.join(out,'tracker-picker-'+theme+'.png')});
   await option(page,'no-think').click();
   await drawerOpen('selecting a portaled model keeps the drawer open');
   await page.waitForFunction(()=>__chat.conv.model==='no-think');
   assert.equal(await page.locator('.lmenu-knob').isVisible(),false);
   await openModel(page,picker);await option(page,'one').click();await drawerOpen('selecting another portaled model keeps the drawer open');
   await page.waitForFunction(()=>__chat.conv.model==='one');
   await page.locator('[data-effort="low"]').click();await drawerOpen('clicking a portaled effort stop keeps the drawer open');await page.waitForFunction(()=>__chat.conv.effort==='low');
   assert.deepEqual(posts.map(p=>p.body),[{model:'no-think'},{model:'one'},{effort:'low'}]);
   await page.locator('[data-hs-target="beta"]').click();assert.equal(posts.length,3);
   assert.equal(await page.locator('.lmenu-hs-warning').isVisible(),true);
   await openModel(page,picker);await option(page,'two').click();
   await page.locator('[data-effort="high"]').click();await page.locator('[data-hs-submit]').click();
   await page.waitForFunction(()=>__chat.conv.id==='new');
   assert.deepEqual(posts[3],{path:'/support/stores/store%2Fa/select',body:{harness:'beta',model:'two',effort:'high'}});
   await page.keyboard.press('Escape');assert.equal(await portal.isVisible(),false);
   assert.equal(await model.evaluate(e=>e===document.activeElement),true);
   await harness.dispatchEvent('click');await page.locator('.wsm-pop').click({position:{x:2,y:2}});await drawerOpen('clicking a body-portaled autocomplete popup keeps the drawer open');
   await page.evaluate(()=>{__chat.conv=null;supDraw(__chat);});
   await harness.dispatchEvent('click');await page.locator('[data-hs-target="alpha"]').click();
   await page.waitForFunction(()=>__chat.sel.harness==='alpha');
   assert.deepEqual(posts[4].body,{harness:'alpha'});
   await page.locator('#outside').click();assert.equal(await drawer.evaluate(e=>e.classList.contains('open')),false,'a truly outside click closes the Tracker drawer');
   assert.deepEqual(errors,[]);await page.close();
  }
  console.log('Tracker shared-selector Chromium contracts passed; captures in '+out);
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
