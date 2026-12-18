// ../../wswhiteboard/assets/layout-phase.js: reads queued for a frame all run before any
// write queued for it, in one frame; a write that queues a read gets it in
// a future frame; a failing step never stops the rest; an explicit flush
// applies one read/write batch without forcing a second layout.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const test = require('node:test');

const src = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/layout-phase.js'), 'utf8');

function load(extra = {}) {
  const frames = [], thrown = [], resets = [];
  const window = {
    performance: { now: () => 0 },
    requestAnimationFrame(fn) { frames.push(fn); return frames.length; },
    cancelAnimationFrame(id) { frames[id - 1] = null; }
  };
  Object.assign(window, extra);
  const ctx = vm.createContext({ window, requestAnimationFrame: window.requestAnimationFrame, cancelAnimationFrame: window.cancelAnimationFrame, setTimeout: fn => { try { fn(); } catch (e) { thrown.push(e); } }, onSessionReset: fn => resets.push(fn) });
  vm.runInContext(src + '\nthis.api = { wsReadPhase, wsWritePhase, wsPostWriteRead, wsLayoutFlush };', ctx);
  const tick = () => { const live = frames.splice(0).filter(Boolean); live.forEach(fn => fn()); return live.length; };
  return { ctx, api: ctx.api, frames, tick, thrown, window, reset: () => resets.forEach(fn => fn()) };
}

test('a session reset drops the bundle\'s queued steps and keeps the outer scripts\'', () => {
  const { api, frames, tick, window, reset } = load(), log = [];
  api.wsReadPhase(() => log.push('r-old'));
  api.wsWritePhase(() => log.push('w-old'));
  window.wsReadPhase(() => log.push('r-outer'));
  window.wsWritePhase(() => log.push('w-outer'));
  reset();
  api.wsReadPhase(() => log.push('r-new'));
  tick();
  assert.deepEqual(log, ['r-outer', 'r-new', 'w-outer'], 'the ended session\'s steps never run');
  assert.equal(tick(), 0);
  api.wsWritePhase(() => log.push('w-old2'));
  reset();
  assert.equal(frames.filter(Boolean).length, 0, 'a reset that empties the queues drops their frame');
  api.wsWritePhase(() => log.push('w-next'));
  tick();
  assert.deepEqual(log.slice(3), ['w-next'], 'the next queue schedules a frame of its own');
});

test('reads run before writes, in one frame', () => {
  const { api, frames, tick } = load(), log = [];
  api.wsWritePhase(() => log.push('w1'));
  api.wsReadPhase(() => log.push('r1'));
  api.wsWritePhase(() => log.push('w2'));
  api.wsReadPhase(() => log.push('r2'));
  assert.equal(frames.length, 1, 'one frame for the batch');
  assert.deepEqual(log, [], 'nothing runs before the frame');
  tick();
  assert.deepEqual(log, ['r1', 'r2', 'w1', 'w2']);
  assert.equal(tick(), 0, 'no frame left over');
});

test('scrollOnly runs after all reads and before ordinary writes only in the primary batch', () => {
  const { api, window, tick, thrown } = load(), log = [];
  const correction = key => ({ owner: 'board', key, gen: 1, scrollOnly: true });
  api.wsWritePhase(() => log.push('rail'));
  api.wsReadPhase(() => {
    log.push('read');
    api.wsWritePhase(() => log.push('second'), correction('second'));
    api.wsWritePhase(() => log.push('board'));
  });
  api.wsReadPhase(() => log.push('last read'), correction('read'));
  api.wsWritePhase(() => {
    log.push(window.wsLayoutScheduler.phase());
    api.wsWritePhase(() => log.push('next ordinary'));
    api.wsWritePhase(() => log.push('next correction'), correction('next'));
    api.wsLayoutFlush();
  }, correction('first'));
  api.wsPostWriteRead(() => {
    log.push('post');
    api.wsWritePhase(() => log.push('trailing ordinary'));
    api.wsWritePhase(() => {
      log.push('trailing correction');
      api.wsWritePhase(() => log.push('from trailing'), correction('late'));
    }, correction('trailing'));
  });
  tick();
  assert.deepEqual(log, ['read', 'last read', 'write', 'second', 'rail', 'board',
    'post', 'trailing ordinary', 'trailing correction']);
  log.length = 0;
  tick();
  assert.deepEqual(log, ['next correction', 'from trailing', 'next ordinary']);
  assert.equal(tick(), 0);
  assert.deepEqual(thrown, []);
});

