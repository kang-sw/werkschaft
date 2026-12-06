'use strict';
// Integrated gaps beyond selection/layout/onion suites; optional paired visual evidence.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {pathToFileURL} = require('node:url');
let chromium;
try { ({chromium} = require(process.env.WS_PLAYWRIGHT_MODULE)); } catch { process.exit(77); }
const [base, pack] = process.argv.slice(2);
const shots = process.env.WS_RIG_STUDIO_QA_SHOTS;
const key = 'wave2_probe', layoutKey = 'ws.rig-studio.layout.v1';
const clip = {schema:'ws-companion-clip/v2',key,dur:2,steps:[
  ['at',0], ['pose',{spine:[0,0,0],head:[0,0,0]}], ['mark','intro'],
  ['at',.15], ['bone','leftUpperArm',0,0,-12],
  ['at',.25], ['hips',[0,.01,0],{dur:.7}],
  ['at',.35], ['ik','hand_l',['rel','hips',.35,.4,.2],{pole:['rel','hips',.6,.1,.4],rot:[0,0,0]}],
  ['at',.4], ['look',['dir',0,0],{dur:.6}],
  ['at',.45], ['expr','happy',.5,{dur:.6}],
  ['at',.5], ['reflex','blink','on'], ['reflex','saccade','off'], ['reflex','lipsync','on'], ['reflex','spring','auto'],
  ['at',.55], ['prop','phone',['world',['rel','hips',-.3,.4,.2]],{rot:[0,0,0]}],
  ['at',.65], ['blend','wave_hi',{id:'wave',dur:.2}],
  ['at',1.1], ['ik_off','hand_l',{dur:.1}], ['ik','head',['rel','hips',0,.8,.2]],
  ['at',1.3], ['bone','neck',0,2,0], ['bone','leftEye',0,0,0], ['bone','rightEye',0,0,0],
  ['at',1.5], ['blend_off','wave_hi',{id:'wave',dur:.2}], ['ik_off','head']
]};
const lanes = ['pose','ik','look','head','face','voice','motion','props'];
const ready = page => page.waitForFunction(() => window.WsRigStudio?.getStageDebug()?.ready &&
  document.querySelector('#vpLoading').hidden && window.WsCompanion._rigStudio.getSelectedItem()?.clip);
