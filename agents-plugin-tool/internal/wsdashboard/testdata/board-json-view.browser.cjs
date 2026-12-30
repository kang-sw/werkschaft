'use strict';
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, controls] = process.argv.slice(2);
const shots = process.env.WS_BOARD_HOLD_SHOTS;
const frameSelector = '#p1 > .entry-body iframe.doc-frame';
const resetText = /^(Some view choices were reset after this update\.|업데이트로 일부 보기 선택이 초기화되었습니다\.)$/;

async function checkRejectedMessages(frame) {
  // Synchronous dispatch gives each negative case its own delivery barrier.
  const accepted = await frame.evaluate(f => {
    const source = f.contentWindow, rows = f.wbViewState;
    const message = { wbDoc: 'view-state', docKey: f.dataset.docKey,
      generation: f.wbMeasureGen, revision: f.wbViewRevision, rows: [] };
    const invalid = {
      source: {}, key: { docKey: 'entry:e9999' },
      generation: { generation: message.generation - 1 }, revision: { revision: message.revision - 1 },
      future: { revision: message.revision + 1 },
      count: { rows: Array(33).fill(rows[0]) }, arity: { rows: [rows[0].slice(1)] },
      object: { rows: [[...rows[0].slice(0, 5), {}]] },
      length: { rows: [[...rows[0].slice(0, 5), 'x'.repeat(129)]] },
      control: { rows: [['metrics', 'report', 'bad', 'tab', 'value:b', '']] }
    };
    for (const [name, patch] of Object.entries(invalid)) {
      dispatchEvent(new MessageEvent('message', {
        source: name === 'source' ? window : source, data: { ...message, ...patch }
      }));
      if (f.wbViewState !== rows) return name;
    }
    return null;
  });
  assert.equal(accepted, null, 'host rejects foreign, stale and malformed view messages');
}

