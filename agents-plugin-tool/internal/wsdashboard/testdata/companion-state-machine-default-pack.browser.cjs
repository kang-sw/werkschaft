// Run by TestCompanionStateMachineDefaultPackAuthorityBrowser against the docked stage.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, packID] = process.argv.slice(2);
const ABSENT = new Map([
  ['/favicon.ico', 404], ['/tracker/stores', 404], ['/api/companion/brain', 404],
  ['/support/choices', 404], ['/api/remote/sessions', 503],
]);

function trackErrors(page, errors) {
  page.on('pageerror', error => errors.push('page: ' + error.message));
  page.on('console', message => {
    const url = message.location().url || '';
    const status = url && ABSENT.get(new URL(url).pathname);
    if (message.type() === 'error' && !(status && message.text().includes(String(status)))) {
      errors.push('console: ' + url + ' ' + message.text());
    }
  });
  page.on('response', response => {
    const p = new URL(response.url()).pathname;
    if (response.status() >= 400 && ABSENT.get(p) !== response.status()) errors.push('HTTP ' + response.status() + ' ' + p);
  });
}

// Observe the two exports before automatic stage mount. These probes expose
// existing objects; behavior checks use live signals and the ordinary mixer.
// Only the optional visual comparison overrides playback.
function probeSignals(C) {
  const create = C.stageSignals.create;
  C.stageSignals.create = (S, deps) => {
    (window.defaultPackProbe ||= {}).stage = S;
    return create(S, deps);
  };
}
function probeRig(C) {
  const create = C.createClipRig;
  C.createClipRig = (engine, options) => {
    const q = window.defaultPackProbe ||= {};
    q.options = options;
    const rig = create(engine, options);
    const frame = rig.frame;
    rig.frame = (evaluate, config) => {
      if (!q.visual) return frame(evaluate, config);
      const v = q.visual;
      // Re-evaluate a frozen transition through the live VRM rig, with its real
      // anchors, IK, expressions and renderer, on each redraw for the screenshot.
      return frame(host => v.sources(host), { ...config, total: v.total, dt: 0, scrub: true, continuity: undefined });
    };
    return rig;
  };
}

function probeExpressions(C) {
  const proto = C.VrmExpressionController.prototype;
  const update = proto.update;
  proto.update = function(dt) {
    update.call(this, dt);
    (window.defaultPackProbe ||= {}).eyes = {
      reflex: this.resolvedReflex('blink'), pulse: this.blinkPulse,
      clipBlink: this.clipTargets?.blink,
    };
  };
}

async function installProbes(page) {
  // Hook exports in memory: fulfilling a navigation response changes Chromium's
  // local-network address-space checks and can break the fixture's WebSockets.
  function install(signals, rig, expressions) {
    const C = window.WsCompanion ||= {};
    for (const [key, probe] of [['stageSignals', signals], ['createClipRig', rig], ['VrmExpressionController', expressions]]) {
      Object.defineProperty(C, key, {
        configurable: true,
        set(value) {
          Object.defineProperty(C, key, { value, writable: true, configurable: true, enumerable: true });
          probe(C);
        },
      });
    }
  }
  await page.addInitScript('(' + install.toString() + ')(' + probeSignals.toString() + ',' + probeRig.toString() + ',' + probeExpressions.toString() + ')');
}

// Use the session frame's genuine relay message to establish an idle lead, rather
// than relying on the fixture board's initial rendered activity.
async function idleLead(page) {
  const frame = page.frames().find(f => f !== page.mainFrame() && new URL(f.url()).pathname === '/s/alpha01');
  assert.ok(frame);
  await frame.evaluate(() => window.parent.postMessage({
    wsShell: 'companion-context', sessionId: 'alpha01', routeKind: 'session', harness: 'claude', model: '',
    activity: 'idle', openAskCount: 0, runningSubagents: 0, events: [], landmarks: {},
    rightColActive: false, drawerOpen: false, sessionInactive: false,
  }, location.origin));
  await page.waitForFunction(() => {
    const S = window.defaultPackProbe.stage;
    return S.state.activity === 'idle' && S.posture.activity === 'idle' && !S.sessionInactive
      && !document.querySelector('.rs[data-rid]:not([data-rid="alpha01"])[data-active="1"]');
  }, null, { timeout: 10_000 });
  await signal(page, 'lead:state_change', { phase: 'idle', inactive: false });
}

