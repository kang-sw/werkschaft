// Chromium acceptance for voice input on the real dashboard daemon fixture
// (voice_chunked_browser_test.go): the voice-input badge in #cchips and user
// bubbles, Settings → Voice silence chunking, and silence-chunked dictation
// through a fake microphone and routed /api/voice/* endpoints.
// Run: WS_PLAYWRIGHT_MODULE=<abs playwright> node testdata/voice-chunked.browser.cjs <base>
//      ... voice-chunked.browser.cjs <login link> settings   (voice_settings_browser_test.go)
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, mode = 'session'] = process.argv.slice(2);
assert.ok(base, 'usage: voice-chunked.browser.cjs <base> [session|settings]');

const CAPS = {
  backends: [{ id: 'openai_api', kind: 'external', label: 'OpenAI', available: true, models: [{ id: 'gpt-4o-transcribe' }] }],
  selected: { backend: 'openai_api', model: 'gpt-4o-transcribe' },
  order: ['openai_api'],
  silence_chunking: true,
  silence_threshold_ms: 500
};
const MAX_PENDING_CHUNKS = 16;

// Fake microphone: getUserMedia hands out stoppable tracks and AudioContext has
// no audioWorklet, so the chunker captures through a ScriptProcessor the test
// feeds 100 ms frames into.
function fakeMicrophone() {
  const vox = window.__vox = { contexts: [], tracks: [] };
  class FakeAudioContext {
    constructor() {
      this.sampleRate = 16000;
      this.destination = {};
      this.closed = false;
      this.processor = null;
      vox.contexts.push(this);
    }
    createMediaStreamSource() { return { connect() {}, disconnect() {} }; }
    createGain() { return { gain: { value: 1 }, connect() {}, disconnect() {} }; }
    createScriptProcessor() {
      this.processor = { onaudioprocess: null, connect() {}, disconnect() {} };
      return this.processor;
    }
    resume() { return Promise.resolve(); }
    close() { this.closed = true; return Promise.resolve(); }
  }
  window.AudioContext = FakeAudioContext;
  window.webkitAudioContext = FakeAudioContext;
  const mediaDevices = {
    getUserMedia() {
      const track = { kind: 'audio', stopped: false, stop() { this.stopped = true; } };
      vox.tracks.push(track);
      return Promise.resolve({ getTracks: () => [track], getAudioTracks: () => [track] });
    }
  };
  Object.defineProperty(Navigator.prototype, 'mediaDevices', { configurable: true, get: () => mediaDevices });
  vox.live = () => {
    const c = vox.contexts[vox.contexts.length - 1];
    return !!(c && c.processor && typeof c.processor.onaudioprocess === 'function');
  };
  vox.feed = (amp, ms) => {
    for (let t = 0; t < ms; t += 100) {
      if (!vox.live()) return false;
      const data = new Float32Array(1600);
      if (amp !== 0) {
        const peak = amp * Math.SQRT2;
        for (let i = 0; i < data.length; i++) {
          data[i] = peak * Math.sin((2 * Math.PI * 1000 * i) / 16000);
        }
      }
      vox.contexts[vox.contexts.length - 1].processor.onaudioprocess({ inputBuffer: { getChannelData: () => data } });
    }
    return true;
  };
  // 300 ms of speech then the default 500 ms of silence seals one chunk.
  vox.utterance = () => vox.feed(0.2, 300) && vox.feed(0, 500);
}

async function until(fn, label, timeout = 10000) {
  const deadline = Date.now() + timeout;
  for (;;) {
    if (await fn()) return;
    if (Date.now() > deadline) throw new Error('timed out waiting for ' + label);
    await new Promise((r) => setTimeout(r, 25));
  }
}

const errors = [];

