// Live default-conductor delivery, preference and reversible fallback coverage.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, packID, missingID] = process.argv.slice(2);
const RID = 'alpha01';
const SETTINGS_DIAG = process.env.WS_STAGE_SETTINGS_DIAG === '1';

// Endpoints this fixture does not serve (no Brain, tracker or support
// catalog, no remote bridge); their 404s (503 bridge_unavailable for the
// Remote Chat session list) are unrelated to the state machine.
const ABSENT = new Map([
  ['/favicon.ico', 404], ['/tracker/stores', 404], ['/api/companion/brain', 404], ['/support/choices', 404],
  ['/api/remote/sessions', 503],
]);
const absentConsole = (path, text) => ABSENT.has(path) && text.includes(String(ABSENT.get(path)));

function createSettingsDiag(page) {
  const diag = { responses: [], console: [], pageerrors: [], requestsFailed: [] };
  page.on('pageerror', error => diag.pageerrors.push(String(error && error.stack || error)));
  page.on('console', message => {
    if (message.type() === 'error' || message.type() === 'warning') {
      diag.console.push({ type: message.type(), url: message.location().url || '', text: message.text() });
    }
  });
  page.on('requestfailed', req => {
    diag.requestsFailed.push({ url: req.url(), method: req.method(), failure: req.failure()?.errorText || '' });
  });
  page.on('response', async response => {
    try {
      const u = new URL(response.url());
      const p = u.pathname;
      const isSettingsOrApi = p === '/settings' || p.startsWith('/api/config') || p === '/api/companion/packs';
      if (!isSettingsOrApi && response.status() < 400) return;
      let body = '';
      const ct = (response.headers()['content-type'] || '').toLowerCase();
      if (ct.includes('json') || response.status() >= 400 || p.startsWith('/api/config') || p === '/api/companion/packs') {
        body = (await response.text().catch(() => '')).slice(0, 3000);
      }
      diag.responses.push({ status: response.status(), url: u.pathname + u.search, contentType: ct, body });
    } catch (_) { /* ignore detached response */ }
  });
  return diag;
}

async function captureSettingsDiag(page, diag) {
  const outer = await page.evaluate(() => {
    const dlg = document.querySelector('#workflow-settings');
    const iframe = document.querySelector('#workflow-settings #workflow-settings-card > iframe');
    const anyIframe = document.querySelector('#workflow-settings iframe') || document.querySelector('iframe');
    return {
      url: location.href,
      readyState: document.readyState,
      dialogExists: !!dlg,
      dialogOpen: !!(dlg && dlg.hasAttribute('open')),
      dialogHTML: dlg ? dlg.outerHTML.slice(0, 600) : '',
      iframeSrc: iframe ? iframe.getAttribute('src') : null,
      anyIframeSrc: anyIframe ? anyIframe.getAttribute('src') : null,
      bodyText: (document.body?.innerText || '').slice(0, 600),
    };
  }).catch(err => ({ error: String(err) }));
  const frames = page.frames().map(f => ({ name: f.name(), url: f.url() }));
  const targetFrame = page.frames().find(f => f !== page.mainFrame() && f.url().includes('/settings'))
    || (await page.locator('#workflow-settings #workflow-settings-card > iframe').elementHandle().then(h => h && h.contentFrame()).catch(() => null));
  let inner = null;
  if (targetFrame) {
    inner = await targetFrame.evaluate(wantPack => {
      const rows = Array.from(document.querySelectorAll('[data-companion-pack-row]')).map(el => ({
        id: el.getAttribute('data-companion-pack-row'),
        text: (el.innerText || '').trim().slice(0, 200),
        hasScriptBadge: !!el.querySelector('[data-companion-pack-script]'),
      }));
      const panels = Array.from(document.querySelectorAll('[data-section], [data-companion-group], [data-companion-avatar-hero], [data-companion-pack-list], [data-companion-pack-empty], .cs-feedback, [role="alert"]')).map(el => ({
        tag: el.tagName,
        cls: el.className,
        attrs: Object.fromEntries(Array.from(el.attributes).filter(a => a.name.startsWith('data-') || a.name === 'id' || a.name === 'role' || a.name === 'hidden').map(a => [a.name, a.value])),
        text: (el.innerText || '').trim().slice(0, 200),
      }));
      const shared = window.WsSettingsCompanionShared?.state;
      return {
        url: location.href,
        readyState: document.readyState,
        wantPack,
        rows,
        panels: panels.slice(0, 40),
        sharedState: shared ? {
          catalogLoading: shared.catalogLoading,
          catalogError: shared.catalogError,
          catalogPackIds: Array.isArray(shared.catalog?.packs) ? shared.catalog.packs.map(p => ({ id: p.id, renderer: p.renderer, sm: p.stateMachine })) : null,
          resolvedAuto: shared.catalog?.resolvedAuto ?? null,
        } : null,
        bodyText: (document.body?.innerText || '').slice(0, 1500),
      };
    }, packID).catch(err => ({ error: String(err) }));
  }
  return { outer, frames, inner, network: diag.responses, console: diag.console, pageerrors: diag.pageerrors, requestsFailed: diag.requestsFailed };
}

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

