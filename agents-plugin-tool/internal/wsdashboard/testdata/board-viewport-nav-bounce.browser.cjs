#!/usr/bin/env node
'use strict';
// Live post-navigation bounce acceptance: once a navigation lands, lazy
// <ws:view> heights, SSE morphs and card growth never pull the viewport back
// to the place it left, and never oscillate it.
const assert=require('node:assert/strict');
const {test}=require('node:test');
const {open,frames,settled,integrity}=require('./board-scroll-update-boundary-fixture.cjs');

async function board(viewport,run) {
  const fixture=await open(viewport);
  try {
    await run(fixture.page);
    await integrity(fixture.page);
    assert.deepEqual(fixture.errors,[],'page and ResizeObserver errors');
  } finally {await fixture.browser.close();}
}
// Records the target's viewport top and #bcol.scrollTop every animation frame;
// `edit` ([selector, height]) resizes a node in the same task, before the first sample.
// CENTER is the element on the band's 50% line, the one the viewport holds.
const CENTER='@center';
async function watch(page,selector,edit) {
  await page.evaluate(({selector,edit})=>{
    const n=selector==='@center'?window.__center:document.querySelector(selector),col=document.getElementById('bcol'),s=window.__samples=[];
    if(edit)document.querySelector(edit[0]).style.height=edit[1];
    (function tick(){if(window.__samples!==s)return;s.push({at:n.getBoundingClientRect().top,top:col.scrollTop});requestAnimationFrame(tick);})();
  },{selector,edit});
}
// Frames spanning the 1.5 s landing window, then the samples: zero drift and
// zero oscillation (no reversal of the outer scroll by more than 1 px).
// `lead` samples may precede the controller frame: a shift inside the anchored
// card is laid out before its observer reports it, and corrected one frame on
// (the in-task sample, the painted frame, and the sampler's rAF slot ahead of it).
async function steady(page,expected,why,n=100,lead=0) {
  await frames(page,n);
  const s=await page.evaluate(()=>{const s=window.__samples;window.__samples=null;return s;});
  const worst=s.slice(lead).reduce((m,x)=>Math.max(m,Math.abs(x.at-expected)),0);
  let reversals=0,dir=0;
  for(let i=1;i<s.length;i++){const d=s[i].top-s[i-1].top;if(Math.abs(d)<=1)continue;const sign=Math.sign(d);if(dir&&sign!==dir)reversals++;dir=sign;}
  assert.ok(worst<=1,why+': drift '+worst+' over '+s.length+' frames '+JSON.stringify(s.slice(0,40)));
  assert.equal(reversals,0,why+': scroll oscillation '+JSON.stringify(s.map(x=>x.top)));
}
const grow=(page,id,height)=>page.evaluate(({id,height})=>document.getElementById(id).contentWindow.postMessage({grow:height},'*'),{id,height});
const at=(page,selector)=>page.locator(selector).evaluate(n=>n.getBoundingClientRect().top);
const center=page=>page.evaluate(()=>{window.__center=__fixture.capture().chain[0].node;return window.__center.getBoundingClientRect().top;});

