const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login] = process.argv.slice(2);
const origin = new URL(login).origin;
(async () => {
  const browser = await chromium.launch({headless: true, executablePath: process.env.WS_CHROMIUM_EXECUTABLE || undefined});
  try {
    const context = await browser.newContext({viewport: {width:1440,height:960}, locale:'en-US', timezoneId:'Asia/Seoul', reducedMotion:'reduce'});
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => {if(m.type()==='error') errors.push(m.text());});
    await page.goto(login);
    for (const theme of ['dark','light']) {
      await page.goto(origin+'/settings?section=appearance');
      await page.locator('#workflow-settings-card > iframe').waitFor();
      const settings=await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
      await settings.locator('#settings-weather-card').waitFor();
      await settings.evaluate(t => document.documentElement.setAttribute('data-theme',t),theme);
      const card=settings.locator('#settings-weather-card');
      await card.locator('.weather-enable input').waitFor({state:'visible'});
      assert(await card.isVisible());
      const style=await card.evaluate(e=>{const s=getComputedStyle(e);return {display:s.display,opacity:s.opacity,color:s.color};});
      assert.notEqual(style.display,'none'); assert.notEqual(style.opacity,'0');
      assert.notEqual(style.color,'rgba(0, 0, 0, 0)');
      const toggle=card.locator('.weather-enable input');
      await toggle.check();
      await settings.waitForFunction(()=>document.querySelector('.weather-status').textContent.includes('☀'));
      const state=await (await page.request.get(origin+'/api/weather/state')).json();
      assert.equal(state.enabled,true); assert.equal(state.weather,'rain');
      assert.match(state.sunrise,/04:15/); assert.match(state.sunset,/21:15/);
      await card.locator('.weather-mode').nth(1).click();
      await card.locator('.weather-query').fill('Seoul');
      const search=page.waitForResponse(r=>r.url().includes('/api/weather/cities?q=Seoul'));
      await card.locator('.weather-search').click(); await search;
      await card.locator('.weather-city').first().click();
      await settings.waitForFunction(()=>document.querySelector('.weather-status').textContent.includes('Mock Seoul'),null,{timeout:5000}).catch(async e=>{console.log('diagnostic',await card.textContent(),await (await page.request.get(origin+'/api/config/snapshot?scope=global')).text());throw e;});
      const snap=await (await page.request.get(origin+'/api/config/snapshot?scope=global')).json();
      const value=k=>snap.entries.find(e=>e.key===k).value;
      assert.equal(value('dashboard.weather_coords'),'37.6,127.0');
      assert.equal(value('dashboard.weather_location_mode'),'manual');
      await card.locator('.weather-refresh').click();
      await settings.waitForFunction(()=>document.querySelector('.weather-refresh').disabled && /\d+:\d+/.test(document.querySelector('.weather-refresh').textContent));
      const repeat=await (await page.request.post(origin+'/api/weather/refresh')).json();
      assert(repeat.cooldownRemainingSec>0);
      await toggle.uncheck();
      await settings.waitForFunction(()=>document.querySelector('.weather-refresh').disabled && !/\d+:\d+/.test(document.querySelector('.weather-refresh').textContent));
      // Instrument only after the disabled state has rendered. A bounded timer
      // observes queued frames without scheduling an animation frame itself.
      const frames=await settings.evaluate(()=>new Promise(resolve=>{
        const original=window.requestAnimationFrame; let callbacks=0;
        window.requestAnimationFrame=fn=>original.call(window,t=>{callbacks++;fn(t);});
        setTimeout(()=>{window.requestAnimationFrame=original;resolve(callbacks);},250);
      }));
      assert.equal(frames,0,'idle Appearance must remain frame-free');
      console.log(theme+': Appearance controls, manual city, cooldown, OFF and idle passed');
    }
    assert.deepEqual(errors,[]);
    await context.close();
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exitCode=1;});
