// Run by TestCompanionChoiceViewsBrowser with the real Companion Settings
// page fixture: the read-only Brain row in Settings and in Home's Step 3,
// the link to the Messenger's picker (opened only by a click, never woken
// before it), the saved-choice refresh with its raw provider, and the Body
// row kept at the avatar level. argv: <base> [shotsDir].
// The Brain-row assertions are shared with companion-settings.browser.cjs and
// onboarding-companion.browser.cjs through the exports below.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const BRAIN_ROW = '[data-companion-agent-role="work"][data-companion-agent-readonly="1"]';

// brainReadsBackOnly checks one view's Brain (work) row: a readback with the
// saved choice's source and no selector, reset or raw selector text. It waits
// for the expected source and readback text, so a re-read is awaited too.
async function brainReadsBackOnly(root, { source, readback }) {
  const row = root.locator(BRAIN_ROW);
  await row.locator('[data-companion-agent-source="work"]', { hasText: source }).waitFor();
  await row.locator('[data-companion-agent-readback="work"].ok:not(.is-pending)', { hasText: readback }).waitFor();
  assert.equal(await row.isVisible(), true, 'the Brain choice reads back only');
  assert.equal(await row.locator('select').count(), 0, 'no Brain select');
  assert.equal(await row.locator('button:not([data-companion-agent-open]):not([data-onboarding-agent-settings])').count(), 0, 'no Brain provenance reset');
  assert.match(await row.locator('[data-companion-agent-source="work"]').textContent(), source);
  assert.match(await row.locator('[data-companion-agent-readback="work"]').textContent(), readback);
  assert.doesNotMatch(await row.textContent(), /companion_work_binding|js\.settings\./, 'no raw marker or key');
  return row;
}

// opensPickerOnClick checks that nothing woke the Messenger's Brain before
// the click, then clicks the row's link and waits for the Messenger.
async function opensPickerOnClick(page, root, brainReads) {
  const reads = brainReads.length;
  assert.equal(await page.evaluate(() => !!(window.WsCompanionMessenger && window.WsCompanionMessenger.isOpen())), false, 'the view never opens the Messenger by itself');
  const link = root.locator(BRAIN_ROW + ' [data-companion-agent-open="work"]');
  assert.equal(await link.count(), 1, 'the mounted Messenger offers the picker link');
  assert.equal(brainReads.length, reads, 'no Brain read before the click');
  // The click opens the Messenger, which reads its Brain.
  const read = page.waitForRequest(req => new URL(req.url()).pathname === '/api/companion/brain');
  await Promise.all([read, link.click()]);
  await page.waitForFunction(() => window.WsCompanionMessenger.isOpen());
}

async function closeMessenger(page) {
  await page.evaluate(() => window.WsCompanionMessenger.close());
  await page.waitForFunction(() => !window.WsCompanionMessenger.isOpen());
}

module.exports = { brainReadsBackOnly, opensPickerOnClick, closeMessenger };

