const {test, assert, createHarness, defaultStreamBundle, topicHtml, makeRowsRange} =
  require('../../wsdashboard/frontend-loaf-phase2-harness.cjs');
function world() {
  return createHarness(defaultStreamBundle().replace('window.wbHistory = {',
    'window.phase4 = {progress:progressBatch, apply:rangeApply, identity:rangeIdentity, load:load, enqueue:enqueueHydrate, schedule:scheduleSlice, flush:flushPausedSlices}; window.wbHistory = {'));
}
function loaded(h) {
  const board = h.mount(topicHtml('large', {gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201}));
  const host = board.querySelector('.wb-history'), gap = host.querySelector('.history-gap');
  host._wbHistoryPending = []; host._wbHistoryFilling = false;
  return {board, host, gap, count:()=>host.querySelector('.history-live').children.filter(n=>n.matches('.timeline-row')).length};
}
function timers(h) {
  const due = [...h.timerQueue.values()]; h.timerQueue.clear(); due.forEach(fn=>fn());
}
test('loaded histories yield bounded visible slices and apply anchors at each boundary', async () => {
  const h=world(), w=loaded(h);
  h.window.phase4.load(w.host,w.gap,'up');
  assert.equal(w.count(),65);
  assert.equal(w.host._wbHistoryPending[0].explicit,undefined);
  assert.equal(w.host._wbHistoryPending[0].busy,false);
  assert.equal(h.stat.keepApplies,1);
  await h.stepOneIdleSlice();
  assert.equal(w.count(),129);
  assert.equal(h.stat.keepApplies,2);
  await h.stepOneIdleSlice(); await h.stepOneIdleSlice();
  assert.equal(w.count(),201);
  assert.equal(w.host._wbHistoryPending.length,0);
  timers(h);
  assert.equal(w.count(),201,'watchdog loses after frame completion');
});
test('paused and withheld-frame owner loads settle, preserving first-click unknown-height waits', async () => {
  for(const mode of ['paused','starved']) {
    const h=world(),w=loaded(h);
    h.document.hidden=mode==='paused';
    h.window.phase4.load(w.host,w.gap,'up');
    if(mode==='paused') await h.drainMicrotasks(); else for(let i=0;i<8;i++) timers(h);
    assert.equal(w.count(),201,mode);
    assert.equal(w.host._wbHistoryPending.length,0);
  }
  const h=world(),w=loaded(h);
  const newest=w.gap.querySelector('template').content.children.at(-1);
  newest.getBoundingClientRect=()=>({height:0}); newest.getClientRects=()=>[];
  h.window.phase4.load(w.host,w.gap,'up');
  assert.equal(w.host._wbHistoryPending[0].explicit,undefined);
  assert.equal(w.host._wbHistoryPending[0].row,newest,'first click waits for readiness');
  assert.equal(w.count(),2);
});
test('folded or merged gaps abort pending work, release pins, and never admit rows again', async () => {
  for(const mode of ['removed','merged','reset']) {
    const h=world(),w=loaded(h); let ended=0;
    h.window.historyKit.pin=()=>({apply(){},end(){ended++;}});
    h.window.phase4.load(w.host,w.gap,'up',null,true);
    const before=w.count();
    if(mode==='removed')w.gap.remove();
    else if(mode==='merged')w.host._wbHistoryPending=[];
    else h.window.wbHistory.reset();
    await h.stepOneIdleSlice(); timers(h);
    assert.equal(w.count(),before,mode);
    assert.equal(w.host._wbHistoryPending.length,0,mode);
    assert.equal(ended,1,mode);
  }
});
test('large single-topic hydration slices transfers with labels and no geometry in promise tasks', async () => {
  const h=world(),board=h.mount(topicHtml('large',{lazy:true,gapCount:200,anchor:201}));
  const full=topicHtml('large',{gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201});
  const seen=[];
  h.window.WsJank={begin(k,m,only){seen.push([k,m.op,only]);return {};},end(){}};
  const promise=h.window.phase4.enqueue(board,[{name:'large',html:full}]);
  await h.stepOneIdleSlice();
  assert.equal(h.stat.parses,1);
  assert.equal(board.querySelector('.history-gap').hasAttribute('data-lazy'),true);
  assert.equal(board.querySelector('template').content.children.length,0,'partial payload stays inert off-board until commit');
  let slices=1;
  while(await h.stepOneIdleSlice()) { if(++slices>20)throw Error('hydration did not converge'); }
  assert.equal(await promise,1);
  assert.ok(slices>2);
  assert.equal(board.querySelector('template').content.children.length,200);
  assert.ok(seen.every(x=>x[1]==='wb-history:hydrate'&&x[2]===true));
  assert.equal(h.stat.readTasks.promise||0,0);
});
test('owner hydration bypasses parked automatic work and cancels between transfer chunks', async () => {
  const h=world(), board=h.mount(topicHtml('large',{lazy:true,gapCount:200,anchor:201}));
  h.document.hidden=true;
  const full=topicHtml('large',{gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201});
  const automatic=h.window.phase4.enqueue(board,[{name:'large',html:full}]);
  const owner=h.window.phase4.enqueue(board,[{name:'large',html:full}],null,null,{immediate:true});
  await h.drainMicrotasks();
  assert.equal(h.stat.parses,1,'owner is independent of automatic paused queue');
  h.window.wbHistory.reset(); timers(h); await h.drainMicrotasks();
  assert.equal(await owner,0);
  assert.equal(await automatic,0);
  assert.equal(board.querySelector('template').content.children.length,0,'cancelled partial copy never commits');
  assert.equal(h.stat.readTasks.promise||0,0);
});
test('slice labels survive pause and resume and internal spans end even on exceptions', async () => {
  const h=world();h.mount('<div></div>');
  let ran=0;const log=[];
  h.window.WsJank={begin(k,m,only){log.push([k,m.op,m.site,only]);return {};},end(){log.push('end');}};
  h.document.hidden=true;
  h.window.phase4.schedule(()=>ran++,{label:'wb-history:hydrate'});
  assert.equal(ran,0);
  h.document.hidden=false;h.window.phase4.flush();await h.stepOneIdleSlice();
  assert.equal(ran,1);
  assert.deepEqual(log,[['slice','wb-history:hydrate','scheduleSlice',true],'end']);
  h.window.phase4.schedule(()=>{throw Error('sentinel');},{label:'throw'});
  await assert.rejects(h.stepOneIdleSlice(),/sentinel/);
  assert.equal(log.at(-1),'end');
});

