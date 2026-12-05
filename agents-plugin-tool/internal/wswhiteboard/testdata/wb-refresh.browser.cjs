'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);

const assets = path.join(__dirname, '../assets');
const pill = fs.readFileSync(path.join(assets, 'pill.js'), 'utf8');
const rail = fs.readFileSync(path.join(assets, 'rail.js'), 'utf8');

(async () => {
  const browser = await chromium.launch({headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? {executablePath: process.env.WS_CHROMIUM_EXECUTABLE} : {})});
  try {
    const page = await browser.newPage({viewport: {width: 1000, height: 700}, reducedMotion: 'reduce'});
    const errors = [];
    page.on('pageerror', error => errors.push(String(error)));
    await page.setContent(`<!doctype html><html data-rid="refresh-a"><head>
      <style>
        html, body { margin: 0; padding: 0; }
        #bcol { height: 620px; overflow: auto; background: #141518; color: #e7e7e4; }
        .topic { min-height: 900px; position: relative; }
        .tophead { position: sticky; top: 0; height: 42px; z-index: 2; background: #1e2024; }
        .tbody { padding: 18px 20px; }
        .card.policy { height: 64px; margin-bottom: 24px; background: #2b2d32; }
        details.entry-panel { margin-top: 12px; background: #1e2024; }
        details.entry-panel > summary { min-height: 54px; padding: 12px; box-sizing: border-box; }
        details.entry-panel > div { height: 650px; padding: 12px; }
        .oq-wrap { position: sticky; height: 0; z-index: 4; }
      </style>
    </head><body><div id="bcol">
      <section class="topic" data-topic="first">
        <div class="tophead">First topic</div>
        <div class="tbody">
          <div class="card policy" id="item-1">Pending question</div>
          <details class="entry-panel" open><summary>Stable panel header</summary><div>Panel body</div></details>
        </div>
      </section>
      <section class="topic" data-topic="second"><div class="tophead">Second topic</div><div class="tbody">More board</div></section>
    </div></body></html>`);
    await page.evaluate(() => {
      window.wsT = key => key;
      window.wbForm = function () {
        eval(window.__wbPillSource);
        eval(window.__wbRailSource);
      };
    });
    await page.evaluate(({pill, rail}) => {
      window.__wbPillSource = pill;
      window.__wbRailSource = rail;
      window.wbForm();
      window.wbPill.pending = 2;
      document.getElementById('bcol').scrollTop = 130;
    }, {pill, rail});
    await page.waitForTimeout(120);

    const initial = await page.evaluate(() => {
      const summary = document.querySelector('details.entry-panel > summary');
      const pill = document.querySelector('.wb-oq-top > .oq-pill');
      return {stuck: summary.classList.contains('wb-panel-stuck'), comp: summary.parentElement.style.getPropertyValue('--wb-stuck-comp'),
        pill, pillVisible: !!pill && !pill.hidden, pillConnected: !!pill && pill.isConnected};
    });
    assert.equal(initial.stuck, true, 'the panel header is stuck before the incremental refresh');
    assert.notEqual(initial.comp, '', 'stuck panel compensation is published');
    assert.equal(initial.pillVisible, true, 'the pending jump pill is visible before the incremental refresh');
    assert.equal(initial.pillConnected, true);

    const refreshResult = await page.evaluate(async () => {
      const board = document.getElementById('bcol');
      const summary = document.querySelector('details.entry-panel > summary');
      const pill = document.querySelector('.wb-oq-top > .oq-pill');
      const state = {panelDrops: 0, compDrops: 0, pillRemovals: 0, pillHides: 0};
      const observer = new MutationObserver(records => records.forEach(record => {
        if (record.type === 'attributes' && record.target === summary && record.attributeName === 'class' &&
            (record.oldValue || '').split(/\s+/).includes('wb-panel-stuck') && !summary.classList.contains('wb-panel-stuck')) state.panelDrops++;
        if (record.type === 'attributes' && record.target === summary.parentElement && record.attributeName === 'style' &&
            (record.oldValue || '').includes('--wb-stuck-comp') && !summary.parentElement.style.getPropertyValue('--wb-stuck-comp')) state.compDrops++;
        if (record.type === 'attributes' && record.target === pill && record.attributeName === 'hidden' && pill.hidden) state.pillHides++;
        if (record.type === 'childList' && Array.from(record.removedNodes).includes(pill)) state.pillRemovals++;
      }));
      observer.observe(board, {subtree: true, childList: true, attributes: true, attributeOldValue: true, attributeFilter: ['class', 'style', 'hidden']});
      const before = {summary, pill, comp: summary.parentElement.style.getPropertyValue('--wb-stuck-comp')};
      document.querySelector('.tbody').insertAdjacentHTML('beforeend', '<p data-incremental="1">Incremental SSE update</p>');
      window.wbForm();
      const sync = {sameSummary: document.querySelector('details.entry-panel > summary') === before.summary,
        samePill: document.querySelector('.wb-oq-top > .oq-pill') === before.pill,
        stuck: before.summary.classList.contains('wb-panel-stuck'),
        comp: before.summary.parentElement.style.getPropertyValue('--wb-stuck-comp'),
        pillVisible: !before.pill.hidden, pillConnected: before.pill.isConnected};
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      observer.disconnect();
      return {sync, state, after: {stuck: before.summary.classList.contains('wb-panel-stuck'),
        comp: before.summary.parentElement.style.getPropertyValue('--wb-stuck-comp'),
        pillVisible: !before.pill.hidden, pillConnected: before.pill.isConnected}};
    });
    assert.equal(refreshResult.sync.sameSummary, true, JSON.stringify(refreshResult));
    assert.equal(refreshResult.sync.samePill, true, JSON.stringify(refreshResult));
    assert.equal(refreshResult.sync.stuck, true, JSON.stringify(refreshResult));
    assert.notEqual(refreshResult.sync.comp, '', JSON.stringify(refreshResult));
    assert.equal(refreshResult.sync.pillVisible, true, JSON.stringify(refreshResult));
    assert.equal(refreshResult.sync.pillConnected, true, JSON.stringify(refreshResult));
    assert.deepEqual(refreshResult.state, {panelDrops: 0, compDrops: 0, pillRemovals: 0, pillHides: 0}, JSON.stringify(refreshResult));
    assert.equal(refreshResult.after.stuck, true, JSON.stringify(refreshResult));
    assert.notEqual(refreshResult.after.comp, '', JSON.stringify(refreshResult));
    assert.equal(refreshResult.after.pillVisible, true, JSON.stringify(refreshResult));
    assert.equal(refreshResult.after.pillConnected, true, JSON.stringify(refreshResult));

    const cleanup = await page.evaluate(async () => {
      const oldBoard = document.getElementById('bcol');
      const oldPill = oldBoard.querySelector('.wb-oq-top > .oq-pill');
      const oldSummary = oldBoard.querySelector('details.entry-panel > summary');
      oldSummary.closest('details').remove();
      window.wbForm();
      await new Promise(requestAnimationFrame);
      const removedPanelClean = !oldSummary.isConnected && !oldSummary.classList.contains('wb-panel-stuck');
      const nextBoard = oldBoard.cloneNode(true);
      nextBoard.id = 'bcol';
      document.body.replaceChild(nextBoard, oldBoard);
      document.documentElement.setAttribute('data-rid', 'refresh-b');
      window.wbForm();
      await new Promise(requestAnimationFrame);
      return {removedPanelClean, oldPillConnected: oldPill.isConnected,
        newPillCount: nextBoard.querySelectorAll('.wb-oq-top > .oq-pill').length};
    });
    assert.equal(cleanup.removedPanelClean, true, JSON.stringify(cleanup));
    assert.equal(cleanup.oldPillConnected, false, JSON.stringify(cleanup));
    assert.equal(cleanup.newPillCount, 1, JSON.stringify(cleanup));
    assert.deepEqual(errors, [], errors.join('\n'));
    console.log('whiteboard refresh Chromium regression: PASS');
  } finally {
    await browser.close();
  }
})();
