const {test, assert, fs, vm, path, createHarness} = require('../frontend-loaf-phase2-harness.cjs');
const dir=path.join(__dirname,'../assets');
function fixture() {
  const h=createHarness(), c=h.ctx, frames=[], requests=[], calls=[];
  const board=h.mount('<div class="board"><section class="topic" data-topic="existing"></section><button class="closed-more" data-closed-next="30" data-closed-more="10"></button></div>').firstElementChild;
  const proto=Object.getPrototypeOf(board);
  proto.replaceChild=function(n,old){this.insertBefore(n,old);this.removeChild(old);return old;};
  // Match selectors against the document before restricting descendants, as
  // native querySelectorAll allows the scoped root to match an ancestor part.
  const q=(s,r=board)=>{
    let tree=r;while(tree.parentNode)tree=tree.parentNode;
    return Array.from(tree.querySelectorAll(s)).filter(n=>n!==r&&r.contains(n));
  };
  Object.assign(c,{window:h.window,doc:h.document,boardSwapGen:0,rid:'r',boardPaged:{},boardLone:{},boardSeen:{},
    q,boardQ:s=>q(s),frag:html=>h.parse(html),requestAnimationFrame:fn=>frames.push(fn),
    fetch:()=>new Promise(resolve=>requests.push(resolve)),boardKeep:()=>{calls.push('keep');return {h:{apply(){calls.push('apply');}}};},
    topicKey:n=>n.matches('section.topic[data-topic]')?n.getAttribute('data-topic'):null,
    topicSeen:n=>n.getAttribute('data-th'),boardNodes:html=>h.parse(html).children.slice(),
    frameKeep:()=>[],frameKept(){},frameGrafts:()=>[],frameGraftable:()=>null,boardSheetGraftable:()=>null});
  h.window.fetch=c.fetch;
  for(const name of ['watchBoard','bandBoard','restoreOpen','bindCapsuleNotes','mermaid','math'])
    c[name]=scope=>{assert.ok(scope&&scope!==board);assert.notEqual(scope.getAttribute('data-topic'),'existing');calls.push([name,scope]);};
  for(const name of ['wbBindBoard','wbAgo'])h.window[name]=scope=>calls.push([name,scope]);
  h.window.WsCards={pinnedTopic:()=>false,decorate:scope=>calls.push(['decorate',scope]),
    countTopics:()=>calls.push('count'),syncUnheldAsks:()=>calls.push('asks'),
    docked:()=>[],weave:want=>({board:want,pins:[]}),settle(el,plan){
      for(const child of el.children.slice())if(!plan.board.includes(child))child.remove();
      for(const child of plan.board)el.appendChild(child);
    }};
  h.window.WsJank={begin(k,m,only){assert.equal(only,true);calls.push(m.op);return {};},end(){calls.push('end');}};
  h.window.WsBoardAnchor={settle:()=>calls.push('anchor')};
  c.boardDialSync=()=>calls.push('dial');c.syncWbUpdateItems=()=>calls.push('items');
  vm.runInContext(fs.readFileSync(path.join(dir,'dashboard-conv-closed.js'),'utf8'),c);
  const morph=fs.readFileSync(path.join(dir,'dashboard-board.js'),'utf8').split('  function morphBoard(')[1].split('  // --- incremental board inputs')[0];
  vm.runInContext('function morphBoard('+morph,c);
  let stamp='one';
  h.document.querySelector=()=>({getAttribute:()=>stamp});
  return {h,c,board,q,calls,requests,frames,stamp:v=>{stamp=v;},
    btn:q('button')[0],step(){assert.ok(frames.length);frames.shift()();}};
}
const topic=n=>'<section class="topic closed" data-topic="'+n+'"></section>';
function page(n,tail=true){return '<div class="closed-page">'+Array.from({length:n},(_,i)=>topic('old'+i)).join('')+(tail?'<button class="closed-more" data-closed-next="35" data-closed-more="5"></button>':'')+'</div>';}
async function flush(){for(let i=0;i<12;i++)await Promise.resolve();}
async function respond(f,html){f.requests.at(-1)({ok:true,json:()=>Promise.resolve({html})});await flush();}
test('closed topics install two per frame, decorate only inserted scopes and finalize once',async()=>{
  const f=fixture();let settled=false;const p=f.c.loadClosed(f.btn).then(v=>{settled=true;return v;});
  await respond(f,page(5));assert.equal(f.q('.closed-page').length,0);
  f.step();assert.equal(f.q('.closed-page > section.topic').length,2);assert.equal(settled,false);
  let tail=f.q('button.closed-more').at(-1);
  assert.equal(tail.disabled,true);assert.equal(tail.getAttribute('data-closed-next'),'32');assert.equal(tail.getAttribute('data-closed-more'),'8');
  f.step();assert.equal(f.q('.closed-page > section.topic').length,4);assert.equal(settled,false);
  f.step();assert.equal(await p,true);
  assert.equal(tail.disabled,false);assert.equal(tail.getAttribute('data-closed-next'),'35');assert.equal(tail.getAttribute('data-closed-more'),'5');
  for(const k of ['keep','apply'])assert.equal(f.calls.filter(x=>x===k).length,3);
  for(const k of ['count','asks','anchor','dial','items'])assert.equal(f.calls.filter(x=>x===k).length,1);
  for(const k of ['decorate','bindCapsuleNotes','bandBoard'])assert.equal(f.calls.filter(x=>Array.isArray(x)&&x[0]===k).length,5);
  assert.equal(f.calls.filter(x=>x==='closed-topics:batch').length,3);
});
test('morph between batches carries the committed page, recomputes cursor and leaves a clickable tail',async()=>{
  const f=fixture(),p=f.c.loadClosed(f.btn);
  await respond(f,page(5));f.step();
  assert.equal(f.q(".closed-page > section.topic",f.q(".closed-page")[0]).length,2,"scoped ancestor selector includes direct children");
  f.c.morphBoard(f.board,topic('old0')+'<button class="closed-more" data-closed-next="31" data-closed-more="9"></button>');
  const tail=f.q('button.closed-more').at(-1);
  assert.ok(tail&&tail.isConnected);assert.equal(tail.getAttribute('data-closed-next'),'32');assert.equal(tail.getAttribute('data-closed-more'),'8');
  f.step();assert.equal(await p,false);assert.equal(tail.disabled,false);
  assert.equal(f.q('section.topic[data-topic]').filter(n=>n.getAttribute('data-topic')==='old0').length,1);
  assert.equal(f.q('section.topic[data-topic]').length,2);
  const resumed=f.c.loadClosed(tail);await respond(f,'<div class="closed-page">'+topic('old2')+'</div>');f.step();
  assert.equal(await resumed,true);assert.equal(f.q('section.topic[data-topic]').length,3);
});
test('deduplication is checked at commit time and final page reuses the original tail until settled',async()=>{
  const f=fixture(),p=f.c.loadClosed(f.btn);await respond(f,page(3,false));
  f.board.insertBefore(f.h.parse(topic('old0')).firstElementChild,f.btn);
  f.step();assert.equal(f.q('.closed-slot').length,1);assert.equal(f.btn.isConnected,true);assert.equal(f.btn.disabled,true);
  f.step();assert.equal(await p,true);assert.equal(f.q('button').length,0);
  assert.equal(f.q('section.topic[data-topic]').filter(n=>n.getAttribute('data-topic')==='old0').length,1);
});
test('image stamp changes refetch before any closed topic is installed',async()=>{
  const f=fixture(),p=f.c.loadClosed(f.btn);f.stamp('two');await respond(f,page(1));
  assert.equal(f.requests.length,2);assert.equal(f.frames.length,0);
  await respond(f,page(1));f.step();assert.equal(await p,true);
});
test('session reset and detached page cancel queued batches without final synchronization',async()=>{
  for(const mode of ['reset','detach']){
    const f=fixture(),p=f.c.loadClosed(f.btn);await respond(f,page(5));f.step();
    const tail=f.q('button').at(-1),before=f.q('section.topic').length;
    if(mode==='reset'){f.c.boardSwapGen++;f.c.rid='other';}else f.q('.closed-page')[0].remove();
    f.step();assert.equal(await p,false);assert.equal(tail.disabled,false);
    assert.equal(f.calls.includes('count'),false);if(mode==='reset')assert.equal(f.q('section.topic').length,before);
  }
});