async function waitBase(page, clips) {
  await page.waitForFunction(clips => window.WsCompanion?.debugStage?.()?.vrm?.layers
    ?.some(l => l.id === 'base' && clips.includes(l.key) && l.weight > 0.99 && !l.fadingOut),
  clips, { timeout: 25_000 }).catch(async error => {
    throw new Error('base ' + clips + ': ' + JSON.stringify(await page.evaluate(() => window.WsCompanion.debugStage())), { cause: error });
  });
}
const snapshot = page => page.evaluate(() => window.WsCompanion.debugStage().vrm);
async function signal(page, kind, payload) {
  assert.equal(await page.evaluate(({ kind, payload }) => window.WsCompanion.stateMachine.reportSignal(kind, payload),
    { kind, payload }), true, kind + ' admitted');
}
async function brain(page, phase) {
  assert.equal(await page.evaluate(phase => window.WsCompanion.stateMachine.reportBrain({
    phase, replying: false, runningSubagents: phase === 'working' ? 1 : 0, runningExecJobs: 0,
  }), phase), true, 'Brain phase admitted');
}

// Count fresh rendered stage frames as well as rAF callbacks. Every callback is
// sampled so a one-frame gap cannot disappear between Playwright round trips.
async function frames(page, count) {
  return page.evaluate(count => new Promise((resolve, reject) => {
    let raf;
    const timeout = setTimeout(() => { cancelAnimationFrame(raf); reject(new Error('rendered-frame observation stalled')); }, 15_000);
    const rows = [];
    let last = -1, rendered = 0;
    function sample() {
      const d = window.WsCompanion.debugStage().vrm;
      if (last !== d.framesRendered) { last = d.framesRendered; rendered++; }
      rows.push({
        rendered: d.framesRendered, layers: d.layers, expression: d.expression,
        blink: d.speech.blinkWeight, eyes: window.defaultPackProbe.eyes, sentinel: d.activeSentinel,
        phone: window.defaultPackProbe.options.getProps().filter(p => p.name === 'ws-colead-phone')
          .map(p => ({ visible: p.visible, owned: p.userData.wsClipOwned })),
        // The passive badge is a DOM decoration; script spawns are also checked.
        zzz: [...document.querySelectorAll('.ws-companion-fx')].some(el =>
          !el.hidden && el.getClientRects().length && /zzz|💤|z{2,}/i.test(el.textContent))
          || d.spawns?.instances?.some(s => s.assetId === 'zzz' && s.visible),
      });
      if (rendered >= count) { clearTimeout(timeout); resolve(rows); }
      else raf = requestAnimationFrame(sample);
    }
    raf = requestAnimationFrame(sample);
  }), count);
}


