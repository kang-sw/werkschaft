const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, counters, sceneryURL] = process.argv.slice(2);
const origin = new URL(login).origin;

// A settled state is established by the caller. This observation window counts
// callbacks (not elapsed rendering performance) without requesting a frame.
async function idle(frame) {
  const sample=await frame.evaluate(() => new Promise(resolve => {
    const original = window.requestAnimationFrame; let calls = 0; const stacks=[];
    window.requestAnimationFrame = fn => {
      const stack=new Error().stack;
      return original.call(window, t => {calls++;stacks.push(stack);fn(t);});
    };
    setTimeout(() => {window.requestAnimationFrame = original; resolve({calls,stacks});}, 250);
  }));
  assert.equal(sample.calls, 0, 'idle document schedules no animation callbacks: '+sample.stacks.join('\n'));
}
(async () => {
  const browser = await chromium.launch({headless:true,
    executablePath:process.env.WS_CHROMIUM_EXECUTABLE || undefined,
    args:['--enable-unsafe-swiftshader']});
  try {
    const context = await browser.newContext({viewport:{width:1440,height:960},locale:'en-US',timezoneId:'Asia/Seoul',reducedMotion:'reduce'});
    const errors = [];
    await require('./onboarding-browser-helpers.cjs')(origin).stubRoutes(context);
    context.on('page', p => {
      p.setDefaultTimeout(10000);
      p.on('pageerror', e => errors.push(e.message));
      p.on('console', m => {if(m.type()==='error') errors.push(m.text()+' '+m.location().url);});
    });
    const counts = async () => (await context.request.get(counters)).json();
    const state = async () => (await context.request.get(origin+'/api/weather/state')).json();
    const page = await context.newPage();
    await page.goto(login);

    // Keep the launcher in its own live dashboard document so settings writes
    // exercise the production BroadcastChannel/storage bridge across documents.
    const launcherPage = await context.newPage();
    let weatherReads=0, moduleReads=0;
    launcherPage.on('request', r => {
      if(new URL(r.url()).pathname==='/api/weather/state') weatherReads++;
      if(r.url().includes('gallery-scenery') && r.resourceType()==='script') moduleReads++;
    });
    await launcherPage.goto(origin+'/');
    const launcher = launcherPage;
    await launcher.waitForFunction(() => !!window.WsGalLaunch);
    await launcher.evaluate(sceneryURL => {
      localStorage.removeItem('ws.gallery.scenery.v1');
      document.documentElement.setAttribute('data-gallery-scenery-module',sceneryURL);
      // Mount the shipped launcher with a bounded fixture card. Its lifecycle,
      // weather bridge, CSS and lazily imported WebGL module are production code.
      for(const child of document.body.children) { if(child.tagName!=='SCRIPT') child.style.display='none'; }
      const host=document.createElement('div'); host.className='gal-plus'; host.setAttribute('data-active','');
      Object.assign(host.style,{position:'fixed',inset:'0',display:'flex',alignItems:'center',justifyContent:'center'});
      document.body.style.minHeight='100vh';
      document.body.append(host);
      window.weatherPayloads=[]; window.cardClicks=0;
      window.weatherLauncher=WsGalLaunch.attach({host,t:k=>k,icon:()=>'',tools:[{id:'probe',label:'Probe card',run:ctx=>{window.cardClicks++;ctx.done();}}],
        loadScenery:async url=>{
          const mod=await import(url);
          return {mount:options=>{
            const registry={...mod.defaultGroundRegistry,createAsync:async (id,gl,tasks)=>{
              const ground=await mod.defaultGroundRegistry.createAsync(id,gl,tasks), update=ground.update;
              ground.update=(t,dt,env)=>{window.weatherEnvironment=JSON.parse(JSON.stringify(env));update?.call(ground,t,dt,env);};
              return ground;
            }};
            const handle=mod.mount({...options,registry,now:()=>new Date(2026,11,5,5,30)});
            window.weatherHandle=handle;
            const apply=handle.applyWeatherState.bind(handle);
            handle.applyWeatherState=payload=>{window.weatherPayloads.push(payload);apply(payload);};
            return handle;
          }};
        }});
    }, sceneryURL);
    // The launcher keeps the dashboard's /rail/events WebSocket open, so
    // networkidle is unreachable. DOM readiness plus the bounded idle probe
    // below is the relevant settled point for this weather-off assertion.
    await launcherPage.waitForLoadState('domcontentloaded');
    // Flush the dashboard's startup layout frames before observing idle work.
    await launcher.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    weatherReads=moduleReads=0;
    await idle(launcher);
    assert.equal(await launcher.evaluate(()=>localStorage.getItem('ws.gallery.scenery.v1')),null);
    assert.equal(weatherReads,0); assert.equal(moduleReads,0);

    await page.goto(origin+'/settings?section=appearance');
    await page.locator('#workflow-settings-card > iframe').waitFor();
    let settings=await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
    await settings.locator('#settings-weather-card').waitFor();
    const onboardingPage=await context.newPage();
    await onboardingPage.goto(origin+'/');
    await onboardingPage.locator('#frames iframe.sframe.on').waitFor();
    const home=await (await onboardingPage.locator('#frames iframe.sframe.on').elementHandle()).contentFrame();
    await home.waitForFunction(()=>!!window.WsOnboarding?.open);
    await home.evaluate(()=>WsOnboarding.open('tour'));
    const optional=home.locator('[data-onboarding-weather]');
    await optional.waitFor();
    await home.waitForFunction(()=>!document.querySelector('[data-onboarding-weather-toggle]').disabled);
    assert.match(await optional.textContent(),/Seoul/);
    assert.deepEqual(await counts(),{fetches:0,searches:0});
    console.log('default OFF: Settings, onboarding and launcher made zero provider/geocoder calls');

    await launcherPage.bringToFront();
    await launcher.locator('.gl-scenery-toggle').click();
    await launcher.waitForFunction(()=>window.weatherHandle && window.weatherPayloads.length>0);
    const hint=launcher.locator('.gl-scenery-bar .gl-weather-hint');
    await hint.waitFor();
    assert.equal(new URL(await hint.getAttribute('href'),origin).pathname,'/settings');
    assert.equal(new URL(await hint.getAttribute('href'),origin).searchParams.get('section'),'appearance');
    assert.equal(await launcher.locator('.gl-cards').evaluate(e=>getComputedStyle(e).gridTemplateColumns.split(' ').length),1,'custom single-card caller gets one track');
    assert(await hint.getAttribute('aria-label'),'Appearance icon retains its accessible hint');
    await launcher.locator('[data-launch=probe]').click();
    assert.equal(await launcher.evaluate(()=>window.cardClicks),1);
    await launcher.evaluate(()=>document.documentElement.setAttribute('data-bdrag',''));
    assert.equal(await launcher.locator('.gl-scenery-bar').evaluate(e=>getComputedStyle(e).pointerEvents),'none');
    await launcher.evaluate(()=>document.documentElement.removeAttribute('data-bdrag'));
    assert.deepEqual(await counts(),{fetches:0,searches:0});
    console.log('launcher ON / weather OFF: hint, card hit-testing and drag passthrough passed');

    for(const theme of ['dark','light']) {
      await page.bringToFront();
      await page.goto(origin+'/settings?section=appearance');
      await page.locator('#workflow-settings-card > iframe').waitFor();
      settings=await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
      const card=settings.locator('#settings-weather-card'); await card.waitFor();
      await settings.evaluate(t=>document.documentElement.setAttribute('data-theme',t),theme);
      assert(await card.isVisible());
      const style=await card.evaluate(e=>{const s=getComputedStyle(e);return {display:s.display,opacity:s.opacity,color:s.color};});
      assert.notEqual(style.display,'none');assert.notEqual(style.opacity,'0');assert.notEqual(style.color,'rgba(0, 0, 0, 0)');
      const toggle=card.locator('.weather-enable input');
      const before=await counts();
      await toggle.check();
      await settings.waitForFunction(()=>document.querySelector('.weather-status').textContent.includes('☀'));
      assert.equal((await counts()).fetches,before.fetches+1);
      const live=await state(); await state();
      assert.equal((await counts()).fetches,before.fetches+1,'subsequent state reads are cached');
      assert.equal(live.weather,'rain');assert.match(live.sunrise,/04:15/);assert.match(live.sunset,/21:15/);
      await launcherPage.bringToFront();
      await launcher.waitForFunction(()=>window.weatherPayloads.at(-1)?.sunriseHour===4.25);
      assert(await hint.isHidden());
      const solar=await launcher.evaluate(()=>{
        const payload=window.weatherPayloads.at(-1), shifted=window.weatherEnvironment.sunDir.slice();
        const fixed={...payload}; delete fixed.sunriseHour;delete fixed.sunsetHour;
        window.weatherHandle.applyWeatherState(fixed);
        const fallback=window.weatherEnvironment.sunDir.slice();
        window.weatherHandle.applyWeatherState(payload);
        return {payload,shifted,fallback};
      });
      assert.equal(solar.payload.sunsetHour,21.25);assert.equal(solar.payload.utcOffsetMin,540);assert.equal(solar.payload.weather,'rain');assert.equal(solar.payload.wmoCode,63);
      assert(!('tod' in solar.payload));
      assert(solar.shifted.some((v,i)=>Math.abs(v-solar.fallback[i])>0.01),'mounted runtime solar direction shifts from fixed-anchor fallback at 05:30');
      await page.bringToFront();
      await card.locator('.weather-mode').nth(1).click();
      await card.locator('.weather-query').fill('Seoul');
      const searched=page.waitForResponse(r=>r.url().includes('/api/weather/cities?q=Seoul'));
      await card.locator('.weather-search').click(); await searched;
      await card.locator('.weather-city',{hasText:'Mock Seoul'}).click();
      await settings.waitForFunction(()=>document.querySelector('.weather-status').textContent.includes('Mock Seoul'));
      const snap=await (await context.request.get(origin+'/api/config/snapshot?scope=global')).json();
      const value=k=>snap.entries.find(e=>e.key===k).value;
      assert.equal(value('dashboard.weather_coords'),'37.6,127.0');assert.equal(value('dashboard.weather_location_mode'),'manual');
      const refreshBefore=await counts();
      await card.locator('.weather-refresh').click();
      await settings.waitForFunction(()=>document.querySelector('.weather-refresh').disabled && /\d+:\d+/.test(document.querySelector('.weather-refresh').textContent));
      assert.equal((await counts()).fetches,refreshBefore.fetches+1);
      const repeat=await (await context.request.post(origin+'/api/weather/refresh',{headers:{Origin:origin}})).json();
      assert(repeat.cooldownRemainingSec>0);assert.equal((await counts()).fetches,refreshBefore.fetches+1);
      await toggle.uncheck();
      await settings.waitForFunction(()=>document.querySelector('.weather-refresh').disabled && !/\d+:\d+/.test(document.querySelector('.weather-refresh').textContent));
      await idle(settings);
      await launcherPage.bringToFront();
      await launcher.waitForFunction(()=>window.weatherPayloads.at(-1)===null);
      await hint.waitFor();
      // A cleared runtime must agree with its fixed-anchor clock fallback.
      const reverted=await launcher.evaluate(()=>{
        const cleared=window.weatherEnvironment.sunDir.slice();window.weatherHandle.applyWeatherState(null);
        return {cleared,fixed:window.weatherEnvironment.sunDir.slice()};
      });
      assert.deepEqual(reverted.cleared,reverted.fixed);
      console.log(theme+': live solar shift/revert, Appearance styling, city, cache, refresh cooldown and idle passed');
    }

    await onboardingPage.bringToFront();
    // Reload the chapter so its optional card reflects the saved manual city.
    await home.evaluate(()=>WsOnboarding.open('harness'));
    await home.evaluate(()=>WsOnboarding.open('tour'));
    await optional.waitFor();
    await home.waitForFunction(()=>!document.querySelector('[data-onboarding-weather-toggle]').disabled);
    assert.match(await optional.textContent(),/Mock Seoul/);
    const completion=await home.evaluate(()=>[WsOnboarding.status({companionLevel:'off',weatherEnabled:false}).vrm,WsOnboarding.status({companionLevel:'messenger',weatherEnabled:false}).vrm]);
    const changed=await home.evaluate(()=>localStorage.getItem('ws.weather.config.changed.v1'));
    await optional.locator('[data-onboarding-weather-toggle]').click();
    await home.waitForFunction(()=>document.querySelector('[data-onboarding-weather-toggle]').getAttribute('aria-checked')==='true');
    await home.waitForFunction(old=>localStorage.getItem('ws.weather.config.changed.v1')!==old,changed);
    await launcherPage.bringToFront();
    await launcher.waitForFunction(()=>window.weatherPayloads.at(-1)?.sunriseHour===4.25);
    await onboardingPage.bringToFront();
    assert.deepEqual(await home.evaluate(()=>[WsOnboarding.status({companionLevel:'off',weatherEnabled:true}).vrm,WsOnboarding.status({companionLevel:'messenger',weatherEnabled:true}).vrm]),completion);
    assert.deepEqual(completion,[false,true]);
    await optional.locator('[data-onboarding-weather-settings]').click();
    await onboardingPage.waitForFunction(()=>document.querySelector('#workflow-settings-card > iframe')?.src.includes('section=appearance'));
    await launcherPage.bringToFront();
    await launcher.evaluate(()=>document.querySelector('.gal-plus').setAttribute('inert',''));
    // Inert is observed asynchronously. Establish suspension before measuring
    // steady-state idle.
    await launcher.waitForFunction(()=>document.querySelector('.gal-plus').hasAttribute('data-scenery-paused') &&
      document.querySelector('.gl-scenery-bg').hidden && document.querySelector('.gl-weather-hint').hidden);
    await idle(launcher);
    await launcher.evaluate(()=>{document.querySelector('.gal-plus').removeAttribute('inert');window.weatherLauncher.dispose();});
    assert.deepEqual(errors,[]);
    console.log('onboarding optional city, settings link, toggle broadcast, independent completion and hidden launcher idle passed');
    await context.close();

    // Cross-timezone regression: a UTC browser viewing Seoul (+09:00) at 14:00 UTC
    // (= 23:00 Seoul, past 21:15+09:00 sunset) must render blue/night, whereas
    // reverting via applyWeatherState(null) renders UTC 14:00 afternoon day.
    const utcCtx = await browser.newContext({viewport:{width:1440,height:960},locale:'en-US',timezoneId:'UTC',reducedMotion:'reduce'});
    try {
      await require('./onboarding-browser-helpers.cjs')(origin).stubRoutes(utcCtx);
      const utcErrors = [];
      const utcPage = await utcCtx.newPage();
      utcPage.setDefaultTimeout(10000);
      utcPage.on('pageerror', e => utcErrors.push(e.message));
      utcPage.on('console', m => {if(m.type()==='error') utcErrors.push(m.text()+' '+m.location().url);});
      await utcPage.goto(login);
      await utcPage.goto(origin+'/');
      await utcPage.waitForFunction(() => !!window.WsGalLaunch);
      await utcPage.evaluate(sceneryURL => {
        localStorage.setItem('ws.gallery.scenery.v1','1');
        document.documentElement.setAttribute('data-gallery-scenery-module',sceneryURL);
        for(const child of document.body.children) { if(child.tagName!=='SCRIPT') child.style.display='none'; }
        const host=document.createElement('div'); host.className='gal-plus'; host.setAttribute('data-active','');
        Object.assign(host.style,{position:'fixed',inset:'0',display:'flex',alignItems:'center',justifyContent:'center'});
        document.body.style.minHeight='100vh';
        document.body.append(host);
        window.utcPayloads=[];
        window.utcLauncher=WsGalLaunch.attach({host,t:k=>k,icon:()=>'',tools:[],
          loadScenery:async url=>{
            const mod=await import(url);
            return {mount:options=>{
              const registry={...mod.defaultGroundRegistry,createAsync:async (id,gl,tasks)=>{
                const ground=await mod.defaultGroundRegistry.createAsync(id,gl,tasks), update=ground.update;
                ground.update=(t,dt,env)=>{window.utcEnvironment=JSON.parse(JSON.stringify(env));update?.call(ground,t,dt,env);};
                return ground;
              }};
              const handle=mod.mount({...options,registry,now:()=>new Date('2026-12-05T14:00:00Z')});
              window.utcHandle=handle;
              const apply=handle.applyWeatherState.bind(handle);
              handle.applyWeatherState=payload=>{window.utcPayloads.push(payload);apply(payload);};
              return handle;
            }};
          }});
      }, sceneryURL);
      await utcPage.waitForFunction(()=>window.utcHandle && window.utcPayloads.at(-1)?.utcOffsetMin===540 && window.utcEnvironment);
      const crossTz = await utcPage.evaluate(()=>{
        const seoulAt14UTC = {tod:window.utcEnvironment.tod, nightFactor:window.utcEnvironment.nightFactor, payload:window.utcPayloads.at(-1)};
        window.utcHandle.applyWeatherState(null);
        const utcFallback = {tod:window.utcEnvironment.tod, nightFactor:window.utcEnvironment.nightFactor};
        window.utcLauncher.dispose();
        return {seoulAt14UTC, utcFallback};
      });
      assert.equal(crossTz.seoulAt14UTC.payload.utcOffsetMin, 540);
      assert.equal(crossTz.seoulAt14UTC.tod, 'blue');
      assert(crossTz.seoulAt14UTC.nightFactor > 0.9, 'UTC browser viewing Seoul at 14:00Z (23:00 KST) must render night');
      assert.equal(crossTz.utcFallback.tod, 'day');
      assert(crossTz.utcFallback.nightFactor < 0.1, 'applyWeatherState(null) reverts UTC browser to 14:00 UTC day');
      assert.deepEqual(utcErrors, []);
      console.log('cross-timezone regression (UTC browser viewing Seoul +09:00 at 14:00Z = 23:00 KST) passed');
    } finally { await utcCtx.close(); }
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
