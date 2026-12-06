// Real shell, synthetic VRM, and real WebGL2 with callbacks attributed to the stage module.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const visualDir = process.env.WS_STAGE_VISUAL_DIR;
const stageSource = /companion-stage-window-[0-9a-f]+\.mjs/;

async function instrument(page, webgl = true, moduleAvailable = true) {
  await page.addInitScript(({ webgl, capture }) => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    const p = window.stageProbe = { contexts: 0, draws: 0, instances: 0, raf: new Set(), timers: new Set(), win: null, timerDelay: 0 };
    // A synthetic selection must follow the initial real stream config.
    document.addEventListener('ws-companion-config', () => { p.configReceived = true; }, { once: true });
    p.inertiaLists = new WeakSet();
    const { addEventListener, removeEventListener } = EventTarget.prototype;
    EventTarget.prototype.addEventListener = function (type, handler, options) {
      if (type === 'scroll' && this.id === 'rlist' && handler?.name === 'onRailScroll') p.inertiaLists.add(this);
      return addEventListener.call(this, type, handler, options);
    };
    EventTarget.prototype.removeEventListener = function (type, handler, options) {
      if (type === 'scroll' && this.id === 'rlist' && handler?.name === 'onRailScroll') p.inertiaLists.delete(this);
      return removeEventListener.call(this, type, handler, options);
    };
    const belongs = canvas => canvas.closest('.rail-companion-window') && !canvas.classList.contains('rail-window-fallback');
    const getContext = HTMLCanvasElement.prototype.getContext;
    HTMLCanvasElement.prototype.getContext = function (type, ...args) {
      if (type !== 'webgl2' || !belongs(this)) return getContext.call(this, type, ...args);
      p.contexts++;
      if (!webgl) return null;
      if (capture) args[0] = { ...args[0], preserveDrawingBuffer: true };
      p.gl = getContext.call(this, type, ...args);
      return p.gl;
    };
    const prototype = WebGL2RenderingContext.prototype;
    for (const method of ['drawArrays', 'drawElementsInstanced', 'drawArraysInstanced']) {
      const original = prototype[method];
      prototype[method] = function (...args) {
        if (this === p.gl) {
          p.draws++;
          if (method !== 'drawArrays') p.instances++;
        }
        return original.apply(this, args);
      };
    }
    if (capture) {
      p.timing = { gpu: [], js: [], enabled: false };
      const enable = prototype.enable, disable = prototype.disable;
      let pending, armed, started, ext;
      prototype.enable = function (cap) {
        if (this === p.gl && cap === this.SCISSOR_TEST && p.timing.enabled) {
          started = performance.now();
          ext ??= this.getExtension('EXT_disjoint_timer_query_webgl2');
          if (ext && pending && this.getQueryParameter(pending, this.QUERY_RESULT_AVAILABLE)) {
            if (!this.getParameter(ext.GPU_DISJOINT_EXT)) p.timing.gpu.push(this.getQueryParameter(pending, this.QUERY_RESULT) / 1e6);
            this.deleteQuery(pending);
            pending = null;
          }
          if (ext && !pending) {
            pending = this.createQuery();
            this.beginQuery(ext.TIME_ELAPSED_EXT, pending);
            armed = true;
          }
        }
        return enable.call(this, cap);
      };
      prototype.disable = function (cap) {
        disable.call(this, cap);
        if (this !== p.gl || cap !== this.SCISSOR_TEST || started === undefined) return;
        if (armed) this.endQuery(ext.TIME_ELAPSED_EXT);
        armed = false;
        p.timing.js.push(performance.now() - started);
        started = undefined;
      };
    }
    const uniformLocation = prototype.getUniformLocation;
    const winLocations = new WeakSet();
    prototype.getUniformLocation = function (program, name) {
      const location = uniformLocation.call(this, program, name);
      if (this === p.gl && location && name === 'uWin') winLocations.add(location);
      if (this === p.gl && location && name === 'uAltitude') p.altitudeLocation = location;
      return location;
    };
    const uniform1f = prototype.uniform1f;
    prototype.uniform1f = function (location, value) {
      if (location && location === p.altitudeLocation) p.altitude = value;
      return uniform1f.call(this, location, value);
    };
    const uniform = prototype.uniform4f;
    prototype.uniform4f = function (location, ...v) {
      if (location && winLocations.has(location)) p.win = v;
      return uniform.call(this, location, ...v);
    };
    for (const [request, cancel, ids] of [
      ['requestAnimationFrame', 'cancelAnimationFrame', p.raf], ['setTimeout', 'clearTimeout', p.timers],
    ]) {
      const schedule = window[request].bind(window), stop = window[cancel].bind(window);
      window[request] = function (fn, ...args) {
        if (!/companion-stage-window-[0-9a-f]+\.mjs/.test(new Error().stack)) return schedule(fn, ...args);
        const id = schedule((...values) => { ids.delete(id); return fn(...values); }, ...args);
        ids.add(id);
        if (request === "setTimeout") p.timerDelay = args[0];
        return id;
      };
      window[cancel] = id => { ids.delete(id); stop(id); };
    }
  }, { webgl, capture: !!visualDir });
  await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [], rev: 0 } }));
  // Test seam on the bundled shell only, to drive the real swap function with
  // precisely one row update and one full replacement.
  await page.route(base + '/s/alpha01', async route => {
    const response = await route.fetch();
    let html = await response.text();
    if (!moduleAvailable) html = html.replace(/window\.wsCompanionStageWindow = "[^"]+";/, '');
    const needle = 'function swap(name, hash, html, still) {';
    assert.ok(html.includes(needle), 'shell is missing the rail swap entry point');
    const adapter = 'function setScrollBounce(next) {';
    assert.ok(html.includes(adapter), 'shell is missing the VRM scroll adapter');
    html = html.replace(adapter, adapter + ' stageProbe.rig ??= () => [S.vrm, S.scrollBounceY];');
    html = html.replace('function hitTestVrmPoint(clientX, clientY) {',
      'stageProbe.hitTest = hitTestVrmPoint; function hitTestVrmPoint(clientX, clientY) {')
      .replace('setScrollBounce(bounce);', 'const phoneY = stageProbe.readPhone?.(S); setScrollBounce(bounce);')
      .replace('vp.syncCharBoundsAfterRender(primaryBounds);',
        'vp.syncCharBoundsAfterRender(primaryBounds); stageProbe.checkPulse?.(S, vp, phoneY);');
    await route.fulfill({ response, body: html.replace(needle, 'window.stageTestSwap = swap;\n' + needle) });
  });
}

