#!/usr/bin/env node
'use strict';
// Live post-navigation bounce acceptance: once a navigation lands, lazy
// <ws:view> heights, SSE morphs and card growth never pull the viewport back
// to the place it left, and never oscillate it.
const assert=require('node:assert/strict');
const {test}=require('node:test');
const {open,frames,settled,integrity}=require('./board-scroll-update-boundary-fixture.cjs');

async function board(viewport,run,opts={}) {
  const fixture=await open(viewport,30,opts);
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
    (function tick(){if(window.__samples!==s)return;const current=selector==='@center'?n:document.querySelector(selector);if(current)s.push({at:current.getBoundingClientRect().top,top:col.scrollTop});requestAnimationFrame(tick);})();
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

// Real pill/navigation and frame mount/height lifecycle; frames remain silent
// until commanded. The ordinary fixture's adapters are unchanged.
const navBoard=(viewport,run,opts={})=>board(viewport,run,{navigation:true,...opts});
async function prepare(page,count=1) {
  await page.evaluate(count=>{
    WsBoardAnchor.select(document.getElementById('topic-12'),{smooth:false,alignTop:true});
    for(let i=0;i<count;i++)__fixture.frame('#topic-12','nav:'+i,'doc').id='nav-'+i;
    document.getElementById('read-12').setAttribute('data-panel','');
    document.getElementById('after-12').style.height='1000px';
    __fixture.pill('read-12');
  },count);
  await page.waitForFunction(count=>Array.from({length:count},(_,i)=>document.getElementById('nav-'+i)).every(f=>f.tagName!=='IFRAME'||f.dataset.ready==='1'),count);
}
async function clickItem(page) {
  await page.locator('.oq-seg').click();
  await settled(page);
  return at(page,'#read-12');
}
async function heightBatch(page,id,height,landed,why) {
  await watch(page,'#read-12');
  await grow(page,id,height);
  await page.waitForFunction(({id,height})=>document.getElementById(id).style.height===height+'px',{id,height});
  await steady(page,landed,why,12);
}
const destination=page=>page.evaluate(()=>__fixture.destination());
const landing=page=>page.evaluate(()=>__fixture.landing());

for(const viewport of [{width:390,height:844},{width:1440,height:900}]) {
  const label=viewport.width+'x'+viewport.height;
  test(label+' scenario 1: instant unresolved pill, capped silent frames, staggered heights and remount',()=>navBoard(viewport,async page=>{
    await prepare(page,16);
    await page.evaluate(()=>__fixture.reclaimFrames());
    assert.ok(await page.locator('#topic-12 div.doc-frame').count()>0,'initial frame soft cap parks frames');
    const landed=await clickItem(page);
    // Assert geometry before inspection APIs so the baseline run fails on
    // visible drift, rather than merely lacking destination()/landing().
    const ids=await page.locator('#topic-12 iframe.doc-frame').evaluateAll(fs=>fs.map(f=>f.id));
    await heightBatch(page,ids[0],140,landed,label+' first height batch');
    await page.evaluate(id=>__fixture.remount(id),ids[1]);
    await page.waitForFunction(id=>document.getElementById(id).dataset.ready==='1',ids[1]);
    await heightBatch(page,ids[1],260,landed,label+' remounted generation height');
    for(const id of ids.slice(2,4))await heightBatch(page,id,180,landed,label+' staggered '+id);
    // A later embedded view between the item and the center-line reference
    // distinguishes destination ownership from recapturing the center anchor.
    await page.evaluate(()=>{
      const f=__fixture.frame('#topic-12','nav:below','doc');f.id='nav-below';
      document.getElementById('read-12').after(f);
    });
    await page.waitForFunction(()=>document.getElementById('nav-below').dataset.ready==='1');
    await heightBatch(page,'nav-below',300,landed,label+' below-item frame expansion');
    assert.equal((await destination(page)).targetId,'read-12','real pill lands on item');
    assert.ok((await landing(page)).pending>0,'remaining silent frames hold landing protection');
  }));

  test(label+' scenario 2: stub hydration and whole-section replacement resolve the clicked item',()=>navBoard(viewport,async page=>{
    await prepare(page);
    const landed=await clickItem(page);
    // Moving the item inside its card distinguishes its identity from card top
    // and the different paragraph on the viewport center line.
    await watch(page,'#read-12');
    assert.equal(await page.evaluate(()=>__fixture.replace(12,620,true)),false,'old section detached');
    await steady(page,landed,label+' stub hydration preserves exact item',16);
    await watch(page,'#read-12');
    await page.evaluate(()=>__fixture.replace(12,980,false));
    await steady(page,landed,label+' replacement resolves item id',16);
    await page.evaluate(()=>document.getElementById('read-12').removeAttribute('id'));
    await watch(page,'#topic-12 [data-entry="e12"]',['#topic-12 .spacer','1100px']);
    await steady(page,landed,label+' replacement resolves item selector',16,3);
  }));

  test(label+' scenario 3: soft caps preserve landing records; error and unmount retire generations',()=>navBoard(viewport,async page=>{
    await prepare(page);
    await page.evaluate(()=>{
      document.getElementById('read-12').removeAttribute('data-panel');
      __fixture.frame('#topic-11','nav:neighbor','doc').id='nav-neighbor';
    });
    await page.waitForFunction(()=>document.getElementById('nav-neighbor').dataset.ready==='1');
    await clickItem(page);
    // Add mounts while the original silent generation holds the landing guard,
    // before any cap task can run; their generations join that guard.
    await page.evaluate(()=>{for(let i=1;i<16;i++)__fixture.frame('#topic-12','nav:'+i,'doc').id='nav-'+i;});
    await page.waitForFunction(()=>Array.from(document.querySelectorAll('#topic-12 iframe.doc-frame')).every(f=>f.dataset.ready==='1'));
    const before=await landing(page);
    assert.equal(before.pending,17,'all mounted generations are pending');
    assert.ok(before.keys.includes('t:topic-11'),'partly visible neighbor joins landing region');
    const pressure=await page.evaluate(()=>{
      __fixture.landing().keys.forEach(k=>document.querySelector('[data-topic="'+k.slice(2)+'"]').removeAttribute('data-active'));
      const fs=Array.from(document.querySelectorAll('#topic-12 iframe.doc-frame, #topic-11 iframe.doc-frame'));
      const caps={before:__fixture.capSize(),after:__fixture.reclaimFrames(),survived:fs.every(f=>f.isConnected)};
      const records=__fixture.reclaimRecords();
      return {caps,records};
    });
    assert.equal(pressure.caps.before,17,'sixteen target frames plus the neighbor exceed the soft cap');
    assert.equal(pressure.caps.after,17,'all protected mounts remain registered');
    assert.equal(pressure.caps.survived,true,'landing frames survive stale-negative IO reclaim');
    const {idle,evicted,retained}=pressure.records;
    assert.equal(pressure.records.before,30,'pressure exceeds virtual cap');
    assert.ok(idle.length>20,'idle bodies alone exceed the virtual cap');
    assert.deepEqual(evicted,idle.slice(0,-20),'oldest eligible bodies evicted to stubs');
    assert.equal(retained.length+evicted.length,30,'only eligible bodies reclaimed');
    assert.ok(idle.filter(k=>retained.includes(k)).length<=20,'at most 20 idle bodies retained');
    assert.ok(before.keys.every(k=>retained.includes(k.slice(2))),'every landing-region record retained');
    const ids=await page.locator('#topic-12 iframe.doc-frame').evaluateAll(fs=>fs.map(f=>f.id));
    await page.evaluate(id=>document.getElementById(id).dispatchEvent(new Event('error')),ids[0]);
    assert.equal((await landing(page)).pending,before.pending-1,'error retires mount generation');
    await page.evaluate(id=>__fixture.unmount(id),ids[1]);
    assert.equal((await landing(page)).pending,before.pending-2,'unmount retires generation');
    await page.evaluate(ids=>ids.forEach(id=>document.getElementById(id).dispatchEvent(new Event('error'))),ids.slice(2));
    assert.equal((await landing(page)).pending,1,'only visible neighbor generation remains');
    await page.evaluate(()=>document.getElementById('nav-neighbor').dispatchEvent(new Event('error')));
    assert.equal(await landing(page),null,'all generations retired; guard drains');
  }));

  test(label+' scenario 4: secondary resize after height commit and guard retirement stays pinned',()=>navBoard(viewport,async page=>{
    await prepare(page);
    const landed=await clickItem(page);
    await heightBatch(page,'nav-0',200,landed,label+' initial commit');
    await page.waitForFunction(()=>__fixture.landing()===null);
    assert.equal((await destination(page)).targetId,'read-12');
    await heightBatch(page,'nav-0',430,landed,label+' late secondary height after guard retired');
    await watch(page,'#read-12',['#topic-12 .spacer','740px']);
    await steady(page,landed,label+' late font/image layout after guard retired',16,3);
  }));

  test(label+' scenario 5: filtered gestures retain ownership; accepted inputs, iframe wheel and new navigation cancel',()=>navBoard(viewport,async page=>{
    await prepare(page);
    await clickItem(page);
    await page.evaluate(()=>{
      const col=document.getElementById('bcol');
      col.dispatchEvent(new WheelEvent('wheel',{deltaY:20,ctrlKey:true,bubbles:true}));
      col.dispatchEvent(new WheelEvent('wheel',{deltaY:0,deltaX:20,bubbles:true}));
      const input=document.createElement('input');col.appendChild(input);
      input.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowDown',bubbles:true}));input.remove();
    });
    assert.equal((await destination(page)).targetId,'read-12','filtered input retains ownership');
    for(const kind of ['wheel','pointerdown','keydown']) {
      await page.evaluate(kind=>{
        const col=document.getElementById('bcol');col.tabIndex=0;col.focus();
        col.dispatchEvent(kind==='wheel'?new WheelEvent(kind,{deltaY:30,bubbles:true}):kind==='pointerdown'?new PointerEvent(kind,{button:0,bubbles:true}):new KeyboardEvent(kind,{key:'ArrowDown',bubbles:true}));
      },kind);
      assert.equal(await destination(page),null,kind+' cancels ownership');
      assert.equal(await landing(page),null,kind+' releases silent frame guard');
      await page.evaluate(()=>{window.dispatchEvent(new PointerEvent('pointerup'));window.dispatchEvent(new KeyboardEvent('keyup',{key:'ArrowDown'}));});
      await frames(page,4);
      assert.ok(await page.evaluate(()=>!!__fixture.capture()),'center reading anchor available');
      await page.evaluate(()=>window.wbHistory.navigate(document.getElementById('read-12'),{behavior:'instant'}));
    }
    await page.evaluate(()=>document.getElementById('nav-0').contentWindow.postMessage({wheel:true},'*'));
    await page.waitForFunction(()=>__fixture.destination()===null);
    await page.evaluate(()=>window.wbHistory.navigate(document.getElementById('read-12'),{behavior:'instant'}));
    await page.evaluate(()=>window.wbHistory.navigate(document.getElementById('read-13'),{behavior:'instant'}));
    assert.equal((await destination(page)).key,'t:topic-13');
    assert.equal((await destination(page)).targetId,'read-13','second navigation supersedes target');
  }));

  test(label+' scenario 6: never-measured frame protection ends with input or superseding navigation',()=>navBoard(viewport,async page=>{
    await prepare(page);
    await clickItem(page);
    assert.ok((await landing(page)).pending>0,'frame never sent height');
    await page.evaluate(()=>document.getElementById('bcol').dispatchEvent(new WheelEvent('wheel',{deltaY:20,bubbles:true})));
    assert.equal(await landing(page),null);
    await page.evaluate(()=>window.wbHistory.navigate(document.getElementById('read-12'),{behavior:'instant'}));
    assert.ok((await landing(page)).pending>0,'same silent frame protected by next navigation');
    await page.evaluate(()=>{WsBoardAnchor.select(document.getElementById('topic-20'),{smooth:false});window.wbHistory.navigate(document.getElementById('read-20'),{behavior:'instant'});});
    assert.equal(await landing(page),null,'superseding measured region releases old pending generation');
    assert.equal((await destination(page)).targetId,'read-20');
  }));

  test(label+' scenario 7: smooth deadman hands off to the sticky destination',()=>navBoard(viewport,async page=>{
    await prepare(page);
    await settled(page); // Drain selection scroll echoes before arming the frozen glide.
    // Freeze only native smooth writes to guarantee armDeadman is exercised.
    // Invoke the captured 2000ms callback instead of measuring scheduler speed.
    await page.evaluate(()=>{
      const col=document.getElementById('bcol'),native=col.scrollTo.bind(col);
      col.scrollTo=o=>{if(o.behavior!=='smooth')native(o);};
      const n=document.getElementById('read-12'),off=n.getBoundingClientRect().top-col.getBoundingClientRect().top;
      WsBoardAnchor.land(n,col.scrollTop+off-120,true,off);
    });
    assert.equal(await page.evaluate(()=>WsBoardScroll.state()),'JUMPING');
    await page.waitForFunction(()=>typeof window.__fireDeadman==='function');
    await page.evaluate(()=>window.__fireDeadman());
    await page.waitForFunction(()=>window.__deadmanFired&&WsBoardScroll.state()!=='JUMPING');
    await frames(page,8);
    assert.equal((await destination(page)).targetId,'read-12','deadman retains destination identity');
    const landed=await at(page,'#read-12');
    await heightBatch(page,'nav-0',340,landed,label+' deadman destination after resize');
  },{deadman:true}));
}
