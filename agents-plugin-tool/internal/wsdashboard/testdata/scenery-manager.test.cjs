'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const {readAssetSource} = require('./asset-source.cjs');
const {create} = require('../assets/dashboard-scenery-manager.js');

class El {
  constructor(tag = 'div') {
    this.tagName = tag.toUpperCase(); this.children = []; this.attrs = {}; this.style = {}; this.hidden = false;
    this.className = ''; this.listeners = {}; this.captured = {}; this._html = '';
    this.classList = {contains:c => this.className.split(' ').includes(c),
      toggle:(c,on) => {this.className = this.className.split(' ').filter(x => x && x !== c).concat(on ? [c] : []).join(' ');}};
  }
  setAttribute(k,v) {this.attrs[k] = String(v);}
  getAttribute(k) {return this.attrs[k] ?? null;}
  hasAttribute(k) {return k in this.attrs;}
  removeAttribute(k) {delete this.attrs[k];}
  appendChild(el) {if (el.parentNode) el.remove(); this.children.push(el); el.parentNode=this; return el;}
  insertBefore(el,before) {if (el.parentNode) el.remove(); const i = this.children.indexOf(before); this.children.splice(i < 0 ? this.children.length : i,0,el); el.parentNode=this;}
  remove() {if (this.parentNode) this.parentNode.children.splice(this.parentNode.children.indexOf(this),1); this.parentNode=null;}
  cloneNode() {const el = new El(this.tagName); el.className = this.className; el.attrs = {...this.attrs}; return el;}
  replaceWith(el) {const p = this.parentNode; if (!p) return; p.children.splice(p.children.indexOf(this),1,el); el.parentNode = p; this.parentNode = null;}
  addEventListener(k,fn,capture) {(this.listeners[k] ||= []).push(fn); if (capture === true || capture?.capture) (this.captured[k] ||= []).push(fn);}
  removeEventListener(k,fn) {this.listeners[k] = (this.listeners[k] || []).filter(x => x !== fn); this.captured[k] = (this.captured[k] || []).filter(x => x !== fn);}
  // Ancestors' capture listeners run first, then the target's own listeners.
  fire(k,e={}) {
    const path = []; for (let p = this.parentNode; p; p = p.parentNode) path.unshift(p);
    for (const p of path) (p.captured[k] || []).slice().forEach(fn => fn(e));
    (this.listeners[k] || []).slice().forEach(fn => fn(e));
  }
  querySelector(selector) {
    if (selector === 'canvas') return this.children.find(el=>el.tagName==='CANVAS') || null;
    return null;
  }
  querySelectorAll() {return [];}
  contains(el) {return this === el || this.children.some(x => x.contains(el));}
  get innerHTML() {return this._html;}
  set innerHTML(v) {this._html=v;}
}
function fixture({browser=false,portal=true,win=new El('window'),mount}={}) {
  const body = new El('body'), frames = new El(); frames.id = 'frames'; body.appendChild(frames);
  const doc = new El('document');
  doc.createElement = tag => new El(tag); doc.documentElement = new El('html'); doc.getElementById = id => id === 'frames' ? frames : null;
  doc.body = body; doc.defaultView = win;
  const raf = [], tasks = [], events = [], active = [], presentations = [], pointers = [], weather = [], notices = [];
  if (browser) {win.requestAnimationFrame = fn => raf.push(fn); win.setTimeout = fn => tasks.push(fn);}
  win.performance = {now:()=>100}; win.WsJank = {begin:(k,m)=>(events.push(['begin',k,m]),{}), end:()=>events.push(['end']), stage:(...v)=>events.push(['stage',...v])};
  let mounts=0, imports=0, disposed=0, options, ready=false;
  const handle = {setActive:v=>active.push(v), setPresentation:v=>presentations.push(v), setPointer:(...p)=>pointers.push(p),
    applyWeatherState:v=>weather.push(v), repaintStill:()=>{}, dispose:()=>disposed++, reseed:()=>{}, isReady:()=>ready,
    getInitStats:()=>({maxTaskMs:12, parallelCompile:true, taskCount:2, stages:[{name:'ground',ms:12}]})};
  const loadScenery = async()=>{
    imports++;
    return {mount(o) {options=o; mounts++; return mount ? mount(o,handle) : handle;}};
  };
  const manager = create({window:win,document:doc,portal});
  function publish(slotId='board-gallery',patch={},extra={},hooks={}) {
    manager.setPresentation({rid:'r1',slotId,on:true,visible:true,rect:{left:30,top:80,width:600,height:400},
      clip:{left:50,top:90,width:550,height:360},dockHtml:'',barHtml:'',dropHtml:'',theme:'dark', ...patch},
      {options:{loadScenery, ...extra},notify:s=>notices.push(s), ...hooks});
  }
  function resolveReady() {ready=true; options.onReady(handle.getInitStats());}
  return {manager,handle,doc,win,body,frames,raf,tasks,events,active,presentations,pointers,weather,notices,publish,resolveReady,
    get options(){return options;}, counts:()=>({mounts,imports,disposed}), portal:()=>body.children.find(e=>e.id==='ws-scenery-portal')};
}
const flush = ()=>new Promise(resolve=>setImmediate(resolve));

test('one context and mounted promise survive OFF/ON, swap, handover, hide and overlay yield',async()=>{
  const f=fixture(); f.publish(); const promise=f.manager.ensureMounted(); await promise; f.resolveReady();
  assert.equal(f.manager.ensureMounted(),promise);
  assert.deepEqual(f.counts(),{mounts:1,imports:1,disposed:0});
  assert.equal(f.portal().hidden,false);
  assert.equal(f.body.children[1],f.portal(),'portal follows #frames');
  assert.deepEqual([f.portal().style.left,f.portal().style.top,f.portal().style.width,f.portal().style.height],['50px','90px','550px','360px']);
  f.publish('board-gallery',{on:false});
  assert.equal(f.portal().hidden,true); assert.equal(f.active.at(-1),false);
  f.publish(); assert.equal(f.portal().hidden,false);
  f.manager.beginSwap(); assert.equal(f.portal().hidden,true); assert.equal(f.active.at(-1),false);
  f.publish('board-gallery',{rid:'r2'}); assert.equal(f.portal().hidden,false);
  f.publish('conv-plus',{rid:'r2'}); assert.equal(f.manager.diagnostics().activeSlot,'conv-plus');
  f.publish('board-gallery',{rid:'r2',activate:true}); assert.equal(f.manager.diagnostics().activeSlot,'board-gallery');
  assert.equal(f.notices.at(-1).portalOwner,'board-gallery');
  f.manager.setOverlayYield(true); assert.equal(f.portal().hidden,false); assert.equal(f.active.at(-1),true);
  assert.equal(f.presentations.at(-1).paused,true); assert.equal(f.manager.diagnostics().active,false);
  assert.equal(f.notices.at(-1).portalOwner,'board-gallery'); assert.equal(f.notices.at(-1).yielded,true);
  f.manager.setOverlayYield(false); assert.equal(f.portal().hidden,false);
  f.doc.hidden=true; f.doc.fire('visibilitychange'); assert.equal(f.active.at(-1),false);
  f.doc.hidden=false; f.doc.fire('visibilitychange'); assert.equal(f.active.at(-1),true);
  assert.deepEqual(f.counts(),{mounts:1,imports:1,disposed:0});
  f.manager.dispose(); assert.equal(f.counts().disposed,1); assert.equal(f.portal(),undefined);
});