test('scrollOnly replacements join the new FIFO tail and keep position within the same group', () => {
  const { api, tick } = load(), log = [];
  const queue = (key, value, scrollOnly) =>
    api.wsWritePhase(() => log.push(value), { owner: 'board', key, gen: 2, scrollOnly });
  const ordinary = queue('a', 'old a', false);
  const demoted = queue('b', 'old b', true);
  const promoted = queue('c', 'old c', false);
  const correction = queue('d', 'old d', true);
  queue('e', 'ordinary peer', false);
  queue('f', 'correction peer', true);
  queue('b', 'now ordinary', false);
  queue('c', 'now correction', true);
  queue('a', 'ordinary', false);
  queue('d', 'correction', true);
  for (const old of [ordinary, demoted, promoted, correction]) old.cancel();
  tick();
  assert.deepEqual(log, ['correction', 'correction peer', 'now correction',
    'ordinary', 'ordinary peer', 'now ordinary']);
  assert.equal(tick(), 0);
});

test('scrollOnly changes to a draining batch defer both replacement directions', () => {
  const { api, tick, thrown } = load(), log = [];
  const job = (key, scrollOnly) => ({ owner: 'board', key, scrollOnly });
  api.wsWritePhase(() => {
    log.push('first');
    api.wsWritePhase(() => log.push('ordinary'), job('a', false));
    api.wsWritePhase(() => log.push('correction'), job('b', true));
  }, job('first', true));
  api.wsWritePhase(() => log.push('old correction'), job('a', true));
  api.wsWritePhase(() => log.push('old ordinary'), job('b', false));
  api.wsWritePhase(() => log.push('peer'));
  tick();
  assert.deepEqual(log, ['first', 'peer']);
  tick();
  assert.deepEqual(log, ['first', 'peer', 'correction', 'ordinary']);
  assert.equal(tick(), 0);
  assert.deepEqual(thrown, []);
});

test('scrollOnly honors ticket cancellation, owner teardown and generation fences', () => {
  const { api, window, tick, thrown } = load(), log = [];
  const job = { owner: 'board', key: 'hold', gen: 3, scrollOnly: true };
  const queue = (name, overrides) => api.wsWritePhase(() => log.push(name), { ...job, ...overrides });
  queue('cancelled ticket', { key: 'ticket' }).cancel();
  queue('superseded', { owner: 'other' });
  api.wsReadPhase(() => log.push('new read'), { ...job, owner: 'other', gen: 4 });
  api.wsWritePhase(() => {
    log.push('teardown');
    window.wsLayoutScheduler.cancelOwner('board');
  }, { ...job, owner: 'sibling' });
  queue('cancelled owner');
  assert.equal(queue('stale', { gen: 2 }).queued, false);
  tick();
  assert.deepEqual(log, ['new read', 'teardown']);
  assert.equal(queue('revived').queued, false);
  assert.equal(queue('fresh', { gen: 4 }).queued, true);
  tick();
  assert.deepEqual(log, ['new read', 'teardown', 'fresh']);
  assert.deepEqual(thrown, []);
});

test('overlapping frame holds release independently and only once', () => {
  const {api,window,tick}=load(),log=[];
  api.wsReadPhase(()=>log.push('read'));
  const releaseA=window.wsLayoutScheduler.holdFrames(),releaseB=window.wsLayoutScheduler.holdFrames();
  assert.equal(tick(),0,'hold cancels the already queued frame');
  releaseA(); releaseA();
  api.wsWritePhase(()=>log.push('write'));
  assert.equal(tick(),0,'another hold still blocks new frames');
  releaseB(); assert.equal(tick(),1);
  assert.deepEqual(log,['read','write']);
  assert.equal(tick(),0);
});

test('a write that queues a read defers it to the next frame', () => {
  const { api, tick } = load(), log = [];
  api.wsReadPhase(() => { log.push('r1'); api.wsWritePhase(() => { log.push('w1'); api.wsReadPhase(() => log.push('r2')); }); });
  api.wsWritePhase(() => log.push('w0'));
  tick();
  assert.deepEqual(log, ['r1', 'w0', 'w1']);
  tick();
  assert.deepEqual(log, ['r1', 'w0', 'w1', 'r2']);
  assert.equal(tick(), 0);
});

