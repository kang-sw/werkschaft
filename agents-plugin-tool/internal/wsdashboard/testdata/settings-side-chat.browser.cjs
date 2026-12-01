// Run by TestSettingsSideChatBrowser: real shell, real Settings, disposable
// config backend. The compact document is a same-origin protocol fixture so
// iframe reload, scroll loss and delayed focus messages are directly visible.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, level] = process.argv.slice(2);
const settingsSelector = '#workflow-settings-card > iframe';
const chatSelector = '#companion-messenger iframe.ws-cm-frame';
const compactHTML = `<!doctype html><meta charset="utf-8"><title>Compact Brain fixture</title>
<style>body{margin:0}#history{height:180px;overflow:auto}#history>div{height:2400px}textarea{width:90%}</style>
<div id="history"><div>Preserved conversation scroll</div></div>
<textarea id="composer" aria-label="Message"></textarea><button id="send">Send</button>
<script>
window.focusMessages = 0;
top.__chatDocuments = (top.__chatDocuments || 0) + 1;
const send = data => parent.postMessage(data, location.origin);
addEventListener('message', event => {
  if (event.origin !== location.origin || event.source !== parent) return;
  if (event.data?.wsShell === 'companion-focus') {
    window.focusMessages++;
    document.getElementById('composer').focus({preventScroll:true});
  }
});
document.addEventListener('keydown', event => {
  if (event.key === 'Escape') {
    event.preventDefault();
    send({wsShell:'key',key:'esc'});
  } else if (event.code === 'Space' && event.shiftKey && event.target.tagName !== 'TEXTAREA') {
    event.preventDefault();
    send({wsShell:'key',key:'companion'});
  }
});
document.getElementById('send').onclick = () => send({wsCompanionCompact:'user-send',rid:'boardsession'});
send({wsShell:'ready',rid:'boardsession'});
</script>`;