test('a ground change remounts once on a fresh canvas clone while the same ground keeps the context',async()=>{
  const f=fixture(); f.publish('board-gallery',{},{groundId:'alps'}); await f.manager.ensureMounted(); f.resolveReady();
  assert.equal(f.options.groundId,'alps');
  const bg=f.options.host, first=bg.querySelector('canvas');
  f.publish('board-gallery',{},{groundId:'alps'});
  assert.deepEqual(f.counts(),{mounts:1,imports:1,disposed:0},'an unchanged ground never remounts');
  f.publish('board-gallery',{},{groundId:'pasture'});
  assert.equal(f.counts().disposed,1,'the old renderer is disposed');
  assert.equal(f.portal().hidden,true,'the portal waits for the new renderer');
  const fresh=bg.querySelector('canvas');
  assert.notEqual(fresh,first,'a transferred canvas is never reused');
  assert.equal(fresh.className,'gl-scenery-canvas'); assert.equal(first.parentNode,null);
  await f.manager.ensureMounted();
  assert.equal(f.options.groundId,'pasture'); assert.equal(f.options.host,bg);
  assert.deepEqual(f.counts(),{mounts:2,imports:1,disposed:1});
  f.resolveReady(); assert.equal(f.portal().hidden,false); assert.equal(f.manager.diagnostics().ready,true);
  f.publish('board-gallery',{},{groundId:'pasture'}); f.publish('board-gallery');
  assert.deepEqual(f.counts(),{mounts:2,imports:1,disposed:1},'repeated or absent ground ids keep the mounted renderer');
  f.manager.dispose();
});

test('portal forwards ground and city picker buttons and Escape as session actions',async()=>{
  const f=fixture(), actions=[];
  f.publish('board-gallery',{},{},{action:a=>actions.push(a)}); await f.manager.ensureMounted(); f.resolveReady();
  const portal=f.portal(), btn=(cls,attrs={})=>{const el=new El('button'); el.className=cls; Object.assign(el.attrs,attrs); el.closest=sel=>sel==='button, a'?el:sel==='.gl-scenery-ground, .gl-scenery-city'?el:null; el.matches=()=>false; return el;};
  const fire=(name,target,e={})=>portal.listeners[name].forEach(fn=>fn({target,preventDefault(){},stopPropagation(){},...e}));
  portal.contains=()=>true;
  fire('click',btn('gl-scenery-pill gl-scenery-pick',{'data-scenery-menu':'ground'}));
  fire('click',btn('gl-scenery-item',{'data-menu':'ground','data-ground':'pasture'}));
  fire('click',btn('gl-scenery-pill gl-scenery-place',{'data-scenery-menu':'city'}));
  fire('click',btn('gl-scenery-item',{'data-menu':'city','data-city':'reykjavik'}));
  fire('click',btn('gl-scenery-item',{'data-menu':'weather','data-weather':'snow'}));
  fire('keydown',btn('gl-scenery-item',{'data-menu':'ground','data-ground':'alps'}),{key:'Escape'});
  assert.deepEqual(actions.map(({action,menu,ground,open})=>({action,menu,ground,open})),[
    {action:'ground-menu',menu:'ground',ground:undefined,open:undefined},{action:'ground',menu:'ground',ground:'pasture',open:undefined},
    {action:'ground-menu',menu:'city',ground:undefined,open:undefined},{action:'ground',menu:'city',ground:'reykjavik',open:undefined},
    {action:'ground',menu:'weather',ground:'snow',open:undefined},{action:'ground-menu',menu:undefined,ground:undefined,open:false}]);
  f.manager.dispose();
});

// Drive the real shell observer and mount selector. The main host records
// calls directly, while worker mode also exercises the proxy's write queue.
async function shellFixture(t, render) {
  const {createSceneryMount} = require('../../../frontend/src/scenery/scenery-mount.ts');
  const {FakeWindow, fakeScheduler, snapshotOf} = require('../../../frontend/src/scenery/testing/worker-doubles.ts');
  const win = new FakeWindow(), events = new EventTarget();
  win.addEventListener = events.addEventListener.bind(events);
  win.removeEventListener = events.removeEventListener.bind(events);
  const scheduler = fakeScheduler();
  win.wsLayoutScheduler = scheduler;
  if (render === 'main') win.__wsSceneryRenderMode = 'main';
  const f = fixture({win, mount(options, handle) {
    const selector = createSceneryMount({
      workerSource:()=> '/* scenery */', mountMain:()=>handle, retainedWeather:()=>null,
    });
    // Spy on the manager boundary only. The proxy can retry a neutral sample
    // internally when its visibility or media listener runs after the manager's.
    return {...selector.mount(options)};
  }});
  t.after(()=>f.manager.dispose());
  const {doc, body, manager} = f;
  const canvas = win.document.createElement('canvas');
  doc.body = body;
  doc.defaultView = win;
  win.document = doc;
  canvas.ownerDocument = doc;
  doc.createElement = tag => tag === 'canvas' ? canvas : Object.assign(new El(tag), {ownerDocument:doc});

  let mutate;
  win.MutationObserver = class {
    constructor(callback) {this.callback = callback;}
    observe(node, options) {
      if (node === body && options.subtree && options.attributes) mutate = target => this.callback([{target}]);
    }
  };
  const mod = {exports:{}};
  vm.runInNewContext(readAssetSource('wsdashboard','dashboard-scenery-manager.js'),
    {module:mod, MutationObserver:win.MutationObserver});
  const dialog = body.appendChild(new El('dialog')), ent = {f:{rid:'r1'},loaded:true};
  doc.querySelectorAll = selector => selector.includes('dialog[open]') && dialog.open ? [dialog] : [];
  win.WsSceneryManager = manager;
  const bridge = mod.exports.bindShell({window:win,document:doc,current:()=>ent,t:k=>k,send(){}});
  f.publish();
  const handle = await manager.ensureMounted();
  assert.equal(win.workers.length,render === 'worker' ? 1 : 0);
  if (win.worker) win.worker.reply({type:'ready',snapshot:snapshotOf({ready:true})});
  else f.resolveReady();
  assert.equal(f.portal().hidden,false);
  const active = t.mock.method(handle,'setActive').mock;
  const presentation = t.mock.method(handle,'setPresentation').mock;
  const pointer = t.mock.method(handle,'setPointer').mock;
  const calls = () => ({active:active.callCount(),presentation:presentation.callCount(),
    pointer:pointer.callCount(),messages:win.worker?.posted.length});
  const move = () => doc.fire('pointermove',{clientX:480,clientY:180});
  const shellMove = () => bridge.message(ent,{rid:'r1',slotId:'board-gallery',op:'pointer',payload:{nx:.3,ny:.4}});
  const delivered = () => win.worker ? win.worker.messages('pointer').map(m=>[m.nx,m.ny]) : f.pointers;
  const gates = {
    overlay(on) {dialog.open=on; mutate(dialog);},
    off(on) {f.publish('board-gallery',{on:!on});},
    hidden(on) {doc.hidden=on; doc.fire('visibilitychange');},
    reduced(on) {win.matchMedia('(prefers-reduced-motion: reduce)').flip(on);},
    dragging(on) {manager.setDrag(on,'board-gallery','r1');},
  };
  return {f, handle, gates, move, shellMove, delivered, calls, pointer, presentation, scheduler,
    blur:()=>events.dispatchEvent(new Event('blur')), mutate:()=>mutate(f.frames)};
}