async function checkBreakout(page) {
  await waitBase(page, ['idle', 'laptop_steady']);
  const initial = (await snapshot(page)).breakout.starts;
  // Sample every rendered frame: the post-clap envelope tail can fall between
  // Playwright round trips. Error's additive head shake proves desk compensation
  // over a steady desk base without depending on that short tail.
  const rows = await page.evaluate(() => new Promise((resolve, reject) => {
    const rows = []; let raf, seen = false, last = -1;
    const timer = setTimeout(() => { cancelAnimationFrame(raf); reject(new Error('alarm bleed observation stalled')); }, 10_000);
    if (!window.WsCompanion.stateMachine.reportSignal('alert:fired', { urgency: 'alarm' })) {
      clearTimeout(timer); reject(new Error('alarm not admitted')); return;
    }
    function sample() {
      const d = window.WsCompanion.debugStage().vrm, b = d.breakout;
      if (d.framesRendered !== last) {
        last = d.framesRendered;
        rows.push({ active: b.active, env: b.env, desk: d.deskArmLock?.weight || 0,
          left: b.deskLeft, right: b.deskRight, layers: d.layers });
      }
      seen ||= b.active;
      if (seen && !b.active) { clearTimeout(timer); resolve(rows); }
      else raf = requestAnimationFrame(sample);
    }
    raf = requestAnimationFrame(sample);
  }));
  assert.ok(rows.some(r => r.active && r.env > .2 && r.layers.some(l => l.key === 'clap_attention' && l.weight > .5)),
    'alarm plays clap with an active bleed lean');
  assert.ok(rows.some(r => r.active && r.env > .2 && !r.left && !r.right && r.desk === 0
    && r.layers.some(l => l.key === 'clap_attention' && l.weight > .5)), 'lock yields to clap IK');
  const tail = rows.filter(r => r.active && r.layers.some(l => l.id === 'base'
    && ['idle', 'laptop_steady'].includes(l.key) && l.weight > .9));
  console.log('breakout alarm tail:', JSON.stringify({ frames: tail.length, maxEnv: Math.max(0, ...tail.map(r => r.env)),
    locked: tail.some(r => r.desk > .1) }));
  assert.equal((await snapshot(page)).breakout.starts, initial + 1, 'one alarm, one additive bleed');
  await page.evaluate(() => {
    const S = window.defaultPackProbe.stage;
    S.rig.setMixerState(structuredClone(S.mixerState));
  });
  await frames(page, 5);
  assert.equal((await snapshot(page)).breakout.starts, initial + 1, 'replayed seq cannot lean again');
  await waitBase(page, ['idle', 'laptop_steady']);
  await signal(page, 'lead:error', {});
  await page.waitForFunction(() => {
    const d = window.WsCompanion.debugStage().vrm;
    return d.breakout.active && d.breakout.target === 'rail-alert' && d.breakout.env > .2
      && d.deskArmLock?.weight > .2 && d.layers.some(l => l.key === 'head_shake' && l.weight > .5);
  }, null, { timeout: 10_000 });
  const leaned = await snapshot(page);
  assert.equal(leaned.breakout.starts, initial + 2, 'error uses the same actuator');
  assert.equal(leaned.renderMetrics.mode, 'bleed');
  await page.waitForFunction(() => !window.WsCompanion.debugStage().vrm.breakout.active, null, { timeout: 10_000 });
  // Flip rail visibility inside the real S.mixerState assignment: the Worker
  // alarm arrives while the stage is active, and applyMixer reads
  // vrmRailVisible only after that assignment (for rig.setMixerState's
  // breakoutAllowed guard). Flipping beforehand pauses the Worker before it
  // can declare the breakout, so the declaration would never arrive.
  await page.evaluate(seq => {
    const S = window.defaultPackProbe.stage;
    const probe = window.defaultPackProbe;
    let value = S.mixerState;
    const hidden = { fired: false, seq: null, railVisible: null };
    probe.hiddenBreakout = hidden;
    probe.restoreHiddenBreakout = () => {
      const desc = Object.getOwnPropertyDescriptor(S, 'mixerState');
      if (desc?.get || desc?.set) {
        Object.defineProperty(S, 'mixerState', { value, writable: true, enumerable: true, configurable: true });
      }
    };
    Object.defineProperty(S, 'mixerState', {
      configurable: true,
      enumerable: true,
      get() { return value; },
      set(next) {
        value = next;
        if (!hidden.fired && Number.isInteger(next?.breakout?.seq) && next.breakout.seq > seq) {
          hidden.fired = true;
          hidden.seq = next.breakout.seq;
          S.vrmRailVisible = false;
          hidden.railVisible = S.vrmRailVisible;
        }
      },
    });
  }, leaned.breakout.seq);
  try {
    await signal(page, 'alert:fired', { urgency: 'alarm' });
    await page.waitForFunction(seq => window.WsCompanion.debugStage().vrm.breakout.seq > seq,
      leaned.breakout.seq, { timeout: 10_000 });
    const hidden = await snapshot(page);
    assert.equal(hidden.breakout.active, false, 'hidden rail consumes declaration without lean');
    assert.equal(hidden.breakout.starts, initial + 2);
    const probe = await page.evaluate(() => window.defaultPackProbe.hiddenBreakout);
    assert.equal(probe.fired, true, 'rail flipped on the in-flight breakout declaration');
    assert.ok(probe.seq > leaned.breakout.seq && hidden.breakout.seq >= probe.seq);
    assert.equal(probe.railVisible, false);
  } finally {
    await page.evaluate(() => {
      const probe = window.defaultPackProbe;
      probe.restoreHiddenBreakout?.();
      probe.stage.vrmRailVisible = true;
    });
  }
  await page.evaluate(() => {
    const S = window.defaultPackProbe.stage;
    S.rig.setMixerState(S.mixerState);
    window.WsCompanion.wakeStage();
  });
  await frames(page, 5);
  assert.equal((await snapshot(page)).breakout.starts, initial + 2, 'guard-consumed seq never replays');
  await waitBase(page, ['idle', 'laptop_steady']);
  await signal(page, 'lead:state_change', { phase: 'idle' });
  await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.expression === 'idle', null, { timeout: 10_000 });
  console.log('breakout: alarm clap + lean, error bleed + desk lock, hidden rail and seq replay passed');
}

