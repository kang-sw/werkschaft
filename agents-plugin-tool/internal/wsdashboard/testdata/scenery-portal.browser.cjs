// Real WebGL acceptance for the persistent shell portal. Counters are installed
// in every document before scripts run; only Scenery's bound rAF is counted.
// Every scenario runs twice: in the production worker mode (the canvas is
// transferred to a DedicatedWorker, so page GL hooks see nothing and Scenery
// must request zero main-thread frames) and with the test-only
// __wsSceneryRenderMode='main' override, which keeps the GL introspection
// (context counts, draw counts, synthetic context loss) on the main thread.
const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const [base, standaloneBase] = process.argv.slice(2);
const key = 'ws.gallery.scenery.v1';
const probe = render => {
  if (render === 'main') window.__wsSceneryRenderMode = 'main';
  window.__sc = {contexts:0, transfers:0, ticks:0, scheduled:0, draws:0, contextAt:0, paintAt:0, fallback:null};
  const launcherFallback = () => {
    const frame = document.querySelector('iframe.sframe.on');
    const launcher = (frame?.contentDocument || document).querySelector('.gal-plus[data-active]');
    window.__sc.fallback = launcher && {background:getComputedStyle(launcher).backgroundColor,
      width:launcher.getBoundingClientRect().width, portal:launcher.hasAttribute('data-scenery-portal')};
  };
  const transfer = HTMLCanvasElement.prototype.transferControlToOffscreen;
  if (transfer) HTMLCanvasElement.prototype.transferControlToOffscreen = function(...args) {
    if (this.classList.contains('gl-scenery-canvas')) {
      window.__sc.transfers++; window.__sc.contextAt = performance.now(); launcherFallback();
    }
    return transfer.apply(this, args);
  };
  const seen = new WeakSet(), get = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(type, ...args) {
    const gl = get.call(this, type, ...args);
    if (type === 'webgl2' && this.classList.contains('gl-scenery-canvas') && gl && !seen.has(gl)) {
      seen.add(gl); window.__sc.contexts++; window.__sc.contextAt = performance.now(); launcherFallback();
      for (const method of ['drawArrays','drawElements','drawArraysInstanced','drawElementsInstanced']) {
        const original = gl[method].bind(gl);
        gl[method] = (...values) => {window.__sc.draws++; return original(...values);};
      }
    }
    return gl;
  };
  const raf = window.requestAnimationFrame.bind(window);
  window.__nativeRaf = raf;
  // A tick is a frame Scenery code requests itself (its immediate caller is the
  // Scenery bundle). Coalesced layout-scheduler phases requested on Scenery's
  // behalf (worker pointer forwarding) are counted apart as `scheduled`.
  window.requestAnimationFrame = cb => {
    const stack = new Error().stack || '', module = /gallery-scenery[^/]*\.mjs/;
    const scenery = module.test(stack.split('\n').slice(2).find(Boolean) || '');
    const scheduled = !scenery && module.test(stack);
    return raf(t => {if (scenery) window.__sc.ticks++; else if (scheduled) window.__sc.scheduled++; cb(t);});
  };
  new PerformanceObserver(list => {
    for (const entry of list.getEntries()) if (entry.name === 'first-contentful-paint') window.__sc.paintAt = entry.startTime;
  }).observe({type:'paint', buffered:true});
  try {
    localStorage.setItem('ws.gallery.scenery.v1','1');
    if (!localStorage.getItem('portal-seeded')) {
      localStorage.setItem('portal-seeded','1');
      for (const id of ['livesession','livepeer','boardsession']) localStorage.setItem('ws.dashboard.cards.'+id,'{}');
      localStorage.removeItem('ws.dashboard.layout');
    }
  } catch (_) {}
};
const frameOf = async tab => (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
const diag = tab => tab.evaluate(() => WsSceneryManager.getDiagnostics());
const frames = tab => tab.evaluate(() => +document.querySelector('.gl-scenery-canvas')?.__wsSceneryStats?.frames || 0);
async function paint(tab) {
  await tab.evaluate(() => new Promise(resolve => {
    const channel = new MessageChannel();
    channel.port1.onmessage = () => {channel.port1.close(); channel.port2.close(); resolve();};
    window.__nativeRaf(() => window.__nativeRaf(() => channel.port2.postMessage(null)));
  }));
}
// The worker's activity lease mirrors its render loop (raf 1 while looping).
const workerRaf = tab => tab.evaluate(() => (window.wsActivityLease?.snapshot().owners['scenery-worker']?.entries || []).map(e => e.raf));
// The worker publishes a final snapshot when its loop stops. Cross successive
// paint and task boundaries using the native rAF captured before the counters.
async function quiet(tab, label, render) {
  if (render === 'worker') await tab.waitForFunction(() => {
    const entries = window.wsActivityLease?.snapshot().owners['scenery-worker']?.entries || [];
    return entries.length > 0 && entries.every(e => e.raf === 0);
  });
  await paint(tab);
  const counts = () => tab.evaluate(() => ({ticks:window.__sc.ticks, scheduled:window.__sc.scheduled,
    draws:window.__sc.draws,
    frames:+document.querySelector('.gl-scenery-canvas')?.__wsSceneryStats?.frames || 0}));
  const before = await counts();
  for (let i=0;i<8;i++) await paint(tab);
  if (render === 'worker') assert.deepEqual(await workerRaf(tab),[0],label+': worker loop remains stopped');
  assert.deepEqual(await counts(), before, label+' ('+render+'): zero Scenery callbacks, scheduled phases, GPU submissions and frames');
  console.log('ok - '+label+' ('+render+') ticks=0 scheduled=0 draws=0 frames held');
}
async function live(tab) {
  await tab.waitForFunction(() => window.WsSceneryManager?.getDiagnostics().active);
  const n = await frames(tab);
  await tab.waitForFunction(n => (+document.querySelector('.gl-scenery-canvas')?.__wsSceneryStats?.frames || 0) > n, n);
}
async function showLauncher(page) {
  await page.waitForFunction(() => !!window.WsCards?.gallery?.());
  await page.waitForFunction(() => !!document.querySelector('#bgal .gal-dot.empty'));
  await page.locator('#bgal .gal-dot.empty').click();
  await page.waitForFunction(() => document.querySelector('#bgal .gal-plus').hasAttribute('data-active'));
}
async function fallback(page, selector='#bgal .gal-plus') {
  assert.ok(await page.locator(selector).evaluate(el => {
    const s = getComputedStyle(el), dock = el.querySelector('.gl-dock');
    return !el.hasAttribute('data-scenery-portal') && s.backgroundColor !== 'rgba(0, 0, 0, 0)' &&
      getComputedStyle(dock).visibility === 'visible' && el.getBoundingClientRect().width > 0;
  }), selector+': static background and glass dock remain in the session');
}
// Worker mode positively proves the transfer and that no main-thread Scenery
// frame or WebGL context exists; forced main mode keeps the GL counters.
async function rendererMode(tab, render, label) {
  const sc = await tab.evaluate(() => window.__sc);
  if (render === 'main') {
    assert.equal(sc.contexts,1,label+': one main-thread Scenery context');
    assert.equal(sc.transfers,0,label+': forced main thread keeps the canvas');
    assert.ok(sc.ticks>0 && sc.draws>0,label+': active Scenery produces instrumented callbacks and GPU draws');
  } else {
    assert.equal(sc.transfers,1,label+': the Scenery canvas was transferred to the worker');
    assert.equal(sc.contexts,0,label+': no main-thread Scenery WebGL context');
    assert.equal(sc.ticks,0,label+': worker Scenery requests zero main-thread frames');
    console.log('ok - '+label+' (worker): transfers=1 contexts=0 ticks=0 layout-scheduler phases='+sc.scheduled);
  }
}
// Sample the compositor, since reading the WebGL buffer misses both documents'
// filters. Keep the real plate tint, geometry and frame in place. Only the
// controls' ink is hidden, and a stationary stripe covers the moving sky.
async function glassContrast(tab, plate) {
  const box = await plate.boundingBox();
  const clip = {x:Math.floor(box.x+box.width/2)-32, y:Math.floor(box.y+box.height/2)-2, width:64, height:4};
  const png = await tab.screenshot({clip});
  return tab.evaluate(async data => {
    const bytes = Uint8Array.from(atob(data), c => c.charCodeAt(0));
    const bitmap = await createImageBitmap(new Blob([bytes],{type:'image/png'}));
    const ctx = document.createElement('canvas').getContext('2d');
    ctx.drawImage(bitmap,0,0); bitmap.close();
    const red = ctx.getImageData(0,2,64,1).data.filter((_,i) => i%4===0);
    return Math.max(...red)-Math.min(...red);
  },png.toString('base64'));
}
async function checkGlass(tab, page, portal, geometry) {
  const original = await page.evaluate(() => document.documentElement.dataset.theme || 'dark');
  for (const theme of [original==='light'?'dark':'light', original]) {
    await tab.evaluate(theme => {
      document.documentElement.dataset.theme = theme;
      document.querySelector('iframe.sframe.on').contentDocument.documentElement.dataset.theme = theme;
    },theme);
    await tab.waitForFunction(theme => document.querySelector('#ws-scenery-portal').dataset.theme===theme,theme);
    await geometry();
    await portal.evaluate(el => {
      const pattern = document.createElement('div');
      pattern.id = 'portal-stripes';
      pattern.style.cssText = 'position:absolute;inset:0;background:repeating-linear-gradient(90deg,black 0 8px,white 8px 16px)';
      el.querySelector('.gl-scenery-bg').append(pattern);
    });
    const wrap = page.locator('#bgal .gal-plus .gl-wrap');
    await wrap.evaluate(el => {el.style.visibility='hidden';});
    for (const kind of ['dock','bar']) {
      const plate = portal.locator('[data-plate="'+kind+'"]');
      const shell = await glassContrast(tab,plate);
      await plate.evaluate(el => {el.style.backdropFilter='none';});
      const raw = await glassContrast(tab,plate);
      await wrap.evaluate(el => {
        const filter = document.createElement('div');
        filter.id = 'frame-blur';
        filter.style.cssText = 'position:absolute;inset:0;backdrop-filter:blur(22px);pointer-events:none';
        el.parentNode.append(filter);
      });
      const frame = await glassContrast(tab,plate);
      await page.locator('#frame-blur').evaluate(el => el.remove());
      await plate.evaluate(el => el.style.removeProperty('backdrop-filter'));
      const report = JSON.stringify({theme,kind,raw,shell,frame});
      console.log('glass stripe contrast '+report);
      assert.ok(raw>25 && shell<raw/2,'shell plate visibly blurs stripes '+report);
    }
    await wrap.evaluate(el => el.style.removeProperty('visibility'));
    await portal.locator('#portal-stripes').evaluate(el => el.remove());
  }
}
async function checkPackStatus(tab) {
  const status = tab.locator('#frames + #ws-scenery-status.ws-scenery-overlay');
  assert.ok(await status.evaluate(el => el.firstElementChild===window.__pack.element &&
    el.firstElementChild.matches('.ws-sp-overlay[hidden]') && getComputedStyle(el).pointerEvents==='none'));
  await tab.evaluate(() => {
    const pack = window.__pack, identity = {id:'pasture',layer:'dev',rev:1};
    pack.track(identity);
    // Distinct lines at the overlay's issue cap, long enough to wrap, so the
    // list has to scroll.
    pack.event({type:'error',...identity,issues:Array.from({length:24},(_,i) =>
      ({file:'ground.glsl',line:i+1,message:'fixture '+'long wrapping diagnostic '.repeat(8)}))});
  });
  const hide = status.locator('.ws-sp-error-hide');
  await hide.waitFor();
  const list = status.locator('.ws-sp-error-list');
  assert.ok(await list.evaluate(el => el.clientHeight>0 && el.scrollHeight>el.clientHeight && el.scrollTop===0),
    'error list overflows and starts at the top');
  const area = await list.boundingBox();
  await tab.mouse.move(area.x+area.width/2,area.y+area.height/2);
  await tab.mouse.wheel(0,200);
  await tab.waitForFunction(() => window.__pack.element.querySelector('.ws-sp-error-list').scrollTop>0);
  const box = await hide.boundingBox(), point = {x:box.x+box.width/2,y:box.y+box.height/2};
  await hide.click();
  await status.waitFor({state:'hidden'});
  assert.equal(await tab.evaluate(() => window.__pack.state().errorVisible),false);
  assert.ok(await tab.evaluate(({x,y}) => document.elementFromPoint(x,y).matches('iframe.sframe.on'),point),
    'empty status gives the same point back to the session frame');
  await tab.evaluate(() => window.__pack.event({type:'quarantine',reason:'slow-frames'}));
  await status.locator('.ws-sp-banner-reload').click();
  assert.equal(await tab.evaluate(() => window.__reloads),1,'Reload reaches the manager callback');
  await tab.evaluate(() => window.__pack.clear());
  await status.waitFor({state:'hidden'});
}
async function shellRun(browser, render) {
  const context = await browser.newContext({viewport:{width:1600,height:1000}, reducedMotion:'no-preference'});
  try {
    await context.addInitScript(probe, render);
    // Hold only module delivery: destination content must paint with its static
    // background before asynchronous renderer initialization can begin.
    let release, requested;
    const requestedModule = new Promise(resolve => {requested = resolve;});
    const moduleGate = new Promise(resolve => {release = resolve;});
    await context.route(/gallery-scenery-.*\.mjs/, async route => {requested(); await moduleGate; await route.continue();});
    const tab = await context.newPage(), errors = [], documents = [];
    applyDefaultTimeouts(tab);
    tab.on('pageerror', e => {errors.push(e.message); console.log('pageerror',e.message,e.stack);});
    tab.on('framenavigated', f => {if (f !== tab.mainFrame() && /\/s\/(?:livesession|livepeer|boardsession)/.test(f.url())) documents.push(f.url());});
    await tab.goto(base+'/s/livesession');
    await tab.locator('iframe.sframe.on').waitFor();
    let page = await frameOf(tab);
    await showLauncher(page); await requestedModule; await paint(tab);
    await fallback(page);
    assert.equal(await tab.evaluate(() => window.__sc.contexts),0,'cold fallback paints before WebGL acquisition');
    assert.equal(await tab.evaluate(() => window.__sc.transfers),0,'cold fallback paints before the worker transfer');
    assert.ok((await page.locator('#bgal .gal-plus').screenshot()).length>1000,'painted static launcher while module is pending');
    // Capture only the gallery's real overlay, before the module can mount it.
    await tab.evaluate(() => {
      const api = window.WsShaderPackOverlay, create = api.create;
      api.create = options => {
        if (options.className) return create(options);
        api.create = create;
        window.__reloads = 0;
        return window.__pack = create({...options, reload() { options.reload(); window.__reloads++; }});
      };
    });
    release(); await live(tab);
    const cold = await diag(tab), timing = await tab.evaluate(() => window.__sc);
    assert.equal(cold.contextCreations,1); assert.equal(cold.mountCount,1);
    await rendererMode(tab, render, 'cold mount');
    if (render === 'worker') assert.ok((await workerRaf(tab)).includes(1),'worker activity lease reports its live render loop');
    assert.ok(timing.paintAt>0 && timing.paintAt<timing.contextAt,'first contentful paint precedes cold mount');
    assert.ok(timing.fallback.width>0 && !timing.fallback.portal && timing.fallback.background!=='rgba(0, 0, 0, 0)');
    assert.ok(cold.initStats.stages.length>5); assert.ok(cold.initStats.taskCount>5);
    assert.ok(Number.isFinite(cold.initStats.maxTaskMs) && cold.initStats.maxTaskMs>0);
    if (cold.initStats.parallelCompile) assert.ok(cold.initStats.maxTaskMs<=50,JSON.stringify(cold.initStats));
    const crumbs = await tab.evaluate(() => WsJank.getCrumbs().filter(c => c.kind==='scenery'));
    assert.ok(crumbs.length>1,'WsJank contains named cold-mount stages');
    console.log('cold initStats '+JSON.stringify({parallelCompile:cold.initStats.parallelCompile,maxTaskMs:cold.initStats.maxTaskMs,taskCount:cold.initStats.taskCount,slowest:cold.initStats.stages.toSorted((a,b)=>b.ms-a.ms).slice(0,5)}));
    console.log('ok - destination first paint and fallback precede asynchronous mount ('+render+'); jank stages='+crumbs.length);

    const portal = tab.locator('#ws-scenery-portal'), canvas = portal.locator('canvas');
    const node = await canvas.elementHandle();
    const launcher = () => page.locator('#bgal .gal-plus');
    async function geometry() {
      const owner = (await diag(tab)).activeSlot === 'conv-plus' ? '#conv-plus' : '#bgal .gal-plus';
      // Frame writes and the ensuing presentation cross a message boundary.
      await tab.waitForFunction(owner => {
        const frame = document.querySelector('iframe.sframe.on');
        const host = frame.contentDocument.querySelector(owner+'[data-scenery-portal]');
        const portal = document.querySelector('#ws-scenery-portal:not([hidden])');
        if (!host || !portal) return false;
        const offset = frame.getBoundingClientRect();
        return [['.ws-scenery-surface',host], ['[data-plate="dock"]',host.querySelector('.gl-dock')],
          ['[data-plate="bar"]',host.querySelector('.gl-scenery-bar')]].every(([selector, control]) => {
          const a = portal.querySelector(selector).getBoundingClientRect(), b = control.getBoundingClientRect();
          return a.width>0 && a.height>0 && Math.abs(a.x-b.x-offset.x)<1 && Math.abs(a.y-b.y-offset.y)<1 &&
            Math.abs(a.width-b.width)<1 && Math.abs(a.height-b.height)<1;
        });
      },owner);
      const launcher = await page.locator(owner).boundingBox(), bounds = await portal.boundingBox();
      assert.ok(bounds.width>0 && bounds.height>0);
      assert.ok(bounds.x>=launcher.x-1 && bounds.y>=launcher.y-1 &&
        bounds.x+bounds.width<=launcher.x+launcher.width+1 && bounds.y+bounds.height<=launcher.y+launcher.height+1,
        'portal clips to live launcher: '+JSON.stringify({bounds,launcher}));
      const surface = await portal.locator('.ws-scenery-surface').boundingBox();
      for (const axis of ['x','y','width','height']) assert.ok(Math.abs(surface[axis]-launcher[axis])<1,'surface '+axis+' aligns '+JSON.stringify({surface,launcher,bounds}));
      assert.equal(await portal.evaluate(el => getComputedStyle(el).overflow),'hidden');
      assert.ok(await portal.evaluate(el => el.inert && el.getAttribute('aria-hidden')==='true' &&
        el.previousElementSibling.matches('.stage-well-bg') && el.nextElementSibling.id==='frames' &&
        getComputedStyle(el).zIndex==='0' && getComputedStyle(el).pointerEvents==='none' &&
        !el.querySelector('button,input,[tabindex]')), 'inert portal between stage backdrop and frames');
      assert.equal(await portal.locator('.ws-scenery-plate').count(),2);
      for (const kind of ['dock','bar']) assert.ok(await portal.locator('[data-plate="'+kind+'"]').evaluate(el =>
        el.inert && el.getAttribute('aria-hidden')==='true' && getComputedStyle(el).pointerEvents==='none' &&
        el.parentElement.contains(document.querySelector('#ws-scenery-portal canvas')) &&
        getComputedStyle(el).backdropFilter.includes('blur')), kind+' glass shares canvas document');
      assert.ok(await page.locator(owner).evaluate(host => {
        const transparent = el => {
          const style = getComputedStyle(el);
          return style.backgroundColor==='rgba(0, 0, 0, 0)' && style.backgroundImage==='none';
        };
        return [document.documentElement, document.body, host.parentElement, host].every(transparent) &&
          ['.gl-dock','.gl-scenery-bar'].every(selector => {
            const control = host.querySelector(selector), style = getComputedStyle(control);
            return transparent(control) && style.backdropFilter==='none' && style.pointerEvents==='auto';
          });
      }), 'frame, viewport and native controls expose the shell glass');
    }
    await page.waitForFunction(() => document.getAnimations().every(a => a.playState !== 'running' || a.effect.getTiming().iterations === Infinity));
    await paint(tab); await geometry();
    await tab.setViewportSize({width:1400,height:850}); await live(tab); await paint(tab); await geometry();
    await tab.setViewportSize({width:1600,height:1000}); await live(tab);
    await checkGlass(tab,page,portal,geometry);
    await checkPackStatus(tab);
    const seed = await canvas.getAttribute('data-scenery-seed');
    await launcher().locator('.gl-scenery-reseed').click();
    await tab.waitForFunction(seed => document.querySelector('.gl-scenery-canvas').dataset.scenerySeed!==seed,seed);

    for (let i=0;i<3;i++) {
      await launcher().locator('.gl-scenery-toggle').click(); await portal.waitFor({state:'hidden'});
      await quiet(tab,'OFF cycle '+i,render);
      await page.locator('#bgal .gl-scenery-toggle').click(); await live(tab);
    }
    await page.locator('#bgal .gal-dot.main').click(); await portal.waitFor({state:'hidden'});
    await quiet(tab,'away from gallery',render);
    await showLauncher(page); await live(tab);
    await tab.evaluate(() => {
      Object.defineProperty(document,'hidden',{configurable:true,value:true});
      document.dispatchEvent(new Event('visibilitychange'));
    });
    assert.equal((await diag(tab)).active,false); await quiet(tab,'document hidden',render);
    await tab.evaluate(() => {
      Object.defineProperty(document,'hidden',{configurable:true,value:false});
      document.dispatchEvent(new Event('visibilitychange'));
    }); await live(tab);
    await tab.evaluate(() => WsSceneryManager.beginSwap()); await portal.waitFor({state:'hidden'});
    await quiet(tab,'swap hold',render);
    await tab.evaluate(() => {
      const s=WsShellState().on;
      s.el.contentWindow.postMessage({wsShell:'sync'},location.origin);
    }); await live(tab);

    async function playingUnder(layer) {
      await layer.waitFor();
      // Let both documents process the mutation before taking the live baseline.
      await paint(tab); await live(tab);
      assert.ok(await layer.isVisible(),'overlay remains open while scenery advances');
      assert.ok(await portal.isVisible() && await canvas.isVisible());
      const state = await diag(tab);
      assert.ok(state.active && state.portalVisible && !state.portalYielded);
      assert.ok(await launcher().evaluate(el => el.matches('[data-scenery-portal]:not([data-scenery-paused])')));
    }
    async function pausedUnder(layer, label, frameDim) {
      await layer.waitFor();
      await tab.waitForFunction(dim => {
        const state = WsSceneryManager.getDiagnostics();
        const stats = document.querySelector('#ws-scenery-portal canvas')?.__wsSceneryStats;
        return document.documentElement.hasAttribute('data-fdim')===dim && state.portalYielded &&
          state.portalVisible && !state.active && stats?.fpsMode===0;
      },frameDim);
      await page.locator('#bgal .gal-plus[data-scenery-portal][data-scenery-paused]').waitFor();
      await geometry();
      await quiet(tab,label,render);
      assert.ok(await layer.isVisible() && await portal.isVisible() && await canvas.isVisible(),label);
      assert.ok((await diag(tab)).portalYielded,label+' pause held');
    }
    async function resumed() {
      await tab.locator('html:not([data-fdim])').waitFor({state:'attached'});
      await page.locator('#bgal .gal-plus[data-scenery-portal]:not([data-scenery-paused])').waitFor();
      await live(tab);
    }
    const usage = tab.locator('.rpop.usage-pop');
    await tab.locator('#shell-bottom .usage-toggle').click();
    await playingUnder(usage);
    await usage.locator('.usage-close').click();
    await usage.waitFor({state:'hidden'});

    // At four-column width the scratchpad opener and the launcher are both
    // reachable. Move the real menu over the scenery to exercise the bridge.
    await tab.setViewportSize({width:2560,height:1000});
    await page.locator('html[data-gal="col"]').waitFor({state:'attached'});
    await page.evaluate(() => { WsCards.open('scratchpad',{title:'Portal menu fixture',text:''}); });
    await showLauncher(page); await live(tab);
    const overlap = el => {
      const r = document.querySelector('#bgal .gal-plus').getBoundingClientRect();
      Object.assign(el.style,{position:'fixed',left:r.left+20+'px',top:r.top+20+'px',right:'auto',bottom:'auto'});
    };
    const menu = page.locator('.lmenu.gal-card-menu');
    await page.locator('.bcard[data-kind="scratchpad"] .bc-menu').click();
    await menu.evaluate(overlap);
    await tab.locator('html[data-fpopover]').waitFor({state:'attached'});
    await playingUnder(menu); await geometry();
    await tab.keyboard.press('Escape');
    await menu.waitFor({state:'hidden'});
    await tab.locator('html:not([data-fpopover])').waitFor({state:'attached'});

    function addLayer(kind) {
      const el = document.createElement(kind==='scrim'?'div':'dialog');
      el.id='portal-overlay-fixture';
      if (kind==='scrim') el.className='bc-scrim';
      el.style.cssText='position:fixed;inset:20%;width:55vw;height:55vh;background:rgba(0,0,0,.5);z-index:9999';
      document.body.append(el);
      if (kind!=='scrim') el.showModal();
    }
    const dialog = tab.locator('#portal-overlay-fixture');
    await tab.evaluate(addLayer,'dialog');
    await pausedUnder(dialog,'shell dialog',false);
    const still = await canvas.evaluate(el => el.__wsSceneryStats);
    await tab.setViewportSize({width:2560,height:900});
    await tab.waitForFunction(before => {
      const el = document.querySelector('#ws-scenery-portal:not([hidden]) canvas');
      const stats = el?.__wsSceneryStats;
      return stats && stats.frames>before.frames && stats.height!==before.height &&
        Math.abs(stats.height-el.getBoundingClientRect().height)<1;
    },still);
    await pausedUnder(dialog,'resized shell dialog',false);
    const resized = await canvas.evaluate(el => el.__wsSceneryStats);
    assert.equal(resized.frames,still.frames+1,'one paused still at the new size');
    assert.equal(resized.seed,still.seed,'resize retains the painted scene');
    await dialog.evaluate(el => el.remove()); await resumed();
    await tab.setViewportSize({width:1600,height:1000});
    await page.locator('html[data-gal="narrow"]').waitFor({state:'attached'});
    await showLauncher(page); await live(tab); await geometry();

    for (const kind of ['dialog','scrim']) {
      const layer = page.locator('#portal-overlay-fixture');
      await page.evaluate(addLayer,kind);
      await pausedUnder(layer,'frame '+kind,true);
      await layer.evaluate(el => el.remove());
      await resumed();
    }
    await page.evaluate(() => { WsToast.show('portal overlap fixture',{sticky:true,dismiss:'close'}); });
    await page.locator('#wstoasts').evaluate(overlap);
    const toast = page.locator('#wstoasts .wstoast').filter({hasText:'portal overlap fixture'});
    await playingUnder(toast);
    await toast.locator('.wst-x').click();
    await toast.waitFor({state:'hidden'});
    await live(tab);

    // Synthetic loss events reach only a main-thread context's canvas listeners;
    // a transferred canvas's context lives in the worker.
    if (render === 'main') {
      await canvas.evaluate(el => el.dispatchEvent(new Event('webglcontextlost',{cancelable:true})));
      await portal.waitFor({state:'hidden'}); await paint(tab);
      assert.equal(await page.evaluate(key => localStorage.getItem(key),key),'1');
      assert.equal((await diag(tab)).failed,false,'genuine loss does not invoke fallback failure');
      assert.equal((await diag(tab)).contextLost,true);
      await fallback(page); await quiet(tab,'context lost',render);
      await canvas.evaluate(el => el.dispatchEvent(new Event('webglcontextrestored')));
      await live(tab);
      assert.equal((await diag(tab)).contextLost,false);
    }

    // A held real fragment response makes swap suspension observable.
    await page.evaluate(() => {window.__documentIdentity='warm-document';});
    let releaseFragment, fragmentSeen;
    const fragmentGate = new Promise(r => {releaseFragment=r;});
    const gotFragment = new Promise(r => {fragmentSeen=r;});
    await context.route(/\/s\/livepeer\/fragment/, async route => {fragmentSeen(); await fragmentGate; await route.continue();});
    const navigate = id => tab.evaluate(id => {
      const a=document.createElement('a'); a.href='/s/'+id; document.body.append(a); a.click(); a.remove();
    },id);
    await tab.waitForFunction(() => WsShellState().on.ready && WsShellState().on.el.contentWindow.wsCanSwapSession());
    await navigate('livepeer'); await gotFragment;
    await portal.waitFor({state:'hidden'}); await quiet(tab,'pending session swap',render);
    releaseFragment();
    await page.waitForFunction(() => document.documentElement.dataset.rid==='livepeer');
    await showLauncher(page); await live(tab);
    assert.equal(await page.evaluate(() => window.__documentIdentity),'warm-document','A to B is a warm document swap');
    await navigate('livesession');
    await page.waitForFunction(() => document.documentElement.dataset.rid==='livesession');
    await showLauncher(page); await live(tab);
    assert.equal(await page.evaluate(() => window.__documentIdentity),'warm-document','B to A is warm');
    assert.equal(await page.evaluate(() => window.__sc.contexts),0,'warm session documents never acquire Scenery WebGL');
    assert.equal(await page.evaluate(() => window.__sc.transfers),0,'warm session documents never transfer a Scenery canvas');
    // Force the existing full iframe navigation fallback through a 409 response.
    await context.route(/\/s\/boardsession\/fragment/, route => route.fulfill({status:409,json:{error:'frameKind'}}));
    await navigate('boardsession');
    await tab.waitForFunction(() => {
      const f=document.querySelector('iframe.sframe.on');
      return f?.contentDocument?.documentElement?.dataset.rid==='boardsession' && f.contentDocument.readyState==='complete';
    });
    page=await frameOf(tab); await showLauncher(page); await live(tab);
    assert.equal(await page.evaluate(() => window.__documentIdentity),undefined,'fallback created a fresh frame document');
    assert.equal(await page.evaluate(() => window.__sc.contexts),0);
    assert.equal(await page.evaluate(() => window.__sc.transfers),0);
    assert.ok(documents.length>=2,'frame navigation fallback was observed');
    assert.equal(await canvas.evaluate((el,old) => el===old,node),true,'shell retains exact canvas through iframe navigation');
    await rendererMode(tab, render, 'warm A/B/A and 409 navigation');
    assert.equal((await diag(tab)).contextCreations,1);
    assert.equal((await diag(tab)).mountCount,1);
    console.log('ok - warm A/B/A and 409 iframe navigation reuse one shell context, zero frame contexts ('+render+')');

    // Use the new document's native controls after the 409 navigation.
    const controls = launcher();
    const focused = el => el===document.activeElement;
    const requests=[];
    tab.on('request',r => requests.push(new URL(r.url()).pathname));
    await context.route(/\/s\/boardsession\/terminals$/,route => route.fulfill({status:500,json:{error:'portal launcher failure'}}));
    await page.locator('#wstoasts .wstoast').evaluateAll(nodes => nodes.forEach(el => el.remove()));
    const failed = tab.waitForResponse(r => new URL(r.url()).pathname==='/s/boardsession/terminals' && r.status()===500);
    await controls.locator('[data-tool="term"]').click();
    await failed;
    const failure = page.locator('#wstoasts .wstoast').first();
    await playingUnder(failure);
    assert.ok(await failure.textContent(),'launcher failure produces a visible session toast');
    assert.ok(requests.includes('/s/boardsession/terminals'),'terminal action reaches active session');
    assert.ok(!requests.includes('/s/livesession/terminals'),'no stale session action');
    await page.locator('#wstoasts').evaluate(el => el.replaceChildren()); await live(tab);
    await controls.locator('[data-tool="web"]').click();
    const web=controls.locator('.gl-form:not(.gl-files-form) .gl-in');
    assert.ok(await web.evaluate(focused),'Web opens with input focus');
    await web.fill('example.invalid');
    await geometry();
    await tab.keyboard.press('Escape');
    await page.waitForFunction(() => document.querySelector('#bgal .gl-form:not(.gl-files-form)').hidden);
    assert.ok(await controls.locator('[data-tool="web"]').evaluate(focused),'Escape restores Web focus');
    await controls.locator('[data-tool="web"]').click();
    await web.fill(base+'/s/boardsession'); await web.press('Enter');
    await page.waitForFunction(() => window.WsCards.list('web').length>0);
    // Web launch navigates away; return to + before the Files inline form.
    await showLauncher(page); await live(tab);
    const globalTarget=controls.locator('.gl-target-btn[data-target="global"]');
    await globalTarget.click();
    assert.equal(await globalTarget.getAttribute('aria-checked'),'true');
    await tab.keyboard.press('ArrowLeft');
    assert.ok(await controls.locator('.gl-target-btn[data-target="session"]').evaluate(focused));
    await tab.keyboard.press('ArrowRight');
    assert.ok(await globalTarget.evaluate(focused));
    assert.equal(await globalTarget.getAttribute('aria-checked'),'true');
    await controls.locator('[data-tool="files"]').click();
    const files=controls.locator('.gl-files-form .gl-in');
    await files.waitFor();
    assert.ok(await files.evaluate(focused),'Files opens with input focus');
    await files.fill('/portal-missing-fixture'); await tab.keyboard.press('Escape');
    await page.waitForFunction(() => document.querySelector('#bgal .gl-files-form').hidden);
    assert.ok(await controls.locator('[data-tool="files"]').evaluate(focused),'Escape restores Files focus');
    await controls.locator('[data-tool="files"]').click(); await files.fill('/portal-missing-fixture');
    const filesPost=tab.waitForResponse(r => r.request().method()==='POST' && new URL(r.url()).pathname==='/api/gallery/global-panels');
    await controls.locator('.gl-files-form .gl-go').click();
    const filesPayload=(await filesPost).request().postDataJSON();
    assert.equal(filesPayload.kind,'explorer');
    assert.equal(filesPayload.data.root,'/portal-missing-fixture','Files form forwards its value through the active session');
    await page.waitForFunction(() => !document.querySelector('#bgal .gl-files-form .gl-go')?.disabled);
    await page.locator('#wstoasts').evaluate(el => el.replaceChildren()); await showLauncher(page); await live(tab);
    await rendererMode(tab, render, 'frame controls');
    console.log('ok - portal geometry, glass, reseed, toggle, active-session cards, Web/Files inline controls ('+render+')');

    // The frame persists the ground id and the shell mounts a fresh canvas.
    const before = await diag(tab), oldCanvas = await canvas.elementHandle();
    await controls.locator('.gl-scenery-pick').click();
    await controls.locator('.gl-scenery-menu:not([hidden]) [data-ground="thaw"]').click();
    await tab.waitForFunction(n => WsSceneryManager.getDiagnostics().mountCount === n+1, before.mountCount); await live(tab);
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.gallery.sceneryGround.v1')),'thaw');
    assert.equal(await page.locator('#bgal [data-ground][aria-checked="true"]').getAttribute('data-ground'),'thaw');
    assert.equal(await controls.locator('.gl-scenery-menu').isHidden(),true,'choosing closes the frame menu');
    assert.equal(await canvas.evaluate((el,old) => el===old,oldCanvas),false,'a ground change remounts on a fresh canvas');
    const sc = await tab.evaluate(() => window.__sc);
    if (render === 'main') assert.equal(sc.contexts,2); else {assert.equal(sc.transfers,2); assert.equal(sc.contexts,0);}
    await controls.locator('.gl-scenery-pick').click();
    await page.waitForFunction(() => document.querySelector('#bgal .gl-scenery-pick').getAttribute('aria-expanded')==='true');
    await controls.locator('.gl-scenery-menu:not([hidden]) [data-ground="thaw"]').click();
    await page.waitForFunction(() => document.querySelector('#bgal .gl-scenery-menu').hidden);
    assert.equal((await diag(tab)).mountCount,before.mountCount+1,'re-choosing the mounted ground keeps the renderer');
    // Escape and selection return focus. A press in shell chrome also closes the menu.
    const picker = controls.locator('.gl-scenery-pick'), choices = controls.locator('.gl-scenery-menu');
    assert.ok(await picker.evaluate(focused));
    await tab.keyboard.press('Enter');
    await choices.waitFor();
    assert.ok(await choices.locator('[data-ground="thaw"]').evaluate(focused));
    await tab.keyboard.press('Escape');
    await choices.waitFor({state:'hidden'});
    assert.ok(await picker.evaluate(focused));
    await picker.click();
    await playingUnder(choices);
    assert.equal(await picker.getAttribute('aria-expanded'),'true');
    await tab.locator('#shell-bottom .usage-toggle').click();
    await usage.waitFor();
    await choices.waitFor({state:'hidden'});
    assert.equal(await picker.getAttribute('aria-expanded'),'false');
    await usage.locator('.usage-close').click();
    await usage.waitFor({state:'hidden'});
    console.log('ok - portal ground picker persists the chosen ground and remounts once ('+render+')');

    // The frame sends the localized gallery weather to the shell.
    const badge = await controls.locator('.gl-scenery-city').boundingBox(), dockBox = await controls.locator('.gl-dock').boundingBox();
    assert.ok(Math.abs(badge.x-dockBox.x) < 1 && badge.y+badge.height <= dockBox.y, 'badge above the dock left: '+JSON.stringify({badge,dockBox}));
    await tab.evaluate(() => { window.__wx = []; addEventListener('message', e => { const d = e.data; if (d && d.wsShell === 'scenery' && d.op === 'weather') window.__wx.push(d.payload && d.payload.weather); }); });
    const place = controls.locator('.gl-scenery-place'), cities = controls.locator('.gl-scenery-citymenu');
    await place.click();
    await playingUnder(cities);
    assert.equal(await place.getAttribute('aria-expanded'),'true');
    assert.ok(await cities.locator('[data-city="here"]').evaluate(focused));
    await tab.keyboard.press('Escape');
    await cities.waitFor({state:'hidden'});
    assert.ok(await place.evaluate(focused));
    await tab.keyboard.press('Enter');
    await cities.locator('[data-city="reykjavik"]').click();
    await tab.waitForFunction(() => window.__wx.some(w => w && w.weather==='clear' && w.utcOffsetMin===0 && w.sunriseHour<w.sunsetHour));
    await place.click();
    await cities.locator('[data-weather="snow"]').click();
    await tab.waitForFunction(() => window.__wx.some(w => w && w.weather==='snow' && w.utcOffsetMin===0));
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.gallery.sceneryCity.v1')),'reykjavik');
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.gallery.sceneryWeather.v1')),'snow');
    assert.equal(await page.locator('#bgal [data-weather][aria-checked="true"]').getAttribute('data-weather'),'snow');
    await page.waitForFunction(() => document.querySelector('#bgal .gl-scenery-citymenu').hidden);
    // The season section is the third group; an explicit season beats snow weather's winter anchor.
    await place.click();
    await cities.locator('[data-season="summer"]').waitFor();
    assert.equal(await controls.locator('.gl-scenery-citymenu:not([hidden]) > .gl-scenery-group').count(),3,'city, weather and season groups');
    await cities.locator('[data-season="summer"]').click();
    await tab.waitForFunction(() => window.__wx.some(w => w && w.weather==='snow' && w.season==='summer' && w.utcOffsetMin===0));
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.gallery.scenerySeason.v1')),'summer');
    assert.equal(await page.locator('#bgal [data-season][aria-checked="true"]').getAttribute('data-season'),'summer');
    await page.waitForFunction(() => document.querySelector('#bgal .gl-scenery-citymenu').hidden);
    // Season only on the current location keeps the live weather instead of forcing clear.
    await place.click(); await cities.locator('[data-city="here"]').click();
    await place.click(); await cities.locator('[data-weather="auto"]').click();
    await tab.waitForFunction(() => { const w = window.__wx.at(-1); return !!w && w.season==='summer' && w.weather!=='clear' && w.weather!=='snow'; });
    await place.click(); await cities.locator('[data-season="auto"]').click();
    await page.waitForFunction(() => localStorage.getItem('ws.gallery.scenerySeason.v1')==='auto' && document.querySelector('#bgal .gl-scenery-citymenu').hidden);
    assert.equal((await diag(tab)).mountCount,before.mountCount+1,'a city, weather or season choice never remounts');
    console.log('ok - frame city badge applies city, weather and season and sends localized gallery weather ('+render+')');
    assert.deepEqual(errors,[]);
  } finally {await context.close();}
}
async function standaloneRun(browser, render) {
  // The Go fixture renders a genuine Frame:false session at this origin.
  // With no parent shell, the launcher uses its local persistent manager.
  const localContext=await browser.newContext({viewport:{width:1600,height:1000},reducedMotion:'no-preference'});
  try {
    await localContext.addInitScript(probe, render);
    const local=await localContext.newPage(); applyDefaultTimeouts(local);
    await local.goto(standaloneBase+'/s/livesession');
    assert.equal(await local.locator('html[data-frame], html[data-shell]').count(),0);
    await showLauncher(local);
    await local.waitForFunction(() => (+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames || 0) >= 3);
    assert.equal(await local.locator('#ws-scenery-portal').count(),0);
    const localCanvas=await local.locator('#bgal .gal-plus canvas').elementHandle();
    await rendererMode(local, render, 'standalone');
    for(let i=0;i<2;i++) {
      await local.locator('#bgal .gl-scenery-toggle').click(); await paint(local);
      await quiet(local,'standalone OFF '+i,render);
      await local.locator('#bgal .gl-scenery-toggle').click();
      await local.waitForFunction(() => !document.querySelector('#bgal .gl-scenery-bg').hidden);
    }
    assert.equal(await local.locator('#bgal .gal-plus canvas').evaluate((el,old)=>el===old,localCanvas),true);
    await rendererMode(local, render, 'standalone OFF/ON');
    const pick=local.locator('#bgal .gl-scenery-pick'), menu=local.locator('#bgal .gl-scenery-menu');
    await pick.focus(); await local.keyboard.press('Enter');
    await menu.waitFor(); assert.equal(await pick.getAttribute('aria-expanded'),'true');
    assert.equal(await local.evaluate(() => document.activeElement.dataset.ground),'pasture','opening focuses the checked ground');
    await local.keyboard.press('Escape'); await menu.waitFor({state:'hidden'});
    assert.equal(await local.evaluate(() => document.activeElement.classList.contains('gl-scenery-pick')),true,'Escape returns focus');
    await pick.click(); await local.locator('#bgal .gl-dock').click({position:{x:4,y:12}});
    await menu.waitFor({state:'hidden'});
    await pick.click(); await local.locator('#bgal [data-ground="thaw"]').click(); await menu.waitFor({state:'hidden'});
    await local.waitForFunction(old => {
      const c=document.querySelector('#bgal .gal-plus canvas');
      return c && c!==old && (+c.__wsSceneryStats?.frames || 0) >= 3;
    }, localCanvas);
    await local.locator('#bgal .gl-scenery-place').click(); await local.locator('#bgal [data-city="tokyo"]').click();
    await local.locator('#bgal .gl-scenery-citymenu').waitFor({state:'hidden'});
    await local.locator('#bgal .gl-scenery-place').click(); await local.locator('#bgal [data-season="autumn"]').click();
    await local.locator('#bgal .gl-scenery-citymenu').waitFor({state:'hidden'});
    await local.reload(); await showLauncher(local);
    assert.equal(await local.locator('#bgal [data-ground][aria-checked="true"]').getAttribute('data-ground'),'thaw','the choice survives a reload');
    assert.equal(await local.locator('#bgal [data-city][aria-checked="true"]').getAttribute('data-city'),'tokyo','the city survives a reload');
    assert.equal(await local.locator('#bgal [data-season][aria-checked="true"]').getAttribute('data-season'),'autumn','the season survives a reload');
    await local.waitForFunction(() => (+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames || 0) >= 3);
    console.log('ok - standalone ground picker: keyboard, outside close, remount and reload persistence ('+render+')');
    console.log('ok - standalone local renderer retains one context across OFF/ON and is frame-free OFF ('+render+')');
  } finally {await localContext.close();}
}
(async () => {
  const browser = await chromium.launch({headless:true, args:['--enable-unsafe-swiftshader']});
  try {
    if (process.env.SCENERY_TRACE === '1') await require('./scenery-trace.browser.cjs')(browser,base,probe,rendererMode);
    for (const render of ['worker','main']) {
      await shellRun(browser, render);
      await standaloneRun(browser, render);
    }
  } finally {await browser.close();}
})().catch(e => {console.error(e);process.exitCode=1;});
