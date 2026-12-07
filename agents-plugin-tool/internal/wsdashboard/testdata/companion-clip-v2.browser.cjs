// Run by TestCompanionClipV2Browser against the live Dashboard and Rig Studio.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots, vrm0ID, vrm1ID] = process.argv.slice(2);
const v2Key = 'preview_qa';
const v1Key = 'legacy_qa';
const v2 = {
  schema: 'ws-companion-clip/v2', key: v2Key, dur: 2.74, loop: [0.85, 2.2],
  steps: [['at', 0], ['blend', 'std:motion/phone_check', { dur: 2.74 }]],
};
const v1 = {
  schema: 'ws-companion-clip/v1', key: v1Key, duration_s: 2, loop: false,
  keyframes: [{ t: 0 }, { t: 0.5, head: { yaw_deg: 22 } }, { t: 2, head: { yaw_deg: 22 } }],
};

async function stageClips(page, id) {
  return page.evaluate(async ({ id, v1, v2 }) => {
    const parent = '/api/companion/packs';
    const root = parent + '/' + id;
    async function request(url, options) {
      const res = await fetch(url, options);
      if (!res.ok) throw new Error(res.status + ' ' + url + ' ' + await res.text());
      return res;
    }
    const { packs } = await (await request(parent)).json();
    let rev = packs.find(p => p.id === id).rev;
    const save = async (dir, clip, entry) => {
      const response = await request(root + '/' + dir + '/' + clip.key, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'If-Match': '"' + rev + '"' },
        body: JSON.stringify({ clip, entry }),
      });
      rev = (await response.json()).pack.rev;
    };
    await save('clips', v1, { key: v1.key, kind: 'clip', file: 'clips/' + v1.key + '.clip.json', expose_to_agent: true });
    await save('clips-v2', v2, { key: v2.key, expose: true });
    const read = (file) => request(root + '/' + file + '?rev=' + rev);
    const raw = await (await read('clips-v2/' + v2.key + '.clip2.json')).text();
    const manifest = await (await read('pack.json')).json();
    return { raw, section: manifest.clips_v2 };
  }, { id, v1, v2 });
}

function trackErrors(page, label, errors) {
  page.on('pageerror', error => errors.push(label + ' page: ' + error.message));
  page.on('console', message => {
    if (message.type() === 'error') errors.push(label + ' console: ' + message.location().url + ' ' + message.text());
  });
  page.on('response', response => {
    if (response.status() >= 400) errors.push(label + ' HTTP ' + response.status() + ' ' + new URL(response.url()).pathname);
  });
}

async function installRigTrace(page) {
  await page.evaluate(() => {
    const C = window.WsCompanion;
    // Stock motions are selectable by default (publishers gate automatic playback);
    // selection returns flat ref fields and never marks builtins exposed.
    const live = C.vrmVocabulary({}).gestures;
    const emptyCatalog = C.clipV2.catalog({});
    for (const key of ['coffee', 'headrub', 'point', 'wave', 'cheer']) {
      const sel = C.clipV2.selection({}, emptyCatalog, key, '');
      if (!Object.hasOwn(live, key) || sel?.ref !== 'std:motion/' + key || sel.source !== 'builtins') {
        throw new Error('stock motion missing from live default: ' + key + ' ' + JSON.stringify(sel));
      }
    }
    const phone = C.clipV2.selection({}, emptyCatalog, 'phone_check', '');
    if (phone?.ref !== 'std:motion/phone_check' || phone.source !== 'builtins' || phone.expose === true) {
      throw new Error('phone_check selection invalid: ' + JSON.stringify(phone));
    }
    const create = C.makeVrmRig;
    window.clipTrace = { marks: [], errors: [] };
    const createClipRig = C.createClipRig;
    C.createClipRig = (engine, options) => {
      const { vrm, scene, THREE, camera } = options;
      const point = new THREE.Vector3();
      const rotation = new THREE.Quaternion();
      window.clipTrace.inspect = () => {
        function describe(node) {
          if (!node) return;
          const world = node.getWorldPosition(point).toArray();
          return { visible: node.visible, world, screen: point.project(camera).toArray(),
            rotation: node.getWorldQuaternion(rotation).toArray() };
        }
        const bone = name => describe(vrm.humanoid.getNormalizedBoneNode(name));
        return { chest: bone('chest'), head: bone('head'), left: bone('leftHand'), right: bone('rightHand'),
          phone: describe(scene.getObjectByName('ws-colead-phone')), cup: describe(scene.getObjectByName('ws-clip-coffee')) };
      };
      const rig = createClipRig(engine, options);
      const frame = rig.frame;
      rig.frame = (evaluate, config) => frame(host => {
        const sources = evaluate(host);
        const trace = window.clipTrace;
        const watch = trace.watch;
        if (!watch || watch.weights) return sources;
        const clip = trace.rig?.debugState().activeClip;
        if (clip?.key === watch.key && clip.time >= watch.wrap && !clip.fadingOut) {
          watch.weights = sources.flatMap(source => source.tracks.filter(({ cue }) => (
            // phone_check holds the left-hand finger pose across wraps; laptop_work holds look + relaxed.
            watch.key === "phone_check" ? cue.kind === "bone" && cue.name === "leftIndexProximal"
              : cue.kind === "look" || cue.kind === "expr" && cue.name === "relaxed"
          )).map(({ maskWeight }) => maskWeight));
        }
        return sources;
      }, config);
      return rig;
    };
    C.makeVrmRig = (pack, options) => {
      const rig = create(pack, {
        ...options,
        onClipMark: mark => window.clipTrace.marks.push(mark),
        onClipError: error => window.clipTrace.errors.push(error.message),
      });
      window.clipTrace.rig = rig;
      return rig;
    };
  });
}

