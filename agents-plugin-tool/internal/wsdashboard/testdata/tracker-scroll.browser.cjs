'use strict';
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const dir=path.resolve(__dirname,'../assets');
function fn(file,name) {
 const s=fs.readFileSync(path.join(dir,file),'utf8'),a=s.indexOf('  function '+name+'(');
 assert(a>=0,name); return s.slice(a,s.indexOf('\n  }',a)+5);
}
const source=[
 ['tracker-mount.js',['trackerScroll','trackerScrollRead','trackerSurfaceOpen','trackerActivity','installTrackerLeases']],
 ['tracker-search.js',['placeMoreOnScroll','placeShownMore','hideTip']],
 ['tracker-menu.js',['openerMoved','closeMenu']],
 ['tracker-forms.js',['mentionScroll','mentionClose','mentionToken']],
 ['tracker-writes.js',['insHide']]
].flatMap(([f,ns])=>ns.map(n=>fn(f,n))).join('\n');
(async()=>{
 const browser=await chromium.launch({headless:true,args:['--no-sandbox']});
 try {
 const page=await browser.newPage({viewport:{width:800,height:600}});
 await page.setContent('<style>#scroll{height:300px;overflow:auto}.spacer{height:1200px}.irow{height:30px;width:400px}.ir-more{position:fixed;height:100px;width:366px}#tkmenu{position:fixed;left:10px;top:10px}</style><div id="tkclip" class="tk"><div id="scroll"><div class="irow sel"><div class="ir-more"></div></div><div class="spacer"></div></div></div><div id="tkmenu"></div><div id="tkcap"></div><div id="tktip" hidden></div>');
 const phaseErrors=[];
 page.on('pageerror',error=>phaseErrors.push(error.message));
 await page.addScriptTag({content:"window.wsLayoutPhaseAssert='throw';\n"+fs.readFileSync(path.resolve(dir,'../../wswhiteboard/assets/layout-phase.js'),'utf8')});
 // Negative control: the same installed instrumentation must catch a real DOM read.
 const phaseError=new Promise(resolve=>page.once('pageerror',resolve));
 await page.evaluate(()=>{
   wsLayoutScheduler.writePhase(()=>document.body.getBoundingClientRect());
   wsLayoutScheduler.flush();
 });
 assert.equal(await page.evaluate(()=>wsLayoutScheduler.violations.length),1);
 assert.match((await phaseError).message,/Layout phase violation/);
 await page.evaluate(()=>wsLayoutScheduler.violations.length=0);
 phaseErrors.length=0;
 await page.addScriptTag({content:fs.readFileSync(path.resolve(dir,'../../wswhiteboard/assets/activity-lease.js'),'utf8')});
 await page.addScriptTag({content:`
 var ui={},MP=null,MN=null,HV=null,tipFor=null,trackerScrollTargets=new Set(),queries=0;
 var trackerScrollLease=null,trackerDrawerLease=null,trackerWikiLease=null,WKF={slot:null},wkFramePlace=function(){};
 var $=function(id){return document.getElementById(id);};
 var labelPending=function(){return null;},rangePending=function(){return null;};
 var insPar=function(){};
 `+source+`
 var originalQuery=document.querySelectorAll;
 document.querySelectorAll=function(){queries++;return originalQuery.apply(this,arguments);};
 installTrackerLeases(null,[]);
 //# sourceURL=tracker-scroll-source.js
 `});
 const client=await page.context().newCDPSession(page),events=[];
 client.on('Tracing.dataCollected',x=>events.push(...x.value));
 await client.send('Tracing.start',{categories:'devtools.timeline,disabled-by-default-devtools.timeline.stack',transferMode:'ReportEvents'});
 // Closed state is completely idle, including native scroll events.
 await page.evaluate(async()=>{for(let i=1;i<=30;i++){document.getElementById('scroll').scrollTop=i*2;await new Promise(requestAnimationFrame);} });
 assert.equal(await page.evaluate(()=>queries),0);
 await page.evaluate(async()=>{
   ui.open='A';tipFor=document.getElementById('scroll');document.getElementById('tktip').hidden=false;trackerActivity();
   const row=document.querySelector('.irow'),preview=row.querySelector('.ir-more');
   function afterScroll(){return new Promise(resolve=>document.addEventListener('scroll',()=>requestAnimationFrame(resolve),{once:true,capture:true}));}
   for(let i=31;i<=60;i++){
     const done=afterScroll();
     document.getElementById('scroll').scrollTop=i*2;
     // A native scroll event runs before rAF; the scheduler flush joins that frame.
     await done;
     const r=row.getBoundingClientRect(),c=document.getElementById('tkclip').getBoundingClientRect(),h=preview.offsetHeight;
     const down=r.bottom-3+h<=Math.min(c.bottom,innerHeight)-4 || Math.min(c.bottom,innerHeight)-4-r.bottom>=r.top-(Math.max(c.top,0)+4);
     if(preview.style.top!==Math.round(down?r.bottom-3:r.top+3-h)+'px')throw Error('preview trails scroll');
   }
 });
 assert.equal(await page.evaluate(()=>document.getElementById('tktip').hidden),true);
 await page.evaluate(async()=>{
   const row=document.querySelector('.irow');
   MN={kind:'item',backEl:row,rect:row.getBoundingClientRect()};trackerActivity();
   document.getElementById('tkmenu').hidden=false;
   const stationary=new Promise(resolve=>document.addEventListener('scroll',()=>requestAnimationFrame(resolve),{once:true,capture:true}));
   document.getElementById('scroll').dispatchEvent(new Event('scroll'));
   await stationary;
   if(!MN)throw Error('stationary opener closed');
   const moved=new Promise(resolve=>document.addEventListener('scroll',()=>requestAnimationFrame(resolve),{once:true,capture:true}));
   document.getElementById('scroll').scrollTop+=20;
   await moved;
   if(MN || !document.getElementById('tkmenu').hidden)throw Error('moved opener did not close in frame');
 });
 const complete=new Promise(resolve=>client.once('Tracing.tracingComplete',resolve));
 await client.send('Tracing.end');await complete;
 const forced=events.filter(e=>e.name==='Layout'&&(e.args?.beginData?.stackTrace||[]).some(f=>(f.url||'').includes('tracker-scroll-source.js')));
 assert.equal(forced.length,0,'tracker forced layouts');
 assert.equal(await page.evaluate(()=>wsLayoutScheduler.violations.length),0);
 assert.deepEqual(phaseErrors,[]);
 console.log('PASS closed: 0 queries; open: same-frame preview and menu dismissal; 0 tracker forced layouts; 0 phase violations');
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
