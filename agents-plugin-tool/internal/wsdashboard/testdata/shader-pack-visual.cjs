// Opt-in pixel acceptance: production slot at left, approved reference at right.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, reference] = process.argv.slice(2);
const dir = process.env.WS_SHADER_VISUAL_DIR;
const diagnosticNames = ['uRes','uDpr','uTime','uWin','uProjection','uAltitude','uBreach','uBreachT','uWater','uWaterTex','uMisc','uStageFog','uWeatherEnv','uCloudMacro','uWindVec','uSkyTint'];
const canvas = '.rail-companion-window canvas:not(.rail-window-fallback)';
async function wait(p, fn, arg) {
  try { return await p.waitForFunction(fn,arg,{timeout:60000}); }
  catch (e) {
    console.error('capture diagnostic',await p.evaluate(()=>({
      stats:document.querySelector('.rail-companion-window canvas')?.__wsCompanionStageStats,
      uniforms:visualQA.uniforms && Object.fromEntries(['uTime','uBreach','uWindVec'].map(k=>[k,visualQA.uniforms[k]])),
      handles:visualQA.handles.length
    }))); throw e;
  }
}

function instrument() {
  if (self !== top) return;
  const q = window.visualQA = { handles: [], config: false, uniforms: {}, gl: null };
  localStorage.setItem('ws.companion.characterHidden', '1');
  Object.defineProperty(document,'hidden',{configurable:true,get:()=>!!q.paused});
  document.addEventListener('ws-companion-config', () => { q.config = true; }, { once: true });
  const workers = navigator.serviceWorker;
  if (workers) Object.getPrototypeOf(workers).register = async () => { throw Error('fixture'); };
  const C = window.WsCompanion = {};
  C.stageWindowImport = async url => {
    const m = await import(url);
    return { ...m, mount(...args) {
      args[0].isIdle = () => true;
      const h = m.mount(...args); q.handles.push(h);
      args[0].canvas.__wsShaderPackPose?.({elevation:0,time:6}); return h;
    } };
  };
  const get = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(type, opts) {
    if (type === 'webgl2') opts = { ...opts, preserveDrawingBuffer: true };
    const gl = get.call(this, type, opts);
    if (type === 'webgl2' && (this.closest('.rail-companion-window') || this.dataset.kind === 'after')) q.gl = gl;
    return gl;
  };
  const p = WebGL2RenderingContext.prototype, locations = new WeakMap(), loc = p.getUniformLocation;
  p.getUniformLocation = function(program, name) {
    const l = loc.call(this, program, name); if (l) locations.set(l, name); return l;
  };
  for (const method of ['uniform1f', 'uniform2f', 'uniform3f', 'uniform4f', 'uniform4fv']) {
    const fn = p[method];
    p[method] = function(l, ...args) {
      if (this === q.gl && l) q.uniforms[locations.get(l)] = method === 'uniform4fv' ? Array.from(args[0]) : args;
      return fn.call(this, l, ...args);
    };
  }
}
async function select(page, scene, mode = 'scene-front') {
  await page.evaluate(({ scene, mode }) => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { level: 'avatar', director: 'rules', pack: 'stage-fixture', stageScene: scene, windowMode: mode },
  })), { scene, mode });
  await wait(page, scene => document.querySelector('.rail-companion-window canvas')?.__wsCompanionStageStats?.preset === scene
    || document.querySelector('.rail-companion-window canvas')?.__wsCompanionStageStats?.pack?.id === scene, scene);
}
async function size(page, w, h) {
  await page.addStyleTag({ content: '.rail-companion-window {width:' + w + 'px!important;height:' + h + 'px!important;min-height:0!important;flex:none!important;}' });
  await page.locator('#rlist').evaluate(l => { l.scrollTop = l.scrollHeight; l.dispatchEvent(new Event('scroll')); });
  await page.evaluate(() => dispatchEvent(new Event('resize')));
  await wait(page, ({w,h}) => {
    const c = document.querySelector('.rail-companion-window canvas');
    return c?.width === w && c.height === h;
  }, {w,h});
}
async function pixels(page) {
  return page.locator(canvas).evaluate(c => ({ png:c.toDataURL(), width:c.width, height:c.height,
    stats:c.__wsCompanionStageStats, uniforms:visualQA.uniforms }));
}
async function compare(page, a, b, name, clip) {
  const r = await page.evaluate(async ({a,b,clip}) => {
    async function read(src) { const img = new Image(); img.src = src; await img.decode(); return img; }
    const [ia,ib] = await Promise.all([read(a),read(b)]);
    const out = document.createElement('canvas'); out.width = ia.width * 2; out.height = ia.height;
    const ctx = out.getContext('2d', { willReadFrequently: true });
    ctx.drawImage(ia,0,0); ctx.drawImage(ib,ia.width,0);
    const aa = ctx.getImageData(0,0,ia.width,ia.height).data;
    const bb = ctx.getImageData(ia.width,0,ia.width,ia.height).data;
    const hist = new Uint32Array(256); let n=0, sum=0, max=0, changedPixels=0;
    const differences=[];
    for (let y=clip?.top ?? 0;y<(clip?.bottom ?? ia.height);y++) for (let x=0;x<ia.width;x++) {
      const i=(y*ia.width+x)*4;
      if (aa[i]!==bb[i] || aa[i+1]!==bb[i+1] || aa[i+2]!==bb[i+2]) {changedPixels++; if (differences.length<12) differences.push({x,y,a:Array.from(aa.slice(i,i+3)),b:Array.from(bb.slice(i,i+3))});}
      for(let c=0;c<3;c++){const d=Math.abs(aa[i+c]-bb[i+c]); hist[d]++; sum+=d; n++; max=Math.max(max,d);}
    }
    let acc=0,p99=0; for(let i=0;i<256;i++){ acc+=hist[i]; if(acc>=n*.99){p99=i;break;} }
    return {mean:sum/n,p99,max,changedPixels,differences,png:out.toDataURL()};
  }, {a:a.png,b:b.png,clip});
  await fs.writeFile(path.join(dir,name+'.png'), Buffer.from(r.png.split(',')[1],'base64'));
  delete r.png;
  console.log(name, JSON.stringify(r)); return {name,...r};
}
async function posed(page, p) {
  const n = await page.locator(canvas).evaluate(c => c.__wsCompanionStageStats.frames);
  await page.locator(canvas).evaluate((c,p) => c.__wsShaderPackPose(p),p);
  await wait(page,n => document.querySelector('.rail-companion-window canvas')?.__wsCompanionStageStats?.frames > n+8,n);
  return pixels(page);
}

