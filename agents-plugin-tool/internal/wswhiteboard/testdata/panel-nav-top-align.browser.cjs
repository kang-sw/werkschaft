const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const fs=require('node:fs');
const assert=require('node:assert/strict');
(async()=>{
 const browser=await chromium.launch({headless:true});
 try {
 const page=await browser.newPage({viewport:{width:1000,height:800}});
 await page.setContent(`<style>body{margin:0}.wrap{height:600px;overflow:auto}.tophead{position:sticky;top:0;height:50px}.spacer{height:1000px}article,.entry-panel,[data-panel],#item-1{height:100px;margin:0}.entry-panel-head{height:30px}</style><div class="wrap"><section class="topic"><header class="tophead">Topic</header><div class="spacer"></div><article class="wb-entry panel" id="article">panel</article><div class="entry-panel" id="panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true">panel</button><div class="entry-body">body</div></div><div data-panel id="data">panel</div><div id="explicit">explicit</div><div id="item-1">question</div><div class="spacer"></div></section></div>`);
 await page.addScriptTag({content:JSON.parse(fs.readFileSync(process.argv[2],'utf8'))});
 for(const id of ['article','panel','data','explicit','item-1']) {
 await page.evaluate(id=>navigate(document.getElementById(id),{alignTop:id==='explicit'}),id);
 await page.waitForFunction(()=>!kit.keeping(document.querySelector('.wrap')));
 const m=await page.evaluate(id=>{const n=document.getElementById(id),s=document.querySelector('.wrap');return {top:n.getBoundingClientRect().top,base:s.getBoundingClientRect().top,height:n.getBoundingClientRect().height};},id);
 const expected=id==='item-1'?50+(550-m.height)/2:50;
 assert(Math.abs(m.top-m.base-expected)<1,id+': '+JSON.stringify(m));
 }
 console.log('5 Chromium navigation cases PASS');
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exit(1)});