test('a failing step is reported and never stops the rest', () => {
  const { api, tick, thrown } = load(), log = [];
  api.wsReadPhase(() => { throw new Error('boom'); });
  api.wsReadPhase(() => log.push('r'));
  api.wsWritePhase(() => log.push('w'));
  tick();
  assert.deepEqual(log, ['r', 'w']);
  assert.equal(thrown.length, 1);
  assert.equal(thrown[0].message, 'boom');
});

test('wsLayoutFlush settles the queues now and drops the frame', () => {
  const { api, frames, tick } = load(), log = [];
  api.wsWritePhase(() => log.push('w'));
  api.wsReadPhase(() => log.push('r'));
  api.wsLayoutFlush();
  assert.deepEqual(log, ['r', 'w']);
  assert.equal(frames.filter(Boolean).length, 0, 'the scheduled frame is cancelled');
  assert.equal(tick(), 0);
  api.wsLayoutFlush();
  assert.deepEqual(log, ['r', 'w'], 'an empty flush runs nothing');
});

test('a step that queues itself forever yields to the next frame', () => {
  const { api, tick } = load();
  let n = 0;
  const again = () => { n++; api.wsReadPhase(again); };
  api.wsReadPhase(again);
  tick();
  assert.equal(n, 8, 'eight rounds a flush');
  tick();
  assert.equal(n, 16, 'the rest goes on next frame');
});

test('non-functions are ignored', () => {
  const { api, frames } = load();
  api.wsReadPhase(null);
  api.wsWritePhase('x');
  assert.equal(frames.length, 0);
});

test('nested reads and their writes share one flush with no read after a write', () => {
  const { api, tick } = load(), log = [];
  let dirty = true, flushes = 0;
  const read = name => { if (dirty) { flushes++; dirty = false; } log.push(name); };
  const write = name => { dirty = true; log.push(name); };
  api.wsWritePhase(() => write('apply-existing'));
  api.wsReadPhase(() => {
    read('read-parent');
    api.wsWritePhase(() => {
      write('apply-computed');
      api.wsReadPhase(() => read('read-next-frame'));
    });
    api.wsReadPhase(() => read('read-nested'));
  });
  api.wsLayoutFlush();
  assert.deepEqual(log, ['read-parent', 'read-nested', 'apply-existing', 'apply-computed']);
  assert.equal(flushes, 1);
  tick();
  assert.equal(log.at(-1), 'read-next-frame');
  assert.equal(flushes, 2, 'only the future frame can measure the writes');
});

test('a reentrant flush cannot read through a final write', () => {
  const { api, tick } = load(), log = [];
  api.wsWritePhase(() => {
    log.push('write');
    api.wsReadPhase(() => log.push('read-later'));
    api.wsLayoutFlush();
  });
  api.wsLayoutFlush();
  assert.deepEqual(log, ['write']);
  tick();
  assert.deepEqual(log, ['write', 'read-later']);
});

test('owner/key coalescing preserves order and replacement ticket independence', () => {
  const {window, tick} = load(), s = window.wsLayoutScheduler, log = [];
  const job = {owner:'a', key:'x', gen:2};
  const old = s.readPhase(() => log.push('old'), job);
  s.readPhase(() => log.push('other'), {owner:'b',key:'x'});
  s.readPhase(() => log.push('new'), job);
  old.cancel();
  assert.equal(s.readPhase(() => log.push('stale'), {...job,gen:1}).queued, false);
  s.writePhase(() => log.push('write'), job);
  tick();
  assert.deepEqual(log, ['new','other','write']);
});

test('ticket and owner cancellation include the currently draining batch', () => {
  const {window,tick} = load(), s = window.wsLayoutScheduler, log = [];
  s.readPhase(() => s.cancelOwner('a'));
  s.readPhase(() => log.push('cancelled batch'), {owner:'a',key:'x',gen:4});
  s.writePhase(() => log.push('cancelled write'), {owner:'a',key:'x',gen:4});
  const ticket = s.readPhase(() => log.push('ticket'));
  ticket.cancel(); ticket.cancel();
  tick();
  assert.deepEqual(log, []);
  assert.equal(s.readPhase(() => {}, {owner:'a',key:'x',gen:4}).queued, false);
  assert.equal(s.readPhase(() => log.push('new'), {owner:'a',key:'x',gen:5}).queued, true);
  tick(); assert.deepEqual(log,['new']);
});

