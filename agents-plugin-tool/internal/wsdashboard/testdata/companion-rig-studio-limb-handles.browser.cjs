'use strict';
const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, pack] = process.argv.slice(2);
// CSS pixels for hit testing/sizing; metres for world-space lock checks.
const SIZE_TOLERANCE_PX = 1, LOCK_TOLERANCE_M = 1e-6, MIN_MOVE_M = 1e-4;
(async () => {
  const browser = await chromium.launch({headless:true, args:['--use-gl=angle','--use-angle=swiftshader','--enable-unsafe-swiftshader','--ignore-gpu-blocklist']});
  const page = await browser.newPage({viewport:{width:1440,height:900}});
  page.setDefaultTimeout(process.env.CI ? 60000 : 20000);
  const errors = [];
  // This fixture has no agent backend. Keep its unrelated chat iframe inert.
  await page.route('**/api/companion/studio/session', route => route.fulfill({json:{reply_id:'',frame_url:'about:blank'}}));
  await page.route('**/api/companion/studio/context', route => route.fulfill({json:{}}));
  page.on('pageerror', error => errors.push(String(error)));
  page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()); });
  const debug = () => page.evaluate(() => window.WsRigStudio.getStageDebug());
  const draft = () => page.evaluate(() => window.WsCompanion._rigStudio.author.getDraftPoseState());
  const document = () => page.evaluate(() => {
    const S = window.WsCompanion._rigStudio, item = S.getSelectedItem();
    return (S.author.getPreviewAsset(item) || item.v2Asset).document;
  });
  const waitHandles = predicate => page.waitForFunction(predicate);
  const handle = async (id, part) => {
    const handles = (await debug()).limbHandles.handles;
    const h = handles.find(h => h.id === id && (!part || h.part === part));
    assert.ok(h?.screen, JSON.stringify(handles));
    return h.screen;
  };
  const focus = side => page.evaluate(side => window.WsCompanion._rigStudio.author.limbs.focus(side), side);
  const openClip = async key => {
    await page.locator(`[data-deck-key="${key}"]`).click();
    await page.waitForFunction(key => { const S = window.WsCompanion._rigStudio;
      return S.state.selectedKey === key && S.getSelectedItem()?.v2Asset?.document.key === key;
    }, key);
    // Cue selection owns the classic gizmo layer. Clear it to manipulate live FK-derived limbs.
    if (await page.evaluate(() => window.WsCompanion._rigStudio.author.getSelection().kind === 'cue')) await page.keyboard.press('Escape');
    await page.waitForFunction(() => window.WsRigStudio.getStageDebug().limbHandles?.visible);
    await page.evaluate(() => window.WsCompanion._rigStudio.author.setAutoKey(false));
  };
  // Find the rendered wrist mesh at its projected debug point, avoiding private entry indices.
  const rememberWrist = () => page.evaluate(() => {
    const S = window.WsCompanion._rigStudio, {THREE, scene, camera, renderer} = S.stage.getCaptureInputs();
    const p = S.stage.getDebugState().limbHandles.handles.find(h => h.id === 'wrist:left').screen;
    const rect = renderer.domElement.getBoundingClientRect(), root = scene.getObjectByName('ws-rig-studio-limb-handles');
    let nearest, distance = Infinity;
    root.traverse(mesh => {
      if (!mesh.isMesh || !mesh.visible || mesh.userData.gizmo !== 'limb') return;
      const v = mesh.getWorldPosition(new THREE.Vector3()).project(camera);
      const d = Math.hypot(rect.left + (v.x + 1) * rect.width / 2 - p.x, rect.top + (1 - v.y) * rect.height / 2 - p.y);
      if (d < distance) { nearest = mesh; distance = d; }
    });
    if (distance > 1) throw Error('wrist mesh does not match debug projection: ' + distance);
    window.__limbWrist = nearest;
  });
  const wristWorld = () => page.evaluate(() => {
    const {THREE} = window.WsCompanion._rigStudio.stage.getCaptureInputs();
    return window.__limbWrist.getWorldPosition(new THREE.Vector3()).toArray();
  });
  const startDrag = async (keys = []) => {
    // Clip switches and orbit changes schedule a render. Target the settled rendered mesh.
    await page.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
    await rememberWrist();
    const before = await wristWorld(), p = await handle('wrist:left', 'wrist');
    await page.mouse.move(p.x, p.y);
    await page.mouse.down();
    for (const key of keys) await page.keyboard.down(key);
    await page.mouse.move(p.x - 24, p.y + 19, {steps:8});
    await page.waitForFunction(() => window.WsRigStudio.getStageDebug().limbHandles.dragging === 'wrist:left');
    return {before, after:await wristWorld()};
  };
  const finishDrag = async (keys = []) => {
    await page.mouse.up();
    for (const key of keys.slice().reverse()) await page.keyboard.up(key);
    await page.waitForFunction(() => !window.WsRigStudio.getStageDebug().limbHandles.dragging);
  };
  try {
    await page.goto(base + '/companion/studio?pack=' + pack);
    // The spinner clears before authoring boot selects the clip and replaces the deck.
    await page.waitForFunction(() => {
      const S = window.WsCompanion?._rigStudio, d = window.WsRigStudio?.getStageDebug();
      return d?.ready && document.querySelector('#vpLoading')?.hidden &&
        S?.state.selectedKey === 'limb_fk' && S.getSelectedItem()?.v2Asset?.document.key === 'limb_fk' &&
        document.querySelector('[data-deck-key="limb_fk"].rs-sel') &&
        d.calibration?.framesPending === 0 && !d.rafActive;
    });
    await openClip('limb_fk');
    await page.evaluate(() => { const l = window.WsCompanion._rigStudio.author.limbs; l.handFocus(null); l.focus(null); l.setFingers(false); });
    await waitHandles(() => window.WsRigStudio.getStageDebug().limbHandles.handles.length === 2);
    let h = (await debug()).limbHandles.handles;
    assert.deepEqual(h.map(h => [h.id,h.part]).sort(), [['wrist:left','dot'],['wrist:right','dot']]);
    await focus('left');
    await waitHandles(() => window.WsRigStudio.getStageDebug().limbHandles.focus === 'left');
    h = (await debug()).limbHandles.handles;
    for (const id of ['wrist:left','elbow:left','swivel:left','palm:left']) assert.ok(h.some(h => h.id === id), id);
    assert.deepEqual(h.filter(h => h.side === 'right').map(h => h.part), ['dot']);
    const right = await handle('wrist:right');
    await page.mouse.click(right.x, right.y);
    await waitHandles(() => window.WsRigStudio.getStageDebug().limbHandles.focus === 'right');
    assert.deepEqual((await debug()).limbHandles.handles.filter(h => h.side === 'left').map(h => h.part), ['dot']);
    console.log('PASS disclosure: unfocused dots, focused arm set, real right-dot click');

    await focus('left');
    await page.evaluate(() => { const l = window.WsCompanion._rigStudio.author.limbs; l.setFingers(true); l.handFocus(null); l.focus('left'); });
    await waitHandles(() => !window.WsRigStudio.getStageDebug().limbHandles.handles.some(h => h.part === 'tip'));
    await page.evaluate(() => window.WsCompanion._rigStudio.author.limbs.handFocus('left'));
    await waitHandles(() => window.WsRigStudio.getStageDebug().limbHandles.handles.filter(h => h.part === 'tip').length === 5);
    assert.deepEqual((await debug()).limbHandles.handles.filter(h => h.part === 'tip').map(h => h.id).sort(),
      ['index','little','middle','ring','thumb'].map(f => 'tip:left:' + f));
    await page.locator('#stripFingers').click();
    await waitHandles(() => !window.WsRigStudio.getStageDebug().limbHandles.handles.some(h => h.part === 'tip'));
    assert.equal(await page.locator('#stripFingers').getAttribute('aria-pressed'), 'false');
    console.log('PASS fingertips: hand focus AND toggle, five tips, UI toggle off');

    await rememberWrist();
    const size = () => page.evaluate(() => {
      const S = window.WsCompanion._rigStudio, {THREE, camera, renderer} = S.stage.getCaptureInputs(), mesh = window.__limbWrist;
      mesh.geometry.computeBoundingSphere();
      const center = mesh.getWorldPosition(new THREE.Vector3()), radius = mesh.geometry.boundingSphere.radius * mesh.getWorldScale(new THREE.Vector3()).x;
      const up = new THREE.Vector3(0,1,0).applyQuaternion(camera.quaternion).multiplyScalar(radius);
      const a = center.clone().add(up).project(camera), b = center.clone().sub(up).project(camera);
      return {px:Math.hypot((a.x-b.x)*renderer.domElement.clientWidth/2,(a.y-b.y)*renderer.domElement.clientHeight/2),
        worldRadius:radius, distance:camera.position.distanceTo(center)};
    });
    const near = await size();
    const rendered = (await debug()).renderCount;
    await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio, {camera, orbit} = S.stage.getCaptureInputs();
      camera.position.sub(orbit.target).multiplyScalar(1.7).add(orbit.target); orbit.update(); S.stage.markActive();
    });
    await page.waitForFunction(n => window.WsRigStudio.getStageDebug().renderCount > n, rendered);
    const far = await size();
    assert.ok(far.distance > near.distance * 1.4, JSON.stringify({near,far}));
    assert.ok(far.worldRadius > near.worldRadius * 1.4, JSON.stringify({near,far}));
    assert.ok(Math.abs(near.px - 16) <= SIZE_TOLERANCE_PX && Math.abs(far.px - near.px) <= SIZE_TOLERANCE_PX, JSON.stringify({near,far}));
    console.log('PASS screen sizing: projected mesh diameter 16px ±1 at camera distances ×1.7');

    const beforeOrbit = (await debug()).renderCount;
    await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio, {THREE,camera,orbit} = S.stage.getCaptureInputs();
      // An oblique camera distinguishes the free camera plane from the world XY lock plane.
      camera.position.sub(orbit.target).applyAxisAngle(new THREE.Vector3(0,1,0), .45).add(orbit.target);
      orbit.update(); S.stage.markActive();
    });
    await page.waitForFunction(n => window.WsRigStudio.getStageDebug().renderCount > n, beforeOrbit);
    const original = await document();
    let drag = await startDrag();
    const forward = await page.evaluate(() => { const {THREE,camera} = window.WsCompanion._rigStudio.stage.getCaptureInputs(); return camera.getWorldDirection(new THREE.Vector3()).toArray(); });
    let delta = drag.after.map((v,i) => v-drag.before[i]);
    assert.ok(Math.hypot(...delta) > MIN_MOVE_M, JSON.stringify(drag));
    assert.ok(Math.abs(delta[2]) > MIN_MOVE_M, 'oblique free drag must move world Z');
    assert.ok(Math.abs(delta.reduce((s,v,i) => s+v*forward[i],0)) <= LOCK_TOLERANCE_M, JSON.stringify({delta,forward}));
    assert.equal(await page.locator('[data-rsa-direct-status]').getAttribute('data-lock'), 'free');
    await finishDrag();
    const fkDraft = await draft(), fkDocument = await document();
    assert.ok(fkDraft.dirty && fkDraft.deltas.some(d => /^\/steps\//.test(d.path) && typeof d.after === 'number' && d.after !== d.before), JSON.stringify(fkDraft));
    assert.ok(fkDocument.steps.some(s => s[0] === 'bone' && s[1] === 'leftUpperArm'), JSON.stringify(fkDocument));
    assert.equal(fkDocument.steps.filter(s => s[0] === 'ik').length, 0);
    assert.notDeepEqual(fkDocument, original);
    console.log('PASS free drag/FK: camera-plane wrist target, Draft bone deltas, no ik');

    let semanticBase;
    for (const [keys, lock, fixed] of [[['x'],'axis-x',[1,2]],[['Shift','z'],'plane-z',[2]]]) {
      semanticBase = await document();
      drag = await startDrag(keys);
      delta = drag.after.map((v,i) => v-drag.before[i]);
      assert.ok(Math.hypot(...delta) > MIN_MOVE_M, JSON.stringify({lock,drag}));
      for (const i of fixed) assert.ok(Math.abs(delta[i]) <= LOCK_TOLERANCE_M, JSON.stringify({lock,delta}));
      const chip = page.locator('[data-rsa-direct-status]');
      assert.equal(await chip.getAttribute('data-lock'), lock);
      assert.equal(await chip.getAttribute('data-handle'), 'wrist:left');
      assert.equal(await chip.isVisible(), true);
      await finishDrag(keys);
    }
    console.log('PASS locks: held X world axis, Shift+Z XY plane, matching visible status chip');

    const beforeCancel = await draft(), docBeforeCancel = await document();
    await startDrag();
    assert.notDeepEqual(await document(), docBeforeCancel, 'fixture reached a changed preview before Escape');
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => !window.WsRigStudio.getStageDebug().limbHandles.dragging);
    await page.mouse.up();
    assert.deepEqual(await draft(), beforeCancel, 'Escape restores existing Draft');
    assert.deepEqual(await document(), docBeforeCancel, 'Escape restores overlay document');
    console.log('PASS Escape: changed in-flight preview cancelled without changing Draft');

    await page.locator('#stripCommitIKCue').click();
    const semantic = await document();
    assert.equal(semantic.steps.filter(s => s[0] === 'ik').length, 1);
    assert.deepEqual(semantic.steps.filter(s => s[0] !== 'ik'), semanticBase.steps,
      'semantic conversion removes the latest transaction FK while preserving earlier edits');
    console.log('PASS Commit as IK cue: one semantic ik, transaction FK removed');

    await openClip('limb_ik');
    await focus('left');
    await waitHandles(() => window.WsRigStudio.getStageDebug().limbHandles.focus === 'left');
    const ownedBefore = await document();
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.author.limbs.state().handles.find(h => h.id === 'wrist:left').owner), 'cue');
    await startDrag();
    await finishDrag();
    const ownedAfter = await document();
    assert.equal(ownedAfter.steps.filter(s => s[0] === 'ik').length, 1);
    assert.notDeepEqual(ownedAfter.steps.find(s => s[0] === 'ik')[2], ownedBefore.steps.find(s => s[0] === 'ik')[2]);
    assert.equal(ownedAfter.steps.filter(s => ['bone','pose'].includes(s[0])).length, 0);
    console.log('PASS own-steps ownership: existing ik target retargeted, no FK added');

    await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio;
      S.author.gizmoSelect({kind:'bone',bone:'hips'});
    });
    await page.keyboard.press('w');
    assert.equal((await debug()).transformAxes.visible, false);
    await page.keyboard.press('t');
    await page.waitForFunction(() => window.WsRigStudio.getStageDebug().transformAxes.visible);
    assert.equal((await debug()).transformAxes.enabled, true);
    await page.keyboard.press('t');
    await page.waitForFunction(() => !window.WsRigStudio.getStageDebug().transformAxes.visible);
    console.log('PASS TransformControls: hidden by default, real T reveals and hides');

    // Classic hips direct-drag cancellation traverses the real stage -> workspace callbacks.
    for (const autoKey of [false, true]) {
      await page.evaluate(on => window.WsCompanion._rigStudio.author.setAutoKey(on), autoKey);
      await page.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
      const before = {draft:await draft(), document:await document(),
        clip:await page.evaluate(() => window.WsCompanion._rigStudio.getSelectedItem().clip)};
      const marker = await page.evaluate(() => {
        const {THREE,scene,camera,renderer} = window.WsCompanion._rigStudio.stage.getCaptureInputs();
        let hips;
        scene.traverse(mesh => { if (mesh.visible && mesh.userData.gizmo === 'bone' && mesh.userData.bone === 'hips') hips = mesh; });
        if (!hips) throw Error('selected hips marker missing');
        const v = hips.getWorldPosition(new THREE.Vector3()).project(camera), r = renderer.domElement.getBoundingClientRect();
        return {x:r.left+(v.x+1)*r.width/2,y:r.top+(1-v.y)*r.height/2};
      });
      await page.mouse.move(marker.x, marker.y); await page.mouse.down();
      await page.mouse.move(marker.x + 22, marker.y - 12, {steps:4});
      assert.notDeepEqual(await document(), before.document, 'hips drag reached a changed authoring preview');
      await page.keyboard.press('Escape'); await page.mouse.up();
      assert.deepEqual(await draft(), before.draft, 'hips Escape restores Draft; Auto-Key=' + autoKey);
      assert.deepEqual(await document(), before.document, 'hips Escape restores overlay');
      assert.deepEqual(await page.evaluate(() => window.WsCompanion._rigStudio.getSelectedItem().clip), before.clip, 'hips Escape preserves clip');
    }
    await page.evaluate(() => window.WsCompanion._rigStudio.author.setAutoKey(false));
    console.log('PASS classic hips Escape: exact Draft and clip restoration with Auto-Key off/on');

    const rotation = side => page.evaluate(side => window.WsCompanion._rigStudio.author.limbs.state().handles.find(h => h.id === 'palm:' + side).rotation, side);
    const relative = (a,b) => {
      const [x,y,z,w] = a, [X,Y,Z,W] = b;
      return [X*w-W*x-Y*z+Z*y,Y*w-W*y-Z*x+X*z,Z*w-W*z-X*y+Y*x,W*w+X*x+Y*y+Z*z];
    };
    const angle = (a,b) => 2*Math.acos(Math.min(1,Math.abs(relative(a,b)[3])));
    const settle = () => page.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
    for (const side of ['left','right']) {
      await openClip('limb_fk');
      await page.evaluate(side => {
        const S = window.WsCompanion._rigStudio, {THREE,camera,orbit,humanoid} = S.stage.getCaptureInputs();
        S.author.gizmoSelect({kind:'none'}); S.author.limbs.setFingers(false); S.author.limbs.focus(side);
        const wrist = humanoid.getNormalizedBoneNode(side+'Hand').getWorldPosition(new THREE.Vector3());
        const elbow = humanoid.getNormalizedBoneNode(side+'LowerArm').getWorldPosition(new THREE.Vector3());
        orbit.target.copy(wrist); camera.position.copy(wrist).addScaledVector(wrist.clone().sub(elbow).normalize(),-.8);
        orbit.update(); S.stage.markActive();
      },side);
      await settle();
      const initial = await rotation(side), axes = [];
      for (const [dx,dy] of [[18,0],[0,18]]) {
        await settle();
        const p = await handle('palm:'+side,'tilt');
        await page.mouse.click(p.x,p.y);
        assert.ok(angle(initial,await rotation(side)) < 1e-6,'stationary palm press');
        await page.mouse.move(p.x,p.y); await page.mouse.down();
        await page.mouse.move(p.x+dx,p.y+dy,{steps:6});
        assert.equal((await debug()).limbHandles.dragging,'palm:'+side);
        assert.ok((await debug()).limbHandles.status.startsWith('tilt|'));
        const v = relative(initial,await rotation(side)).slice(0,3), n = Math.hypot(...v);
        assert.ok(n > .01,'nonzero tilt'); axes.push(v.map(x => x/n));
        await page.keyboard.press('Escape'); await page.mouse.up();
      }
      const [a,b] = axes;
      assert.ok(Math.hypot(a[1]*b[2]-a[2]*b[1],a[2]*b[0]-a[0]*b[2],a[0]*b[1]-a[1]*b[0]) > .8,JSON.stringify(axes));
      console.log('PASS head-on palm tilt '+side+': independent horizontal/vertical axes, stationary press unchanged');
      await settle();
      const p = await handle('palm:'+side,'roll'), c = await handle('palm:'+side,'tilt');
      const r = Math.hypot(p.x-c.x,p.y-c.y), start = Math.atan2(p.y-c.y,p.x-c.x);
      await page.mouse.move(p.x,p.y); await page.mouse.down();
      let previous = await rotation(side), emitted = 0;
      for (let i=1;i<=16;i++) {
        const t = start+i*.04;
        await page.mouse.move(c.x+r*Math.cos(t),c.y+r*Math.sin(t));
        const q = await rotation(side);
        assert.ok(angle(previous,q) < .2,'bounded roll step');
        if ((await debug()).limbHandles.dragging) {
          assert.ok((await debug()).limbHandles.status.startsWith('roll|'));
          // A valid press angle accumulates the few pixels needed to cross the drag threshold.
          if (!emitted) assert.ok(angle(initial,q) < .15,'first emitted roll near zero');
          emitted++;
        }
        previous = q;
      }
      assert.ok(emitted > 2 && angle(initial,previous) > .01,'roll changes hand');
      await page.keyboard.press('Escape'); await page.mouse.up();
      console.log('PASS head-on palm roll '+side+': near-zero first move, bounded consecutive pointer samples');
      await page.evaluate(side => {
        const S = window.WsCompanion._rigStudio, {THREE,camera,orbit,humanoid} = S.stage.getCaptureInputs();
        const wrist = humanoid.getNormalizedBoneNode(side+'Hand').getWorldPosition(new THREE.Vector3());
        orbit.target.copy(wrist); camera.position.copy(wrist).add(new THREE.Vector3(0,0,.8));
        orbit.update(); S.author.limbs.handFocus(side); S.author.limbs.setFingers(true); S.stage.markActive();
      },side);
      for (const [finger,target] of [['index','palm'],['index','behind'],['thumb','across']]) {
        await settle();
        const id = 'tip:'+side+':'+finger, tip = await handle(id);
        const end = await page.evaluate(({side,target}) => {
          const S = window.WsCompanion._rigStudio, {THREE,camera,renderer} = S.stage.getCaptureInputs();
          const hs = S.author.limbs.state().handles, pos = id => new THREE.Vector3(...hs.find(h => h.id === id).position);
          const wrist = pos('wrist:'+side), v = target === 'across' ? pos('tip:'+side+':little') : wrist.clone();
          if (target === 'behind') v.add(wrist.clone().sub(pos('tip:'+side+':index')).multiplyScalar(4));
          v.project(camera); const r = renderer.domElement.getBoundingClientRect();
          return {x:r.left+(v.x+1)*r.width/2,y:r.top+(1-v.y)*r.height/2};
        },{side,target});
        const before = await document();
        await page.mouse.move(tip.x,tip.y); await page.mouse.down();
        await page.mouse.move(end.x,end.y,{steps:16});
        assert.equal((await debug()).limbHandles.dragging,id);
        await finishDrag();
        const after = await document(), state = await draft(), prefix = side+finger[0].toUpperCase()+finger.slice(1);
        assert.notDeepEqual(after,before);
        assert.ok(after.steps.some(s => s[0] === 'bone' && s[1].startsWith(prefix)));
        assert.ok(state.dirty && state.deltas.some(d => typeof d.after === 'number'));
        const unrelated = doc => doc.steps.filter(s => !(s[0] === 'bone' && s[1].startsWith(prefix)));
        assert.deepEqual(unrelated(after),unrelated(before),'finger drag preserves unrelated steps');
        for (const s of after.steps.filter(s => s[0] === 'bone')) for (const v of s.slice(2,5)) assert.ok(Number.isFinite(v));
        assert.equal(after.steps.filter(s => s[0] === 'ik').length,0);
        assert.deepEqual(errors,[]);
        console.log('PASS fingertip '+side+' '+finger+' '+target+': finite Draft bone deltas, no browser errors');
      }
    }
    // The page bundle does not expose anatomical angle decoders; unit tests carry joint bounds.
    await focus('left');

    const fallbackDocument = await document();
    const fallbackPose = await page.evaluate(() => window.WsCompanion._rigStudio.stage.getHumanoidPose());
    const missingRotation = await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio, {humanoid} = S.stage.getCaptureInputs();
      const original = humanoid.getNormalizedBoneNode.bind(humanoid);
      window.__missingFinger = original('leftLittleDistal');
      // Simulate an incomplete avatar chain at the real stage adapter, leaving all other bones intact.
      humanoid.getNormalizedBoneNode = name => name === 'leftLittleDistal' ? null : original(name);
      S.author.limbs.handFocus('left'); S.author.limbs.setFingers(true);
      return window.__missingFinger.quaternion.toArray();
    });
    await waitHandles(() => window.WsRigStudio.getStageDebug().limbHandles.handles.filter(h => h.part === 'tip').length === 4);
    const fallback = await page.evaluate(() => window.WsCompanion._rigStudio.author.limbs.state().handles.find(h => h.id === 'tip:left:little'));
    assert.equal(fallback.available, false);
    assert.equal((await debug()).limbHandles.handles.some(h => h.id === 'tip:left:little'), false);
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.author.limbs.begin('tip:left:little')), false);
    assert.deepEqual(await document(), fallbackDocument, 'missing chain leaves authored document intact');
    assert.deepEqual(await page.evaluate(() => window.__missingFinger.quaternion.toArray()), missingRotation,
      'missing finger keeps its FK rotation');
    delete fallbackPose.leftLittleDistal; // The adapter no longer reports the stubbed missing bone.
    assert.deepEqual(await page.evaluate(() => window.WsCompanion._rigStudio.stage.getHumanoidPose()), fallbackPose,
      'missing chain preserves evaluated FK pose');
    assert.deepEqual(errors, [], 'no pageerror or console errors, including missing-chain fallback');
    console.log('PASS fallback: missing distal disables one chain, four remaining tips render, no browser errors');
  } catch (error) {
    console.error('Selected:', await page.evaluate(() => { const S = window.WsCompanion._rigStudio, i = S.getSelectedItem(); return {key:S.state.selectedKey,kind:i?.kind,clip:i?.clip,hasAsset:!!i?.v2Asset,readOnly:i?.readOnly,banner:document.querySelector('#studioBanner')?.textContent}; }));
    console.error('Stage:', JSON.stringify(await debug()));
    console.error('Draft:', JSON.stringify(await draft()));
    console.error('Browser errors:', JSON.stringify(errors));
    throw error;
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
