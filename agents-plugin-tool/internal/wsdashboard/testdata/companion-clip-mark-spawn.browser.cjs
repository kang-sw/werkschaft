// Run by TestCompanionClipV2BrowserSpawn against the live Dashboard.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { captureAll } = require('./companion-clip-mark-spawn-qa.cjs');

const [base, shots, packID, mockup, control] = process.argv.slice(2);

function trackErrors(page, errors) {
  page.on('pageerror', error => errors.push('page: ' + error.message));
  page.on('console', message => {
    if (message.type() === 'error') errors.push('console: ' + message.location().url + ' ' + message.text());
  });
  page.on('response', response => {
    if (response.status() >= 400) errors.push('HTTP ' + response.status() + ' ' + new URL(response.url()).pathname);
  });
}

// Exposes the live rig, scene and hand bones, and records spawn samples while
// the script's palm sticker is visible.
async function installProbe(page) {
  await page.evaluate(() => {
    const C = window.WsCompanion;
    const q = window.qa = { samples: [], last: null };
    const createClipRig = C.createClipRig;
    C.createClipRig = (engine, options) => {
      const { vrm, scene, THREE } = options;
      const v = new THREE.Vector3();
      q.scene = scene;
      q.hands = () => ({
        l: vrm.humanoid.getNormalizedBoneNode('leftHand').getWorldPosition(v).toArray(),
        r: vrm.humanoid.getNormalizedBoneNode('rightHand').getWorldPosition(v).toArray(),
      });
      const rig = createClipRig(engine, options);
      const rotation = new THREE.Quaternion();
      q.laptop = () => rig.anchorInto('laptop#top', v, rotation) ? v.toArray() : null;
      return rig;
    };
    const create = C.makeVrmRig;
    C.makeVrmRig = (pack, options) => (q.rig = create(pack, options));
    const near = (a, b) => a && b && a.every((x, i) => Math.abs(x - b[i]) < 1e-6);
    q.sprites = () => q.scene.children.filter(o => o.name === 'ws-companion-spawn' && o.visible)
      .map(o => ({ pos: o.position.toArray(), depthTest: o.material.depthTest, map: !!o.material.map, order: o.renderOrder }));
    setInterval(() => {
      const d = C.debugStage()?.vrm, sp = d?.spawns;
      if (!sp) return;
      const palm = sp.instances.find(i => i.key === 'palm'), mid = sp.instances.find(i => i.key === 'mid');
      q.last = { ids: sp.ids, ownerDespawns: sp.ownerDespawns, clip: d.activeClip?.key };
      if (!palm?.visible || !palm.resolved || !q.hands) return;
      const sprites = q.sprites();
      q.samples.push({ clipTime: d.activeClip?.time, palm: palm.position, mid: mid?.position, midVisible: !!mid?.visible,
        hands: q.hands(), palmSprite: sprites.find(s => near(s.pos, palm.position)), midSprite: sprites.find(s => near(s.pos, mid?.position)) });
    }, 60);
  });
}

async function activate(page, id, scripted) {
  await page.evaluate(({ id, scripted }) => {
    if (scripted) localStorage.removeItem('ws.companion.stateMachine.builtin.' + id);
    else localStorage.setItem('ws.companion.stateMachine.builtin.' + id, '1');
    document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { enabled: true, director: 'rules', pack: id, preset: '' } }));
  }, { id, scripted });
  await page.waitForFunction(pack => {
    const state = window.WsCompanion?.debugStage?.();
    return state?.pack === pack && state.renderer === 'vrm' && state.vrm?.loaded && state.vrm.framesRendered >= 6;
  }, id, { timeout: 35_000 });
}

const dist = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);