for (const render of ['worker','main']) {
  for (const gate of ['overlay','off','hidden','reduced','dragging']) {
    test(`${render} scenery stays quiet during ${gate} and recenters once on resume`,async t=>{
      const {f,gates,move,shellMove,delivered,calls,pointer,presentation,scheduler,blur,mutate} = await shellFixture(t,render);
      const {win,doc,manager} = f;
      const setGate = gates[gate];
      move(); scheduler.flush();
      assert.deepEqual(delivered(),[[.5,.5]]);
      if (win.worker) {
        shellMove();
        assert.equal(scheduler.jobs.length,1);
      }
      setGate(true);
      assert.equal(f.portal().hidden,['off','hidden'].includes(gate));
      if (gate==='overlay') assert.equal(manager.diagnostics().portalYielded,true);
      if (gate==='dragging') assert.equal(presentation.calls.at(-1).arguments[0].dragging,true);
      if (win.worker) {
        assert.equal(scheduler.jobs.length,1,'suspension queues no further work');
        assert.equal(scheduler.jobs[0].cancelled,true);
        scheduler.flush();
        assert.deepEqual(delivered(),[[.5,.5]]);
      }
      const before = calls();
      const resize = gate==='overlay' || gate==='hidden';
      if (resize) {
        const suspended = presentation.calls.at(-1).arguments[0];
        assert.equal(suspended.visible,gate==='overlay');
        assert.equal(suspended.paused,true);
      }
      const portalWrites = t.mock.method(f.portal(),'setAttribute').mock;
      mutate();
      assert.equal(portalWrites.callCount(),0,'an unrelated shell mutation does not refresh the portal');
      const patch = resize ? {rect:{left:30,top:80,width:720,height:450},theme:'light'} : {};
      for (let i=0; i<2; i++) {
        mutate(); setGate(true);
        f.publish('board-gallery',{...patch,on:gate!=='off'});
        move(); shellMove(); manager.setPointer(.1,.2);
        if (gate!=='hidden' && gate!=='dragging') doc.fire('pointerleave');
        if (gate==='hidden' || gate==='dragging' || gate==='overlay') blur();
      }
      if (gate==='overlay') {
        before.presentation++;
        if (win.worker) before.messages+=2; // Paused size and one still.
      }
      assert.deepEqual(calls(),before,'only a visible paused resize reaches the renderer');
      assert.equal(scheduler.jobs.length,0);
      setGate(false); mutate(); setGate(false);
      assert.equal(f.portal().hidden,false);
      assert.equal(pointer.callCount(),before.pointer+1);
      assert.deepEqual(pointer.calls.at(-1).arguments,[null,null]);
      assert.equal(scheduler.jobs.length,win.worker ? 1 : 0);
      if (resize) {
        assert.equal(presentation.callCount(),before.presentation+1);
        const resumed = presentation.calls.at(-1).arguments[0];
        assert.deepEqual([resumed.visible,resumed.width,resumed.height,resumed.theme],[true,720,450,'light']);
        assert.equal(resumed.paused,false);
        if (win.worker) {
          const expected = [{type:'presentation',presentation:resumed}];
          if (gate==='overlay') expected.unshift({type:'presentation',presentation:{...resumed,paused:true}});
          assert.deepEqual(win.worker.messages('presentation').filter(m=>m.presentation.width===720),expected);
        }
      }
      scheduler.flush();
      assert.deepEqual(delivered(),[[.5,.5],[null,null]]);
      move(); scheduler.flush();
      assert.deepEqual(delivered().at(-1),resize ? [.25,1-200/450] : [.5,.5]);
    });
  }
}

for (const render of ['worker','main']) {
  test(`${render} scenery paused in a hidden tab repaints one still after a DPR change on return`,async t=>{
    const {f,handle,gates}=await shellFixture(t,render), {win}=f;
    const still=t.mock.method(handle,'repaintStill').mock;
    gates.overlay(true); gates.hidden(true);
    win.devicePixelRatio=2;
    assert.equal(still.callCount(),0);
    const mark=win.worker?.posted.length;
    gates.hidden(false);
    assert.equal(still.callCount(),1);
    if (win.worker) {
      const sent=win.worker.posted.slice(mark).map(entry=>entry.message.type);
      assert.equal(sent.filter(type=>type==='repaint-still').length,1);
      assert.equal(sent.at(-1),'repaint-still','the worker is visible, resized and active before the still');
    }
  });
}

test('a paused resize swap restores the owner weather and never replays it to another owner',async t=>{
  const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
  const still=t.mock.method(f.handle,'repaintStill').mock;
  const payload={utcOffsetMin:0,weather:'snow',season:'winter'};
  f.manager.setWeatherState(payload,'board-gallery','r1');
  f.manager.setOverlayYield(true); f.manager.beginSwap();
  assert.equal(f.portal().hidden,true);
  f.publish('board-gallery',{rect:{left:30,top:80,width:720,height:450}});
  assert.equal(f.portal().hidden,false); assert.equal(f.weather.at(-1),payload);
  assert.equal(still.callCount(),1,'the re-presented size gets one still');
  for (const rid of ['r2','r1']) {
    f.manager.beginSwap(); f.publish('board-gallery',{rid});
    assert.equal(f.weather.at(-1),null,rid);
  }
  f.manager.dispose();
});

test('lifecycle transitions still hide a paused portal',async()=>{
  for (const gate of ['off','detach','route','swap']) {
    const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
    f.manager.setOverlayYield(true); assert.equal(f.portal().hidden,false,gate);
    if (gate==='off') f.publish('board-gallery',{on:false});
    if (gate==='detach') f.manager.unregister('r1','board-gallery');
    if (gate==='route') f.publish('board-gallery',{visible:false});
    if (gate==='swap') f.manager.beginSwap();
    assert.equal(f.portal().hidden,true,gate); assert.equal(f.active.at(-1),false,gate);
    f.manager.dispose();
  }
});