async function openSession(browser, theme, compact) {
  const context = await browser.newContext({ viewport: { width: compact ? 400 : 1280, height: 900 }, locale: 'en-US', reducedMotion: 'reduce' });
  if (theme === 'light') await context.addCookies([{ name: 'ws_dashboard_theme', value: 'light', url: base }]);
  await context.addInitScript(fakeMicrophone);
  // A top-level ?frame=1 navigation is redirected to the shell, so the session
  // page loads in an iframe of a routed host page, as the shell embeds it.
  const host = await context.newPage();
  host.setDefaultTimeout(15000);
  host.on('pageerror', (e) => errors.push(`${theme}${compact ? ' compact' : ''}: ${e.message}`));
  const uploads = [];
  await host.route('**/api/voice/capabilities*', (r) => r.fulfill({ contentType: 'application/json', body: JSON.stringify(CAPS) }));
  await host.route('**/api/voice/transcribe', (r) => { uploads.push(r); });
  await host.route('**/__voice-host', (r) => r.fulfill({ contentType: 'text/html',
    body: '<!doctype html><body style="margin:0"><iframe id="session" style="position:absolute;inset:0;width:100%;height:100%;border:0"></iframe></body>' }));
  await host.goto(base + '/__voice-host');
  const page = await (await host.locator('#session').elementHandle()).contentFrame();
  await page.goto(base + '/s/livesession?frame=1' + (compact ? '&compact=1' : ''));
  await page.locator('#ctext').waitFor({ state: 'attached' });
  await host.evaluate(() => document.getElementById('session').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
  await page.waitForFunction(() => !!(window.WsComposer && window.WsComposer.setVoiceInput && window.WsVoiceInput && window.WsVoiceChunker));
  assert.equal(await page.evaluate(() => document.documentElement.getAttribute('data-theme')), theme);
  const voice = {
    uploads,
    async wait(n) { await until(() => uploads.length >= n, `upload #${n}`); return uploads[n - 1]; },
    ok: (route, text) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ text }) }),
    fail: (route) => route.fulfill({ status: 502, contentType: 'application/json', body: JSON.stringify({ code: 'upstream_error' }) }),
    failAfterDelta: (route, delta) => route.fulfill({
      status: 200,
      contentType: 'text/event-stream',
      body: `event: transcript.text.delta\ndata: ${JSON.stringify({ delta })}\n\nevent: error\ndata: ${JSON.stringify({ code: 'upstream_error' })}\n\n`
    })
  };
  return { context, host, page, voice };
}

// badgeMetrics measures a .vox-badge and the theme's --wb-fail for comparison.
function badgeMetrics(page, selector) {
  return page.evaluate((sel) => {
    const b = document.querySelector(sel);
    if (!b) return null;
    const r = b.getBoundingClientRect();
    const cs = getComputedStyle(b);
    const probe = document.createElement('span');
    probe.style.background = 'var(--wb-fail)';
    document.body.appendChild(probe);
    const fail = getComputedStyle(probe).backgroundColor;
    probe.remove();
    let lineDelta = null;
    let dropBelowText = null;
    const tw = document.createTreeWalker(b.parentElement, NodeFilter.SHOW_TEXT);
    let tn;
    while ((tn = tw.nextNode())) {
      if (tn.nodeValue && tn.nodeValue.trim()) {
        const range = document.createRange();
        const start = tn.nodeValue.search(/\S/);
        range.setStart(tn, start);
        range.setEnd(tn, start + 1);
        const tr = range.getBoundingClientRect();
        if (tr.height > 0) {
          lineDelta = +(((r.top + r.bottom) / 2) - ((tr.top + tr.bottom) / 2)).toFixed(2);
          dropBelowText = +(r.bottom - tr.bottom).toFixed(2);
        }
        break;
      }
    }
    return { w: Math.round(r.width), h: Math.round(r.height), bg: cs.backgroundColor, fail, color: cs.color, first: b.parentElement.firstElementChild === b, radius: cs.borderRadius, verticalAlign: cs.verticalAlign, lineDelta, dropBelowText };
  }, selector);
}

function assertBadge(m, theme, label) {
  assert.ok(m, label + ': badge present');
  assert.equal(m.w, 16, label + ': 16px wide');
  assert.equal(m.h, 16, label + ': 16px tall');
  assert.equal(m.bg, m.fail, label + ': red --wb-fail fill');
  assert.equal(m.radius, '50%', label + ': circular');
  assert.equal(m.color, theme === 'light' ? 'rgb(255, 255, 255)' : 'rgb(27, 11, 12)', label + ': glyph color');
}

async function assertNoRawEnvelope(page, label) {
  const raw = await page.evaluate(() => document.body.innerText.includes('ws:voice-input') || document.body.innerHTML.includes('&lt;ws:voice-input'));
  assert.equal(raw, false, label + ': no raw <ws:voice-input envelope');
}

async function showChat(page) {
  if (!(await page.locator('#convo').isVisible().catch(() => false))) {
    const tab = page.locator('[data-tab="chat"]').first();
    if (await tab.count()) await tab.click();
  }
}