async function checkSpawns(page) {
  await page.waitForFunction(() => document.querySelector('.ws-companion')?.dataset.stateMachine === 'active', null, { timeout: 20_000 });
  await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.activeClip?.key === 'mark_qa', null, { timeout: 25_000 });
  await page.waitForFunction(() => window.qa.samples.length >= 8, null, { timeout: 30_000 });
  // pop() mid-clip: key on success, null for an unknown id, no change to the base clip.
  const before = await page.evaluate(() => {
    const vrm = window.WsCompanion.debugStage().vrm;
    return { clip: vrm.activeClip.key, layers: vrm.layers.map(l => l.id + ':' + l.key), phone: vrm.coLead.phoneMode };
  });
  const popped = await page.evaluate(() => ({ ok: window.qa.rig.pop({ id: 'sparkle' }), side: window.qa.rig.pop({ id: 'qa_dot', at: 'head' }),
    unknown: window.qa.rig.pop({ id: 'no_such_id' }), badAt: window.qa.rig.pop({ id: 'hearts', at: 'camera' }) }));
  assert.equal(popped.ok, 'pop:sparkle');
  assert.equal(popped.side, 'pop:qa_dot');
  assert.equal(popped.unknown, null);
  assert.equal(popped.badAt, 'pop:hearts', 'camera is not a valid anchor and falls back to head#top');
  const after = await page.evaluate(() => {
    const vrm = window.WsCompanion.debugStage().vrm;
    return { clip: vrm.activeClip?.key, layers: vrm.layers.map(l => l.id + ':' + l.key), phone: vrm.coLead.phoneMode,
      spawns: vrm.spawns.instances.filter(i => i.source === 'pop').map(i => [i.key, i.anchor, i.tail]) };
  });
  assert.equal(after.clip, before.clip, 'pop must not change the active clip');
  assert.deepEqual(after.layers, before.layers);
  assert.equal(after.phone, before.phone);
  assert.deepEqual(after.spawns.find(s => s[0] === 'pop:sparkle').slice(1), ['head#side', 'left']);
  assert.deepEqual(after.spawns.find(s => s[0] === 'pop:hearts').slice(1), ['head#top', 'center']);
  // Wait for the script's base swap, then read what was recorded on the way.
  await page.waitForFunction(() => {
    const sp = window.WsCompanion.debugStage().vrm.spawns;
    return sp.ownerDespawns >= 2 && !sp.ids.includes('palm') && !sp.ids.includes('mid');
  }, null, { timeout: 40_000 });
  const rec = await page.evaluate(() => ({ samples: window.qa.samples, last: window.qa.last,
    spawns: window.WsCompanion.debugStage().vrm.spawns, errors: window.clipTrace?.errors || [] }));
  const s = rec.samples;
  assert.ok(s.length >= 8, 'samples ' + s.length);
  const moved = Math.max(...s.map(x => dist(x.palm, s[0].palm)));
  assert.ok(moved > 0.02, 'palm sticker must follow the moving hand, moved ' + moved);
  for (const x of s) {
    assert.ok(dist(x.palm, x.hands.r) < 0.15, 'palm_r sticker strays from the right hand: ' + dist(x.palm, x.hands.r));
    assert.equal(x.palmSprite?.depthTest, true, 'scene sticker must be depth-tested');
    assert.equal(x.palmSprite.map, true);
    assert.equal(x.palmSprite.order, 0);
  }
  const mids = s.filter(x => x.mid && x.midVisible);
  assert.ok(mids.length >= 4, 'midpoint sparkle samples ' + mids.length);
  for (const x of mids) {
    const avg = x.hands.l.map((v, i) => (v + x.hands.r[i]) / 2);
    assert.ok(dist(x.mid, avg) < 0.2, 'midpoint sparkle strays from the palm midpoint: ' + dist(x.mid, avg));
    assert.equal(x.midSprite?.depthTest, false, 'presets are overlay sprites and not depth-tested');
    assert.equal(x.midSprite.order, 1000);
  }
  assert.ok(Math.max(...mids.map(x => dist(x.mid, mids[0].mid))) > 0.02, 'midpoint sparkle must follow the hands');
  assert.ok(rec.spawns.ownerDespawns >= 2, 'both script spawns are owner-despawned on the base change');
  assert.equal(rec.spawns.instances.filter(i => i.key === 'palm' || i.key === 'mid').length, 0);
  assert.ok(rec.spawns.unresolvedWarnings === 0, 'anchors resolved: ' + JSON.stringify(rec.spawns.anchors));
  console.log('clip-mark spawns follow palms (' + s.length + ' samples, moved ' + moved.toFixed(3) + ' m), depth/overlay layers, pop() and owner cleanup verified');
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const errors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
    await context.route(base + '/tracker/stores', route => route.fulfill({ json: { rev: 1, stores: [] } }));
    await context.route(base + '/favicon.ico', route => route.fulfill({ status: 204 }));
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const page = await context.newPage();
    trackErrors(page, errors);
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await installProbe(page);
    await activate(page, packID, true);
    await checkSpawns(page);
    // Keep a stable body pose while a real daemon-published SSE notification arrives.
    await page.evaluate(() => window.WsCompanion.setCoLeadBeat('working'));
    await page.waitForFunction(() => {
      const co = window.WsCompanion.debugStage().vrm.coLead;
      return co && co.laptopHidden === false && co.hasLaptopProp && window.qa.laptop()?.length === 3;
    }, null, { timeout: 25_000 });
    const snapshot = () => page.evaluate(() => {
      const d = window.WsCompanion.debugStage();
      return { clip: d.vrm.activeClip?.key, pose: document.querySelector('.ws-companion')?.dataset.pose,
        layers: d.vrm.layers.map(l => l.id + ':' + l.key) };
    });
    const beforeCue = await snapshot();
    assert.equal((await fetch(control)).status, 204);
    await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.spawns.instances
      .some(i => i.key === 'pop:mail_new' && i.visible && i.resolved), null, { timeout: 10_000 });
    const mail = await page.evaluate(() => ({
      instance: window.WsCompanion.debugStage().vrm.spawns.instances.find(i => i.key === 'pop:mail_new'),
      top: window.qa.laptop()
    }));
    assert.equal(mail.instance.anchor, 'laptop#top');
    assert.ok(mail.instance.position[1] >= mail.top[1], 'mail bubble sits above the lid-top anchor');
    assert.deepEqual(await snapshot(), beforeCue, 'SSE cue preserves the body pose and clip layers');
    console.log('SSE brain_mail_recv pops mail_new at resolved laptop#top without body changes');
    if (shots) {
      await page.evaluate(() => document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { enabled: false } })));
      await activate(page, packID, false);
      await captureAll({ browser, context, page, shots, mockup, errors });
    }
    // Chromium reports the intentional 404s of a missing favicon only; none are expected here.
    assert.deepEqual(errors, []);
  } catch (error) {
    if (errors.length) console.error('Browser errors:', errors);
    throw error;
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