test('releasing frame dim under an overlapping popover or toast never resumes playback in between',async()=>{
  const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
  f.win.WsSceneryManager=f.manager;
  const ent={f:{rid:'r1'}};
  const bridge=require('../assets/dashboard-scenery-manager.js').bindShell({
    window:f.win, document:f.doc, current:()=>ent, t:k=>k, send(){}
  });
  for (const key of ['popoverOverlap','toastOverlap']) {
    ent.dim=.5; ent[key]=true; bridge.yieldOverlay(ent);
    const presented=f.presentations.length, activated=f.active.length;
    ent.dim=0; bridge.yieldOverlay(ent);
    assert.equal(f.portal().hidden,true,key);
    assert.equal(f.win.wsOverlayYield.current(),false,'only the gallery stays held');
    assert.equal(f.presentations.slice(presented).some(p=>p.visible && !p.paused),false,key);
    assert.equal(f.active.slice(activated).includes(true),false,key);
    ent[key]=false; bridge.yieldOverlay(ent);
    assert.equal(f.portal().hidden,false,key); assert.equal(f.presentations.at(-1).paused,false,key);
  }
  bridge.dispose(); f.manager.dispose();
});

test('cold mount waits for rAF and a subsequent macrotask, keeping the static fallback until ready',async()=>{
  const f=fixture({browser:true}); f.publish();
  const pending=f.manager.ensureMounted();
  assert.equal(f.counts().mounts,0,'no synchronous mount');
  await flush(); assert.equal(f.counts().mounts,0,'no promise-microtask mount');
  assert.equal(f.raf.length,1); f.raf.shift()(); await flush();
  assert.equal(f.counts().mounts,0,'rAF alone has not mounted');
  assert.equal(f.tasks.length,1); f.tasks.shift()(); await pending;
  assert.equal(f.counts().mounts,1); assert.equal(f.portal().hidden,true,'fallback during shader init');
  assert.equal(f.options.externalPresentation,true); assert.equal(f.options.asyncInit,true);
  assert.equal(f.active.at(-1),true,'engaged init may run before readiness');
  assert.equal(f.presentations.at(-1).visible,true); assert.equal(f.presentations.at(-1).paused,false);
  assert.equal(f.manager.diagnostics().active,false); assert.equal(f.manager.diagnostics().portalVisible,false);
  f.options.onInitStage('sky compile',12); f.resolveReady();
  assert.equal(f.portal().hidden,false);
  assert.equal(f.events.filter(e=>e[0]==='stage').length,1);
  const stats=f.manager.getDiagnostics().initStats;
  assert.deepEqual([stats.maxTaskMs,stats.parallelCompile,stats.taskCount,stats.contextCreations],[12,true,2,1]);
  assert.deepEqual(stats.stages,[{name:'ground',ms:12}]);
  f.manager.dispose();
});

test('genuine context loss keeps the ON presentation and restores without fallback or re-mount',async()=>{
  const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
  f.options.onContextLost();
  assert.equal(f.active.at(-1),false); assert.equal(f.portal().hidden,true);
  assert.equal(f.notices.at(-1).state,'context-lost');
  assert.equal(f.manager.diagnostics().failed,false);
  f.options.onContextRestored({maxTaskMs:8,parallelCompile:true,stages:[],taskCount:1});
  assert.equal(f.active.at(-1),true); assert.equal(f.notices.at(-1).state,'ready');
  assert.equal(f.portal().hidden,false); assert.equal(f.counts().disposed,0); assert.equal(f.counts().mounts,1);
  f.options.onFallback('unrecoverable');
  assert.equal(f.counts().disposed,1); assert.equal(f.portal(),undefined);
  f.publish(); await f.manager.ensureMounted(); f.resolveReady();
  assert.equal(f.counts().mounts,2,'manual retry after unrecoverable failure');
  f.manager.dispose();
});