test('cancelled jump drops fetched pages and queued archive batches',async()=>{
  for(const when of ['fetch','batch']){
    const f=fixture(),attempt={cancelled:false,controller:new AbortController()};
    const p=f.c.loadClosed(f.btn,attempt);
    if(when==='batch')await respond(f,page(5));
    attempt.cancelled=true;attempt.controller.abort();
    if(when==='fetch')await respond(f,page(5));else f.step();
    assert.equal(await p,false);
    assert.equal(f.q('.closed-page').length,0);
    assert.equal(f.btn.disabled,false);
    assert.equal(Object.keys(f.c.boardPaged).length,0);
  }
});

test('replacement unloaded jump waits for cancelled loader with one persistent cursor',async()=>{
  for(const when of ['fetch','batch']){
    const f=fixture(),navigated=[];
    const text=require('./asset-source.cjs').readAssetSource('wsdashboard','dashboard-frames.js');
    const source=text.slice(text.indexOf('  function boardJump('),text.indexOf('  function captureBoardHistory('));
    Object.assign(f.c,{AbortController,grid:false,$:id=>f.q('[id="'+id+'"]')[0],
      boardBoxes:()=>[f.board],inBoard:n=>f.board.contains(n),
      BoardViewport:{beginUpdate(){return {};},commitUpdate(){}}});
    f.h.window.WsBoardAnchor.owner=()=>null;
    f.h.window.wbHistory={loadTarget(_box,id){
      const target=f.q('[id="'+id+'"]')[0];
      if(target)navigated.push(id);
      return target;
    }};
    vm.runInContext(source+'; boardJump("e1");',f.c);
    assert.equal(f.btn.disabled,true);
    if(when==='batch'){await respond(f,page(5,false));f.step();}
    vm.runInContext('boardJump("e2");',f.c);
    assert.equal(f.requests.length,1,'replacement waits for the previous owner');
    if(when==='fetch')await respond(f,page(5,false));else {f.step();await flush();}
    assert.equal(f.requests.length,2,'cleanup resumes the current jump');
    assert.equal(f.btn.disabled,true,'new loader owns the same cursor');
    await respond(f,'<div class="closed-page"><section class="topic closed" id="e2" data-topic="B"></section></div>');
    f.step();await flush();
    assert.deepEqual(navigated,['e2']);
  }
});