test('read count cap yields while computed writes still apply', () => {
  const {window,tick} = load({performance:{now:()=>0}}), s = window.wsLayoutScheduler;
  let reads=0, writes=0;
  for (let i=0;i<600;i++) s.readPhase(() => { reads++; s.writePhase(()=>writes++); });
  tick(); assert.equal(reads,512); assert.equal(writes,512);
  tick(); assert.equal(reads,600); assert.equal(writes,600);
});

test('read time budget yields with a fake clock', () => {
  let clock=0;
  const {window,tick} = load({performance:{now:()=>clock}}), s=window.wsLayoutScheduler, log=[];
  s.readPhase(()=>{clock+=8;log.push('first');s.writePhase(()=>log.push('write'));});
  s.readPhase(()=>log.push('second'));
  tick(); assert.deepEqual(log,['first','write']);
  tick(); assert.deepEqual(log,['first','write','second']);
});

test('double installation reuses singleton and does not lose pending work', () => {
  const {ctx,window,tick} = load(), s=window.wsLayoutScheduler, log=[];
  s.readPhase(()=>log.push(s.phase()));
  vm.runInContext(src,ctx);
  assert.equal(window.wsLayoutScheduler,s);
  s.writePhase(()=>{log.push(s.phase());s.readPhase(()=>log.push('later'));s.flush();});
  tick(); assert.deepEqual(log,['read','write']);
  assert.equal(s.phase(),'');tick(); assert.deepEqual(log,['read','write','later']);
});

for (const mode of ['record','throw']) test('phase assertions: '+mode, () => {
  let records=[], patches=0;
  class Element {
    getBoundingClientRect(){return {};}
    get scrollTop(){return 0;}
    set scrollTop(v){}
    get innerText(){return '';}
  }
  class MutationObserver {
    constructor(){patches++;} observe(){}
    takeRecords(){const r=records;records=[];return r;}
  }
  const errors=[];
  const {window,tick,thrown}=load({wsLayoutPhaseAssert:mode,Element,MutationObserver,document:{},console:{error:(...args)=>errors.push(args)}});
  const s=window.wsLayoutScheduler, log=[];
  s.readPhase(()=>{records.push({type:'attributes'},{type:'characterData'},{type:'childList'});}, {owner:'test',key:'mutator'});
  s.writePhase(()=>{const e=new Element();e.getBoundingClientRect();void e.scrollTop;void e.innerText;});
  s.writePhase(()=>log.push('survived'));
  tick();
  assert.equal(patches,1);assert.equal(s.violations.length,6);assert.equal(errors.length,6);
  assert.match(s.violations[0].detail,/test\/mutator/);
  assert.equal(thrown.length,mode==='throw'?6:0);assert.deepEqual(log,['survived']);
});

test('assertions off installs no observer and patches no prototypes', () => {
  class Element {getBoundingClientRect(){return {};}}
  const original=Element.prototype.getBoundingClientRect;
  const {window}=load({Element,MutationObserver:class {constructor(){throw Error('must not install');}},document:{}});
  assert.equal(Element.prototype.getBoundingClientRect,original);
  assert.equal(window.wsLayoutScheduler.violations.length,0);
});

test('coalescing a pending reader during the batch preserves its position', () => {
  const {window,tick} = load(), s=window.wsLayoutScheduler, log=[];
  const job={owner:'a',key:'x'};
  s.readPhase(()=>s.readPhase(()=>log.push('replacement'),job));
  s.readPhase(()=>log.push('old'),job);
  s.readPhase(()=>log.push('peer'));
  tick();assert.deepEqual(log,['replacement','peer']);
});

test('a dashboard arriving after standalone install retains timed phase spans', () => {
  const {ctx,window}=load(), spans=[];
  ctx.spans=spans;
  vm.runInContext('(function(){ var WsJank={begin:function(group,op){spans.push(op);return op;},end:function(){}};' + src + ';wsLayoutFlush(true);})();',ctx);
  assert.deepEqual(spans,['geometryReads','applyWrites']);
  assert.equal(window.wsLayoutScheduler.phase(),'');
});

