// Real Chromium/CDP microfixture for the composite retention collector
// (composite-retention.cjs) and its direct post-GC assertions
// (composite-classify.cjs). It runs the actual collector, the actual
// injectRetention selector cases, and the actual retentionChecks assertions
// without the full dashboard fixture.
'use strict';

const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { measureRetained, injectRetention } = require('./composite-retention.cjs');
const { retentionChecks } = require('./composite-classify.cjs');

const SESSION_URL = 'http://composite-retention.test/session';
const DOC = 'main-doc';
const SIBLING_DOC = 'sibling-doc';
const SELECTORS = ['topic-stream-root', 'topic-stream-listener', 'history-gap-root', 'history-gap-listener'];
const CYCLES = [-1, 0, 1, 2];

const zeroCounts = () => ({
  'topic-stream': { roots: 0, listeners: 0 },
  'history-gap': { roots: 0, listeners: 0 },
});
const rowName = (cls, key) => 'retained detached .' + cls + ' ' + key + ' after GC vs cycle 0';
const failedRows = rows => rows.filter(r => !r.ok).map(r => r.name).sort();
function assertRetentionRows(first, current, expectedFailures) {
  assert.deepEqual(failedRows(retentionChecks(first, current)), expectedFailures.slice().sort());
}

function sessionHtml(withSibling) {
  return `<!doctype html><html><body><script>
    window.__cmp = {
      doc: window.top === window ? ${JSON.stringify(DOC)} : ${JSON.stringify(SIBLING_DOC)},
      leak: []
    };
    if (window.top === window && ${withSibling ? 'true' : 'false'}) {
      const frame = document.createElement('iframe');
      frame.name = 'sibling';
      frame.src = location.href;
      document.body.appendChild(frame);
    }
  </script></body></html>`;
}

async function openSession(browser, { withSibling = false } = {}) {
  const context = await browser.newContext();
  applyDefaultTimeouts(context);
  await context.route('http://composite-retention.test/**', route => route.fulfill({
    status: 200,
    contentType: 'text/html',
    body: sessionHtml(withSibling),
  }));
  const page = await context.newPage();
  applyDefaultTimeouts(page);
  const cdp = await context.newCDPSession(page);
  await page.goto(SESSION_URL);
  if (withSibling) {
    await waitUntil('same-URL sibling frame ready', async () => {
      const frames = page.frames().filter(f => f.url() === SESSION_URL);
      if (frames.length < 2) return { ok: false, detail: 'frames=' + frames.length };
      for (const frame of frames) {
        const doc = await frame.evaluate(() => window.__cmp && window.__cmp.doc).catch(() => '');
        if (!doc) return { ok: false, detail: 'frame missing __cmp' };
      }
      return true;
    });
  }
  return { context, page, cdp };
}

async function runCleanScenario(browser) {
  const { context, page, cdp } = await openSession(browser);
  try {
    // Connected subjects and their listeners are not detached retention.
    await page.evaluate(() => {
      for (const cls of ['topic-stream', 'history-gap']) {
        const el = document.createElement('div');
        el.className = cls;
        const span = document.createElement('span');
        el.appendChild(span);
        el.addEventListener('click', () => {});
        document.body.appendChild(el);
      }
    });
    const first = await measureRetained(cdp, DOC);
    assert.deepEqual(first, zeroCounts(), 'clean control ignores connected subjects');
    for (const inject of ['', 'clean']) {
      for (const cycle of CYCLES) await page.evaluate(injectRetention, { inject, cycle });
    }
    for (let i = 0; i < 3; i++) {
      const counts = await measureRetained(cdp, DOC);
      assert.deepEqual(counts, zeroCounts(), 'clean control remains zero after repeated full GC');
      assertRetentionRows(first, counts, []);
    }
  } finally {
    await context.close();
  }
}