async function checkBrain(page) {
  await brain(page, 'working');
  await waitBase(page, ['phone_hold', 'phone_browse', 'phone_typing']);
  // Observe after pickup, not its intentional laptop -> phone crossfade.
  await waitBase(page, ['phone_browse', 'phone_typing']);
  await signal(page, 'brain:state', { state: 'subagent' });
  const rows = await frames(page, 12);
  assert.ok(rows.length >= 12);
  for (const row of rows) {
    assert.ok(row.phone.some(p => p.visible && p.owned), 'clip-driven phone missing: ' + JSON.stringify(row));
    assert.ok(!row.layers.some(l => l.key === 'phone_putdown'), JSON.stringify(row));
    assert.ok(row.layers.some(l => l.id === 'base' && /^phone_(browse|typing|hold)$/.test(l.key) && l.weight > 0),
      'phone base flicker: ' + JSON.stringify(row));
  }
  await brain(page, 'idle');
  await waitBase(page, ['laptop_steady', 'idle']);
  console.log('brain: subagent during working kept phone base across ' + rows.length + ' rAF samples; idle recovered');
}

async function checkIdle(page) {
  // S.now is the stage's simulated clock. Advancing it alone leaves performance.now,
  // Date.now, rAF timestamps and sandbox update clocks monotonic and healthy.
  // ui:idle separately advances the default pack through its real event union.
  // Effective idle is S.now - S.lastBusy, so lastBusy must move with the jump:
  // with it left at 0, the ~12s already elapsed on stage time plus the 65s jump
  // crosses the pack's 75s daytime pause boundary (coffee_sip) before sampling.
  // The browser context timezoneId (chosen at launch from the UTC hour) pins
  // local time to ~noon, so the pack's daytime thresholds apply (relax 35s,
  // pause 75s, sleepy 210s for checkSleep) without touching epoch clocks:
  // localHour reads new Date(ctx.ui.clockMs).getHours(), and memory stamps
  // stay valid against the server clock.
  const before = await page.evaluate(() => {
    const S = window.defaultPackProbe.stage;
    return { now: S.now, lastBusy: S.lastBusy, rendered: S.rig.debugState().framesRendered };
  });
  await page.evaluate(() => {
    const S = window.defaultPackProbe.stage;
    S.lastBusy = S.now;
    S.now += 65_000;
    window.WsCompanion.wakeStage();
  });
  await signal(page, 'ui:idle', { idleMs: 65_000 });
  // Sample the settled 65s daytime idle (idle_relaxed, stage 1) before stage
  // time accrues past the 75s pause boundary; the witness below pins both.
  await waitBase(page, ['idle_relaxed']);
  const slot = await page.locator('#rail-companion-slot').boundingBox();
  assert.ok(slot?.width > 0);
  let hoverSeen = false;
  const rows = [];
  for (let i = 0; i < 4; i++) {
    await page.mouse.move(slot.x + slot.width * (i % 2 ? 0.65 : 0.35), slot.y + slot.height * 0.5);
    hoverSeen ||= await page.evaluate(() => window.WsCompanion.debugStage().companionHover);
    // Exclude an ordinary short blink, then observe fresh rendered frames.
    await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.speech.blinkWeight < 0.1, null, { timeout: 5000 });
    rows.push(...await frames(page, 2));
  }
  const witness = await page.evaluate(() => {
    const S = window.defaultPackProbe.stage;
    return { now: S.now, idleMs: S.now - S.lastBusy, hour: new Date().getHours(), phase: S.posture.activity,
      stateActivity: S.state.activity, sessionInactive: S.sessionInactive,
      backgroundWorking: document.querySelectorAll('.rs[data-rid]:not([data-rid="alpha01"])[data-active="1"]').length };
  });
  assert.ok(witness.now - before.now >= 65_000 && witness.idleMs >= 65_000 && witness.idleMs < 75_000
    && witness.hour >= 12 && witness.hour <= 13, JSON.stringify({ before, witness }));
  assert.equal(witness.phase, 'idle');
  assert.equal(witness.stateActivity, 'idle');
  assert.equal(witness.sessionInactive, false);
  assert.equal(witness.backgroundWorking, 0);
  assert.ok(hoverSeen, 'real mouse moves reached companion hover');
  for (const row of rows) {
    assert.notEqual(row.expression, 'idle_doze', JSON.stringify(row));
    assert.ok(row.blink < 0.85, 'held-shut eyes: ' + JSON.stringify(row));
    assert.ok(!row.zzz, 'zzz badge visible');
    assert.ok(row.layers.some(l => l.id === 'base' && l.key === 'idle_relaxed' && l.weight > 0.99 && !l.fadingOut),
      'settled daytime idle_relaxed: ' + JSON.stringify(row));
    assert.ok(row.phone.every(p => !p.visible), 'phone hidden at desk: ' + JSON.stringify(row));
  }
  console.log('idle: ' + JSON.stringify(witness) + '; hover, open eyes and desk phone verified');
}

