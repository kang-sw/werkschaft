const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const http=require('node:http');
const {applyDefaultTimeouts}=require('../../wstestutil/js/testwait.cjs');
const {readAssetSource}=require('../../wsdashboard/testdata/asset-source.cjs');
test('maximized Mermaid fills its frame, beat prose remains inline, and compile errors reach the host',
 {skip:!process.env.WS_PLAYWRIGHT_MODULE},async(t)=>{
 let view;
 try {
  view=fs.readFileSync(path.join(__dirname,'../../wsdashboard/assets/generated/ws-view-classic.mjs'));
 } catch(err) {
  if(err.code!=='ENOENT') throw err;
  if(process.env.WS_REQUIRE_FRONTEND_BUILD==='1') assert.fail('ws-view-classic.mjs not built; frontend build has not run');
  t.skip('ws-view-classic.mjs not built; frontend build has not run');
  return;
 }
 const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
 const assets=path.join(__dirname,'../assets');
 const files={
  '/view.js':view,
  '/init.js':fs.readFileSync(path.join(assets,'mermaid-init.js')),
  '/layout-phase.js':fs.readFileSync(path.join(assets,'layout-phase.js')),
  '/frame.js':fs.readFileSync(path.join(assets,'doc-frame.js')),
  '/view.css':Buffer.from(readAssetSource('wswhiteboard','ws-view.css'),'utf8'),
  '/mermaid.js':fs.readFileSync(path.join(assets,'mermaid/mermaid.min.js')),
  // The maximized panel sheet builds on the panel grid from the whiteboard page.
  '/board.css':Buffer.from(readAssetSource('wswhiteboard','page.css')+'\n'+readAssetSource('wsdashboard','dashboard-board.css'),'utf8')
 };
 const server=http.createServer((req,res)=>{
  if(files[req.url]) {res.setHeader('Content-Type',req.url.endsWith('.css')?'text/css':'text/javascript');res.end(files[req.url]);}
  else {res.setHeader('Content-Type','text/html');res.end('<!doctype html><link rel="stylesheet" href="/board.css"><body>');}
 });
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 const base='http://127.0.0.1:'+server.address().port;
 let browser;
 try {
  browser=await chromium.launch({headless:true});
  const page=await browser.newPage({viewport:{width:1440,height:1000}});
  applyDefaultTimeouts(page);
  await page.goto(base);
  const source='<ws:view state="tab=flow"><v:tabs state="tab"><v:tab value="flow" label="Flow"><v:mermaid height="460" title="&lt;ws:view&gt; &amp; notes">flowchart LR\n A[Alpha] --> B[Beta]\n<v:beat title="First" focus="A">Before <code>inline</code> after <strong>bold</strong>.</v:beat><v:beat title="Second" focus="B"><p>Paragraph</p><ul><li>List</li></ul></v:beat></v:mermaid></v:tab></v:tabs></ws:view>';
  const makeDoc=source=>'<!doctype html><html><head><meta name="wb-doc-key" content="entry:e1"><link rel="stylesheet" href="'+base+'/view.css"><style>html,body{margin:0}.doc-body{padding:12px;box-sizing:border-box}</style></head><body><div class="doc-body"><script type="text/ws-view" data-wsv-escape="~LT~">'+source.replace(/</g,'~LT~')+'</script></div><script>function wbWatchChanges() {}</script><script src="'+base+'/mermaid.js"></script><script src="'+base+'/layout-phase.js"></script><script src="'+base+'/frame.js"></script><script src="'+base+'/init.js"></script><script src="'+base+'/view.js"></script></body></html>';
  await page.evaluate(srcdoc=>{
   const panel=document.createElement('div');panel.className='entry-panel';panel.setAttribute('data-open','');panel.innerHTML='<button type="button" class="entry-panel-head" aria-expanded="true"><span class="entry-recap">Panel</span></button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="doc-body entry-body"></div>';
   const f=document.createElement('iframe');f.className='doc-frame';f.setAttribute('sandbox','allow-scripts');f.dataset.docKey='entry:e1';f.srcdoc=srcdoc;f.style.cssText='width:100%;height:500px;border:0';
   panel.querySelector('.doc-body').append(f);document.body.append(panel);
   window.errors=[];window.heights=[];
   addEventListener('message',e=>{
    if(e.source!==f.contentWindow || e.data?.docKey!=='entry:e1') return;
    if(e.data.wbDoc==='mermaid-error') window.errors.push(e.data.error);
    if(e.data.wbDoc==='height') {window.heights.push(e.data.height);if(!panel.hasAttribute('data-max')) f.style.height=e.data.height+'px';}
   });
  },makeDoc(source));
  const iframe=page.locator('iframe');const frame=await(await iframe.elementHandle()).contentFrame();
  await frame.locator('.wsv-mmd-svg svg').waitFor();
  const inline=await frame.locator('.wsv-canvas-shell').evaluate(n=>n.getBoundingClientRect().height);
  assert(Math.abs(inline-460)<2,'inline height '+inline);
  assert.equal(await frame.locator('.wsv-beat-body').first().evaluate(n=>getComputedStyle(n).display),'block');
  assert.equal(await frame.locator('.wsv-beat-body code').evaluate(n=>getComputedStyle(n).display),'inline');
  const maximize=async on=>page.evaluate(on=>{
   const panel=document.querySelector('div.entry-panel');panel.toggleAttribute('data-max',on);
   document.querySelector('iframe').contentWindow.postMessage({wbDoc:'size',docKey:'entry:e1',maximized:on},'*');
  },on);
  for(const width of [1440,560]){
   await page.setViewportSize({width,height:1000});await maximize(true);
   await frame.waitForFunction(()=>document.documentElement.hasAttribute('data-wb-max'));
   await frame.waitForFunction(()=>document.querySelector('.wsv-canvas-shell').getBoundingClientRect().height>700);
   const dims=await frame.evaluate(()=>{
    const shell=document.querySelector('.wsv-canvas-shell').getBoundingClientRect(),rail=document.querySelector('.wsv-beat-rail').getBoundingClientRect();
    return {shell:shell.height,bottom:rail.bottom,viewport:innerHeight,rail:rail.height};
   });
   assert(dims.shell>700 && dims.rail>100 && dims.bottom<=dims.viewport+1,JSON.stringify(dims));
  }
  await maximize(false);
  await frame.waitForFunction(()=>Math.abs(document.querySelector('.wsv-canvas-shell').getBoundingClientRect().height-460)<2);
  await iframe.evaluate((n,srcdoc)=>{n.srcdoc=srcdoc;},makeDoc('<ws:view><v:article title="Art"><v:beat num="01" title="B"><v:lead>Lead</v:lead><v:mermaid height="340" title="Flow">flowchart LR\nA[Start] --> B[End]\n</v:mermaid></v:beat></v:article></ws:view>'));
  await frame.locator('.wsv-mmd-svg svg').waitFor();
  await maximize(true);
  await frame.waitForFunction(()=>document.documentElement.hasAttribute('data-wb-max'));
  const artMax=await frame.evaluate(()=>{
   const m=document.querySelector('.wsv-canvas-main').getBoundingClientRect(),v=document.querySelector('.wsv-cam-viewport').getBoundingClientRect(),s=document.querySelector('.wsv-mmd-svg svg').getBoundingClientRect();
   return {mw:m.width,mh:m.height,vw:v.width,vh:v.height,sw:s.width,sh:s.height};
  });
  assert(artMax.mw>400 && artMax.mh>=338 && artMax.vw>400 && artMax.sw>50 && artMax.sh>20,JSON.stringify(artMax));
  await maximize(false);
  await iframe.evaluate((n,srcdoc)=>{n.srcdoc=srcdoc;},makeDoc('<ws:view><v:mermaid>sequenceDiagram\nA->>B: bad; text\n</v:mermaid></ws:view>'));
  await page.waitForFunction(()=>window.errors.length>0);
  assert((await page.evaluate(()=>window.errors[0])).length<=240);
 } finally {if(browser)await browser.close();await new Promise(resolve=>server.close(resolve));}
});