for(const viewport of [{width:390,height:844},{width:1440,height:900}]) {
  const label=viewport.width+'x'+viewport.height;
  test(label+' (a) topic glide A->B with a leaked keep, <ws:view> burst and SSE update stays on B',()=>board(viewport,async page=>{
    // Far cards are dehydrated: mount B's neighbourhood, add its frames, then leave for A.
    await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-8'),{smooth:false}));
    await settled(page);
    await page.evaluate(()=>{
      __fixture.frame('#topic-7','view:above-b','doc').id='view-above';
      __fixture.frame('#topic-8','view:b','doc').id='view-b';
      WsBoardAnchor.select(document.getElementById('topic-4'),{smooth:false});
    });
    await settled(page);
    // The pre-fix chat/wref navigation order: select, then an unfinished keep.
    await page.evaluate(()=>{const b=document.getElementById('topic-8');WsBoardAnchor.select(b,{smooth:true});window.wbHistory.keep(b);});
    await settled(page);
    // B landed; the element on its center line is what the reader sees.
    const landed=await center(page);
    await watch(page,CENTER);
    await grow(page,'view-above',420);await grow(page,'view-b',360);
    await page.waitForFunction(()=>document.getElementById('view-above').style.height==='420px'&&document.getElementById('view-b').style.height==='360px');
    await page.evaluate(()=>{
      const f=__fixture.html(),n=f.querySelector('#topic-5');n.setAttribute('data-th','sse-1');n.querySelector('.spacer').style.height='260px';
      __fixture.patch({hash:'sse-1',order:Array.from(f.querySelectorAll('section.topic')).map(n=>n.dataset.topic),topics:[{key:'topic-5',hash:'sse-1',html:n.outerHTML}]});
    });
    await steady(page,landed,label+' B after frame burst + SSE');
    assert.equal(await page.evaluate(()=>WsBoardScroll.keeping()),null,'no keep outlives the navigation');
  }));

  test(label+' (b) deep item centered in a tall topic stays centered through the landing window',()=>board(viewport,async page=>{
    await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-12'),{smooth:false}));
    await settled(page);
    await page.evaluate(()=>{
      document.querySelector('#topic-12 .spacer').style.height='1800px';
      __fixture.frame('#topic-11','view:above-item','doc').id='view-item';
      WsBoardAnchor.select(document.getElementById('topic-12'),{smooth:false,alignTop:true});
    });
    await settled(page);
    const goal=await page.evaluate(()=>{
      const n=document.getElementById('read-12'),col=document.getElementById('bcol'),r=n.getBoundingClientRect(),c=col.getBoundingClientRect();
      const off=r.top-c.top-col.clientTop,t=col.scrollTop+off-(col.clientHeight-r.height)/2;
      WsBoardAnchor.land(n,t,true,off);return {off,t,center:c.top+col.clientTop+(col.clientHeight-r.height)/2};
    });
    assert.ok(goal.off>goal.center+200,'the item starts well below center: '+JSON.stringify(goal));
    // A raw-offset glide: wait for its end.
    await page.waitForFunction(t=>Math.abs(document.getElementById('bcol').scrollTop-t)<=1,goal.t);
    await settled(page);
    const landed=await at(page,'#read-12');
    assert.ok(Math.abs(landed-goal.center)<=2,'landed centered '+landed+' vs '+goal.center);
    await watch(page,'#read-12');
    await grow(page,'view-item',380);
    await page.evaluate(()=>{document.querySelector('#topic-12 .after').style.height='700px';});
    await page.waitForFunction(()=>document.getElementById('view-item').style.height==='380px');
    await steady(page,landed,label+' centered item under the frame burst',20);
    await watch(page,'#read-12',['#topic-12 .spacer','1900px']);
    await steady(page,landed,label+' centered item',100,3);
    // Later growth still holds the landed item: only user input moves the line.
    await watch(page,'#read-12',['#topic-12 .spacer','2050px']);
    await steady(page,landed,label+' centered item after the pin window',30,3);
  }));

  test(label+' (d) item navigation, then topic navigation: updates never drag back to the item',()=>board(viewport,async page=>{
    await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-8'),{smooth:false}));
    await settled(page);
    await page.evaluate(()=>{
      __fixture.frame('#topic-8','view:topic','doc').id='view-topic';
      WsBoardAnchor.select(document.getElementById('topic-4'),{smooth:false});
    });
    await settled(page);
    // The question/item link: a centered glide to the item, plus a leaked keep token.
    const t=await page.evaluate(()=>{
      const n=document.getElementById('read-4'),col=document.getElementById('bcol'),r=n.getBoundingClientRect(),c=col.getBoundingClientRect();
      const off=r.top-c.top-col.clientTop,t=Math.max(0,col.scrollTop+off-(col.clientHeight-r.height)/2);
      WsBoardAnchor.land(n,t,true,off);window.wbHistory.keep(n);return t;
    });
    await page.waitForFunction(t=>Math.abs(document.getElementById('bcol').scrollTop-t)<=1,t);
    await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-8'),{smooth:true}));
    await settled(page);
    const landed=await center(page);
    await watch(page,CENTER);
    await grow(page,'view-topic',320);
    await page.evaluate(()=>{
      document.querySelector('#topic-7 .after').style.height='700px';
      const f=__fixture.html(),n=f.querySelector('#topic-5');n.setAttribute('data-th','sse-d');n.querySelector('.spacer').style.height='240px';
      __fixture.patch({hash:'sse-d',order:Array.from(f.querySelectorAll('section.topic')).map(n=>n.dataset.topic),topics:[{key:'topic-5',hash:'sse-d',html:n.outerHTML}]});
    });
    await steady(page,landed,label+' second navigation after item');
    assert.equal(await page.evaluate(()=>WsBoardScroll.keeping()),null,'no keep outlives the navigation');
  }));

  test(label+' (c) centered short target B keeps its top while the partly visible card above grows +400px',()=>board(viewport,async page=>{
    await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-9'),{smooth:true}));
    await settled(page);
    const above=await page.evaluate(()=>{const r=document.getElementById('topic-8').getBoundingClientRect(),c=document.getElementById('bcol').getBoundingClientRect();return {bottom:r.bottom-c.top,top:r.top-c.top};});
    assert.ok(above.bottom>0&&above.top<0,'card above B is partly visible '+JSON.stringify(above));
    const landed=await at(page,'#topic-9');
    await watch(page,'#topic-9');
    await page.evaluate(()=>{document.querySelector('#topic-8 .after').style.height='700px';});
    await steady(page,landed,label+' B under +400px growth above');
  }));
}
