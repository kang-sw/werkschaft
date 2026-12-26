// Gallery scenery pickers in the real shell with live weather off: weather, city
// and season choices reach the renderer and change the picture, and a ground id
// the gallery no longer has opens the default ground without touching storage.
// Set WS_SCENERY_PICKER_SHOTS to a directory to keep the pictures.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts, waitUntil} = require('../../wstestutil/js/testwait.cjs');
const wx = require('../assets/gal-launch-weather.js');
const [base] = process.argv.slice(2);
const shots = process.env.WS_SCENERY_PICKER_SHOTS || '';
const GROUND_KEY = 'ws.gallery.sceneryGround.v1';

const frameOf = async tab => (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
const diag = tab => tab.evaluate(() => WsSceneryManager.getDiagnostics());
async function shoot(tab, name) {
  if (!shots) return;
  fs.mkdirSync(shots, {recursive:true});
  await tab.screenshot({path:path.join(shots, name+'.png')});
}
async function open(browser, render, stored) {
  // Reduced motion holds wind and blades still, so a picture changes only with the scene state.
  // A small view keeps software rendering quick; pictures for people use the usual size.
  const viewport = shots ? {width:1600,height:1000} : {width:1200,height:760};
  const context = await browser.newContext({viewport, reducedMotion:'reduce', locale:'ko-KR'});
  await context.addInitScript(({render, stored, key}) => {
    if (window.origin === 'null') return; // sandboxed frames have no storage
    if (render === 'main') window.__wsSceneryRenderMode = 'main';
    localStorage.setItem('ws.gallery.scenery.v1', '1');
    if (stored && localStorage.getItem(key) === null) localStorage.setItem(key, stored);
  }, {render, stored, key:GROUND_KEY});
  const tab = await context.newPage(), warnings = [], errors = [];
  applyDefaultTimeouts(tab);
  tab.on('pageerror', e => errors.push(e.message));
  tab.on('console', m => { if (m.type() === 'warning') warnings.push(m.text()); });
  await tab.goto(base+'/s/livesession');
  await tab.locator('iframe.sframe.on').waitFor();
  const page = await frameOf(tab);
  await page.waitForFunction(() => !!document.querySelector('#bgal .gal-dot.empty'));
  await page.locator('#bgal .gal-dot.empty').evaluate(el => el.click());
  await settled(tab);
  return {context, tab, page, warnings, errors, portal:tab.locator('#ws-scenery-portal')};
}
// Ready, drawn and past every weather or tier transition.
async function settled(tab) {
  await tab.waitForFunction(() => {
    const s = document.querySelector('#ws-scenery-portal .gl-scenery-canvas')?.__wsSceneryStats;
    return WsSceneryManager.getDiagnostics().active && s && s.frames > 0 && !s.transitioning && s.fpsMode === 0;
  });
}
async function picture(tab) {
  return (await tab.locator('#ws-scenery-portal canvas').screenshot()).toString('base64');
}
// Mean absolute channel difference (0-255) of two pictures at 64x40.
const difference = (tab, a, b) => tab.evaluate(async pair => {
  const [x, y] = await Promise.all(pair.map(async data => {
    const image = await createImageBitmap(await (await fetch('data:image/png;base64,'+data)).blob());
    const g = new OffscreenCanvas(64, 40).getContext('2d'); g.drawImage(image, 0, 0, 64, 40);
    return g.getImageData(0, 0, 64, 40).data;
  }));
  return x.reduce((sum, v, i) => sum + Math.abs(v - y[i]), 0) / (x.length * 3 / 4);
}, [a, b]);
// A choice counts once the picture differs from the previous one well beyond two pictures of one state.
async function changed(tab, before, label) {
  let now, delta = 0;
  await waitUntil(label+' changes the picture', async () => {
    await settled(tab); now = await picture(tab); delta = await difference(tab, before, now);
    return {ok:delta >= 2, detail:'difference '+delta.toFixed(2)};
  });
  console.log('ok - '+label+' changed the picture by '+delta.toFixed(2));
  return now;
}
async function choose(view, section, id) {
  await view.portal.locator('.gl-scenery-place').click();
  await view.portal.locator('.gl-scenery-citymenu:not([hidden]) [data-'+section+'="'+id+'"]').click();
  await view.page.waitForFunction(() => document.querySelector('#bgal .gl-scenery-citymenu').hidden);
  assert.equal(await view.page.locator('#bgal [data-'+section+'][aria-checked="true"]').getAttribute('data-'+section), id);
}
// One city well inside its day and one well inside its night, whatever time the test runs.
function dayAndNight(now) {
  const depth = wx.CITIES.filter(c => c.tz).map(c => {
    const off = wx.utcOffsetMin(c.tz, now), sun = wx.sunWindow(c.lat, c.lon, now, off);
    const hour = ((now.getTime() / 60000 + off) % 1440) / 60;
    return {id:c.id, day:Math.min(hour - sun.sunriseHour, sun.sunsetHour - hour)};
  }).sort((a, b) => b.day - a.day);
  return {day:depth[0].id, night:depth.at(-1).id};
}
async function pickers(browser, render) {
  const view = await open(browser, render), {tab, page, portal} = view;
  try {
    assert.equal(await page.locator('#bgal [data-ground][aria-checked="true"]').getAttribute('data-ground'), 'pasture');
    assert.equal(await page.evaluate(key => localStorage.getItem(key), GROUND_KEY), null);
    const cold = (await diag(tab)).initStats;
    assert.ok(cold.stages.some(s => s.name === 'pasture-terrain compile'), 'the opening scene is the staged pasture');
    assert.equal(cold.groundFallback, undefined);
    const {day, night} = dayAndNight(new Date());
    await choose(view, 'city', day);
    await settled(tab);
    const labels = await portal.locator('.gl-scenery-menu, .gl-scenery-citymenu').evaluateAll(menus =>
      menus.flatMap(m => [...m.querySelectorAll('button')].map(b => b.textContent)));
    assert.equal(labels.length, 8 + wx.CITY_IDS.length + wx.PRESET_IDS.length + wx.SEASON_IDS.length, 'every picker entry is offered');
    assert.ok(labels.every(text => text && !text.startsWith('js.')), 'every entry is translated');
    for (const [name, trigger, menu] of [['grounds','.gl-scenery-pick','.gl-scenery-menu'],['places','.gl-scenery-place','.gl-scenery-citymenu']]) {
      await portal.locator(trigger).click(); await portal.locator(menu+':not([hidden])').waitFor();
      await shoot(tab, render+'-picker-'+name);
      await tab.keyboard.press('Escape'); await portal.locator(menu).waitFor({state:'hidden'});
    }
    let last = await picture(tab); await shoot(tab, render+'-pasture-opening');
    await choose(view, 'weather', 'fog'); last = await changed(tab, last, render+' weather fog');
    await choose(view, 'weather', 'clear'); last = await changed(tab, last, render+' weather clear');
    // Automatic may already equal the first season, so only the later ones must change the picture.
    await choose(view, 'season', 'winter'); await settled(tab); last = await picture(tab);
    await shoot(tab, render+'-pasture-winter');
    await choose(view, 'season', 'spring'); last = await changed(tab, last, render+' season spring');
    await choose(view, 'season', 'summer'); last = await changed(tab, last, render+' season summer');
    await choose(view, 'city', night); await changed(tab, last, render+' city '+day+' to '+night);
    await shoot(tab, render+'-pasture-night');
    assert.equal((await diag(tab)).mountCount, 1, 'city, weather and season choices never remount');
    assert.deepEqual(view.errors, []);
    assert.deepEqual(view.warnings.filter(w => w.includes('ground id')), []);
  } finally { await view.context.close(); }
}
async function removedGround(browser, render) {
  const view = await open(browser, render, 'meadow'), {tab, page, portal} = view;
  const named = () => view.warnings.filter(w => w.includes('meadow') && w.includes('pasture')).length;
  try {
    assert.equal(await page.locator('#bgal [data-ground][aria-checked="true"]').getAttribute('data-ground'), 'pasture');
    assert.ok((await diag(tab)).initStats.stages.some(s => s.name === 'pasture-terrain compile'), 'the default ground is on screen');
    assert.equal(await page.evaluate(key => localStorage.getItem(key), GROUND_KEY), 'meadow', 'the stored value stays');
    assert.equal(named(), 1, 'one diagnostic names both ids: '+JSON.stringify(view.warnings));
    await shoot(tab, render+'-stored-removed-ground');
    // An id received by the shell takes the renderer and manager path instead of the picker's.
    await portal.locator('.gl-scenery-pick').click();
    await portal.locator('.gl-scenery-menu:not([hidden]) [data-ground="thaw"]').click();
    await tab.waitForFunction(() => WsSceneryManager.getDiagnostics().mountCount === 2); await settled(tab);
    await tab.evaluate(() => { void WsSceneryManager.ensureMounted({groundId:'meadow'}); });
    await tab.waitForFunction(() => WsSceneryManager.getDiagnostics().initStats.groundFallback && WsSceneryManager.getDiagnostics().ready);
    assert.deepEqual((await diag(tab)).initStats.groundFallback, {requested:'meadow', resolved:'pasture'});
    assert.equal((await diag(tab)).failed, false);
    assert.equal(named(), 2);
    assert.deepEqual(view.errors, []);
    console.log('ok - '+render+': a removed ground id opens pasture, keeps storage and names both ids');
  } finally { await view.context.close(); }
}
(async () => {
  const browser = await chromium.launch({headless:true, args:['--enable-unsafe-swiftshader']});
  try {
    for (const render of ['worker','main']) {
      await pickers(browser, render);
      await removedGround(browser, render);
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
