#!/usr/bin/env node
'use strict';
// Chained acceptance for the single 50% center-line anchor: every frame of
// every step samples the element the reader looks at, in Chromium, against
// the shipped board, history fold, stub fill and frame sizing sources.
const assert=require('node:assert/strict');
const {test}=require('node:test');
const {open,frames,reading,settled,integrity,logRow}=require('./board-scroll-update-boundary-fixture.cjs');

const STUBS=[12,13],J=18,K=20;

// Page-side probe. A rAF tick runs the hook and the next user step (an
// instant scroll of the column), then resizes a sentinel, so a
// ResizeObserver made after the board's own samples every frame as painted:
// after layout and the board's observer corrections. d = y - (last painted
// y moved by the user step) is drift the reader did not cause; v = d - user
// step is the visible motion.
function installProbe() {
  const col=document.getElementById('bcol');
  const P=window.__probe={mode:null,sel:null,node:null,base:null,y0:null,queue:[],until:null,done:null,
    samples:0,bad:[],rev:[],dir:0,label:'',hook:null,user:0,top:null};
  // The held card's nudge (a deliberate 3px transform cue) is not scrolling.
  const nudge=n=>{const c=n.closest('.topic.board-hold-nudge');return c?new DOMMatrix(getComputedStyle(c).transform).m42:0;};
  const yOf=n=>n&&n.isConnected&&n.getClientRects().length?n.getBoundingClientRect().top-nudge(n):null;
  const center=()=>{const c=__fixture.capture();return c&&c.chain[0].node;};
  const motion=v=>{
    if(Math.abs(v)<=1)return;
    const s=Math.sign(v);
    if(P.dir&&s!==P.dir)P.rev.push({label:P.label,v:Math.round(v),top:col.scrollTop});
    P.dir=s;
  };
  P.track=(sel,label,mode)=>{
    P.mode=mode||'fixed';P.label=label;P.sel=typeof sel==='string'?sel:null;
    P.node=P.mode==='center'?center():P.sel?document.querySelector(P.sel):sel;
    P.y0=yOf(P.node);P.base=P.y0;P.dir=0;P.user=0;P.top=col.scrollTop;
    if(P.mode!=='top'&&P.y0===null)throw Error('nothing to track for '+label);
  };
  P.stop=()=>{P.mode=null;P.node=null;};
  P.drive=(steps,label,until)=>{
    P.label=label||P.label;P.queue=steps.slice();P.until=until?new Function('return ('+until+')'):null;
    return new Promise(r=>{P.done=r;});
  };
  P.take=()=>{const out={bad:P.bad,rev:P.rev,samples:P.samples};P.bad=[];P.rev=[];P.samples=0;return out;};
  function painted(){
    if(P.mode==='top'){
      motion(col.scrollTop-P.top);P.top=col.scrollTop;P.samples++;
    } else if(P.mode){
      if(P.sel)P.node=document.querySelector(P.sel);
      const y=yOf(P.node);
      if(y!==null&&P.base!==null){
        const d=y-(P.base-P.user);P.samples++;
        if(Math.abs(d)>1)P.bad.push({label:P.label,d:Math.round(d*10)/10,node:P.node.id||P.node.className,top:col.scrollTop,state:WsBoardScroll.state()});
        if(P.mode==='fixed'&&Math.abs(y-P.y0)>1)P.bad.push({label:P.label,abs:Math.round((y-P.y0)*10)/10,top:col.scrollTop});
        motion(d-P.user);
      }
      if(P.mode==='center')P.node=center();
      P.base=yOf(P.node);
    }
    P.user=0;
  }
  const sentinel=document.createElement('div');
  sentinel.style.cssText='position:fixed;left:0;top:0;width:1px;height:1px;pointer-events:none;opacity:0';
  document.body.appendChild(sentinel);
  let wide=false;
  new ResizeObserver(painted).observe(sentinel);
  function tick(){
    if(P.hook)P.hook();
    if(P.until&&P.until()){P.queue=[];P.until=null;}
    if(P.queue.length){
      const dy=P.queue.shift(),t=col.scrollTop;
      if(dy)col.scrollBy({top:dy,behavior:'instant'});
      P.user+=col.scrollTop-t;
    } else if(P.done){const r=P.done;P.done=null;r();}
    sentinel.style.width=(wide=!wide)?'2px':'1px';
    requestAnimationFrame(tick);
  }
  requestAnimationFrame(tick);
}

