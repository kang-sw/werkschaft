import assert from "node:assert/strict";
import test from "node:test";
import { isFixedWindowMode, type WindowMode } from "../companion-stage/window-geometry.ts";
import { mount, portraitFov, PORTRAIT_ASPECT } from "./controller.ts";
import { fakeClock, fakeThree } from "./test-support.ts";
import type { SceneInstance, SceneContext, Options, Frame } from "./types.ts";
import type { SceneLightingSnapshot } from "./tod.ts";

const flush = async () => { for (let i=0;i<6;i++) await Promise.resolve(); };
function fixture(t: test.TestContext, { mode, panel: pinned = false, bind = true, layout: withLayout = false }: { mode?: WindowMode; panel?: boolean; bind?: boolean; layout?: boolean } = {}) {
  const clock=fakeClock(), gl=fakeThree();
  // Optional document scheduler double: one pending job per owner/key/phase.
  const reads=new Map<string,() => void>(), writes=new Map<string,() => void>();
  const enqueue=(jobs: Map<string,() => void>, fn: () => void, job?: {owner: unknown; key: string}) => {
    const key=String(job?.owner)+"/"+job?.key; jobs.set(key,fn);
    return { queued:true, cancel() { if (jobs.get(key)===fn) jobs.delete(key); } };
  };
  const layout={
    readPhase:(fn: () => void, job?: {owner: unknown; key: string}) => enqueue(reads,fn,job),
    writePhase:(fn: () => void, job?: {owner: unknown; key: string}) => enqueue(writes,fn,job),
    cancelOwner() { reads.clear(); writes.clear(); }, phase:() => "",
    pending:() => reads.size+writes.size,
    drain() {
      for (const jobs of [reads,writes]) { const run=[...jobs.values()]; jobs.clear(); run.forEach(fn => fn()); }
    },
  };
  class Media extends EventTarget { matches=false; }
  const motion=new Media(), wide=new Media(); wide.matches=true;
  class Doc extends EventTarget {
    hidden=false;
    defaultView={
      matchMedia: (q: string) => q.includes("reduce") ? motion : wide,
      devicePixelRatio: 2, performance: {now:clock.now}, requestAnimationFrame:clock.request,
      cancelAnimationFrame:clock.cancel, setTimeout:clock.timeout, clearTimeout:clock.clear,
      wsLayoutScheduler: withLayout ? layout : undefined,
    };
    resizing=false;
    documentElement={ hasAttribute: () => this.resizing, classList:{ contains:() => open } };
  }
  class Element extends EventTarget {
    ownerDocument=doc; parentElement: Element | null=null; clientHeight=400; scrollTop=0; scrollHeight=400;
    getBoundingClientRect() { return {width:240,height:280,top:0,bottom:280,left:0}; }
  }
  const doc=new Doc(), bay=new Element(), canvas=new Element(), list=new Element(), panel=new Element();
  if (pinned) bay.parentElement=panel;
  let open=true, idle=false, sceneDisposals=0, importError: Error | null=null;
  const lighting: (SceneLightingSnapshot | null)[]=[], fallbacks: boolean[]=[], signals: AbortSignal[]=[];
  const imports: string[]=[], updates: number[]=[];
  let intersection: ((entries: {target: Element; isIntersecting: boolean}[]) => void) | undefined;
  const observers: { root: unknown; disconnected: boolean }[]=[];
  let mutation: (() => void) | undefined;
  const previous={ ResizeObserver:globalThis.ResizeObserver, MutationObserver:globalThis.MutationObserver, IntersectionObserver:globalThis.IntersectionObserver };
  globalThis.ResizeObserver=class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.MutationObserver=class { constructor(f: () => void) { mutation=f; } observe() {} disconnect() {} } as unknown as typeof MutationObserver;
  globalThis.IntersectionObserver=class {
    record: { root: unknown; disconnected: boolean };
    constructor(f: typeof intersection, o: { root: unknown }) { intersection=f; this.record={root:o.root,disconnected:false}; observers.push(this.record); }
    observe() {} disconnect() { this.record.disconnected=true; }
  } as unknown as typeof IntersectionObserver;
  t.after(() => Object.assign(globalThis,previous));
  const makeScene=(ctx: SceneContext, id: "colosseum" | "moraine"): SceneInstance => {
    const T=gl.THREE, scope=ctx.engineApi.createResources();
    const scene=new T.Scene(), anchor=new T.Object3D();
    const geo=scope.track(new T.BufferGeometry()), tex=scope.track(new T.CanvasTexture({} as HTMLCanvasElement));
    const mat=scope.track(new T.ShaderMaterial({uniforms:{t:{value:tex}},fragmentShader:"void main(){gl_FragColor=vec4(1.);}"}));
    scene.add(new T.Mesh(geo,mat),anchor);
    const reflection=ctx.engineApi.createRenderTarget(16,16);
    let disposed=false;
    return {
      id,scene,anchor,dock:{dist:1.7,height:1.38,fov:26},far:9000,
      cascades:[{center:new T.Vector3(),radius:100,range:1000,bias:0.5}],
      update:frame => updates.push(frame.dt),
      dispose() { if (disposed) return; disposed=true; sceneDisposals++; scope.dispose(); reflection.dispose(); },
    };
  };
  let create=(ctx: SceneContext,id: "colosseum" | "moraine") => Promise.resolve(makeScene(ctx,id));
  const opts: Options={
    bay:bay as unknown as HTMLElement, canvas:canvas as unknown as HTMLCanvasElement,
    THREE:gl.THREE,isIdle:() => idle,activity:() => { idle=false; },
    fallback:v => fallbacks.push(v),onLighting:s => lighting.push(s),
    loadScene:async id => { imports.push(id); if (importError) throw importError; return {createScene:ctx => { signals.push(ctx.signal); return create(ctx,id); }}; },
  };
  const handle=mount(opts,{scene:"colosseum",tod:"day",quality:"balanced",mode});
  if (bind) handle.bind(list as unknown as HTMLElement);
  t.after(() => handle.dispose());
  return {
    handle,clock,gl,doc,list,bay,panel,observers,layout,motion,wide,lighting,fallbacks,imports,signals,updates,makeScene,
    get sceneDisposals() { return sceneDisposals; },
    setCreate(f: typeof create) { create=f; },
    failImport(error: Error | null) { importError=error; },
    hide(v: boolean) { doc.hidden=v; doc.dispatchEvent(new Event("visibilitychange")); },
    idle(v: boolean) { idle=v; handle.wake(); },
    intersect(v: boolean) { intersection?.([{target:bay,isIntersecting:v}]); },
    resizing(v: boolean) { doc.resizing=v; mutation?.(); },
    drawer(v: boolean) { wide.matches=false; open=v; mutation?.(); },
    context(v: boolean) { gl.setLost(v); canvas.dispatchEvent(new Event(v ? "webglcontextlost" : "webglcontextrestored",{cancelable:true})); },
  };
}
test("controller hides lighting, stops all scheduling, restores context shadows, and fully disposes GPU resources", async t => {
  const f=fixture(t); await flush();
  assert.equal(f.handle.debugState().ready,true);
  assert.deepEqual(f.imports,["colosseum"]); assert.ok(f.lighting.at(-1));
  const shadows=f.handle.debugState().shadowRenders;
  f.clock.advance(1000);
  assert.equal(f.handle.debugState().shadowRenders,shadows,"steady animation has zero shadow draws");
  f.idle(true); f.clock.advance(1000);
  assert.equal(f.handle.debugState().fps,6); assert.equal(f.updates.at(-1),0,"elevator dt pauses idle");
  for (const hide of [f.hide,f.intersect,f.drawer]) {
    // intersection(false) hides; the other setters use true/false in the reverse order.
    const value=hide===f.hide;
    hide(value);
    assert.equal(f.clock.pending,0); assert.equal(f.lighting.at(-1),null);
    const frames=f.handle.debugState().frames;
    f.clock.advance(10000); assert.equal(f.handle.debugState().frames,frames);
    hide(!value); assert.ok(f.lighting.at(-1));
  }
  f.motion.matches=true; f.motion.dispatchEvent(new Event("change"));
  const staticFrames=f.handle.debugState().frames;
  assert.equal(f.clock.pending,0); f.handle.wake(); f.clock.advance(100000); assert.equal(f.handle.debugState().frames,staticFrames);
  f.context(true); assert.equal(f.handle.debugState().contextLost,true);
  assert.equal(f.clock.pending,0); assert.equal(f.lighting.at(-1),null);
  f.context(false); assert.equal(f.handle.debugState().contextLost,false);
  assert.ok(f.handle.debugState().shadowRenders>shadows);
  f.handle.setOptions({quality:"low",tod:"blue"});
  assert.equal(f.handle.debugState().quality,"low");
  f.handle.dispose(); f.handle.dispose();
  assert.equal(f.clock.pending,0); assert.equal(f.lighting.at(-1),null);
  assert.equal(f.gl.loseContext,1); assert.equal(f.sceneDisposals,1);
  assert.equal(f.handle.debugState().renderTargets,0);
  for (const resource of f.gl.created) assert.equal(resource.disposed,1,resource.kind);
});
test("rapid scene switches abort stale async builds and dispose results that finish late", async t => {
  const f=fixture(t); await flush();
  let resolve!: (v: SceneInstance) => void, stale: SceneInstance | undefined;
  f.setCreate((ctx,id) => {
    if (id==="moraine") { stale=f.makeScene(ctx,id); return new Promise(r => { resolve=r; }); }
    return Promise.resolve(f.makeScene(ctx,id));
  });
  f.handle.setPreset("moraine"); await flush();
  const signal=f.signals.at(-1)!;
  f.handle.setPreset("colosseum"); await flush();
  assert.equal(signal.aborted,true);
  assert.equal(f.handle.debugState().scene,"colosseum");
  resolve(stale!); await flush();
  assert.equal(f.sceneDisposals,2,"outgoing and late stale scene are each disposed");
  assert.equal(f.handle.debugState().scene,"colosseum");
  f.handle.dispose();
  assert.equal(f.sceneDisposals,3);
  for (const resource of f.gl.created) assert.equal(resource.disposed,1,resource.kind);
});
test("a quality change during a pending build aborts it and restarts at the new quality", async t => {
  const f=fixture(t); await flush();
  const qualities: string[]=[]; let resolve!: (v: SceneInstance) => void, stale: SceneInstance | undefined;
  f.setCreate((ctx,id) => {
    qualities.push(ctx.quality);
    if (qualities.length===1) { stale=f.makeScene(ctx,id); return new Promise(r => { resolve=r; }); }
    return Promise.resolve(f.makeScene(ctx,id));
  });
  f.handle.setPreset("moraine"); await flush();
  const superseded=f.signals.at(-1)!; assert.equal(f.handle.debugState().ready,false);
  f.handle.setOptions({quality:"high"}); await flush();
  assert.equal(superseded.aborted,true); assert.deepEqual(qualities,["balanced","high"]);
  assert.equal(f.handle.debugState().ready,true); assert.equal(f.handle.debugState().quality,"high");
  const live=f.sceneDisposals;
  resolve(stale!); await flush();
  assert.equal(f.sceneDisposals,live+1,"the superseded build is disposed, not adopted");
  assert.equal(f.handle.debugState().ready,true);
  f.handle.dispose();
  for (const resource of f.gl.created) assert.equal(resource.disposed,1,resource.kind);
});
test("a render failure falls back, stops scheduling, and a later preset recovers", async t => {
  const warn=t.mock.method(console,"warn",() => {});
  const f=fixture(t); await flush();
  f.setCreate((ctx,id) => {
    const s=f.makeScene(ctx,id); s.update=() => { throw new Error("boom"); }; return Promise.resolve(s);
  });
  f.handle.setPreset("moraine"); await flush();
  assert.equal(f.fallbacks.at(-1),true); assert.equal(f.lighting.at(-1),null);
  assert.equal(f.clock.pending,0); assert.equal(warn.mock.callCount(),1);
  const frames=f.handle.debugState().frames; f.clock.advance(5000);
  assert.equal(f.handle.debugState().frames,frames);
  f.setCreate((ctx,id) => Promise.resolve(f.makeScene(ctx,id)));
  f.handle.setPreset("colosseum"); await flush(); f.clock.advance(1000);
  assert.equal(f.fallbacks.at(-1),false); assert.ok(f.handle.debugState().frames>frames);
  f.handle.dispose();
  for (const resource of f.gl.created) assert.equal(resource.disposed,1,resource.kind);
});
test("module import and scene factory failures fall back without wedging the controller", async t => {
  const warn=t.mock.method(console,"warn",() => {});
  const f=fixture(t); await flush();
  const before=f.sceneDisposals;
  f.failImport(new Error("chunk 404"));
  f.handle.setPreset("moraine"); await flush();
  assert.equal(f.sceneDisposals,before+1,"the outgoing scene is released"); assert.equal(f.handle.debugState().ready,false);
  assert.equal(f.fallbacks.at(-1),true); assert.equal(f.lighting.at(-1),null); assert.equal(f.clock.pending,0);
  f.failImport(null); f.setCreate(() => Promise.reject(new Error("factory")));
  f.handle.setPreset("colosseum"); await flush();
  assert.equal(f.handle.debugState().ready,false); assert.equal(f.fallbacks.at(-1),true);
  assert.equal(warn.mock.callCount(),2);
  f.setCreate((ctx,id) => Promise.resolve(f.makeScene(ctx,id)));
  f.handle.setPreset("moraine"); await flush(); f.clock.advance(1000);
  assert.equal(f.handle.debugState().ready,true); assert.equal(f.fallbacks.at(-1),false);
  f.handle.dispose();
  for (const resource of f.gl.created) assert.equal(resource.disposed,1,resource.kind);
});

