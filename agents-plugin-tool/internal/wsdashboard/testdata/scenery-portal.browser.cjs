// Real WebGL acceptance for the persistent shell portal. Counters are installed
// in every document before scripts run; only Scenery's bound rAF is counted.
const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, standaloneBase] = process.argv.slice(2);
const key = 'ws.gallery.scenery.v1';
const probe = () => {
  window.__sc = {contexts:0, ticks:0, draws:0, contextAt:0, paintAt:0, fallback:null};
  const seen = new WeakSet(), get = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(type, ...args) {
    const gl = get.call(this, type, ...args);
    if (type === 'webgl2' && this.classList.contains('gl-scenery-canvas') && gl && !seen.has(gl)) {
      seen.add(gl); window.__sc.contexts++; window.__sc.contextAt = performance.now();
      const frame = document.querySelector('iframe.sframe.on');
      const launcher = (frame?.contentDocument || document).querySelector('.gal-plus[data-active]');
      window.__sc.fallback = launcher && {background:getComputedStyle(launcher).backgroundColor,
        width:launcher.getBoundingClientRect().width, portal:launcher.hasAttribute('data-scenery-portal')};
      for (const method of ['drawArrays','drawElements','drawArraysInstanced','drawElementsInstanced']) {
        const original = gl[method].bind(gl);
        gl[method] = (...values) => {window.__sc.draws++; return original(...values);};
      }
    }
    return gl;
  };
  const raf = window.requestAnimationFrame.bind(window);
  window.__nativeRaf = raf;
  window.requestAnimationFrame = cb => {
    const scenery = /gallery-scenery[^/]*\.mjs/.test(new Error().stack || '');
    return raf(t => {if (scenery) window.__sc.ticks++; cb(t);});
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
  await tab.evaluate(() => new Promise(resolve => window.__nativeRaf(() => window.__nativeRaf(() => setTimeout(resolve,0)))));
}
// Caller first establishes the suspended state. The 250ms observation covers
// several 30Hz scheduling opportunities without introducing any test rAF.
async function quiet(tab, label) {
  const counts = () => tab.evaluate(() => ({ticks:window.__sc.ticks, draws:window.__sc.draws}));
  const before = await counts();
  await tab.evaluate(() => new Promise(resolve => setTimeout(resolve,250)));
  assert.deepEqual(await counts(), before, label+': zero Scenery callbacks and GPU submissions');
  console.log('ok - '+label+' ticks=0 draws=0');
}
async function live(tab) {
  await tab.waitForFunction(() => window.WsSceneryManager?.getDiagnostics().active);
  const n = await frames(tab);
  await tab.waitForFunction(n => (+document.querySelector('.gl-scenery-canvas')?.__wsSceneryStats?.frames || 0) > n, n);
}
async function showLauncher(page) {
  await page.waitForFunction(() => !!window.WsCards?.gallery?.());
  await page.waitForFunction(() => !!document.querySelector('#bgal .gal-dot.empty'));
  await page.locator('#bgal .gal-dot.empty').evaluate(el => el.click());
  await page.waitForFunction(() => document.querySelector('#bgal .gal-plus').hasAttribute('data-active'));
}
async function fallback(page, selector='#bgal .gal-plus') {
  assert.ok(await page.locator(selector).evaluate(el => {
    const s = getComputedStyle(el), dock = el.querySelector('.gl-dock');
    return !el.hasAttribute('data-scenery-portal') && s.backgroundColor !== 'rgba(0, 0, 0, 0)' &&
      getComputedStyle(dock).visibility === 'visible' && el.getBoundingClientRect().width > 0;
  }), selector+': static background and glass dock remain in the session');
}
(async () => {
  const browser = await chromium.launch({headless:true, args:['--enable-unsafe-swiftshader']});
  try {
    const context = await browser.newContext({viewport:{width:1600,height:1000}, reducedMotion:'no-preference'});
    await context.addInitScript(probe);
    // Hold only module delivery: destination content must paint with its static
    // background before asynchronous renderer initialization can begin.
    let release, requested;
    const requestedModule = new Promise(resolve => {requested = resolve;});
    const moduleGate = new Promise(resolve => {release = resolve;});
    await context.route(/gallery-scenery-.*\.mjs/, async route => {requested(); await moduleGate; await route.continue();});
    const tab = await context.newPage(), errors = [], documents = [];
    tab.setDefaultTimeout(15000);
    tab.on('pageerror', e => {errors.push(e.message); console.log('pageerror',e.message,e.stack);});
    tab.on('framenavigated', f => {if (f !== tab.mainFrame() && /\/s\/(?:livesession|livepeer|boardsession)/.test(f.url())) documents.push(f.url());});
    await tab.goto(base+'/s/livesession');
    await tab.locator('iframe.sframe.on').waitFor();
    let page = await frameOf(tab);
    await showLauncher(page); await requestedModule; await paint(tab);
    await fallback(page);
    assert.equal(await tab.evaluate(() => window.__sc.contexts),0,'cold fallback paints before WebGL acquisition');
    assert.ok((await page.locator('#bgal .gal-plus').screenshot()).length>1000,'painted static launcher while module is pending');
    release(); await live(tab);
    const cold = await diag(tab), timing = await tab.evaluate(() => window.__sc);
    assert.equal(cold.contextCreations,1); assert.equal(cold.mountCount,1);
    assert.ok(timing.ticks>0 && timing.draws>0,'active Scenery produces instrumented callbacks and GPU draws');
    assert.ok(timing.paintAt>0 && timing.paintAt<timing.contextAt,'first contentful paint precedes cold mount');
    assert.ok(timing.fallback.width>0 && !timing.fallback.portal && timing.fallback.background!=='rgba(0, 0, 0, 0)');
    assert.ok(cold.initStats.stages.length>5); assert.ok(cold.initStats.taskCount>5);
    assert.ok(Number.isFinite(cold.initStats.maxTaskMs) && cold.initStats.maxTaskMs>0);
    if (cold.initStats.parallelCompile) assert.ok(cold.initStats.maxTaskMs<=50,JSON.stringify(cold.initStats));
    const crumbs = await tab.evaluate(() => WsJank.getCrumbs().filter(c => c.kind==='scenery'));
    assert.ok(crumbs.length>1,'WsJank contains named cold-mount stages');
    console.log('cold initStats '+JSON.stringify({parallelCompile:cold.initStats.parallelCompile,maxTaskMs:cold.initStats.maxTaskMs,taskCount:cold.initStats.taskCount,slowest:cold.initStats.stages.toSorted((a,b)=>b.ms-a.ms).slice(0,5)}));
    console.log('ok - destination first paint and fallback precede asynchronous mount; jank stages='+crumbs.length);

    const portal = tab.locator('#ws-scenery-portal'), canvas = portal.locator('canvas');
    const node = await canvas.elementHandle();
    async function geometry() {
      const owner = (await diag(tab)).activeSlot === 'conv-plus' ? '#conv-plus' : '#bgal .gal-plus';
      const launcher = await page.locator(owner).boundingBox(), bounds = await portal.boundingBox();
      assert.ok(bounds.width>0 && bounds.height>0);
      assert.ok(bounds.x>=launcher.x-1 && bounds.y>=launcher.y-1 &&
        bounds.x+bounds.width<=launcher.x+launcher.width+1 && bounds.y+bounds.height<=launcher.y+launcher.height+1,
        'portal clips to live launcher: '+JSON.stringify({bounds,launcher}));
      const surface = await portal.locator('.ws-scenery-surface').boundingBox();
      for (const axis of ['x','y','width','height']) assert.ok(Math.abs(surface[axis]-launcher[axis])<1,'surface '+axis+' aligns '+JSON.stringify({surface,launcher,bounds}));
      assert.equal(await portal.evaluate(el => getComputedStyle(el).overflow),'hidden');
      for (const control of ['.gl-dock','.gl-scenery-bar']) assert.ok(await portal.locator(control).evaluate(el =>
        el.ownerDocument === document.querySelector('#ws-scenery-portal canvas').ownerDocument &&
        getComputedStyle(el).backdropFilter.includes('blur')),control+' glass shares canvas document');
      assert.equal(await portal.evaluate(el => getComputedStyle(el).pointerEvents),'none');
    }
    await page.waitForFunction(() => document.getAnimations().every(a => a.playState !== 'running' || a.effect.getTiming().iterations === Infinity));
    await paint(tab); await geometry();
    await tab.setViewportSize({width:1400,height:850}); await live(tab); await paint(tab); await geometry();
    await tab.setViewportSize({width:1600,height:1000}); await live(tab);
    const seed = await canvas.getAttribute('data-scenery-seed');
    await portal.locator('.gl-scenery-reseed').click();
    await tab.waitForFunction(seed => document.querySelector('.gl-scenery-canvas').dataset.scenerySeed!==seed,seed);

    for (let i=0;i<3;i++) {
      await portal.locator('.gl-scenery-toggle').click(); await portal.waitFor({state:'hidden'});
      await quiet(tab,'OFF cycle '+i);
      await page.locator('#bgal .gl-scenery-toggle').click(); await live(tab);
    }
    await page.locator('#bgal .gal-dot.main').click(); await portal.waitFor({state:'hidden'});
    await quiet(tab,'away from gallery');
    await showLauncher(page); await live(tab);
    await tab.evaluate(() => {
      Object.defineProperty(document,'hidden',{configurable:true,value:true});
      document.dispatchEvent(new Event('visibilitychange'));
    });
    assert.equal((await diag(tab)).active,false); await quiet(tab,'document hidden');
    await tab.evaluate(() => {
      Object.defineProperty(document,'hidden',{configurable:true,value:false});
      document.dispatchEvent(new Event('visibilitychange'));
    }); await live(tab);
    await tab.evaluate(() => WsSceneryManager.beginSwap()); await portal.waitFor({state:'hidden'});
    await quiet(tab,'swap hold');
    await tab.evaluate(() => {
      const s=WsShellState().on;
      s.el.contentWindow.postMessage({wsShell:'sync'},location.origin);
    }); await live(tab);

    // Use the session's existing bridge selectors, exercising its mutation and
    // toast observers rather than invoking the manager's yield setter.
    await page.evaluate(() => WsCards.open('scratchpad',{title:'Portal menu fixture',text:''}));
    await showLauncher(page); await live(tab);
    for (const kind of ['popover','dialog','scrim','toast']) {
      if (kind==='popover') {
        await page.locator('.bcard[data-kind="scratchpad"] .bc-menu').evaluate(el=>el.click());
        await page.locator('.lmenu.gal-card-menu').waitFor();
      } else await page.evaluate(kind => {
        let el;
        if (kind==='toast') {
          WsToast.show('portal overlap fixture',{duration:30000});
          el=document.getElementById('wstoasts');
          const r=document.querySelector('#bgal .gal-plus').getBoundingClientRect();
          el.style.cssText='position:fixed;left:'+(r.left+20)+'px;top:'+(r.top+20)+'px;right:auto;bottom:auto;z-index:9999';
          return;
        }
        el=document.createElement(kind==='dialog'?'dialog':'div'); el.id='portal-overlay-fixture';
        el.className=kind==='scrim'?'bc-scrim':'';
        el.style.cssText='position:fixed;inset:20%;background:rgba(0,0,0,.5);z-index:9999';
        document.body.append(el);
        if (kind==='dialog') el.showModal();
      },kind);
      await portal.waitFor({state:'hidden'}); await paint(tab);
      await fallback(page); await quiet(tab,kind+' yield');
      if (kind==='popover') await page.locator('.lmenu.gal-card-menu').press('Escape');
      await page.evaluate(() => {
        document.querySelector('#portal-overlay-fixture')?.remove();
        document.querySelector('#wstoasts')?.replaceChildren();
      });
      await live(tab);
    }

    await canvas.evaluate(el => el.dispatchEvent(new Event('webglcontextlost',{cancelable:true})));
    await portal.waitFor({state:'hidden'}); await paint(tab);
    assert.equal(await page.evaluate(key => localStorage.getItem(key),key),'1');
    assert.equal((await diag(tab)).failed,false,'genuine loss does not invoke fallback failure');
    assert.equal((await diag(tab)).contextLost,true);
    await fallback(page); await quiet(tab,'context lost');
    await canvas.evaluate(el => el.dispatchEvent(new Event('webglcontextrestored')));
    await live(tab);
    assert.equal((await diag(tab)).contextLost,false);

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
    await portal.waitFor({state:'hidden'}); await quiet(tab,'pending session swap');
    releaseFragment();
    await page.waitForFunction(() => document.documentElement.dataset.rid==='livepeer');
    await showLauncher(page); await live(tab);
    assert.equal(await page.evaluate(() => window.__documentIdentity),'warm-document','A to B is a warm document swap');
    await navigate('livesession');
    await page.waitForFunction(() => document.documentElement.dataset.rid==='livesession');
    await showLauncher(page); await live(tab);
    assert.equal(await page.evaluate(() => window.__documentIdentity),'warm-document','B to A is warm');
    assert.equal(await page.evaluate(() => window.__sc.contexts),0,'warm session documents never acquire Scenery WebGL');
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
    assert.ok(documents.length>=2,'frame navigation fallback was observed');
    assert.equal(await canvas.evaluate((el,old) => el===old,node),true,'shell retains exact canvas through iframe navigation');
    assert.equal(await tab.evaluate(() => window.__sc.contexts),1);
    assert.equal((await diag(tab)).contextCreations,1);
    assert.equal((await diag(tab)).mountCount,1);
    console.log('ok - warm A/B/A and 409 iframe navigation reuse one shell context, zero frame contexts');

    // Real portal controls forward to the active boardsession, including input,
    // validation, target selection and the launcher's own failure toast.
    const requests=[];
    tab.on('request',r => requests.push(new URL(r.url()).pathname));
    await context.route(/\/s\/boardsession\/terminals$/,route => route.fulfill({status:500,json:{error:'portal launcher failure'}}));
    await portal.locator('[data-tool="term"]').click();
    await portal.waitFor({state:'hidden'}); await paint(tab); await fallback(page);
    assert.ok(await page.locator('#wstoasts').textContent(),'launcher failure produces a visible session toast');
    await quiet(tab,'launcher failure toast');
    assert.ok(requests.includes('/s/boardsession/terminals'),'terminal action reaches active session');
    assert.ok(!requests.includes('/s/livesession/terminals'),'no stale session action');
    await page.locator('#wstoasts').evaluate(el => el.replaceChildren()); await live(tab);
    await portal.locator('[data-tool="web"]').click();
    await portal.locator('.gl-form:not(.gl-files-form) .gl-in').fill('example.invalid');
    await portal.locator('.gl-form:not(.gl-files-form) .gl-in').press('Escape');
    await page.waitForFunction(() => document.querySelector('#bgal .gl-form:not(.gl-files-form)').hidden);
    await portal.locator('[data-tool="web"]').click();
    const web=portal.locator('.gl-form:not(.gl-files-form) .gl-in');
    await web.fill(base+'/s/boardsession'); await web.press('Enter');
    await page.waitForFunction(() => window.WsCards.list('web').length>0);
    // Web launch navigates away; return to + before the Files inline form.
    await showLauncher(page); await live(tab);
    await portal.locator('.gl-target-btn[data-target="global"]').click();
    await portal.locator('[data-tool="files"]').click();
    const files=portal.locator('.gl-files-form .gl-in');
    await files.waitFor(); await files.fill('/portal-missing-fixture'); await files.press('Escape');
    await page.waitForFunction(() => document.querySelector('#bgal .gl-files-form').hidden);
    await portal.locator('[data-tool="files"]').click(); await files.fill('/portal-missing-fixture');
    const filesPost=tab.waitForRequest(r => r.method()==='POST' && new URL(r.url()).pathname==='/api/gallery/global-panels');
    await portal.locator('.gl-files-form .gl-go').click();
    const filesPayload=(await filesPost).postDataJSON();
    assert.equal(filesPayload.kind,'explorer');
    assert.equal(filesPayload.data.root,'/portal-missing-fixture','Files form forwards its value through the active session');
    await page.locator('#wstoasts').evaluate(el => el.replaceChildren()); await showLauncher(page);
    console.log('ok - portal geometry, glass, reseed, toggle, active-session cards, Web/Files inline controls');
    assert.deepEqual(errors,[]);
    await context.close();

    // The Go fixture renders a genuine Frame:false session at this origin.
    // With no parent shell, the launcher uses its local persistent manager.
    const localContext=await browser.newContext({viewport:{width:1600,height:1000},reducedMotion:'no-preference'});
    await localContext.addInitScript(probe);
    const local=await localContext.newPage(); local.setDefaultTimeout(15000);
    await local.goto(standaloneBase+'/s/livesession');
    assert.equal(await local.locator('html[data-frame], html[data-shell]').count(),0);
    await showLauncher(local);
    await local.waitForFunction(() => (+document.querySelector('#bgal .gal-plus canvas')?.__wsSceneryStats?.frames || 0) >= 3);
    assert.equal(await local.locator('#ws-scenery-portal').count(),0);
    const localCanvas=await local.locator('#bgal .gal-plus canvas').elementHandle();
    assert.ok(await local.evaluate(() => window.__sc.ticks>0 && window.__sc.draws>0));
    for(let i=0;i<2;i++) {
      await local.locator('#bgal .gl-scenery-toggle').click(); await paint(local);
      await quiet(local,'standalone OFF '+i);
      await local.locator('#bgal .gl-scenery-toggle').click();
      await local.waitForFunction(() => !document.querySelector('#bgal .gl-scenery-bg').hidden);
    }
    assert.equal(await local.locator('#bgal .gal-plus canvas').evaluate((el,old)=>el===old,localCanvas),true);
    assert.equal(await local.evaluate(() => window.__sc.contexts),1);
    await localContext.close();
    console.log('ok - standalone local renderer retains one context across OFF/ON and is frame-free OFF');
  } finally {await browser.close();}
})().catch(e => {console.error(e);process.exitCode=1;});