async function checkBubbles(page, theme, compact) {
  await showChat(page);
  const tag = `${theme}${compact ? ' compact' : ''}`;
  const held = '.msg.user.held .bub > .vox-badge';
  const delivered = '.msg.user:not(.held) .bub > .vox-badge';
  await page.locator(held).first().waitFor({ state: 'visible' });
  await page.locator(delivered).first().scrollIntoViewIfNeeded();
  for (const [label, sel] of [['held', held], ['delivered', delivered]]) {
    const m = await badgeMetrics(page, sel);
    assertBadge(m, theme, `${tag} ${label} bubble`);
    assert.equal(m.first, true, `${tag} ${label}: badge is the first child of .bub`);
    assert.equal(m.verticalAlign, '1px', `${tag} ${label}: optical vertical-align`);
    assert.ok(m.lineDelta !== null && Math.abs(m.lineDelta) <= 2, `${tag} ${label}: badge optical center within 2px of line 1 (got ${m.lineDelta})`);
    assert.ok(m.dropBelowText !== null && m.dropBelowText < 0, `${tag} ${label}: badge bottom above descender bottom (got ${m.dropBelowText})`);
  }
  await assertNoRawEnvelope(page, tag + ' bubbles');
}

async function checkChip(page, theme, compact) {
  const label = `${theme}${compact ? ' compact' : ''} inline pin`;
  const ed = page.locator('#ctext + .wsc-editor');
  const pin = page.locator('#ctext + .wsc-editor > .vox-input-chip.wsc-voice-pin');
  await page.evaluate(() => window.WsComposer.setVoiceInput(true));
  await pin.waitFor({ state: 'visible' });
  assert.equal(await page.locator('#cchips > .vox-input-chip').count(), 0, label + ': #cchips has no voice chip');
  const geom = await page.evaluate(() => {
    const editor = document.querySelector('#ctext + .wsc-editor');
    const cchips = document.getElementById('cchips');
    const chip = editor.firstElementChild;
    const afterStyle = getComputedStyle(editor, '::after');
    return {
      isFirstChild: editor.firstChild === chip,
      hasPinClass: chip.classList.contains('wsc-voice-pin'),
      pinAttr: chip.getAttribute('data-wsc-pin'),
      ce: chip.getAttribute('contenteditable'),
      dataEmpty: editor.getAttribute('data-empty'),
      cchipsHeight: cchips ? cchips.getBoundingClientRect().height : 0,
      afterContent: afterStyle.content,
      edTop: editor.getBoundingClientRect().top,
      chipTop: chip.getBoundingClientRect().top,
      chipBottom: chip.getBoundingClientRect().bottom,
      edHeight: editor.getBoundingClientRect().height
    };
  });
  assert.equal(geom.isFirstChild, true, label + ': badge is child 0 in .wsc-editor');
  assert.equal(geom.hasPinClass, true, label + ': has wsc-voice-pin class');
  assert.equal(geom.pinAttr, 'voice', label + ': data-wsc-pin=voice');
  assert.equal(geom.ce, 'false', label + ': contenteditable=false');
  assert.equal(geom.dataEmpty, '1', label + ': empty placeholder attribute set');
  assert.equal(geom.cchipsHeight, 0, label + ': #cchips collapses to 0 height');
  assert.ok(geom.afterContent && geom.afterContent !== 'none', label + ': ::after placeholder renders inline');
  assertBadge(await badgeMetrics(page, '#ctext + .wsc-editor > .wsc-voice-pin > .vox-badge'), theme, label);
  const remove = pin.locator('.vox-input-remove');
  const box = await remove.boundingBox();
  assert.equal(Math.round(box.width), 16, label + ': inline remove button size');

  // Clicking on the badge body places the caret at logical offset 0 (right after the pin).
  const badgeBox = await pin.locator('.vox-badge').boundingBox();
  await (page.mouse ? page : page.page()).mouse.click(badgeBox.x + badgeBox.width / 2, badgeBox.y + badgeBox.height / 2);
  const selAfterClick = await page.evaluate(() => {
    const sel = window.getSelection();
    const ed = document.querySelector('#ctext + .wsc-editor');
    return {
      activeIsEd: document.activeElement === ed,
      start: document.getElementById('ctext').selectionStart,
      end: document.getElementById('ctext').selectionEnd,
      notBeforePin: !(sel.anchorNode === ed && sel.anchorOffset === 0)
    };
  });
  assert.equal(selAfterClick.activeIsEd, true, label + ': click on pin focuses editor');
  assert.equal(selAfterClick.start, 0, label + ': logical caret at 0');
  assert.equal(selAfterClick.notBeforePin, true, label + ': caret never before child 0');

  // Typing inserts strictly after the pinned badge on line 1.
  await (page.keyboard ? page : page.page()).keyboard.type('hello');
  const afterType = await page.evaluate(() => {
    const ed = document.querySelector('#ctext + .wsc-editor');
    const pinEl = ed.firstElementChild;
    const textRange = document.createRange();
    textRange.selectNodeContents(ed.lastChild);
    const lineRect = textRange.getBoundingClientRect();
    const pinRect = pinEl.getBoundingClientRect();
    return {
      val: document.getElementById('ctext').value,
      firstIsPin: ed.firstChild === pinEl && pinEl.classList.contains('wsc-voice-pin'),
      pinMidY: pinRect.top + pinRect.height / 2,
      lineMidY: lineRect.top + lineRect.height / 2,
      edHeight: ed.getBoundingClientRect().height
    };
  });
  assert.equal(afterType.val, 'hello', label + ': typed text matches');
  assert.equal(afterType.firstIsPin, true, label + ': badge remains child 0 while typing');
  assert.ok(Math.abs(afterType.pinMidY - afterType.lineMidY) <= 3, `${label}: inline badge aligned on line 1 (pin=${afterType.pinMidY}, line=${afterType.lineMidY})`);

  // Pressing Backspace at logical offset 0 removes ONLY the voice pin.
  await ed.evaluate(() => document.getElementById('ctext').setSelectionRange(0, 0));
  await (page.keyboard ? page : page.page()).keyboard.press('Backspace');
  await pin.waitFor({ state: 'detached' });
  assert.equal(await page.evaluate(() => window.WsComposer.getVoiceInput()), false, label + ': Backspace@0 removes voiceInput');
  assert.equal(await page.evaluate(() => document.getElementById('ctext').value), 'hello', label + ': Backspace@0 preserves text after badge');

  // Re-enable voice input and verify × button removal too.
  await page.evaluate(() => window.WsComposer.setVoiceInput(true));
  await pin.waitFor({ state: 'visible' });
  await remove.click();
  await pin.waitFor({ state: 'detached' });
  assert.equal(await page.evaluate(() => window.WsComposer.getVoiceInput()), false, label + ': × button removes pin');
  await page.evaluate(() => { document.getElementById('ctext').value = ''; });
}

