// Playwright verification of the shared compact composer (Variant A v3) in the
// Tracker chat card (.tk .supcomp), plus Companion Messenger resize grips.
// Runs on a static page
// that assembles the real CSS and JS fragments; no daemon needed.
// Run: WS_PLAYWRIGHT_MODULE=<abs playwright> node testdata/compact-composer.browser.cjs [shots-dir]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');

const shots = process.argv[2] || '';
const A = name => fs.readFileSync(path.resolve(__dirname, '../assets', name), 'utf8');
const CSS = [readAssetSource('wswhiteboard', 'page.css'), readAssetSource('wsdashboard', 'dashboard.css'),
  A('dashboard-companion.css'), A('dashboard-companion-messenger.css'), A('dashboard-companion-messenger-cards.css')].join('\n');
// layout-phase.js first: the messenger schedules its writes through wsWritePhase.
const JS = [readAssetSource('wswhiteboard', 'layout-phase.js'), ...['dashboard-compact-composer.js', 'dashboard-companion-messenger-md.js',
  'dashboard-companion-messenger-resize.js', 'dashboard-companion-messenger-control.js', 'dashboard-companion-messenger.js'].map(A)];
const EN = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../wsi18n/tables/en.json'), 'utf8'));

function html(theme) {
  return `<!doctype html><html data-theme="${theme}" data-lang="en"><head><meta charset="utf-8"><style>${CSS}
  body{margin:0;background:var(--wb-bg);color:var(--wb-fg)}
  .host{margin:24px;}
  </style></head><body><div class="host"><div class="tk"><div class="supchat" id="supchat" style="position:relative"></div></div></div>
  <div id="rail-companion-slot" style="position:fixed;left:20px;bottom:20px;width:60px;height:60px"></div></body></html>`;
}