for (const id of ["colosseum", "moraine"] as const) test(id + " scroll matches legacy aperture elevation on the next draw without inertia", async t => {
  const f=fixture(t); await flush();
  const samples: number[]=[];
  f.setCreate((ctx,sceneId) => {
    const s=f.makeScene(ctx,sceneId);
    s.update=frame => samples.push(frame.scroll);
    return Promise.resolve(s);
  });
  f.handle.setPreset(id === "colosseum" ? "moraine" : "colosseum"); await flush();
  f.handle.setPreset(id); await flush();
  for (const reduced of [false,true]) {
    f.motion.matches=reduced; f.motion.dispatchEvent(new Event("change"));
    // Short lists never reach full elevation; long lists reach it within one pane height.
    for (const maxScroll of [0,140,280,2800]) {
      f.list.scrollHeight=f.list.clientHeight+maxScroll;
      for (const distance of [0,70,140,280,560,140,0]) {
        f.list.scrollTop=Math.max(0,maxScroll-distance);
        const frames=f.handle.debugState().frames;
        f.list.dispatchEvent(new Event("scroll"));
        // Independent of production: pixels above the bottom is min(maxScroll,distance); legacy aperture saturates at 280.
        const expected=Math.min(1,Math.min(maxScroll,distance)/280);
        f.clock.advance(16);
        assert.ok(f.handle.debugState().frames>frames,"the scroll draw lands in the next scheduler frame");
        assert.equal(samples.at(-1),expected,"scene receives exact legacy elevation even at dt=0");
        assert.equal(f.handle.debugState().scroll,expected);
        f.clock.advance(200);
        assert.equal(f.handle.debugState().scroll,expected,"no spring tail after scrolling stops");
      }
    }
  }
});
test("idle render samples scroll geometry directly with no damping", async t => {
  const f=fixture(t); await flush();
  f.idle(true);
  f.list.scrollHeight=800; f.list.scrollTop=330;
  f.clock.advance(200);
  assert.equal(f.handle.debugState().scroll,0.25);
  f.list.scrollTop=400;
  f.clock.advance(200);
  assert.equal(f.handle.debugState().scroll,0);
});
test("camera reads updated pose, composes mockup breathing/parallax, and forwards exclusion", async t => {
  const f=fixture(t); await flush();
  let live!: SceneInstance, last!: Frame;
  const exclusion=new f.gl.THREE.Vector4(1,2,3,4);
  f.setCreate((ctx,id) => {
    live=f.makeScene(ctx,id); live.pose={yaw:0,pitch:0,fov:0};
    live.exclude=() => exclusion;
    live.update=frame => { last=frame; if (live.pose) Object.assign(live.pose,{yaw:0.3,pitch:0.2,fov:41}); };
    return Promise.resolve(live);
  });
  f.handle.setPreset("moraine"); await flush();
  let px=0, py=0, previous=last.time;
  const event=new Event("pointermove");
  Object.assign(event,{clientX:240,clientY:0}); f.bay.dispatchEvent(event);
  // Observe each rendered frame to independently integrate the pointer follower.
  live.beforeRender=frame => {
    const dt=frame.time-previous; previous=frame.time;
    px+=(1-px)*Math.min(1,dt*2.5); py+=(1-py)*Math.min(1,dt*2.5);
    const hy=(Math.sin(frame.time*0.37)*0.6+Math.sin(frame.time*0.83)*0.4)*0.0022;
    const hp=(Math.sin(frame.time*0.29+1.3)*0.6+Math.sin(frame.time*0.71)*0.4)*0.0015;
    const yaw=0.3+px*0.02+hy, pitch=0.2+py*0.01+hp;
    assert.ok(Math.abs(frame.camera.position.x-Math.sin(yaw)*Math.cos(pitch)*1.7)<1e-10);
    assert.ok(Math.abs(frame.camera.position.y-(1.38+Math.sin(pitch)*1.7))<1e-10);
    assert.equal(frame.camera.fov,41);
  };
  f.clock.advance(500); live.beforeRender=undefined;
  const materials=f.gl.created.filter(r => r.kind==="material" && !r.disposed) as unknown as {uniforms: Record<string,{value: unknown}>}[];
  const uniforms=materials.filter(m => m.uniforms.uExclude).map(m => m.uniforms.uExclude!);
  assert.ok(uniforms.length>0);
  for (const u of uniforms) assert.deepEqual(u.value,exclusion);
  live.exclude=() => null;
  f.motion.matches=true; f.motion.dispatchEvent(new Event("change"));
  assert.ok(Math.abs(last.camera.position.x-Math.sin(0.3+0.02)*Math.cos(0.2+0.01)*1.7)<1e-10);
  for (const u of uniforms) {
    const v=u.value as {x:number;y:number;z:number;w:number};
    assert.deepEqual([v.x,v.y,v.z,v.w],[0,-1e5,0,0]);
  }
  live.pose=undefined; live.exclude=undefined;
  f.handle.refresh(true);
  assert.equal(last.camera.fov,26);
  assert.ok(Math.abs(last.camera.position.y-(1.38+Math.sin(0.01)*1.7))<1e-10);
});
test("view switches refresh shadows without module reload and false suppresses redraw", async t => {
  const f=fixture(t); await flush();
  let live!: SceneInstance;
  const views: string[]=[];
  f.setCreate((ctx,id) => {
    live=f.makeScene(ctx,id);
    live.setView=id => { views.push(id); return id!=="ignored"; };
    return Promise.resolve(live);
  });
  f.handle.setPreset("moraine"); await flush();
  const shadows=f.handle.debugState().shadowRenders, imports=f.imports.length;
  f.handle.setOptions({view:"sunbeam"});
  assert.equal(views.at(-1),"sunbeam");
  assert.ok(f.handle.debugState().shadowRenders>shadows);
  assert.equal(f.imports.length,imports);
  const after=f.handle.debugState().shadowRenders;
  f.handle.setOptions({view:"ignored"}); f.clock.advance(100);
  assert.equal(f.handle.debugState().shadowRenders,after);
  assert.equal(f.handle.debugState().view,"ignored");
});