async function fixture(browser, { width = 1680, movable = true, delayed = false, preferredSize, theme = 'dark' } = {}) {
  const context = await browser.newContext({ viewport: { width, height: 960 }, reducedMotion: 'reduce', colorScheme: theme });
  await context.addInitScript(({ movable, preferredSize }) => {
    if (!movable) Object.defineProperty(Element.prototype, 'moveBefore', { value: undefined, configurable: true });
    if (self !== top) return;
    if (preferredSize) localStorage.setItem('ws.companion.messenger.size', JSON.stringify(preferredSize));
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    window.__chatLoads = 0;
    window.__sideChatMessages = [];
    addEventListener('message', event => {
      if (event.origin === location.origin && event.data?.wsShell === 'key') {
        window.__sideChatMessages.push(event.data);
        window.__sideChatMessages = window.__sideChatMessages.slice(-8);
      }
    });
    document.addEventListener('load', event => {
      if (event.target.matches?.('iframe.ws-cm-frame')) window.__chatLoads++;
    }, true);
  }, { movable, preferredSize });
  let releaseBrain;
  const brainGate = delayed ? new Promise(resolve => { releaseBrain = resolve; }) : Promise.resolve();
  let brainRequests = 0;
  const blocked = [];
  await context.route('**/*', async route => {
    const url = new URL(route.request().url());
    if (url.origin !== base) { blocked.push(url.href); return route.abort(); }
    if (url.pathname === '/s/boardsession' && url.searchParams.get('compact') === '1') {
      return route.fulfill({ contentType: 'text/html', body: compactHTML });
    }
    if (url.pathname === '/api/companion/brain') { brainRequests++; await brainGate; }
    if (url.pathname === '/tracker/stores') return route.fulfill({ json: { rev: 1, stores: [] } });
    return route.continue();
  });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.goto(base + '/s/livesession');
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await page.waitForFunction(want => want === 'off' || window.WsCompanionMessenger?.isMounted(), level);
  if (movable) assert.equal(await page.evaluate(() => typeof Element.prototype.moveBefore), 'function', 'real Chromium must support state-preserving moveBefore');
  const settings = () => page.frameLocator(settingsSelector);
  const brain = () => page.frameLocator(chatSelector);
  const open = async () => {
    await page.evaluate(() => window.wsOpenSettings('/settings', document.querySelector('#railbtn')));
    await page.locator('#workflow-settings[open]').waitFor();
    await settings().locator('[data-settings-search]').waitFor();
  };
  const close = async () => {
    await settings().locator('[data-settings-close]').click();
    await page.locator('#workflow-settings').waitFor({ state: 'hidden' });
  };
  const docked = async want => {
    await page.waitForFunction(want => {
      const dialog = document.querySelector('#workflow-settings');
      const popup = document.querySelector('#companion-messenger');
      return dialog.hasAttribute('data-settings-chat') === want && !!popup?.hasAttribute('data-settings-docked') === want;
    }, want);
    if (want) {
      assert.equal(await page.locator('#workflow-settings-chat > #companion-messenger:not(.is-closed)').count(), 1, 'same popup lives inside the top-layer Settings slot');
    }
  };
  const isOpen = async want => {
    await page.waitForFunction(want => {
      const popup = document.querySelector('#companion-messenger');
      return (!!popup && !popup.classList.contains('is-closed')) === want;
    }, want);
  };
  const shortcut = async () => {
    await settings().locator('body').evaluate(body => { body.tabIndex = -1; body.focus(); });
    await page.keyboard.press('Shift+Space');
  };
  const readyBrain = () => brain().locator('#composer').waitFor({ state: 'attached' });
  const focusedBrain = async () => {
    try {
      await page.waitForFunction(() => {
        const frame = document.querySelector('#companion-messenger iframe');
        return frame && document.activeElement === frame && frame.contentDocument.activeElement?.id === 'composer';
      });
    } catch (error) {
      const state = await page.evaluate(selector => {
        const chat = document.querySelector('#companion-messenger');
        const settings = document.querySelector(selector);
        const brain = chat?.querySelector('iframe');
        const desc = el => el && { tag: el.tagName, id: el.id, cls: el.className };
        return { top: desc(document.activeElement), settings: desc(settings?.contentDocument.activeElement),
          brain: desc(brain?.contentDocument.activeElement), focusMessages: brain?.contentWindow.focusMessages,
          popup: chat?.className, docked: chat?.hasAttribute('data-settings-docked'), messages: window.__sideChatMessages };
      }, settingsSelector);
      throw new Error('Explicit Settings shortcut did not focus Brain: ' + JSON.stringify(state), { cause: error });
    }
  };
  const remember = async () => {
    await readyBrain();
    await page.evaluate(() => {
      const iframe = document.querySelector('#companion-messenger iframe');
      iframe.contentDocument.querySelector('#history').scrollTop = 123;
      window.__chatIdentity = { iframe, document: iframe.contentDocument, loads: window.__chatLoads, documents: window.__chatDocuments };
    });
  };
  const preserved = async label => {
    // Give an accidental iframe navigation time to dispatch load before reading.
    await page.waitForTimeout(150);
    const got = await page.evaluate(() => {
      const iframe = document.querySelector('#companion-messenger iframe');
      const before = window.__chatIdentity;
      return { element: iframe === before.iframe, document: iframe.contentDocument === before.document,
        loads: window.__chatLoads - before.loads, documents: window.__chatDocuments - before.documents,
        scroll: iframe.contentDocument.querySelector('#history')?.scrollTop };
    });
    assert.deepEqual(got, { element: true, document: true, loads: 0, documents: 0, scroll: 123 }, label);
  };
  const finish = async () => {
    releaseBrain?.();
    assert.deepEqual(errors, [], 'zero page errors');
    assert.deepEqual(blocked, [], 'all requests remain on the fixture daemon');
    await context.close();
  };
  return { page, context, settings, brain, open, close, docked, isOpen, shortcut, readyBrain, focusedBrain, remember, preserved, finish,
    releaseBrain: () => releaseBrain?.(), brainRequests: () => brainRequests };
}

