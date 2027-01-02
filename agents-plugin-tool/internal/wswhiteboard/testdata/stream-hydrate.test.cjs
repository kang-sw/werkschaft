const {test, assert, createHarness, defaultStreamBundle, readAssetSource, topicHtml, makeRowsRange, rowHtml} =
  require('../../wsdashboard/frontend-loaf-phase2-harness.cjs');
function world() {
  return createHarness(defaultStreamBundle().replace('window.wbHistory = {',
    'window.phase4 = {makeSpacer, rowHTML, progress:progressBatch, fill:fillBatch, apply:rangeApply, identity:rangeIdentity, load:load, enqueue:enqueueHydrate, schedule:scheduleSlice, flush:flushPausedSlices}; window.wbHistory = {'));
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
test('rolling eviction cancels the live effect before caching a row', () => {
  const h = world(), {host} = loaded(h);
  const row = host.querySelector('.history-live').children.at(-1);
  const entry = row.querySelector('.wb-entry'), order = [];
  entry.setAttribute('data-wb-motion', 'entry');
  h.window.wbLatestLog.cancel = root => {
    assert.equal(root, row);
    assert.equal(entry.getAttribute('data-wb-motion'), 'entry');
    order.push('cancel');
    entry.removeAttribute('data-wb-motion');
  };
  // The harness does not serialize DOM. Reflect the transient attribute
  // at the instant the real spacer implementation reads outerHTML.
  Object.defineProperty(row, 'outerHTML', {get() {
    order.push('serialize');
    return entry.hasAttribute('data-wb-motion') ?
      rowHtml(201).replace('<article', '<article data-wb-motion="entry"') : rowHtml(201);
  }});
  const spacer = h.window.phase4.makeSpacer(host, row, 20);
  assert.deepEqual(order, ['cancel', 'serialize']);
  assert.equal(h.window.phase4.rowHTML.get(spacer.getAttribute('data-wb-history-cache')), rowHtml(201));
});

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
  // A range answer lands through the layout session's read/write phases; run
  // them as the next frame would, before the hydration's next idle slice.
  h.window.wsLayoutScheduler.flush();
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

// Drive the production admission functions against one shared frame clock.
for (const [name, rowCost, firstReads] of [['count', 0, 64], ['time', 2, 2], ['overshoot', 7, 1]]) {
  test('progress and fill share the automatic '+name+' limit and resume without reordering', async () => {
    const h=world(); let now=0;
    h.window.performance.now=()=>now;
    const board=h.mount('<div>'+topicHtml('pending',{gapRows:makeRowsRange(1,200,1),anchor:201})+
      topicHtml('plain',{noGap:true}).replace(rowHtml(100),makeRowsRange(301,400,20))+'</div>');
    const hosts=board.querySelectorAll('.wb-history'), a=hosts[0], b=hosts[1];
    const gap=a.querySelector('.history-gap'), held=gap.querySelector('template').content;
    const original=Array.from(held.children);
    const op={gap,direction:'up',height:0,row:null,loaded:true};
    a._wbHistoryPending=[op]; a._wbHistoryFilling=false;
    b._wbHistoryPending=[]; b._wbHistoryFilling=true;
    let reads=0;
    for(const row of [...original,...b.querySelectorAll('.timeline-row')]) {
      const rect=row.getBoundingClientRect;
      row.getBoundingClientRect=function(){reads++;now+=rowCost;return rect.call(this);};
    }
    h.window.phase4.progress([{h:a,op}]);
    assert.equal(reads,firstReads,'stop before starting another row');
    const remaining=Array.from(held.children);
    assert.deepEqual(remaining,original.slice(0,200-firstReads),'unused speculative rows return in order');
    h.window.phase4.fill([b]);
    assert.equal(reads,firstReads,'fill cannot spend a second budget in the same frame');
    assert.equal(b._wbHistoryFilling,true);
    assert.ok(h.stat.keepApplies>0,'yield applies the reading anchor');
    let frames=0;
    while(h.rafQueue.size || h.idleQueue.size) {
      reads=0;
      h.stepFrame();
      while(await h.stepOneIdleSlice(false)) {}
      assert.ok(reads <= firstReads,'each frame stops at the first exhausted limit');
      assert.ok(++frames<500,'automatic work eventually converges');
    }
    assert.equal(op.done,true);
    assert.deepEqual(Array.from(a.querySelector('.history-live').children,n=>n.getAttribute('data-row')),
      Array.from({length:201},(_,i)=>'e'+(i+1)));
    assert.equal(b._wbHistoryFilling,false);
  });
}
test('loaded membership never permits automatic measurements while hidden', () => {
  const h=world(),w=loaded(h);
  const op={gap:w.gap,direction:'up',height:0,row:null,loaded:true};
  w.host._wbHistoryPending=[op];
  h.document.hidden=true;
  h.resetCounters();
  h.window.phase4.progress([{h:w.host,op}]);
  h.window.phase4.fill([w.host]);
  assert.equal(h.stat.reads,0);
  assert.equal(w.count(),1);
  assert.equal(w.host._wbHistoryPending[0],op);
});

for(const [cost,limit] of [[0,64],[2,2],[7,1]]) test('visible row reads leave no second budget for a loaded pending row: '+cost, async()=>{
  const h=world();let now=0,reads=0;
  h.window.performance.now=()=>now;
  const rows=makeRowsRange(1,100,20);
  const board=h.mount('<div>'+topicHtml('plain',{noGap:true}).replace(rowHtml(100),rows)+
    topicHtml('pending',{gapRows:makeRowsRange(201,300,1),anchor:301})+'</div>');
  const [a,b]=board.querySelectorAll('.wb-history');
  a._wbHistoryPending=[];a._wbHistoryFilling=true;
  const gap=b.querySelector('.history-gap'),row=b.querySelector('.history-live').children.at(-1);
  const op={gap,direction:'up',height:0,row,loaded:true};
  b._wbHistoryPending=[op];b._wbHistoryFilling=false;
  for(const r of [...a.querySelectorAll('.timeline-row'),row,...gap.querySelector('template').content.children]){
    const rect=r.getBoundingClientRect;
    r.getBoundingClientRect=function(){reads++;now+=cost;return rect.call(this);};
  }
  h.window.phase4.fill([a]);
  // Visible heights stop at 1000px even when the count cap has room.
  const consumed=reads;
  assert.equal(consumed,cost ? limit : 50);
  if(!cost) {
    // Spend the remaining count allowance with the pending production path.
    h.window.phase4.progress([{h:b,op}]);
    assert.equal(reads,64);
  }else{
    h.window.phase4.progress([{h:b,op}]);
    assert.equal(reads,consumed,'pending row is charged before geometry');
    assert.equal(op.row,row,'unmeasured pending row stays live');
  }
  let frames=0;
  while(h.rafQueue.size || h.idleQueue.size){
    reads=0;h.stepFrame();
    while(await h.stepOneIdleSlice(false)){}
    assert.ok(reads<=limit);
    assert.ok(++frames<500);
  }
  assert.equal(op.done,true);
  assert.equal(a._wbHistoryFilling,false);
});

test('cached lazy history fills to visible height on reveal and only a matching admitted page suppresses a refill', async () => {
  const h = createHarness(), history = h.window.wbHistory, queries = [];
  h.window.wbHistoryRange = query => {
    queries.push(query);
    return {topic:'cached', rows_html:rowHtml(2, 980), first_seq:2, last_seq:2, remaining:1};
  };
  const prior = h.mount(topicHtml('cached', {noGap:true, anchor:3, anchorH:420}));
  history.init(prior);
  h.stepFrame();
  const initial = history.capture(prior);

  function segment(revision, before, binding) {
    const html = topicHtml('cached', {th:revision, lazy:true, gapCount:before-1, anchor:3})
      .replace(rowHtml(3), makeRowsRange(before, 3));
    const topic = h.mount(html).querySelector('.topic'), host = topic.querySelector('.wb-history');
    const gap = host.querySelector('.history-gap');
    gap.setAttribute('data-after', '0');
    gap.setAttribute('data-before', String(before));
    host._wbCachedHeightPending = true;
    host._wbRangeSettled = binding;
    return {topic, host, gap, live:host.querySelector('.history-live')};
  }
  const first = segment('v1', 3);
  h.seenMap.set(first.topic, {visible:false});
  history.restore(first.topic, initial);
  h.stepFrame();
  assert.equal(first.host._wbHistoryFilling, true);
  assert.equal(first.host._wbCachedHeightPending, true);
  assert.equal(h.rafQueue.size, 0);
  assert.deepEqual(queries, []);
  const watch = h.watches.find(w => !w.unwatched && w.node === first.topic && w.opt.margin === '800px');
  assert.ok(watch);
  h.resetCounters();
  h.seenMap.set(first.topic, {visible:true});
  watch.opt.onChange({visible:true});
  assert.equal(h.stat.reads, 0);
  h.stepFrame();
  assert.deepEqual(queries, ['name=cached&before=3&limit=50&stubs=1']);
  assert.equal(first.live.style.minHeight, '420px', 'the short lazy shell cannot replace the prior reservation');
  assert.ok(first.host.querySelector('[data-wb-history-placeholder]'));
  await h.drainMicrotasks();
  assert.equal(first.live.querySelectorAll('.timeline-row').length, 1, 'no insertion in the fetch task');
  let frames = 0;
  while (h.rafQueue.size) {
    assert.ok(++frames < 10, 'page settlement and placeholder removal converge');
    h.stepFrame();
    await h.drainMicrotasks();
  }
  assert.equal(h.stat.readTasks.promise || 0, 0);
  assert.equal(first.host._wbHistoryFilling, false);
  assert.equal(first.live.style.minHeight, '');
  assert.equal(first.live.hasAttribute('data-wb-reserved-h'), false);
  assert.equal(first.host.querySelector('[data-wb-history-placeholder]'), null);
  assert.equal(first.gap.getAttribute('data-before'), '2');
  assert.deepEqual(h.stat.scrollJumps, [], 'page keeps the reserved height through settlement');
  const saved = history.capture(first.topic), binding = first.host._wbRangeSettled;
  assert.equal(typeof binding, 'string');
  assert.equal(first.host._wbRangeLeft, 0, 'the visible window ends this fill');
  assert.deepEqual(Array.from(saved[0].rows), ['e2', 'e3']);

  const restored = segment('v1', 2, binding);
  restored.live._rectHeight = 78;
  h.resetCounters();
  history.restore(restored.topic, saved);
  assert.equal(h.stat.reads, 0);
  assert.equal(restored.host._wbHistoryFilling, false, 'admitted page keeps the manual gap');
  h.stepFrame();
  assert.equal(restored.host._wbHistoryHeight, 78);
  assert.equal(restored.gap.hasAttribute('data-lazy'), true);
  assert.equal(h.rafQueue.size, 0);
  assert.deepEqual(queries, ['name=cached&before=3&limit=50&stubs=1']);

  const changed = segment('v2', 2, binding);
  history.restore(changed.topic, saved);
  assert.equal(changed.host._wbHistoryFilling, true);
  h.stepFrame();
  assert.deepEqual(queries, ['name=cached&before=3&limit=50&stubs=1', 'name=cached&before=2&limit=50&stubs=1']);
  assert.equal(h.requests.length, 0, 'bounded restores never hydrate the whole topic');
  history.reset();
  await h.drainMicrotasks();
  assert.equal(h.rafQueue.size, 0);
  assert.equal(changed.host.hasAttribute('data-loading'), false);
});

// Fold stubs against the real residency ledger.
function stubRow(ids) {
  const a = ids[0], z = ids.at(-1);
  return `<div class="timeline-row" data-row="e${a}" data-count="${ids.length}" data-h="35"><details class="system-run wb-lfold" data-stub="1" data-key="system:e${a}" data-history-anchor="e${a}" data-first="e${a}" data-last="e${z}" data-count="${ids.length}" data-log-count="0" data-preview="" data-items="" data-entries="${ids.map(n => 'e' + n).join(' ')}" data-routes="${ids.map(() => '0').join(' ')}"><summary><span class="lbl"></span></summary></details></div>`;
}
test('expanded stub members enter the connected budget and their row lease, and leave with the row', async () => {
  const h = createHarness(readAssetSource('wswhiteboard', 'residency-ledger.js') + '\n' +
    defaultStreamBundle().replace('window.wbHistory = {', 'window.phase4 = {makeSpacer}; window.wbHistory = {'));
  const history = h.window.wbHistory, ledger = h.window.wsResidencyLedger, queries = [], ids = [20, 45, 90];
  let answer;
  h.window.wbHistoryRange = query => { queries.push(query); return new Promise(resolve => { answer = resolve; }); };
  const board = h.mount(topicHtml('large', {noGap:true, anchor:201}).replace(rowHtml(201), stubRow(ids) + rowHtml(201)));
  const host = board.querySelector('.wb-history'), row = host.querySelector('[data-row="e20"]'), fold = row.querySelector('details');
  async function settle() {
    let frames = 0;
    do { h.stepFrame(); await h.drainMicrotasks(); assert.ok(++frames < 20, 'frames converge'); } while (h.rafQueue.size);
  }
  const nodes = () => ledger.surfaceItemNodes('whiteboard', host._wbRollingOwner);
  history.init(board);
  await settle();
  const closed = nodes(), bar = ledger.countDomNodes(row);
  assert.equal(closed, bar + ledger.countDomNodes(host.querySelector('[data-row="e201"]')), 'a stub costs its bar only');
  fold.open = true;
  h.dispatchDoc('toggle', {target:fold});
  assert.deepEqual(queries, ['name=large&fold=e20&through=e90&before=91&limit=200']);
  answer({topic:'large', incarnation:'', fold:{first:'e20', last:'e90'}, first_seq:20, last_seq:90,
    rows_html:ids.map(n => `<article class="wb-entry system" id="e${n}" data-entry="e${n}"><p><b></b></p></article>`).join('')});
  await settle();
  assert.equal(fold.querySelectorAll('.wb-entry').length, 3);
  assert.equal(nodes(), closed + 9, 'every mounted member node is counted');
  assert.equal(host.querySelectorAll('.timeline-row').length, 2, 'an open fold is still one row');
  ledger.configure({connectedNodes:closed + 9});
  assert.equal(ledger.canAutoExpand('whiteboard'), true);
  ledger.configure({connectedNodes:closed + 8});
  assert.equal(ledger.canAutoExpand('whiteboard'), false, 'members alone can pause automatic history');
  assert.equal(history.hold(row), true);
  history.evictOffscreen(board, {offscreenTopic:true});
  h.dispatchDoc('focusin', {target:fold});
  await settle();
  const lease = ledger.leasesFor(host._wbRollingOwner + ':e20');
  assert.deepEqual(Array.from(lease, l => [l.reason, l.nodes]), [['nav-transaction', bar + 9]], 'the hold protects the expanded size');
  assert.equal(h.window.phase4.makeSpacer(host, row, 35), null, 'a held row stays');
  history.release(row);
  // Leaving exhaustion wakes automatic history; settle that pass first.
  ledger.resetLimits();
  await settle();
  // This DOM does not serialize. Mirror the mounted members into the string.
  Object.defineProperty(row, 'outerHTML', {get:() => stubRow(ids).replace('</summary>', '</summary>' + Array.from(row.querySelectorAll('.wb-entry'), n => `<article id="${n.id}"></article>`).join(''))});
  const spacer = h.window.phase4.makeSpacer(host, row, 35);
  assert.equal(spacer.getAttribute('data-count'), '3', 'spacers count members');
  assert.equal(row.querySelectorAll('.wb-entry').length, 0, 'fetched members never reach the permanent row store');
  // An offscreen pass recounts the host without rolling the row back in.
  history.evictOffscreen(board, {offscreenTopic:true});
  await settle();
  assert.equal(nodes(), closed - bar + 1, 'the row and its members left the connected budget');
  assert.equal(queries.length, 1, 'eviction asks nothing');
});

test('hydrateRangeGap applies kit.keep when merging a hydrated fold into an adjacent SSR fold', async () => {
  const h = world();
  const ssrFold = (a, b) => {
    let entries = '';
    for (let i = a; i <= b; i++) {
      entries += `<article class="wb-entry system" id="e${i}" data-entry="e${i}"><time class="entry-at">c${i}</time></article>`;
    }
    return `<div class="timeline-row" data-row="e${a}" data-count="${b - a + 1}" data-from="c${a}" data-to="c${b}"><details class="system-run wb-lfold" data-key="system:e${a}" data-history-anchor="e${a}"><summary><span class="lbl"></span><span class="wb-fpv"></span></summary>${entries}</details></div>`;
  };
  const board = h.mount(topicHtml('seam', {lazy: true, gapCount: 19, anchor: 30}).replace(rowHtml(30), ssrFold(20, 30)));
  const gap = board.querySelector('.history-gap');
  gap.setAttribute('data-after', '0');
  gap.setAttribute('data-before', '20');
  const full = topicHtml('seam', {gapRows: makeRowsRange(1, 9, 1) + ssrFold(10, 29), gapCount: 29, anchor: 30}).replace(rowHtml(30), ssrFold(20, 30));
  const beforeKeeps = h.stat.keepApplies;
  const p = h.window.phase4.enqueue(board, [{name: 'seam', html: full}]);
  let slices = 0;
  while (await h.stepOneIdleSlice()) {
    assert.ok(++slices < 20, 'hydrateRangeGap converges');
  }
  assert.equal(await p, 1);
  assert.equal(h.stat.keepApplies, beforeKeeps + 1, 'kit.keep applied across SSR fold seam merge');
  const liveRow = board.querySelector('.history-live > .timeline-row');
  assert.equal(liveRow.getAttribute('data-row'), 'e10');
  assert.equal(liveRow.getAttribute('data-count'), '21');
  assert.equal(liveRow.querySelectorAll('.wb-entry').length, 21);
  assert.equal(gap.querySelector('template').content.children.length, 9);
});