test("view changed during async creation is applied to the completed scene", async t => {
  const f=fixture(t); await flush();
  let resolve!: (s: SceneInstance) => void, live!: SceneInstance;
  const views: string[]=[], initial: (string | undefined)[]=[];
  f.setCreate((ctx,id) => {
    initial.push(ctx.view); live=f.makeScene(ctx,id);
    live.setView=id => { views.push(id); };
    return new Promise(r => { resolve=r; });
  });
  f.handle.setOptions({view:"grand-rim"});
  f.handle.setPreset("moraine"); await flush();
  f.handle.setOptions({view:"facade"});
  resolve(live); await flush();
  assert.deepEqual(initial,["grand-rim"]);
  assert.deepEqual(views,["facade"]);
  assert.equal(f.handle.debugState().view,"facade");
});

test("controller defers changing GPU targets until resize drag ends", async t => {
  const f=fixture(t); await flush();
  let h=280;
  f.bay.getBoundingClientRect=() => ({width:240,height:h,top:0,bottom:h,left:0});
  const before=f.gl.created.filter(r => r.kind === "target").length;
  f.resizing(true);
  h=300; f.handle.wake(); h=320; f.handle.wake();
  assert.equal(f.gl.created.filter(r => r.kind === "target").length,before);
  f.resizing(false);
  assert.ok(f.gl.created.filter(r => r.kind === "target").length > before);
});