async function geometry(f, wide) {
  const boxes = await f.page.evaluate(() => {
    const box = selector => {
      const b = document.querySelector(selector)?.getBoundingClientRect();
      return b && { x: b.x, y: b.y, right: b.right, bottom: b.bottom, width: b.width, height: b.height };
    };
    return { width: innerWidth, height: innerHeight, card: box('#workflow-settings-card'),
      slot: box('#workflow-settings-chat'), popup: box('#companion-messenger') };
  });
  for (const box of wide ? [boxes.card, boxes.slot, boxes.popup] : [boxes.card]) {
    assert.ok(box.width > 0 && box.height > 0 && box.x >= 0 && box.y >= 0 && box.right <= boxes.width + 1 && box.bottom <= boxes.height + 1,
      'Settings and chat fit the viewport: ' + JSON.stringify(boxes));
  }
  if (wide) {
    assert.ok(boxes.card.width >= 840 && boxes.slot.width >= 320, 'usable Settings and chat minimum widths');
    assert.ok(boxes.slot.x - boxes.card.right >= 15, 'side chat has a visible gutter');
    assert.ok(Math.abs(boxes.popup.x - boxes.slot.x) <= 1 && Math.abs(boxes.popup.width - boxes.slot.width) <= 1, 'popup fills its slot');
  }
}

async function basic(browser, theme) {
  const f = await fixture(browser, { delayed: level !== 'off', theme });
  try {
    await f.open();
    await f.docked(level !== 'off');
    await geometry(f, level !== 'off');
    const search = f.settings().locator('[data-settings-search]');
    await search.focus();
    f.releaseBrain();
    if (level !== 'off') {
      await f.readyBrain();
      await f.page.waitForTimeout(200);
      assert.equal(await search.evaluate(el => document.activeElement === el), true, 'auto-open and async Brain load preserve Settings focus');
      assert.equal(await f.brain().locator('body').evaluate(() => window.focusMessages), 0, 'automatic chat never sends companion-focus');
      await f.remember();
      // A press in the Settings frame or card gutter must leave the dock open.
      await search.click();
      await f.page.locator('#workflow-settings-card').dispatchEvent('pointerdown');
      await f.isOpen(true);
      await f.docked(true);
      await f.page.setViewportSize({ width: 1280, height: 900 });
      await f.docked(true);
      await geometry(f, true);
      await f.preserved('resize within wide Settings preserves live Brain');
      await f.page.setViewportSize({ width: 1279, height: 900 });
      await f.docked(false);
      await f.isOpen(false);
      await geometry(f, false);
      await f.preserved('moveBefore back to body preserves document and scroll');
      await f.page.setViewportSize({ width: 1680, height: 960 });
      await f.docked(true);
      await f.preserved('moveBefore back into Settings preserves document and scroll');
      await f.close();
      await f.isOpen(false);
      await f.preserved('unused automatic side chat closes without destroying its document');
    } else {
      assert.equal(await f.page.locator('#companion-messenger').count(), 0, 'off never mounts chat');
      assert.equal(f.brainRequests(), 0, 'off never asks for a Brain');
      await f.shortcut();
      assert.equal(await f.page.locator('#workflow-settings[open]').count(), 1, 'off shortcut leaves Settings open');
      await f.close();
    }
  } finally { await f.finish(); }
}

async function closePolicies(browser) {
  for (const engagement of ['preopen', 'pin', 'user-send', 'shortcut']) {
    const f = await fixture(browser);
    try {
      if (engagement === 'preopen') {
        await f.page.locator('#companion-narrow-entry').click();
        await f.readyBrain();
        await f.remember();
      }
      await f.open();
      await f.docked(true);
      if (engagement === 'preopen') await f.preserved('preopened chat moves into Settings with no reload');
      else await f.remember();
      if (engagement === 'pin') await f.page.locator('[data-action="toggle-pin"]').click();
      if (engagement === 'user-send') await f.brain().locator('#send').click();
      if (engagement === 'shortcut') {
        await f.shortcut();
        await f.brain().locator('#composer').evaluate(el => el.value = 'preserved draft');
        await f.focusedBrain();
        assert.equal(await f.page.locator('#workflow-settings[open]').count(), 1, 'wide shortcut keeps Settings open');
        // A second shortcut focuses again; it must not toggle the dock closed.
        await f.shortcut();
        await f.isOpen(true);
      }
      await f.close();
      await f.isOpen(true);
      await f.docked(false);
      assert.equal(await f.page.locator('body > #companion-messenger').count(), 1, engagement + ' returns open chat to its floating host');
      await f.preserved(engagement + ' retains live document, load count and scroll after Settings closes');
      if (engagement === 'shortcut') assert.equal(await f.brain().locator('#composer').inputValue(), 'preserved draft');
    } finally { await f.finish(); }
  }
}

