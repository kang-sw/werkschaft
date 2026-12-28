'use strict';
const { desktop, headerInterrupt } = require('./hold-gestures.cjs');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const zlib = require('node:zlib');
const {zip: writeZip} = require('./companion-zip-fixture.cjs');
const {phase1Regressions} = require('./companion-rig-studio-phase1.browser.cjs');
const {phase3Regressions} = require('./companion-rig-studio-phase3.browser.cjs');
const {phase2Regressions} = require('./companion-rig-studio-phase2.browser.cjs');
const {followupRegressions} = require('./companion-rig-studio-followups.browser.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
// View-popover controls live in #studioPopLayer: open 보기 ▾, pick, then dismiss.
const viewPick = async (page, selector) => {
  const anchor = page.locator('#btnViewMenu');
  if (await anchor.getAttribute('aria-expanded') !== 'true') await anchor.click();
  await page.locator(selector).click();
  await page.keyboard.press('Escape');
};
const [base, vrm0, vrm1, packs, downloads, bridge] = process.argv.slice(2);
const shots = process.env.WS_STUDIO_CAPTURE_DIR;
const key = 'legacy_wave';
const legacyFile = path.join(packs, vrm1, 'clips', key + '.clip.json');
const original = fs.readFileSync(legacyFile);
const sha = bytes => crypto.createHash('sha256').update(bytes).digest('hex');
const errors = []; const responses = [];
function observe(page) {
  page.on('response', r=>{if(r.status()>=400) responses.push([r.status(),r.url()]);});
  page.on('pageerror', e => errors.push('pageerror: ' + e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push('console.error: ' + m.text() + ' page=' + page.url()); });
}
// Re-key the downloaded archive, preserving its payloads, so validation does
// not collide with the hand-authored source pack. Go inspects the original zip.
function rekeyZip(buf, from, to) {
  const end = buf.length - 22;
  assert.equal(buf.readUInt32LE(end), 0x06054b50);
  let at = buf.readUInt32LE(end + 16);
  const files = [];
  for(let i=0;i<buf.readUInt16LE(end+10);i++) {
    assert.equal(buf.readUInt32LE(at),0x02014b50);
    const method=buf.readUInt16LE(at+10), size=buf.readUInt32LE(at+20);
    const n=buf.readUInt16LE(at+28), extra=buf.readUInt16LE(at+30), comment=buf.readUInt16LE(at+32);
    const local=buf.readUInt32LE(at+42), name=buf.subarray(at+46,at+46+n).toString();
    const start=local+30+buf.readUInt16LE(local+26)+buf.readUInt16LE(local+28);
    assert.ok(method===0||method===8);
    let data=buf.subarray(start,start+size);
    if(method===8)data=zlib.inflateRawSync(data);
    const renamed=name.startsWith(from+'/')?to+name.slice(from.length):name;
    if(renamed===to+'/pack.json'||renamed==='pack.json') {
      const manifest=JSON.parse(data); manifest.id=to; data=Buffer.from(JSON.stringify(manifest));
    }
    if(name.endsWith('.json')) {
      const obj=JSON.parse(data);
      if(Array.isArray(obj.packs)) {
        for(const pack of obj.packs) if(pack.id===from) {pack.id=to;pack.path=to;}
        data=Buffer.from(JSON.stringify(obj));
      }
    }
    files.push([renamed,data]); at+=46+n+extra+comment;
  }
  return writeZip(files);
}
async function ready(page, id) {
  await page.waitForFunction(id => window.WsRigStudio?.getState().packId === id &&
    window.WsRigStudio.getStageDebug()?.ready &&
    window.WsRigStudio.getStageDebug().renderCount >= 3 &&
    document.querySelector("#vpLoading").hidden &&
    (!window.WsCompanion._rigStudio.isPackAuthorable(window.WsCompanion._rigStudio.state.packInfo).ok || document.querySelector("#studioChat").getAttribute("src")), id, { timeout: 60000 });
}
async function mode(page, value) {
  await page.waitForFunction(v => document.querySelector('#studioDrawer').dataset.drawerMode === v, value);
}
async function tab(page, value) {
  await page.locator('[data-drawer-tab="' + value + '"]').click();
  await mode(page, value === 'timeline' ? 'timeline-v2' : value);
}
async function capture(page, name) {
  if (!shots) return;
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  await page.waitForFunction(() => !window.WsRigStudio?.getStageDebug?.()?.rafActive);
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name + '.png'), animations: 'disabled' });
}
async function layout(page) {
  for (const [process, canControl] of [[false, true], [true, true], [true, false]]) {
    await page.evaluate(({ process, canControl }) => {
      const frame = document.querySelector('#studioChat');
      const rid = new URL(frame.src).pathname.split('/').pop();
      dispatchEvent(new MessageEvent('message', { origin: location.origin, source: frame.contentWindow, data: { wsCompanionCompact: 'agent-state', rid, status: 'idle', process, running: false, canControl } }));
    }, { process, canControl });
    const b = page.locator('#studioAgentStop');
    assert.equal(await b.evaluate(b => b.hidden), !canControl);
    if (canControl) assert.equal(await b.isDisabled(), !process);
    if (!process) {
      assert.equal(await b.getAttribute('title'), 'Process stopped (asleep)');
      assert.equal(await b.getAttribute('aria-label'), 'Process stopped (asleep)');
    }
  }

  const result = await page.evaluate(() => {
    const selectors = ['#studioRail', '#vp', '#studioDrawer', '#studioChatPane'];
    const panes = selectors.map(s => {
      const e = document.querySelector(s), r = e.getBoundingClientRect();
      return { s, x:r.x, y:r.y, w:r.width, h:r.height, visible:getComputedStyle(e).display !== 'none' };
    });
    return { panes, top:document.querySelector('.rs-top').getBoundingClientRect().height,
      overflow:document.documentElement.scrollWidth - innerWidth };
  });
  assert.ok(result.top <= 48, JSON.stringify(result));
  assert.ok(result.overflow <= 1, JSON.stringify(result));
  for (const a of result.panes) {
    assert.ok(a.visible && a.w > 0 && a.h > 0, JSON.stringify(a));
    for (const b of result.panes) {
      if (a === b) continue;
      const overlapX = Math.min(a.x+a.w,b.x+b.w)-Math.max(a.x,b.x);
      const overlapY = Math.min(a.y+a.h,b.y+b.h)-Math.max(a.y,b.y);
      assert.ok(overlapX <= 1 || overlapY <= 1, JSON.stringify({a,b}));
    }
  }
}
async function checklist(page) {
  const response = page.waitForResponse(r => r.url().endsWith('/export-check'));
  await page.evaluate(() => window.WsRigStudio.openExportModal());
  assert.equal((await response).status(), 200);
  assert.equal((await (await response).json()).ready, true);
  await page.locator('#exportCheckBody .rs-check-row').first().waitFor();
  assert.ok(await page.locator('#exportCheckBody .rs-check-row').count() >= 4);
  assert.equal(await page.locator('#exportZipBtn').isEnabled(), true);
}
(async () => {
  const browser = await chromium.launch({headless:true,
    args:['--use-gl=angle','--use-angle=swiftshader','--enable-unsafe-swiftshader','--ignore-gpu-blocklist']});
  const context = await browser.newContext({viewport:{width:1440,height:900},colorScheme:'dark'});
  context.on('page', observe);
  const page = await context.newPage();
  try {
    // Studio starts with chat collapsed below 1100px. Use this fixture's
    // existing narrow four-pane viewport and the standalone Korean subset.
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    await page.goto(base + '/companion/studio?pack=' + vrm1);
    await ready(page, vrm1);
    assert.equal(await page.locator('html').getAttribute('lang'), 'ko');
    await headerInterrupt(page, '#studioChat', '#studioAgentInterrupt', 'studio-ko', {
      sizes: [desktop, { width: 1120, height: 840 }], text: '중단하려면 0.5초 길게 누르세요', live: false,
    });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
    await page.goto(base + '/companion/studio?pack=' + vrm1);
    await ready(page, vrm1);
    // Conversion exercises the read-only legacy selection and its real disk backup.
    await page.locator('[data-deck-key="' + key + '"]').click();
    await mode(page, 'timeline-v1');
    await page.waitForFunction(() => !!window.WsCompanion._rigStudio.getSelectedItem()?.clip);
    assert.equal(await page.locator('#studioBanner').isVisible(),false);
    assert.equal(await page.locator('#btnSnap,#pDur,#pEase,#exportScrim,#importScrim,.rs-insp,#btnHoldDelete').count(),0);
    assert.equal(await page.locator('#btnConvertV1').isVisible(), true);
    const convert = page.waitForResponse(r => r.url().endsWith('/'+key+'/convert-v1'));
    await page.locator('#btnConvertV1').click();
    assert.equal((await convert).status(),200);
    await mode(page,'timeline-v2');
    assert.deepEqual(fs.readFileSync(legacyFile),original);
    assert.ok(fs.existsSync(path.join(packs,vrm1,'clips-v2',key+'.clip2.json')));
    await phase2Regressions(page, {capture});
    await phase1Regressions(page, {capture});
    await phase3Regressions(page, {capture, bridge, context, shots});
    await page.locator('#btnInspectorToggle').click();
    const cues = page.locator('#studioInspectorProperties .rsa-cue');
    const cueCount = await cues.count();
    assert.ok(cueCount > 0, 'compact inspector renders cue rows');
    for (let i = 0; i < cueCount; i++) {
      assert.equal(await cues.nth(i).locator('.rsa-cue-chev').getAttribute('aria-expanded'), 'false');
      assert.equal((await cues.nth(i).locator('.rsa-cue-chev').textContent()).trim(), '▸');
      assert.equal(await cues.nth(i).locator('.rsa-chip-wrap').isVisible(), false);
      const rowBox = await cues.nth(i).locator('.rsa-cue-row').boundingBox();
      assert.ok(rowBox && rowBox.height <= 40, 'collapsed cue row fits a single line');
    }
    const targetCue = cues.last();
    const chev = targetCue.locator('.rsa-cue-chev');
    await chev.click();
    assert.equal(await chev.getAttribute('aria-expanded'), 'true');
    assert.equal((await chev.textContent()).trim(), '▾');
    assert.equal(await targetCue.locator('.rsa-chip-wrap').isVisible(), true);
    // Numeric-chip autosave is explicit now that authoring defaults to drafts.
    await page.locator('#studioAuthoringAutoKey').check();
    const chip = targetCue.locator('.rsa-chip').last();
    await chip.waitFor();
    const before = await page.evaluate(() => JSON.stringify(window.WsCompanion._rigStudio.getSelectedItem().clip));
    const save = page.waitForResponse(r => r.request().method()==='PUT' && r.url().endsWith('/clips-v2/'+key));
    await chip.focus(); await chip.press('ArrowRight');
    await page.waitForFunction(before => JSON.stringify(window.WsCompanion._rigStudio.getSelectedItem().clip) !== before,before);
    assert.equal(await chev.getAttribute('aria-expanded'), 'true', 'cue accordion stays expanded after numeric edit');
    // Numeric chips save through the debounced authoring queue.

    assert.equal((await save).status(),200);
    await page.locator('#studioAuthoringAutoKey').uncheck();
    await page.locator('#btnInspectorClose').click();
    assert.deepEqual(fs.readFileSync(legacyFile),original);
    console.log('PASS v1 read-only -> v2 conversion + numeric chip save; backup SHA-256 '+sha(original));

    await followupRegressions(context, {base, packId:vrm1, clipKey:key, ready});

    // Every drawer mode at both breakpoints; prop and badge schemas remain distinct.
    for (const [width,height] of [[1440,900],[1120,840]]) {
      await page.setViewportSize({width,height});
      await tab(page,'timeline'); await layout(page);
      await capture(page,'live-'+width+'-timeline');
      for (const prop of ['none','laptop','smartphone','both']) {
        await viewPick(page,'#segProp [data-prop="'+prop+'"]');
        await page.waitForFunction(prop => {
          const d=window.WsRigStudio.getStageDebug(),v=d.propsVisible;
          return window.WsRigStudio.getState().propId===prop && v['ws-colead-laptop']===(prop==='laptop'||prop==='both') &&
            v['ws-colead-phone']===(prop==='smartphone'||prop==='both');
        },prop);
        const visible = await page.evaluate(() => window.WsRigStudio.getStageDebug().propsVisible);
        assert.equal(visible['ws-colead-laptop'],prop === 'laptop' || prop === 'both');
        assert.equal(visible['ws-colead-phone'],prop === 'smartphone' || prop === 'both');
      }
      await tab(page,'calibration');
      for (const target of ['laptop','smartphone','ci_badge']) {
        await page.locator('[data-cal-target="'+target+'"]').click();
        await page.waitForFunction(t => window.WsRigStudio.getState().calibrationTarget===t,target);
        assert.equal(await page.locator('#calibrationStrip input[type=range]').count(),target==='ci_badge'?4:7);
        if(target==='ci_badge') assert.equal(await page.evaluate(() => window.WsRigStudio.getStageDebug().attachedGizmo),null);
        await layout(page);
      }
      await page.locator('[data-cal-target="laptop"]').click();
      await page.waitForFunction(() => window.WsRigStudio.getState().calibrationTarget==='laptop');
      if(width===1440) {
        // Drive Mode C prop calibration sliders (pos/rot/scale) for laptop & smartphone,
        // verifying live state, target isolation, undo/redo, and save/reload persistence.
        const driveRange = async (idx, val) => {
          await page.locator('#calibrationStrip input[type=range]').nth(idx).evaluate((el, v) => {
            el.value = String(v);
            el.dispatchEvent(new Event('input', { bubbles: true }));
            el.dispatchEvent(new Event('change', { bubbles: true }));
          }, val);
        };
        await driveRange(0, 0.125); // laptop pos X
        await driveRange(4, 15);    // laptop rot Y
        await driveRange(6, 1.25);  // laptop scale
        const laptopCal = await page.evaluate(() => ({
          laptop: window.WsCompanion._rigStudio.state.calibration.props.laptop,
          smartphone: window.WsCompanion._rigStudio.state.calibration.props.smartphone || null,
          dirtyCount: window.WsRigStudio.getState().dirtyCount,
          readouts: [...document.querySelectorAll('#calibrationStrip .rsa-cal-val')].map(n => n.textContent)
        }));
        assert.equal(laptopCal.laptop.offset[0], 0.125);
        assert.equal(laptopCal.laptop.rotation_deg[1], 15);
        assert.equal(laptopCal.laptop.scale, 1.25);
        assert.equal(laptopCal.smartphone, null, 'editing laptop must not mutate smartphone');
        assert.ok(laptopCal.dirtyCount >= 1);
        assert.equal(laptopCal.readouts[0], '0.125');
        assert.equal(laptopCal.readouts[4], '15°');
        assert.equal(laptopCal.readouts[6], '1.25×');

        await page.locator('[data-cal-target="smartphone"]').click();
        await page.waitForFunction(() => window.WsRigStudio.getState().calibrationTarget==='smartphone');
        await driveRange(1, -0.05); // smartphone pos Y
        await driveRange(5, -20);   // smartphone rot Z
        await driveRange(6, 0.9);   // smartphone scale
        const phoneCal = await page.evaluate(() => ({
          laptop: window.WsCompanion._rigStudio.state.calibration.props.laptop,
          smartphone: window.WsCompanion._rigStudio.state.calibration.props.smartphone,
          readouts: [...document.querySelectorAll('#calibrationStrip .rsa-cal-val')].map(n => n.textContent)
        }));
        assert.equal(phoneCal.smartphone.offset[1], -0.05);
        assert.equal(phoneCal.smartphone.rotation_deg[2], -20);
        assert.equal(phoneCal.smartphone.scale, 0.9);
        assert.equal(phoneCal.laptop.offset[0], 0.125, 'editing smartphone must preserve laptop');
        assert.equal(phoneCal.laptop.rotation_deg[1], 15);
        assert.equal(phoneCal.laptop.scale, 1.25);
        assert.equal(phoneCal.readouts[1], '-0.050');
        assert.equal(phoneCal.readouts[5], '-20°');
        assert.equal(phoneCal.readouts[6], '0.90×');

        // Undo & Redo on prop calibration
        await page.locator('#btnUndo').click();
        assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.state.calibration.props.smartphone.scale), 1);
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(6).textContent(), '1.00×');
        await page.locator('#btnRedo').click();
        assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.state.calibration.props.smartphone.scale), 0.9);
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(6).textContent(), '0.90×');

        // Save to disk and verify persistence across full page reload
        const calSave = page.waitForResponse(r => r.request().method()==='PUT' && r.url().endsWith('/calibration'));
        await page.locator('#btnSave').click();
        assert.equal((await calSave).status(), 200);
        await page.waitForFunction(() => window.WsRigStudio.getState().dirtyCount === 0);
        const savedManifest = JSON.parse(fs.readFileSync(path.join(packs, vrm1, 'pack.json'), 'utf8'));
        assert.equal(savedManifest.calibration.props.laptop.offset[0], 0.125);
        assert.equal(savedManifest.calibration.props.laptop.rotation_deg[1], 15);
        assert.equal(savedManifest.calibration.props.laptop.scale, 1.25);
        assert.equal(savedManifest.calibration.props.smartphone.offset[1], -0.05);
        assert.equal(savedManifest.calibration.props.smartphone.rotation_deg[2], -20);
        assert.equal(savedManifest.calibration.props.smartphone.scale, 0.9);

        await page.reload();
        await ready(page, vrm1);
        await tab(page, 'calibration');
        await page.locator('[data-cal-target="laptop"]').click();
        await page.waitForFunction(() => window.WsRigStudio.getState().calibrationTarget==='laptop');
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(0).textContent(), '0.125');
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(4).textContent(), '15°');
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(6).textContent(), '1.25×');
        await page.locator('[data-cal-target="smartphone"]').click();
        await page.waitForFunction(() => window.WsRigStudio.getState().calibrationTarget==='smartphone');
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(1).textContent(), '-0.050');
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(5).textContent(), '-20°');
        assert.equal(await page.locator('#calibrationStrip .rsa-cal-val').nth(6).textContent(), '0.90×');
        await page.locator('[data-cal-target="laptop"]').click();
        await capture(page,'live-1440-calibration');
      }
      await tab(page,'sm'); await layout(page);
      if(width===1440) await capture(page,'live-1440-sm');
    }
    await page.setViewportSize({width:1440,height:900});
    const handle = await page.locator('#studioChatResize').boundingBox();
    const chatBefore = (await page.locator('#studioChatPane').boundingBox()).width;
    await page.mouse.move(handle.x+handle.width/2,handle.y+handle.height/2);
    await page.mouse.down();
    await page.mouse.move(handle.x-60,handle.y+handle.height/2,{steps:5});
    await page.mouse.up();
    assert.ok((await page.locator('#studioChatPane').boundingBox()).width>chatBefore);
    await page.locator('#studioChatCollapse').click();
    assert.equal(await page.locator('#studioChat').isVisible(),false);
    await page.locator('#studioChatToggle').click(); await layout(page);
    assert.equal(await page.locator('#studioChatToggle').getAttribute('aria-pressed'),'true');
    console.log('PASS 4 panes: 1440/1120 timeline, calibration laptop/phone/badge, SM; resize/collapse/prop preview');

    // Seed a real look cue through the editor: SoT mode reflects the selected cue,
    // while the v1 head-pose conversion supplies only FK bone cues. Keep earlier
    // conversion, deck and capture phases on their original shared fixture.
    await tab(page,'timeline');
    await page.locator('[data-deck-key="'+key+'"]').click();
    await page.waitForFunction(key => window.WsRigStudio.getState().selectedKey===key,key);
    await page.locator('#btnDrawerMore').click();
    await page.locator('#v2SourceBtn').click();
    const source = JSON.parse(await page.locator('#v2SourceArea').inputValue());
    const nextGroup = source.steps.findIndex(step => step[0]==='at' && step[1]>0.5);
    source.steps.splice(nextGroup<0 ? source.steps.length : nextGroup,0,['at',0.5],['look',['dir',0,0]]);
    await page.locator('#v2SourceArea').fill(JSON.stringify(source));
    await page.locator('#v2SourceApply').click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.getSelectedItem().clip.steps.some(step => step[0]==='look'));
    await page.keyboard.press('Escape');

    // Trusted clicks in the real conversation frame traverse the generic action bridge.
    await page.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
    const chat = page.frameLocator('#studioChat');
    await chat.locator('span.wsact[data-ws-act="studio.clip.focus"]').first().waitFor();
    const frame = page.frames().find(f=>/studio=1/.test(f.url()));
    assert.ok(frame,'real Studio conversation frame');
    await frame.evaluate(() => {
      window.actionAcks=[]; window.actionStarts=[];
      window.addEventListener('ws:act',e => window.actionStarts.push({action:e.detail.action,at:performance.now()}));
      window.addEventListener('message',e => {
        if(e.data?.wsHostAction==='ack') window.actionAcks.push({...e.data,at:performance.now()});
      });
    });
    await page.evaluate(() => {
      window.actionInvokes=[];
      window.addEventListener('message',e => {
        if(e.data?.wsHostAction==='invoke') window.actionInvokes.push(e.data);
      });
    });
    async function action(name,label) {
      // A playing simulator keeps the stage frame loop running, so only a
      // stage without that driver has an idle state to wait for.
      await page.waitForFunction(() => {
        const d=window.WsRigStudio.getStageDebug(); return d.frameDriverActive || !d.rafActive;
      });
      const count = await frame.evaluate(() => window.actionAcks.length);
      const button = chat.locator('span.wsact[data-ws-act="'+name+'"]').filter({hasText:label});
      await button.click();
      await frame.waitForFunction(n=>window.actionAcks.length===n+1,count);
      const a = await frame.evaluate(() => ({ack:window.actionAcks.at(-1),start:window.actionStarts.at(-1)}));
      const invoke = await page.evaluate(() => window.actionInvokes.at(-1));
      assert.equal(invoke.wsHostAction,'invoke'); assert.equal(invoke.action,name);
      assert.equal(a.ack.requestId,invoke.requestId);
      assert.equal(a.ack.handled,name.startsWith('studio.'));
      if(name==='studio.clip.focus') assert.ok(a.ack.at-a.start.at<150,'clip focus ack latency '+(a.ack.at-a.start.at));
      if(name.startsWith('studio.')) assert.equal(await chat.locator('.wstoast').count(),0);
      return a;
    }
    // .rs-flash is removed on a timer and deck renders replace the rows, so
    // record the flash as it happens, on the container that survives renders.
    await page.evaluate(key => {
      window.__wsDeckFlashed = false;
      window.__wsDeckFlashObserver = new MutationObserver(records => {
        if (records.some(r => r.target.dataset?.deckKey === key && r.target.classList.contains('rs-flash') &&
          !/(^|\s)rs-flash(\s|$)/.test(r.oldValue || ''))) window.__wsDeckFlashed = true;
      });
      window.__wsDeckFlashObserver.observe(document.querySelector('#railScroll'),
        { subtree: true, attributes: true, attributeFilter: ['class'], attributeOldValue: true });
    }, key);
    try {
      for(const label of ['Focus seconds','Focus frame']) {
        await page.evaluate(() => { window.__wsDeckFlashed = false; });
        await action('studio.clip.focus',label);
        await page.waitForFunction(() => window.__wsDeckFlashed &&
          window.WsRigStudio.getState().selectedKey==='legacy_wave' &&
          Math.abs(window.WsRigStudio.getState().playTime-0.5)<0.01);
      }
    } finally {
      await page.evaluate(() => window.__wsDeckFlashObserver.disconnect());
    }
    await action('studio.bone.select','Select head');
    await page.waitForFunction(() => window.WsRigStudio.getState().mode==='look');
    await viewPick(page,'#segProp [data-prop="none"]');
    await page.waitForFunction(() => window.WsRigStudio.getState().propId==='none' && !window.WsRigStudio.getStageDebug().rafActive);
    await action('studio.bone.select','Select phone target'); await mode(page,'calibration');
    await page.waitForFunction(() => {
      const s=window.WsRigStudio.getState(), d=window.WsRigStudio.getStageDebug();
      return s.mode==='prop' && s.calibrationTarget==='smartphone' && d.propId==='smartphone' && d.propsVisible['ws-colead-phone']===true && d.attachedGizmo==='prop';
    });
    await action('studio.tab.open','Calibrate laptop'); await mode(page,'calibration');
    // ACK precedes deferred dispatch; calibration was already open for the phone.
    await page.waitForFunction(() => window.WsRigStudio.getState().calibrationTarget==='laptop');
    assert.equal(await page.evaluate(() => window.WsRigStudio.getState().calibrationTarget),'laptop');
    await action('studio.sm.focus','Approval event'); await mode(page,'sm');
    await page.waitForFunction(() => document.querySelector('#studioSim').dataset.playback!=='idle');
    assert.equal(await page.locator('[data-sim-preset="approval"].rsa-sim-focused').count()>0,true);
    let downloadCount=0; page.on('download',()=>downloadCount++);
    const check = page.waitForResponse(r=>r.url().endsWith('/export-check'));
    await action('studio.export.open','Export checklist');
    assert.equal((await check).status(),200);
    await page.locator('#exportZipBtn').waitFor();
    assert.equal(downloadCount,0,'host export action opens modal without downloading');
    await page.locator('#exportModalClose').click();
    // Synthetic attacks are delivered to the listener boundary with authenticated
    // source/origin variants; two rendering barriers drain posted ack tasks.
    const stateBefore = await page.evaluate(() => {
      const s=window.WsRigStudio.getState(); return [s.drawerMode,s.calibrationTarget];
    });
    const ackCount = await frame.evaluate(() => window.actionAcks.length);
    await page.evaluate(() => {
      const f=document.querySelector('#studioChat');
      for(const [origin,source] of [['https://spoof.invalid',f.contentWindow],[location.origin,window]]) {
        window.dispatchEvent(new MessageEvent('message',{origin,source,data:{
          wsHostAction:'invoke',requestId:'spoof',action:'studio.tab.open',params:{tab:'calibration',prop:'smartphone'}}}));
      }
      return new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
    });
    assert.equal(await frame.evaluate(() => window.actionAcks.length),ackCount);
    assert.deepEqual(await page.evaluate(() => {
      const s=window.WsRigStudio.getState(); return [s.drawerMode,s.calibrationTarget];
    }),stateBefore);
    await action('other.unknown','Unknown action');
    await chat.locator('.wstoast').waitFor();
    assert.match(await chat.locator('.wstoast').textContent(),/host|action/i);
    console.log('PASS real iframe trusted ws:act -> invoke/ack <150ms; focus/seek/flash/bone/calibration/SM/export/unknown/spoof');

    // Export exactly what was converted; the backup is intentionally uncatalogued.
    await checklist(page);
    const download = page.waitForEvent('download');
    await page.locator('#exportZipBtn').click();
    const downloaded = await download;
    await downloaded.saveAs(path.join(downloads,'export.zip'));
    const zip = fs.readFileSync(path.join(downloads,'export.zip'));
    const validation = await page.request.post(base+'/api/companion/packs/validate',{data:rekeyZip(zip,vrm1,'fourpane-roundtrip'),headers:{'Content-Type':'application/zip',Origin:base}});
    assert.equal(validation.status(),200,await validation.text());
    const validated = await validation.json();
    assert.ok(validated.listing?.packs?.length>0,JSON.stringify(validated));
    assert.ok(validated.listing.packs.every(p=>!p.error),JSON.stringify(validated));
    console.log('PASS export checklist ready:true, browser download -> POST validate round-trip');

    // Auto selection must resolve to a concrete ID in the dashboard menu.
    const dashboard=await context.newPage();
    await dashboard.setViewportSize({width:1680,height:960});
    await dashboard.goto(base+'/s/alpha01');
    await dashboard.frameLocator('.sframe.on').locator('#grid').waitFor();
    await dashboard.locator('.ws-companion-character').waitFor();
    await dashboard.evaluate(() => { window.studioOpens=[]; window.open=(url)=>{window.studioOpens.push(url);return null;}; });
    await dashboard.waitForFunction(()=>window.WsCompanion?.debugStage?.()?.vrm?.loaded);
    await dashboard.locator('.ws-companion-character').focus();
    await dashboard.locator('.ws-companion-character').press('Shift+F10');
    const smLabel=await dashboard.evaluate(()=>window.wsT?.('js.companion.open_studio_sm'));
    const menuButton=dashboard.locator('.ws-companion-menu button').filter({hasText:smLabel||/State Machine/});
    await menuButton.click();
    const url=await dashboard.evaluate(()=>window.studioOpens.at(-1));
    assert.match(url,/^\/companion\/studio\?pack=[^&]+&tab=sm$/);
    assert.ok(!url.includes('pack=auto'));
    await page.goto(base+url);
    await page.waitForFunction(()=>window.WsRigStudio?.getStageDebug()?.ready);
    await mode(page,'sm');
    const renderBefore=await page.evaluate(()=>window.WsRigStudio.getStageDebug().renderCount);
    await page.locator('[data-sim-preset="lead_replying"]').first().click();
    await page.waitForFunction(n=>window.WsRigStudio.getStageDebug().renderCount>n &&
      document.querySelector('#studioSim').dataset.playback!=='idle',renderBefore);
    await mode(page,'sm');
    await dashboard.close();

    // Import and fork remain in Studio, then activate with the existing config route.
    await page.locator('#packPill').click(); await page.locator('#btnMenuImportVrm').click();
    await page.locator('#vrmFileInput').setInputFiles(path.join(packs,vrm1,'model.vrm'));
    await page.locator('#vrmPackIdInp').fill('fourpane-import');
    await page.locator('#vrmPackNameInp').fill('Imported avatar');
    await page.locator('#vrmModalSubmit').click(); await ready(page,'fourpane-import');
    await page.goto(base+'/companion/studio?pack='+vrm0); await ready(page,vrm0);
    assert.equal(await page.evaluate(()=>window.WsRigStudio.getStageDebug().isVrm0),true);
    await capture(page,'live-1440-vrm0x');
    await page.locator('#studioFork').click();
    await page.waitForFunction(id=>window.WsRigStudio.getState().packId!==id,vrm0);
    const fork=await page.evaluate(()=>window.WsRigStudio.getState().packId); await ready(page,fork);
    const activate=page.waitForResponse(r=>r.request().method()==='POST'&&r.url().endsWith('/api/config/set'));
    await page.locator('#topLiveBadge').click();
    assert.equal((await activate).status(),200);
    const payload=(await activate).request().postDataJSON();
    assert.equal(payload.key,'dashboard.companion_pack'); assert.equal(payload.value,fork);
    await page.waitForFunction(()=>window.WsRigStudio.getState().activePackId===window.WsRigStudio.getState().packId);
    assert.equal(await page.locator('#topLiveBadge').evaluate(e=>e.classList.contains('rs-live-on')),true);
    assert.deepEqual(fs.readFileSync(legacyFile),original);
    assert.deepEqual(errors,[],'zero console.error and uncaught pageerror across every page/frame');
    console.log('PASS auto quick-menu concrete deeplink -> Mode D pinned 3D playback; VRM import/fork/live activation; ZERO console.error/pageerror');
  } catch(error) {
    console.error('DIAG',JSON.stringify({state:await page.evaluate(()=>window.WsRigStudio?.getState()).catch(()=>null),stage:await page.evaluate(()=>window.WsRigStudio?.getStageDebug()).catch(()=>null),errors,responses,banner:await page.locator('#studioBannerText').textContent()}));
    if(shots) await capture(page,'failure-4pane');
    throw error;
  } finally { await browser.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});