const capActions = (page) => page.locator('#cvox-cap [data-voice-action]').evaluateAll((ns) => ns.map((n) => n.getAttribute('data-voice-action')));

async function startTake(page) {
  // A pointer press on the mic is press-and-hold (release stops the take); a
  // keyboard activation toggles, so the take keeps recording until stopped.
  await page.locator('#cvox').press('Enter');
  await page.waitForFunction(() => document.getElementById('cvox').getAttribute('data-state') === 'recording');
  await page.waitForFunction(() => window.__vox.live());
}

// Partial failure: chunk 0 settles, chunk 1 fails; the bar offers resend, keep
// settled and dismiss while the span keeps the settled text.
async function partialFailure(page, voice, theme) {
  await startTake(page);
  assert.equal(await page.evaluate(() => window.__vox.utterance()), true);
  voice.ok(await voice.wait(1), 'Hello world.');
  await page.waitForFunction(() => document.querySelector('[data-voice-span]')?.textContent === 'Hello world.');
  await page.evaluate(() => window.__vox.utterance());
  voice.failAfterDelta(await voice.wait(2), 'uncommitted...');
  await page.waitForFunction(() => document.querySelector('[data-voice-span]')?.textContent === 'Hello world. uncommitted...');
  await page.locator('#cvox').click();
  await page.locator('#cvox-cap[data-state="error"]').waitFor({ state: 'visible' });
  assert.deepEqual(await capActions(page), ['resend', 'keep-settled', 'dismiss']);
  assert.equal(await page.locator('#cvox-cap [data-voice-action="keep-settled"]').textContent(), 'Keep settled');
  const span = page.locator('[data-voice-span="error"]');
  await span.waitFor({ state: 'visible' });
  assert.equal(await span.textContent(), 'Hello world.', 'showError rolls uncommitted chunk 1 partial back to settled text');
  const tint = await span.evaluate((n) => {
    const probe = document.createElement('span');
    probe.style.background = 'color-mix(in srgb, var(--wb-fail) 10%, transparent)';
    document.body.appendChild(probe);
    const want = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return { got: getComputedStyle(n).backgroundColor, want, anim: getComputedStyle(n, '::before').animationName };
  });
  assert.equal(tint.got, tint.want, theme + ': error span carries the fail tint');
  assert.equal(tint.anim, 'none', theme + ': error span label does not pulse');
  await page.locator('#cvox-cap [data-voice-action="keep-settled"]').click();
  await page.waitForFunction(() => document.getElementById('ctext').value === 'Hello world.');
  await page.locator('#cvox-cap').waitFor({ state: 'hidden' });
  assert.equal(await page.locator('[data-voice-span]').count(), 0);
  assert.equal(voice.uploads.length, 2, 'keep settled uploads nothing more');
  await page.locator('#ctext + .wsc-editor > .vox-input-chip.wsc-voice-pin').waitFor({ state: 'visible' });
  assert.equal(await page.locator('#cchips > .vox-input-chip').count(), 0);
}