function ready(page) {
  return page.waitForFunction(() => stageProbe.configReceived && window.WsCompanion?.debugStage?.()?.vrm?.loaded);
}

function select(page, scene, level = 'avatar', pack = 'stage-fixture') {
  return page.evaluate(({ scene, level, pack }) => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { level, director: 'rules', pack, stageScene: scene },
  })), { scene, level, pack });
}

function floor(page, elevation = 0) {
  return page.evaluate(elevation => {
    const list = document.getElementById('rlist');
    const height = list.querySelector('.rail-companion-window')?.getBoundingClientRect().height || 0;
    list.scrollTop = list.scrollHeight - list.clientHeight - elevation * height;
    return list.scrollTop;
  }, elevation);
}

async function paused(page, reason) {
  await page.waitForFunction(() => stageProbe.raf.size + stageProbe.timers.size === 0, null, { timeout: 5000 })
    .catch(async error => {
      const state = await page.evaluate(() => {
        const list = document.getElementById('rlist'), bay = list?.querySelector('.rail-companion-window');
        return { raf: stageProbe.raf.size, timers: stageProbe.timers.size, scrollTop: list?.scrollTop,
          bayTop: bay?.getBoundingClientRect().top, listBottom: list?.getBoundingClientRect().bottom };
      });
      throw new Error(reason + ': ' + JSON.stringify(state), { cause: error });
    });
  const draws = await page.evaluate(() => stageProbe.draws);
  await page.waitForTimeout(220);
  assert.deepEqual(await page.evaluate(() => [stageProbe.raf.size, stageProbe.timers.size, stageProbe.draws]),
    [0, 0, draws], reason);
}

