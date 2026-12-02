// Run by TestCompanionStateMachineStageBrowser against the live Werkschaft
// dashboard shell: a local VRM pack ships a state-machine.js, the docked stage
// attaches the sandbox, a replying lead plays the script's beat, an urgent
// ask.open stays classic, and the Settings pack row's badge and per-pack
// "Use built-in engine" toggle work across tabs and reloads.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, packID] = process.argv.slice(2);
const RID = 'alpha01';

// Endpoints this fixture does not serve (no Brain, tracker or support
// catalog, no remote bridge); their 404s (503 bridge_unavailable for the
// Remote Chat session list) are unrelated to the state machine.
const ABSENT = new Map([
  ['/favicon.ico', 404], ['/tracker/stores', 404], ['/api/companion/brain', 404], ['/support/choices', 404],
  ['/api/remote/sessions', 503],
]);
const absentConsole = (path, text) => ABSENT.has(path) && text.includes(String(ABSENT.get(path)));

function trackErrors(page, label, errors) {
  page.on('pageerror', error => errors.push(label + ' page: ' + error.message));
  page.on('console', message => {
    const url = message.location().url || '';
    if (message.type() === 'error' && !(url && absentConsole(new URL(url).pathname, message.text()))) {
      errors.push(label + ' console: ' + url + ' ' + message.text());
    }
  });
  page.on('response', response => {
    const path = new URL(response.url()).pathname;
    if (response.status() >= 400 && ABSENT.get(path) !== response.status()) errors.push(label + ' HTTP ' + response.status() + ' ' + path);
  });
}

async function activate(page) {
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { enabled: true, director: 'rules', pack, preset: '' },
  })), packID);
  await page.waitForFunction(pack => {
    const state = window.WsCompanion?.debugStage?.();
    return state?.pack === pack && state.renderer === 'vrm' && state.vrm?.loaded && state.vrm.framesRendered >= 2;
  }, packID, { timeout: 35_000 });
}

const engine = page => page.evaluate(() => document.querySelector('.ws-companion')?.dataset.stateMachine || '');
const scenario = page => page.evaluate(() => document.querySelector('.ws-companion')?.dataset.scenario || '');

async function waitEngine(page, want) {
  await page.waitForFunction(want => document.querySelector('.ws-companion')?.dataset.stateMachine === want, want, { timeout: 15_000 })
    .catch(async error => {
      const status = await page.evaluate(() => window.WsCompanion?.stateMachine?.status?.());
      throw new Error('engine ' + JSON.stringify(await engine(page)) + ' want ' + want + ' (' + JSON.stringify(status) + '): ' + error.message);
    });
}

// ensureActive waits for the attached script. The 200 ms init window opens
// only when the sandbox Worker has booted, so frame and Worker startup on a
// loaded host is not charged to the script; any fallback fails at once.
async function ensureActive(page) {
  await page.waitForFunction(() => ['active', 'fallback'].includes(document.querySelector('.ws-companion')?.dataset.stateMachine), null, { timeout: 15_000 });
  const status = await page.evaluate(() => window.WsCompanion.stateMachine.status());
  if (status.status !== 'active') throw new Error('script fell back: ' + JSON.stringify(status));
}

async function waitScenario(page, want) {
  await page.waitForFunction(want => document.querySelector('.ws-companion')?.dataset.scenario === want, want, { timeout: 5_000 })
    .catch(async error => { throw new Error('scenario ' + JSON.stringify(await scenario(page)) + ' want ' + want + ': ' + error.message); });
}

// post sends the session frame's genuine companion-context message, the same
// path the frame's relay uses, so the signal enters the stage like a live one.
let token = 0;
async function post(page, activity, kind) {
  const frame = page.frames().find(f => new URL(f.url()).pathname === '/s/' + RID && f !== page.mainFrame());
  assert.ok(frame, 'session frame for ' + RID);
  await frame.evaluate(({ rid, activity, kind, token }) => {
    window.parent.postMessage({
      wsShell: 'companion-context', sessionId: rid, routeKind: 'session', harness: 'claude', model: '',
      activity, openAskCount: 0, runningSubagents: 0, events: [{ kind, token }], landmarks: {},
      rightColActive: false, drawerOpen: false, sessionInactive: false,
    }, location.origin);
  }, { rid: RID, activity, kind, token: 'sm-stage-' + (++token) });
}