test("a burst of scroll events coalesces into scheduler frames instead of one render each", async t => {
  const f=fixture(t); await flush();
  f.list.scrollHeight=f.list.clientHeight+2800;
  f.clock.advance(100);
  const frames=f.handle.debugState().frames, passes=f.gl.renders;
  for (let i=1;i<=120;i++) { f.list.scrollTop=i*10; f.list.dispatchEvent(new Event("scroll")); }
  assert.equal(f.handle.debugState().frames,frames,"no synchronous draw from the burst");
  f.clock.advance(16);
  assert.equal(f.handle.debugState().scroll,1,"altitude is current (2800 max scroll, 1200 down = 1600px above bottom, past one 280px aperture)");
  assert.ok(f.handle.debugState().frames-frames<=2,"120 events drew "+(f.handle.debugState().frames-frames)+" frames");
  assert.ok(f.gl.renders-passes>=1);
  // Reduced motion has no ticks: the burst still lands exactly one draw.
  f.motion.matches=true; f.motion.dispatchEvent(new Event("change")); f.clock.advance(100);
  const still=f.handle.debugState().frames;
  for (let i=1;i<=120;i++) { f.list.scrollTop=i*5; f.list.dispatchEvent(new Event("scroll")); }
  f.clock.advance(100);
  assert.equal(f.handle.debugState().frames-still,1);
});