// Saturation: the queue fills while every upload is held, the mic stops and a
// notice shows; once the held uploads answer the take commits on its own.
async function saturation(page, voice) {
  const before = voice.uploads.length;
  await startTake(page);
  for (let i = 0; i < MAX_PENDING_CHUNKS; i++) {
    assert.equal(await page.evaluate(() => window.__vox.utterance()), true, `utterance ${i} captured`);
  }
  const cap = page.locator('#cvox-cap[data-state="saturated"]');
  await cap.waitFor({ state: 'visible' });
  assert.equal(await cap.locator('.cvox-text').textContent(), 'Voice buffer full — finishing pending audio');
  assert.deepEqual(await capActions(page), ['cancel']);
  const state = await page.evaluate(() => ({
    stopped: window.__vox.tracks.at(-1).stopped,
    closed: window.__vox.contexts.at(-1).closed,
    live: window.__vox.live(),
    locked: document.getElementById('composer').getAttribute('data-voice-locked'),
    span: document.querySelector('[data-voice-span]')?.getAttribute('data-voice-span'),
    dot: getComputedStyle(document.querySelector('#cvox-cap .cvox-dot')).backgroundColor,
    warn: (() => { const p = document.createElement('span'); p.style.background = 'var(--wb-warn)'; document.body.appendChild(p); const c = getComputedStyle(p).backgroundColor; p.remove(); return c; })()
  }));
  assert.deepEqual({ stopped: state.stopped, closed: state.closed, live: state.live, locked: state.locked, span: state.span },
    { stopped: true, closed: true, live: false, locked: '1', span: 'refining' });
  assert.equal(state.dot, state.warn, 'saturated notice uses the warn tone');
  const words = [];
  for (let i = 0; i < MAX_PENDING_CHUNKS; i++) {
    words.push(`w${i}.`);
    voice.ok(await voice.wait(before + i + 1), `w${i}.`);
  }
  const expected = 'Hello world. ' + words.join(' ');
  await page.waitForFunction((v) => document.getElementById('ctext').value === v, expected);
  assert.equal(voice.uploads.length, before + MAX_PENDING_CHUNKS);
  await page.locator('#cvox-cap').waitFor({ state: 'hidden' });
  assert.equal(await page.evaluate(() => document.getElementById('composer').getAttribute('data-voice-locked')), null);
  assert.equal(await page.evaluate(() => window.WsComposer.getVoiceInput()), true);
  return expected;
}

// Optimistic outbox: the client-rendered bubble shown on the POST's ack, before
// any server render, carries the badge. The ack is synthetic so the daemon
// never holds this message and no server bubble can satisfy the check.
async function optimisticOutbox(host, page, theme, compact, marker = 'w15.') {
  const tag = `${theme}${compact ? ' compact' : ''}`;
  const held = [];
  await host.route('**/s/livesession/message', (r) => { held.push(r); });
  await page.locator('#csend').click();
  await until(() => held.length === 1, 'send request');
  const body = JSON.parse(held[0].request().postData());
  assert.equal(body.voiceInput, true, tag + ': send carries voiceInput');
  assert.equal(await page.locator('.msg.user .bub', { hasText: marker }).count(), 0, tag + ': no bubble before the ack');
  await held[0].fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ id: '20261204T000000.000000000Z-0123abcd' }) });
  await host.unroute('**/s/livesession/message');
  const first = await page.waitForFunction((t) => {
    const bub = [...document.querySelectorAll('.msg.user.held .bub')].find((b) => b.textContent.includes(t));
    return bub ? bub.firstElementChild?.className || 'none' : false;
  }, marker);
  assert.equal(await first.jsonValue(), 'vox-badge', tag + ': outbox bubble opens with the badge');
  const outboxMetrics = await page.evaluate((t) => {
    const bub = [...document.querySelectorAll('.msg.user.held .bub')].find((b) => b.textContent.includes(t));
    const b = bub && bub.querySelector(':scope > .vox-badge');
    if (!b) return null;
    const r = b.getBoundingClientRect();
    const cs = getComputedStyle(b);
    const probe = document.createElement('span');
    probe.style.background = 'var(--wb-fail)';
    document.body.appendChild(probe);
    const fail = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return { w: Math.round(r.width), h: Math.round(r.height), bg: cs.backgroundColor, fail, color: cs.color, first: b.parentElement.firstElementChild === b, radius: cs.borderRadius };
  }, marker);
  assertBadge(outboxMetrics, theme, tag + ' optimistic outbox');
  await assertNoRawEnvelope(page, tag + ' optimistic outbox');
  await page.waitForFunction(() => !window.WsComposer.getVoiceInput());
  assert.equal(await page.locator('.vox-input-chip').count(), 0, tag + ': send clears the composer marker');
  await assertNoRawEnvelope(page, tag + ' after send');
}