test('owner hydration completes a large paused topic through bounded task transfers',async()=>{
  const h=world(),board=h.mount(topicHtml('large',{lazy:true,gapCount:200,anchor:201}));
  h.document.hidden=true;
  const p=h.window.phase4.enqueue(board,[{name:'large',html:topicHtml('large',{gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201})}],null,null,{immediate:true});
  await h.drainMicrotasks();
  assert.equal(board.querySelector('template').content.children.length,0);
  for(let i=0;i<20&&h.timerQueue.size;i++){timers(h);await h.drainMicrotasks();}
  assert.equal(await p,1);
  assert.equal(board.querySelector('template').content.children.length,200);
  assert.equal(h.stat.readTasks.promise||0,0);
});
test('replaced virtual roots abandon staged hydration at the next transfer boundary',async()=>{
  const h=world(),board=h.mount('<div></div>');
  const detached=h.parse(topicHtml('large',{lazy:true,gapCount:200,anchor:201})).firstElementChild;
  let retained=[detached];
  const p=h.window.phase4.enqueue(board,[{name:'large',html:topicHtml('large',{gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201})}],()=>retained);
  await h.stepOneIdleSlice();
  retained=[];
  while(await h.stepOneIdleSlice()){}
  assert.equal(await p,0);
  assert.equal(detached.querySelector('template').content.children.length,0);
  assert.equal(detached.querySelector('.history-gap').hasAttribute('data-lazy'),true);
});

