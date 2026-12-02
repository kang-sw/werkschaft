import assert from "node:assert/strict";
import test from "node:test";
import { createEngine } from "./engine.ts";
import { createResources, disposeObject, yieldBuild } from "./resources.ts";
import { createSky } from "./sky.ts";
import { fakeThree } from "./test-support.ts";
import type { Quality } from "./types.ts";

for (const quality of ["low","balanced","high"] as Quality[]) test(quality + " owns and frees post/shadow targets across resize, tier change, and restore", () => {
  const f=fakeThree(), T=f.THREE;
  const engine=createEngine(T,{} as HTMLCanvasElement,quality);
  engine.setSize(240,280,1);
  engine.setShadows([
    {center:new T.Vector3(),radius:10,range:100,bias:0.1},
    {center:new T.Vector3(),radius:100,range:1000,bias:0.5},
  ]);
  const expected=quality==="low" ? 2 : quality==="balanced" ? 13 : 19;
  assert.equal(engine.renderTargets,expected);
  const scene=new T.Scene(), cam=new T.PerspectiveCamera();
  engine.shared.uSunDir.value.set(0,1,0);
  engine.updateShadows(scene);
  const renders=engine.shadowRenders;
  assert.equal(renders,quality==="low" ? 1 : 2);
  for (let i=0;i<100;i++) engine.updateShadows(scene);
  assert.equal(engine.shadowRenders,renders);
  engine.render(scene,cam,0);
  if (quality==="low") assert.equal(engine.renderer.toneMapping,T.AgXToneMapping);
  engine.restore(); engine.updateShadows(scene);
  assert.equal(engine.shadowRenders,renders*2);
  engine.setSize(360,420,1); assert.equal(engine.renderTargets,expected);
  engine.setQuality("high"); assert.equal(engine.renderTargets,19);
  const reflection=engine.createRenderTarget(512,512);
  assert.equal(engine.renderTargets,20); reflection.dispose(); reflection.dispose(); assert.equal(engine.renderTargets,19);
  engine.dispose(); engine.dispose();
  assert.equal(engine.renderTargets,0); assert.equal(f.loseContext,1);
  for (const resource of f.created) assert.equal(resource.disposed,1,resource.kind);
});
test("clip scissors the HDR scene pass and the final composite, and skips a zero-row slice", () => {
  const f=fakeThree(), T=f.THREE, engine=createEngine(T,{} as HTMLCanvasElement,"balanced");
  engine.setSize(240,320,1.25);
  const scene=new T.Scene(), cam=new T.PerspectiveCamera(), r=engine.renderer as unknown as { log: string[]; scissor: {x:number;y:number;z:number;w:number}; scissorTest: boolean };
  engine.render(scene,cam,0);
  const full=r.log.length; assert.ok(!r.log.some(e => e.endsWith("S")),"unclipped draws never scissor");
  r.log.length=0;
  engine.render(scene,cam,0,{x:0,y:100,w:240,h:220});
  assert.equal(r.log.length,full+1,"same passes plus one unscissored MSAA resolve");
  assert.equal(r.log[0],"tS","HDR scene pass is scissored"); assert.equal(r.log.at(-1),"cS","composite is scissored");
  assert.equal(r.log.filter(e => e.endsWith("S")).length,2);
  assert.equal(r.scissorTest,false,"scissor state is restored");
  assert.deepEqual([r.scissor.x,r.scissor.y,r.scissor.z,r.scissor.w].map(Math.round),[0,0,240,284],"CSS px, bottom-left origin: the top 100px is clipped, less the 64px composite overscan");
  r.log.length=0;
  engine.render(scene,cam,0,{x:0,y:100,w:240,h:0});
  assert.equal(r.log.length,0,"nothing visible: zero render calls");
  engine.dispose();
});
test("MSAA HDR target is re-resolved with scissor off after the scissored scene draw", () => {
  const f=fakeThree(), T=f.THREE, engine=createEngine(T,{} as HTMLCanvasElement,"balanced");
  engine.setSize(240,320,1.25);
  const scene=new T.Scene(), cam=new T.PerspectiveCamera();
  const r=engine.renderer as unknown as { log: string[]; render(): void; target: { scissorTest: boolean; samples: number } | null; autoClear: boolean };
  const real=r.render.bind(r), seen: { scissor: boolean; auto: boolean; samples: number }[]=[];
  r.render=function(this: typeof r){ if (this.target) seen.push({ scissor: this.target.scissorTest, auto: this.autoClear, samples: this.target.samples }); real(); };
  engine.render(scene,cam,0,{x:0,y:100,w:240,h:220});
  assert.deepEqual(r.log.slice(0,2),["tS","tn"],"scissored scene draw, then an unscissored no-autoClear resolve");
  assert.ok(seen[0]!.samples>0,"HDR target is multisampled");
  assert.deepEqual([seen[0]!.scissor,seen[1]!.scissor],[true,false],"resolve render sees hdr.scissorTest=false");
  assert.equal(seen[1]!.auto,false,"resolve pass must not clear the drawn slice"); assert.equal(r.autoClear,true,"autoClear restored");
  // A throwing resolve still restores autoClear and the HDR scissor.
  r.render=function(this: typeof r){ if (this.target && !this.target.scissorTest && !this.autoClear) throw new Error("resolve"); real(); };
  assert.throws(() => engine.render(scene,cam,0,{x:0,y:100,w:240,h:220}),/resolve/);
  assert.equal(r.autoClear,true);
  engine.dispose();
});
test("a throwing scene draw never leaks renderer or HDR target scissor state", () => {
  const f=fakeThree(), T=f.THREE, engine=createEngine(T,{} as HTMLCanvasElement,"balanced");
  engine.setSize(240,320,1.25);
  const scene=new T.Scene(), cam=new T.PerspectiveCamera();
  const r=engine.renderer as unknown as { render(): void; target: { scissorTest: boolean } | null; scissorTest: boolean };
  const real=r.render.bind(r);
  const seen: { hdr: { scissorTest: boolean } | null }={ hdr: null };
  r.render=function(this: typeof r){ seen.hdr=this.target; throw new Error("boom"); };
  assert.throws(() => engine.render(scene,cam,0,{x:0,y:100,w:240,h:220}),/boom/);
  assert.ok(seen.hdr,"the HDR scene pass was the draw that threw");
  assert.equal(seen.hdr.scissorTest,false,"hdr scissor reset in finally"); assert.equal(r.scissorTest,false);
  // Throw only on the final composite: the renderer scissor is still restored.
  r.render=function(this: typeof r){ if (!this.target) throw new Error("late"); real(); };
  assert.throws(() => engine.render(scene,cam,0,{x:0,y:100,w:240,h:220}),/late/);
  assert.equal(r.scissorTest,false,"composite scissor reset in finally");
  engine.dispose();
});
test("no float extension uses direct tone mapping and UnsignedByte reflection targets", () => {
  const f=fakeThree(false), T=f.THREE, engine=createEngine(T,{} as HTMLCanvasElement,"high");
  engine.setSize(240,280,2);
  assert.equal(engine.hdr,false); assert.equal(engine.renderTargets,1,"only blank shadow target");
  engine.render(new T.Scene(),new T.PerspectiveCamera(),0);
  assert.equal(engine.renderer.toneMapping,T.AgXToneMapping);
  engine.dispose();
  assert.ok(f.created.every(r => r.disposed===1));
});
test("world disposal deduplicates geometry/material/texture ownership and leaves borrowed shadow maps alive", () => {
  const f=fakeThree(), T=f.THREE, engine=createEngine(T,{} as HTMLCanvasElement,"low");
  const geo=new T.BufferGeometry(), tex=new T.CanvasTexture({} as HTMLCanvasElement);
  const reflection=engine.createRenderTarget(16,16);
  const mat=new T.ShaderMaterial({ uniforms: { ...engine.shared, ownTexture:{value:tex},reflection:{value:reflection.texture} } });
  const depth=new T.ShaderMaterial({});
  const group=new T.Group(), a=new T.Mesh(geo,mat), b=new T.Mesh(geo,mat);
  a.userData.depthMat=depth; group.add(a,b);
  disposeObject(group);
  assert.equal(engine.renderTargets,2,"scene does not own borrowed shadow or reflection attachments");
  engine.dispose();
  assert.ok(f.created.every(r => r.disposed===1));
});
test("resource scopes release partial async builds on abort without a timer left behind", async () => {
  const scope=createResources(), abort=new AbortController();
  let disposed=0;
  scope.track({dispose() { disposed++; }});
  abort.signal.addEventListener("abort",() => scope.dispose(),{once:true});
  const work=yieldBuild(abort.signal);
  abort.abort();
  await assert.rejects(work);
  scope.dispose(); assert.equal(disposed,1);
  scope.track({dispose() { disposed++; }}); assert.equal(disposed,2,"late allocation is immediately freed");
});

test("ported cumulus sky owns all geometry and materials without owning shared shadow samplers", () => {
  const f=fakeThree(), T=f.THREE, engine=createEngine(T,{} as HTMLCanvasElement,"balanced");
  const sky=createSky(T,engine.shared,{clusters:[{x:0,y:100,z:-200,size:10}],seed:7});
  assert.ok(sky.puffCount>0);
  sky.update(new T.PerspectiveCamera());
  sky.dispose(); engine.dispose();
  for (const resource of f.created) assert.equal(resource.disposed,1,resource.kind);
});