function closedBridge() {
  const f = fixture(), c = f.c, holds = new Set(), focus = [], notices = [];
  let releaseCount = 0;
  Object.assign(c, {AbortController, effectJumpEpoch:0, live:false, tkApi:null,
    sessionCurrent:() => () => true, cancelBoardJump() {}, onSessionReset() {},
    region:() => f.board, toast: key => notices.push(key), wsT:key => key,
    boardTopicFetch:async name => ({name,html:topic(name)}),
    boardStubTarget:async name => f.q('section.topic[data-topic]').find(n => n.getAttribute('data-topic') === name)
  });
  f.h.window.WsBoardVirtual = {holdTarget(name) {
    holds.add(name); return () => {holds.delete(name); releaseCount++;};
  }};
  f.h.window.WsCards.unfoldTopic = () => {};
  f.h.window.wbHistory = {seekPalette:async (owner,row,opts) => {
    assert.equal(owner.getAttribute('data-topic'),'past-cap');
    assert.equal(opts.origin,'click');
    assert.ok(holds.has('past-cap'));
    return {setAttribute() {},focus() {focus.push(row.entry);}};
  }};
  const {readAssetSource} = require('./asset-source.cjs');
  const source = readAssetSource('wsdashboard','dashboard-tracker-palette.js');
  vm.runInContext(source.slice(source.indexOf('  function paletteText('),source.indexOf('  function tkMount(')), c);
  const pick = () => f.h.window.WsBoardPaletteBridge.pick({kind:'board-entry',topic:'past-cap',entry:'e7657'}, {origin:'click'});
  return {f,c,holds,focus,notices,pick,releases:() => releaseCount};
}

test('bridge selects a single closed topic beyond cap without paging or moving cursor', async () => {
  const {f,c,holds,focus,notices,pick,releases} = closedBridge();
  await pick();
  assert.deepEqual(notices,[]);
  assert.deepEqual(focus,['e7657']);
  assert.equal(f.requests.length,0, 'no closed-page traversal');
  assert.equal(f.q('section.topic').length,2, 'exactly one owner added');
  assert.equal(f.btn.getAttribute('data-closed-next'),'30');
  assert.equal(c.boardLone['past-cap'],true);
  assert.equal(releases(),1); assert.equal(holds.size,0);
});

for (const change of ['stable','generation','images']) test('closed pick retries one stale generation then sees '+change, async () => {
  const {f,c,holds,focus,notices,pick,releases} = closedBridge();
  const reads = [];
  c.boardTopicFetch = async name => {
    reads.push(name);
    if (reads.length === 1 || change === 'generation') c.boardSwapGen++;
    else if (change === 'images') f.stamp('two');
    return {name,html:topic(name).replace('<section','<section data-th="v'+reads.length+'"')};
  };
  await pick();
  assert.deepEqual(reads,['past-cap','past-cap']);
  assert.equal(releases(),1); assert.equal(holds.size,0);
  if (change === 'stable') {
    assert.equal(c.boardPaged['past-cap'].getAttribute('data-th'),'v2');
    assert.deepEqual(focus,['e7657']);
    assert.deepEqual(notices,[]);
  } else {
    assert.equal(f.q('.closed-page').length,0);
    assert.deepEqual(Object.keys(c.boardPaged),[]);
    assert.deepEqual(Object.keys(c.boardLone),[]);
    assert.deepEqual(focus,[]);
    assert.deepEqual(notices,['js.whiteboard.jump.missing']);
  }
});