async function checkSleep(page) {
  await signal(page, 'ui:idle', { idleMs: 210000 });
  await page.waitForFunction(() => {
    const d = window.WsCompanion.debugStage().vrm;
    return d.expression === 'idle_doze' && d.speech.blinkWeight >= 0.69
      && d.spawns?.instances?.some(s => s.assetId === 'zzz' && s.visible);
  }, null, { timeout: 25000 }).catch(async error => {
    console.error('Sleep diagnostic:', JSON.stringify(await page.evaluate(() => {
      const d = window.WsCompanion.debugStage().vrm;
      return { expression: d.expression, speech: d.speech, spawns: d.spawns,
        mixer: window.defaultPackProbe.stage.mixerState };
    })));
    throw error;
  });
  const rows = await frames(page, 12);
  for (const row of rows) {
    assert.equal(row.expression, 'idle_doze');
    // The promoted sleepy clip authors lid weights 0.69..1. The wait above
    // only releases once settled into that authored range, so every sampled
    // frame stays inside it. Its expr track overrides the preset's 1.0,
    // while reflex off suppresses pulses.
    assert.ok(row.blink >= 0.69 && row.blink <= 1, JSON.stringify(row));
    assert.equal(row.eyes.reflex, 'off');
    assert.equal(row.eyes.pulse, 0);
    assert.ok(row.eyes.clipBlink >= 0.69 && row.eyes.clipBlink <= 1);
  }
  assert.equal(await page.evaluate(() => window.defaultPackProbe.stage.mixerState.reflex.blink), 'off');
  await signal(page, 'user:message_send', {});
  await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.expression === 'idle',
    null, { timeout: 10000 });
  console.log('sleep: closed lids, blink disabled, zzz spawned, neutral face on wake');
}

async function checkQuip(page) {
  // Waking publishes the neutral face before its one-shot and cold clip load
  // finish. Start the quip on the settled loop so that transition cannot be
  // mistaken for the directed dialogue replacing the base.
  await waitBase(page, ['idle', 'laptop_steady']);
  const before = (await snapshot(page)).layers.find(l => l.id === 'base' && l.weight > 0);
  assert.ok(before);
  await page.evaluate(() => document.dispatchEvent(new CustomEvent('ws-companion-command', {
    detail: { sessionId: '*', quip: 'Hello from directed test', ttl_ms: 4000 },
  })));
  await page.getByText('Hello from directed test', { exact: true }).waitFor({ state: 'visible', timeout: 10_000 });
  const rows = await frames(page, 8);
  for (const row of rows) {
    assert.equal(row.sentinel, '');
    assert.ok(row.layers.some(l => l.id === 'base' && l.key === before.key && l.weight > 0),
      'quip dropped base: ' + JSON.stringify(row));
  }
  console.log('quip: visible directed dialogue preserved ' + before.key + ' in ' + rows.length + ' rAF samples');
}