async function verifyInertia(page, list) {
  const idle = () => page.waitForFunction(() => WsCompanion.debugStage()?.vrmTargetFps === 6);
  const move = delta => list.evaluate((el, delta) => {
    el.scrollTop += delta;
    el.dispatchEvent(new Event('scroll'));
  }, delta);
  const settled = () => page.waitForFunction(() => stageProbe.rig()[1] === 0);
  const readPulse = () => page.evaluate(() => {
    const [vrm, bounce] = stageProbe.rig();
    const { settings } = [...vrm.springBoneManager.joints][0];
    return {
      bounce, kick: stageProbe.kick,
      authored: [settings.gravityPower, ...settings.gravityDir.toArray()],
      fps: WsCompanion.debugStage().vrmTargetFps,
    };
  });
  await idle();
  await page.evaluate(() => {
    const [vrm] = stageProbe.rig();
    const { settings } = [...vrm.springBoneManager.joints][0];
    const original = vrm.update;
    stageProbe.kick = 0;
    vrm.update = function (dt) {
      const v = settings.gravityDir;
      const kick = Math.hypot(v.x * settings.gravityPower, v.y * settings.gravityPower + 0.3, v.z * settings.gravityPower);
      if (kick > 0.0001) stageProbe.kick = kick;
      return original.call(this, dt);
    };
  });
  await move(180);
  await page.waitForFunction(() => stageProbe.rig()[1] < -0.001 && stageProbe.kick > 0.01);
  const down = await readPulse();
  assert.ok(down.bounce < 0 && down.bounce >= -0.012 && down.kick <= 0.234);
  assert.deepEqual(down.authored, [0.3, 0, -1, 0]);
  assert.equal(down.fps, 30);
  await settled();
  await idle();

  const savedTop = await list.evaluate(el => el.scrollTop);
  assert.ok(savedTop > 0);
  await page.evaluate(() => {
    const previous = document.getElementById('rlist');
    stageProbe.kick = 0;
    const rail = previous.closest('[data-region="rail"]');
    window.stageTestSwap('rail', 'stage-inertia-swap', rail.innerHTML + '<span hidden data-inertia-swap></span>', true);
    if (previous === document.getElementById('rlist')) throw new Error('inertia fixture did not replace #rlist');
    stageProbe.oldList = previous;
  });
  await page.waitForFunction(top => document.getElementById('rlist').scrollTop === top, savedTop);
  await page.waitForTimeout(180);
  assert.deepEqual(await list.evaluate(el => [stageProbe.inertiaLists.has(el), stageProbe.inertiaLists.has(stageProbe.oldList)]),
    [true, false], 'inertia listener moves to the replacement #rlist');
  const restored = await readPulse();
  assert.equal(restored.bounce, 0, 'restoring scroll does not move the avatar');
  assert.equal(restored.kick, 0, 'restoring scroll does not perturb spring gravity');
  assert.equal(restored.fps, 6, 'restoring scroll does not wake the avatar');

  await page.evaluate(() => {
    WsCompanion.setCoLeadBeat('phone-browse');
    stageProbe.readPhone = S => S.coLead.getPropAnchorWorld(null, 'smartphone', 'screen')?.y;
    stageProbe.checkPulse = (S, vp, phoneY) => {
      if (S.scrollBounceY <= 0.001 || stageProbe.heldPulse) return;
      const cached = vp.getCharacterBounds();
      if (!cached) return;
      const hit = stageProbe.hitTest(cached.viewportX + cached.width / 2, cached.viewportY + 0.25);
      const miss = stageProbe.hitTest(cached.viewportX + cached.width / 2, cached.viewportY - 0.25);
      vp.invalidateBounds();
      const fresh = vp.getCharacterBounds();
      if (!fresh) return;
      stageProbe.heldPulse = {
        bounce: S.scrollBounceY,
        phoneShift: stageProbe.readPhone(S) - phoneY,
        cached,
        fresh,
        hit,
        miss,
        lookAuto: S.vrm.lookAt?.autoUpdate,
      };
    };
  });
  await page.waitForFunction(() => WsCompanion.debugStage()?.vrm?.coLead?.phonePose === 'held');
  await move(-120);
  await page.waitForFunction(() => stageProbe.rig()[1] > 0.001 && stageProbe.kick > 0.01);
  const up = await readPulse();
  assert.ok(up.bounce > 0 && up.bounce <= 0.012 && up.kick <= 0.234);
  assert.deepEqual(up.authored, down.authored);
  const held = await page.evaluate(() => stageProbe.heldPulse);
  assert.ok(held && Math.abs(held.phoneShift - held.bounce) < 0.00001, JSON.stringify(held));
  assert.deepEqual(held.cached, held.fresh, 'edge hit bounds reflect the bounced model immediately');
  assert.deepEqual([held.hit, held.miss], ['character', 'messenger'], 'pointer routing follows the moved edge');
  assert.equal(held.lookAuto, true, 'phone gaze leaves VRM LookAt enabled');
  await page.evaluate(() => {
    stageProbe.checkPulse = stageProbe.readPhone = null;
    WsCompanion.setCoLeadBeat('auto');
  });

  await page.emulateMedia({ reducedMotion: 'reduce' });
  await settled();
  await page.evaluate(() => { stageProbe.kick = 0; });
  await move(120);
  await page.waitForTimeout(180);
  const reduced = await readPulse();
  assert.equal(reduced.bounce, 0);
  assert.equal(reduced.kick, 0);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  console.log('VRM scroll inertia: scene-off signed bounce, gravity restoration, idle wake, swap rebinding and reduced motion verified');
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: [
      // The browser fixture uses a loopback-only daemon and websocket.
      '--disable-features=LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSocket',
      ...(visualDir ? ['--enable-gpu'] : ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader']),
    ],
  });
  try {
    const page = await browser.newPage({ viewport: { width: 1680, height: 960 }, deviceScaleFactor: 2 });
    const errors = [], moduleRequests = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('console', event => {
      if (event.type() === 'error' || event.text().includes('Companion stage rendering failed')) errors.push(event.text());
    });
    page.on('request', req => { if (stageSource.test(req.url())) moduleRequests.push(req.url()); });
    await instrument(page);
    await page.goto(base + '/s/alpha01');
    await ready(page);
    const list = page.locator('#rlist'), bay = list.locator(':scope > .rail-companion-window');

    await paused(page, 'scene off');
    assert.equal(await bay.count(), 0);
    assert.equal(await page.evaluate(() => stageProbe.contexts), 0);
    assert.equal(moduleRequests.length, 0);
    await verifyInertia(page, list);
    assert.equal(moduleRequests.length, 0, 'scene-off inertia never imports the bay renderer');
    assert.equal(await page.evaluate(() => stageProbe.contexts), 0);

    await select(page, 'ocean', 'messenger');
    await page.waitForFunction(() => !window.WsCompanion?.debugStage?.());
    await paused(page, 'messenger');
    await select(page, 'ocean', 'avatar', '');
    await page.waitForFunction(() => window.WsCompanion?.debugStage?.()?.renderer === 'none');
    await paused(page, 'no pack');
    assert.equal(await bay.count(), 0);
    assert.equal(await page.evaluate(() => stageProbe.contexts), 0);
    assert.equal(moduleRequests.length, 0);

    await select(page, 'off');
    await page.waitForFunction(() => window.WsCompanion?.debugStage?.()?.vrm?.loaded);
    const before = await floor(page);
    await select(page, 'ocean');
    await bay.waitFor();
    await page.waitForFunction(() => stageProbe.draws > 0);
    assert.equal(moduleRequests.length, 1);
    assert.equal(await floor(page), before);
    const geometry = await bay.evaluate(el => {
      const rect = el.getBoundingClientRect(), parent = el.parentElement;
      const rows = [...parent.querySelectorAll('.rws, details.rws-unreg')];
      return {
        last: el === parent.lastElementChild, unregistered: !!parent.querySelector('details.rws-unreg'),
        bleed: Math.max(...rows.map(row => row.getBoundingClientRect().bottom - rect.top)),
        pointer: getComputedStyle(el).pointerEvents, padding: getComputedStyle(parent).paddingBottom,
        scrollPadding: getComputedStyle(parent).scrollPaddingBottom,
        dpr: el.firstElementChild.width / rect.width,
      };
    });
    assert.ok(geometry.last && geometry.unregistered && geometry.bleed <= 0, JSON.stringify(geometry));
    assert.equal(geometry.pointer, 'none');
    assert.equal(geometry.padding, '0px');
    assert.equal(geometry.scrollPadding, '0px');
    assert.ok(Math.abs(geometry.dpr - 1.25) < 0.004);

    const moved = await list.evaluate(el => {
      const height = el.querySelector('.rail-companion-window').getBoundingClientRect().height;
      el.scrollTop = el.scrollHeight - el.clientHeight - 0.6 * height;
      const previous = stageProbe.draws;
      el.dispatchEvent(new Event('scroll'));
      const draws = stageProbe.draws;
      el.dispatchEvent(new Event('scroll'));
      return { elev: stageProbe.win[3], drew: draws > previous, deduped: draws === stageProbe.draws };
    });
    assert.ok(Math.abs(moved.elev - 0.6) < 0.004 && moved.drew && moved.deduped, JSON.stringify(moved));
    const clip = await page.evaluate(() => Array.from(stageProbe.gl.getParameter(stageProbe.gl.SCISSOR_BOX)));
    assert.ok(clip[1] > 0 && clip[3] < geometry.dpr * (await bay.boundingBox()).height, clip);
    await floor(page);

    for (const preset of ['meadow', 'city', 'cloud', 'forest', 'earth', 'ocean']) {
      const previous = await page.evaluate(() => [stageProbe.draws, stageProbe.instances]);
      await select(page, preset);
      await page.waitForFunction(draws => stageProbe.draws > draws, previous[0]);
      if (!['ocean', 'cloud'].includes(preset)) {
        await page.waitForFunction(instances => stageProbe.instances > instances, previous[1]);
      }
      assert.equal(await page.evaluate(() => stageProbe.gl.getError()), 0, preset);
      assert.equal(await page.locator('.rail-window-fallback').count(), 0, preset);
    }
    assert.equal(await page.evaluate(() => stageProbe.contexts), 1);

    // The retired preset is now served by the real embedded pack routes.
    const catalog = await (await page.request.get(base + '/api/scenery/packs')).json();
    assert.ok(catalog.packs.some(pack => pack.id === 'midwater' && pack.layer === 'official'));
    await select(page, 'midwater');
    await page.waitForFunction(() => {
      const stats = document.querySelector('.rail-companion-window canvas')?.__wsCompanionStageStats;
      return stats?.pack?.id === 'midwater' && stats.pack.layer === 'official' && stats.frames > 0;
    });
    assert.equal(await page.evaluate(() => stageProbe.gl.getError()), 0, 'midwater pack');
    assert.equal(await page.locator('.rail-window-fallback').count(), 0);
    assert.deepEqual(await page.evaluate(() => {
      const stats = stageProbe.gl.canvas.__wsCompanionStageStats;
      stageProbe.gl.canvas.__wsShaderPackPose({ elevation: 0, time: 0 });
      return [stats.preset, stats.profileKey, stats.pack.id, stats.pack.layer];
    }), [null, null, 'midwater', 'official']);
    console.log('Midwater official pack: real catalog, null legacy preset/profile, deterministic pose and zero GL errors verified');
    // Returning to a legacy preset replaces its pack context once.
    await select(page, 'ocean');
    await page.waitForFunction(() => stageProbe.gl.canvas.__wsCompanionStageStats?.preset === 'ocean');
    assert.equal(await page.evaluate(() => stageProbe.contexts), 3);

    const waitForIdleTimer = () => page.waitForFunction(() => WsCompanion.debugStage()?.vrmIdleMode &&
      stageProbe.timers.size === 1 && stageProbe.timerDelay > 70, null, { timeout: 10000 })
      .catch(async cause => {
        const state = await page.evaluate(() => {
          const { vrmIdleMode, vrmRailVisible, vrmTargetFps } = WsCompanion.debugStage();
          return { vrmIdleMode, vrmRailVisible, vrmTargetFps, delay: stageProbe.timerDelay, draws: stageProbe.draws };
        });
        throw new Error('Idle cadence fixture: ' + JSON.stringify(state), { cause });
      });
    await waitForIdleTimer();
    const scrollWake = await list.evaluate(el => {
      const draws = stageProbe.draws;
      const timer = [...stageProbe.timers][0];
      el.scrollTop -= 20;
      el.dispatchEvent(new Event('scroll'));
      return [!WsCompanion.debugStage().vrmIdleMode, stageProbe.draws - draws, !stageProbe.timers.has(timer)];
    });
    assert.deepEqual(scrollWake, [true, 1, true], 'scroll cancels the armed idle deadline and draws immediately');
    await waitForIdleTimer();
    const companionWake = await page.evaluate(() => {
      const draws = stageProbe.draws;
      const timer = [...stageProbe.timers][0];
      WsCompanion.wakeStage();
      return [!WsCompanion.debugStage().vrmIdleMode, stageProbe.draws - draws, !stageProbe.timers.has(timer)];
    });
    assert.deepEqual(companionWake, [true, 1, true], 'companion activity cancels the armed idle deadline and draws immediately');
    await floor(page);

    const swaps = await page.evaluate(() => {
      const oldList = document.getElementById('rlist'), node = oldList.lastElementChild, canvas = node.firstElementChild;
      // Keep the old scroll offset while the row grows so only the merge
      // notification can refresh the window in this browser task.
      oldList.style.overflowAnchor = 'none';
      const rail = oldList.closest('[data-region="rail"]');
      const server = rail.cloneNode(true);
      server.querySelector('.rail-companion-window').remove();
      delete server.querySelector('#rlist').dataset.companionWindow;
      const before = WsRail.rowInputFull(server.innerHTML, document);
      window.stageTestSwap('rail', rail.dataset.h, before, true);
      const visibleRows = [...oldList.querySelectorAll('.rs[data-rid]')].filter(row => row.offsetHeight > 0);
      const liveRow = visibleRows.at(-1);
      const row = server.querySelector('.rs[data-rid="' + CSS.escape(liveRow.dataset.rid) + '"]');
      row.setAttribute('data-stage-test-row', 'changed');
      row.style.minHeight = (liveRow.offsetHeight + 120) + 'px';
      const clip = stageProbe.gl.getParameter(stageProbe.gl.SCISSOR_BOX)[1];
      const distance = stageProbe.win[2];
      const after = WsRail.rowInputFull(server.innerHTML, document);
      window.stageTestSwap('rail', 'stage-row-test', after, true);
      const merged = document.getElementById('rlist') === oldList && oldList.lastElementChild === node &&
        rail.querySelector('[data-stage-test-row="changed"]') !== null;
      const resized = stageProbe.win[2] > distance + 80 &&
        stageProbe.gl.getParameter(stageProbe.gl.SCISSOR_BOX)[1] > clip;
      if (!resized) throw new Error('merge did not refresh the clipped geometry: ' + JSON.stringify({
        before: [distance, clip], after: [stageProbe.win[2], stageProbe.gl.getParameter(stageProbe.gl.SCISSOR_BOX)[1]],
        scrollTop: oldList.scrollTop
      }));
      window.stageTestSwap('rail', 'stage-full-test', server.innerHTML + '<span hidden data-stage-test-swap></span>', true);
      const newList = document.getElementById('rlist');
      return { merged, resized, full: oldList !== newList && newList.lastElementChild === node &&
        node.firstElementChild === canvas && !!rail.querySelector('[data-stage-test-swap]') &&
        stageProbe.gl.canvas === canvas && !stageProbe.gl.isContextLost() };
    });
    assert.deepEqual(swaps, { merged: true, resized: true, full: true });
    await floor(page);

    await list.evaluate(async el => {
      // Flush the full swap's pending scroll restore and ensure enough rows
      // to put the entire aperture below the viewport with this fixture.
      await new Promise(requestAnimationFrame);
      el.querySelector('.rws').style.minHeight = '1250px';
      el.scrollTop = 0;
      if (el.lastElementChild.getBoundingClientRect().top < el.getBoundingClientRect().bottom) {
        throw new Error('offscreen fixture did not move the bay out of view');
      }
    });
    await paused(page, 'offscreen');
    await floor(page);
    await page.waitForFunction(() => stageProbe.raf.size + stageProbe.timers.size > 0);

    await page.evaluate(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: true });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await paused(page, 'hidden');
    await page.evaluate(() => { delete document.hidden; document.dispatchEvent(new Event('visibilitychange')); });
    await page.waitForFunction(() => stageProbe.raf.size + stageProbe.timers.size > 0);
    await page.setViewportSize({ width: 1400, height: 960 });
    await paused(page, 'closed drawer');
    await page.setViewportSize({ width: 1680, height: 960 });
    await bay.waitFor();
    await floor(page);
    await page.waitForFunction(() => stageProbe.raf.size + stageProbe.timers.size > 0);

    const loss = await page.evaluate(() => {
      window.stageLoss = stageProbe.gl.getExtension('WEBGL_lose_context');
      stageLoss.loseContext();
      return stageProbe.gl.canvas === document.querySelector('.rail-companion-window canvas');
    });
    assert.ok(loss);
    await page.locator('.rail-window-fallback').waitFor();
    await paused(page, 'lost WebGL context');
    await page.evaluate(() => stageLoss.restoreContext());
    await page.locator('.rail-window-fallback').waitFor({ state: 'detached' });
    await page.waitForFunction(() => !stageProbe.gl.isContextLost() && stageProbe.raf.size + stageProbe.timers.size > 0);

    if (visualDir) {
      await require('./companion-stage-window-visual.cjs')({ page, browser, dir: visualDir, select, floor });
    }

    // Changing only the scene tears down the bay and restores the slot padding.
    await select(page, 'off');
    await bay.waitFor({ state: 'detached' });
    await paused(page, 'scene turned off');
    await page.waitForFunction(() => stageProbe.gl.isContextLost());
    assert.ok(parseFloat(await list.evaluate(el => getComputedStyle(el).paddingBottom)) > 28);
    assert.deepEqual(errors, []);
    await page.close();

    for (const moduleAvailable of [true, false]) {
      const fallback = await browser.newPage({ viewport: { width: 1680, height: 960 } });
      await instrument(fallback, false, moduleAvailable);
      await fallback.goto(base + '/s/alpha01');
      await ready(fallback);
      await select(fallback, 'midwater');
      await fallback.locator('.rail-companion-window').waitFor();
      await floor(fallback);
      const fallbackCanvas = fallback.locator('.rail-window-fallback');
      await fallbackCanvas.waitFor();
      const first = await fallbackCanvas.evaluate(canvas => canvas.toDataURL());
      await select(fallback, 'earth');
      const second = await fallback.locator('.rail-window-fallback').evaluate(canvas => canvas.toDataURL());
      assert.notEqual(first, second);
      assert.equal(await fallback.evaluate(() => stageProbe.contexts), 2 * Number(moduleAvailable));
      await paused(fallback, 'Canvas2D fallback');
      await fallback.close();
    }
    console.log('Companion stage window: 7 presets, scroll lock, clipped viewport, persistent canvas, paused callbacks and Canvas2D fallback verified');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
