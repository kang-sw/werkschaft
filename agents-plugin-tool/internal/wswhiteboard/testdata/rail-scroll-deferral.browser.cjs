'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const {readAssetSource} = require('../../wsdashboard/testdata/asset-source.cjs');
const asset = name => name === 'pill.js' ? readAssetSource('wswhiteboard', name) : fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
const phase = fs.readFileSync(path.join(__dirname, '../assets/layout-phase.js'), 'utf8');

(async () => {
  const browser = await chromium.launch({headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? {executablePath: process.env.WS_CHROMIUM_EXECUTABLE} : {})});
  try {
    for (const doubleInstall of [false, true]) {
      const page = await browser.newPage({viewport: {width: 1000, height: 700}});
      applyDefaultTimeouts(page);
      const errors = [];
      page.on('pageerror', e => errors.push(String(e)));
      await page.setContent(`<!doctype html><html data-rid="deferral"><style>
        html,body{margin:0} #bcol{height:620px;overflow:auto}
        .topic{min-height:1800px;position:relative}
        .tophead{position:sticky;top:0;height:42px}
        .tbody{padding:18px 20px}.card.policy{height:64px;margin-bottom:24px}
        .entry-panel{display:grid;grid-template-columns:minmax(0,1fr) auto;margin-top:12px}
        .entry-panel-head{width:100%;height:54px;padding:12px;box-sizing:border-box}
        .entry-panel-head.wb-panel-stuck{height:48px}
        .entry-panel-tools{align-self:start;height:22px}
        .entry-panel>.entry-body{grid-column:1/-1;height:650px}
        .oq-wrap{position:sticky;height:0}
      </style><body><div id="bcol"><section class="topic" data-topic="first">
        <div class="tophead">Topic</div><div class="tbody">
        <div class="card policy" id="item-1">Pending</div>
        <div class="panel-owner"><div class="entry-panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true">Header one</button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="entry-body">Body</div></div></div>
        <div class="panel-owner"><div class="entry-panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true">Header two</button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="entry-body">Body</div></div></div>
      </div></section></div></body></html>`);
      const result = await page.evaluate(({pill, rail, phase, doubleInstall}) => {
        let id = 0, clock = 0;
        const queue = new Map();
        window.requestAnimationFrame = fn => { queue.set(++id, fn); return id; };
        window.cancelAnimationFrame = n => queue.delete(n);
        // Geometry invalidations are explicit so observer delivery cannot add frames.
        window.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
        window.wsT = key => key;
        (0, eval)(phase);
        if (doubleInstall) (0, eval)(phase);
        (0, eval)(pill);
        (0, eval)(rail);
        const board = document.getElementById('bcol');
        board.scrollTop = 130;
        const pump = scroll => {
          if (scroll) board.dispatchEvent(new Event('scroll'));
          const callbacks = Array.from(queue.values()); queue.clear();
          callbacks.forEach(fn => fn(++clock));
        };
        for (let i = 0; i < 4; i++) pump(false);
        const panel = board.querySelector('.entry-panel'), head = panel.querySelector('.entry-panel-head');
        const second = board.querySelectorAll('.entry-panel > .entry-panel-head')[1];
        const pillNode = board.querySelector('.wb-oq-top > .oq-pill');
        const state = () => ({stuck: head.classList.contains('wb-panel-stuck'),
          second: second.classList.contains('wb-panel-stuck'),
          comp: panel.style.getPropertyValue('--wb-stuck-comp'),
          clearance: pillNode.parentElement.style.getPropertyValue('--wb-rail-h'),
          open: pillNode.querySelector('.oq-seg[data-k="open"]:not([hidden]) .n')?.textContent,
          pillVisible: !pillNode.hidden && pillNode.isConnected});
        const initial = state();
        let reads = 0, probeReads = 0;
        const rect = Element.prototype.getBoundingClientRect;
        Element.prototype.getBoundingClientRect = function () {
          if (this.matches('[data-wb-rail-probe]')) probeReads++;
          else if (this.matches('.entry-panel')) reads++;
          return rect.call(this);
        };
        const observer = new MutationObserver(() => {});
        observer.observe(board, {subtree: true, childList: true});
        const frame = scroll => {
          reads = probeReads = 0;
          pump(scroll);
          const added = observer.takeRecords().flatMap(r => Array.from(r.addedNodes))
            .filter(n => n.nodeType === 1 && n.matches('[data-wb-rail-probe]'));
          const live = board.querySelectorAll(':scope > div > [data-wb-rail-probe]');
          return {reads, probeReads, probes: added.map(n => n.textContent), live: live.length,
            state: state(), queued: queue.size};
        };
        const cases = [];
        for (const count of [3, 6]) {
          const label = 'Changed header ' + count;
          head.textContent = label;
          window.wbRail.refresh();
          observer.takeRecords();
          const deferred = [];
          for (let i = 0; i < count; i++) deferred.push(frame(true));
          // Either an idle frame or the seventh scroll ends deferral. Only
          // the following frame can measure and retire the inserted pair.
          const staged = frame(count === 6);
          const measured = frame(false);
          const idle = frame(false);
          cases.push({label, deferred, staged, measured, idle});
        }
        board.scrollTop = 980;
        const forward = frame(true);
        board.scrollTop = 130;
        const back = frame(true);

        head.textContent = 'Retired header';
        window.wbRail.refresh();
        const retiring = frame(false);
        window.wbRail.off();
        const cancelled = {queued: queue.size, live: board.querySelectorAll('[data-wb-rail-probe]').length};
        const afterOff = frame(false);
        observer.disconnect();
        return {initial, cases, forward, back, retiring, cancelled, afterOff};
      }, {pill: asset('pill.js'), rail: asset('rail.js'), phase, doubleInstall});
      assert.equal(result.initial.stuck, true, 'initial header is stuck');
      assert.equal(result.initial.second, false);
      assert.equal(result.initial.comp, '6px');
      assert.notEqual(result.initial.clearance, '');
      assert.equal(result.initial.pillVisible, true);
      assert.equal(result.initial.open, '1', 'the question above the viewport is counted');
      function checkCached(f) {
        assert.deepEqual(f.probes, [], 'cached frame inserts no probes');
        assert.equal(f.live, 0);
        assert.equal(f.probeReads, 0);
        assert.equal(f.reads, 0, 'cached frame skips panel inventory');
      }
      for (const c of result.cases) {
        for (const f of c.deferred) {
          checkCached(f);
          assert.deepEqual(f.state, result.initial, 'stuck geometry survives deferral');
        }
        assert.deepEqual(c.staged.probes, [c.label, c.label], 'only the changed header gets a pair');
        assert.equal(c.staged.live, 2, 'both copies are staged under #bcol outside topics');
        assert.equal(c.staged.probeReads, 0);
        assert.equal(c.staged.queued, 1);
        assert.deepEqual(c.staged.state, result.initial, 'cached compensation and clearance survive staging');
        assert.equal(c.measured.probeReads, 2, 'next frame measures both copies');
        assert.deepEqual(c.measured.probes, []);
        assert.equal(c.measured.live, 0);
        assert.deepEqual(c.measured.state, result.initial);
        assert.equal(c.measured.queued, 0);
        checkCached(c.idle);
        assert.equal(c.idle.queued, 0);
        assert.deepEqual(c.idle.state, result.initial);
      }
      checkCached(result.forward);
      checkCached(result.back);
      assert.deepEqual(result.forward.state, {...result.initial, stuck: false, second: true, comp: ''},
        'one steady scroll frame transfers sticky placement to the second header');
      assert.deepEqual(result.back.state, result.initial, 'one frame restores the first header');
      assert.equal(result.retiring.live, 2);
      assert.equal(result.retiring.queued, 1);
      assert.deepEqual(result.cancelled, {queued: 0, live: 0}, 'teardown cancels the pending measurement');
      checkCached(result.afterOff);
      assert.equal(result.afterOff.queued, 0);
      assert.equal(result.afterOff.state.stuck, false);
      assert.equal(result.afterOff.state.comp, '');
      assert.deepEqual(errors, []);
      console.log('rail scroll deferral: PASS doubleInstall=' + doubleInstall);
      await page.close();
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