async function capture(locator, id, label) {
  if (!shots) return;
  const dir = path.join(shots, id);
  fs.mkdirSync(dir, { recursive: true });
  await locator.screenshot({ path: path.join(dir, label + '.png') });
}

async function activate(page, id, builtin = true) {
  // Packs inherit the embedded default pack's update-contract state machine, which
  // owns the base clip; a gesture-only directed command is partial and never reaches
  // the clip engine while it does. This harness covers the built-in/legacy-adapter
  // directed path, so it opts out through the per-pack "built-in engine" preference.
  await page.evaluate(({ pack, builtin }) => {
    if (builtin) localStorage.setItem('ws.companion.stateMachine.builtin.' + pack, '1');
    else localStorage.removeItem('ws.companion.stateMachine.builtin.' + pack);
  }, { pack: id, builtin });
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { enabled: true, director: 'rules', pack, preset: '' },
  })), id);
  await page.waitForFunction(pack => {
    const state = window.WsCompanion?.debugStage?.();
    return state?.pack === pack && state.renderer === 'vrm' && state.vrm?.loaded && state.vrm.framesRendered >= 6;
  }, id, { timeout: 35_000 });
}

async function motion(page, id, key, schema, time, ttl = 7500) {
  await page.evaluate(({ gesture, ttl_ms }) => document.dispatchEvent(new CustomEvent('ws-companion-command', {
    detail: { sessionId: '*', gesture, ttl_ms },
  })), { gesture: key, ttl_ms: ttl });
  await page.waitForFunction(({ key, schema, time }) => {
    const clip = window.WsCompanion?.debugStage?.()?.vrm?.activeClip;
    return clip?.key === key && clip.schema === schema && clip.time >= time;
  }, { key, schema, time }, { timeout: 18_000 }).catch(async error => {
    const last = await page.evaluate(() => ({
      vrm: window.WsCompanion.debugStage().vrm,
      errors: window.clipTrace.errors,
    }));
    throw new Error(id + ' ' + key + ' did not reach ' + time + 's: ' + JSON.stringify(last), { cause: error });
  });
  if (shots && (key === 'phone_check' || key === 'coffee')) {
    const state = await page.evaluate(() => ({
      clip: window.WsCompanion.debugStage().vrm.activeClip,
      phoneMode: window.WsCompanion.debugStage().vrm.coLead.phoneMode,
      rig: window.clipTrace.inspect?.(),
    }));
    const prop = key === 'phone_check' ? state.rig.phone : state.rig.cup;
    assert.ok(prop?.visible && prop.world[2] > state.rig.head.world[2] &&
      Math.abs(prop.screen[0]) < 0.9 && prop.screen[1] > -0.72 && prop.screen[1] < 0.7,
    id + ' ' + key + ' prop should be visible in front of the avatar: ' + JSON.stringify(state));
  }
  await capture(page.locator('#rail-companion-slot'), id, key);
  await page.waitForFunction(key => window.WsCompanion?.debugStage?.()?.vrm?.activeClip?.key !== key, key, { timeout: 25_000 })
    .catch(async error => {
      const last = await page.evaluate(() => ({ clip: window.WsCompanion.debugStage().vrm?.activeClip, marks: window.clipTrace.marks, errors: window.clipTrace.errors }));
      throw new Error(id + ' ' + key + ' did not finish: ' + JSON.stringify(last), { cause: error });
    });
}