test('post-write stage and one trailing round defer all late work', () => {
  const {window,tick}=load(), s=window.wsLayoutScheduler, log=[];
  s.readPhase(()=>{log.push(s.phase());s.postWriteRead(()=>log.push('from-read'));});
  s.writePhase(()=>{log.push(s.phase());s.writePhase(()=>log.push('ordinary-next'));s.postWriteRead(()=>log.push('from-write'));});
  s.postWriteRead(()=>{
    log.push(s.phase());
    s.readPhase(()=>log.push('read-next'));
    s.postWriteRead(()=>log.push('post-next'));
    s.writePhase(()=>{
      log.push(s.phase());
      s.writePhase(()=>log.push('write-next'));
      s.readPhase(()=>log.push('trailing-read-next'));
      s.postWriteRead(()=>log.push('trailing-post-next'));
    });
  });
  s.flush();
  assert.deepEqual(log,['read','write','post-write-read','from-read','from-write','write']);
  tick();
  assert.deepEqual(log.slice(6),['read-next','trailing-read-next','ordinary-next','write-next','post-next','trailing-post-next']);
  assert.equal(tick(),0);
});

test('post-write coalescing, cancellation, generations and session reset', () => {
  const {window,api,tick,reset}=load(), s=window.wsLayoutScheduler, log=[], job={owner:'a',key:'p',gen:4};
  const old=s.postWriteRead(()=>log.push('old'),job);
  s.postWriteRead(()=>log.push('new'),job); old.cancel();
  assert.equal(s.postWriteRead(()=>{}, {...job,gen:3}).queued,false);
  api.wsPostWriteRead(()=>log.push('session')); reset();
  tick(); assert.deepEqual(log,['new']);
  s.postWriteRead(()=>s.cancelOwner('a'));
  s.postWriteRead(()=>log.push('cancelled'),job);
  tick(); assert.deepEqual(log,['new']);
  assert.equal(s.postWriteRead(()=>{},job).queued,false);
  const handle=s.postWriteRead(()=>log.push('ticket'),{...job,gen:5});handle.cancel();
  assert.equal(tick(),0);
  s.postWriteRead(()=>log.push('outside'));
  tick(); assert.deepEqual(log,['new','outside']);
});

test('post-write mutation and trailing geometry assertions', () => {
  let records=[];
  class Element {getBoundingClientRect(){return {};}}
  class MutationObserver {observe(){} takeRecords(){const r=records;records=[];return r;}}
  const {window,tick}=load({wsLayoutPhaseAssert:'record',Element,MutationObserver,document:{},console:{error(){}}});
  const s=window.wsLayoutScheduler;
  s.postWriteRead(()=>{
    new Element().getBoundingClientRect();
    records.push({type:'attributes'});
    s.writePhase(()=>new Element().getBoundingClientRect());
  });
  tick();
  assert.deepEqual(Array.from(s.violations,v=>[v.phase,v.kind]),[['post-write-read','mutation'],['write','geometry']]);
});

test('late replacements defer even when their key is in the draining batch', () => {
 const {window,tick}=load(),s=window.wsLayoutScheduler,log=[],post={owner:'p',key:'x'},write={owner:'w',key:'x'};
 s.postWriteRead(()=>{
   s.postWriteRead(()=>log.push('post-new'),post);
   s.writePhase(()=>{
     s.writePhase(()=>log.push('write-new'),write);
   });
   s.writePhase(()=>log.push('write-old'),write);
 });
 s.postWriteRead(()=>log.push('post-old'),post);
 s.flush();assert.deepEqual(log,[]);
 tick();assert.deepEqual(log,['write-new','post-new']);assert.equal(tick(),0);
});

