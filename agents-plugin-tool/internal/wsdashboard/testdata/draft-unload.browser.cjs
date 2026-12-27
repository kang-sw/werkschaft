// Run by TestDashboardDraftUnloadBrowser against disposable, source-built
// sessions: what the composer holds survives a page that goes away before its
// asynchronous save lands, and nothing sent or cleared comes back.
// WS_DRAFT_UNLOAD_SCENARIOS=1,5 runs only those scenarios.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const base = process.argv[2];

const PREFIX = 'ws.dashboard.draft-unload.';
const DRAFT = 'ws.dashboard.draft.livesession';
const png64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jZ9kAAAAASUVORK5CYII=';

// --- page helpers ---
async function frameOf(page) {
  const handle = await page.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle();
  const frame = await handle.contentFrame();
  await frame.locator('#grid:not([inert])').waitFor();
  return frame;
}
async function fixture(browser, run, init) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
  try {
    applyDefaultTimeouts(context);
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
    if (init) await context.addInitScript(init);
    const errors = [], sent = [], warnings = [];
    await context.route('**/s/livesession/message', route => {
      sent.push(route.request().postDataJSON());
      return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    });
    const open = async ({ acceptDialogs = true } = {}) => {
      const page = await context.newPage();
      page.on('pageerror', error => errors.push(error.message));
      page.on('console', message => { if (message.type() === 'warning') warnings.push(message.text()); });
      if (acceptDialogs) page.on('dialog', dialog => dialog.accept());
      await page.goto(base + '/s/livesession');
      return { page, frame: await frameOf(page) };
    };
    await run({ open, sent, warnings });
    assert.deepEqual(errors, [], 'no page errors');
  } finally {
    await context.close();
  }
}
async function reload(w) {
  await w.page.reload();
  w.frame = await frameOf(w.page);
  return w;
}
const type = (w, value) => w.frame.evaluate(value => {
  const field = document.querySelector('#ctext');
  field.value = value;
  field.setSelectionRange(value.length, value.length);
  field.dispatchEvent(new Event('input', { bubbles: true }));
}, value);
const text = w => w.frame.evaluate(() => document.querySelector('#ctext').value);
const save = async w => assert.equal(await w.frame.evaluate(() => window.wsSaveSessionDraft()), true, 'the draft saves');
const stored = w => w.frame.evaluate(key => JSON.parse(localStorage.getItem(key) || 'null'), DRAFT);
const journal = w => w.frame.evaluate(prefix =>
  Object.keys(localStorage).filter(key => key.startsWith(prefix)).map(key => JSON.parse(localStorage.getItem(key))), PREFIX);
const savedContains = (w, part) => w.frame.waitForFunction(([key, part]) =>
  (localStorage.getItem(key) || '').includes(part), [DRAFT, part]);
const savedEmpty = w => w.frame.waitForFunction(key => {
  const d = JSON.parse(localStorage.getItem(key) || 'null');
  return !d || !d.text;
}, DRAFT);
const click = (w, selector) => w.frame.locator(selector).click();
// holdSaves keeps every later draft commit of this document waiting for its row
// lock, as a save that has not finished when the page goes away.
const holdSaves = w => w.frame.evaluate(() => {
  const real = navigator.locks.request.bind(navigator.locks);
  window.__held = [];
  Object.defineProperty(navigator.locks, 'request', {
    configurable: true,
    value: (name, ...args) => String(name).startsWith('ws.dashboard.capture.')
      ? new Promise((resolve, reject) => window.__held.push(() => real(name, ...args).then(resolve, reject)))
      : real(name, ...args),
  });
});
const releaseOne = w => w.frame.evaluate(() => { window.__held.shift()(); });
const releaseAll = w => w.frame.evaluate(() => {
  delete navigator.locks.request;
  window.__held.splice(0).forEach(run => run());
});
const hidden = (w, value) => w.frame.evaluate(value => {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => value });
  document.dispatchEvent(new Event('visibilitychange'));
}, value);