async function checkColdClip(page, fetched) {
  const target = 'phone_glance'; // A real messenger:unread response which replaces the base.
  assert.ok(!fetched.has(target), 'cold target was already requested: ' + [...fetched]);
  let intercepted = 0;
  const routeErrors = [];
  const pattern = '**/clips-v2/' + target + '.clip2.json*';
  await page.route(pattern, async route => {
    intercepted++;
    try {
      await page.evaluate(() => { window.coldProbe.inFlight = true; });
      // Deliberately keep the GET unresolved for >=180ms AND several rendered
      // frames. This is a loading-window fixture, not a scheduler-speed assertion.
      const delayed = new Promise(resolve => setTimeout(resolve, 180));
      const response = await route.fetch();
      await page.waitForFunction(() => window.coldProbe.inFlightRaf >= 6 && window.coldProbe.rendered.size >= 4,
        null, { timeout: 10_000 });
      await delayed;
      await route.fulfill({ response });
      await page.evaluate(() => { window.coldProbe.inFlight = false; });
    } catch (error) {
      routeErrors.push(String(error));
      await route.abort().catch(() => {});
    }
  });
  await page.evaluate(target => {
    const q = window.coldProbe = { rows: [], target, inFlight: false, inFlightRaf: 0, rendered: new Set(), done: false };
    function sample() {
      const d = window.WsCompanion.debugStage().vrm;
      q.rows.push({ layers: d.layers, rendered: d.framesRendered, inFlight: q.inFlight });
      if (q.inFlight) { q.inFlightRaf++; q.rendered.add(d.framesRendered); }
      if (d.layers.some(l => l.key === q.target && l.weight > 0)) { q.done = true; return; }
      q.raf = requestAnimationFrame(sample);
    }
    // Start before dispatch, covering the event -> GET interval too.
    sample();
  }, target);
  try {
    await signal(page, 'messenger:unread', { unreadCount: 1 });
    await page.waitForFunction(() => window.coldProbe.done, null, { timeout: 20_000 });
    const q = await page.evaluate(() => ({
      rows: window.coldProbe.rows, inFlightRaf: window.coldProbe.inFlightRaf, rendered: window.coldProbe.rendered.size,
    }));
    assert.deepEqual(routeErrors, []);
    assert.equal(intercepted, 1);
    assert.ok(q.inFlightRaf >= 6 && q.rendered >= 4, JSON.stringify(q));
    for (const row of q.rows) {
      const weight = row.layers.filter(l => l.id === 'base' || l.id === 'base:outgoing').reduce((s, l) => s + l.weight, 0);
      assert.ok(weight > 0, 'neutral frame during cold load: ' + JSON.stringify(row));
    }
    await waitBase(page, [target]);
    console.log('cold clip: ' + q.rows.length + ' rAF samples, ' + q.inFlightRaf + ' in-flight, ' + q.rendered + ' rendered; zero neutral frames');
  } finally {
    await page.evaluate(() => cancelAnimationFrame(window.coldProbe.raf));
    await page.unroute(pattern);
  }
}

