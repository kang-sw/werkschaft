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

test('maximized mixed panel keeps non-canvas views at natural height and floors a mixed-in canvas',
 {skip:!process.env.WS_PLAYWRIGHT_MODULE},async(t)=>{
 const generated=path.join(__dirname,'../../wsdashboard/assets/generated');
 let view,chart;
 try {
  view=fs.readFileSync(path.join(generated,'ws-view-classic.mjs'));
  chart=fs.readFileSync(path.join(generated,'ws-view-vega-lite-classic.mjs'));
 } catch(err) {
  if(err.code!=='ENOENT') throw err;
  if(process.env.WS_REQUIRE_FRONTEND_BUILD==='1') assert.fail('ws-view bundles not built; frontend build has not run');
  t.skip('ws-view bundles not built; frontend build has not run');
  return;
 }
 const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
 const assets=path.join(__dirname,'../assets');
 const pageCSS=readAssetSource('wswhiteboard','page.css');
 const files={
  '/view.js':view,
  '/chart.js':chart,
  '/init.js':fs.readFileSync(path.join(assets,'mermaid-init.js')),
  '/layout-phase.js':fs.readFileSync(path.join(assets,'layout-phase.js')),
  '/frame.js':fs.readFileSync(path.join(assets,'doc-frame.js')),
  // Mirrors the frame stylesheet order: page assembly, frameCSS, then the view assembly.
  '/frame.css':Buffer.from(pageCSS+'\nhtml, body { background: transparent; overflow: hidden; }','utf8'),
  '/view.css':Buffer.from(readAssetSource('wswhiteboard','ws-view.css')+'\n'+readAssetSource('wswhiteboard','page-code.css'),'utf8'),
  '/mermaid.js':fs.readFileSync(path.join(assets,'mermaid/mermaid.min.js')),
  '/host.css':Buffer.from(pageCSS+'\n'+readAssetSource('wsdashboard','dashboard-board.css'),'utf8')
 };
 const server=http.createServer((req,res)=>{
  if(files[req.url]) {res.setHeader('Content-Type',req.url.endsWith('.css')?'text/css':'text/javascript');res.end(files[req.url]);}
  else {res.setHeader('Content-Type','text/html');res.end('<!doctype html><link rel="stylesheet" href="/host.css"><body>');}
 });
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 const base='http://127.0.0.1:'+server.address().port;
 let browser;
 try {
  browser=await chromium.launch({headless:true});
  const page=await browser.newPage({viewport:{width:1440,height:900}});
  applyDefaultTimeouts(page);
  await page.goto(base);
  const script=source=>'<script type="text/ws-view" data-wsv-escape="~LT~">'+source.replace(/</g,'~LT~')+'</script>';
  const prose=Array.from({length:6},(_,i)=>'<h2>Section '+i+'</h2><p>'+'Long paragraph of review prose. '.repeat(40)+'</p><table><thead><tr><th>Key</th><th>Value</th></tr></thead><tbody>'+'<tr><td>row</td><td>cell</td></tr>'.repeat(5)+'</tbody></table>').join('');
  const kpis=['One','Two','Three','Four'].map(n=>'<v:card title="'+n+'">'+n+' body</v:card>').join('');
  const lead='<ws:view><v:grid cols="4">'+kpis+'</v:grid><v:chart>{"data":{"values":[{"a":"A","b":28},{"a":"B","b":55},{"a":"C","b":43}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative"}}}</v:chart></ws:view>';
  const tail='<ws:view><v:deep summary="Trailing detail">Hidden detail body</v:deep></ws:view>';
  const canvasLead='<ws:view><v:mermaid height="460">flowchart LR\nA[Start] --> B[End]\n</v:mermaid></ws:view>';
  const open=async(body,ready)=>{
   const srcdoc='<!doctype html><html><head><meta name="wb-doc-key" content="entry:e1"><link rel="stylesheet" href="'+base+'/frame.css"><link rel="stylesheet" href="'+base+'/view.css"></head><body class="doc-frame"><div class="doc-body md">'+body+'</div><script>function wbWatchChanges() {}</script><script src="'+base+'/mermaid.js"></script><script src="'+base+'/layout-phase.js"></script><script src="'+base+'/frame.js"></script><script src="'+base+'/init.js"></script><script src="'+base+'/chart.js"></script><script src="'+base+'/view.js"></script></body></html>';
   await page.evaluate(srcdoc=>{
    document.body.replaceChildren();
    const panel=document.createElement('div');panel.className='entry-panel';panel.setAttribute('data-open','');panel.innerHTML='<button type="button" class="entry-panel-head" aria-expanded="true"><span class="entry-recap">Panel</span></button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="doc-body entry-body framed"></div>';
    const f=document.createElement('iframe');f.className='doc-frame';f.setAttribute('sandbox','allow-scripts');f.dataset.docKey='entry:e1';f.srcdoc=srcdoc;
    panel.querySelector('.doc-body').append(f);document.body.append(panel);
    addEventListener('message',e=>{
     if(e.source===f.contentWindow && e.data?.wbDoc==='height' && !panel.hasAttribute('data-max')) f.style.height=e.data.height+'px';
    });
   },srcdoc);
   const frame=await(await page.locator('iframe').elementHandle()).contentFrame();
   await frame.locator(ready).first().waitFor();
   return frame;
  };
  const maximize=async(frame,on)=>{
   await page.evaluate(on=>{
    document.querySelector('div.entry-panel').toggleAttribute('data-max',on);
    document.querySelector('iframe').contentWindow.postMessage({wbDoc:'size',docKey:'entry:e1',maximized:on},'*');
   },on);
   await frame.waitForFunction(on=>document.documentElement.hasAttribute('data-wb-max')===on,on);
  };
  // Geometry of the first view mount, its painted descendants and the block that follows it.
  const measure=async frame=>{
   const geometry=await frame.evaluate(()=>{
    const r=n=>{const b=n.getBoundingClientRect();return {top:Math.round(b.top),bottom:Math.round(b.bottom),height:Math.round(b.height)};};
    const doc=document.querySelector('.doc-body'),mount=doc.querySelector('.wsv-mount');
    const painted=Math.max(...[...mount.querySelectorAll('.wsv-card,.wsv-chart-shell,.wsv-canvas-shell')].map(n=>n.getBoundingClientRect().bottom));
    const next=doc.querySelector('h2');
    const mounts=[...doc.querySelectorAll('.wsv-mount')],last=mounts[mounts.length-1];
    return {viewport:innerHeight,clientHeight:doc.clientHeight,scrollHeight:doc.scrollHeight,
     mount:r(mount),view:r(mount.firstElementChild),paintedBottom:Math.round(painted),heading:next&&r(next),last:r(last),
     shell:mount.querySelector('.wsv-canvas-shell')&&r(mount.querySelector('.wsv-canvas-shell'))};
   });
   geometry.iframe=await page.locator('iframe').evaluate(n=>Math.round(n.getBoundingClientRect().height));
   return geometry;
  };
  const noOverlap=g=>g.paintedBottom<=g.heading.top && g.mount.bottom<=g.heading.top && g.view.bottom<=g.heading.top;

  let frame=await open(script(lead)+prose+script(tail),'.wsv-chart-shell svg, .wsv-chart-shell canvas');
  const inline=await measure(frame);
  await maximize(frame,true);
  await frame.waitForFunction(()=>document.querySelector('.doc-body').clientHeight<=innerHeight);
  const max=await measure(frame);
  t.diagnostic('mixed inline '+JSON.stringify(inline));
  t.diagnostic('mixed maximized '+JSON.stringify(max));
  assert(noOverlap(max),'maximized overlap '+JSON.stringify(max));
  assert(max.scrollHeight>max.clientHeight && max.clientHeight<=max.viewport,JSON.stringify(max));
  const end=await frame.evaluate(()=>{
   const doc=document.querySelector('.doc-body');doc.scrollTop=doc.scrollHeight;
   const mounts=doc.querySelectorAll('.wsv-mount'),last=mounts[mounts.length-1],tables=doc.querySelectorAll('table');
   return {deepTop:last.getBoundingClientRect().top,deepBottom:last.getBoundingClientRect().bottom,deepHeight:last.getBoundingClientRect().height,tableBottom:tables[tables.length-1].getBoundingClientRect().bottom,viewport:innerHeight};
  });
  t.diagnostic('mixed scrolled to end '+JSON.stringify(end));
  assert(end.deepHeight>10 && end.tableBottom<=end.deepTop+1 && end.deepBottom<=end.viewport+1,JSON.stringify(end));
  await maximize(frame,false);
  await frame.waitForFunction(height=>Math.abs(document.querySelector('.wsv-mount').getBoundingClientRect().height-height)<2,inline.mount.height);
  const restored=await measure(frame);
  t.diagnostic('mixed restored '+JSON.stringify(restored));
  assert(noOverlap(restored),JSON.stringify(restored));

  frame=await open(script(canvasLead)+prose,'.wsv-mmd-svg svg');
  await maximize(frame,true);
  const canvas=await measure(frame);
  t.diagnostic('mixed canvas maximized '+JSON.stringify(canvas));
  assert(canvas.shell.height>=300 && noOverlap(canvas),'mixed canvas '+JSON.stringify(canvas));
  await maximize(frame,false);

  // A lone canvas authored taller than a short frame still fits inside it, tab bar included.
  await page.setViewportSize({width:1280,height:720});
  frame=await open(script('<ws:view state="tab=flow"><v:tabs state="tab"><v:tab value="flow" label="Flow"><v:mermaid height="700">flowchart LR\nA[Start] --> B[End]\n</v:mermaid></v:tab></v:tabs></ws:view>'),'.wsv-mmd-svg svg');
  await maximize(frame,true);
  const tall=await measure(frame);
  t.diagnostic('tall standalone canvas maximized '+JSON.stringify(tall));
  assert(tall.shell.height>=300 && tall.shell.bottom<=tall.viewport && tall.scrollHeight<=tall.clientHeight,'tall canvas '+JSON.stringify(tall));
  await maximize(frame,false);

  // On a short landscape frame a lone canvas shrinks below the mixed-document floor.
  await page.setViewportSize({width:844,height:390});
  await maximize(frame,true);
  const landscape=await measure(frame);
  t.diagnostic('landscape lone canvas maximized '+JSON.stringify(landscape));
  assert(landscape.shell.height>0 && landscape.shell.bottom<=landscape.viewport && landscape.scrollHeight<=landscape.clientHeight,'landscape canvas '+JSON.stringify(landscape));
  await maximize(frame,false);
  frame=await open(script(canvasLead)+prose,'.wsv-mmd-svg svg');
  await maximize(frame,true);
  const short=await measure(frame);
  t.diagnostic('landscape mixed canvas maximized '+JSON.stringify(short));
  assert(short.shell.height>=300 && noOverlap(short),'landscape mixed canvas '+JSON.stringify(short));
  await maximize(frame,false);

  // Inside v:row the canvas shares the row width; its height basis must not become a width.
  await page.setViewportSize({width:560,height:900});
  frame=await open(script('<ws:view><v:row><v:card title="Side">Side note</v:card><v:mermaid height="700">flowchart LR\nA[Start] --> B[End]\n</v:mermaid></v:row></ws:view>'),'.wsv-card');
  await maximize(frame,true);
  await frame.locator('.wsv-mmd-svg svg').waitFor();
  const row=await frame.evaluate(()=>{
   const box=s=>document.querySelector(s).getBoundingClientRect(),card=box('.wsv-card'),shell=box('.wsv-canvas-shell'),row=box('.wsv-row');
   return {cardTop:card.top,cardBottom:card.bottom,cardRight:card.right,shellTop:shell.top,shellBottom:shell.bottom,shellLeft:shell.left,shellRight:shell.right,rowRight:row.right};
  });
  t.diagnostic('row canvas maximized '+JSON.stringify(row));
  assert(row.shellLeft>=row.cardRight && row.shellTop<row.cardBottom && row.shellRight<=row.rowRight+1,'row canvas '+JSON.stringify(row));
 } finally {if(browser)await browser.close();await new Promise(resolve=>server.close(resolve));}
});