// settings drives Settings → Voice on a daemon with the real config backend
// and credential store (the Voice section mounts only beside Account); base is
// that daemon's login link.
async function settings(browser) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, locale: 'en-US', reducedMotion: 'reduce' });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  page.on('pageerror', (e) => errors.push('settings: ' + e.message));
  await page.goto(base);
  await page.waitForURL((url) => url.pathname === '/' && !url.searchParams.has('login'));
  await page.goto(new URL(base).origin + '/settings?section=voice');
  const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
  await frame.locator('[data-voice-section]').waitFor();
  const sw = frame.locator('[data-voice-silence-chunking]');
  const input = frame.locator('[data-voice-silence-threshold]');
  await sw.waitFor({ state: 'visible' });
  assert.equal(await sw.getAttribute('aria-checked'), 'true', 'chunking defaults on');
  assert.equal(await input.inputValue(), '500');
  assert.equal(await input.isEnabled(), true);

  await sw.click();
  await frame.locator('[data-voice-silence-chunking][aria-checked="false"]:not([disabled])').waitFor();
  assert.equal(await input.isDisabled(), true, 'threshold disabled while chunking is off');
  await sw.click();
  await frame.locator('[data-voice-silence-chunking][aria-checked="true"]:not([disabled])').waitFor();
  assert.equal(await input.isEnabled(), true);

  await input.fill('50');
  await input.press('Enter');
  const alert = frame.locator('.vchunk-err[role="alert"]');
  await alert.waitFor({ state: 'visible' });
  await input.fill('800');
  await input.press('Enter');
  await alert.waitFor({ state: 'detached' });
  await frame.locator('[data-voice-silence-threshold]:not([disabled])').waitFor();
  assert.equal(await frame.locator('[data-voice-silence-threshold]').inputValue(), '800');
  await context.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    if (mode === 'settings') {
      await settings(browser);
      assert.deepEqual(errors, [], 'no page errors');
      console.log('voice settings browser: ok');
      return;
    }
    for (const theme of ['dark', 'light']) {
      for (const compact of [false, true]) {
        console.log(`START ${theme}${compact ? ' compact' : ''}`);
        const { context, host, page, voice } = await openSession(browser, theme, compact);
        await checkChip(page, theme, compact);
        await checkBubbles(page, theme, compact);
        if (theme === 'dark' && !compact) {
          await page.locator('#cvox').waitFor({ state: 'visible' });
          await partialFailure(page, voice, theme);
          const text = await saturation(page, voice);
          assert.ok(text.endsWith('w15.'));
          await optimisticOutbox(host, page, theme, false, 'w15.');
        } else if (theme === 'dark' && compact) {
          await page.evaluate(() => {
            const ta = document.getElementById('ctext');
            ta.value = 'compact voice outbox';
            ta.dispatchEvent(new Event('input', { bubbles: true }));
            window.WsComposer.setVoiceInput(true);
          });
          await page.locator('#ctext + .wsc-editor > .vox-input-chip.wsc-voice-pin').waitFor({ state: 'visible' });
          assert.equal(await page.locator('#cchips > .vox-input-chip').count(), 0);
          await optimisticOutbox(host, page, theme, true, 'compact voice outbox');
        }
        await context.close();
      }
    }
    assert.deepEqual(errors, [], 'no page errors');
    console.log('voice chunked browser: ok');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err && err.stack || err);
  if (errors.length) console.error('page errors:\n' + errors.join('\n'));
  process.exit(1);
});