async function compareDizzy(page, context) {
  const comparison = await page.evaluate(async packID => {
    const E = await import('/s/companion-clip-v2.mjs');
    const q = window.defaultPackProbe;
    const THREE = q.options.THREE;
    const programs = new Map();
    const read = async (source, ref) => {
      if (source === 'v1') return undefined;
      const url = source === 'std'
        ? '/api/companion/clips-v2/std/' + ref.slice(4) + '.clip2.json'
        : '/api/companion/packs/' + packID + '/clips-v2/' + ref + '.clip2.json';
      const res = await fetch(url);
      if (!res.ok) throw new Error(res.status + ' ' + url);
      return res.text();
    };
    for (const key of ['dizzy', 'dizzy_shake']) programs.set(key, E.compileClosure(await E.loadClipClosure(key, read)));
    const inputs = { anchor: () => undefined, signal: () => 0 };
    const host = { ...inputs, base: () => ({ bones: new Map() }), pose() {} };
    const mixer = E.createMixer(host);
    const samplePose = sources => {
      const pose = mixer.frame(sources, { total: 0, dt: 0, scrub: true });
      const quats = Object.fromEntries([...pose.bones].map(([name, quat]) => [name, [...quat]]));
      const angles = Object.fromEntries(Object.entries(quats).map(([name, quat]) => {
        const e = new THREE.Euler().setFromQuaternion(new THREE.Quaternion(...quat), 'XYZ');
        return [name, [e.x, e.y, e.z].map(x => x * 180 / Math.PI)];
      }));
      return { angles, quats };
    };
    const playback = key => E.createPlayback(programs.get(key));
    const delta = (a, b) => Object.keys(a).sort().flatMap(name => {
      if (!b[name]) throw new Error('missing bone ' + name);
      return a[name].map((v, i) => ((v - b[name][i] + 540) % 360) - 180);
    });
    // Quaternion angular speed avoids Euler gimbal jumps in the finger channels.
    const velocities = (a, b) => Object.keys(a.quats).sort().map(name => {
      const dot = a.quats[name].reduce((s, x, i) => s + x * b.quats[name][i], 0);
      return 2 * Math.acos(Math.min(1, Math.abs(dot))) * 180 / Math.PI / 0.005;
    });
    const seam = samplePose(playback('dizzy_shake').eval(0, inputs, { scrub: true, weight: 1 }).sources);
    const results = {};
    for (const holdMs of [2600, 3200]) {
      const p = samplePose(playback('dizzy').eval(holdMs / 1000, inputs, { scrub: true, weight: 1 }).sources);
      const ds = delta(p.angles, seam.angles);
      const layer = E.createLayeredClipMixer(key => programs.get(key));
      layer.setState({ base: { clip: 'dizzy', loop: true, fadeInMs: 0, fadeOutMs: 80 } });
      let sources, beforeSeam;
      // Exact 5ms simulation steps cover both holds and all 16 fade frames.
      for (let i = 0; i < holdMs / 5; i++) {
        sources = layer.frame(0.005, inputs);
        if (i === holdMs / 5 - 2) beforeSeam = samplePose(sources);
      }
      let prior = samplePose(sources), priorVelocity = velocities(prior, beforeSeam), maxVelocity = 0, maxSpike = 0;
      layer.setState({ base: { clip: 'dizzy_shake', fadeInMs: 80, fadeOutMs: 80 } });
      for (let i = 0; i < 16; i++) {
        const pose = samplePose(layer.frame(0.005, inputs));
        const velocity = velocities(pose, prior);
        maxVelocity = Math.max(maxVelocity, ...velocity);
        maxSpike = Math.max(maxSpike, ...velocity.map((x, j) => Math.abs(x - priorVelocity[j])));
        prior = pose; priorVelocity = velocity;
      }
      results[holdMs] = {
        boneChannels: ds.length, rmsDeltaDeg: Math.sqrt(ds.reduce((s, x) => s + x * x, 0) / ds.length),
        maxAbsDeltaDeg: Math.max(...ds.map(Math.abs)), maxFrameVelocityDegPerSec: maxVelocity,
        maxFrameVelocitySpikeDegPerSec: maxSpike,
      };
    }
    // Frozen visual frames use the identical layered engine and real rig host.
    q.setVisual = (holdMs, fadeMs) => {
      q.visual = {
        total: (holdMs + fadeMs) / 1000,
        sources(host) {
          const layer = E.createLayeredClipMixer(key => programs.get(key));
          layer.setState({ base: { clip: 'dizzy', loop: true, fadeInMs: 0, fadeOutMs: 80 } });
          let sources;
          for (let i = 0; i < holdMs / 5; i++) sources = layer.frame(0.005, host);
          if (fadeMs) {
            layer.setState({ base: { clip: 'dizzy_shake', fadeInMs: 80, fadeOutMs: 80 } });
            for (let i = 0; i < fadeMs / 5; i++) sources = layer.frame(0.005, host);
          }
          return sources;
        },
      };
      window.WsCompanion.wakeStage();
    };
    return { units: 'degrees; velocity degrees/second', stepMs: 5, crossfadeMs: 80,
      measurement: 'pre-IK XYZ channel seam deltas; quaternion angular velocity; spike is adjacent-frame angular speed change including fade onset', results };
  }, packID);
  for (const result of Object.values(comparison.results)) {
    assert.ok(result.boneChannels > 0);
    assert.ok(Object.values(result).every(Number.isFinite), JSON.stringify(result));
  }
  console.log('DIZZY_COMPARE=' + JSON.stringify(comparison));
  if (!process.env.WS_DIZZY_CAPTURE_DIR) return;
  const dir = process.env.WS_DIZZY_CAPTURE_DIR;
  fs.mkdirSync(dir, { recursive: true });
  await page.mouse.move(1500, 60);
  await page.getByText('Hello from directed test', { exact: true }).waitFor({ state: 'hidden', timeout: 8000 });
  const panels = [];
  for (const holdMs of [2600, 3200]) {
    const images = [];
    for (const fadeMs of [0, 40, 80]) {
      await page.evaluate(({ holdMs, fadeMs }) => window.defaultPackProbe.setVisual(holdMs, fadeMs), { holdMs, fadeMs });
      await frames(page, 2);
      const buffer = await page.locator('#rail-companion-slot').screenshot();
      images.push({ label: (holdMs + fadeMs) / 1000 + 's (' + fadeMs + 'ms fade)', data: buffer.toString('base64') });
    }
    panels.push({ holdMs, images });
  }
  await page.evaluate(() => { window.defaultPackProbe.visual = null; });
  const sheet = await context.newPage();
  try {
    await sheet.setViewportSize({ width: 1440, height: 1000 });
    for (const panel of panels) {
      await sheet.setContent('<html><body style="margin:0;background:#20232a;color:white;font:20px sans-serif"><h2>Dizzy hold '
        + panel.holdMs + 'ms → dizzy_shake (80ms crossfade)</h2><div style="display:flex">'
        + panel.images.map(im => '<figure style="margin:10px"><figcaption>' + im.label + '</figcaption><img src="data:image/png;base64,'
          + im.data + '" style="width:420px"></figure>').join('') + '</div></body></html>');
      await sheet.locator('img').evaluateAll(images => Promise.all(images.map(im => im.decode())));
      const output = path.join(dir, 'dizzy-' + panel.holdMs + '-seam.png');
      await sheet.screenshot({ path: output, fullPage: true });
      console.log('DIZZY_CAPTURE=' + output);
    }
  } finally { await sheet.close(); }
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const errors = [];
  let page;
  try {
    // Pin local time to ~noon via the context timezone: Etc/GMT signs are
    // reversed (Etc/GMT-12 is UTC+12), so this offset puts the wall hour at
    // 12 (13 if the UTC hour rolls over mid-run) while epoch clocks stay real.
    const west = new Date().getUTCHours() - 12;
    const timezoneId = west === 0 ? 'UTC' : 'Etc/GMT' + (west > 0 ? '+' : '') + west;
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark', timezoneId });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    page = await context.newPage();
    trackErrors(page, errors);
    const fetched = new Set();
    page.on('request', request => {
      const match = /\/clips-v2\/([a-z_]+)\.clip2\.json/.exec(new URL(request.url()).pathname);
      if (match) fetched.add(match[1]);
    });
    await installProbes(page);
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
      detail: { enabled: true, director: 'rules', pack, preset: '' },
    })), packID);
    await page.waitForFunction(pack => {
      const d = window.WsCompanion?.debugStage?.();
      return d?.pack === pack && d.vrm?.loaded && d.vrm.framesRendered >= 2
        && document.querySelector('.ws-companion')?.dataset.stateMachine === 'active'
        && window.defaultPackProbe?.stage && window.defaultPackProbe?.options;
    }, packID, { timeout: 35_000 });
    await idleLead(page);
    await checkBreakout(page);
    await checkBrain(page);
    await checkIdle(page);
    await checkSleep(page);
    await checkQuip(page);
    await checkColdClip(page, fetched);
    await compareDizzy(page, context);
    assert.deepEqual(errors, [], 'unexpected errors: ' + errors.join('\n'));
    console.log('companion default-pack authority browser: all authority scenarios passed');
  } catch (error) {
    console.error('Stage diagnostic:', await page?.evaluate(() => ({
      debug: window.WsCompanion?.debugStage?.(), engine: window.WsCompanion?.stateMachine?.status?.(),
    })).catch(() => null));
    if (errors.length) console.error('Browser errors:', errors);
    throw error;
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