test('drag state disables only portal controls; pointers never change rendering activation',async()=>{
  const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
  const before=f.active.length;
  f.manager.setPointer(.4,-.2); f.win.fire('blur');
  assert.deepEqual(f.pointers,[[.4,-.2],[null,null]]); assert.equal(f.active.length,before);
  f.manager.setDrag(true,'board-gallery','r1');
  assert.equal(f.portal().hasAttribute('data-bdrag'),true); assert.equal(f.portal().classList.contains('drop'),true);
  assert.equal(f.presentations.at(-1).dragging,true);
  f.manager.setDrag(false,'board-gallery','r1'); assert.equal(f.portal().hasAttribute('data-bdrag'),false);
  const css=fs.readFileSync(require.resolve('../assets/dashboard-gallery-launch.css'),'utf8');
  assert.match(css,/#ws-scenery-portal, #ws-scenery-portal \.gl-wrap, #ws-scenery-portal \.gl-scenery-bg, #ws-scenery-portal \.gl-scenery-canvas, #ws-scenery-portal \.gl-drop \{ pointer-events: none; \}/);
  assert.match(css,/#ws-scenery-portal \.gl-dock, #ws-scenery-portal \.gl-scenery-bar \{ pointer-events: auto; \}/);
  assert.match(css,/#ws-scenery-portal\[data-bdrag\] \.gl-dock,[^}]*pointer-events: none/);
  f.manager.dispose();
});

test('shell contract validates scenery payloads and rejects malformed coordinates and actions',()=>{
  const window={}; vm.runInNewContext(fs.readFileSync(require.resolve('../assets/shell.js'),'utf8'),{window});
  const message=window.WsShell.message;
  const pointer={wsShell:'scenery',rid:'r1',slotId:'conv-plus',op:'pointer',payload:{nx:.3,ny:0}};
  assert.ok(message(pointer));
  assert.equal(message({...pointer,payload:{nx:Infinity,ny:0}}),null);
  assert.equal(message({...pointer,payload:{nx:2,ny:0}}),null);
  assert.equal(message({...pointer,slotId:'../bad'}),null);
  assert.equal(message({...pointer,op:'dispose'}),null);
  assert.ok(message({wsShell:'scenery-action',rid:'r1',slotId:'board-gallery',payload:{action:'form-input',form:'web',value:'https://example.com'}}));
  assert.equal(message({wsShell:'scenery-action',rid:'r1',slotId:'board-gallery',payload:{action:'eval'}}),null);
  const act=payload=>message({wsShell:'scenery-action',rid:'r1',slotId:'board-gallery',payload});
  assert.ok(act({action:'ground-menu'})); assert.ok(act({action:'ground-menu',open:false})); assert.ok(act({action:'ground',ground:'pasture'}));
  assert.ok(act({action:'ground-menu',menu:'city'})); assert.ok(act({action:'ground',menu:'city',ground:'los-angeles'})); assert.ok(act({action:'ground',menu:'weather',ground:'storm'}));
  assert.ok(act({action:'ground',menu:'season',ground:'spring'}));
  for (const bad of [{action:'ground-menu',open:'false'},{action:'ground'},{action:'ground-menu',menu:'tool'},{action:'ground',menu:['city'],ground:'seoul'},{action:'ground',ground:['pasture']},{action:'ground',ground:'../x'},{action:'ground',ground:'a'.repeat(33)}])
    assert.equal(act(bad),null,JSON.stringify(bad));
  const rect={left:0,top:0,width:10,height:10}, present=extra=>message({wsShell:'scenery',rid:'r1',slotId:'board-gallery',op:'presentation',payload:{on:true,visible:true,rect,clip:rect,theme:'dark',
    dockHtml:'',barHtml:'',dropHtml:'',webValue:'',filesValue:'',dragging:false,dropOver:false,chipAbove:false,launch:false,activate:false,...extra}});
  assert.ok(present({})); assert.ok(present({groundId:'pasture'}));
  for (const groundId of [undefined,1,'Pasture','x/y']) assert.equal(present({groundId}),null,String(groundId));
  assert.equal(message({wsShell:'layout',pincol:false,dim:0,toastOverlap:'true'}),null);
  assert.ok(message({wsShell:'layout',pincol:false,dim:0,popover:true}));
  assert.ok(message({wsShell:'layout',pincol:false,dim:0,popover:true,popoverOverlap:false}));
  assert.ok(message({wsShell:'layout',pincol:false,dim:0,popover:true,popoverOverlap:true}));
  assert.equal(message({wsShell:'layout',pincol:false,dim:0,popover:true,popoverOverlap:'true'}),null);
  assert.equal(message({wsShell:'layout',pincol:false,dim:0,popover:true,popoverOverlap:1}),null);
});

test('shell presentation clips frame coordinates and ignores inactive, stale and swapping frames',()=>{
  const {bindShell}=require('../assets/dashboard-scenery-manager.js');
  const calls=[], sends=[], root={getAttribute:()=>'/s/scenery.mjs'}, doc={querySelector:()=>null};
  const manager={setPresentation:(...v)=>calls.push(v),setOverlayYield:v=>calls.push(['yield',v])};
  const window={WsSceneryManager:manager,innerWidth:900,innerHeight:700};
  const ent={f:{rid:'r1'},loaded:true,el:{getBoundingClientRect:()=>({left:10,top:20,right:810,bottom:620})}};
  doc.documentElement=root;
  const bridge=bindShell({window,document:doc,current:()=>ent,t:k=>k,send:(...v)=>sends.push(v)});
  const m={rid:'r1',slotId:'board-gallery',op:'presentation',payload:{on:true,visible:true,rect:{left:0,top:0,width:800,height:600},clip:{left:750,top:550,width:100,height:100}}};
  bridge.message({...ent},m); bridge.message(ent,{...m,rid:'old'});
  ent.swapping='r1'; bridge.message(ent,m); ent.swapping=null;
  assert.equal(calls.length,0);
  bridge.message(ent,m); assert.equal(calls.length,1);
  assert.deepEqual({...calls[0][0].rect},{left:10,top:20,width:800,height:600});
  assert.deepEqual({...calls[0][0].clip},{left:760,top:570,width:50,height:50});
  assert.equal(calls[0][1].options.groundId,undefined,'a frame without a ground choice keeps the default');
  bridge.message(ent,{...m,payload:{...m.payload,groundId:'pasture'}});
  assert.equal(calls[1][1].options.groundId,'pasture','the frame ground choice reaches the shell mount options');
  calls.splice(1);
  calls[0][1].action({action:'toggle'}); assert.equal(sends.at(-1)[1],'scenery-action');
  ent.f.rid='next'; calls[0][1].action({action:'toggle'}); assert.equal(sends.length,1);
  ent.dim=.5; bridge.yieldOverlay(ent); assert.equal(calls.at(-1)[1],true);
  ent.dim=0; ent.toastOverlap=true; bridge.yieldOverlay(ent); assert.equal(calls.at(-1)[1],true);
  ent.toastOverlap=false; bridge.yieldOverlay(ent); assert.equal(calls.at(-1)[1],false);
});

test('shell accepts an unmeasured presentation as invisible and recovers on measurement',()=>{
  const {bindShell}=require('../assets/dashboard-scenery-manager.js'),calls=[];
  let reads=0;
  const ent={f:{rid:'r1'},loaded:true,el:{getBoundingClientRect(){reads++;return {left:10,top:20,right:810,bottom:620};}}};
  const window={WsSceneryManager:{setPresentation:p=>calls.push(p)},innerWidth:900,innerHeight:700};
  const bridge=bindShell({window,document:{documentElement:{getAttribute:()=>''}},current:()=>ent,t:k=>k,send(){}});
  const m={rid:'r1',slotId:'board-gallery',op:'presentation'};
  for(const geometry of [{},{rect:null,clip:null},{rect:{left:0,top:0,width:800,height:600}},{clip:{left:0,top:0,width:800,height:600}}]) {
    bridge.message(ent,{...m,payload:{on:true,visible:true,...geometry}});
    assert.equal(calls.at(-1).visible,false);
    assert.equal(calls.at(-1).on,true);
    assert.equal(calls.at(-1).clip.width,0);
  }
  assert.equal(reads,0,'unmeasured state does not query the frame');
  const rect={left:0,top:0,width:800,height:600};
  bridge.message(ent,{...m,payload:{on:true,visible:true,rect,clip:rect}});
  assert.equal(calls.at(-1).visible,true); assert.equal(reads,1);
});

test('passive rail hover cards and interactive popovers leave scenery playing while modals pause it',async()=>{
  const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
  let cards = [{tag:'div',classes:['rpop','shp'],hidden:false}];
  function matchesSimple(el, sel) {
    let pos=0, tag=null, id=null, classes=[], attrs=[], negatives=[];
    function invalid() {throw new SyntaxError('invalid selector: ' + sel);}
    while (pos < sel.length) {
      const ch=sel[pos];
      if (/[a-zA-Z0-9_-]/.test(ch)) {
        if (tag !== null) invalid();
        const m=sel.slice(pos).match(/^[a-zA-Z0-9_-]+/);
        tag=m[0].toLowerCase(); pos+=m[0].length;
      } else if (ch === '#' || ch === '.') {
        const m=sel.slice(pos+1).match(/^[a-zA-Z0-9_-]+/);
        if (!m) invalid();
        if (ch === '#') id=m[0]; else classes.push(m[0]);
        pos+=m[0].length+1;
      } else if (ch === '[') {
        const end=sel.indexOf(']',pos+1);
        if (end < 0) invalid();
        const token=sel.slice(pos,end+1), m=token.match(/^\[([a-zA-Z0-9_-]+)(?:=(?:"([^"]*)"|'([^']*)'|([a-zA-Z0-9_.-]+)))?\]$/);
        if (!m) invalid();
        attrs.push({name:m[1],expected:m[2] ?? m[3] ?? m[4]}); pos=end+1;
      } else if (sel.slice(pos,pos+5) === ':not(') {
        let end=pos+5, depth=1;
        while (end < sel.length && depth) {if (sel[end] === '(') depth++; else if (sel[end] === ')') depth--; end++;}
        if (depth || end === pos+6) invalid();
        negatives.push(sel.slice(pos+5,end-1)); pos=end;
      } else invalid();
    }
    if (tag !== null && el.tag !== tag || id !== null && el.id !== id || classes.some(c=>!el.classes.includes(c))) return false;
    if (attrs.some(({name,expected}) => {
      const value=name === 'hidden' ? el.hidden : name === 'aria-modal' ? el.ariaModal : el[name];
      const present=name === 'hidden' ? !!value : value !== undefined && value !== null;
      return !present || expected !== undefined && String(value) !== expected;
    })) return false;
    return !negatives.some(n=>matchesSimple(el,n));
  }
  function matchesClause(el, clause) {
    const parts=clause.trim().split(/\s+/);
    parts.forEach(part=>matchesSimple(el,part));
    if (!matchesSimple(el,parts.pop())) return false;
    for (const ancestor of el.ancestors || []) if (parts.length && matchesSimple(ancestor,parts.at(-1))) parts.pop();
    return !parts.length;
  }
  f.doc.querySelectorAll = selector => cards.filter(el => selector.split(',').some(clause => matchesClause(el,clause)));
  f.doc.querySelector = selector => f.doc.querySelectorAll(selector)[0] || null;
  f.win.WsSceneryManager = f.manager;
  const ent={f:{rid:'r1'}};
  const bridge=require('../assets/dashboard-scenery-manager.js').bindShell({
    window:f.win, document:f.doc, current:()=>ent, t:k=>k, send:()=>{}
  });
  bridge.yieldOverlay(ent);
  assert.equal(f.manager.diagnostics().portalYielded,false);
  assert.equal(f.portal().hidden,false);
  cards=[{tag:'div',classes:['rpop'],hidden:false}]; bridge.yieldOverlay(ent);
  assert.equal(f.manager.diagnostics().portalYielded,false);
  assert.equal(f.portal().hidden,false);
  cards=[{tag:'div',classes:['rpop'],hidden:true}]; bridge.yieldOverlay(ent);
  assert.equal(f.manager.diagnostics().portalYielded,false);
  assert.equal(f.portal().hidden,false);
  const scrim={tag:'div',classes:['d-jank-scrim'],hidden:true};
  const modal={tag:'div',classes:['d-jank-modal'],hidden:false,ariaModal:'true',
    closest:selector => selector === '[hidden]' && scrim.hidden ? scrim : null};
  cards=[modal]; bridge.yieldOverlay(ent);
  assert.equal(f.manager.diagnostics().portalYielded,false,'a modal inside a hidden scrim is inactive');
  scrim.hidden=false; bridge.yieldOverlay(ent);
  assert.equal(f.manager.diagnostics().portalYielded,true,'an opened modal yields scenery');
  scrim.hidden=true; bridge.yieldOverlay(ent);
  assert.equal(f.manager.diagnostics().portalYielded,false,'rehiding the scrim releases scenery');
  cards=[]; bridge.yieldOverlay(ent);
  assert.equal(f.manager.diagnostics().portalYielded,false);
  assert.equal(f.portal().hidden,false);

  // Drive the observer so the gallery and a companion-style subscriber share it.
  let mutate;
  f.win.MutationObserver = class {
    constructor(callback) {mutate=()=>callback([{target:f.body}]);}
    observe() {}
  };
  const companion=[];
  f.win.wsOverlayYield.subscribe(value=>companion.push(value));
  const node=(classes,extra={})=>({tag:'div',classes,...extra});
  cards=[node(['rpop','usage-pop']),
    ...['lmenu','lmenu-tooltip','tk-drawer','bgpop','xpeek','bpc-pop','icapsule-pop'].map(name=>node([name])),
    node([],{id:'ec-add-popover'}), node(['wcam-layer'],{tag:'dialog',open:true,ariaModal:'true'})];
  mutate();
  assert.deepEqual(companion,[false],'small layers leave both consumers playing');
  assert.equal(f.presentations.at(-1).paused,false);
  assert.equal(f.portal().hidden,false);
  const large=[node([],{tag:'dialog',open:true}), node([],{ariaModal:'true'}), node(['rc-drawer']), node(['rc-scrim']),
    node(['rscrim'],{ancestors:[node(['rail-open'])]}), node(['d-ov-layer']), node([],{'data-overview':''})];
  for (const overlay of large) {
    const label=JSON.stringify(overlay);
    cards=[overlay]; mutate();
    assert.equal(companion.at(-1),true,label); assert.equal(f.presentations.at(-1).paused,true,label);
    assert.equal(f.portal().hidden,false,label);
    cards=[]; mutate();
    assert.equal(companion.at(-1),false,label); assert.equal(f.presentations.at(-1).paused,false,label);
  }
  const changes=companion.length;
  cards=large.slice(); mutate();
  while (cards.length > 1) {cards.shift(); mutate(); assert.equal(f.presentations.at(-1).paused,true);}
  cards=[]; mutate();
  assert.deepEqual(companion.slice(changes),[true,false],'overlapping overlays hold until the final release');
  assert.equal(f.presentations.at(-1).paused,false);
  f.manager.dispose();
});

test('standalone launchers hand over one retained canvas within their own document',async()=>{
  const f=fixture({portal:false}), board=new El(), conv=new El();
  f.body.appendChild(board); f.body.appendChild(conv);
  const state={rid:'',on:true,visible:true,rect:{left:0,top:0,width:600,height:400},theme:'dark'};
  // Use the cached loader configured by the first presentation.
  f.publish('board-gallery',{rid:''});
  f.manager.setPresentation({...state,slotId:'board-gallery'},{host:board});
  await f.manager.ensureMounted(); f.resolveReady();
  const bg=board.children[0], canvas=bg.children[0];
  f.manager.setPresentation({...state,slotId:'conv-plus'},{host:conv});
  assert.equal(board.children.length,0); assert.equal(conv.children[0],bg); assert.equal(bg.children[0],canvas);
  f.manager.setPresentation({...state,slotId:'conv-plus',on:false});
  assert.equal(board.children[0],bg,'visible board reclaims the renderer');
  assert.deepEqual(f.counts(),{mounts:1,imports:1,disposed:0});
  f.manager.unregister('','board-gallery');
  bg.remove(); // WsGalLaunch.attach clears the same host during a remount.
  const replacement=new El(); board.appendChild(replacement);
  f.manager.setPresentation({...state,slotId:'board-gallery'},{host:board});
  assert.equal(board.children[0],bg,'same-host remount restores the retained background');
  assert.equal(board.children[1],replacement,'restoring the canvas preserves launcher controls');
  assert.equal(bg.children[0],canvas);
  assert.deepEqual(f.counts(),{mounts:1,imports:1,disposed:0});
  f.manager.setPresentation({...state,slotId:'board-gallery',on:false});
  assert.equal(f.active.at(-1),false); assert.equal(bg.hidden,true);
  f.manager.dispose(); assert.equal(f.counts().disposed,1);
});

test('a framed launcher detects shell support before the parent bundle initializes',()=>{
  const f=fixture(), parentRoot=new El('html');
  parentRoot.setAttribute('data-shell','1'); parentRoot.setAttribute('data-scenery-portal-support','1');
  f.doc.documentElement.setAttribute('data-frame','1');
  f.win.parent={document:{documentElement:parentRoot}};
  f.win.location={origin:'http://fixture'};
  vm.runInNewContext(readAssetSource('wsdashboard','dashboard-scenery-manager.js'),{window:f.win,document:f.doc});
  assert.equal(typeof f.win.WsShellBridgeScenery.attach,'function','static support creates the bridge without a parent manager');
  assert.equal(f.win.parent.WsSceneryManager,undefined);
});


test('engagement drives cold init while all suspension gates keep the fallback visible',async()=>{
  for (const gate of ['off','swap','hidden','overlay']) {
    const f=fixture(); f.publish(); await f.manager.ensureMounted();
    assert.equal(f.active.at(-1),true); assert.equal(f.portal().hidden,true);
    if (gate==='off') f.publish('board-gallery',{on:false});
    if (gate==='swap') f.manager.beginSwap();
    if (gate==='hidden') {f.doc.hidden=true; f.doc.fire('visibilitychange');}
    if (gate==='overlay') f.manager.setOverlayYield(true);
    assert.equal(f.active.at(-1),false,gate); assert.equal(f.portal().hidden,true);
    assert.equal(f.manager.diagnostics().suspended,true);
    if (gate==='off'||gate==='swap') f.publish();
    if (gate==='hidden') {f.doc.hidden=false; f.doc.fire('visibilitychange');}
    if (gate==='overlay') f.manager.setOverlayYield(false);
    assert.equal(f.active.at(-1),true,gate); assert.equal(f.portal().hidden,true);
    f.resolveReady(); assert.equal(f.portal().hidden,false); f.manager.dispose();
  }
});

test('canvas restoration reenables engaged init before ready and preserves suspension otherwise',async()=>{
  for (const gate of ['engaged','off','swap','hidden','overlay']) {
    const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
    f.options.onContextLost(); assert.equal(f.active.at(-1),false);
    if (gate==='off') f.publish('board-gallery',{on:false});
    if (gate==='swap') f.manager.beginSwap();
    if (gate==='hidden') {f.doc.hidden=true; f.doc.fire('visibilitychange');}
    if (gate==='overlay') f.manager.setOverlayYield(true);
    f.options.host.children[0].fire('webglcontextrestored');
    assert.equal(f.manager.diagnostics().contextLost,false,gate);
    assert.equal(f.manager.diagnostics().ready,false); assert.equal(f.portal().hidden,true);
    assert.equal(f.active.at(-1),gate==='engaged'||gate==='overlay',gate);
    if (gate==='overlay') assert.equal(f.presentations.at(-1).paused,true);
    if (gate==='off'||gate==='swap') f.publish();
    if (gate==='hidden') {f.doc.hidden=false; f.doc.fire('visibilitychange');}
    if (gate==='overlay') f.manager.setOverlayYield(false);
    assert.equal(f.active.at(-1),true); assert.equal(f.portal().hidden,true);
    f.options.onContextRestored({maxTaskMs:8,parallelCompile:true,stages:[],taskCount:1});
    assert.equal(f.portal().hidden,false); assert.equal(f.counts().mounts,1); assert.equal(f.counts().disposed,0);
    f.manager.dispose();
  }
});

test('suspending before the post-paint mount creates no context and permits a later mount',async()=>{
  for (const gate of ['off','swap','hidden','overlay']) {
    const f=fixture({browser:true}); f.publish(); const pending=f.manager.ensureMounted();
    await flush(); f.raf.shift()(); await flush();
    if (gate==='off') f.publish('board-gallery',{on:false});
    if (gate==='swap') f.manager.beginSwap();
    if (gate==='hidden') {f.doc.hidden=true; f.doc.fire('visibilitychange');}
    if (gate==='overlay') f.manager.setOverlayYield(true);
    f.tasks.shift()(); assert.equal(await pending,null);
    assert.equal(f.counts().mounts,0,gate); assert.equal(f.manager.diagnostics().contextCreations,0);
    assert.equal(f.portal(),undefined,'cancelled cold mount leaves no empty portal');
    if (gate==='off'||gate==='swap') f.publish();
    if (gate==='hidden') {f.doc.hidden=false; f.doc.fire('visibilitychange');}
    if (gate==='overlay') f.manager.setOverlayYield(false);
    const retry=f.manager.ensureMounted(); await flush(); f.raf.shift()(); await flush(); f.tasks.shift()();
    await retry; assert.equal(f.counts().mounts,1); assert.equal(f.active.at(-1),true); f.manager.dispose();
  }
});

test('shared overlay signal seeds once per document and honors root overview, hidden ancestors, overlapping overlays and shell state',()=>{
  const observers=[];
  class MutationObserver {
    constructor(callback) {this.callback=callback; this.targets=[]; observers.push(this);}
    observe(target) {this.targets.push(target);}
    disconnect() {this.targets.length=0;}
    emit() {this.callback([{target:doc.body}]);}
  }
  const win={MutationObserver,console}, root=new El('html'), body=new El('body');
  const doc=new El('document'); doc.documentElement=root; doc.body=body; doc.defaultView=win;
  let nodes=[], hiddenAncestor=false;
  doc.querySelectorAll=selector=>selector.includes('.d-ov-layer') ? nodes : [];
  doc.querySelector=selector=>doc.querySelectorAll(selector)[0] || null;
  const overlay=(hidden=false)=>({closest:selector=>selector==='[hidden]' && hiddenAncestor ? {} : null});
  const mod=require('../assets/dashboard-scenery-manager.js');
  const manager=mod.create({window:win,document:doc,portal:false});
  const signal=win.wsOverlayYield;
  assert.ok(signal && typeof signal.current==='function' && typeof signal.subscribe==='function','signal seeded before consumers');
  assert.equal(signal.current(),false);
  assert.equal(observers.length,1,'one observer per owning document');
  const events=[];
  const unsubscribe=signal.subscribe(value=>events.push(value));
  assert.deepEqual(events,[false],'initial state delivered synchronously');
  assert.equal(observers.length,1,'subscription reuses the seeded observer');
  // A second consumer reuses the same seeded signal and observer.
  const second=mod.create({window:win,document:doc,portal:false});
  assert.equal(win.wsOverlayYield,signal); assert.equal(observers.length,1);
  second.dispose();
  root.setAttribute('data-overview',''); observers[0].emit();
  assert.equal(signal.current(),true); assert.equal(events.at(-1),true);
  root.removeAttribute('data-overview'); observers[0].emit();
  assert.equal(signal.current(),false); assert.equal(events.at(-1),false);
  // Hidden ancestors and overlapping overlays hold yield until the final release.
  hiddenAncestor=true; nodes=[overlay()]; observers[0].emit();
  assert.equal(signal.current(),false,'overlay inside hidden ancestor is inactive');
  hiddenAncestor=false; observers[0].emit();
  assert.equal(signal.current(),true);
  nodes=[overlay(),overlay()]; observers[0].emit();
  assert.equal(signal.current(),true);
  nodes=[overlay()]; observers[0].emit();
  assert.equal(signal.current(),true,'one remaining overlay keeps yield active');
  nodes=[]; observers[0].emit();
  assert.equal(signal.current(),false,'final overlay release clears yield');
  // Only frame dim combines with DOM overlays on the shared signal.
  win.WsSceneryManager=manager;
  const ent={f:{rid:'r1'}};
  const bridge=mod.bindShell({window:win,document:doc,current:()=>ent,t:k=>k,send(){}});
  assert.equal(win.wsOverlayYield,signal); assert.equal(observers.length,1);
  // Non-overlapping iframe popover keeps wsOverlayYield false (no companion stage pause).
  ent.popover=true; ent.popoverOverlap=false; bridge.yieldOverlay(ent);
  assert.equal(signal.current(),false,'non-overlapping popover does not assert wsOverlayYield');
  assert.equal(events.at(-1),false,'companion stage subscriber stays unpaused on non-overlapping popover');
  ent.popoverOverlap=true; bridge.yieldOverlay(ent);
  assert.equal(signal.current(),false,'overlapping popover affects only the gallery');
  assert.equal(events.at(-1),false);
  assert.equal(manager.diagnostics().portalYielded,true);
  ent.popoverOverlap=false; bridge.yieldOverlay(ent);
  assert.equal(signal.current(),false,'releasing overlap clears wsOverlayYield even while non-overlapping popover stays open');
  // Legacy omitted popoverOverlap with popover:true fails safe to yielding.
  delete ent.popoverOverlap; ent.popover=true; bridge.yieldOverlay(ent);
  assert.equal(signal.current(),false);
  assert.equal(manager.diagnostics().portalYielded,true,'omitted popoverOverlap with popover:true hides the gallery');
  ent.popover=false; bridge.yieldOverlay(ent);
  assert.equal(signal.current(),false,'clearing legacy popover releases yield');
  for (const key of ['dim','toastOverlap']) {
    ent[key]=key==='dim' ? 0.5 : true; bridge.yieldOverlay(ent);
    assert.equal(signal.current(),key==='dim',key);
    assert.equal(manager.diagnostics().portalYielded,true,key);
    ent[key]=key==='dim' ? 0 : false; bridge.yieldOverlay(ent);
    assert.equal(signal.current(),false,key+' release');
  }
  nodes=[overlay()]; hiddenAncestor=false; observers[0].emit();
  ent.dim=0.5; bridge.yieldOverlay(ent);
  nodes=[]; observers[0].emit();
  assert.equal(signal.current(),true,'shell state keeps yield through DOM release');
  ent.dim=0; bridge.yieldOverlay(ent);
  assert.equal(signal.current(),false);
  unsubscribe(); bridge.dispose(); manager.dispose();
  assert.equal(observers[0].targets.length,0,'disposing last consumer detaches the observer');
  signal.subscribe(()=>{}); assert.equal(observers.length,2,'later subscribe creates a fresh observer after disposal');
});

test('non-overlapping popover keeps portal live and companion unpaused while preserving data-fpopover and CSS stacking parity',async()=>{
  const f=fixture(); f.publish(); await f.manager.ensureMounted(); f.resolveReady();
  f.win.WsSceneryManager=f.manager;
  const companionYields=[];
  const unsub=f.win.wsOverlayYield.subscribe(v=>companionYields.push(v));
  const root=f.doc.documentElement;
  root.style.setProperty=(k,v)=>{root.style[k]=v;};
  const ent={f:{rid:'r1'},loaded:true};
  const bridge=require('../assets/dashboard-scenery-manager.js').bindShell({
    window:f.win, document:f.doc, current:()=>ent, t:k=>k, send:()=>{}
  });
  // Run the real shLayout function from dashboard-shell-host.js to confirm
  // data-fpopover stays active for .ws-companion / WebContentsView protection
  // while #ws-scenery-portal and wsOverlayYield stay unyielded.
  const hostSrc=fs.readFileSync(require.resolve('../assets/dashboard-shell-host.js'),'utf8').replace(/\r\n/g,'\n');
  const shLayoutMatch=hostSrc.match(/\n  function shLayout\(ent\) \{[\s\S]*?\n  \}/);
  assert.ok(shLayoutMatch,'shLayout present in dashboard-shell-host.js');
  const shLayout=vm.runInNewContext(`(function(){${shLayoutMatch[0]}; return shLayout;})()`,{
    root, shScenery:bridge, railOpen:()=>{}
  });
  // (a) Non-overlapping popover: data-fpopover active, portal visible/live, companion unpaused.
  Object.assign(ent,{pincol:false,dim:0,popover:true,popoverOverlap:false,toastOverlap:false});
  shLayout(ent);
  assert.equal(root.hasAttribute('data-fpopover'),true,'data-fpopover remains active for companion/WebContentsView protection');
  assert.equal(f.portal().hidden,false,'portal stays visible for non-overlapping popover');
  assert.equal(f.manager.diagnostics().portalYielded,false);
  assert.equal(f.manager.diagnostics().active,true);
  assert.equal(companionYields.at(-1),false,'companion stage window stays unpaused');
  // (b) Overlapping popover hides only the portal.
  ent.popoverOverlap=true;
  shLayout(ent);
  assert.equal(root.hasAttribute('data-fpopover'),true);
  assert.equal(f.portal().hidden,true,'portal hides on overlapping popover');
  assert.equal(f.manager.diagnostics().portalYielded,true);
  assert.equal(companionYields.at(-1),false);
  // (c) Return to non-overlapping popover: portal resumes immediately, data-fpopover stays active.
  ent.popoverOverlap=false;
  shLayout(ent);
  assert.equal(root.hasAttribute('data-fpopover'),true);
  assert.equal(f.portal().hidden,false,'portal resumes when overlapping popover closes');
  assert.equal(companionYields.at(-1),false);
  // (d) Dim modal alongside non-overlapping popover still hides portal and sets data-fdim.
  ent.dim=0.5;
  shLayout(ent);
  assert.equal(root.hasAttribute('data-fdim'),true);
  assert.equal(f.portal().hidden,true,'modal dim always yields portal');
  assert.equal(companionYields.at(-1),true);
  ent.dim=0; ent.popover=false; ent.popoverOverlap=false;
  shLayout(ent);
  assert.equal(root.hasAttribute('data-fpopover'),false);
  assert.equal(root.hasAttribute('data-fdim'),false);
  assert.equal(f.portal().hidden,false);
  assert.equal(companionYields.at(-1),false);
  // (g) CSS stacking contract: portal follows #frames and lifts to exact var(--z-popovers)
  // under :root[data-shell][data-fpopover], staying above lifted .frames when unyielded and
  // display:none when hidden/yielded.
  assert.equal(f.body.children[0],f.frames);
  assert.equal(f.body.children[1],f.portal(),'#ws-scenery-portal is immediately after #frames in DOM order');
  const galCss=fs.readFileSync(require.resolve('../assets/dashboard-gallery-launch.css'),'utf8');
  const shellCss=fs.readFileSync(require.resolve('../assets/dashboard-shell.css'),'utf8');
  assert.match(shellCss,/:root\[data-shell\]\[data-fpopover\] \.frames \{ z-index: var\(--z-popovers\); \}/);
  assert.match(galCss,/:root\[data-shell\]\[data-fpopover\] #ws-scenery-portal \{ z-index: var\(--z-popovers\); \}/);
  assert.match(galCss,/#ws-scenery-portal\[hidden\] \{ display: none; \}/);
  unsub(); bridge.dispose(); f.manager.dispose();
});