const track=(page,sel,label,mode)=>page.evaluate(([sel,label,mode])=>__probe.track(sel,label,mode),[sel,label,mode]);
const trackCenter=(page,label)=>page.evaluate(label=>__probe.track(null,label,'center'),label);
// Pins whatever is on the line now, as a fixed node.
const trackLine=(page,label)=>page.evaluate(label=>__probe.track(__fixture.capture().chain[0].node,label,'fixed'),label);
const drive=(page,steps,label,until)=>page.evaluate(([steps,label,until])=>__probe.drive(steps,label,until),[steps,label,until||null]);
const idle=(page,n,label)=>drive(page,Array(n).fill(0),label);
async function clean(page,why,min=5) {
  const r=await page.evaluate(()=>{const r=__probe.take();__probe.stop();return r;});
  assert.deepEqual(r.bad,[],why+': drift <= 1px every frame');
  assert.deepEqual(r.rev,[],why+': zero reversals');
  assert.ok(r.samples>=min,why+': sampled '+r.samples+' frames');
}
// A doc frame in sel's .before, grown to h once it has loaded.
const grow=(page,sel,key,h)=>page.evaluate(([sel,key,h])=>new Promise(resolve=>{
  const f=__fixture.frame(sel,key,'doc');
  f.addEventListener('load',()=>{f.contentWindow.postMessage({grow:h},'*');resolve();},{once:true});
}),[sel,key,h]);
const keyed=(page,i,rev,edit)=>page.evaluate(([i,rev,edit])=>{
  const f=__fixture.html(),n=f.querySelector('#topic-'+i);
  new Function('n',edit)(n);n.setAttribute('data-th',rev);
  __fixture.patch({hash:rev,order:Array.from(f.querySelectorAll('section.topic')).map(n=>n.dataset.topic),topics:[{key:'topic-'+i,hash:rev,html:n.outerHTML}]});
},[i,rev,edit]);