test('mismatched lazy ranges stage at most 32 rows per slice and retain cursor filtering',async()=>{
  const h=world(),board=h.mount(topicHtml('large',{lazy:true,gapCount:199,anchor:201}));
  const gap=board.querySelector('.history-gap'), held=gap.querySelector('template').content;
  gap.setAttribute('data-after','1');gap.setAttribute('data-before','201');
  let moved=0;const create=h.document.createElement;
  h.document.createElement=function(tag){
    const n=create.call(this,tag);
    if(tag==='template'){
      const append=n.content.appendChild;
      n.content.appendChild=function(row){if(row.matches&&row.matches('.timeline-row'))moved++;return append.call(this,row);};
    }
    return n;
  };
  const p=h.window.phase4.enqueue(board,[{name:'large',html:topicHtml('large',{gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201})}]);
  let slices=0;
  while(true){
    moved=0;
    if(!await h.stepOneIdleSlice())break;
    assert.ok(moved<=32,'bounded reconciliation transfers: '+moved);
    if(++slices>20)throw Error('range hydration did not converge');
    if(gap.hasAttribute('data-lazy'))assert.equal(held.children.length,0,'staging stays off-board');
  }
  assert.equal(await p,1);assert.ok(slices>2);
  assert.deepEqual(Array.from(held.children,n=>n.getAttribute('data-row')),Array.from({length:199},(_,i)=>'e'+(i+2)));
});
test('mismatched range hydration cancels before commit on reset, detach, or cursor replacement',async()=>{
  for(const mode of ['reset','detach','cursor']){
    const h=world(),board=h.mount(topicHtml('large',{lazy:true,gapCount:199,anchor:201}));
    const gap=board.querySelector('.history-gap'),held=gap.querySelector('template').content;
    gap.setAttribute('data-after','1');gap.setAttribute('data-before','201');
    const p=h.window.phase4.enqueue(board,[{name:'large',html:topicHtml('large',{gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201})}]);
    await h.stepOneIdleSlice();assert.equal(held.children.length,0);
    if(mode==='reset')h.window.wbHistory.reset();
    else if(mode==='detach')gap.remove();
    else gap.setAttribute('data-after','50');
    while(await h.stepOneIdleSlice()){}
    assert.equal(await p,0,mode);assert.equal(held.children.length,0,mode);
    assert.equal(gap.hasAttribute('data-lazy'),true,mode);
  }
});

test('matching hydration discards its staged payload when a range page narrows the gap',async()=>{
  const h=world(),board=h.mount(topicHtml('large',{lazy:true,gapCount:200,anchor:201}));
  const host=board.querySelector('.wb-history'),gap=host.querySelector('.history-gap');
  gap.setAttribute('data-after','0');gap.setAttribute('data-before','201');
  const p=h.window.phase4.enqueue(board,[{name:'large',html:topicHtml('large',{gapRows:makeRowsRange(1,200,1),gapCount:200,anchor:201})}]);
  await h.stepOneIdleSlice();
  const keep=h.window.historyKit.keep;
  h.window.historyKit.keep=function(){const k=keep.apply(this,arguments);k.visible=()=>false;return k;};
  h.window.phase4.apply(host,gap,true,'large',h.window.phase4.identity(gap),
    {topic:'large',rows_html:makeRowsRange(151,200,1),first_seq:151,last_seq:200,remaining:150},false);
  assert.equal(gap.getAttribute('data-count'),'150');
  while(await h.stepOneIdleSlice()){}
  assert.equal(await p,0);
  assert.equal(gap.hasAttribute('data-lazy'),true);
  assert.equal(gap.querySelector('template').content.children.length,0);
  const ids=Array.from(host.querySelectorAll('.timeline-row'),n=>n.getAttribute('data-row'));
  assert.equal(ids.length,51);assert.equal(new Set(ids).size,51);
});

for(const mode of ['owner fallback','automatic cleanup']) test('exhausted gap height wait resumes '+mode,()=>{
  const h=world(),board=h.mount(topicHtml('small',{gapRows:makeRowsRange(2,2,1),anchor:3}));
  const host=board.querySelector('.wb-history'),gap=host.querySelector('.history-gap');
  const row=gap.querySelector('template').content.firstElementChild;
  row.getBoundingClientRect=()=>({height:0});row.getClientRects=()=>[];
  host._wbHistoryPending=[];
  let fallback=null;
  if(mode==='owner fallback'){
    const other=h.parse(topicHtml('older',{gapRows:makeRowsRange(1,1,1)}));
    fallback=other.querySelector('.history-gap');
    gap.parentElement.insertBefore(fallback,gap);
  }else{
    host._wbHistoryFilling=true;host._wbFillPending=true;
    const ph=h.document.createElement('div');ph.setAttribute('data-wb-history-placeholder','');
    host.appendChild(ph);
  }
  const op={gap,direction:'up',fallback,height:0,row:null,loaded:mode==='owner fallback'};
  host._wbHistoryPending.push(op);
  h.window.phase4.progress([{h:host,op}]);
  assert.equal(op.row,row);assert.equal(gap.isConnected,false);
  row.getBoundingClientRect=()=>({height:1});
  h.window.phase4.progress([{h:host,op}]);
  if(mode==='owner fallback') h.window.phase4.progress([{h:host,op}]);
  assert.equal(op.done,true);assert.equal(host._wbHistoryPending.length,0);
  if(mode==='owner fallback')assert.ok(host.querySelector('[data-row="e1"]'));
  else{
    assert.equal(host._wbHistoryFilling,false);assert.equal(host._wbFillPending,false);
    assert.equal(host.querySelector('[data-wb-history-placeholder]'),null);
  }
});
