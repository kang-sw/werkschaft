import assert from "node:assert/strict";
import test from "node:test";
import { mount } from "./controller.ts";
import { fakeClock, fakeThree } from "./test-support.ts";
import type { SceneInstance, SceneContext, Options } from "./types.ts";
import type { SceneLightingSnapshot } from "./tod.ts";

const flush = async () => { for (let i=0;i<6;i++) await Promise.resolve(); };
function fixture(t: test.TestContext) {
  const clock=fakeClock(), gl=fakeThree();
  class Media extends EventTarget { matches=false; }
  const motion=new Media(), wide=new Media(); wide.matches=true;
  class Doc extends EventTarget {
    hidden=false;
    defaultView={
      matchMedia: (q: string) => q.includes("reduce") ? motion : wide,
      devicePixelRatio: 2, performance: {now:clock.now}, requestAnimationFrame:clock.request,
      cancelAnimationFrame:clock.cancel, setTimeout:clock.timeout, clearTimeout:clock.clear,
    };
    documentElement={ classList:{ contains:() => open } };
  }
  class Element extends EventTarget {
    ownerDocument=doc; parentElement: Element | null=null; clientHeight=400;
    getBoundingClientRect() { return {width:240,height:280,top:0,bottom:280,left:0}; }
  }
  const doc=new Doc(), bay=new Element(), canvas=new Element(), list=new Element();
  let open=true, idle=false, sceneDisposals=0, importError: Error | null=null;
  const lighting: (SceneLightingSnapshot | null)[]=[], fallbacks: boolean[]=[], signals: AbortSignal[]=[];
  const imports: string[]=[], updates: number[]=[];
  let intersection: ((entries: {target: Element; isIntersecting: boolean}[]) => void) | undefined;
  let mutation: (() => void) | undefined;
  const previous={ ResizeObserver:globalThis.ResizeObserver, MutationObserver:globalThis.MutationObserver, IntersectionObserver:globalThis.IntersectionObserver };
  globalThis.ResizeObserver=class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.MutationObserver=class { constructor(f: () => void) { mutation=f; } observe() {} disconnect() {} } as unknown as typeof MutationObserver;
  globalThis.IntersectionObserver=class {
    constructor(f: typeof intersection) { intersection=f; } observe() {} disconnect() {}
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
  const handle=mount(opts,{scene:"colosseum",tod:"day",quality:"balanced"});
  handle.bind(list as unknown as HTMLElement);
  t.after(() => handle.dispose());
  return {
    handle,clock,gl,doc,motion,wide,lighting,fallbacks,imports,signals,updates,makeScene,
    get sceneDisposals() { return sceneDisposals; },
    setCreate(f: typeof create) { create=f; },
    failImport(error: Error | null) { importError=error; },
    hide(v: boolean) { doc.hidden=v; doc.dispatchEvent(new Event("visibilitychange")); },
    idle(v: boolean) { idle=v; handle.wake(); },
    intersect(v: boolean) { intersection?.([{target:bay,isIntersecting:v}]); },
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
