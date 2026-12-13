'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const asset = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
const phase = fs.readFileSync(path.join(__dirname, '../assets/layout-phase.js'), 'utf8');

(async () => {
  const browser = await chromium.launch({headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? {executablePath: process.env.WS_CHROMIUM_EXECUTABLE} : {})});
  try {
    for (const doubleInstall of [false, true]) {
      const page = await browser.newPage({viewport: {width: 1000, height: 700}});
      const errors = [];
      page.on('pageerror', e => errors.push(String(e)));
      await page.setContent(`<!doctype html><html data-rid="deferral"><style>
        html,body{margin:0} #bcol{height:620px;overflow:auto}
        .topic{min-height:1800px;position:relative}
        .tophead{position:sticky;top:0;height:42px}
        .tbody{padding:18px 20px}.card.policy{height:64px;margin-bottom:24px}
        details.entry-panel{margin-top:12px}
        summary{height:54px;padding:12px;box-sizing:border-box}
        details.entry-panel>div{height:650px}
        .oq-wrap{position:sticky;height:0}
      </style><body><div id="bcol"><section class="topic" data-topic="first">
        <div class="tophead">Topic</div><div class="tbody">
        <div class="card policy" id="item-1">Pending</div>
        <div class="panel-owner"><details class="entry-panel" open><summary>Header one</summary><div>Body</div></details></div>
        <div class="panel-owner"><details class="entry-panel" open><summary>Header two</summary><div>Body</div></details></div>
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
        window.wbPill.pending = 2;
        const board = document.getElementById('bcol');
        board.scrollTop = 130;
        const pump = scroll => {
          if (scroll) board.dispatchEvent(new Event('scroll'));
          const callbacks = Array.from(queue.values()); queue.clear();
          callbacks.forEach(fn => fn(++clock));
        };
        for (let i = 0; i < 4; i++) pump(false);
        const panel = board.querySelector('.entry-panel'), head = panel.querySelector('summary');
        const pillNode = board.querySelector('.wb-oq-top > .oq-pill');
        const state = () => ({stuck: head.classList.contains('wb-panel-stuck'),
          comp: panel.style.getPropertyValue('--wb-stuck-comp'),
          clearance: pillNode.parentElement.style.getPropertyValue('--wb-rail-h'),
          pillVisible: !pillNode.hidden && pillNode.isConnected});
        const initial = state();
        let reads = 0;
        const rect = Element.prototype.getBoundingClientRect;
        Element.prototype.getBoundingClientRect = function () {
          if (this.matches('.entry-panel')) reads++;
          return rect.call(this);
        };
        const observer = new MutationObserver(() => {});
        observer.observe(board, {subtree: true, childList: true});
        const frame = scroll => {
          reads = 0;
          pump(scroll);
          const probes = observer.takeRecords().flatMap(r => Array.from(r.addedNodes))
            .filter(n => n.nodeType === 1 && n.matches('.entry-panel') && n.style.position === 'absolute');
          return {reads, probes: probes.length, state: state(), queued: queue.size};
        };
        const cases = [];
        for (const count of [3, 6]) {
          head.textContent = 'Changed header ' + count;
          window.wbRail.refresh();
          observer.takeRecords();
          const deferred = [];
          for (let i = 0; i < count; i++) deferred.push(frame(true));
          const measured = frame(count === 6);
          const idle = frame(false);
          cases.push({deferred, measured, idle});
        }
        observer.disconnect();
        return {initial, cases};
      }, {pill: asset('pill.js'), rail: asset('rail.js'), phase, doubleInstall});
      assert.equal(result.initial.stuck, true, 'initial header is stuck');
      assert.notEqual(result.initial.comp, '');
      assert.notEqual(result.initial.clearance, '');
      assert.equal(result.initial.pillVisible, true);
      for (const c of result.cases) {
        for (const f of c.deferred) {
          assert.equal(f.probes, 0, 'dirty scroll frame defers probes');
          assert.equal(f.reads, 0, 'dirty scroll frame defers panel inventory');
          assert.deepEqual(f.state, result.initial, 'stuck geometry survives deferral');
        }
        assert.equal(c.measured.probes, 2, 'only changed header gets one probe pair');
        assert.deepEqual(c.measured.state, result.initial);
        assert.equal(c.measured.queued, 0, 'measurement settles without another frame');
        assert.equal(c.idle.probes, 0);
        assert.equal(c.idle.reads, 0);
        assert.equal(c.idle.queued, 0);
        assert.deepEqual(c.idle.state, result.initial);
      }
      assert.deepEqual(errors, []);
      console.log('rail scroll deferral: PASS doubleInstall=' + doubleInstall);
      await page.close();
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