(async () => {
  assert.ok(path.isAbsolute(dir)); await fs.mkdir(dir,{recursive:true});
  const browser = await chromium.launch({headless:true,args:[
    '--disable-features=LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSocket',
    '--use-gl=angle','--use-angle=swiftshader','--enable-unsafe-swiftshader']});
  try {
    const context = await browser.newContext({viewport:{width:1680,height:960},locale:'en-US'});
    await context.addInitScript(instrument);
    const page = await context.newPage();
    await page.clock.setFixedTime(new Date(2026,6,15,13));
    const errors=[];
    page.on('pageerror',e=>errors.push(e.message));
    await page.route('**/api/companion/agents',r=>r.fulfill({json:{resolved_agents:{}}}));
    await page.route('**/tracker/stores',r=>r.fulfill({json:{stores:[],rev:0}}));
    await page.goto(base+'/s/alpha01');
    await wait(page,()=>visualQA.config && WsCompanion?.debugStage?.()?.vrm?.loaded);
    if (process.env.WS_SHADER_VISUAL_LEGACY) {
      await require('./shader-pack-legacy.cjs')(page,dir,process.env.WS_SHADER_VISUAL_LEGACY); return;
    }
    await select(page,'midwater');
    await size(page,500,320);
    await wait(page,()=>document.querySelector('.rail-companion-window canvas')?.__wsCompanionStageStats?.shaderPack?.frames>0);
    const ref = await browser.newPage({viewport:{width:1680,height:960}});
    await ref.addInitScript(instrument);
    await ref.addInitScript(() => {
      const request = requestAnimationFrame;
      window.requestAnimationFrame = fn => request(function gate(t) {
        if (window.visualPaused) request(gate); else fn(t);
      });
      const D = Date;
      window.Date = class extends D {
        constructor(...args) {
          if (args.length === 7 && window.visualHour !== undefined) args[3] = window.visualHour;
          super(...args);
        }
      };
    });
    await ref.goto(reference+'/index.html?anim=0&cadence=0&spring=0&hud=0&t=6');
    await ref.addStyleTag({content:'#pane {width:500px!important;height:320px!important;inset:0!important;}'});
    await wait(ref,()=>window.__breach?.stats().frames>0);
    await ref.evaluate(()=>{visualPaused=true;});
    const poses=[
      {name:'underwater',elevation:0},{name:'meniscus',elevation:.18},{name:'above',elevation:.6},
      ...[.4,1.5,3.5].map(emergeAge=>({name:'emerge-'+emergeAge,elevation:.6,emergeAge})),
      {name:'plunge-0.3',elevation:0,plungeAge:.3},
      {name:'night-rain',elevation:.6,preset:'night'},
    ];
    const results=[];
    for(const p of poses.filter(p=>!process.env.WS_SHADER_VISUAL_POSES || process.env.WS_SHADER_VISUAL_POSES.split(',').includes(p.name))) {
      await page.clock.setFixedTime(new Date(2026,6,15,p.preset==='night'?23:13));
      await page.evaluate(weather => visualQA.handles.at(-1).applyWeatherState({weather,seed:20261206}),p.preset==='night'?'thunderstorm':'clear');
      const production = await posed(page,{...p,time:6});
      // The inactive renderer yields the GPU while its peer captures. No
      // watchdog bypass or production frame-cost injection is used.
      await page.evaluate(()=>{visualQA.paused=true;document.dispatchEvent(new Event('visibilitychange'));});
      await ref.evaluate(p=>{
        window.visualPaused=false;
        window.visualHour = p.preset === 'night' ? 23 : 13;
        return __breach.pose({elev:p.elevation,emergeAge:p.emergeAge,plungeAge:p.plungeAge,
          t:6,preset:p.preset==='night'?'storm':'day',frame:'wide',view:'after'});
      },p);
      await ref.evaluate(()=>{visualPaused=true;});
      const expected = await ref.locator('canvas[data-kind="after"]').evaluate(c=>({png:c.toDataURL(),width:c.width,height:c.height}));
      assert.equal(production.width,expected.width); assert.equal(production.height,expected.height);
      const difference=await compare(page,production,expected,p.name);
      results.push(difference);
      assert.equal(difference.p99,0,p.name+' 99th-percentile channel parity');
      assert.ok(difference.mean<.001 && difference.max<=20,p.name+' sparse wet-lens floating point residual');
      const expectedUniforms=await ref.evaluate(()=>visualQA.uniforms);
      console.log('pose uniforms',p.name,JSON.stringify(Object.fromEntries(diagnosticNames.map(k=>[k,[production.uniforms[k],expectedUniforms[k]]]))));
      await page.evaluate(()=>{visualQA.paused=false;document.dispatchEvent(new Event('visibilitychange'));});
    }
    await page.clock.setFixedTime(new Date(2026,6,15,13));
    await page.evaluate(()=>visualQA.handles.at(-1).applyWeatherState({weather:'clear',seed:20261206}));
    const pinned = await posed(page,{elevation:.18,time:6});
    await select(page,'midwater','bottom'); await size(page,500,320);
    await page.evaluate(()=>visualQA.handles.at(-1).applyWeatherState({weather:'clear',seed:20261206}));
    await page.locator('#rlist').evaluate(l=>{
      l.scrollTop=l.scrollHeight-l.clientHeight-80; l.dispatchEvent(new Event('scroll'));
    });
    const inline = await posed(page,{elevation:.18,time:6});
    const clip = await page.locator(canvas).evaluate(c=>{
      const b=c.getBoundingClientRect(),l=document.getElementById('rlist'),r=l.getBoundingClientRect();
      return {top:Math.ceil(Math.max(0,r.top-b.top)),bottom:Math.floor(Math.min(b.height,r.top+l.clientHeight-b.top))};
    });
    assert.ok(clip.bottom>clip.top && clip.bottom-clip.top<320,'inline capture must be partially clipped');
    const overlap = await compare(page,inline,pinned,'inline-pinned-meniscus',clip);
    results.push({...overlap,clip});
    console.log('inline inputs',JSON.stringify({clip,pinned:pinned.uniforms.uProjection,inline:inline.uniforms.uProjection}));
    assert.equal(overlap.max,0,'inline framing matches pinned over every visible row');
    assert.deepEqual(errors,[]);
    await fs.writeFile(path.join(dir,'metrics.json'),JSON.stringify(results,null,2)+'\n');
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exit(1);});
