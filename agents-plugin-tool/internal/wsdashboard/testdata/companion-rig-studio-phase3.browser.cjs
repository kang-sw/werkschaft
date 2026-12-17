'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {pathToFileURL} = require('node:url');
// View-popover controls live in #studioPopLayer: open 보기 ▾, pick, then dismiss.
const viewPick = async (page, selector) => {
  const anchor = page.locator('#btnViewMenu');
  if (await anchor.getAttribute('aria-expanded') !== 'true') await anchor.click();
  await page.locator(selector).click();
  await page.keyboard.press('Escape');
};

async function phase3Regressions(page, {capture, bridge, context, shots}) {
  const frame = page.frameLocator('#studioChat');
  const composer = frame.locator('#ctext');
  await composer.waitFor({state:'attached'});
  const composerEditor = frame.locator('#ctext + .wsc-editor');
  const posts = [];
  const watch = request => { if (request.method() === 'POST') posts.push(request.url()); };
  page.on('request', watch);
  const snapshot = () => page.evaluate(() => {
    const S = window.WsCompanion._rigStudio;
    return {camera:S.stage.getCameraState(), props:window.WsRigStudio.getStageDebug().propsVisible,
      bone:S.stage.getSelectedAuthorBone(), playhead:S.state.playTime,
      draft:S.author.getDraftPoseState(), clip:JSON.stringify(S.getSelectedItem().clip)};
  });
  const png = async result => {
    assert.equal(result.captured, true, JSON.stringify(result));
    assert.ok(result.width > 0 && result.height > 0);
    const response = await page.request.get(new URL(result.attachment_url, page.url()).href);
    assert.equal(response.status(), 200);
    const bytes = await response.body();
    assert.ok(bytes.length > 100);
    assert.equal(bytes.subarray(0,8).toString('hex'), '89504e470d0a1a0a');
    assert.equal(bytes.readUInt32BE(16), result.width);
    assert.equal(bytes.readUInt32BE(20), result.height);
  };
  try {
    assert.equal(await page.locator('#studioAutoKey').count(), 0, 'reserved AutoKey placeholder retired');
    assert.equal(await page.locator('#studioBoneTarget').count(), 0, 'reserved Bone placeholder retired');
    await viewPick(page,'#segProp [data-prop="both"]');
    await page.waitForFunction(()=>Object.values(window.WsRigStudio.getStageDebug().propsVisible).filter(Boolean).length>=2);
    await page.locator('#btnInspectorToggle').click();
    assert.equal(await page.locator('#studioAuthoringAutoKey').count(), 1);
    assert.equal(await page.locator('#studioAuthoringBone').count(), 1);
    await page.locator('#studioAuthoringBone').selectOption('head');
    await page.locator('#studioAuthoring-rotation-0').fill('17');
    await page.locator('#studioAuthoring-rotation-0').press('Tab');
    const before = await snapshot();
    assert.equal(before.draft.dirty, true);
    await composerEditor.fill('Review this pose without sending.');
    // Exercise the real iframe's trusted before-send handshake, stopping before
    // the inbox send boundary so browser acceptance never starts an agent turn.
    const report = page.waitForResponse(r => r.url().endsWith('/api/companion/studio/context') && r.request().method()==='POST');
    const childFrame = await (await page.locator('#studioChat').elementHandle()).contentFrame();
    const ack = await childFrame.evaluate(() => new Promise(resolve => {
      const reqId='phase3-context';
      window.addEventListener('message', function listen(event) {
        if (event.data?.wsCompanionCompact !== 'before-send-ack' || event.data.reqId !== reqId) return;
        window.removeEventListener('message', listen); resolve(event.data);
      });
      parent.postMessage({wsCompanionCompact:'before-send',reqId}, location.origin);
    }));
    assert.equal(ack.ok, true);
    const payload = (await report).request().postDataJSON();
    assert.equal(payload.selected_bone, 'head');
    assert.equal(payload.draft_pose.dirty, true);
    assert.equal(payload.draft_pose.auto_key, false);
    assert.deepEqual(payload.camera, JSON.parse(JSON.stringify(before.camera)));
    assert.ok(Array.isArray(payload.locked_keyframes));
    assert.ok(Object.hasOwn(payload, 'selected_key_id'));
    assert.ok(Object.hasOwn(payload, 'selected_prop'));
    assert.ok(Number.isFinite(payload.playhead_s));
    assert.ok(payload.clip_key);
    assert.ok(payload.draft_pose.deltas.length > 0);
    await page.locator('#studioAmbient').click();
    await page.locator('#studioContextPopover').waitFor();
    const summary=await page.locator('#studioContextPopover').innerText();
    assert.match(summary, /head/i); assert.match(summary, /draft/i); assert.match(summary, /camera/i);
    await page.keyboard.press('Escape');
    assert.deepEqual(await snapshot(), before, 'before-send and context chip preserve draft and stage');
    assert.equal(await composer.inputValue(), 'Review this pose without sending.');

    assert.equal(await page.locator('#studioCapturePreview').isVisible(), false);
    const captureDiagnostic = () => page.evaluate(() => {
      const frame=document.querySelector('#studioChat');
      return {status:document.querySelector('#studioAgentStatus')?.dataset.state,
        src:frame?.getAttribute('src'), hidden:frame?.hidden,
        ctext:!!frame?.contentDocument?.querySelector('#ctext'),
        captureInputs:!!window.WsCompanion._rigStudio.stage?.getCaptureInputs?.(),
        banner:document.querySelector('#studioBanner')?.textContent,
        preview:!!document.querySelector('#studioCapturePreview'),
        disabled:document.querySelector('#btnQuadCapture')?.disabled,
        buttons:['btnQuadCapture','btnQuadCaptureMenu','btnQuadCaptureNoProps'].map(id=>{
          const node=document.getElementById(id);
          if (!node) return {id,missing:true};
          const r=node.getBoundingClientRect(), style=getComputedStyle(node);
          const hit=document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);
          return {id,count:document.querySelectorAll('#'+id).length,disabled:node.disabled,
            bounds:{x:r.x,y:r.y,width:r.width,height:r.height},display:style.display,
            visibility:style.visibility,pointerEvents:style.pointerEvents,
            hit:hit?.outerHTML.slice(0,1200),receivesClick:!!hit && (hit===node || node.contains(hit))};
        })};
    });
    console.log('Phase3 pre-capture fixture',JSON.stringify(await captureDiagnostic()));
    // A running-to-idle transition dismisses any warning as the header hides.
    await childFrame.evaluate(() => parent.postMessage({wsCompanionCompact:'agent-state',
      rid:location.pathname.split('/').pop(),status:'running',process:true,running:true,canControl:true},location.origin));
    await page.locator('#studioAgentInterrupt').click();
    await page.locator('.d-hold-reject-badge').waitFor();
    // The retained fixture has no real agent process. Supply its active idle
    // state through the same trusted iframe message boundary as layout().
    await childFrame.evaluate(() => parent.postMessage({wsCompanionCompact:'agent-state',
      rid:location.pathname.split('/').pop(),status:'idle',process:true,running:false,canControl:true},location.origin));
    await page.waitForFunction(()=>document.querySelector('#studioAgentStatus').dataset.state==='idle');
    assert.equal(await page.locator('.d-hold-reject-badge').count(),0);
    assert.equal(await page.locator('#studioAgentInterrupt').isVisible(),false);
    assert.equal(posts.some(url=>url.endsWith('/interrupt')),false);
    // A parked child keeps its composer mounted while its process is stopped.
    // Capture must still stage directly through the existing attach-ref path.
    await childFrame.evaluate(() => parent.postMessage({wsCompanionCompact:'agent-state',
      rid:location.pathname.split('/').pop(),status:'idle',process:false,running:false,canControl:true},location.origin));
    await page.waitForFunction(()=>document.querySelector('#studioAgentStatus').dataset.state==='stopped');
    for (const hide of [false,true]) {
      const tokenCount = ((await composer.inputValue()).match(/\[Image #\d+\]/g) || []).length;
      const oldBanner=await page.locator('#studioBanner').textContent();
      const upload = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/studio/capture') && r.request().method()==='POST');
      const fallback = page.waitForFunction(oldBanner => !!document.querySelector('#studioCapturePreview') ||
        document.querySelector('#studioBanner')?.textContent !== oldBanner, oldBanner).then(()=>null);
      // Consume completion rejection before awaiting actionability: a blocked
      // click must not leave the response waiter rejected without a handler.
      const completion=Promise.race([upload,fallback]).then(response=>({response}),error=>({error}));
      let response;
      try {
        if (hide) {
          await page.locator('#btnQuadCaptureMenu').click({timeout:8000});
          await page.locator('#btnQuadCaptureNoProps').click({timeout:8000});
        } else await page.locator('#btnQuadCapture').click({timeout:8000});
        const outcome=await completion;
        if (outcome.error) throw outcome.error;
        response=outcome.response;
        assert.ok(response,'expected upload, got preview/error');
      } catch(error) {
        const diagnostic=await captureDiagnostic();
        if (shots) {
          fs.mkdirSync(shots,{recursive:true});
          await page.screenshot({path:path.join(shots,'phase3-capture-failure.png'),animations:'disabled',timeout:8000}).catch(()=>{});
        }
        throw new Error('manual capture did not complete: '+JSON.stringify(diagnostic)+'; '+error.message);
      }
      assert.equal(response.status(), 200);
      const result=await response.json();
      assert.equal(result.hide_props, hide);
      await png(result);
      await page.waitForFunction(() => document.querySelector('#studioChat').contentDocument.querySelector('#ctext').value.includes('[Image #'));
      await page.waitForFunction(n => (document.querySelector('#studioChat').contentDocument.querySelector('#ctext').value.match(/\[Image #\d+\]/g) || []).length === n+1, tokenCount);
      assert.match(await composer.inputValue(), /Review this pose without sending\.[\s\S]*\[Image #\d+\]/);
      await page.waitForFunction(()=>!document.querySelector('#btnQuadCapture').disabled);
      assert.equal(await page.locator('#studioCapturePreview').isVisible(), false, 'stopped chat stages capture without fallback preview');
      assert.deepEqual(await snapshot(), before, 'capture restores props and camera and preserves draft');
    }
    // A hidden real chat frame is unavailable to the capture controller. Keep
    // its composer mounted and restore the exact hidden state after fallback.
    const wasHidden=await page.locator('#studioChat').evaluate(frame=>frame.hidden);
    const staged=await composer.inputValue();
    try {
      await page.locator('#studioChat').evaluate(frame=>{frame.hidden=true;});
      for (const hide of [false,true]) {
        const count=posts.filter(url=>new URL(url).pathname.endsWith('/studio/capture')).length;
        if (hide) {
          await page.locator('#btnQuadCaptureMenu').click();
          await page.locator('#btnQuadCaptureNoProps').click();
        } else await page.locator('#btnQuadCapture').click();
        await page.locator('#studioCapturePreview').waitFor();
        assert.equal(posts.filter(url=>new URL(url).pathname.endsWith('/studio/capture')).length,count,'unavailable chat previews locally without uploading');
        assert.equal(await composer.inputValue(),staged,'fallback leaves composer unchanged');
        const href=await page.locator('#studioCaptureDownload').getAttribute('href');
        assert.ok(href?.startsWith('blob:'));
        const download=page.waitForEvent('download');
        await page.locator('#studioCaptureDownload').click();
        const file=await download;
        assert.equal(await file.failure(), null);
        assert.equal(file.suggestedFilename(),hide?'studio-4-view-no-props.png':'studio-4-view.png');
        const downloaded=fs.readFileSync(await file.path());
        assert.ok(downloaded.length>100);
        assert.equal(downloaded.subarray(0,8).toString('hex'),'89504e470d0a1a0a');
        assert.equal(downloaded.readUInt32BE(16),1024);
        assert.equal(downloaded.readUInt32BE(20),1024);
        await page.keyboard.press('Escape');
        await page.locator('#studioCapturePreview').waitFor({state:'detached'});
        assert.deepEqual(await snapshot(),before,'fallback restores props and camera and preserves draft');
      }
    } finally {
      await page.locator('#studioChat').evaluate((frame,hidden)=>{frame.hidden=hidden;},wasHidden);
    }
    for (const hide of [false,true]) {
      const response=await page.request.get(bridge+'/?hide_props='+hide, {timeout:60000});
      assert.equal(response.status(),200,await response.text());
      const result=await response.json();
      assert.equal(result.connected,true); assert.equal(result.hide_props,hide);
      await png(result); // Go also decodes the complete stored PNG.
      assert.deepEqual(await snapshot(),before);
      const count=posts.filter(url=>url.includes('/studio/capture')).length;
      await page.request.get(bridge+'/replay?id='+result.capture_id);
      await page.request.get(bridge+'/replay?id=phase3-expired&stale=1');
      // A new valid capture is an SSE ordering barrier behind both ignored events.
      const barrier=await page.request.get(bridge+'/?hide_props=false', {timeout:60000});
      assert.equal(barrier.status(),200); assert.equal((await barrier.json()).captured,true);
      assert.equal(posts.filter(url=>url.includes('/studio/capture')).length,count+1,'stale/duplicate commands never upload again');
    }
    // Labels are excluded by the Go bridge's decoded-pixel motion checks.
    const sequence = async (query, view, count, width) => {
      const response=await page.request.get(bridge+'/?'+query,{timeout:60000});
      assert.equal(response.status(),200,await response.text());
      const result=await response.json();
      assert.equal(result.connected,true); assert.equal(result.captured,true);
      assert.equal(result.mode,'sequence'); assert.equal(result.view,view);
      assert.equal(result.frame_count,count);
      assert.ok(Array.isArray(result.frame_times_s));
      assert.equal(result.frame_times_s.length,count);
      assert.ok(result.frame_times_s.every(Number.isFinite));
      assert.equal(result.width,width); assert.equal(result.height,1008);
      await png(result);
      return result;
    };
    assert.equal(await page.evaluate(()=>window.WsCompanion._rigStudio.state.playing),false);
    const paused=await sequence('frames=4&view=front_side&hide_props=true','front_side',4,2048);
    assert.equal(paused.hide_props,true);
    assert.ok(new Set(paused.frame_times_s).size>1);
    assert.deepEqual(await snapshot(),before,'sequence preserves camera, props, draft, bone, clip and playhead');
    const trace = async (query, mode, view, count, width, height) => {
      const state = await snapshot();
      const playing = await page.evaluate(()=>window.WsCompanion._rigStudio.state.playing);
      const response = await page.request.get(bridge+'/?'+query,{timeout:120000});
      assert.equal(response.status(),200,await response.text());
      const result = await response.json();
      assert.equal(result.connected,true); assert.equal(result.captured,true);
      assert.equal(result.overlay,'skeletal_trace',JSON.stringify(result));
      assert.equal(result.mode,mode); assert.equal(result.view,view);
      assert.equal(result.frame_count,count);
      assert.equal(result.frame_times_s.length,count);
      assert.ok(result.frame_times_s.every(Number.isFinite));
      assert.equal(result.width,width); assert.equal(result.height,height);
      assert.doesNotMatch(result.note || '',/not rendered|skipped/);
      await png(result);
      assert.deepEqual(await snapshot(),state,'trace restores camera, props, draft, bone, clip and playhead');
      assert.equal(await page.evaluate(()=>window.WsCompanion._rigStudio.state.playing),playing);
    };
    await trace('frames=3&view=front_side&hide_props=true&overlay=skeletal_trace','sequence','front_side',3,1024,1488);
    await trace('frames=3&view=current&overlay=skeletal_trace&trace_steps=6&trace_bones=full','sequence','current',3,1024,1008);
    await page.locator('#btnPlay').click();
    await page.waitForFunction(()=>window.WsCompanion._rigStudio.state.playTime>0.1);
    await page.locator('#btnPlay').click();
    await page.waitForFunction(()=>!window.WsCompanion._rigStudio.state.playing);
    assert.ok((await snapshot()).playhead>0);
    await trace('overlay=skeletal_trace','single','quad',1,1024,1024);
    console.log('PASS skeletal_trace capture: front_side key / current full 6 steps / non-zero single quad; cyan + amber per tile (side tiles: near-side palette) and faint ghost decoded; state and playback restored');
    await page.locator('#btnPlay').click();
    await page.waitForFunction(()=>window.WsCompanion._rigStudio.state.playing);
    const liveBefore=await page.evaluate(()=>window.WsCompanion._rigStudio.state.playTime);
    const live=await sequence('times_sec='+encodeURIComponent(JSON.stringify([0,.5,1]))+'&view=current','current',3,1024);
    assert.deepEqual(live.frame_times_s,[0,.5,1]);
    assert.equal(await page.evaluate(()=>window.WsCompanion._rigStudio.state.playing),true);
    await page.waitForFunction(t=>window.WsCompanion._rigStudio.state.playTime!==t,liveBefore);
    await page.locator('#btnPlay').click();
    await page.waitForFunction(()=>!window.WsCompanion._rigStudio.state.playing);
    console.log('PASS sequence capture: paused dirty draft front_side 4 frames 2048x1008; live current 3 frames 1024x1008; decoded pixels vary; state restored');
    await page.locator('#btnPlay').click();
    await page.waitForFunction(()=>window.WsCompanion._rigStudio.state.playing);
    await page.evaluate(() => { const vp = document.getElementById('vp'); vp.tabIndex = -1; vp.focus(); });
    const beatBefore = await composer.inputValue();
    const beatTimeA = await page.evaluate(() => window.WsRigStudio.getState().playTime);
    await page.keyboard.press('c');
    await page.waitForFunction(before => document.querySelector('#studioChat').contentDocument.querySelector('#ctext').value !== before, beatBefore);
    const beatAfterA = await composer.inputValue();
    assert.match(beatAfterA, /\[t \d+\.\d{2}s\] $/);
    await page.waitForFunction(before => window.WsRigStudio.getState().playTime !== before, beatTimeA);
    const beatTimeB = await page.evaluate(() => window.WsRigStudio.getState().playTime);
    await page.keyboard.press('c');
    await page.waitForFunction(before => document.querySelector('#studioChat').contentDocument.querySelector('#ctext').value !== before, beatAfterA);
    const beatAfterB = await composer.inputValue();
    assert.match(beatAfterB, /\[t \d+\.\d{2}s\] \[t \d+\.\d{2}s\] $/);
    assert.notEqual(beatTimeA, beatTimeB);
    const beatBeforeCopy = beatAfterB;
    await page.keyboard.press('Control+c');
    await page.keyboard.press('Meta+c');
    assert.equal(await composer.inputValue(), beatBeforeCopy, 'Cmd/Ctrl+C must remain native copy');
    assert.equal(await page.evaluate(() => document.activeElement?.id), 'vp', 'beat insertion must not move focus into the chat iframe');
    await page.locator('#btnPlay').click();
    await page.waitForFunction(()=>!window.WsCompanion._rigStudio.state.playing);
    console.log('PASS timeline beat mention: KeyC appends two advancing [t X.XXs] marks, preserves parent focus, and ignores Cmd/Ctrl+C');
    // Real WebGL range sheets, daemon upload and the real compact composer.
    const rangeShots = shots || fs.mkdtempSync(path.join(require('node:os').tmpdir(), 'studio-range-'));
    fs.mkdirSync(rangeShots,{recursive:true});
    const focusViewport = () => page.locator('#vp').evaluate(vp=>{vp.tabIndex=-1;vp.focus();});
    const rangeRoot = () => page.locator('.rsa-range:visible').first();
    const seekRange = async t => {
      await page.evaluate(t=>{const S=window.WsCompanion._rigStudio;S.state.playTime=t;S.state.v2Total=t;S.evaluateCurrentPose();S.updateTimelineTimeReadout();S.author.time();},t);
      await page.waitForFunction(t=>Math.abs(window.WsRigStudio.getState().playTime-t)<.001,t);
      await focusViewport();
    };
    const duration = await page.evaluate(()=>{const S=window.WsCompanion._rigStudio;return S.getItemDuration(S.getSelectedItem());});
    const a = Math.floor(duration*.75*100)/100, b = Math.floor(duration*.25*100)/100;
    await seekRange(a);
    await page.keyboard.press('s');
    await page.waitForFunction(()=>!!document.querySelector('.rsa-range[data-state="start-marked"]:not([hidden])'));
    assert.equal(await rangeRoot().getAttribute('data-state'),'start-marked');
    await seekRange(b);
    await page.keyboard.press('s');
    assert.equal(await rangeRoot().getAttribute('data-state'),'range-confirmed');
    for (const part of ['[data-pin="start"]','[data-pin="end"]','.rsa-range-hint']) assert.ok(await rangeRoot().locator(part).isVisible(),part);
    const originalTheme = await page.evaluate(()=>document.documentElement.dataset.theme);
    for (const compact of [false,true]) {
      if ((await page.locator('#btnCompact').getAttribute('aria-pressed')==='true')!==compact) await page.locator('#btnCompact').click();
      for (const theme of ['dark','light']) {
        await page.evaluate(theme=>{document.documentElement.dataset.theme=theme;window.WsCompanion._rigStudio.stage.setTheme(theme);},theme);
        assert.ok(await rangeRoot().isVisible());
        const file=path.join(rangeShots,`range-${compact?'classic':'wave2'}-${theme}.png`);
        await page.screenshot({path:file,animations:'disabled'});
        console.log('Range screenshot: '+file);
      }
    }
    await page.evaluate(theme=>{document.documentElement.dataset.theme=theme;window.WsCompanion._rigStudio.stage.setTheme(theme);},originalTheme);
    const capturePosts = () => posts.filter(url=>new URL(url).pathname.endsWith('/studio/capture')).length;
    for (const n of [3,9]) {
      const count=capturePosts(), beforeText=await composer.inputValue();
      const tokens=(beforeText.match(/\[Image #\d+\]/g)||[]).length;
      const responseReady=page.waitForResponse(r=>new URL(r.url()).pathname.endsWith('/studio/capture')&&r.request().method()==='POST');
      await focusViewport();
      await page.keyboard.press(String(n));
      if(n===9) {
        assert.equal(await rangeRoot().getAttribute('data-busy'),'true');
        await page.keyboard.press('9');
      }
      const response=await responseReady;
      assert.ok(response.ok(),await response.text());
      const result=await response.json();
      assert.equal(result.frame_count,n); assert.equal(result.view,'front_side'); assert.equal(result.overlay,'skeletal_trace');
      const image=await page.request.get(new URL(result.attachment_url,page.url()).href);
      assert.ok(image.ok());
      const bytes=await image.body();
      assert.equal(bytes.subarray(0,8).toString('hex'),'89504e470d0a1a0a');
      assert.equal(bytes.readUInt32BE(16),n===9?3072:1024); assert.equal(bytes.readUInt32BE(20),1488);
      assert.ok(bytes.length<8388608);
      const mention=`[t ${b.toFixed(2)}s~${a.toFixed(2)}s (${n}분할)]`;
      await page.waitForFunction(({tokens,mention})=>{const text=document.querySelector('#studioChat').contentDocument.querySelector('#ctext').value;return (text.match(/\[Image #\d+\]/g)||[]).length===tokens+1&&text.includes(mention);},{tokens,mention});
      await page.waitForFunction(()=>[...document.querySelectorAll('.rsa-range')].every(el=>el.dataset.busy==='false'));
      const text=await composer.inputValue();
      assert.ok(text.lastIndexOf('[Image #')<text.lastIndexOf(mention),'attachment precedes range mention');
      assert.equal(capturePosts(),count+1,'one upload, including dropped pending digit');
      if(n===9) {const file=path.join(rangeShots,'range-9-contact-sheet.png');fs.writeFileSync(file,bytes);console.log('Range contact sheet: '+file);}
      console.log(`PASS range trace N=${n}: ${bytes.readUInt32BE(16)} x 1488 PNG ${bytes.length} bytes; one upload, image before ${mention}, composer retained`);
    }
    await focusViewport();
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('.rsa-range:visible').count(),0);
    const idleCount=capturePosts();
    await page.keyboard.press('1');
    // Test range modifier guards without persisting this deliberately dirty
    // fixture through the independent global Save shortcut.
    const saveDisabled = await page.locator('#btnSave').evaluate(button=>{const disabled=button.disabled;button.disabled=true;return disabled;});
    try {
      await page.keyboard.press('Meta+s'); await page.keyboard.press('Control+s');
    } finally {
      await page.locator('#btnSave').evaluate((button,disabled)=>{button.disabled=disabled;},saveDisabled);
    }
    // A subsequent handled marker is an event-order barrier for the idle keys.
    assert.equal(await page.locator('.rsa-range:visible').count(),0);
    await page.keyboard.press('s');
    assert.equal(await rangeRoot().getAttribute('data-state'),'start-marked','Escape returns to idle');
    assert.equal(capturePosts(),idleCount);
    await page.keyboard.press('Escape');
    const keys=await page.evaluate(()=>[...window.WsCompanion._rigStudio.state.items.keys()]);
    const selected=await page.evaluate(()=>window.WsRigStudio.getState().selectedKey);
    const other=keys.find(key=>key!==selected);
    if(other) {
      await seekRange(a); await page.keyboard.press('s'); await seekRange(b); await page.keyboard.press('s');
      assert.equal(await rangeRoot().getAttribute('data-state'),'range-confirmed');
      await page.evaluate(key=>window.WsRigStudio.selectClip(key),other);
      assert.equal(await page.locator('.rsa-range:visible').count(),0,'clip switch clears range');
      await page.evaluate(key=>window.WsRigStudio.selectClip(key),selected);
    } else console.log('SKIP range clip switch: fixture has only one clip; unit coverage remains');
    console.log('PASS range reset: Escape, idle digit, modified S, clip switch; no chat send');
    assert.ok(posts.every(url=>/\/studio\/(context|capture)$/.test(new URL(url).pathname)), JSON.stringify(posts));
    await page.keyboard.press('Escape');
    await composerEditor.fill('');
    await page.locator('#studioAuthoringBone').selectOption('');
    if (await page.locator('#btnCompact').getAttribute('aria-pressed') !== 'true') await page.locator('#btnCompact').click();
    await page.locator('#lane [data-at="0"]').click();
    await page.locator('#btnInspectorClose').click();
    for (const theme of ['dark','light']) {
      await page.evaluate(theme=>{document.documentElement.dataset.theme=theme;window.WsCompanion._rigStudio.stage.setTheme(theme);},theme);
      await capture(page,'phase3-'+theme+'-collapsed');
      await page.locator('#btnInspectorToggle').click();
      await capture(page,'phase3-'+theme+'-expanded');
      await page.locator('#btnInspectorClose').click();
    }
    if (shots) {
      fs.mkdirSync(shots,{recursive:true});
      const mock=await context.newPage();
      try {
        await mock.goto(pathToFileURL(path.resolve('../../../ai-docs/assets/mockups/261205/rig-studio-workflow-v1/index.html')).href);
        for (const theme of ['dark','light']) {
          await mock.evaluate(theme=>document.documentElement.dataset.theme=theme,theme);
          await mock.screenshot({path:path.join(shots,'mockup-'+theme+'.png'),animations:'disabled'});
        }
      } finally { await mock.close(); }
    }
    await page.evaluate(()=>{document.documentElement.dataset.theme='dark';window.WsCompanion._rigStudio.stage.setTheme('dark');});
    console.log('PASS Phase 3: context/draft, manual PNG composer staging and preview/download, full Go SSE capture, replay/stale guards, restored stage, final screenshots');
  } finally { page.off('request',watch); }
}
module.exports={phase3Regressions};