async function runInjectionScenario(browser, inject) {
  const match = /^(topic-stream|history-gap)-(root|listener)$/.exec(inject);
  assert.ok(match, 'known retention selector: ' + inject);
  const cls = match[1], kind = match[2];
  const other = cls === 'topic-stream' ? 'history-gap' : 'topic-stream';
  const { context, page, cdp } = await openSession(browser);
  try {
    const samples = new Map();
    for (const cycle of CYCLES) {
      await page.evaluate(injectRetention, { inject, cycle });
      const counts = await measureRetained(cdp, DOC);
      samples.set(cycle, counts);
      assert.deepEqual(counts[other], { roots: 0, listeners: 0 }, `${inject} cycle ${cycle} other class`);
      if (kind === 'root') {
        assert.deepEqual(counts[cls], { roots: cycle <= 0 ? 0 : cycle, listeners: 0 }, `${inject} cycle ${cycle}`);
      } else {
        assert.deepEqual(counts[cls], { roots: cycle < 0 ? 0 : 1, listeners: cycle <= 0 ? 0 : cycle }, `${inject} cycle ${cycle}`);
      }
    }
    const first = samples.get(0);
    for (const cycle of [1, 2]) {
      assertRetentionRows(first, samples.get(cycle), [rowName(cls, kind === 'root' ? 'roots' : 'listeners')]);
    }
    // Measuring twice at the same cycle does not change the retained counts.
    assert.deepEqual(await measureRetained(cdp, DOC), samples.get(2), `${inject} repeated measurement stable`);

    // The subject is a nested match under an unrelated parent, retained only
    // by a descendant; listeners live on that descendant, not on the root.
    const shape = await page.evaluate(cls => {
      const cmp = window.__cmp;
      const leaf = cmp.leak[0];
      const root = leaf.getRootNode();
      const subject = leaf.closest('.' + cls);
      return {
        leak: cmp.leak.length,
        leafTag: leaf.tagName,
        leafConnected: leaf.isConnected,
        subjectDetached: !subject.isConnected,
        rootIsSubject: root === subject,
        rootMatchesSubject: !!root.matches && root.matches('.' + cls),
        subjectsInRoot: root.querySelectorAll ? root.querySelectorAll('.' + cls).length : 0,
        parentTag: subject.parentElement && subject.parentElement.tagName,
      };
    }, cls);
    assert.equal(shape.leafTag, 'SPAN');
    assert.equal(shape.leafConnected, false);
    assert.equal(shape.subjectDetached, true);
    assert.equal(shape.rootIsSubject, false, `${inject} tree root is the unrelated parent`);
    assert.equal(shape.rootMatchesSubject, false);
    assert.equal(shape.subjectsInRoot, 1);
    assert.equal(shape.parentTag, 'DIV');
    assert.equal(shape.leak, kind === 'root' ? 2 : 1);

    // Clear after the probe and repeat full GC: the measurement must not
    // retain the detached subtrees it inspected.
    await page.evaluate(() => { window.__cmp.leak = []; });
    let previous = null;
    for (let i = 0; i < 3; i++) {
      await cdp.send('HeapProfiler.collectGarbage');
      const counts = await measureRetained(cdp, DOC);
      assert.deepEqual(counts, zeroCounts(), `${inject} cleared measurement ${i} shows no retained DOM`);
      if (previous) assertRetentionRows(previous, counts, []);
      previous = counts;
    }
  } finally {
    await context.close();
  }
}

async function runSiblingScenario(browser) {
  const { context, page, cdp } = await openSession(browser, { withSibling: true });
  try {
    const frames = page.frames().filter(f => f.url() === SESSION_URL);
    assert.equal(frames.length, 2, 'main and same-URL sibling frames');
    let main = null, sibling = null;
    for (const frame of frames) {
      const info = await frame.evaluate(() => ({ doc: window.__cmp && window.__cmp.doc, top: window.top === window }));
      if (info.top) main = frame;
      else sibling = frame;
      assert.ok(info.doc === DOC || info.doc === SIBLING_DOC);
    }
    assert.ok(main && sibling, 'both same-URL frames found');
    assert.equal(await main.evaluate(() => window.__cmp.doc), DOC);
    assert.equal(await sibling.evaluate(() => window.__cmp.doc), SIBLING_DOC);

    // A sibling with the same URL is selected by its token, not its URL.
    await sibling.evaluate(injectRetention, { inject: 'topic-stream-root', cycle: 1 });
    assert.deepEqual(await measureRetained(cdp, DOC), zeroCounts(), 'sibling context not counted in main');
    const siblingCounts = await measureRetained(cdp, SIBLING_DOC);
    assert.deepEqual(siblingCounts, {
      'topic-stream': { roots: 1, listeners: 0 },
      'history-gap': { roots: 0, listeners: 0 },
    });

    await main.evaluate(injectRetention, { inject: 'history-gap-listener', cycle: 0 });
    await main.evaluate(injectRetention, { inject: 'history-gap-listener', cycle: 1 });
    const mainCounts = await measureRetained(cdp, DOC);
    assert.deepEqual(mainCounts, {
      'topic-stream': { roots: 0, listeners: 0 },
      'history-gap': { roots: 1, listeners: 1 },
    });
    assertRetentionRows(zeroCounts(), mainCounts, [rowName('history-gap', 'roots'), rowName('history-gap', 'listeners')]);

    // Two same-URL default contexts with the same token are ambiguous.
    await sibling.evaluate(token => { window.__cmp.doc = token; }, DOC);
    await assert.rejects(measureRetained(cdp, DOC), /unique session execution context/);

    // The failed sample still releases its object group; restoring the token
    // and clearing both leaks returns both contexts to zero after full GC.
    await sibling.evaluate(token => { window.__cmp.doc = token; }, SIBLING_DOC);
    await main.evaluate(() => { window.__cmp.leak = []; });
    await sibling.evaluate(() => { window.__cmp.leak = []; });
    for (let i = 0; i < 2; i++) {
      await cdp.send('HeapProfiler.collectGarbage');
      assert.deepEqual(await measureRetained(cdp, DOC), zeroCounts(), 'main release proof');
      assert.deepEqual(await measureRetained(cdp, SIBLING_DOC), zeroCounts(), 'sibling release proof');
    }
  } finally {
    await context.close();
  }
}

async function main() {
  const browser = await chromium.launch({ headless: true });
  try {
    await runCleanScenario(browser);
    for (const inject of SELECTORS) await runInjectionScenario(browser, inject);
    await runSiblingScenario(browser);
  } finally {
    await browser.close();
  }
}

main().then(() => {
  console.log('composite retention microfixture passed: clean, ' + SELECTORS.join(', ') + ', same-URL sibling');
}, err => {
  console.error(err);
  process.exitCode = 1;
});