async function activate(page, selected = packID) {
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { enabled: true, director: 'rules', pack, preset: '' },
  })), selected);
  await page.waitForFunction(pack => {
    const state = window.WsCompanion?.debugStage?.();
    return state?.pack === pack && state.renderer === 'vrm' && state.vrm?.loaded && state.vrm.framesRendered >= 2;
  }, selected, { timeout: 35_000 });
}

const engine = page => page.evaluate(() => document.querySelector('.ws-companion')?.dataset.stateMachine || '');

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

async function signal(page, kind, payload = {}) {
  assert.equal(await page.evaluate(({ kind, payload }) =>
    window.WsCompanion.stateMachine.reportSignal(kind, payload), { kind, payload }), true, kind + ' admitted');
}
async function waitFace(page, expression) {
  await page.waitForFunction(want => window.WsCompanion.debugStage().vrm.expression === want,
    expression, { timeout: 15_000 }).catch(async error => {
      throw new Error('face ' + expression + ': ' + JSON.stringify(await page.evaluate(() =>
        window.WsCompanion.debugStage())), { cause: error });
    });
}
const sandboxCount = page => page.locator('iframe[title="companion state machine sandbox"]').count();

async function checkDefault(page, label) {
  await signal(page, 'lead:state_change', { phase: 'replying', inactive: false });
  await waitFace(page, 'focused');
  await signal(page, 'lead:error', { failures: 1 });
  await page.waitForFunction(() => {
    const d = window.WsCompanion.debugStage().vrm;
    return d.expression === 'cry' && d.breakout.active && d.breakout.target === 'rail-alert'
      && d.breakout.env > .2 && d.renderMetrics.mode === 'bleed';
  }, null, { timeout: 15_000 });
  assert.equal(await page.evaluate(() => window.WsCompanion.stateMachine.isUpdateActive()), true);
  assert.equal(await sandboxCount(page), 1, label + ': one conductor sandbox');
  await signal(page, 'lead:state_change', { phase: 'idle', inactive: false });
  console.log(label + ': focused/cry faces and rail-alert bleed verified');
}