test("scroll listeners read no geometry: one keyed read-phase job per frame updates altitude before the draw", async t => {
  const f=fixture(t,{layout:true}); await flush();
  f.list.scrollHeight=f.list.clientHeight+2800;
  f.clock.advance(100); f.layout.drain();
  let reads=0;
  for (const key of ["scrollTop","scrollHeight","clientHeight"] as const) {
    let value=f.list[key];
    Object.defineProperty(f.list,key,{ configurable:true, get() { reads++; return value; }, set(next: number) { value=next; } });
  }
  const frames=f.handle.debugState().frames;
  for (let i=1;i<=120;i++) { f.list.scrollTop=i*10; f.list.dispatchEvent(new Event("scroll")); }
  assert.equal(reads,0,"the scroll listener reads no layout geometry");
  assert.equal(f.layout.pending(),1,"the burst queued one keyed read job");
  f.layout.drain();
  assert.equal(reads,3,"one read pass: scrollHeight, clientHeight and scrollTop once each");
  assert.equal(f.handle.debugState().scroll,1,"altitude is current after the read phase, before any draw");
  assert.equal(f.handle.debugState().frames,frames,"no synchronous draw");
  f.clock.advance(16);
  assert.ok(f.handle.debugState().frames>frames,"the draw lands in the next scheduler frame");
  f.hide(true); reads=0;
  f.list.dispatchEvent(new Event("scroll"));
  assert.equal(f.layout.pending(),0,"a hidden document queues no read job");
  f.layout.drain(); assert.equal(reads,0);
});