for(const viewport of [{width:390,height:844},{width:1440,height:900}]) {
  const label=viewport.width+'x'+viewport.height;
  test(label+' center line holds through dehydrate, hydrate, stub fill, growth, morph, glide and log fold',async()=>{
    const fixture=await open(viewport,30,{stubs:STUBS,history:[J,K]});
    const {page,browser}=fixture;
    try {
      await page.evaluate(installProbe);
      await page.evaluate(()=>{WsBoardAnchor.select(document.getElementById('topic-2'),{smooth:false});});
      await settled(page);
      await reading(page,'#read-2');
      // The LRU may have evicted these full topics before navigation. Release
      // the route gate and await their ordinary on-demand hydration.
      await page.evaluate(()=>window.__stubOpen());
      await page.waitForFunction(()=>document.querySelector('#topic-3 .before') && document.querySelector('#topic-4 .before'));
      await grow(page,'#topic-3','grow-3',240);await grow(page,'#topic-4','grow-4',240);
      await settled(page);

      // 1. Scroll down while cards behind dehydrate.
      await trackCenter(page,'1 scroll down / dehydrate');
      await drive(page,Array(150).fill(40));
      assert.ok(await page.evaluate(()=>document.querySelectorAll('section.topic[data-wb-virtual]:not([data-wb-stub])').length>0),'cards behind dehydrated');
      await clean(page,'1 scroll down / dehydrate',100);

      // 2. Scroll up through hydrate, the stub fill and a frame resize above the line.
      await page.evaluate(()=>{
        window.__stubOpen();
        __probe.hook=()=>{
          const b=document.querySelector('#topic-9:not([data-wb-virtual]) .before');
          if(__probe.f9||!b||b.getBoundingClientRect().bottom>=__fixture.line())return;
          __probe.f9=__fixture.frame('#topic-9','grow-9','doc');
          __probe.f9.addEventListener('load',()=>__probe.f9.contentWindow.postMessage({grow:260},'*'),{once:true});
        };
      });
      await trackCenter(page,'2 scroll up / hydrate / stub fill / frame');
      await drive(page,Array(400).fill(-40),null,"(n=>n&&n.getBoundingClientRect().top>=__fixture.line()-40)(document.getElementById('read-5'))");
      await idle(page,30);
      const up=await page.evaluate(()=>({stubs:document.querySelectorAll('[data-wb-stub]').length,fetches:window.__stubFetches,f9:!!__probe.f9&&parseFloat(__probe.f9.style.height)}));
      await page.evaluate(()=>{__probe.hook=null;});
      assert.ok(up.stubs <= 10,'far LRU victims may remain stubs '+JSON.stringify(up));
      assert.equal(up.f9,260,'topic-9 frame resized above the line');
      await clean(page,'2 scroll up / hydrate / stub fill / frame',100);

      // 3. Growth inside the viewed card, above the line.
      await reading(page,'#read-5');
      await track(page,'#read-5','3 growth in viewed card');
      await page.evaluate(()=>{document.querySelector('#topic-5 .spacer').style.height='260px';});
      await grow(page,'#topic-5','grow-5',180);
      await idle(page,30);
      await clean(page,'3 growth in viewed card',25);

      // 4. Stream updates above the viewport; the sticky head is never the anchor.
      await page.evaluate(()=>__fixture.toLine(document.querySelector('#topic-7 .tophead')));
      await settled(page);
      const chain=await page.evaluate(()=>__fixture.capture().chain.map(e=>({sticky:!!e.node.closest('.tophead'),id:e.node.id||e.node.className})));
      assert.ok(chain.length&&chain.every(e=>!e.sticky),'no .tophead in the anchor chain '+JSON.stringify(chain));
      await trackLine(page,'4 SSE morph above');
      await keyed(page,4,'sse-4',"n.querySelector('.spacer').style.height='260px'");
      await idle(page,4);
      await page.evaluate(()=>{
        const f=__fixture.html(),n=f.querySelector('#topic-3');
        n.setAttribute('data-th','full-3');n.querySelector('.spacer').style.height='220px';
        __fixture.update(Array.from(f.childNodes).map(n=>n.outerHTML||n.textContent).join(''),'full-3');
      });
      await idle(page,20);
      await clean(page,'4 SSE morph above',20);

      // 5. A topic-click glide, then async growth after it lands.
      await track(page,null,'5 select glide','top');
      await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-16'),{smooth:true}));
      await settled(page);
      await clean(page,'5 select glide',3);
      await trackLine(page,'5 post-landing growth');
      await grow(page,'#topic-15','grow-15',300);
      await idle(page,6);
      await page.evaluate(()=>{document.querySelector('#topic-16 .spacer').style.height='240px';});
      await keyed(page,14,'sse-14',"n.querySelector('.spacer').style.height='320px'");
      await idle(page,30);
      await clean(page,'5 post-landing growth',30);

      // 6. An owner load in J, the fold once J leaves view, then a wb:log
      // arrival in K, held while viewed and applied on demand.
      await page.evaluate(j=>WsBoardAnchor.select(document.getElementById('topic-'+j),{smooth:false}),J);
      await settled(page);
      const history='#topic-'+J+' .wb-history';
      await page.locator(history+' .history-gap [data-load]:visible').click();
      await page.waitForFunction(sel=>document.querySelectorAll(sel+' .history-live > .timeline-row').length===9,history);
      await settled(page);
      const admitted=await page.locator(history).evaluate(h=>({
        ...__fixture.historySnapshot(h),height:h.querySelector('.history-live').getBoundingClientRect().height
      }));
      assert.deepEqual(admitted.rows,Array.from({length:9},(_,i)=>J+'-'+(i+1)),'owner load admitted J rows');
      assert.deepEqual(admitted.loaded,admitted.rows.slice(0,4),'owner loaded the four gap rows');
      // Bring K into the hydration window while J still intersects the column.
      await page.evaluate(j=>WsBoardAnchor.select(document.getElementById('topic-'+(j+1)),{smooth:false}),J);
      await page.waitForFunction(k=>document.getElementById('e'+(k*100+8)),K);
      await settled(page);
      assert.ok(await page.evaluate(j=>document.getElementById('topic-'+j).getBoundingClientRect().bottom>
        document.getElementById('bcol').getBoundingClientRect().top,J),'J still visible before tracking');
      // Start sampling in the navigation task, before the exit observer can
      // enqueue the fold. Admitted rows roll into spacers, never back into gaps.
      await page.evaluate(k=>{
        const sel='#e'+(k*100+8);
        __fixture.toLine(document.querySelector(sel));
        __probe.track(sel,'6 auto-fold above');
      },K);
      await page.waitForFunction(sel=>document.querySelector(sel+' .history-live > .wb-history-spacer'),history);
      await idle(page,20);
      const folded=await page.locator(history).evaluate(h=>{
        const sp=h.querySelector('.wb-history-spacer');
        return {snapshot:__fixture.historySnapshot(h),gaps:h.querySelectorAll('.history-gap').length,
          count:Number(sp.dataset.count),height:sp.getBoundingClientRect().height};
      });
      assert.equal(folded.gaps,0,'exhausted gap stays exhausted');
      assert.equal(folded.count,9,'one spacer covers all nine rows');
      assert.deepEqual(folded.snapshot.rows,[],'no offscreen row remains mounted');
      assert.deepEqual(folded.snapshot.evicted.map(r=>r.key),admitted.rows,'all rows cached in order');
      assert.deepEqual(folded.snapshot.evicted.filter(r=>r.loaded).map(r=>r.key),admitted.loaded,'owner membership preserved');
      assert.ok(folded.height>0&&Math.abs(folded.height-admitted.height)<=1,'spacer preserves the live height');
      await clean(page,'6 auto-fold above',10);

      await track(page,'#e'+(K*100+8),'6 wb:log held then applied');
      await keyed(page,K,'log-1',`
        const live=n.querySelector('.history-live'),gap=n.querySelector('.history-gap'),row=n.querySelector('[data-row="${K}-5"]');
        gap.querySelector('template').content.appendChild(row);gap.setAttribute('data-to','5');
        live.insertAdjacentHTML('beforeend',${JSON.stringify(logRow(K,10))});`);
      await idle(page,8);
      const held=await page.evaluate(k=>({fresh:!!document.getElementById('e'+(k*100+10)),old:!!document.getElementById('e'+(k*100+5)),
        held:document.getElementById('topic-'+k).getAttribute('data-board-held')}),K);
      assert.deepEqual({fresh:held.fresh,old:held.old},{fresh:false,old:true},'the viewed card holds the log arrival '+JSON.stringify(held));
      assert.ok(held.held,'held card is marked');
      assert.equal(await page.evaluate(()=>window.wbPill.apply()),true,'explicit apply');
      await idle(page,20);
      const applied=await page.evaluate(k=>({fresh:!!document.getElementById('e'+(k*100+10)),old:!!document.getElementById('e'+(k*100+5))}),K);
      assert.deepEqual(applied,{fresh:true,old:false},'applied: the window slid over row 5');
      await clean(page,'6 wb:log held then applied',20);

      await integrity(page);
      assert.deepEqual(fixture.errors,[],'page and ResizeObserver errors');
      console.log('Chromium '+browser.version()+' '+label+' passed');
    } finally {await browser.close();}
  });
}

