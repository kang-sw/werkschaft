import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildCamera, DEG } from './math-utils.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { createSkyBase } from './sky-base.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import { composeBay } from './ground-gwangalli.ts';
import { beach, buildBusan, buildCoast, headland } from './ground-gwangalli-city.ts';
import { TOWERS } from './ground-gwangalli-bridge.ts';
import { barges, showTime, STARS, volley } from './ground-gwangalli-fireworks.ts';

test('Gwangalli follows the minute at each ten-minute boundary, with no playback history', () => {
  const start = Date.UTC(2026,11,25,12,10);
  assert.equal(showTime(start-1,1,false),null);
  assert.equal(showTime(start,1,false),0);
  assert.equal(showTime(start+59999,1,false),59.999);
  assert.equal(showTime(start+60000,1,false),null);
  assert.equal(showTime(start+8550,.12,false),null);
  assert.equal(showTime(start+8550,1,true),null);
  const a = volley(showTime(start+8550,1,false)!);
  const b = volley(showTime(start+608550,1,false)!);
  assert.deepEqual(a,b);
  assert.notDeepEqual(a,volley(8.6));
  assert.notDeepEqual(a,volley(8.55+4.6));
  const shapes = new Set<number>(), colors = new Set<number>();
  for (let i=0; i<a.length; i+=8) {
    assert.ok(a[i+2]!>beach(a[i]!) && a[i+2]!<headland(a[i]!));
    shapes.add(a[i+6]!);
    colors.add(a[i+5]!);
  }
  assert.equal(shapes.size,4);
  assert.ok(colors.size>=4);
});

test('both towers stay inside the frame at every pan corner in both aspects', () => {
  for (const [w,h] of [[826,480],[351,558]] as const) {
    for (const yaw of [-3,0,3]) for (const pitch of [-2,0,2]) {
      const { eye,projection:[sx,sy,tx,ty] } = composeBay(w,h,yaw*DEG,pitch*DEG);
      for (const [x,,z] of TOWERS) {
        assert.ok(Math.abs((x-eye[0])*sx/z+tx)<.96);
        for (const y of [0,172]) assert.ok(Math.abs((y-eye[1])*sy/z+ty)<.65);
      }
    }
  }
});

test('seeded structures and terrain have finite attributes and no zero-length struts', () => {
  const city = buildBusan(), land = buildCoast();
  assert.deepEqual(city,buildBusan());
  for (const [v,n] of [[city.buildings,12],[city.beams,10],[city.lights,6],[city.trees,6],[land.vertices,6]] as const) {
    assert.ok(v.length/n>500 && v.length%n===0 && v.every(Number.isFinite));
  }
  assert.ok(land.indices.length%3===0 && land.indices.every(i=>i<land.vertices.length/6));
  const b = city.beams;
  for (let i=0; i<b.length; i+=10) {
    assert.ok(b[i+3]!>0 && b[i+7]!>0);
    assert.ok(Math.hypot(b[i]!-b[i+4]!,b[i+1]!-b[i+5]!,b[i+2]!-b[i+6]!)>.01);
  }
});

test('both coast meshes meet the seawall and the mirror omits the inland city', () => {
  const city = buildBusan();
  for (const mirror of [false,true]) {
    const { vertices } = buildCoast(mirror);
    let waterfront = 0;
    for (let i=0; i<vertices.length; i+=6) {
      if (Math.abs(vertices[i+2]!-headland(vertices[i]!))>.001) continue;
      assert.equal(vertices[i+1],6);
      waterfront++;
    }
    assert.ok(waterfront>0);
  }
  for (const [key,stride] of [['buildings',12],['beams',10],['lights',6]] as const) {
    const reflected = city.mirror[key];
    assert.ok(reflected.length>0 && reflected.length<city[key].length);
    for (let i=0; i<reflected.length; i+=stride) assert.ok(reflected[i+2]!>beach(reflected[i]!));
  }
  const { beams } = city.mirror;
  for (const [x,,z] of TOWERS) {
    assert.ok(beams.some((v,i)=>i%10===0 && v===x && beams[i+2]===z));
  }
});

function device() {
  const f = fakeGL({ trackTextures:true });
  const gl = new Proxy(f.gl,{
    get(target,key) {
      if (key==='getParameter') return (name:number) => name===target.MAX_TEXTURE_SIZE ? 2048 : target.getParameter(name);
      return Reflect.get(target,key);
    },
  });
  return { ...f,gl };
}