async function dismissal(browser) {
  for (const action of ['button', 'escape']) {
    const f = await fixture(browser);
    try {
      await f.open();
      await f.docked(true);
      await f.remember();
      if (action === 'button') await f.page.locator('[data-action="close-messenger"]').click();
      else { await f.brain().locator('#composer').focus(); await f.page.keyboard.press('Escape'); }
      await f.isOpen(false);
      await f.docked(false);
      assert.equal(await f.page.locator('#workflow-settings[open]').count(), 1, action + ' closes only chat');
      assert.equal(await f.page.evaluate(selector => document.activeElement === document.querySelector(selector), settingsSelector), true, 'chat dismissal returns focus to Settings');
      await f.page.setViewportSize({ width: 1279, height: 900 });
      await f.page.setViewportSize({ width: 1680, height: 960 });
      await f.page.waitForTimeout(200);
      await f.isOpen(false);
      await f.docked(false);
      await f.shortcut();
      await f.docked(true);
      await f.focusedBrain();
      await f.preserved('manual dismissal suppression and shortcut reopen preserve live Brain');
      await f.close();
      await f.isOpen(true);
    } finally { await f.finish(); }
  }
}

async function settingsEscape(browser) {
  const f = await fixture(browser);
  try {
    await f.open();
    await f.docked(true);
    const search = f.settings().locator('[data-settings-search]');
    await search.fill('workflow');
    await f.page.keyboard.press('Escape');
    assert.equal(await search.inputValue(), '', 'Settings Escape first clears search');
    assert.equal(await f.page.locator('#workflow-settings[open]').count(), 1);
    await search.evaluate(el => el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true, isComposing: true })));
    await f.page.waitForTimeout(100);
    assert.equal(await f.page.locator('#workflow-settings[open]').count(), 1, 'IME composing Escape does not dismiss Settings');
    await f.page.keyboard.press('Escape');
    await f.page.locator('#workflow-settings').waitFor({ state: 'hidden' });
    await f.isOpen(false);
  } finally { await f.finish(); }
}

async function fallback(browser, options) {
  const f = await fixture(browser, options);
  try {
    await f.open();
    await f.docked(false);
    await geometry(f, false);
    await f.shortcut();
    await f.page.locator('#workflow-settings').waitFor({ state: 'hidden' });
    await f.isOpen(true);
  } finally { await f.finish(); }
}

async function gearEntry(browser) {
  for (const width of [1680, 1279]) {
    const f = await fixture(browser, { width });
    try {
      await f.page.locator('#companion-narrow-entry').click();
      await f.isOpen(true);
      await f.remember();
      await f.page.locator('[data-action="open-settings"]').click();
      await f.settings().locator('[data-settings-search]').waitFor({ state: 'attached' });
      await f.docked(width >= 1280);
      await f.isOpen(width >= 1280);
      await geometry(f, width >= 1280);
      assert.ok((await f.page.locator(settingsSelector).getAttribute('src')).includes('section=companion'), 'chat gear opens real Companion Settings');
      await f.preserved('chat gear preserves live document at width ' + width);
      await f.close();
      await f.isOpen(width >= 1280);
    } finally { await f.finish(); }
  }
}