async function run(browser) {
  const tab = await browser.newPage({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
  applyDefaultTimeouts(tab);
  const errors = [], sockets = [];
  tab.on('pageerror', e => errors.push(e.message));
  tab.on('websocket', ws => sockets.push(ws.url()));
  await tab.goto(base + '/s/boardsession');
  const host = tab.locator('iframe.sframe.on');
  await host.waitFor();
  const page = await (await host.elementHandle()).contentFrame();
  const panel = page.locator('#p1'), frame = page.locator(frameSelector);
  const report = page.frameLocator(frameSelector);
  const toast = page.locator('#wstoasts[role="status"] .wst-body').filter({ hasText: resetText });
  const tile = id => report.locator('.wsv-tile[data-node-id="' + id + '"]');
  const details = report.getByRole('tab', { name: 'Details' });
  const toggle = report.locator('[data-ws-toggle]');
  const notes = report.locator('[data-ws-set]');
  const metricsText = report.getByText('Metrics expanded', { exact: true });
  const notesText = report.getByText('Notes expanded', { exact: true });
  const snapshot = () => frame.evaluate(f => f.wbViewState);
  const shot = async name => {
    if (shots) await tab.screenshot({ path: path.join(shots, 'board-view-' + name + '.png') });
  };
  const stats = () => page.evaluate(() => {
    const { deltas, patched, slow, fallback } = __wsBoardJsonStats;
    return { deltas, patched, slow, fallback, pending: WsBoardState().pending.length };
  });
  async function update(op, sheet, reset) {
    const before = await stats();
    const old = await frame.elementHandle(), shell = await panel.elementHandle();
    const previous = await old.evaluate(f => f.dataset.docKey);
    assert.equal((await fetch(controls + '?op=' + op)).status, 204);
    await page.waitForFunction(n => __wsBoardJsonStats.deltas > n, before.deltas);
    await page.waitForFunction(f => !f.isConnected, old);
    await old.dispose();
    await page.waitForFunction(selector => {
      const f = document.querySelector(selector);
      return f && !f.wbNext && !f.wbOut && !f.wbOld && !f.wbCancelReveal &&
        f.dataset.docKey === 'entry:' + f.closest('[data-panel="p1"]').id;
    }, frameSelector);
    if (sheet) assert.equal(await shell.evaluate(p => p.isConnected && p.hasAttribute('data-max')), true);
    await shell.dispose();
    const key = await frame.getAttribute('data-doc-key');
    assert.notEqual(key, previous);
    assert.equal(await frame.evaluate(f => f.sandbox.contains('allow-scripts') && !f.sandbox.contains('allow-same-origin')), true);
    const promoted = await (await frame.elementHandle()).contentFrame();
    await promoted.waitForLoadState('load');
    const marker = report.locator('.doc-body > p').first();
    assert.equal(await marker.isVisible(), true, 'revision paragraph is visible');
    assert.equal(await marker.evaluate(p => {
      // Word diffs keep deleted text beside the current revision.
      const current = p.cloneNode(true);
      current.querySelectorAll('del.pdg-w').forEach(n => n.remove());
      return current.textContent.trim();
    }), op);
    if (reset) await toast.waitFor();
    else assert.equal(await toast.count(), 0);
    assert.deepEqual(await stats(), { ...before, deltas: before.deltas + 1, patched: before.patched + 1, pending: 0 });
    console.log(op, previous, '->', key, JSON.stringify(await stats()));
  }
  async function verifyChoices() {
    await report.getByText('Details selected', { exact: true }).waitFor();
    await metricsText.waitFor();
    await notesText.waitFor();
    await tile('B').waitFor();
    assert.equal(await details.getAttribute('aria-selected'), 'true');
    assert.equal(await tile('B').getAttribute('data-ws-active'), 'true');
    assert.deepEqual(await report.locator('.wsv-view').evaluateAll(views =>
      views.map(v => v.querySelector('.wsv-trigger').textContent.trim())), ['Show notes', 'Show metrics']);
    assert.equal(await toast.count(), 0);
  }

  try {
    await page.waitForFunction(() => window.WsBoardAnchor?.select && window.__wsBoardJsonStats?.snapshots === 1);
    assert.ok(sockets.some(url => url.includes('board_json_v1')));
    await page.locator('section.topic[data-topic="alpha"]').evaluate(el => WsBoardAnchor.select(el, { smooth: false }));
    await frame.waitFor();
    // The first state reply follows view-ready. Wait for the acknowledgement
    // so clicks cannot race the initial restore across the sandbox boundary.
    await page.waitForFunction(selector => {
      const f = document.querySelector(selector);
      return f?.wbViewRevision > 0 && f.wbViewState === null;
    }, frameSelector);
    assert.equal(await report.locator('.wsv-view').count(), 2, 'both keyed views compiled');
    assert.equal(await panel.getAttribute('data-max'), null);
    await details.click();
    await toggle.click();
    await tile('B').click();
    await notes.click();
    await page.waitForFunction(selector => document.querySelector(selector)?.wbViewState?.length === 4, frameSelector);
    const rows = await snapshot();
    assert.deepEqual(rows, [
      ['metrics', 'report', 'tab', 'tab', 'value:b', ''],
      ['metrics', 'report', 'toggle', 'open', 'true', 'true'],
      ['metrics', 'report', 'node', 'Flow', 'flowchart', 'B'],
      ['notes', 'report', 'set', 'open', 'true', 'true']
    ]);
    await update('view-reorder', false, false);
    await verifyChoices();
    await checkRejectedMessages(frame);
    assert.deepEqual(await snapshot(), rows);
    await panel.locator('.entry-panel-tools > .d-max').click();
    await page.locator('#p1[data-max]').waitFor();
    await update('view-sheet', true, false);
    await verifyChoices();
    await shot('retained');

    await update('view-invalid', true, true);
    await shot('partial-reset');
    await tile('C').waitFor();
    assert.equal(await details.count(), 0);
    assert.equal(await report.getByRole('tab', { name: 'Overview' }).getAttribute('aria-selected'), 'true');
    assert.equal(await report.locator('.wsv-tile[data-ws-active="true"]').count(), 0);
    assert.equal(await metricsText.isVisible(), true);
    assert.equal(await notesText.isVisible(), true);
    assert.deepEqual(await snapshot(), [rows[1], rows[3]]);
    await toast.waitFor({ state: 'detached' });

    await update('view-kind', true, true);
    assert.equal(await toggle.isVisible(), true);
    assert.equal(await toggle.getAttribute('aria-pressed'), 'false');
    assert.equal(await metricsText.isVisible(), false);
    assert.equal(await notesText.isVisible(), true);
    assert.deepEqual(await snapshot(), [rows[3]]);
    await toast.waitFor({ state: 'detached' });

    await update('view-plain', true, true);
    await report.getByText('Report without views.', { exact: true }).waitFor();
    assert.equal(await report.locator('.wsv-view').count(), 0);
    assert.equal(await snapshot(), null);
    await toast.waitFor({ state: 'detached' });

    // Repopulate a choice before a real session reset so teardown cannot
    // pass just because the previous revision had no views.
    await update('view-start', true, false);
    await toggle.click();
    await page.waitForFunction(selector => document.querySelector(selector)?.wbViewState?.length === 1, frameSelector);
    const outgoing = await frame.elementHandle();
    await host.evaluate(el => el.contentWindow.postMessage({
      wsShell: 'swap', rid: 'livesession', path: '/s/livesession', hash: '', anchor: ''
    }, location.origin));
    await page.waitForFunction(f => !f.isConnected && WsSessionState().rid === 'livesession', outgoing);
    assert.equal(await outgoing.evaluate(f => f.wbViewState), null);
    await outgoing.dispose();
    assert.deepEqual(errors, []);
  } catch (e) {
    console.error('view diagnostics', errors, await page.evaluate(() => ({
      stats: window.__wsBoardJsonStats, pending: window.WsBoardState?.().pending,
      frames: [...document.querySelectorAll('#p1 .doc-frame')].map(f =>
        [f.dataset.docKey, f.wbViewRevision, f.wbViewState, f.wbNext, f.wbOut]),
      notices: document.querySelector('#wstoasts')?.textContent
    })), await report.locator('.doc-body').evaluateAll(nodes => nodes.map(n => n.innerText.slice(0, 300))));
    throw e;
  }
}

(async () => {
  const browser = await chromium.launch();
  try { await run(browser); } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