// --- selection memo helpers ---
async function boardVisible(w, selector) {
  await w.frame.locator(selector).waitFor({ state: 'attached' });
  if (!await w.frame.locator(selector).isVisible()) await click(w, '#conv-right-group [data-cv-right="board"]');
}
const memoInput = w => w.frame.locator('.bpc-flow .wsc-editor');
async function memo(w, selector, note) {
  await boardVisible(w, selector);
  await w.frame.locator(selector).click({ clickCount: 3 });
  await w.frame.locator('.wbsel-chip').waitFor({ state: 'visible' });
  await click(w, '[data-wbsel-memo]');
  await memoInput(w).fill(note);
  await click(w, '.bpc-apply');
}
const bundles = w => w.frame.locator('#ctext + .wsc-editor .wsc-mention');
const comments = w => bundles(w).evaluateAll(list =>
  list.map(el => JSON.parse(el.getAttribute('data-wsc-payload')).selection.comment));

const scenarios = {
  '1 text typed just before a reload is back': async ({ open }) => {
    const w = await open();
    await holdSaves(w);
    await type(w, 'typed just before reload');
    await reload(w);
    assert.equal(await text(w), 'typed just before reload');
    assert.deepEqual(await journal(w), [], 'the applied entry is removed');
  },

  '2 an edit in an open memo popup is back without a second bundle': async ({ open }) => {
    const w = await open();
    await memo(w, '#quote-first', 'first note');
    await savedContains(w, 'first note');
    await holdSaves(w);
    await bundles(w).first().click();
    await memoInput(w).fill('second note');
    await reload(w);
    await bundles(w).first().waitFor({ state: 'attached' });
    assert.deepEqual(await comments(w), ['second note']);
  },

  '3 cancelling the leave prompt leaves no entry to replay after a send': async ({ open, sent }) => {
    const w = await open({ acceptDialogs: false });
    await click(w, '#ctext + .wsc-editor');
    await holdSaves(w);
    await type(w, 'kept after cancel');
    const prompted = w.page.waitForEvent('dialog');
    const leaving = w.page.evaluate(() => location.reload());
    const dialog = await prompted;
    assert.equal(dialog.type(), 'beforeunload');
    await dialog.dismiss();
    await leaving;
    await releaseAll(w);
    await savedContains(w, 'kept after cancel');
    await click(w, '#csend');
    await savedEmpty(w);
    assert.equal(sent.length, 1);
    w.page.on('dialog', d => d.accept());
    await reload(w);
    assert.equal(await text(w), '');
  },

  '4 a composer cleared after the page was hidden stays empty': async ({ open }) => {
    const w = await open();
    await type(w, 'hidden then cleared');
    await hidden(w, true);
    await savedContains(w, 'hidden then cleared');
    await hidden(w, false);
    await holdSaves(w);
    await type(w, '');
    await reload(w);
    assert.equal(await text(w), '');
  },

  '5 a clear made while a save is in flight survives that save': async ({ open }) => {
    const w = await open();
    await holdSaves(w);
    await type(w, 'typed');
    await w.frame.evaluate(() => { void window.wsSaveSessionDraft(); });
    await w.frame.waitForFunction(() => window.__held.length > 0);
    await type(w, '');
    // The first save lands; the one for the clear is still waiting.
    await releaseOne(w);
    await savedContains(w, 'typed');
    await reload(w);
    assert.equal(await text(w), '');
  },

  '6 a reload before the delivery commit keeps the message': async ({ open, sent }) => {
    const w = await open(), message = 'message before commit';
    await type(w, message);
    await savedContains(w, message);
    await holdSaves(w);
    await click(w, '#csend');
    await w.frame.waitForFunction(() => window.__held.length > 0);
    assert.equal(sent.length, 0, 'the POST waits for the delivery commit');
    await reload(w);
    assert.ok(await w.frame.evaluate(message => document.querySelector('#ctext').value === message ||
      document.body.innerText.includes(message), message), 'the text survives as a draft or a recovered delivery');
  },

  '7 a send from another window stays sent after this one closes': async ({ open, sent }) => {
    const a = await open();
    await type(a, 'shared draft');
    await save(a);
    const b = await open();
    assert.equal(await text(b), 'shared draft');
    await click(b, '#csend');
    await savedEmpty(b);
    assert.equal(sent.length, 1);
    const closed = a.page.waitForEvent('close');
    await a.page.close({ runBeforeUnload: true });
    await closed;
    await reload(b);
    assert.equal(await text(b), '');
  },

  '8 a save from another window in between keeps both drafts': async ({ open }) => {
    const a = await open(), b = await open();
    // Long enough to become a text reference, short enough not to become a file.
    const long = 'textref-body-mine '.repeat(100);
    await holdSaves(a);
    await type(a, 'mine text');
    await memo(a, '#quote-next', 'memo-mine');
    await a.frame.evaluate(long => {
      const transfer = new DataTransfer();
      transfer.setData('text/plain', long);
      document.querySelector('#ctext').dispatchEvent(new ClipboardEvent('paste',
        { clipboardData: transfer, bubbles: true, cancelable: true }));
      // A topic note is saved under the key of the topic's own trigger.
      const trigger = document.querySelector('.tnote-toggle[data-bpc-key], .tnote-toggle[data-topic]');
      window.WsBoardNotes.set(trigger.getAttribute('data-bpc-key') || 'topic:' + trigger.getAttribute('data-topic'), 'topic-note-mine');
    }, long);
    assert.equal((await text(a)).includes(long), false, 'the paste became a text reference');
    await type(b, 'other window text');
    await save(b);
    await reload(a);
    await savedContains(a, 'mine text');
    const draft = JSON.stringify(await stored(a));
    for (const part of ['other window text', 'mine text', 'memo-mine', 'topic-note-mine', 'textref-body-mine']) {
      assert.ok(draft.includes(part), part + ' is preserved');
    }
    assert.deepEqual(await comments(a), ['memo-mine']);
    assert.deepEqual(await journal(a), []);
  },

  '9 a live page keeps its entry; a dead page\'s entry applies once': async ({ open }) => {
    const a = await open();
    await holdSaves(a);
    await type(a, 'from the hidden window');
    await hidden(a, true);
    assert.equal((await journal(a)).length, 1, 'the hidden window leaves an entry');
    const b = await open();
    assert.equal(await text(b), '', 'a live page\'s entry is skipped');
    assert.equal((await journal(b)).length, 1);
    const c = await open();
    await a.page.close();
    await Promise.all([reload(b), reload(c)]);
    await savedContains(b, 'from the hidden window');
    const values = [await text(b), await text(c)];
    assert.ok(values.includes('from the hidden window'));
    for (const value of values) assert.ok(value === '' || value === 'from the hidden window', 'applied once: ' + value);
    assert.deepEqual(await journal(b), []);
  },

  '10 a window capture draft never reaches the journal': async ({ open }) => {
    const w = await open();
    const result = await w.frame.evaluate(async png64 => {
      const blob = new Blob([Uint8Array.from(atob(png64), c => c.charCodeAt(0))], { type: 'image/png' });
      return window.WsComposer.addPreviewRegionCapture({
        card: 'window', rect: { x: 1, y: 2, width: 3, height: 2 }, image: blob, raster: 'ok',
        lineage: null, lineageState: 'none', note: 'unload-private-note',
        context: { v: 1, source: 'main', hits: [1], nodes: [{ id: 1, parent: null, segment: 'div.p', text: 'context', children: [] }], partial: false, truncated: false },
      });
    }, png64);
    assert.equal(result.ok, true, JSON.stringify(result));
    await save(w);
    await reload(w);
    await w.frame.locator('.wsc-capture-remove').first().waitFor({ state: 'attached' });
    assert.equal(await w.page.evaluate(() => Number(sessionStorage.getItem('unload-writes') || 0)), 0);

    // Reload the moment the retiring transfer is written.
    await w.frame.evaluate(() => {
      const put = IDBObjectStore.prototype.put;
      IDBObjectStore.prototype.put = function (value, ...args) {
        const request = put.call(this, value, ...args);
        if (value && value.handoff === 'retiring') request.addEventListener('success', () => top.location.reload(), { once: true });
        return request;
      };
    });
    const loaded = w.page.waitForEvent('load');
    await w.frame.locator('.wsc-capture-remove').first().click();
    await w.frame.evaluate(() => { void window.wsSaveSessionDraft(); });
    await loaded;
    w.frame = await frameOf(w.page);
    assert.equal(await w.page.evaluate(() => Number(sessionStorage.getItem('unload-writes') || 0)), 0,
      'no unload entry was written for a capture draft');
    assert.deepEqual(await journal(w), []);
    assert.equal(await w.frame.evaluate(() => Object.values(localStorage).some(v => v.includes('unload-private-note'))), false);
  },

  '11 a full localStorage breaks neither unload nor save': async ({ open, warnings }) => {
    const w = await open();
    await type(w, 'full storage');
    await hidden(w, true);
    await savedContains(w, 'full storage');
    await hidden(w, false);
    await type(w, 'full storage, saved');
    await save(w);
    await reload(w);
    assert.equal(await text(w), 'full storage, saved');
    assert.ok(warnings.some(line => line.startsWith('[ws-draft] unload journal write failed:')), 'the failure is diagnosed');
  },

  '12 a dead page\'s entry merges onto a protected capture row without leaking': async ({ open }) => {
    const w = await open();
    const result = await w.frame.evaluate(async png64 => {
      const blob = new Blob([Uint8Array.from(atob(png64), c => c.charCodeAt(0))], { type: 'image/png' });
      return window.WsComposer.addPreviewRegionCapture({
        card: 'window', rect: { x: 1, y: 2, width: 3, height: 2 }, image: blob, raster: 'ok',
        lineage: null, lineageState: 'none', note: 'protected-capture-note',
        context: { v: 1, source: 'main', hits: [1], nodes: [{ id: 1, parent: null, segment: 'div.p', text: 'context', children: [] }], partial: false, truncated: false },
      });
    }, png64);
    assert.equal(result.ok, true, JSON.stringify(result));
    await save(w);
    await w.frame.locator('.wsc-capture-remove').first().waitFor({ state: 'attached' });
    await w.frame.evaluate(prefix => localStorage.setItem(prefix + 'livesession:dead-capture-peer', JSON.stringify({
      v: 1, row: 'livesession', id: 'unload:dead-capture-peer:1', pageId: 'dead-capture-peer', at: Date.now() - 5000,
      draft: { text: 'plain peer unload note', capsules: [], selections: [], mentions: [], answers: {}, chips: [], bmentions: [],
        closeRequests: [], wpicks: [], wconsoles: [], refs: [], textRefs: [], lost: [], open: {}, tab: '' },
      base: '', inFlight: [],
    })), PREFIX);
    await reload(w);
    await w.frame.locator('.wsc-capture-remove').first().waitFor({ state: 'attached' });
    await w.frame.waitForFunction(() => document.querySelector('#ctext').value.includes('plain peer unload note'));
    assert.ok(await w.frame.locator('.wsc-capture-remove').count() >= 1);
    const capsules = await w.frame.evaluate(() => JSON.stringify(document.querySelector('#ctext').wsc.snapshot()));
    assert.ok(capsules.includes('protected-capture-note'), 'the capture capsule is kept: ' + capsules);
    assert.deepEqual(await journal(w), []);
    const values = await w.frame.evaluate(key => [localStorage.getItem(key) || '', ...Object.values(localStorage)], DRAFT);
    for (const part of ['protected-capture-note', 'plain peer unload note']) {
      assert.equal(values.some(value => value.includes(part)), false, part + ' stays out of localStorage');
    }
  },
};