async function run(theme) {
  const browser = await chromium.launch();
  const errors = [];
  try {
    for (const width of [320, 560]) {
      const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
      page.on('console', m => { if (m.type() === 'error') errors.push(width + ' console: ' + m.text()); });
      page.on('pageerror', e => errors.push(width + ' pageerror: ' + e.message));
      // an http origin (not about:blank) so localStorage works
      await page.route('**/*', r => r.fulfill({ contentType: 'text/html', body: html(theme) }));
      await page.goto('http://cc.test/');
      await page.evaluate(table => { window.wsT = (k, ...a) => (table[k] || k).replace(/\{(\d+)\}/g, (m, i) => a[+i]); }, EN);
      for (const s of JS) await page.addScriptTag({ content: s });

      // --- tracker chat host: the card in a .tk .supcomp slot of the given width
      const card = await page.evaluate(w => {
        const host = document.getElementById('supchat');
        host.style.width = w + 'px';
        const cc = window.WsCompactComposer.create(document, {
          rootClass: 'supcomp', label: 'Chat', sendLabel: 'Send',
          toolbar: { mic: true, harness: true, model: true, effort: true, ctx: true, stop: true, agents: true }
        });
        host.append(cc.el, cc.agBox);
        window.__cc = cc;
        cc.setMicAvailable(true);
        cc.setSelection({ harness: 'claude', model: 'claude-sonnet-4-6-experimental-long-name', effort: 'xhigh' });
        cc.setContext(72, '144k / 200k');
        return true;
      }, width);
      assert.ok(card);
      await page.waitForTimeout(120);
      const emb = await page.evaluate(() => {
        const e = window.__cc.emblem;
        return { cls: e.className, text: e.textContent, h: e.dataset.h, before: getComputedStyle(e, '::before').content };
      });
      const embCls = emb.cls.split(/\s+/);
      assert.ok(embCls.includes('hud-emblem') && embCls.includes('hb'), 'emblem pairs the geometry hook with the canonical badge: ' + emb.cls);
      assert.equal(emb.h, 'claude');
      assert.equal(emb.text, '', 'the label renders from .hb[data-h]::before, not text');
      assert.equal(emb.before, '"Cl"', 'the canonical table renders the label');
      // OpenRouter must render the canonical .hb colors, not a local brand override.
      const orEmb = await page.evaluate(() => {
        const cc = window.__cc;
        cc.setSelection({ harness: 'openrouter', model: 'claude-sonnet-4-6-experimental-long-name', effort: 'xhigh' });
        const e = cc.emblem;
        const s = { h: e.dataset.h, before: getComputedStyle(e, '::before').content, bg: getComputedStyle(e).backgroundColor, fg: getComputedStyle(e).color };
        cc.setSelection({ harness: 'claude', model: 'claude-sonnet-4-6-experimental-long-name', effort: 'xhigh' });
        return s;
      });
      assert.equal(orEmb.h, 'openrouter');
      assert.equal(orEmb.before, '"OR"');
      assert.equal(orEmb.bg, 'rgb(91, 91, 214)', 'the compact composer uses the canonical .hb[data-h=openrouter] background #5b5bd6');
      assert.equal(orEmb.fg, 'rgb(255, 255, 255)', 'the compact composer uses the canonical .hb[data-h=openrouter] foreground');
      const m = await page.evaluate(() => {
        const cc = window.__cc, r = n => n.getBoundingClientRect();
        const el = cc.el;
        const out = {
          tier: el.dataset.tier,
          overflowX: el.scrollWidth > el.clientWidth + 1,
          idleBadgeH: r(cc.badges).height,
          idleCardH: r(el).height,
          nameText: cc.nameEl.textContent, effortText: cc.effortEl.textContent,
          ringW: r(cc.ctxBtn.querySelector('.cc-ring')).width, ringTone: cc.ctxBtn.dataset.tone,
          barH: r(el.querySelector('.cc-bar')).height,
          micVisible: r(cc.micBtn).width > 0, harnessW: r(cc.harnessBtn).width,
          nameDir: getComputedStyle(cc.nameEl).direction,
          barOverflow: (() => { const b = el.querySelector('.cc-bar'); return b.scrollWidth > b.clientWidth + 1; })()
        };
        cc.setSubagents(5, 0);
        const b = r(cc.badges), c = r(el);
        out.activeBadgeH = b.height; out.straddles = b.top < c.top && b.bottom > c.top;
        out.cardHAfter = c.height;
        cc.setSubagents(0, 0);
        out.idleAgainH = r(cc.badges).height;
        cc.setAgents({ harness: 'claude', count: 5, rows: [{ name: 'w1', state: 'tool', depth: 0 }] });
        const ag = r(cc.agBox);
        out.agTopRight = ag.width > 0 && ag.right <= c.right + 1;
        cc.setAgents({ harness: 'claude', count: 0 });
        return out;
      });
      assert.equal(m.overflowX, false, width + ': card overflows horizontally');
      assert.equal(m.barOverflow, false, width + ': toolbar overflows');
      assert.equal(m.idleBadgeH, 0, width + ': idle badge rail must cost 0px');
      assert.ok(m.activeBadgeH > 0 && m.straddles, width + ': active badges straddle the top edge');
      assert.equal(m.cardHAfter, m.idleCardH, width + ': badges do not change card height');
      assert.equal(m.idleAgainH, 0);
      assert.equal(Math.round(m.ringW), 18, width + ': 18px ring');
      assert.equal(m.ringTone, 'warn');
      assert.equal(m.nameDir, 'ltr');
      assert.ok(m.micVisible && m.harnessW > 0);
      if (width === 320) {
        assert.equal(m.tier, 'narrow');
        assert.equal(m.effortText, 'XH', 'narrow effort code');
        assert.ok(m.nameText.startsWith('…'), '320 suffix ellipsis, got ' + m.nameText);
      } else {
        assert.equal(m.tier, 'wide');
        assert.equal(m.effortText, 'xhigh', 'wide effort word');
      }
      assert.ok('claude-sonnet-4-6-experimental-long-name'.endsWith(m.nameText.replace(/^…/, '')), 'suffix kept: ' + m.nameText);
      if (shots) await page.locator('#supchat').screenshot({ path: path.join(shots, `tracker-${theme}-${width}.png`) });

      // --- messenger host: resize grips
      await page.evaluate(() => {
        window.fetch = () => Promise.resolve({ ok: false });
        const writes = [];
        const orig = Storage.prototype.setItem;
        Storage.prototype.setItem = function (k, v) { if (k === 'ws.companion.messenger.size') writes.push(v); return orig.call(this, k, v); };
        window.__writes = writes;
        window.WsCompanionMessenger.mount({
          getAnchorRect: () => ({ left: 20, right: 80, top: 800, bottom: 860, width: 60, height: 60 }),
          isToggleTarget: () => false
        });
        window.WsCompanionMessenger.open();
      });
      await page.waitForTimeout(300);
      const pop = page.locator('#companion-messenger, .ws-cm-popup').first();
      const box0 = await pop.boundingBox();
      assert.ok(box0 && box0.width >= 320, 'messenger opens');
      const grips = await page.evaluate(() =>
        [...document.querySelectorAll('.ws-cm-popup .ws-cm-grip')].map(g => g.dataset.edge).sort());
      assert.deepEqual(grips, ['corner', 'side', 'top']);

      // drag the corner grip up and right: grows to the maximum, clamped
      const corner = await page.locator('.ws-cm-popup .ws-cm-grip[data-edge="corner"]').boundingBox();
      const cx = corner.x + corner.width / 2, cy = corner.y + corner.height / 2;
      await page.mouse.move(cx, cy);
      await page.mouse.down();
      await page.mouse.move(cx + 120, cy - 120, { steps: 6 });
      const mid = await page.evaluate(() => window.__writes.length);
      assert.equal(mid, 0, 'no storage write while dragging');
      await page.mouse.move(cx + 600, cy - 600, { steps: 6 });
      await page.waitForTimeout(60);
      await page.mouse.up();
      let box = await pop.boundingBox();
      assert.ok(box.width <= 760.5 && box.height <= 765.5, `max clamp, got ${box.width}x${box.height}`);
      assert.ok(box.width >= 759 && box.height >= 764, `grew to the maximum, got ${box.width}x${box.height}`);
      assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= await page.evaluate(() => innerWidth) + 0.5, 'inside the viewport');
      assert.equal(await page.evaluate(() => window.__writes.length), 1, 'one write at drag end');
      if (shots) await page.screenshot({ path: path.join(shots, `messenger-${theme}-max-${width}.png`) });

      // a plain click and a cancelled drag on a grip never write storage
      const corner1 = await page.locator('.ws-cm-popup .ws-cm-grip[data-edge="corner"]').boundingBox();
      const kx = corner1.x + corner1.width / 2, ky = corner1.y + corner1.height / 2;
      await page.mouse.move(kx, ky);
      await page.mouse.down();
      await page.mouse.up();
      assert.equal(await page.evaluate(() => window.__writes.length), 1, 'zero-delta click writes nothing');
      const cancelled = await page.evaluate(() => {
        const g = document.querySelector('.ws-cm-popup .ws-cm-grip[data-edge="corner"]'), p = document.querySelector('.ws-cm-popup');
        const ev = (t, x, y) => g.dispatchEvent(new PointerEvent(t, { bubbles: true, cancelable: true, pointerId: 41, button: 0, clientX: x, clientY: y }));
        const r = g.getBoundingClientRect(), x = r.x + r.width / 2, y = r.y + r.height / 2;
        ev('pointerdown', x, y); ev('pointermove', x - 60, y + 60);
        const during = p.classList.contains('ws-cm-resizing');
        ev('pointercancel', x - 60, y + 60);
        return { during, after: p.classList.contains('ws-cm-resizing'), writes: window.__writes.length };
      });
      assert.ok(cancelled.during && !cancelled.after, 'cancel clears the resizing class');
      assert.equal(cancelled.writes, 1, 'cancel writes nothing');

      // shrinking the viewport immediately re-clamps the panel (no storage write)
      await page.setViewportSize({ width: 420, height: 520 });
      await page.waitForTimeout(120);
      const vbox = await pop.boundingBox();
      // <= 640px wide the popup is the sheet: 12px side margins, under the top-right entry, above #shell-bottom
      assert.ok(vbox.width <= 420 - 16 + 0.5 && vbox.height <= 520 - 112 + 0.5, `refit inside the viewport, got ${vbox.width}x${vbox.height}`);
      assert.equal(await page.evaluate(() => window.__writes.length), 1, 'refit never persists');
      await page.setViewportSize({ width: 1280, height: 900 });
      await page.waitForTimeout(120);

      // and shrink to the minimum
      const corner2 = await page.locator('.ws-cm-popup .ws-cm-grip[data-edge="corner"]').boundingBox();
      const sx = corner2.x + corner2.width / 2, sy = corner2.y + corner2.height / 2;
      await page.mouse.move(sx, sy);
      await page.mouse.down();
      await page.mouse.move(sx - 700, sy + 700, { steps: 6 });
      await page.mouse.up();
      box = await pop.boundingBox();
      assert.ok(Math.abs(box.width - 320) <= 1 && Math.abs(box.height - 340) <= 1, `min clamp, got ${box.width}x${box.height}`);
      const popOverflow = await pop.evaluate(p => p.scrollWidth > p.clientWidth + 1);
      assert.equal(popOverflow, false);
      if (shots) await page.screenshot({ path: path.join(shots, `messenger-${theme}-min-${width}.png`) });

      // voice that binds after the mount still reveals the mic (onVoiceReady)
      await page.addScriptTag({ content: readAssetSource('wsdashboard', 'ws-input.js') });
      const voice = await page.evaluate(() => {
        const host = document.createElement('div');
        document.body.append(host);
        const cc = window.WsCompactComposer.create(document, { toolbar: { mic: true, harness: true, model: true, effort: true, ctx: false } });
        host.append(cc.el);
        cc.setSelection({ harness: 'claude', model: 'opus', effort: 'high' });
        window.WsInput.attach(cc.ta, {
          voice: true, features: { markdown: false, capsules: false, mentions: false, topics: false, slash: false, autoGrow: false },
          onVoiceReady: v => { cc.setMicAvailable(true); v.onLive(on => cc.setMicLive(on)); }
        });
        const before = cc.micBtn.hidden;
        let live = null;
        window.WsVoiceInput = { attachField: () => ({ onLive: f => { live = f; }, destroy() {} }) };
        window.WsInput.flushVoice();
        const afterShown = cc.micBtn.getBoundingClientRect().width > 0;
        live(true);
        return { before, afterShown, pressed: cc.micBtn.getAttribute('aria-pressed') };
      });
      assert.equal(voice.before, true, 'mic hidden until voice binds');
      assert.ok(voice.afterShown, 'flushVoice reveals the mic');
      assert.equal(voice.pressed, 'true', 'live state reaches the mic button');
      await page.close();
    }
  } finally {
    await browser.close();
  }
  assert.deepEqual(errors, [], 'console/page errors: ' + errors.join('; '));
}

(async () => {
  for (const theme of ['light', 'dark']) await run(theme);
  console.log('compact composer browser checks passed');
})().catch(e => { console.error(e); process.exit(1); });