async function studio(context, pack, original, errors) {
  const page = await context.newPage();
  trackErrors(page, pack.id + ' Studio', errors);
  const writes = [];
  page.on('request', request => {
    if (['PUT', 'DELETE'].includes(request.method()) && request.url().includes('/api/companion/packs/')) writes.push(request.url());
  });
  try {
    await page.goto(base + '/companion/studio?pack=' + pack.id);

    await page.waitForFunction(() => window.WsRigStudio?.getStageDebug()?.ready, null, { timeout: 45000 });
    await page.locator('[data-deck-key="' + v2Key + '"]').click();
    assert.equal(await page.locator('#studioForkBanner').isVisible(), false);
    await page.locator('#btnDrawerMore').click();
    assert.equal(await page.locator('#v2SourceBtn').isEnabled(), true);
    await page.locator('#v2SourceBtn').click();
    assert.deepEqual(JSON.parse(await page.locator('#v2SourceArea').inputValue()), v2);
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('#v2SourcePop').isHidden(), true);
    const lane = await page.locator('#w2Lanes').boundingBox();
    assert.ok(lane?.width > 0);
    await page.mouse.click(lane.x + lane.width * 0.43, lane.y + lane.height / 2);
    await page.evaluate(() => window.WsRigStudio.saveAllDirty());
    assert.deepEqual(writes, [], 'preview and scrub must issue no writes');
    await page.locator('[data-deck-key="' + v1Key + '"]').click();
    await page.locator('#drawerV1Body').waitFor({ state: 'visible' });
    assert.equal(await page.locator('#btnConvertV1').isEnabled(), true);
    // Legacy editing UI is retired; retain the backend metadata save regression.
    await page.evaluate(async ({id, clip}) => {
      const s = window.WsRigStudio.getState();
      const response = await fetch('/api/companion/packs/' + id + '/clips/' + clip.key, {
        method: 'PUT', headers: {'Content-Type':'application/json', 'If-Match': '"' + s.rev + '"'},
        body: JSON.stringify({clip, entry:{key:clip.key, kind:'clip', file:'clips/' + clip.key + '.clip.json', description:'Legacy QA motion', expose_to_agent:true}})
      });
      if (!response.ok) throw new Error(await response.text());
      window.WsCompanion._rigStudio.state.rev = (await response.json()).pack.rev;
    }, {id:pack.id, clip:v1});
    assert.equal(writes.length, 1);
    assert.ok(writes[0].endsWith('/clips/' + v1Key));
    const after = await page.evaluate(async ({ pack, key }) => {
      const root = '/api/companion/packs/' + pack;
      const pinned = '?rev=' + window.WsRigStudio.getState().rev;
      const raw = await fetch(root + '/clips-v2/' + key + '.clip2.json' + pinned);
      const manifest = await fetch(root + '/pack.json' + pinned);
      if (!raw.ok || !manifest.ok) throw new Error('Studio saved revision cannot be reopened');
      return { raw: await raw.text(), section: (await manifest.json()).clips_v2 };
    }, { pack: pack.id, key: v2Key });
    assert.deepEqual(after, original);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const errors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
    // The fixture has no tracker backend or site favicon.
    await context.route(base + '/tracker/stores', route => route.fulfill({ json: { rev: 1, stores: [] } }));
    await context.route(base + '/favicon.ico', route => route.fulfill({ status: 204 }));
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const page = await context.newPage();
    trackErrors(page, 'Dashboard', errors);
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await installRigTrace(page);

    for (const pack of [{ id: vrm0ID }, { id: vrm1ID }]) {
      const original = await stageClips(page, pack.id);
      assert.deepEqual(JSON.parse(original.raw), v2);
      await activate(page, pack.id);
      await capture(page.locator('#rail-companion-slot'), pack.id, 'idle');
      const schema = 'ws-companion-clip/v2';
      await page.evaluate(() => window.WsCompanion.setCoLeadBeat('typing'));
      await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.coLead?.typing);
      await motion(page, pack.id, 'wave', schema, 0.46, 2500);
      await page.evaluate(() => {
        window.WsCompanion.setCoLeadBeat('auto');
        window.clipTrace.marks.length = 0;
        window.clipTrace.watch = { key: 'phone_check', wrap: 2.2 };
      });
      await motion(page, pack.id, 'phone_check', schema, 1.19, 4400);
      const marks = await page.evaluate(() => window.clipTrace.marks);
      assert.ok(marks.filter(mark => mark === 'tap_loop').length >= 2, JSON.stringify(marks));
      assert.equal(marks.filter(mark => mark === 'putdown').length, 1, JSON.stringify(marks));
      assert.deepEqual(await page.evaluate(() => window.clipTrace.watch.weights), [1], pack.id + ' phone loop wrap');
      await page.evaluate(() => {
        window.clipTrace.watch = { key: 'laptop_work', wrap: 2.4 };
        window.WsCompanion.setCoLeadBeat('working');
      });
      await page.waitForFunction(() => window.clipTrace.watch.weights, null, { timeout: 25_000 });
      assert.deepEqual(await page.evaluate(() => window.clipTrace.watch.weights), [1, 1], pack.id + ' laptop loop wrap');
      await capture(page.locator('#rail-companion-slot'), pack.id, 'laptop_work');
      await page.evaluate(() => window.WsCompanion.setCoLeadBeat('auto'));
      await motion(page, pack.id, 'coffee', schema, 1.15, 3300);
      await motion(page, pack.id, 'headrub', schema, 0.95);
      await motion(page, pack.id, v1Key, v1.schema, 0.55);
      await page.evaluate(() => document.dispatchEvent(new CustomEvent('ws-companion-config', {
        detail: { enabled: false },
      })));
      await studio(context, pack, original, errors);
      console.log(pack.id + ' Dashboard built-ins, legacy adapter, and read-only Studio verified');
    }
    assert.deepEqual(await page.evaluate(() => window.clipTrace.errors), []);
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
