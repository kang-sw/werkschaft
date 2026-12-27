#!/usr/bin/env node
'use strict';
const assert=require('node:assert/strict');
const {test}=require('node:test');
const {open,frames,landed,reading,position,top,wheel,settled,integrity,mermaid:renderMermaid}=require('./board-scroll-update-boundary-fixture.cjs');
const close=(actual,expected,why)=>assert.ok(Math.abs(actual-expected)<=1,why+': '+actual+' vs '+expected);

async function board(viewport,run) {
  const fixture=await open(viewport);
  try {
    const {page,browser}=fixture;
    const cols=await page.locator('#grid').evaluate(n=>getComputedStyle(n).gridTemplateColumns.split(' ').length);
    assert.equal(cols,viewport.width>1100?2:1,'actual production CSS columns');
    await run(page);
    await integrity(page);
    assert.deepEqual(fixture.errors,[],'page and ResizeObserver errors');
    console.log('Chromium '+browser.version()+' '+viewport.width+'x'+viewport.height+' passed');
  } finally {await fixture.browser.close();}
}
test('a released virtual stub stops after four omissions and Load topic restores the reserved space', async () => {
  const {page,browser,errors} = await open({width:1440,height:900}, 6);
  try {
    const gap = await page.evaluate(() => {
      const serve = window.fetch;
      window.requests = [];
      window.fetch = url => {
        requests.push(url);
        if (requests.length > 4) return serve(url);
        return Promise.resolve({ok:true,json:()=>({topics:[]})});
      };
      const release = __fixture.strand(0);
      const sec = document.querySelector('#topic-0');
      const before = {held:requests.length, stub:sec.hasAttribute('data-wb-stub'), height:parseFloat(sec.style.minHeight)};
      release();
      return before;
    });
    assert.equal(gap.held, 0);
    assert.ok(gap.stub && gap.height > 300, JSON.stringify(gap));
    const button = page.locator('#topic-0[data-wb-stub-failed] .wb-residency-load');
    await button.waitFor({state:'visible'});
    assert.equal(await page.evaluate(()=>requests.length), 4);
    assert.equal(await page.locator('#topic-0 .tbody').count(), 0);
    await button.click();
    await page.locator('#topic-0:not([data-wb-stub]):not([data-wb-virtual]) #read-0').waitFor({state:'visible'});
    assert.equal(await page.evaluate(()=>requests.length), 5);
    assert.equal(await page.locator('#topic-0').evaluate(s=>s.style.minHeight), '');
    assert.equal(await page.locator('#topic-0 .wb-residency-load').count(), 0);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

async function updateAbove(page,kind,revision,height=180,target=0) {
  await page.evaluate(({kind,revision,height,target})=>{
    const f=window.__fixture.html(),n=f.querySelector('#topic-'+target);
    n.setAttribute('data-th',revision);
    n.querySelector('.spacer').style.height=height+'px';
    n.setAttribute('data-accepted',revision);
    if(kind==='keyed')window.__fixture.patch({hash:revision,order:Array.from(f.querySelectorAll('section.topic')).map(n=>n.dataset.topic),
      topics:[{key:'topic-'+target,hash:revision,html:n.outerHTML}]});
    else window.__fixture.update(Array.from(f.childNodes).map(n=>n.outerHTML||n.textContent).join(''),revision);
  },{kind,revision,height,target});
}

for(const viewport of [{width:390,height:844},{width:1440,height:900}]) {
  const label=viewport.width+'x'+viewport.height;
  test(label+' transaction/history pre-morph ordering, nested close and sequential one correction',()=>board(viewport,async page=>{
    await landed(page);
    await page.evaluate(()=>{
      const n=document.createElement('div');n.id='transaction-inner';n.style.cssText='height:90px;overflow:auto;flex-shrink:0';
      n.innerHTML='<div style="height:180px"></div><p id="transaction-inner-ref">Independent reader</p><div style="height:300px"></div>';
      document.querySelector('#topic-2 .tbody').appendChild(n);n.wbScrollOwner=true;n.scrollTop=40;
    });
    await frames(page,6);await reading(page,'#read-2');
    const base=await position(page,'#read-2');
    const innerBase=await position(page,'#transaction-inner-ref');
    // A batch is synchronous: begin, the nested work and the commit share one
    // task (a token left open past it is closed by the next frame).
    const early=await page.evaluate(()=>{
      __writes=[];__trace=[];
      const outer=WsBoardScroll.beginUpdate('browser-parent');
      const history=__fixture.keep(document.querySelector('#read-2'),{scroller:document.getElementById('bcol')});
      const nested=WsBoardScroll.beginUpdate('browser-child');
      const inner=document.getElementById('transaction-inner'),ref=document.getElementById('transaction-inner-ref');
      const historyInner=__fixture.keep(ref,{scroller:inner,offset:ref.getBoundingClientRect().top-inner.getBoundingClientRect().top});
      const prepend=document.createElement('div');prepend.style.height='60px';inner.prepend(prepend);
      document.querySelector('#topic-2 .spacer').style.height='170px';
      const f=__fixture.html(),n=f.querySelector('#topic-0');
      n.setAttribute('data-th','full-1');n.querySelector('.spacer').style.height='180px';n.setAttribute('data-accepted','full-1');
      __fixture.update(Array.from(f.childNodes).map(n=>n.outerHTML||n.textContent).join(''),'full-1');
      WsBoardScroll.commitUpdate(nested);
      history.apply();historyInner.apply();
      __fixture.flush();
      const early={writes:__writes.length,keeping:!!WsBoardScroll.keeping(),inner:inner.scrollTop};
      WsBoardScroll.commitUpdate(outer);
      const sequential=WsBoardScroll.beginUpdate('browser-sequential');
      document.querySelector('#topic-1 .spacer').style.height='150px';
      WsBoardScroll.commitUpdate(sequential);
      return early;
    });
    assert.equal(early.writes,0,'depth-close/history cannot restore before outer layout');
    assert.equal(early.keeping,true,'outer handle remains open');
    assert.equal(early.inner,100,'independent inner restoration completes while outer transaction remains open');
    await frames(page,8);
    close(await position(page,'#read-2'),base,'first pre-mutation reading offset '+await page.evaluate(()=>JSON.stringify({trace:__trace,writes:__writes})));
    const result=await page.evaluate(()=>({trace:__trace,writes:__writes.length,keeping:!!WsBoardScroll.keeping()}));
    assert.equal(result.keeping,false,'all transaction handles closed');
    close(await position(page,'#transaction-inner-ref'),innerBase,'inner restoration stays independent of outer reading compensation');
    // The nested pair closes as one batch, the sequential one as another: one
    // outer correction each, in its own commit's frame, none from later frames.
    const outers=result.trace.map((s,i)=>s==='outer'?result.trace.lastIndexOf('commit',i):-1).filter(i=>i>=0);
    assert.ok(result.writes<=2&&new Set(outers).size===outers.length,'one outer correction per closed batch '+JSON.stringify(result));
    assert.ok(result.trace.findIndex(s=>s.startsWith('begin:'))<result.trace.indexOf('morph'),'capture precedes production morph');
    const write=result.trace.indexOf('outer');
    if(write>=0)assert.ok(result.trace.lastIndexOf('layout',write)>=0,'layout precedes outer restoration');
    await page.evaluate(()=>{__writes=[];__fixture.settle();});
    await frames(page,6);
    assert.equal(await page.evaluate(()=>__writes.length),0,'duplicate layout is inert');
  }));

  for(const late of [false,true])test(label+(late?' late >1500ms':' pre-TTL')+' iframe/doc/mockup messages and duplicate RO keep the reading point',()=>board(viewport,async page=>{
    await landed(page);
    await page.evaluate(()=>{
      __fixture.frame('#topic-0','entry:above','doc').id='frame-above';
      __fixture.frame('#topic-2','entry:reading','doc').id='frame-reading';
      __fixture.frame('#topic-3','entry:below','mockup').id='frame-below';
    });
    await frames(page,8);
    await landed(page,2,late);await reading(page,'#read-2');
    const base=await position(page,'#read-2');
    await page.evaluate(()=>{
      __writes=[];
      for(const id of ['frame-above','frame-reading','frame-below'])document.getElementById(id).contentWindow.postMessage({grow:80},'*');
    });
    await page.waitForFunction(()=>['frame-above','frame-reading','frame-below'].every(id=>document.getElementById(id).style.height==='80px'));
    await frames(page,6);
    close(await position(page,'#read-2'),base,'batched document/mockup heights preserve reading');
    assert.ok(await page.evaluate(()=>__writes.length)<=1,'three actual frame messages and their card RO compose once');
    for(const [id,height] of [['frame-above',160],['frame-reading',120],['frame-below',180]]) {
      await page.locator('#'+id).evaluate((f,height)=>f.contentWindow.postMessage({grow:height},'*'),height);
      await page.waitForFunction(({id,height})=>document.getElementById(id).style.height===height+'px',{id,height});
      await frames(page,6);
      close(await position(page,'#read-2'),base,'late '+id+' correction');
    }
    await page.evaluate(()=>{__writes=[];document.getElementById('frame-reading').contentWindow.postMessage({grow:120},'*');});
    await frames(page,6);
    assert.equal(await page.evaluate(()=>__writes.length),0,'duplicate height/RO cannot count the delta twice');
  }));

  for(const late of [false,true])test(label+(late?' long after landing':' right after landing')+' Mermaid/image growth, queued RO and stable reading',()=>board(viewport,async page=>{
    await page.evaluate(()=>{
      const pre=document.createElement('pre');pre.className='mermaid';pre.textContent='graph TD; A[Start] --> B[Late render];';
      document.querySelector('#topic-2 .before').appendChild(pre);
    });
    await landed(page,2,late);await reading(page,'#read-2');
    const base=await position(page,'#read-2');
    await page.evaluate(()=>{
      __writes=[];__ro=[];window.__paint=[];
      window.__paintStop=false;
      function check(stamp){if(__paintStop)return;__paint.push({y:document.querySelector('#read-2').getBoundingClientRect().top,stamp});requestAnimationFrame(check);}
      requestAnimationFrame(check);
      // Style-only growth bypasses the reading MutationObserver; the card
      // ResizeObserver must queue its correction outside delivery.
      document.querySelector('#topic-2 .spacer').style.height='187px';
    });
    await frames(page,8);
    close(await position(page,'#read-2'),base,'RO-only growth preserves reading');
    const mermaid=await page.evaluate(()=>{__paintStop=true;return {ro:__ro,paint:__paint,writes:__writes.map(w=>w.frame)};});
    assert.equal(mermaid.ro.reduce((s,r)=>s+r.writes,0),0,'observer delivery never writes scrollTop');
    assert.equal(mermaid.writes.length,1,'one queued correction');
    mermaid.paint.slice(1).forEach(p=>close(p.y,base,'paint opportunity remains balanced'));
    await page.evaluate(()=>{__writes=[];});
    await renderMermaid(page);
    await page.waitForFunction(()=>document.querySelector('#topic-2 pre.mermaid[data-processed="true"] svg'));
    await frames(page,8);
    close(await position(page,'#read-2'),base,'actual shipped Mermaid initializer render completion preserves reading');
    await page.evaluate(async()=>{
      __writes=[];__ro=[];
      const img=document.createElement('img');img.loading='lazy';img.alt='late decoded image';
      img.src='data:image/svg+xml,'+encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="100" height="64"></svg>');
      document.querySelector('#topic-2 .before').appendChild(img);
      await img.decode();
    });
    await frames(page,8);
    close(await position(page,'#read-2'),base,'decoded image growth preserves inner reading');
    const imageWrites=await page.evaluate(()=>__writes);
    const frameCounts=new Map();
    imageWrites.forEach(w=>frameCounts.set(w.frame,(frameCounts.get(w.frame)||0)+1));
    assert.ok([...frameCounts.values()].every(n=>n<=1),'decoded image has at most one correction per actual frame '+JSON.stringify(imageWrites));
    // Growth below the reading node must not apply a card-height delta to it.
    await page.evaluate(()=>{__writes=[];document.querySelector('#topic-2 .after').style.height='440px';});
    await frames(page,6);
    close(await position(page,'#read-2'),base,'below-reading growth does not drift');
    assert.equal(await page.evaluate(()=>__writes.length),0,'below-reading growth needs no outer correction');
  }));

  test(label+' keyed replacements, scoped entry fallback, topic fallback and surviving neighbors',()=>board(viewport,async page=>{
    await landed(page);await reading(page,'#read-2');
    let base=await position(page,'#read-2');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('replace-exact'),old=document.querySelector('#read-2'),n=old.cloneNode(true);
      old.replaceWith(n);document.querySelector('#topic-2 .spacer').style.height='175px';WsBoardScroll.commitUpdate(t);
    });
    await frames(page,6);close(await position(page,'#read-2'),base,'replacement stable id');
    await reading(page,'#read-2');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('replace-scoped-entry'),old=document.querySelector('#read-2'),n=old.cloneNode(true);
      n.removeAttribute('id');n.classList.add('entry-replacement');old.replaceWith(n);
      const foreign=document.createElement('div');foreign.id='read-2';foreign.textContent='Foreign id';document.body.appendChild(foreign);
      const hidden=n.cloneNode(true);hidden.hidden=true;n.parentNode.insertBefore(hidden,n);
      const cssHidden=n.cloneNode(true);cssHidden.style.display='none';n.parentNode.insertBefore(cssHidden,n);
      const closed=document.createElement('details');closed.appendChild(n.cloneNode(true));n.parentNode.insertBefore(closed,n);
      document.querySelector('#topic-2 .spacer').style.height='215px';WsBoardScroll.commitUpdate(t);
    });
    await frames(page,6);close(await position(page,'#topic-2 .entry-replacement:visible'),base,'scoped entry rejects hidden/foreign candidates');
    const cardBase=await position(page,'#topic-2');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('rebuild-topic'),old=document.querySelector('#topic-2'),n=old.cloneNode(true);
      n.querySelectorAll('[data-entry]').forEach(n=>n.removeAttribute('data-entry'));n.querySelectorAll('[id]').forEach(n=>n.removeAttribute('id'));
      old.replaceWith(n);__fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,6);close(await position(page,'#topic-2'),cardBase,'stable topic retains captured relative reading point');
    await reading(page,'#topic-2');
    // The held card removed: the scroll stays, the content below closes over
    // it, and the survivor drawn on the line holds from then on.
    const scrolled=await top(page);
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('remove-primary');
      document.getElementById('topic-2').remove();__fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,6);close(await top(page),scrolled,'removing the held card leaves the scroll');
    const hand=await handed(page,'removed held card');
    await page.evaluate(()=>{document.querySelector('#topic-1 .spacer').style.height='190px';});
    await frames(page,8);
    close(await page.evaluate(()=>__center.getBoundingClientRect().top),hand.y,'survivor holds through later growth above it, without recapture');
    await reading(page,'#topic-3');
    const previousBase=await position(page,'#topic-1');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('remove-next');
      const list=WsBoardAnchor.windowInfo().list;list.slice(list.indexOf(document.getElementById('topic-3'))).forEach(n=>n.remove());
      __fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,6);
    const prevRes=await page.evaluate(()=>{const col=document.getElementById('bcol'),n=document.getElementById('topic-1'),maxS=Math.max(0,col.scrollHeight-col.clientHeight),mMax=WsBoardViewport.model().maxScroll();return {y:n.getBoundingClientRect().top,top:col.scrollTop,maxS,mMax,clamped:col.scrollTop>=Math.min(maxS,mMax)-2};});
    if(!prevRes.clamped)close(prevRes.y,previousBase,'previous surviving key uses its own captured offset');
    else assert.ok(prevRes.y>=-1&&prevRes.y<viewport.height,'prefix-sum 2-card board clamps cleanly to maxScroll keeping surviving topic visible '+JSON.stringify(prevRes));
  }));

  for(const kind of ['full','keyed'])test(label+' no-scrollend '+kind+' update during real wheel momentum retains accepted content',()=>board(viewport,async page=>{
    await landed(page);
    assert.equal(await page.evaluate(()=>WsBoardAnchor.windowInfo().start),0,'momentum update starts at first-card runway boundary');
    await page.evaluate(()=>document.getElementById('bcol').addEventListener('scrollend',e=>e.stopImmediatePropagation(),true));
    const base=await position(page,'#read-2');
    await page.evaluate(()=>{__writes=[];});
    await wheel(page,60);
    await page.waitForFunction(()=>WsBoardScroll.active());
    await updateAbove(page,kind,'momentum-'+kind,230);
    await updateAbove(page,kind,'visible-'+kind,140,2);
    await frames(page,2);
    const mid=await page.evaluate(()=>{const t2=document.querySelector('#topic-2');return {writes:__writes.length,state:WsBoardScroll.state(),hash:document.querySelector('#r-board').dataset.h,
      accepted:document.querySelector('#topic-0').dataset.accepted,
      visibleAccepted:t2.dataset.accepted,
      visibleTop:t2.style.top};});
    assert.equal(mid.state,'GESTURING');assert.ok(mid.writes<=2,'prefix-sum compensation applies at most one write per update during momentum');
    assert.equal(mid.hash,'visible-'+kind);assert.equal(mid.accepted,'momentum-'+kind,'accepted update survives deferral');
    assert.equal(mid.visibleAccepted,'visible-'+kind,'current visible keyed replacement is admitted during momentum');
    assert.ok(Number.isFinite(parseFloat(mid.visibleTop)),'new visible card receives cached coordinates before gesture ends');
    await wheel(page,60);await frames(page,2);
    assert.ok(await page.evaluate(()=>__writes.length)<=mid.writes,'new wheel does not trigger extra writes');
    await settled(page);
    close(await position(page,'#read-2'),base-120,'quiet settlement preserves user displacement');
    assert.ok(await page.evaluate(()=>__writes.length)<=mid.writes,'quiet recovery applies no extra write after in-flight compensation');
  }));

  // The held card removed: the line passes to the survivor drawn on it, which
  // holds from then on without a repeated correction.
  async function handed(page,why) {
    const hand=await page.evaluate(()=>{
      const c=__fixture.capture(),n=c&&c.chain[0].node;window.__center=n;
      return c&&{key:c.key,y:n.getBoundingClientRect().top,drawn:n.isConnected&&!n.closest('[data-wb-offwindow]')};
    });
    assert.ok(hand&&hand.drawn,why+': a drawn survivor holds the line '+JSON.stringify(hand));
    await page.evaluate(()=>{__writes=[];__fixture.settle();});
    await frames(page,6);
    assert.equal(await page.evaluate(()=>__writes.length),0,why+': the handed-over line needs no repeated correction');
    close(await page.evaluate(()=>__center.getBoundingClientRect().top),hand.y,why+': the survivor stays on the line');
    return hand;
  }

  test(label+' removed neighborhood, widget-only and empty board hand the line to a survivor',()=>board(viewport,async page=>{
    await landed(page,12);await reading(page,'#read-12');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('remove-neighborhood'),info=WsBoardAnchor.windowInfo();
      info.list.slice(info.start,info.end+1).forEach(n=>n.remove());__fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,8);
    await handed(page,'distant survivors');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('widget-only'),b=document.getElementById('r-board');
      b.innerHTML='<div class="bcard" data-card="fresh-widget" id="fresh-widget" style="height:280px">Widget</div><div class="bcard" data-card="widget-2" style="height:280px">Widget 2</div>';
      __fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,8);
    const widget=await handed(page,'widget-only');
    assert.ok(['c:fresh-widget','c:widget-2'].includes(widget.key),'a widget card holds the line '+widget.key);
    assert.equal(await top(page),0,'the short widget board clamps to its start');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('empty');document.getElementById('r-board').replaceChildren();__fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,6);
    assert.equal(await page.evaluate(()=>WsBoardScroll.state()),'IDLE','empty board releases detached anchor');
    await page.evaluate(()=>{__writes=[];__fixture.settle();});
    await frames(page,4);
    assert.equal(await page.evaluate(()=>__writes.length),0,'empty settlement has no repeated correction');
  }));


  test(label+' widget neighborhood removed during a wheel hands the line to a survivor that holds through late growth',()=>board(viewport,async page=>{
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('install-widget-board'),b=document.getElementById('r-board');
      b.innerHTML=Array.from({length:30},(_,i)=>'<div class="bcard" data-card="widget-'+i+'" id="widget-'+i+'" style="height:420px"><p>Widget '+i+'</p></div>').join('');
      __fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,8);
    await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('widget-12'),{smooth:false}));
    await frames(page,6);
    await page.evaluate(()=>document.getElementById('bcol').addEventListener('scrollend',e=>e.stopImmediatePropagation(),true));
    await wheel(page,40);await page.waitForFunction(()=>WsBoardScroll.active());
    await page.evaluate(()=>{
      __writes=[];
      const t=WsBoardScroll.beginUpdate('remove-widget-neighborhood'),info=WsBoardAnchor.windowInfo();
      info.list.slice(info.start,info.end+1).forEach(n=>n.remove());
      __fixture.settle();WsBoardScroll.commitUpdate(t);
    });
    await frames(page,2);
    // The survivor's newly measured neighbours above it are held for: at most one write a frame.
    const mid=await page.evaluate(()=>({writes:__writes,state:WsBoardScroll.state()}));
    assert.equal(mid.state,'GESTURING');
    assert.equal(new Set(mid.writes.map(w=>w.frame)).size,mid.writes.length,'at most one correction per frame '+JSON.stringify(mid.writes));
    await settled(page);
    const hand=await handed(page,'widget survivor');
    await integrity(page);
    // No remember, selection or history recapture between the hand-over and growth above it.
    const above=await page.evaluate(()=>{
      const card=__center.closest('.bcard'),list=WsBoardAnchor.windowInfo().list,prev=list[list.indexOf(card)-1];
      if(!prev||prev.hasAttribute('data-wb-offwindow'))return null;
      prev.style.height='510px';return prev.id;
    });
    assert.ok(above,'a drawn card above the survivor grows');
    await frames(page,8);
    close(await page.evaluate(()=>__center.getBoundingClientRect().top),hand.y,'survivor holds through independent late growth above it');
  }));

  test(label+' hide/show and reset invalidate old session tokens',()=>board(viewport,async page=>{
    await landed(page);await reading(page,'#read-2');
    await page.evaluate(()=>{
      window.__stale=WsBoardScroll.beginUpdate('old-session');
      document.querySelector('#topic-2 .spacer').style.height='240px';
      __fixture.reset();__writes=[];
      WsBoardScroll.commitUpdate(window.__stale);
    });
    await frames(page,8);
    assert.equal(await page.evaluate(()=>!!WsBoardScroll.keeping()),false,'old session token cannot keep new session open');
    await page.evaluate(()=>{
      __fixture.suspend();document.getElementById('bcol').style.display='none';__writes=[];
      WsBoardScroll.applyGeometryDelta('hidden',{layout:true});
      document.querySelector('#topic-2 .spacer').style.height='280px';
    });
    await frames(page,4);assert.equal(await page.evaluate(()=>__writes.length),0,'hidden board never compensates');
    await page.evaluate(()=>{document.getElementById('bcol').style.display='';__fixture.reveal();});
    await frames(page,8);assert.equal(await page.evaluate(()=>WsBoardScroll.ready()),true,'reveal remeasures owner');
  }));

  test(label+' real user movement between begin/commit rebases the retained reading intent',()=>board(viewport,async page=>{
    await landed(page);
    const before=await position(page,'#read-2');
    await page.evaluate(()=>{
      window.__takeover=WsBoardScroll.beginUpdate('before-user-movement');
      document.querySelector('#topic-0 .spacer').style.height='210px';
    });
    await wheel(page,70);await frames(page,2);
    await page.evaluate(()=>WsBoardScroll.commitUpdate(window.__takeover));
    await settled(page);
    close(await position(page,'#read-2'),before-70,'movement between begin/commit becomes new reading baseline');
  }));

  test(label+' resize during smooth jump and queued replacement navigation reject stale plans',()=>board(viewport,async page=>{
    await landed(page);
    await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-18'),{smooth:true}));
    await frames(page,2);
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('resize-during-smooth');
      const mounted=WsBoardAnchor.cards().find(n=>n.querySelector('.spacer'));
      if(!mounted)throw Error('smooth jump has no mounted board content');
      mounted.querySelector('.spacer').style.height='220px';WsBoardScroll.commitUpdate(t);
      WsBoardAnchor.select(document.getElementById('topic-6'),{smooth:false});
    });
    await settled(page);
    const target=await position(page,'#topic-6');
    await frames(page,10);
    close(await position(page,'#topic-6'),target,'replacement navigation rejects old smooth destination');
    await page.evaluate(()=>{
      // Navigation's final write is deliberately queued before the old
      // transaction's write, after that transaction has measured its plan.
      window.wsReadPhase(()=>window.wsWritePhase(()=>WsBoardAnchor.select(document.getElementById('topic-1'),{smooth:false})));
      const t=WsBoardScroll.beginUpdate('stale-plan');
      const n=document.querySelector('#topic-6 .spacer');if(n)n.style.height='190px';
      WsBoardScroll.commitUpdate(t);
    });
    await settled(page);
    assert.equal(await page.evaluate(()=>WsBoardAnchor.key()),'t:topic-1','new explicit navigation supersedes a queued measured plan');
  }));

  test(label+' transactions and late resizing through dock/undock, maximize/restore, Overview and inner isolation',()=>board(viewport,async page=>{
    await landed(page,2,true);await reading(page,'#read-2');
    let outer=await top(page);
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('maximize');window.__sheet=__board.maximize(document.getElementById('topic-2'));
      document.querySelector('#topic-2 .spacer').style.height='150px';WsBoardScroll.commitUpdate(t);
    });
    await frames(page,4);
    await page.evaluate(()=>{const t=WsBoardScroll.beginUpdate('restore-maximize');__board.minimize(__sheet);WsBoardScroll.commitUpdate(t);});
    await frames(page,8);close(await top(page),outer,'maximize/restore retains outer offset');
    await page.evaluate(()=>{
      const n=document.getElementById('topic-2'),t=WsBoardScroll.beginUpdate('dock');
      window.__dock={node:n,parent:n.parentNode,next:n.nextSibling,offset:__board.capture(n)};
      window.__gal=document.createElement('aside');__gal.className='bgal';
      __gal.style.cssText='position:fixed;left:0;top:0;width:240px;height:400px;overflow:auto';
      __board.release(n);document.body.appendChild(__gal);__gal.appendChild(n);__fixture.settle();WsBoardScroll.commitUpdate(t);
      const content=n.querySelector('.tbody'),body=document.createElement('div');
      body.className='gal-pbody';body.style.cssText='height:180px;overflow:auto';body.wbScrollOwner=true;
      content.replaceWith(body);body.appendChild(content);body.scrollTop=45;window.__innerDock=body;
    });
    await frames(page,6);
    const dockReading=await page.evaluate(()=>{
      const ref=__innerDock.querySelector('[data-entry]');
      return {top:__innerDock.scrollTop,offset:ref.getBoundingClientRect().top-__innerDock.getBoundingClientRect().top,
        outer:document.getElementById('bcol').scrollTop};
    });
    assert.equal(dockReading.top,45,'docked reader starts at requested offset');
    await page.evaluate(()=>{
      const ref=__innerDock.querySelector('[data-entry]');
      const h=__fixture.keep(ref,{scroller:__innerDock,offset:ref.getBoundingClientRect().top-__innerDock.getBoundingClientRect().top});
      const d=document.createElement('div');d.style.height='60px';__innerDock.prepend(d);h.apply();
    });
    await frames(page,6);
    const restoredDock=await page.evaluate(()=>{
      const ref=__innerDock.querySelector('[data-entry]');
      return {top:__innerDock.scrollTop,offset:ref.getBoundingClientRect().top-__innerDock.getBoundingClientRect().top,
        outer:document.getElementById('bcol').scrollTop};
    });
    close(restoredDock.top,dockReading.top+60,'docked inner history restores exact60px prepend');
    close(restoredDock.offset,dockReading.offset,'docked inner reading node retains its captured offset');
    close(restoredDock.outer,dockReading.outer,'inner dock restoration leaves outer owner unchanged');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('undock'),d=__dock;
      d.parent.insertBefore(d.node,d.next);__innerDock.replaceWith(__innerDock.querySelector('.tbody'));__gal.remove();
      __board.restore(d.node,d.offset);WsBoardScroll.commitUpdate(t);
    });
    await frames(page,8);close(await top(page),outer,'dock/undock keeps outer offset');
    await page.evaluate(()=>{
      const t=WsBoardScroll.beginUpdate('Overview-enter');document.documentElement.setAttribute('data-overview','');
      WsBoardScroll.commitUpdate(t);
      document.querySelector('#topic-0 .spacer').style.height='190px';
    });
    await frames(page,4);
    assert.equal(await page.evaluate(()=>WsBoardAnchor.free()&&WsBoardScroll.ready()),true,'Overview overlay keeps BoardViewport in READY(free)');
    await page.evaluate(()=>{
      document.documentElement.removeAttribute('data-overview');__fixture.settle();
    });
    await frames(page,8);
    assert.equal(await page.evaluate(()=>WsBoardAnchor.free()&&WsBoardScroll.ready()),true,'Overview dismiss keeps measured free canvas');
    await page.evaluate(()=>{
      const n=document.createElement('div');n.id='isolated';n.wbScrollOwner=true;n.style.cssText='height:90px;overflow:auto';
      n.innerHTML='<div style="height:400px"></div><p id="inner-target">Inner reading target</p><div style="height:300px"></div>';
      document.querySelector('#topic-2 .tbody').appendChild(n);
    });
    await frames(page,6);outer=await top(page);
    await page.evaluate(()=>__board.inner(document.getElementById('inner-target')));
    await frames(page,8);close(await top(page),outer,'inner history navigation leaves outer owner');
    assert.ok(await page.locator('#isolated').evaluate(n=>n.scrollTop)>0,'inner navigation moved actual inner scroller');
  }));
}
