'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);

const {readAssetSource} = require('../../wsdashboard/testdata/asset-source.cjs');
const assets = path.join(__dirname, '../assets');
const phase = fs.readFileSync(path.join(assets, 'layout-phase.js'), 'utf8');
const pill = readAssetSource('wswhiteboard', 'pill.js');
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
        .entry-panel { display: grid; grid-template-columns: minmax(0, 1fr) auto; margin-top: 12px; background: #1e2024; }
        .entry-panel > .entry-panel-head { width: 100%; min-height: 54px; padding: 12px; box-sizing: border-box; }
        .entry-panel > .entry-panel-tools { align-self: start; height: 22px; }
        .entry-panel > .entry-body { grid-column: 1 / -1; height: 650px; padding: 12px; }
        .entry-panel > .entry-body[hidden] { display: none; }
        .oq-wrap { position: sticky; height: 0; z-index: 4; }
      </style>
    </head><body><div id="bcol">
      <section class="topic" data-topic="first">
        <div class="tophead">First topic</div>
        <div class="tbody">
          <div class="card policy" id="item-1">Pending question</div>
          <div class="entry-panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true">Stable panel header</button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="entry-body">Panel body</div></div>
        </div>
      </section>
      <section class="topic" data-topic="second"><div class="tophead">Second topic</div><div class="tbody">More board</div></section>
    </div></body></html>`);
    await page.evaluate(() => {
      const nativeRAF = window.requestAnimationFrame.bind(window);
      const metrics = {rafCallbacks: 0, resizeCallbacks: 0, observeCalls: 0, unobserveCalls: 0};
      window.__wbRailMetrics = metrics;
      window.__wbNativeRAF = nativeRAF;
      window.requestAnimationFrame = callback => nativeRAF(timestamp => {
        metrics.rafCallbacks++;
        callback(timestamp);
      });
      window.__wbWaitFrames = count => new Promise(resolve => {
        const wait = () => count-- > 0 ? nativeRAF(wait) : resolve();
        wait();
      });
      const NativeResizeObserver = window.ResizeObserver;
      window.ResizeObserver = class {
        constructor(callback) {
          this.observer = new NativeResizeObserver(entries => {
            metrics.resizeCallbacks++;
            callback(entries);
          });
        }
        observe(element) {
          metrics.observeCalls++;
          this.observer.observe(element);
        }
        unobserve(element) {
          metrics.unobserveCalls++;
          this.observer.unobserve(element);
        }
        disconnect() { this.observer.disconnect(); }
      };
    });
    await page.evaluate(() => {
      window.wsT = key => key;
      window.wbForm = function () {
        eval(window.__wbPillSource);
        eval(window.__wbRailSource);
      };
    });
    await page.evaluate(({pill, rail, phase}) => {
      (0, eval)(phase);
      window.__wbPillSource = pill;
      window.__wbRailSource = rail;
      window.wbForm();
      document.getElementById('bcol').scrollTop = 130;
    }, {pill, rail, phase});
    await page.waitForFunction(() => {
      const count = document.querySelector('.wb-oq-top > .oq-pill:not([hidden]) .oq-seg[data-k="open"]:not([hidden]) .n');
      return count?.textContent === '1' && document.querySelector('.entry-panel-head.wb-panel-stuck') &&
        window.__wbRailMetrics.resizeCallbacks > 0 && !Object.values(window.wsLayoutScheduler.pending()).some(Boolean);
    });

    const initialIdle = await page.evaluate(async () => {
      const before = {...window.__wbRailMetrics};
      await window.__wbWaitFrames(8);
      const after = window.__wbRailMetrics;
      return {raf: after.rafCallbacks - before.rafCallbacks,
        resize: after.resizeCallbacks - before.resizeCallbacks};
    });
    assert.deepEqual(initialIdle, {raf: 0, resize: 0}, `initial rail did not settle: ${JSON.stringify(initialIdle)}`);

    const initial = await page.evaluate(() => {
      const head = document.querySelector('.entry-panel > .entry-panel-head');
      const pill = document.querySelector('.wb-oq-top > .oq-pill');
      return {stuck: head.classList.contains('wb-panel-stuck'), comp: head.parentElement.style.getPropertyValue('--wb-stuck-comp'),
        pill, pillVisible: !!pill && !pill.hidden, pillConnected: !!pill && pill.isConnected};
    });
    assert.equal(initial.stuck, true, 'the panel header is stuck before the incremental refresh');
    assert.notEqual(initial.comp, '', 'stuck panel compensation is published');
    assert.equal(initial.pillVisible, true, 'the open question pill is visible before the incremental refresh');
    assert.equal(initial.pillConnected, true);

    const refreshResult = await page.evaluate(async () => {
      const board = document.getElementById('bcol');
      const head = document.querySelector('.entry-panel > .entry-panel-head');
      const pill = document.querySelector('.wb-oq-top > .oq-pill');
      const state = {panelDrops: 0, compDrops: 0, pillRemovals: 0, pillHides: 0};
      const beforeMetrics = {...window.__wbRailMetrics};
      const observer = new MutationObserver(records => records.forEach(record => {
        if (record.type === 'attributes' && record.target === head && record.attributeName === 'class' &&
            (record.oldValue || '').split(/\s+/).includes('wb-panel-stuck') && !head.classList.contains('wb-panel-stuck')) state.panelDrops++;
        if (record.type === 'attributes' && record.target === head.parentElement && record.attributeName === 'style' &&
            (record.oldValue || '').includes('--wb-stuck-comp') && !head.parentElement.style.getPropertyValue('--wb-stuck-comp')) state.compDrops++;
        if (record.type === 'attributes' && record.target === pill && record.attributeName === 'hidden' && pill.hidden) state.pillHides++;
        if (record.type === 'childList' && Array.from(record.removedNodes).includes(pill)) state.pillRemovals++;
      }));
      observer.observe(board, {subtree: true, childList: true, attributes: true, attributeOldValue: true, attributeFilter: ['class', 'style', 'hidden']});
      const before = {head, pill, comp: head.parentElement.style.getPropertyValue('--wb-stuck-comp')};
      document.querySelector('.tbody').insertAdjacentHTML('beforeend', '<div class="entry-panel" data-incremental="1"><button type="button" class="entry-panel-head" aria-expanded="false">Incremental SSE panel</button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="false"></button></span><div class="entry-body" hidden>Incremental SSE body</div></div>');
      window.wbForm();
      const sync = {sameHead: document.querySelector('.entry-panel > .entry-panel-head') === before.head,
        samePill: document.querySelector('.wb-oq-top > .oq-pill') === before.pill,
        stuck: before.head.classList.contains('wb-panel-stuck'),
        comp: before.head.parentElement.style.getPropertyValue('--wb-stuck-comp'),
        pillVisible: !before.pill.hidden, pillConnected: before.pill.isConnected};
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      await window.__wbWaitFrames(4);
      const afterUpdate = {...window.__wbRailMetrics};
      await window.__wbWaitFrames(8);
      const idle = window.__wbRailMetrics;
      observer.disconnect();
      return {sync, state, delivery: {observe: afterUpdate.observeCalls - beforeMetrics.observeCalls,
          resize: afterUpdate.resizeCallbacks - beforeMetrics.resizeCallbacks},
        idle: {raf: idle.rafCallbacks - afterUpdate.rafCallbacks,
          resize: idle.resizeCallbacks - afterUpdate.resizeCallbacks}, after: {stuck: before.head.classList.contains('wb-panel-stuck'),
        comp: before.head.parentElement.style.getPropertyValue('--wb-stuck-comp'),
        pillVisible: !before.pill.hidden, pillConnected: before.pill.isConnected,
        incrementalPanel: !!document.querySelector('[data-incremental="1"]')}};
    });
    assert.equal(refreshResult.sync.sameHead, true, JSON.stringify(refreshResult));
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
    assert.equal(refreshResult.after.incrementalPanel, true, JSON.stringify(refreshResult));
    assert.ok(refreshResult.delivery.observe > 0, JSON.stringify(refreshResult));
    assert.deepEqual({raf: refreshResult.idle.raf, resize: refreshResult.idle.resize}, {raf: 0, resize: 0}, JSON.stringify(refreshResult));

    const resizeResult = await page.evaluate(async () => {
      const panel = document.querySelector('.entry-panel');
      const body = panel.querySelector(':scope > .entry-body');
      const beforeHeight = body.getBoundingClientRect().height;
      const before = {...window.__wbRailMetrics};
      body.style.height = '900px';
      await window.__wbWaitFrames(4);
      const afterHeight = body.getBoundingClientRect().height;
      const delivered = {...window.__wbRailMetrics};
      await window.__wbWaitFrames(8);
      const after = window.__wbRailMetrics;
      return {beforeHeight, afterHeight,
        delivery: delivered.resizeCallbacks - before.resizeCallbacks,
        idle: {resize: after.resizeCallbacks - delivered.resizeCallbacks,
          raf: after.rafCallbacks - delivered.rafCallbacks}};
    });
    assert.ok(resizeResult.afterHeight > resizeResult.beforeHeight, JSON.stringify(resizeResult));
    assert.ok(resizeResult.delivery > 0, JSON.stringify(resizeResult));
    assert.deepEqual(resizeResult.idle, {raf: 0, resize: 0}, JSON.stringify(resizeResult));

    const cleanup = await page.evaluate(async () => {
      const oldBoard = document.getElementById('bcol');
      const incrementalPanel = oldBoard.querySelector('[data-incremental="1"]');
      incrementalPanel.remove();
      window.wbForm();
      await window.__wbWaitFrames(4);
      const removedIncrementalPanel = !incrementalPanel.isConnected;
      const oldPill = oldBoard.querySelector('.wb-oq-top > .oq-pill');
      const oldHead = oldBoard.querySelector('.entry-panel > .entry-panel-head');
      oldHead.remove();
      window.wbForm();
      await new Promise(requestAnimationFrame);
      const removedPanelClean = !oldHead.isConnected && !oldHead.classList.contains('wb-panel-stuck');
      const nextBoard = oldBoard.cloneNode(true);
      nextBoard.id = 'bcol';
      document.body.replaceChild(nextBoard, oldBoard);
      document.documentElement.setAttribute('data-rid', 'refresh-b');
      window.wbForm();
      await new Promise(requestAnimationFrame);
      return {removedPanelClean, removedIncrementalPanel, oldPillConnected: oldPill.isConnected,
        newPillCount: nextBoard.querySelectorAll('.wb-oq-top > .oq-pill').length};
    });
    assert.equal(cleanup.removedPanelClean, true, JSON.stringify(cleanup));
    assert.equal(cleanup.removedIncrementalPanel, true, JSON.stringify(cleanup));
    assert.equal(cleanup.oldPillConnected, false, JSON.stringify(cleanup));
    assert.equal(cleanup.newPillCount, 1, JSON.stringify(cleanup));
    assert.deepEqual(errors, [], errors.join('\n'));
    console.log('whiteboard refresh Chromium regression: PASS');
  } finally {
    await browser.close();
  }
})();
