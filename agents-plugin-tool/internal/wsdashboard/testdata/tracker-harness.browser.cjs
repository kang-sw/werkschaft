// Real Tracker composer, adapter and shared card in a narrow drawer.
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const {assetBundle}=require('./composer-meter-fixture.cjs');
const B=assetBundle(),A=n=>fs.readFileSync(path.join(__dirname,'../assets',n),'utf8');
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
   let selection={harness:'alpha',model:'one',effort:'high'},conversation={id:'old',backend:'alpha',model:'one',effort:'high'};
   page.on('pageerror',e=>errors.push(e.message));
   await page.route('http://tracker.test/**',async route=>{
    const req=route.request();let v=choices;
    if(req.method()==='POST'){
     const body=req.postDataJSON();posts.push({path:new URL(req.url()).pathname,body});
     if(body.harness){selection={harness:body.harness,model:body.model||'',effort:body.effort||''};conversation={id:'new',backend:selection.harness,model:selection.model,effort:selection.effort};}
     else {selection={...selection,...body};conversation={...conversation,...body};}
     v={selection,conversation};
    }
    await route.fulfill({contentType:'application/json',body:JSON.stringify(v)});
   });
   await page.goto('http://tracker.test/');
   await page.setContent('<!doctype html><html data-theme="'+theme+'"><style>'+B.css+
    'body{margin:0;background:var(--wb-bg);color:var(--wb-fg)}#tkdrawer{position:fixed;bottom:12px;left:20px;width:320px;height:400px} .tk{height:100%;display:flex;flex-direction:column}.tk .supslot{height:100%}</style><body>'+B.sprite+
    '<button id="outside">Outside</button><div id="tkdrawer" class="open"><div class="tk"><div class="supslot"></div></div></div></body></html>');
   await page.evaluate(en=>{window.wsT=(k,...a)=>(en[k]||k).replace(/\{(\d+)\}/g,(_,i)=>a[i]);},B.en);
   await page.addScriptTag({content:`
var doc=document,inputMode="enter",seq=0;
function $(id){return doc.getElementById(id);}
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
`+A('dashboard-compact-composer.js')+A('dashboard-lead-hero.js')+A('dashboard-harness-popover.js')+A('dashboard-tracker-support.js')});
   await page.evaluate(({selection,conversation})=>{
    var c=window.__chat=supChat('store/a');c.loaded=true;c.sel=selection;c.conv=conversation;
    document.querySelector('.supslot').appendChild(c.root);supDraw(c);
   },{selection,conversation});
   const harness=page.locator('.cc-harness'),model=page.locator('.cc-model'),portal=page.locator('#harness-popover');
   await harness.click();assert.deepEqual(errors,[]);await page.locator('[data-hs-target="offline"]').waitFor();
   assert.equal(await page.locator('[data-hs-target="offline"]').isDisabled(),true);
   assert.match(await page.locator('[data-hs-target="offline"]').getAttribute('title'),/offline/);
   let box=await portal.boundingBox();assert(box.x>=7&&box.x+box.width<=353&&box.y>=7&&box.y+box.height<=633);
   await portal.screenshot({path:path.join(out,'tracker-'+theme+'.png')});
   await model.click();assert.equal(await portal.isVisible(),true,'second toolbar button owns the same shared portal');
   await page.locator('.lmenu-model-trig').click();await page.locator('[data-model-id="no-think"]').click();
   await page.waitForFunction(()=>__chat.conv.model==='no-think');
   assert.equal(await page.locator('.lmenu-knob').isVisible(),false);
   await page.locator('.lmenu-model-trig').click();await page.locator('[data-model-id="one"]').click();
   await page.waitForFunction(()=>__chat.conv.model==='one');
   await page.locator('[data-effort="low"]').click();await page.waitForFunction(()=>__chat.conv.effort==='low');
   assert.deepEqual(posts.map(p=>p.body),[{model:'no-think'},{model:'one'},{effort:'low'}]);
   await page.locator('[data-hs-target="beta"]').click();assert.equal(posts.length,3);
   assert.equal(await page.locator('.lmenu-hs-warning').isVisible(),true);
   await page.locator('.lmenu-model-trig').click();await page.locator('[data-model-id="two"]').click();
   await page.locator('[data-effort="high"]').click();await page.locator('[data-hs-submit]').click();
   await page.waitForFunction(()=>__chat.conv.id==='new');
   assert.deepEqual(posts[3],{path:'/support/stores/store%2Fa/select',body:{harness:'beta',model:'two',effort:'high'}});
   await page.keyboard.press('Escape');assert.equal(await portal.isVisible(),false);
   assert.equal(await model.evaluate(e=>e===document.activeElement),true);
   await harness.click();await page.locator('#outside').click();assert.equal(await portal.isVisible(),false);
   assert.equal(await harness.evaluate(e=>e===document.activeElement),true);
   await page.evaluate(()=>{__chat.conv=null;supDraw(__chat);});
   await harness.click();await page.locator('[data-hs-target="alpha"]').click();
   await page.waitForFunction(()=>__chat.sel.harness==='alpha');
   assert.deepEqual(posts[4].body,{harness:'alpha'});
   assert.deepEqual(errors,[]);await page.close();
  }
  console.log('Tracker shared-selector Chromium contracts passed; captures in '+out);
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