async function openStage(page) {
  await page.goto(base + '/s/' + RID);
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await activate(page);
}

async function openSettings(page) {
  await page.goto(base + '/settings?section=companion_avatars');
  const sframe = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
  const row = sframe.locator('[data-companion-pack-row="' + packID + '"]');
  await row.waitFor({ timeout: 20_000 });
  return row;
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const errors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const page = await context.newPage();
    trackErrors(page, 'Stage', errors);
    await openStage(page);

    // The pack's script attaches and answers a replying lead with its own beat.
    await ensureActive(page);
    await post(page, 'replying', 'session.replying');
    await waitScenario(page, 'sm_test_reply');

    // An urgent ask.open stays classic and outranks the script's beat.
    await post(page, 'replying', 'ask.open');
    await waitScenario(page, 'attention_point');
    await post(page, 'idle', 'session.idle');
    console.log('stage: script beat and urgent attention_point verified');

    // Settings (another tab): the row carries the script badge and the toggle.
    const settings = await context.newPage();
    trackErrors(settings, 'Settings', errors);
    let row = await openSettings(settings);
    const badge = row.locator('[data-companion-pack-script="ok"]');
    await badge.waitFor({ state: 'visible' });
    const builtin = row.locator('input[data-companion-pack-builtin="' + packID + '"]');
    assert.equal(await builtin.isChecked(), false, 'built-in engine is off by default');

    // Toggling on detaches the script live on the stage tab.
    await builtin.check();
    await waitEngine(page, 'builtin');
    // The stage tab plays scenarios only in front (a background tab gets no frames).
    await page.bringToFront();
    await page.waitForFunction(() => document.visibilityState === 'visible');
    // On a loaded host the first frames after refocus can lag; the signal is
    // re-sent (a fresh token each time) until the built-in beat plays.
    for (let attempt = 1; ; attempt++) {
      await post(page, 'replying', 'session.replying');
      try { await waitScenario(page, 'working_tatata'); break; } catch (error) {
        if (attempt >= 3) throw error;
        console.log('stage: working_tatata not seen on attempt ' + attempt + ' (visibility ' + await page.evaluate(() => document.visibilityState) + '); re-sending');
      }
    }
    await post(page, 'idle', 'session.idle');

    // The choice persists across reloads of both tabs.
    await openStage(page);
    await waitEngine(page, 'builtin');
    row = await openSettings(settings);
    await row.locator('[data-companion-pack-script="ok"]').waitFor({ state: 'visible' });
    assert.equal(await row.locator('input[data-companion-pack-builtin="' + packID + '"]').isChecked(), true, 'toggle persisted');
    console.log('settings: badge, toggle and reload persistence verified');

    // Toggling off re-attaches the script.
    await row.locator('input[data-companion-pack-builtin="' + packID + '"]').uncheck();
    await page.waitForFunction(() => document.querySelector('.ws-companion')?.dataset.stateMachine !== 'builtin', null, { timeout: 15_000 });
    await ensureActive(page);
    await page.bringToFront();
    // Wait for the refocused stage to render fresh frames instead of a fixed sleep.
    await page.waitForFunction(() => document.visibilityState === 'visible');
    const frames = await page.evaluate(() => window.WsCompanion.debugStage().vrm.framesRendered);
    await page.waitForFunction(n => window.WsCompanion?.debugStage?.()?.vrm?.framesRendered >= n + 2, frames, { timeout: 15_000 });
    for (let attempt = 1; ; attempt++) {
      await post(page, 'replying', 'session.replying');
      try { await waitScenario(page, 'sm_test_reply'); break; } catch (error) {
        if (attempt >= 3) throw error;
        console.log('stage: sm_test_reply not seen on attempt ' + attempt + '; re-sending');
      }
    }

    assert.deepEqual(errors, [], 'unexpected errors: ' + errors.join('\n'));
    console.log('companion state-machine stage browser: ok');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