test('a night pan keeps the main city including lamps below 240k triangles', () => {
  const { gl,calls } = device();
  const sky = createSkyBase(fakeGL().gl,{ profile:'rail-compact' });
  const ground = defaultGroundRegistry.create('gwangalli',gl);
  const view = { ...ground.getCameraDefaults(),width:351,height:558 };
  try {
    sky.applyWeatherState({ tod:'blue',weather:'clear',season:'summer' });
    ground.render(buildCamera(view),sky);
    calls.length=0;
    ground.render(buildCamera({ ...view,yaw:3*DEG,pitch:-2*DEG }),sky);
    const views = new Map<WebGLFramebuffer,number>();
    for (const { framebuffer,name,args } of calls) {
      if (!framebuffer) continue;
      let triangles = 0;
      if (name==='drawElementsInstanced') triangles=Number(args[1])*Number(args[4])/3;
      if (name==='drawArraysInstanced') triangles=Number(args[2])*Number(args[3])/3;
      if (triangles) views.set(framebuffer,(views.get(framebuffer) ?? 0)+triangles);
    }
    assert.equal(views.size,2);
    const [main,mirror] = [...views.values()];
    assert.ok(main!<240000 && mirror!<main!,String([main,mirror]));
    assert.ok(!calls.some(c=>c.name==='bufferData' || c.name==='texImage2D'));
  } finally {
    ground.dispose(); sky.dispose();
  }
});

test('the two fireworks draws reuse a settled bay and stop under reduced motion', t => {
  const { gl,calls,live } = device();
  const sky = createSkyBase(fakeGL().gl,{ profile:'rail-compact' });
  sky.applyWeatherState({ tod:'blue',weather:'clear',season:'summer' });
  const ground = defaultGroundRegistry.create('gwangalli',gl);
  const width=351, height=558, view = { ...ground.getCameraDefaults(),width,height };
  const camera = buildCamera(view);
  const input = { width,height,dt:1/30,elapsed:3,pointerX:.5,pointerY:.5,pointerActive:false,
    dragging:false,reducedMotion:false };
  let now = Date.UTC(2026,11,25,12,10,8);
  t.mock.method(Date,'now',()=>now);
  const draw = (reducedMotion=false,cam=camera) => {
    calls.length=0;
    const stats = ground.renderFrame!(cam,sky,{ ...input,reducedMotion });
    const draws = calls.filter(c=>['drawArrays','drawElementsInstanced','drawArraysInstanced'].includes(c.name));
    assert.equal(stats.drawCalls,draws.length);
    return draws;
  };
  try {
    assert.equal(ground.label,'광안리');
    assert.ok(draw().some(c=>c.framebuffer));
    now+=100;
    const active=draw();
    assert.deepEqual(active.map(c=>c.name),['drawArrays','drawArraysInstanced','drawArraysInstanced']);
    assert.equal(active[2]!.args[3],barges.length*STARS);
    assert.ok(active.every(c=>!c.framebuffer));
    assert.ok(!calls.some(c=>c.name==='bufferData' || c.name==='texImage2D'));
    assert.equal(draw(true).length,1);
    now+=60000;
    assert.equal(draw().length,1);
    assert.ok(draw(false,buildCamera({ ...view,yaw:DEG })).some(c=>c.framebuffer));
    now-=60000;
    sky.applyWeatherState({ tod:'day',weather:'clear' });
    const day = draw();
    assert.ok(day.some(c=>c.framebuffer));
    assert.equal(day.filter(c=>!c.framebuffer).length,1);
    assert.equal(draw().length,1);
    sky.applyWeatherState({ season:'winter',weather:'snow',precipType:2,precipIntensity:1 });
    const snow=draw();
    assert.ok(snow.some(c=>c.framebuffer));
    assert.equal(snow.at(-1)!.name,'drawArraysInstanced');
  } finally {
    ground.dispose(); ground.dispose(); sky.dispose();
  }
  assert.equal(live.size,0);
  assert.equal(gl.getError(),gl.NO_ERROR);
});

test('lost contexts stop all draws and restoration rebuilds both views and the weather pass', () => {
  const first=device(), second=device();
  const sky=createSkyBase(fakeGL().gl,{ profile:'rail-compact' });
  const ground=defaultGroundRegistry.create('gwangalli',first.gl);
  const camera=buildCamera({ ...ground.getCameraDefaults(),width:826,height:480 });
  try {
    sky.applyWeatherState({ weather:'rain',precipType:1,precipIntensity:1 });
    ground.render(camera,sky);
    first.calls.length=0;
    ground.onContextLost!();
    assert.equal(ground.render(camera,sky).drawCalls,0);
    assert.equal(first.calls.length,0);
    ground.onContextRestored!(second.gl);
    ground.render(camera,sky);
    assert.ok(second.calls.some(c=>c.framebuffer && c.name==='drawElementsInstanced'));
    assert.ok(second.calls.some(c=>c.name==='drawArraysInstanced' && !c.framebuffer));
    assert.ok(!second.calls.some(c=>c.name==='bindTexture' && first.live.has(c.args[1] as object)));
  } finally {
    ground.dispose(); sky.dispose();
  }
  assert.equal(second.live.size,0);
  assert.equal(second.gl.getError(),second.gl.NO_ERROR);
});