const RUNTIME_SCRIPT = `
let yielding = false, received = false, omitBase = false;
export function update(dtMs, events, ctx) {
  for (const event of events) {
    if (event.kind === "lead:state_change" && event.payload.phase === "tool") yielding = true;
    if (event.kind === "mail:received") received = true;
    if (event.kind === "lead:state_change") omitBase = event.payload.phase === "thinking";
    if (event.kind === "lead:state_change" && event.payload.phase === "replying") yielding = false;
  }
  return yielding ? { fallback: true } : {
    ...(omitBase ? {} : { base: { clip: "idle", loop: true, seq: received ? 1 : 100 } }),
    expression: received ? "happy" : "annoyed"
  };
}
`;
async function checkRuntimeFallback(page) {
  const saved = await page.evaluate(async ({ packID, script }) => {
    const catalog = await (await fetch('/api/companion/packs')).json();
    const pack = catalog.packs.find(p => p.id === packID);
    const response = await fetch('/api/companion/packs/' + packID + '/state-machine', {
      method: 'PUT', headers: { 'Content-Type': 'text/javascript', 'If-Match': '"' + pack.rev + '"' }, body: script,
    });
    if (!response.ok) throw new Error('script save ' + response.status + ': ' + await response.text());
    return response.json();
  }, { packID, script: RUNTIME_SCRIPT });
  await page.evaluate(({ packID, etag }) => {
    const channel = new BroadcastChannel(window.WsCompanion.stateMachine.CHANNEL);
    channel.postMessage({ type: 'script', packId: packID, etag });
    channel.close();
  }, { packID, etag: saved.etag });
  await waitFace(page, 'annoyed');
  await page.waitForFunction(() => {
    const d = window.WsCompanion.debugStage().vrm;
    return d.activeSentinel === '' && d.layers.some(l => l.id === 'base' && l.key === 'idle' && l.weight > .99);
  });
  await signal(page, 'lead:state_change', { phase: 'thinking', inactive: false });
  await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.activeSentinel === 'idle');
  const omitted = await page.evaluate(() => window.WsCompanion.debugStage().vrm);
  assert.ok(omitted.layers.some(l => l.id === 'base' && l.key === 'idle'), 'omitted base selects the idle sentinel clip');
  for (const field of ['weights', 'mode', 'phoneMode', 'sleepyWeight', 'readingWeight', 'thinkingWeight']) {
    assert.equal(Object.hasOwn(omitted.coLead, field), false, 'retired co-lead field: ' + field);
  }
  await signal(page, 'lead:state_change', { phase: 'replying', inactive: false });
  await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.activeSentinel === '');
  console.log('v3 base authority: explicit idle clip and omitted-base static sentinel without co-lead weights');
  await signal(page, 'lead:state_change', { phase: 'tool', inactive: false });
  await waitEngine(page, 'fallback');
  await waitFace(page, 'focused');
  await page.waitForFunction(() => document.querySelectorAll('iframe[title="companion state machine sandbox"]').length === 2);
  // Repeated fallback states must reuse the second sandbox. Mail reaches the
  // yielding pack too; only that pack can remember it and return happy later.
  await signal(page, 'mail:received');
  const before = await page.evaluate(() => window.WsCompanion.debugStage().vrm.framesRendered);
  await page.waitForFunction(n => window.WsCompanion.debugStage().vrm.framesRendered >= n + 5, before);
  assert.equal(await sandboxCount(page), 2);
  await signal(page, 'lead:state_change', { phase: 'replying', inactive: false });
  await waitFace(page, 'happy');
  await waitEngine(page, 'active');
  assert.equal(await sandboxCount(page), 1, 'returning pack disposes fallback sandbox');
  // Pack switch must also dispose both hosts while fallback is active.
  await signal(page, 'lead:state_change', { phase: 'tool', inactive: false });
  await waitFace(page, 'focused');
  await activate(page, missingID);
  await checkDefault(page, 'declared-missing script');
  assert.equal(await sandboxCount(page), 1, 'switch disposes old pack and fallback');
  console.log('runtime fallback: two live hosts, shared events, pack recovery and disposal verified');
}

async function openStage(page) {
  await page.goto(base + '/s/' + RID);
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await activate(page);
}