const scroll=(f: ReturnType<typeof fixture>, top: number) => { f.list.scrollTop=top; f.list.dispatchEvent(new Event("scroll")); f.clock.advance(16); };
for (const mode of ["bottom","scene-front","menu-slot","menu-full"] as const) test(mode+" scroll elevation follows its mode curve on the next draw without inertia", async t => {
  const f=fixture(t,{mode,panel:true}); await flush();
  const fixed=isFixedWindowMode(mode);
  for (const maxScroll of [0,140,280,2800]) {
    f.list.scrollHeight=f.list.clientHeight+maxScroll;
    for (const distance of [0,70,140,280,1400,2800,140,0]) {
      const frames=f.handle.debugState().frames;
      scroll(f,Math.max(0,maxScroll-distance));
      // Independent of production: pinned spans the whole range, inline saturates after one 280px pane.
      const above=Math.min(maxScroll,distance);
      const expected=fixed ? (maxScroll>0 ? above/maxScroll : 0) : Math.min(1,above/280);
      assert.ok(f.handle.debugState().frames>frames,"scroll draws in the next scheduler frame");
      assert.equal(f.handle.debugState().scroll,expected);
      f.clock.advance(200);
      assert.equal(f.handle.debugState().scroll,expected,"no spring tail after scrolling stops");
    }
  }
  // Pinned windows spread elevation over the whole list; the inline one saturates after one pane.
  f.list.scrollHeight=f.list.clientHeight+2800;
  scroll(f,1400); assert.equal(f.handle.debugState().scroll,fixed ? 0.5 : 1);
  scroll(f,2660); assert.equal(f.handle.debugState().scroll,fixed ? 0.05 : 0.5);
  f.list.scrollHeight=f.list.clientHeight; scroll(f,0);
  assert.equal(f.handle.debugState().scroll,0,"a list without overflow stays at elevation 0");
});