test('owner/key residency follows the active working set and keeps generation fences', () => {
  const {window,tick}=load(),s=window.wsLayoutScheduler,log=[],empty={owners:0,keys:0};
  for (let i=0;i<200;i++) {
    s.readPhase(()=>log.push(i),{owner:'scroll',key:String(i)});
    s.writePhase(()=>{},{owner:'scroll',key:String(i)});
    tick();
  }
  assert.equal(log.length,200);
  assert.deepEqual({...s.residency()},empty,'run-once keys are released after they run');
  for (let i=0;i<50;i++) {
    const owner={};
    s.readPhase(()=>log.push('never'),{owner,key:'geometry'});
    s.writePhase(()=>log.push('never'),{owner,key:'presentation'});
    s.cancelOwner(owner);
  }
  assert.equal(tick(),0);
  assert.equal(log.includes('never'),false);
  assert.deepEqual({...s.residency()},empty,'cancelled owners leave no entries');
  s.readPhase(()=>log.push('never'),{owner:'h',key:'k'}).cancel();
  assert.deepEqual({...s.residency()},empty,'a cancelled handle releases its key');
  s.readPhase(()=>log.push('g2'),{owner:'g',key:'k',gen:2});
  tick();
  assert.equal(s.readPhase(()=>log.push('stale'),{owner:'g',key:'k',gen:1}).queued,false);
  s.cancelOwner('g');
  assert.equal(s.readPhase(()=>log.push('stale'),{owner:'g',key:'k',gen:2}).queued,false);
  assert.deepEqual({...s.residency()},{owners:1,keys:1},'explicit generation fences stay resident');
  assert.equal(log.includes('stale')||log.includes('never'),false);
});

test('late replacements release their entries once the trailing round runs', () => {
  const {window,tick}=load(),s=window.wsLayoutScheduler,log=[],post={owner:'p',key:'x'},write={owner:'w',key:'x'};
  s.postWriteRead(()=>{
    s.postWriteRead(()=>log.push('post-new'),post);
    s.writePhase(()=>{
      s.writePhase(()=>log.push('write-new'),write);
    });
    s.writePhase(()=>log.push('write-old'),write);
  });
  s.postWriteRead(()=>log.push('post-old'),post);
  s.flush();
  assert.deepEqual({...s.residency()},{owners:2,keys:2},'requeued late work keeps its entries');
  tick();assert.deepEqual(log,['write-new','post-new']);
  assert.deepEqual({...s.residency()},{owners:0,keys:0});
});

test('a newer accepted generation retires older work queued in every phase slot', () => {
  const {window,tick}=load(),s=window.wsLayoutScheduler,log=[],job={owner:'a',key:'x'};
  s.writePhase(()=>log.push('w1'),{...job,gen:1});
  s.postWriteRead(()=>log.push('p1'),{...job,gen:1});
  s.readPhase(()=>log.push('r2'),{...job,gen:2});
  tick();
  assert.deepEqual(log,['r2'],'older write and post-write jobs never run after a newer read');
  s.readPhase(()=>log.push('r2b'),{...job,gen:2});
  s.writePhase(()=>log.push('w2'),{...job,gen:2});
  s.postWriteRead(()=>log.push('p2'),{...job,gen:2});
  tick();
  assert.deepEqual(log,['r2','r2b','w2','p2'],'same-generation work in other slots still runs');
  s.readPhase(()=>{ s.writePhase(()=>log.push('w3-stale'),{...job,gen:3}); s.readPhase(()=>log.push('r4'),{...job,gen:4}); },{...job,gen:3});
  tick();tick();
  assert.deepEqual(log.slice(4),['r4'],'a generation accepted mid-flush supersedes queued older writes');
  assert.equal(tick(),0);
});

test('pending() reports live queued work, the frame, holds and flushing without changing them', () => {
  const { api, window, tick } = load(), s = window.wsLayoutScheduler;
  const pending = () => JSON.parse(JSON.stringify(s.pending())); // VM-realm object
  const idle = { reads: 0, writes: 0, postReads: 0, trailingWrites: 0, frame: false, holds: 0, flushing: false };
  assert.deepEqual(pending(), idle);
  const release = s.holdFrames();
  const r = api.wsReadPhase(() => {});
  api.wsWritePhase(() => {});
  assert.deepEqual(pending(), { ...idle, reads: 1, writes: 1, holds: 1 }, 'a held queue schedules no frame');
  r.cancel();
  assert.equal(pending().reads, 0, 'a cancelled step is not pending work');
  release();
  assert.deepEqual(pending(), { ...idle, writes: 1, frame: true });
  let inside;
  api.wsReadPhase(() => { inside = s.pending(); });
  tick();
  assert.equal(inside.flushing, true, 'a reader sees the flush in progress');
  assert.deepEqual(pending(), idle, 'one frame drains the queues');
});