// Scenario 10 counts journal writes across its reloads; 11 refuses them.
const inits = {
  10: () => {
    const set = Storage.prototype.setItem;
    Storage.prototype.setItem = function (key, value) {
      if (this === localStorage && key.startsWith('ws.dashboard.draft-unload.')) {
        set.call(sessionStorage, 'unload-writes', String(Number(sessionStorage.getItem('unload-writes') || 0) + 1));
      }
      return set.call(this, key, value);
    };
  },
  11: () => {
    const set = Storage.prototype.setItem;
    Storage.prototype.setItem = function (key, value) {
      if (this === localStorage && key.startsWith('ws.dashboard.draft-unload.')) {
        throw new DOMException('full', 'QuotaExceededError');
      }
      return set.call(this, key, value);
    };
  },
};

(async () => {
  const only = (process.env.WS_DRAFT_UNLOAD_SCENARIOS || '').split(',').filter(Boolean);
  const browser = await chromium.launch({ headless: true });
  const failed = [];
  try {
    for (const [name, run] of Object.entries(scenarios)) {
      const number = name.split(' ')[0];
      if (only.length && !only.includes(number)) continue;
      try {
        await fixture(browser, run, inits[number]);
        console.log('PASS ' + name);
      } catch (error) {
        failed.push(number);
        console.log('FAIL ' + name + '\n  ' + String(error && error.message || error).split('\n').slice(0, 12).join('\n  '));
      }
    }
  } finally {
    await browser.close();
  }
  assert.deepEqual(failed, [], 'failed scenarios');
  console.log('draft unload scenarios passed');
})().catch(error => { console.error(error); process.exitCode = 1; });