for (const [mode,bayTop] of [["menu-slot",580],["menu-full",0],["bottom",580]] as const) test(mode+" 3D window clips against "+(mode==="bottom" ? "the list" : "its panel"), async t => {
  const f=fixture(t,{mode,panel:true}); await flush();
  // The list ends at 300 while the bay sits in the panel below it.
  f.list.getBoundingClientRect=() => ({width:240,height:300,top:0,bottom:300,left:0}); f.list.clientHeight=300;
  f.panel.getBoundingClientRect=() => ({width:240,height:900,top:0,bottom:900,left:0});
  f.bay.getBoundingClientRect=() => ({width:240,height:900-bayTop,top:bayTop,bottom:900,left:0});
  f.handle.refresh(true);
  const frames=f.handle.debugState().frames;
  f.clock.advance(1000);
  if (mode==="bottom") { assert.equal(f.handle.debugState().frames,frames); assert.equal(f.clock.pending,0); }
  else assert.ok(f.handle.debugState().frames>frames,"the pinned bay keeps rendering");
  assert.equal(f.observers.at(-1)!.root,mode==="bottom" ? f.list : f.panel);
});

test("3D mode switches rebuild observers only across inline and pinned and keep the engine", async t => {
  const f=fixture(t,{panel:true}); await flush();
  const renderers=() => f.gl.created.filter(r => r.kind==="renderer").length, engines=renderers();
  const live=() => f.observers.filter(o => !o.disconnected).map(o => o.root);
  assert.deepEqual(live(),[f.list]);
  f.handle.setOptions({mode:"bottom"}); f.handle.setOptions({});
  assert.equal(f.observers.length,1,"an unchanged mode is a no-op");
  f.list.scrollHeight=f.list.clientHeight+2800; f.list.scrollTop=1400;
  f.handle.setOptions({mode:"scene-front"});
  assert.equal(f.observers.length,2); assert.deepEqual(live(),[f.panel]);
  assert.equal(f.handle.debugState().scroll,0.5);
  for (const mode of ["menu-slot","menu-full","scene-front"] as const) {
    f.handle.setOptions({mode}); assert.equal(f.observers.length,2,mode+" keeps the panel observer");
  }
  f.handle.setOptions({mode:"bottom"});
  assert.deepEqual(live(),[f.list]); assert.equal(f.handle.debugState().scroll,1);
  scroll(f,2800); assert.equal(f.handle.debugState().scroll,0,"the rebound list still drives scroll");
  assert.equal(renderers(),engines); assert.equal(f.gl.loseContext,0); assert.equal(f.handle.debugState().ready,true);
});