const settle = page => page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
const select = (page, name = key) => page.evaluate(async name => {
  await window.WsCompanion._rigStudio.selectClip(name, {focusTimeline:true});
}, name);
const seek = (page,t) => page.evaluate(t => {
  const S = window.WsCompanion._rigStudio;
  S.setPlaying(false); S.state.playTime = S.state.v2Total = t;
  S.author.clearPreviewCue(); S.evaluateCurrentPose(); S.updateTimelineTimeReadout(S.getSelectedItem().v2Asset.duration); S.author.pose(); S.author.time();
}, t);
const viewState = page => page.evaluate(() => {
  const S = window.WsCompanion._rigStudio;
  return {t:S.state.playTime,selection:S.author.getSelection()};
});
const bytes = page => page.evaluate(() => {
  const S = window.WsCompanion._rigStudio, i = S.getSelectedItem();
  return {clip:JSON.stringify(i.clip),dirty:!!i.dirty,draft:S.author.getDraftPoseState()};
});
async function inspector(page) {
  if (await page.locator('#btnInspectorToggle').getAttribute('aria-expanded') !== 'true') await page.locator('#btnInspectorToggle').click();
  await page.locator('#w2ActiveNow').waitFor({state:'visible'});
}
async function theme(page,value) {
  if (await page.evaluate(() => document.documentElement.dataset.theme) !== value) await page.locator('#btnThemeToggle').click();
  await settle(page);
}
async function toggle(page,id,on) {
  if ((await page.locator(id).getAttribute('aria-pressed') === 'true') !== on) await page.locator(id).click();
}
async function capture(page,name) {
  if (!shots) return;
  fs.mkdirSync(shots,{recursive:true});
  await settle(page); await page.mouse.move(1,1);
  await page.screenshot({path:path.join(shots,name+'.png'),animations:'disabled'});
}
async function bars(page,label) {
  const issues = await page.evaluate(() => {
    const problems = [];
    for (const bar of document.querySelectorAll('#studioViewportToolbar, #studioDrawer .rs-drawer-bar')) {
      const b = bar.getBoundingClientRect();
      for (const c of bar.querySelectorAll('button, [role="tab"], .rs-tl-time')) {
        const r = c.getBoundingClientRect();
        if (!r.width || !r.height || getComputedStyle(c).visibility === 'hidden') continue;
        const inside = r.left >= b.left - 1 && r.right <= b.right + 1 && r.top >= b.top - 1 && r.bottom <= b.bottom + 1;
        const hit = document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);
        if (!inside || !c.contains(hit)) problems.push({id:c.id,inside,hit:hit?.id});
      }
    }
    if (document.documentElement.scrollWidth > innerWidth) problems.push('page overflow');
    const card = document.querySelector('#w2ActiveNow');
    if (card.scrollWidth > card.clientWidth + 1) problems.push('Active Now overflow');
    return problems;
  });
  assert.deepEqual(issues,[],label);
}
async function timelineGeometry(page,label) {
  await settle(page);
  const issues = await page.evaluate(() => {
    const problems = [], root = document.querySelector('#w2Timeline'), legend = document.querySelector('#w2TimelineLegend');
    const box = root.getBoundingClientRect(), grid = document.querySelector('#w2Grid').getBoundingClientRect();
    for (const token of legend.children) {
      const r = token.getBoundingClientRect();
      if (r.left < box.left-1 || r.right > box.right+1 || r.bottom > grid.top+1) problems.push('legend token clips/overlaps rows');
    }
    const S = window.WsCompanion._rigStudio, area = document.querySelector('#w2Area').getBoundingClientRect();
    const ph = document.querySelector('#w2Playhead').getBoundingClientRect();
    const expected = area.left+8+(area.width-16)*S.state.playTime/S.getSelectedItem().v2Asset.duration;
    if (Math.abs(ph.left+1-expected)>1) problems.push('playhead stale after resize: '+ph.left+' expected '+expected);
    const last = document.querySelector('#w2Lanes > :last-child').getBoundingClientRect();
    if (last.bottom > grid.bottom+1) problems.push('eight lanes clip');
    for (const bar of root.querySelectorAll('.w2-span')) {
      const text = bar.querySelector('.w2-bar-label');
      if (bar.getAttribute('aria-hidden') !== 'true') problems.push('decorative bar exposed');
      if (bar.clientWidth-9 < 42 && getComputedStyle(text).visibility !== 'hidden') problems.push('narrow bar label visible');
    }
    if ([...root.querySelectorAll('.w2-hold')].some(n => getComputedStyle(n).pointerEvents !== 'none')) problems.push('interactive hold');
    return problems;
  });
  assert.deepEqual(issues,[],label);
}
async function compactGeometry(page) {
  await settle(page);
  const error = await page.evaluate(() => {
    const S = window.WsCompanion._rigStudio, lane = document.querySelector('#lane').getBoundingClientRect();
    const ph = document.querySelector('#playhead').getBoundingClientRect();
    return Math.abs(ph.left-(lane.left+lane.width*S.state.playTime/S.getSelectedItem().v2Asset.duration));
  });
  assert.ok(error<2,'compact playhead preserves displayed time: '+error);
}
async function navigation(page, selector) {
  await seek(page,.6); await page.locator(selector).first().click();
  const selected = await viewState(page);
  assert.equal(selected.t,.35,'authored jump bypasses snap');
  assert.equal(selected.selection.cueKey.atS,.35,'same authored group selected');
  assert.equal(selected.selection.kind,'cue');
  // A real target-handle pointer drag must change the draft, proving the
  // no-new-group assertion observes an accepted edit rather than a missed pick.
  const before = await bytes(page);
  const p = await page.evaluate(() => window.WsRigStudio.getStageDebug().targetScreen);
  assert.ok(p && p.x > 0 && p.y > 0);
  await page.mouse.move(p.x,p.y); await page.mouse.down();
  await page.mouse.move(p.x+22,p.y-12,{steps:10}); await page.mouse.up();
  const draft = await page.evaluate(() => window.WsCompanion._rigStudio.author.getDraftPoseState());
  assert.equal(draft.dirty,true,'handle drag accepted');
  assert.equal(draft.draft_at_s,.35,'draft anchored on exact key');
  assert.deepEqual(await page.evaluate(() => {
    const S = window.WsCompanion._rigStudio, i = S.getSelectedItem();
    const asset = S.author.getPreviewAsset(i);
    return (asset?.document ?? i.clip).steps.filter(s => s[0] === 'at').map(s => s[1]);
  }),clip.steps.filter(s => s[0] === 'at').map(s => s[1]),'drag adds no timestamp group');
  // Seeking away discards the draft before the second navigation path.
  await seek(page,.6); await seek(page,.35);
  assert.deepEqual(await bytes(page),before,'discard restores pre-drag bytes and dirty state');
}
async function references(browser) {
  if (!shots) return;
  const ref = await browser.newPage({viewport:{width:1440,height:900}});
  try {
    const url = pathToFileURL(path.resolve(__dirname,'../../../../ai-docs/assets/mockups/261206/rig-studio-wave2-view/index.html')).href;
    for (const [name,view,width] of [
      ['default','',1440],['active','active',1440],['compact','compact',1440],
      ['onion','onion',1440],['options','onion,pop',1440],['light','light',1440],
      ['narrow1120','',1120],['narrow960','',960]
    ]) {
      await ref.setViewportSize({width,height:900});
      await ref.goto(url+'?view=notrans,t=0.6'+(view?','+view:''));
      await ref.waitForFunction(() => document.querySelector('#w2AnTime')?.textContent.includes('@0.60s') &&
        document.querySelector('#w2Lanes .w2-cue'));
      if (view.includes('compact')) await ref.locator('#track').waitFor({state:'visible'});
      if (view.includes('active')) await ref.waitForFunction(() => document.querySelector('#btnLaneScope').getAttribute('aria-pressed') === 'true');
      if (view.includes('onion')) await ref.waitForFunction(() => document.querySelector('#btnOnion').getAttribute('aria-pressed') === 'true');
      await ref.locator('#toast.rs-show').waitFor({state:'hidden'});
      if (view.includes('pop')) await ref.locator('#popOnion').waitFor({state:'visible'});
      if (view.includes('light')) await ref.waitForFunction(() => document.documentElement.dataset.theme === 'light');
      await capture(ref,'ref-'+name);
    }
  } finally { await ref.close(); }
}
(async () => {
  let browser;
  try {
    browser = await chromium.launch({headless:true,args:['--use-gl=angle','--use-angle=swiftshader','--enable-unsafe-swiftshader','--ignore-gpu-blocklist']});
  } catch(error) {
    if (/Executable doesn't exist/.test(String(error))) process.exit(77);
    throw error;
  }
  const errors = [], page = await browser.newPage({viewport:{width:1440,height:900},locale:'en-US'});
  page.setDefaultTimeout(process.env.CI ? 60000 : 20000);
  page.on('pageerror',e => errors.push(e.message));
  try {
    await page.goto(base+'/companion/studio?pack='+pack); await ready(page);
    const result = await page.evaluate(async ({pack,clip}) => {
      const {packs} = await (await fetch('/api/companion/packs')).json();
      const rev = packs.find(p => p.id === pack).rev;
      const res = await fetch('/api/companion/packs/'+pack+'/clips-v2/'+clip.key,{method:'PUT',
        headers:{'Content-Type':'application/json','If-Match':'"'+rev+'"'},body:JSON.stringify({clip,entry:{key:clip.key,expose:true}})});
      return {status:res.status,body:await res.text()};
    },{pack,clip});
    assert.equal(result.status,200,result.body);
    await page.reload(); await ready(page); await select(page);
    await inspector(page);
    assert.equal(await page.locator('#track').isVisible(),false);
    assert.deepEqual(await page.locator('#w2Lanes > .w2-lane').evaluateAll(rows => rows.map(r => r.dataset.lane)),lanes);
    assert.equal(await page.locator('#studioDrawer').evaluate(n => n.getBoundingClientRect().height),232);
    const assignment = await page.locator('#w2Lanes .w2-dia').evaluateAll(nodes => nodes.map(n => ({step:Number(n.dataset.step),lane:n.dataset.lane})));
    const expected = {pose:[1,4],ik:[8,23],look:[10],head:[1,24,26,27,28,31],face:[12,14,15],voice:[16],motion:[6,17,21,30],props:[2,19]};
    for (const lane of lanes) assert.deepEqual(assignment.filter(n => n.lane === lane).map(n => n.step),expected[lane],lane+' opcode mapping');
    const b = await page.locator('#w2Grid').evaluate(n => ({h:n.clientHeight,last:n.querySelector('.w2-lane:last-child').getBoundingClientRect().bottom,b:n.getBoundingClientRect().bottom}));
    assert.ok(b.h >= 150 && b.last <= b.b+1,JSON.stringify(b));
    assert.equal(await page.locator('#w2TimelineLegend > span').count(),4);
    assert.ok(await page.locator('.w2-span .w2-bar-label').count()>0);
    assert.ok(await page.locator('.w2-hold').count()>0);
    await timelineGeometry(page,'default timeline');
    await seek(page,.6);
    assert.ok(await page.locator('#w2AnList .w2-row.inherited').count() > 0);
    assert.ok(await page.locator('#w2AnList .w2-row.interpolating').count() >= 3);
    assert.ok(await page.locator('#w2AnList .w2-row.blocked[data-lane="pose"]').count() > 0,'hand IK blocks FK arm diagnostics');
    const before = await bytes(page);
    await page.locator('#w2Snap30').click();
    const selectionBefore = await viewState(page);
    await toggle(page,'#btnLaneScope',true); await toggle(page,'#btnCompact',true);
    assert.deepEqual(await viewState(page),selectionBefore,'scope/compact preserve t and selection');
    await compactGeometry(page);
    await toggle(page,'#btnCompact',false); await toggle(page,'#btnLaneScope',false);
    // Scrub blank ruler space through real pointer capture, then focus grid for stepping.
    const r = await page.locator('#w2Lanes').boundingBox();
    await page.locator('#w2Snap0').click();
    await page.mouse.click(r.x+r.width*.303,r.y-5);
    assert.ok(Math.abs((await viewState(page)).t-.606)<.005,'Snap off preserves free scrub');
    await page.locator('#w2Snap30').click();
    await page.mouse.click(r.x+r.width*.303,r.y-5);
    assert.equal((await viewState(page)).t,18/30);
    await page.locator('#w2Grid').focus(); await page.keyboard.press('ArrowRight');
    assert.equal((await viewState(page)).t,19/30);
    await page.keyboard.press('ArrowLeft'); assert.equal((await viewState(page)).t,18/30);
    await seek(page,.1); await toggle(page,'#btnLaneScope',true);
    assert.ok(await page.locator('#w2Lanes > .w2-lane:not(.w2-off)').count() < 8);
    await toggle(page,'#btnLaneScope',false);
    await seek(page,.35); await page.locator('#btnLockKey').click();
    await seek(page,.6);
    assert.ok(await page.locator('#w2AnList .w2-row.locked[data-lane="ik"]').count()>0);
    await seek(page,.35); await page.locator('#btnLockKey').click();
    await seek(page,.6);
    assert.deepEqual(await bytes(page),before,'view/seek/lock interactions preserve clip and draft');
    console.log('PASS eight lanes/232px/opcodes/dur/inherited/blocked/locked/snap/views/unchanged bytes');
    await page.locator('#studioAuthoringAutoKey').uncheck();
    await navigation(page,'#w2Lanes .w2-dia[data-lane="ik"][data-at="0.35"]');
    await navigation(page,'#w2AnList .w2-row[data-lane="ik"] .w2-at[data-at="0.35"]');
    console.log('PASS 30fps off-grid diamond and @t navigation + real handle drags add no keyframes');
    // Reopen real built-in v2 and legacy files, without changing their read-only contracts.
    const ref = await page.evaluate(() => window.WsRigStudioBoot.stdRefs.find(r => r.startsWith('std:motion/')));
    const stdButton = page.locator('#studioLibrary .rsa-library-clip').filter({hasText:ref.slice(ref.indexOf('/')+1)}).first();
    await stdButton.evaluate(el => {
      for (let d = el.closest('details'); d; d = d.parentElement?.closest('details')) d.open = true;
    });
    await stdButton.click();
    await page.waitForFunction(ref => window.WsCompanion._rigStudio.getSelectedItem()?.stdRef === ref,ref);
    await inspector(page); await seek(page,.5);
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.getSelectedItem().readOnly),true);
    assert.ok(await page.locator('#w2AnList .w2-row.read-only').count()>0);
    await select(page,'legacy_wave');
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.getSelectedItem().kind),'clip');
    assert.equal(await page.locator('#w2Timeline').isVisible(),false);
    await select(page);
    await page.locator('[data-drawer-tab="sm"]').click();
    await page.waitForFunction(() => document.querySelector('#btnOnion').disabled);
    await page.locator('#w2ActiveNow').waitFor({state:'visible'});
    await page.waitForFunction(() => document.querySelector('#w2Why').classList.contains('simulator'));
    assert.equal(await page.locator('#w2AnList').isVisible(),false,'simulator replaces selected-clip diagnostics');
    await page.locator('[data-sim-action="stop"]').click();
    await page.locator('[data-drawer-tab="timeline"]').click();
    await page.waitForFunction(() => !document.querySelector('#btnOnion').disabled && !document.querySelector('#w2Why').classList.contains('simulator'));
    console.log('PASS std/legacy reopen and simulator notice/resume');
    await toggle(page,'#btnLaneScope',true); await toggle(page,'#btnCompact',true);
    // Snap segment is hidden in compact mode, so set it before persisting compact.
    await toggle(page,'#btnCompact',false); await page.locator('#w2Snap60').click(); await toggle(page,'#btnCompact',true);
    await toggle(page,'#btnOnion',true);
    await page.waitForFunction(k => JSON.parse(localStorage.getItem(k))?.snapFps === 60,layoutKey);
    await page.reload(); await ready(page); await select(page);
    assert.equal(await page.locator('#btnCompact').getAttribute('aria-pressed'),'true');
    assert.equal(await page.locator('#btnLaneScope').getAttribute('aria-pressed'),'true');
    assert.equal(await page.locator('#w2Snap').getAttribute('data-fps'),'60');
    assert.equal(await page.locator('#btnOnion').getAttribute('aria-pressed'),'false');
    // A pre-Wave2 saved layout must hydrate defaults, including onion OFF.
    await page.evaluate(k => {
      const l = JSON.parse(localStorage.getItem(k));
      for (const field of ['compact','laneScope','snapFps','onionCount','onionStride']) delete l[field];
      window.addEventListener('pagehide',() => localStorage.setItem(k,JSON.stringify(l)),{once:true});
    },layoutKey);
    await page.reload(); await ready(page); await select(page);
    assert.equal(await page.locator('#btnCompact').getAttribute('aria-pressed'),'false');
    assert.equal(await page.locator('#btnLaneScope').getAttribute('aria-pressed'),'false');
    assert.equal(await page.locator('#w2Snap').getAttribute('data-fps'),'0');
    assert.equal(await page.locator('#btnOnion').getAttribute('aria-pressed'),'false');
    console.log('PASS browser layout fields/default migration; onion ON never survives reload');
    // Actual server-rendered locale payloads, labels, aria and empty fallbacks.
    for (const locale of ['ko-KR','ja-JP','de-DE']) {
      const lang = locale.slice(0,2), localized = await browser.newPage({viewport:{width:1440,height:900},locale});
      localized.setDefaultTimeout(process.env.CI ? 60000 : 20000);
      localized.on('pageerror',e => errors.push(locale+': '+e.message));
      try {
        await localized.goto(base+'/companion/studio?pack='+pack); await ready(localized); await select(localized); await inspector(localized);
        assert.equal(await localized.evaluate(() => document.documentElement.lang),lang);
        await seek(localized,.6); await localized.locator('#w2Snap30').click();
        const table = JSON.parse(fs.readFileSync(path.resolve(__dirname,'../../wsi18n/tables/'+lang+'.json'),'utf8'));
        const tr = suffix => table['js.companion.rig_studio.'+suffix];
        assert.equal(await localized.locator('#btnLaneScope').getAttribute('aria-label'),tr('drawer.lane_scope_all'));
        assert.equal(await localized.locator('#w2Snap').getAttribute('aria-label'),tr('timeline.snap'));
        assert.equal(await localized.locator('#btnOnion').getAttribute('aria-label'),tr('onion.label'));
        assert.deepEqual(await localized.locator('#w2TimelineLegend > span > span').allTextContents(),
          ['legend_key','legend_dur','legend_dynamic','legend_locked'].map(k => tr('timeline.'+k)));
        assert.equal((await localized.locator('#w2ActiveNow .rs-sec-t').textContent()).trim(),tr('active_now.title'));
        assert.ok((await localized.locator('#w2AnList .w2-row.inherited .w2-reason').first().textContent()).includes(tr('active_now.inherited')));
        await seek(localized,.1);
        assert.ok((await localized.locator('#w2Own').textContent()).includes(tr('active_now.no_cue')));
        await seek(localized,.6);
        for (const width of [1440,1120,960]) {
          await localized.setViewportSize({width,height:900});
          await bars(localized,locale+' '+width);
          await timelineGeometry(localized,locale+' timeline '+width);
          if (lang === 'ko' && width === 1440) {
            await theme(localized,'dark'); await capture(localized,'impl-default');
            await toggle(localized,'#btnLaneScope',true); await capture(localized,'impl-active');
            await toggle(localized,'#btnLaneScope',false); await toggle(localized,'#btnCompact',true);
            assert.equal(await localized.locator('#w2TimelineLegend').isVisible(),false);
            await capture(localized,'impl-compact');
            await toggle(localized,'#btnCompact',false); await toggle(localized,'#btnOnion',true); await capture(localized,'impl-onion');
            await localized.locator('#btnOnionMenu').click(); await capture(localized,'impl-options'); await localized.keyboard.press('Escape');
            await toggle(localized,'#btnOnion',false);
            await theme(localized,'light'); await capture(localized,'impl-light'); await theme(localized,'dark');
          } else {
            await capture(localized,'impl-'+(lang === 'ko' ? 'narrow'+width : lang+'-'+width));
            if (lang === 'ko') {
              await theme(localized,'light');
              await bars(localized,'light '+width); await timelineGeometry(localized,'light timeline '+width);
              await capture(localized,'impl-narrow'+width+'-light'); await theme(localized,'dark');
            }
          }
        }
        await localized.setViewportSize({width:390,height:844});
        for (const value of ['dark','light']) {
          await theme(localized,value);
          await timelineGeometry(localized,locale+' phone '+value);
          await capture(localized,'impl-'+lang+'-phone-'+value);
        }
        console.log('PASS translated labels/aria/fallback/legend/geometry '+locale+' 1440/1120/960 and phone dark/light');
      } finally { await localized.close(); }
    }
    await references(browser);
    assert.deepEqual(errors,[]);
    console.log('PASS integrated Wave 2 acceptance');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