async function backdrop(browser) {
  for (const target of ['gap', 'outside']) {
    const f = await fixture(browser);
    try {
      await f.open();
      await f.docked(true);
      await f.remember();
      if (target === 'gap') {
        const card = await f.page.locator('#workflow-settings-card').boundingBox();
        const chat = await f.page.locator('#workflow-settings-chat').boundingBox();
        await f.page.mouse.click((card.x + card.width + chat.x) / 2, card.y + card.height / 2);
      } else await f.page.mouse.click(2, 2);
      await f.page.locator('#workflow-settings').waitFor({ state: 'hidden' });
      await f.isOpen(false);
      await f.preserved(target + ' backdrop click closes unused chat without a reload');
    } finally { await f.finish(); }
  }
}

async function preferredGeometry(browser) {
  const preferredSize = { width: 700, height: 620 };
  const f = await fixture(browser, { width: 2400, preferredSize });
  const near = (got, want, label) => assert.ok(Math.abs(got - want) <= 1, label + ': ' + got + ' vs ' + want);
  try {
    await f.page.locator('#companion-narrow-entry').click();
    await f.remember();
    near((await f.page.locator('#companion-messenger').boundingBox()).width, 700, 'floating popup uses preferred width');
    await f.page.locator('[data-action="open-settings"]').click();
    await f.settings().locator('[data-settings-search]').waitFor({ state: 'attached' });
    await f.docked(true);
    for (const width of [2400, 1280, 1680]) {
      await f.page.setViewportSize({ width, height: 960 });
      await f.docked(true);
      await geometry(f, true);
      const card = await f.page.locator('#workflow-settings-card').boundingBox();
      const chat = await f.page.locator('#workflow-settings-chat').boundingBox();
      near(chat.width, Math.min(420, width - 32 - 856), 'dock clamps preferred width to available Settings space');
      if (width === 2400) near(card.width, 1280, 'large viewport caps Settings card width');
      await f.preserved('preferred width clamp preserves Brain at ' + width);
    }
    await f.close();
    await f.isOpen(true);
    near((await f.page.locator('#companion-messenger').boundingBox()).width, 700, 'undocking restores preferred floating width');
    assert.deepEqual(await f.page.evaluate(() => JSON.parse(localStorage.getItem('ws.companion.messenger.size'))), preferredSize, 'docking never overwrites user resize preference');
    await f.preserved('undocking preferred popup preserves document and scroll');
  } finally { await f.finish(); }
}

async function delayedShortcut(browser) {
  const f = await fixture(browser, { delayed: true });
  try {
    await f.open();
    await f.docked(true);
    await f.shortcut();
    f.releaseBrain();
    await f.readyBrain();
    await f.focusedBrain();
    assert.equal(await f.page.locator('#workflow-settings[open]').count(), 1, 'shortcut during async handshake keeps Settings open');
    await f.close();
    await f.isOpen(true);
  } finally { await f.finish(); }
}

async function levelSwitch(browser) {
  const f = await fixture(browser);
  try {
    await f.open();
    await f.docked(true);
    for (const next of ['off', 'avatar', 'messenger']) {
      const response = await f.page.evaluate(async next => {
        const result = await fetch('/api/config/set', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ scope: 'global', key: 'dashboard.companion_level', value: next })
        });
        return { ok: result.ok, status: result.status, body: await result.text() };
      }, next);
      assert.ok(response.ok, 'level change uses the real config API: ' + response.status + ' ' + response.body);
      await f.page.waitForFunction(next => window.wsCompanionConfig?.level === next, next);
      await f.docked(next !== 'off');
      assert.equal(await f.page.locator('#companion-messenger').count(), next === 'off' ? 0 : 1, 'level switch has exactly the expected number of popups');
      assert.equal(await f.page.locator('#workflow-settings[open]').count(), 1, 'level switch keeps Settings open');
      if (next !== 'off') await f.readyBrain();
    }
    await f.close();
  } finally { await f.finish(); }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) await basic(browser, theme);
    if (level === 'messenger') {
      await closePolicies(browser);
      await dismissal(browser);
      await settingsEscape(browser);
      await gearEntry(browser);
      await backdrop(browser);
      await preferredGeometry(browser);
      await delayedShortcut(browser);
      await fallback(browser, { width: 1279 });
      await fallback(browser, { movable: false });
      await levelSwitch(browser);
    }
    console.log('Settings side chat Chromium acceptance: ok (' + level + ')');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