test("3D mode set before bind applies at bind", async t => {
  const f=fixture(t,{panel:true,bind:false}); await flush();
  f.handle.setOptions({mode:"menu-full"});
  assert.equal(f.observers.length,0);
  f.handle.bind(f.list as unknown as HTMLElement);
  assert.deepEqual(f.observers.map(o => o.root),[f.panel]);
});

test("a scene declaring shiftRefAspect shifts the frustum and the next scene restores symmetry", async t => {
  const f=fixture(t,{mode:"menu-full",panel:true}); await flush();
  let seen: Frame["camera"] | undefined;
  f.setCreate((ctx,id) => {
    const s=f.makeScene(ctx,id); if (id==="moraine") s.shiftRefAspect=1.0;
    s.beforeRender=frame => { seen=frame.camera; }; return Promise.resolve(s);
  });
  f.handle.setPreset("moraine"); await flush();
  f.panel.getBoundingClientRect=f.bay.getBoundingClientRect=() => ({width:280,height:898,top:0,bottom:898,left:0});
  f.handle.refresh(true);
  assert.equal(seen!.fov,26,"shift lens keeps the base fov");
  assert.notEqual(seen!.projectionMatrix.elements[9],0);
  assert.notEqual(seen!.projectionMatrixInverse.elements[13],0);
  f.handle.setPreset("colosseum"); await flush();
  f.handle.refresh(true);
  assert.equal(seen!.projectionMatrix.elements[9],0);
  assert.equal(seen!.projectionMatrixInverse.elements[13],0);
  assert.ok(seen!.fov>26,"scene without shiftRefAspect falls back to the portrait fov");
});

test("tall pinned panels widen the vertical fov to hold the portrait horizontal field", async t => {
  for (const aspect of [PORTRAIT_ASPECT,0.86,1.25,2]) assert.equal(portraitFov(26,aspect),26);
  for (const aspect of [0,NaN,-1]) assert.equal(portraitFov(26,aspect),26);
  const f=fixture(t,{mode:"menu-full",panel:true}); await flush();
  let live!: SceneInstance, fov=0;
  f.setCreate((ctx,id) => { live=f.makeScene(ctx,id); live.beforeRender=frame => { fov=frame.camera.fov; }; return Promise.resolve(live); });
  f.handle.setPreset("moraine"); await flush();
  assert.equal(fov,26,"landscape docks keep the authored fov");
  f.panel.getBoundingClientRect=f.bay.getBoundingClientRect=() => ({width:300,height:900,top:0,bottom:900,left:0});
  f.handle.refresh(true);
  const half=(deg: number) => Math.tan(deg*Math.PI/360);
  assert.ok(fov>40 && fov<50,`portrait fov ${fov}`);
  assert.ok(Math.abs(half(fov)/3-half(26)*PORTRAIT_ASPECT)<1e-12,"horizontal field matches the 0.6 aspect dock");
});
