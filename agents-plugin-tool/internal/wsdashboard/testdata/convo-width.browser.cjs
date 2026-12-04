const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const read = n => readAssetSource('wsdashboard', n);
const html = `<!doctype html><html><head><style>${read('dashboard.css')}</style>
<style>.dbody{display:block;width:calc(100vw - var(--railw,280px) - 32px)}.dgrid.live{width:100%;max-width:1300px;height:600px}</style></head>
<body class="dash live"><div class="dbody"><main class="dgrid live" data-layout="split">
<div class="convo"></div><div class="bcol" id="bcol"><div id="board"></div></div></main></div>
<script>function wsT(k){return k}</script><script>${read('gallery.js')}</script><script>${read('cards.js')}</script>
<script>
localStorage.setItem('ws.dashboard.convow','4000');
window.mount = key => WsCards.mount(document.getElementById('board'), {
key, split:document.querySelector('.dgrid'),host:document.querySelector('.dbody'),
load:k=>localStorage.getItem(k), save:(k,v)=>v===null?localStorage.removeItem(k):localStorage.setItem(k,v),
mode:()=>({width:innerWidth,tabs:false}),layout:s=>{window.column=s.column}
});
mount('session-a');
window.sample=()=>({w:parseFloat(getComputedStyle(document.querySelector('.dgrid')).gridTemplateColumns),
applied:parseFloat(document.documentElement.style.getPropertyValue('--convow')),column:window.column});
</script></body></html>`;
const server = http.createServer((req,res)=>res.end(html));
(async()=>{
 await new Promise(r=>server.listen(0,'127.0.0.1',r));
 const browser=await chromium.launch({headless:true});
 try {
 const page=await browser.newPage({viewport:{width:2000,height:900}});
 await page.goto('http://127.0.0.1:'+server.address().port);
 const frames=()=>page.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))));
 await frames();
 let s=await page.evaluate(()=>sample());
 assert.equal(s.column,false); assert(s.w>600 && s.w<1000); assert(Math.abs(s.w-s.applied)<1);
 console.log('PASS oversized global width clamps to live three-column grid');
 const box=await page.locator('.dcv-edge').boundingBox();
 assert(box);
 const x=box.x+box.width/2,y=box.y+box.height/2;
 await page.mouse.move(x,y); await page.mouse.down();
 const initial=s.w;
 for(let dx=-5;dx>=-100;dx-=5){
 await page.mouse.move(x+dx,y); await frames();
 s=await page.evaluate(()=>sample());
 assert(Math.abs(s.w-(initial+dx))<1,JSON.stringify({dx,s,initial}));
 assert(Math.abs(s.w-s.applied)<1);
 }
 await page.mouse.up();
 console.log('PASS splitter follows every pointer step without a jump');
 await page.setViewportSize({width:1400,height:900});
 for(const rail of [360,220,0,280,360,0]){
 await page.evaluate(rail=>{
 document.documentElement.style.setProperty('--railw',rail+'px');
 // Match the live shell reserve read by gallery eligibility.
 document.documentElement.style.setProperty('--rail-w',rail+'px');
 document.documentElement.setAttribute('data-rail-collapsed',rail===0?'true':'false');
 for(let i=0;i<20;i++) WsCards.relayout();
 },rail);
 await frames();
 s=await page.evaluate(()=>sample());assert.equal(s.column,false);assert(Math.abs(s.w-s.applied)<1);
 }
 await page.setViewportSize({width:2000,height:900}); await frames();
 console.log('PASS rail resize and repeated relayout retain three columns');
 const before=await page.evaluate(()=>sample().w);
 await page.evaluate(()=>{
 localStorage.setItem('session-b',JSON.stringify({cards:[],topics:[],cw:350}));
 WsCards.unmount();mount('session-b');
 });
 await frames();s=await page.evaluate(()=>sample());
 assert(Math.abs(s.w-before)<1,JSON.stringify({before,s}));
 console.log('PASS session switch keeps global width over legacy session width');
 }finally{await browser.close();server.close();}
})().catch(e=>{console.error(e);server.close();process.exitCode=1});