async function openSettings(page, diag) {
  await page.goto(base + '/settings?section=companion_avatars');
  if (SETTINGS_DIAG) {
    await page.locator('#workflow-settings[open] #workflow-settings-card > iframe').waitFor({ state: 'attached', timeout: 8_000 }).catch(() => {});
    const targetFrame = page.frames().find(f => f !== page.mainFrame() && f.url().includes('/settings'));
    if (targetFrame) {
      await targetFrame.waitForLoadState('networkidle', { timeout: 8_000 }).catch(() => {});
      await targetFrame.waitForFunction(() => {
        const shared = window.WsSettingsCompanionShared?.state;
        return !!(
          document.querySelector('[data-companion-pack-row]')
          || document.querySelector('[data-companion-pack-empty]')
          || document.querySelector('.cs-feedback.err')
          || (shared && !shared.catalogLoading && (shared.catalog || shared.catalogError))
        );
      }, null, { timeout: 8_000 }).catch(() => {});
    } else {
      await page.waitForLoadState('networkidle', { timeout: 8_000 }).catch(() => {});
    }
    const snap = await captureSettingsDiag(page, diag);
    console.log('SETTINGS_DIAG=' + JSON.stringify(snap, null, 2));
    return null;
  }
  const sframe = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
  const row = sframe.locator('[data-companion-pack-row="' + packID + '"]');
  // The /settings shell tab also mounts a VRM stage alongside the modal iframe;
  // match activate()'s 35s SwiftShader budget so concurrent browser runs do not time out.
  await row.waitFor({ timeout: 35_000 }).catch(async error => {
    const snap = diag ? await captureSettingsDiag(page, diag) : null;
    throw new Error('settings pack row timeout: ' + error.message + (snap ? '\nSETTINGS_DIAG=' + JSON.stringify(snap) : ''));
  });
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

    await ensureActive(page);
    await checkDefault(page, 'legacy onEvent pack');

    // Settings (another tab): the row carries the script badge and the toggle.
    const settings = await context.newPage();
    trackErrors(settings, 'Settings', errors);
    const settingsDiag = createSettingsDiag(settings);
    let row = await openSettings(settings, settingsDiag);
    if (SETTINGS_DIAG) {
      console.log('settings diag capture complete');
      return;
    }
    const badge = row.locator('[data-companion-pack-script="ok"]');
    await badge.waitFor({ state: 'visible' });
    const builtin = row.locator('input[data-companion-pack-builtin="' + packID + '"]');
    assert.equal(await builtin.isChecked(), false, 'built-in engine is off by default');

    // Preference swaps authority to the same embedded conductor across tabs.
    await builtin.check();
    await waitEngine(page, 'builtin');
    await page.bringToFront();
    await page.waitForFunction(() => document.visibilityState === 'visible');
    await checkDefault(page, 'built-in preference');

    // The choice persists across reloads of both tabs.
    await openStage(page);
    await waitEngine(page, 'builtin');
    row = await openSettings(settings, settingsDiag);
    await row.locator('[data-companion-pack-script="ok"]').waitFor({ state: 'visible' });
    assert.equal(await row.locator('input[data-companion-pack-builtin="' + packID + '"]').isChecked(), true, 'toggle persisted');
    console.log('settings: badge, toggle and reload persistence verified');

    // Toggling off re-attaches the script.
    await row.locator('input[data-companion-pack-builtin="' + packID + '"]').uncheck();
    await page.waitForFunction(() => document.querySelector('.ws-companion')?.dataset.stateMachine !== 'builtin', null, { timeout: 15_000 });
    await ensureActive(page);
    await page.bringToFront();
    // Close the settings tab now that its cross-tab checks are done: leaving
    // it open starves the refocused stage (SwiftShader/sandbox contention),
    // so the script's cry step can end before the host breakout envelope
    // ramps past .2 in checkDefault below.
    await settings.close();
    // Wait for the refocused stage to render fresh frames instead of a fixed sleep.
    await page.waitForFunction(() => document.visibilityState === 'visible');
    const frames = await page.evaluate(() => window.WsCompanion.debugStage().vrm.framesRendered);
    await page.waitForFunction(n => window.WsCompanion?.debugStage?.()?.vrm?.framesRendered >= n + 2, frames, { timeout: 15_000 });
    await checkDefault(page, 'legacy after preference reset');
    await checkRuntimeFallback(page);

    assert.deepEqual(errors, [], 'unexpected errors: ' + errors.join('\n'));
    console.log('companion state-machine stage browser: ok');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