for (const viewport of [{width:390,height:844},{width:1440,height:900}]) {
  test(viewport.width+' transaction capture, iframe depth, replacement and top edge',async()=>{
    const fixture=await open(viewport,12),{page,browser}=fixture;
    try {
      await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-2'),{smooth:false}));
      await settled(page);
      await reading(page,'#read-2');
      // Scroll and update in one JS task: no scroll event/rAF can settle first.
      const immediate=await page.evaluate(()=>{
        const col=document.getElementById('bcol'),target=document.getElementById('read-3');
        const oldTop=col.scrollTop,r=target.getBoundingClientRect();
        col.scrollTop=oldTop+r.top+r.height/2-__fixture.line();
        const moved=col.scrollTop-oldTop,before=target.getBoundingClientRect().top;
        const outer=WsBoardViewport.beginUpdate('immediate-scroll');
        document.querySelector('#topic-3 .spacer').style.height='240px';
        // Re-entrant updates after mutation must retain the outer capture.
        const inner=WsBoardViewport.beginUpdate('nested');
        document.querySelector('#topic-3 .spacer').style.height='320px';
        WsBoardViewport.commitUpdate(inner);WsBoardViewport.commitUpdate(outer);
        return {moved,drift:target.getBoundingClientRect().top-before};
      });
      assert.ok(Math.abs(immediate.moved)>100,'native scroll moved before update');
      assert.ok(Math.abs(immediate.drift)<=1,'fresh scroll and nested transaction drift '+JSON.stringify(immediate));
      await settled(page);
      await page.evaluate(()=>{
        const token=WsBoardViewport.beginUpdate('install-view');
        const panel=document.createElement('div');panel.id='view-panel';
        panel.innerHTML='<iframe sandbox="allow-scripts" style="display:block;width:100%;height:1600px;border:0"></iframe>';
        document.querySelector('#topic-3 .tbody').appendChild(panel);
        WsBoardViewport.commitUpdate(token);
      });
      await settled(page);
      await page.evaluate(()=>{
        const frame=document.querySelector('#view-panel iframe');
        __fixture.toLine(frame);document.getElementById('bcol').scrollTop+=650;
      });
      await settled(page);
      const view=await page.evaluate(()=>{
        const frame=document.querySelector('#view-panel iframe'),a=__fixture.capture();
        const before=frame.getBoundingClientRect().top;
        const token=WsBoardViewport.beginUpdate('above-view');
        document.querySelector('#topic-3 .spacer').style.height='300px';
        WsBoardViewport.commitUpdate(token);
        return {id:a.chain[0].node.tagName,offset:a.chain[0].offset,drift:frame.getBoundingClientRect().top-before};
      });
      assert.equal(view.id,'IFRAME');assert.ok(view.offset>500,'reading inside tall iframe');
      assert.ok(Math.abs(view.drift)<=1,'iframe reading drift '+JSON.stringify(view));
      // A live picked node can shrink below the reading offset without clamping.
      const liveShrink=await page.evaluate(()=>{
        const col=document.getElementById('bcol'),frame=document.querySelector('#view-panel iframe');
        const top=col.scrollTop,y=frame.getBoundingClientRect().top;
        const a=__fixture.capture(),token=WsBoardViewport.beginUpdate('live-shrink');
        frame.style.height='120px';WsBoardViewport.commitUpdate(token);
        return {offset:a.chain[0].offset,height:frame.getBoundingClientRect().height,
          scroll:col.scrollTop-top,drift:frame.getBoundingClientRect().top-y};
      });
      assert.ok(liveShrink.offset>liveShrink.height,'live frame shrank below captured depth');
      assert.ok(Math.abs(liveShrink.scroll)<=1&&Math.abs(liveShrink.drift)<=1,'live node is not clamped '+JSON.stringify(liveShrink));
      await page.evaluate(()=>{
        const token=WsBoardViewport.beginUpdate('restore-live-height');
        document.querySelector('#view-panel iframe').style.height='1600px';
        WsBoardViewport.commitUpdate(token);
      });
      await settled(page);
      // Establish a fresh reading position after the live-node resize chain.
      await page.evaluate(()=>{document.getElementById('bcol').scrollTop+=4;});
      await settled(page);
      // Remove the picked frame; its named panel survives but shrinks below
      // the captured offset. The reading line must land on the panel bottom.
      const clamped=await page.evaluate(()=>{
        const col=document.getElementById('bcol'),panel=document.getElementById('view-panel');
        const a=__fixture.capture(),entry=a.chain.find(e=>e.node===panel),top=col.scrollTop;
        const token=WsBoardViewport.beginUpdate('ancestor-shrink');
        panel.innerHTML='<div style="height:120px"></div>';
        const height=panel.getBoundingClientRect().height;
        WsBoardViewport.commitUpdate(token);
        return {picked:a.chain[0].node.tagName,offset:entry.offset,height,
          expected:height-entry.offset,scroll:col.scrollTop-top,
          bottom:panel.getBoundingClientRect().bottom,line:__fixture.line()};
      });
      assert.equal(clamped.picked,'IFRAME');
      assert.ok(clamped.offset>clamped.height+100,'ancestor shrank below captured depth');
      assert.ok(Math.abs(clamped.scroll-clamped.expected)<=1,'fallback applies concrete clamped scroll delta '+JSON.stringify(clamped));
      assert.ok(Math.abs(clamped.bottom-clamped.line)<=1,'reading line lands at fallback bottom '+JSON.stringify(clamped));
      await settled(page);
      await page.evaluate(()=>WsBoardAnchor.select(document.getElementById('topic-0'),{smooth:false}));
      await settled(page);
      const top=await page.evaluate(()=>{
        const col=document.getElementById('bcol');col.scrollTop=0;
        const token=WsBoardViewport.beginUpdate('top-edge');
        document.querySelector('#topic-0 .spacer').style.height='280px';
        WsBoardViewport.commitUpdate(token);return col.scrollTop;
      });
      assert.ok(top<=0.75,'top edge immediately '+top);
      await settled(page);
      assert.ok(await page.evaluate(()=>document.getElementById('bcol').scrollTop<=0.75),'top edge after observer delivery');
      assert.deepEqual(fixture.errors,[]);
    } finally {await browser.close();}
  });
}

test('LRU topic bodies stay bounded and evicted stubs re-enter without idle refetch churn', async () => {
  const {page,browser} = await open({width:1440,height:900},40,{stubs:[]});
  try {
    await page.evaluate(()=>window.__stubOpen());
    await settled(page);
    const victim = await page.evaluate(()=>{
      const node=document.querySelector('section.topic[data-wb-stub]');
      return {id:node && node.id, count:WsBoardVirtual.collapsedCount()};
    });
    assert.ok(victim.id, 'a far body was evicted');
    assert.ok(victim.count <= 20);
    await page.evaluate(id=>WsBoardAnchor.select(document.getElementById(id),{smooth:false}),victim.id);
    await page.waitForFunction(id=>!!document.querySelector('#'+id+':not([data-wb-virtual]):not([data-wb-stub]) .before'),victim.id);
    await settled(page);
    const fetches=await page.evaluate(()=>window.__stubFetches);
    await settled(page);
    assert.equal(await page.evaluate(()=>window.__stubFetches),fetches,'idle time does not re-fetch LRU victims');
    assert.ok(await page.evaluate(()=>WsBoardVirtual.collapsedCount() <= 20));
  } finally {await browser.close();}
});