async function main() {
  const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
  const [base, shots] = process.argv.slice(2);
  const { settle, homeFrame, toc, applyDefaultTimeouts } = require('./onboarding-browser-helpers.cjs')(base, shots);

  // The fixture daemon has no harness registry behind /api/companion/agents
  // (the MCP server installs one); fixed readbacks let the rows draw. The
  // second one is the direct choice the picker saves.
  const autoReadback = {
    body: { configured: '', harness: 'claude', tier: 'small', model: 'claude-small', effort: 'low', available: true },
    work: { configured: '', harness: 'claude', tier: 'medium', model: 'claude-medium', effort: '', available: true },
    options: [{ value: 'auto', kind: 'auto' }, { value: 'claude.small', kind: 'harness', harness: 'claude', tier: 'small', model: 'claude-small', effort: 'low' }]
  };
  const directReadback = Object.assign({}, autoReadback, {
    work: { direct: true, configured: '', harness: 'werk', model: 'llama-3', provider: 'lmstudio', effort: 'high', available: true }
  });
  let readback = autoReadback;

  const shot = async (page, name, ...docs) => {
    if (!shots) return;
    fs.mkdirSync(shots, { recursive: true });
    await settle(page, ...docs);
    await page.screenshot({ path: path.join(shots, 'views-' + name + '.png') });
  };
  const pinTheme = (page, theme) => Promise.all(page.frames().map(f => f.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme)));
  const bothThemes = async (page, name, ...docs) => {
    await shot(page, name + '-dark', ...docs);
    await pinTheme(page, 'light');
    await shot(page, name + '-light', ...docs);
    await pinTheme(page, 'dark');
  };

  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  const problems = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 900 }, colorScheme: 'dark', locale: 'en-US', serviceWorkers: 'block' });
    await context.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== base) return route.abort();
      if (url.pathname === '/api/companion/agents') return route.fulfill({ json: { resolved_agents: readback } });
      // Nor a tracker or lock store, usage, account or Brain host; idle
      // answers keep the console clean, as in companion-settings.browser.cjs,
      // companion-director.browser.cjs and the onboarding helpers.
      if (url.pathname === '/tracker/stores') return route.fulfill({ json: { rev: 1, stores: [] } });
      if (url.pathname === '/api/locks') return route.fulfill({ json: { hosts: [], active: [], recent: [] } });
      if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
      if (url.pathname === '/api/account/status') return route.fulfill({ json: { harness_auth: [], pi_runtime: { installed: false, installing: false } } });
      if (url.pathname === '/api/companion/brain') return route.fulfill({ json: { replyId: '', ready: false } });
      if (url.pathname === '/support/choices') return route.fulfill({ json: { harnesses: [] } });
      return route.continue();
    });
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    page.on('pageerror', e => problems.push('pageerror: ' + (e.stack || e.message)));
    page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text()); });
    page.on('response', r => { if (r.status() >= 400) problems.push('http ' + r.status() + ' ' + r.url()); });
    const brainReads = [], soulReads = [];
    page.on('request', req => {
      const p = new URL(req.url()).pathname;
      if (p === '/api/companion/brain') brainReads.push(req.method());
      if (/^\/api\/companion\/soul/.test(p)) soulReads.push(req.url());
    });

    // --- Settings: Companion General, opened the way the gear opens it -------
    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('.ws-companion-hit:not([hidden])').waitFor();
    await page.waitForFunction(() => window.WsCompanionPicker && window.WsCompanionPicker.available());
    const openSettings = async () => {
      await page.evaluate(() => window.wsOpenSettings('/settings?section=companion'));
      await page.locator('#workflow-settings[open]').waitFor();
      const panel = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe').locator('[data-companion-settings-panel]');
      await panel.waitFor();
      return panel;
    };
    const closeSettings = async () => {
      await page.evaluate(() => document.getElementById('workflow-settings').dispatchEvent(new Event('cancel', { cancelable: true })));
      await page.waitForFunction(() => !document.getElementById('workflow-settings').open);
    };
    const settingsOpen = () => page.evaluate(() => !!document.getElementById('workflow-settings').open);
    // A wide Settings docks the Messenger's chat beside it (its own
    // behavior); the link then asks that docked chat for the picker.
    let panel = await openSettings();
    await page.waitForFunction(() => window.WsCompanionMessenger.isOpen());
    await brainReadsBackOnly(panel, { source: /auto/i, readback: /claude.*claude-medium/ });
    assert.equal(await panel.locator('[data-companion-agent-role="body"] select').count(), 1, 'the Body select stays');
    await panel.locator(BRAIN_ROW).scrollIntoViewIfNeeded();
    await bothThemes(page, 'settings-brain');

    // A choice saved in the picker refreshes the open Settings; a direct
    // choice names its raw provider.
    readback = directReadback;
    await page.evaluate(() => { const ch = new BroadcastChannel('ws-companion-choice'); ch.postMessage({ saved: true }); ch.close(); });
    await brainReadsBackOnly(panel, { source: /direct/i, readback: /^werk · llama-3 · lmstudio · high$/ });
    assert.match(await panel.locator('[data-companion-agent-readback="body"]').textContent(), /^claude · claude-small · low$/, 'Body reads as before');
    await bothThemes(page, 'settings-brain-direct');

    await panel.locator(BRAIN_ROW + ' [data-companion-agent-open="work"]').click();
    await page.waitForFunction(() => window.WsCompanionMessenger.isOpen());
    assert.equal(await settingsOpen(), true, 'the wide Settings stays open beside the docked chat');
    await bothThemes(page, 'settings-brain-picker-docked');
    await closeSettings();
    if (await page.evaluate(() => window.WsCompanionMessenger.isOpen())) await closeMessenger(page);

    // A narrow Settings cannot dock the chat: nothing wakes the Brain until
    // the click, which closes Settings and opens the Messenger.
    await page.setViewportSize({ width: 1180, height: 860 });
    panel = await openSettings();
    await brainReadsBackOnly(panel, { source: /direct/i, readback: /lmstudio/ });
    await opensPickerOnClick(page, panel, brainReads);
    assert.equal(await settingsOpen(), false, 'the narrow Settings closes for the Messenger');
    await bothThemes(page, 'settings-narrow-picker-open');
    await closeMessenger(page);
    await page.setViewportSize({ width: 1680, height: 900 });

    // --- Home Step 3: the Companion chapter, reached from its TOC entry ------
    readback = autoReadback;
    soulReads.length = 0; // Settings' Companion page reads the Soul; Step 3 never does.
    await page.goto(base + '/');
    await page.locator('.ws-companion-hit:not([hidden])').waitFor();
    const home = await homeFrame(page);
    const reads = brainReads.length;
    await toc(home, 'vrm').click();
    await home.locator('.wob-vrm[data-level="avatar"]').waitFor();
    await brainReadsBackOnly(home, { source: /auto/i, readback: /claude.*claude-medium/ });
    assert.equal(await home.locator('[data-onboarding-agent="work"]').count(), 0, 'no Brain select in the Guide');
    assert.equal(await home.locator('[data-onboarding-agent="body"]').count(), 1, 'the Body select stays at the avatar level');
    assert.equal(await home.locator('[data-companion-agent-readback="body"]').isVisible(), true);
    assert.equal(brainReads.length, reads, 'Step 3 never wakes the Brain');
    await home.locator('[data-tier="agents"]').evaluate(el => el.scrollIntoView({ block: 'start' }));
    await bothThemes(page, 'step3-avatar', home);

    // The messenger level keeps the Brain row and drops the Body row.
    // The step completes without the picker link (or any Brain read).
    await home.locator('[data-onboarding-level="messenger"]').click();
    await home.locator('.wob-vrm[data-level="messenger"] [data-onboarding-ready="messenger"]').waitFor();
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="done"]').waitFor();
    await brainReadsBackOnly(home, { source: /auto/i, readback: /claude.*claude-medium/ });
    assert.equal(await home.locator('[data-onboarding-agent="body"]').count(), 0, 'no Body row below the avatar level');
    assert.equal(brainReads.length, reads, 'completing Step 3 wakes no Brain');
    readback = directReadback;
    await page.evaluate(() => { const ch = new BroadcastChannel('ws-companion-choice'); ch.postMessage({ saved: true }); ch.close(); });
    await brainReadsBackOnly(home, { source: /direct/i, readback: /^werk · llama-3 · lmstudio · high$/ });
    await home.locator('[data-tier="agents"]').evaluate(el => el.scrollIntoView({ block: 'start' }));
    await bothThemes(page, 'step3-messenger-direct', home);
    assert.equal(brainReads.length, reads, 'no Brain read through the auto and direct readbacks until the click');
    await opensPickerOnClick(page, home, brainReads);
    await bothThemes(page, 'step3-picker-open', home);
    await closeMessenger(page);
    assert.deepEqual(soulReads, [], 'Step 3 never reads the Soul');
    assert.deepEqual(problems, [], 'no page errors, console errors or failed requests');
    console.log('companion choice views: ok');
  } finally {
    await browser.close();
  }
}

if (require.main === module) {
  main().catch(err => { console.error(err && err.stack || err); process.exit(1); });
}
