// Run by TestRailRowMetaBrowser against disposable fixture sessions.
// argv: the fixture daemon's base URL and an optional absolute directory
// for the dark and light screenshots.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

async function tabTo(page, selector) {
  for (let i = 0; i < 500; i++) {
    await page.keyboard.press('Tab');
    if (await page.locator(selector).evaluate(e => e === document.activeElement)) return;
  }
  throw new Error('Tab did not reach ' + selector);
}
const row = id => `#r-rail .rs[data-rid="${id}"]`;

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    if (shots) fs.mkdirSync(shots, { recursive: true });
    const errors = [];
    // Working SVG rings animate in dark; reduced motion freezes them in light.
    for (const [scheme, motion] of [['dark', 'no-preference'], ['light', 'reduce']]) {
      // From 1600px the rail is docked: no overlay, no scrim.
      const ctx = await browser.newContext({ viewport: { width: 1680, height: 1000 }, deviceScaleFactor: 2, locale: 'en-US', colorScheme: scheme, reducedMotion: motion });
      if (scheme === 'light') {
        await ctx.addCookies([{ name: 'ws_dashboard_theme', value: 'light', url: base }]);
      }
      const page = await ctx.newPage();
      page.on('pageerror', e => { errors.push(scheme + ': ' + e.message); console.error('PAGEERROR:', scheme, e.message); });
      await page.route(base + '/', async route => {
        const response = await route.fetch();
        const body = (await response.text()).replace('function railFocus() {',
          'window.testRailRefresh = function () { var f = railFocus(), r = region("rail"); r.replaceChildren(...Array.from(r.childNodes, n => n.cloneNode(true))); railRefocus(f); }; function railFocus() {');
        await route.fulfill({ response, body });
      });
      await page.goto(base + '/');
      await page.locator(row('dotrow')).waitFor();
      // Keep this fixture on the board while exercising the real pointer handler.
      await page.evaluate(() => {
        document.addEventListener('click', e => {
          if (e.target.closest('.rs[data-rid="actreply"] .rl')) e.preventDefault();
        }, { once: true });
      });
      await page.locator(row('actreply') + ' .rl').click();
      await page.mouse.move(1660, 990);
      await page.evaluate(() => window.testRailRefresh());
      assert.equal(await page.locator(row('actreply') + ' .rl').evaluate(a => a === document.activeElement || a.matches(':focus-visible')), false, 'pointer focus stays cleared after rail restoration');
      assert.equal(await page.locator(row('actreply') + ' .d-rhover').isVisible(), false, 'pointer actions hide after rail restoration');
      assert.notEqual(await page.locator(row('actreply') + ' .ract').evaluate(e => getComputedStyle(e).display), 'none', 'pointer metadata remains visible');
      await tabTo(page, row('actreply') + ' .rl');
      assert.equal(await page.locator(row('actreply') + ' .d-rhover').isVisible(), true, 'Tab reveals row actions');
      await page.keyboard.press('Tab');
      assert.equal(await page.locator(row('actreply') + ' .d-rhover').evaluate(e => e.contains(document.activeElement)), true, 'Tab enters row actions without dropping focus');
      await page.evaluate(() => document.activeElement.blur());
      // This single-root fixture has no worktree subgroup. Supply the same
      // header/gear structure to exercise its production CSS and modality.
      await page.evaluate(() => {
        if (document.querySelector('#rail .wthd > .r-config-gear')) return;
        const header = document.createElement('div');
        header.className = 'wthd';
        header.dataset.focusFixture = '';
        const gear = document.createElement('button');
        gear.className = 'r-config-gear';
        header.append(gear);
        document.querySelector('#r-rail').prepend(header);
      });
      for (const header of ['.wsbar', '.wthd']) {
        const reveal = header === '.wsbar' ? '#rail .wsbar .ws-tray' : '#rail .wthd > .r-config-gear';
        const button = page.locator(header === '.wsbar' ? reveal + ' .rmore' : reveal).first();
        await page.locator('#rail ' + header).first().hover();
        // Exercise native pointer modality and focus while avoiding settings navigation.
        await page.evaluate(() => document.addEventListener('click', e => {
          e.preventDefault();
          e.stopImmediatePropagation();
        }, { capture: true, once: true }));
        await button.click();
        await page.mouse.move(1660, 990);
        await page.waitForFunction(sel => Number(getComputedStyle(document.querySelector(sel)).opacity) === 0, reveal);
        await page.keyboard.press('Tab');
        await button.focus();
        await page.waitForFunction(sel => Number(getComputedStyle(document.querySelector(sel)).opacity) > 0, reveal);
        await button.evaluate(e => e.blur());
      }
      await page.evaluate(() => document.querySelector('[data-focus-fixture]')?.remove());
      console.log(scheme + ': pointer restoration, keyboard action traversal and header modality passed');
      if (process.env.WS_RAIL_POINTER_FOCUS_ONLY === '1') {
        await ctx.close();
        continue;
      }
      // Wait for applyRailRemoteMarks() to stamp .remote-dot from /api/remote/sessions.
      await page.locator(row('metaparent') + ' .remote-dot').waitFor({ state: 'attached' });
      const left = (sel) => page.locator(sel).first().evaluate(e => e.getBoundingClientRect().left);
      const height = (id) => page.locator(row(id)).evaluate(e => e.getBoundingClientRect().height);

      // Compare real server-rendered exec and subagent badges in each theme.
      const geometry = await page.locator(row('agentsrow')).evaluate(r => {
        const sbn = r.querySelector('.sbn'), ebn = r.querySelector('.ebn');
        const rect = e => { const b = e.getBoundingClientRect(); return {top:b.top,right:b.right,bottom:b.bottom,height:b.height}; };
        const sub = e => ({...rect(e), font:getComputedStyle(e).fontSize, weight:getComputedStyle(e).fontWeight, shadow:getComputedStyle(e).textShadow});
        const result = {s:rect(sbn), e:rect(ebn), ss:sub(sbn.querySelector('span')), es:sub(ebn.querySelector('span')), icon:rect(ebn.querySelector('svg')), color:getComputedStyle(ebn.querySelector('svg')).color, glow:getComputedStyle(ebn.querySelector('svg')).filter, height:rect(r).height};
        ebn.style.display = 'none';
        result.alone = rect(r).height;
        ebn.style.removeProperty('display');
        return result;
      });
      assert.ok(Math.abs(geometry.e.height - geometry.s.height) <= 2 && geometry.e.height <= 24, scheme + ': compact equal heights');
      assert.ok(Math.abs(geometry.e.top - geometry.s.top) <= 2, scheme + ': aligned inline');
      assert.equal(geometry.es.font, geometry.ss.font, scheme + ': equal subscript font');
      assert.equal(geometry.es.shadow, geometry.ss.shadow, scheme + ': equal crisp halo');
      assert.ok(geometry.es.top >= geometry.icon.top && geometry.es.top < geometry.icon.bottom, scheme + ': subscript overlaps icon');
      assert.ok(Math.abs(geometry.es.right - geometry.e.right) <= 1, scheme + ': right tucked subscript');
      assert.ok(Math.abs(geometry.height - geometry.alone) <= 1, scheme + ': unchanged row height');
      assert.equal(geometry.glow, 'none', scheme + ': exec icon has no glow filter');
      assert.equal(geometry.es.weight, '800', scheme + ': exec count weight');
      assert.equal(geometry.ss.weight, '800', scheme + ': subagent count weight');
      assert.equal(geometry.color, scheme === 'dark' ? 'rgb(232, 180, 94)' : 'rgb(163, 95, 0)', scheme + ': theme amber ink');
      assert.equal(await page.locator(row('agentsrow') + ' .ebn use').getAttribute('href'), '#i-rail-exec');
      assert.equal(await page.locator('#i-rail-exec path').getAttribute('d'), 'm4.5 6 2 2-2 2M8.5 10h3');
      console.log(scheme + ' exec badge geometry: ' + JSON.stringify(geometry));

      // Line 1: no robot badge and no policy capsule in any row.
      assert.equal(await page.locator('#r-rail .rs .bots, #r-rail .rs .chip.policy').count(), 0, scheme + ': no robot badge or capsule in a row');
      // Squad Leader overlay sits inside .hiw on the authoritative leader (metaparent) only; no obsolete .sqb, .hstar, or data-star.
      assert.equal(await page.locator('#r-rail .sqb, #r-rail .hstar, #r-rail [data-star]').count(), 0, scheme + ': no obsolete .sqb, retired favorite badge, or data-star');
      assert.equal(await page.locator('#r-rail .sq-ov').count(), 1, scheme + ': single authoritative Squad Leader overlay');
      assert.equal(await page.locator(row('metaparent') + ' .hiw > .sq-ov').getAttribute('aria-label'), 'Squad Leader', scheme + ': Squad Leader overlay aria-label');
      assert.ok((await page.locator(row('metaparent') + ' .sq-ov').getAttribute('title') || '').length > 0, scheme + ': Squad Leader overlay tooltip');
      assert.equal(await page.locator(row('metaparent') + ' .sq-ov svg path.glyph').count(), 1, scheme + ': Squad Leader 5-point star SVG');
      // C1: .sbn lives inside .rl immediately after .rid with robot sprite and ×N text, hidden at zero.
      assert.equal(await page.locator(row('metaparent') + ' .hiw .sbn').count(), 0, scheme + ': .sbn moved out of .hiw');
      assert.equal(await page.locator(row('metaparent') + ' .rl > .rid + .sbn').getAttribute('title'), '1 subagents running', scheme + ': parent subagent tooltip');
      assert.equal(await page.locator(row('metaparent') + ' .sbn').getAttribute('data-digits'), '1', scheme + ': 1-digit data-digits');
      assert.equal(await page.locator(row('metaparent') + ' .sbn .d-sbn-sub').textContent(), '×1', scheme + ': ×1 subagent count');
      assert.equal(await page.locator(row('agentsrow') + ' .rl > .rid + .sbn').getAttribute('data-digits'), '1', scheme + ': 1-digit agentsrow');
      assert.equal(await page.locator(row('agentsrow') + ' .sbn .d-sbn-sub').textContent(), '×3', scheme + ': ×3 subagent count');
      assert.equal(await page.locator(row('dotrow') + ' .rl > .rid + .sbn').getAttribute('aria-label'), '12 subagents running', scheme + ': two-digit subagent label');
      assert.equal(await page.locator(row('dotrow') + ' .sbn').getAttribute('data-digits'), '2', scheme + ': 2-digit data-digits');
      assert.equal(await page.locator(row('dotrow') + ' .sbn .d-sbn-sub').textContent(), '×12', scheme + ': ×12 subagent count');
      assert.equal(await page.locator(row('dotrow') + ' .sbn use').getAttribute('href'), '#i-robot', scheme + ': robot sprite icon');
      assert.equal(await page.locator(row('plainrow') + ' .sbn').count(), 0, scheme + ': no subagent icon at zero');
      // Open asks share the counter geometry and remain visible in narrow rails.
      assert.equal(await page.locator(row('metaparent') + ' .qbn').getAttribute('aria-label'), '2 items to answer', scheme + ': ask count label');
      assert.equal(await page.locator(row('kidone') + ' .qbn').getAttribute('aria-label'), '1 item to answer', scheme + ': child ask count label');
      assert.equal(await page.locator(row('plainrow') + ' .qbn').count(), 0, scheme + ': no badge without questions');
      assert.equal(await page.locator(row('metaparent') + ' .qbn .d-qbn-sub').textContent(), '×2');
      assert.equal(await page.locator(row('metaparent') + ' .qbn use').getAttribute('href'), '#i-rail-ask');
      const askStyle = await page.locator(row('metaparent') + ' .qbn .i').evaluate(e => {
        const s = getComputedStyle(e); return [s.width, s.height, s.strokeWidth, s.color];
      });
      assert.deepEqual(askStyle.slice(0, 3), ['13px', '13px', '1.45px']);
      assert.equal(askStyle[3], scheme === 'light' ? 'rgb(196, 81, 0)' : 'rgb(245, 134, 52)');

      const aligned = await page.locator(row('agentsrow')).evaluate(rs =>
        ['.sbn', '.ebn', '.qbn'].map(sel => {
          const e = rs.querySelector(sel), i = e.querySelector('.i'), r = e.getBoundingClientRect();
          return [r.top, r.height, getComputedStyle(i).width, getComputedStyle(i).strokeWidth];
        }));
      assert.deepEqual(aligned[0], aligned[1]);
      assert.deepEqual(aligned[1], aligned[2]);
      // .hiw-to-.rid gap stays 5px without overlaid .sbn expanding horizontal space.
      const gap = id => page.locator(row(id)).evaluate(r => r.querySelector('.rid').getBoundingClientRect().left - r.querySelector('.hb').getBoundingClientRect().right);
      assert.equal(await gap('plainrow'), 5, scheme + ': no-count gap matches the mockup');
      assert.equal(await gap('idleparent'), 5, scheme + ': no reserved count slot');
      for (const id of ['agentsrow', 'dotrow', 'metaparent', 'kidone']) {
        assert.equal(await gap(id), 5, scheme + ': ' + id + ' keeps 5px gap');
      }
      const iconX = await left(row('plainrow') + ' .hb');
      assert.ok(Math.abs(await left(row('dotrow') + ' .hb') - iconX) < 0.5, scheme + ': the dot keeps the icon x');
      const kidX = await left(row('kidfour') + ' .rid');
      assert.ok(Math.abs(await left(row('kidone') + ' .rid') - kidX) < 0.5, scheme + ': child keeps name x');
      assert.equal(await gap('kidfour'), 5, scheme + ': child no-count gap');
      // Child rows stay one line, badges or not.
      const kidH = await height('kidfour');
      for (const id of ['kidone', 'kidtwo', 'kidthree', 'kidfive']) {
        assert.ok(Math.abs(await height(id) - kidH) < 0.5, scheme + ': ' + id + ' one line');
      }
      const meta = row('metaparent') + ' .drmeta';
      assert.equal(await page.locator(meta + ' .kidtog .kn').textContent(), '5');
      assert.equal(await page.locator(meta + ' .b-tok.run').textContent(), '3');
      assert.equal(await page.locator(meta + ' .b-tok.idle').textContent(), '2');
      assert.equal(await page.locator('#r-rail .drmsg').count(), 0);
      assert.equal(await page.locator(row('agentsrow') + ' .drmeta').count(), 0);
      for (const id of ['metaparent', 'agentsrow', 'kidone']) {
        await page.locator(row(id)).hover();
        const s1 = await page.locator(row(id) + ' .s1').boundingBox();
        const acts = await page.locator(row(id) + ' .dracts').boundingBox();
        assert.ok(Math.abs((acts.y + acts.height/2) - (s1.y + s1.height/2)) < 1, 'actions centered on row 1');
      }

      // 2C badges stay static in both themes, including while the working ring pauses.
      const staticBadges = async () => {
        const styles = await page.locator(row('agentsrow')).evaluate(r =>
          [...r.querySelectorAll('.sbn, .ebn, .sbn *, .ebn *')].map(e => ({
            animation: getComputedStyle(e).animationName,
            filter: getComputedStyle(e).filter,
          })));
        assert.ok(styles.length >= 6, scheme + ': real exec and subagent badge descendants inspected');
        for (const style of styles) {
          assert.equal(style.animation, 'none', scheme + ': rail badges never animate');
          assert.equal(style.filter, 'none', scheme + ': rail badges use crisp ink without filters');
        }
      };
      const ringMotion = () => page.locator(row('agentsrow') + ' .hb .hbr').evaluate(host => ({
        pausedHost: host.classList.contains('rpop-motion-paused'),
        homeRail: document.documentElement.hasAttribute('data-home-rail'),
        shell: document.documentElement.hasAttribute('data-shell'),
        rects: [...host.querySelectorAll('.ws-ring-head, .ws-ring-tail')].map(e => {
          const cs = getComputedStyle(e);
          return { name: cs.animationName, state: cs.animationPlayState, duration: cs.animationDuration,
            timing: cs.animationTimingFunction, opacity: Number(cs.opacity), stroke: cs.stroke };
        }),
      }));
      const assertRing = (value, state, label) => {
        assert.equal(value.rects.length, 2, label + ': active SVG head and tail');
        for (const rect of value.rects) {
          assert.equal(rect.name, 'ws-ring-chase', label + ': chase animation');
          assert.equal(rect.duration, '1s', label + ': eight frames per second');
          assert.match(rect.timing, /^steps\(8(?:,\s*(?:end|jump-end))?\)$/, label + ': discrete cadence');
          assert.equal(rect.state, state, label + ': descendant play state');
          assert.ok(rect.opacity > 0 && rect.stroke !== 'none', label + ': visible stroke when frozen');
        }
      };
      await staticBadges();
      if (scheme === 'dark') {
        assertRing(await ringMotion(), 'running', 'dark docked rail');
        await page.locator(row('agentsrow')).hover();
        await page.locator(row('agentsrow') + ' .rc-rail-more').click();
        await page.locator('.rpop.lmenu-pop').waitFor({ state: 'visible' });
        const paused = await ringMotion();
        assert.equal(paused.pausedHost, true, 'dark: popover marks .hbr host');
        assertRing(paused, 'paused', 'dark popover');
        await staticBadges();
        await page.keyboard.press('Escape');
        await page.waitForFunction(() => { const el = document.querySelector('.rpop.lmenu-pop'); return !el || el.hidden; });
        const resumed = await ringMotion();
        assert.equal(resumed.pausedHost, false, 'dark: Escape clears host pause');
        assertRing(resumed, 'running', 'dark Escape');
        const focus = await page.evaluate(() => ({
          activeTag: document.activeElement ? document.activeElement.className : '',
          inAgentsRow: document.activeElement ? !!document.activeElement.closest('.rs[data-rid="agentsrow"]') : false,
        }));
        assert.equal(focus.inAgentsRow, true, 'dark: Escape restores focus inside agentsrow');
        assert.ok(focus.activeTag.includes('rc-rail-more'), 'dark: Escape restores focus to .rc-rail-more');

        // Home's <1600px running override must yield to a paused host's SVG descendants.
        await page.setViewportSize({ width: 1200, height: 1000 });
        const homeBefore = await ringMotion();
        assert.equal(homeBefore.homeRail, true, 'dark@1200px Home: data-home-rail active');
        assert.equal(homeBefore.shell, true, 'dark@1200px Home: data-shell active');
        assertRing(homeBefore, 'running', 'dark@1200px Home');
        await page.locator(row('agentsrow')).hover();
        await page.locator(row('agentsrow') + ' .rc-rail-more').click();
        await page.locator('.rpop.lmenu-pop').waitFor({ state: 'visible' });
        const homePaused = await ringMotion();
        assert.equal(homePaused.pausedHost, true, 'dark@1200px Home: popover marks .hbr host');
        assertRing(homePaused, 'paused', 'dark@1200px Home popover');
        await staticBadges();
        await page.keyboard.press('Escape');
        await page.waitForFunction(() => { const el = document.querySelector('.rpop.lmenu-pop'); return !el || el.hidden; });
        const homeResumed = await ringMotion();
        assert.equal(homeResumed.pausedHost, false, 'dark@1200px Home: Escape clears host pause');
        assertRing(homeResumed, 'running', 'dark@1200px Home Escape');
        await page.setViewportSize({ width: 1680, height: 1000 });
      } else {
        assertRing(await ringMotion(), 'paused', 'light reduced motion');
      }

      // Check rail widths 200px–280px in both dark and light themes for badges, 28px rows, .ract Priority 3 collapse,
      // Style A inks, 6px left-anchored offset, unclipped Priority 1 (.when/.chip/.hb/.sbn), C1 narrow hiding, and hover slot swap.
      const expectedRemoteRgb = scheme === 'dark' ? 'rgb(86, 211, 100)' : 'rgb(46, 160, 67)';
      for (const railW of [200, 220, 260, 280]) {
        await page.evaluate(w => document.documentElement.style.setProperty('--rail-w', w + 'px'), railW);
        await page.mouse.move(1660, 990);
        await page.evaluate(() => document.activeElement && document.activeElement.blur());
        // Check unclipped .qbn, .sq-ov, .remote-dot, .ract collapse & offset, Priority 1 items, and resting 28px / zero hover reservation.
        const restMetrics = await page.evaluate(() => {
          const rl = document.getElementById('rlist');
          const inspectRow = (id) => {
            const rs = document.querySelector('#r-rail .rs[data-rid="' + id + '"]');
            const s1 = rs.querySelector('.s1');
            const link = rs.querySelector('.rl');
            const rid = rs.querySelector('.rid');
            const hb = rs.querySelector('.hb');
            const sbn = rs.querySelector('.sbn');
            const tail = rs.querySelector('.drtail');
            const ract = rs.querySelector('.ract');
            const when = rs.querySelector('.when');
            const drslot = rs.querySelector('.drslot');
            const chip = rs.querySelector('.drtail > .chip');
            const rhover = rs.querySelector('.d-rhover');
            const hiw = rs.querySelector('.hiw');
            const badgeBox = (sel) => {
              const el = rs.querySelector(sel);
              if (!el) return null;
              const r = el.getBoundingClientRect();
              const cs = getComputedStyle(el);
              return { w: r.width, h: r.height, left: r.left, top: r.top, right: r.right, bottom: r.bottom, bg: cs.backgroundColor };
            };
            const s1r = s1.getBoundingClientRect();
            const lkr = link.getBoundingClientRect();
            const rsr = rs.getBoundingClientRect();
            const ractr = ract ? ract.getBoundingClientRect() : null;
            let ractTextLeft = null;
            if (ract && ract.textContent.length > 0 && ractr && ractr.width > 0) {
              const range = document.createRange();
              range.selectNodeContents(ract);
              ractTextLeft = range.getBoundingClientRect().left;
            }
            const ractCS = ract ? getComputedStyle(ract) : null;
            const whenr = when ? when.getBoundingClientRect() : null;
            const drslotr = drslot ? drslot.getBoundingClientRect() : null;
            const chipr = chip ? chip.getBoundingClientRect() : null;
            const hbr = hb ? hb.getBoundingClientRect() : null;
            return {
              s1W: s1r.width,
              s1H: s1r.height,
              rlRight: lkr.right,
              rlRect: { left: lkr.left, top: lkr.top, right: lkr.right, bottom: lkr.bottom },
              rsRect: { left: rsr.left, top: rsr.top, right: rsr.right, bottom: rsr.bottom },
              ridW: rid.getBoundingClientRect().width,
              ridScrollW: rid.scrollWidth,
              ridClientW: rid.clientWidth,
              hbW: hbr ? hbr.width : 0,
              hbRight: hbr ? hbr.right : 0,
              hbSm: hb ? hb.classList.contains('sm') : false,
              tailW: tail.getBoundingClientRect().width,
              tailRect: tail.getBoundingClientRect().toJSON(),
              ractW: ractr ? ractr.width : 0,
              ractLeft: ractr ? ractr.left : 0,
              ractTextLeft,
              ractAct: ract ? ract.getAttribute('data-act') : null,
              ractText: ract ? ract.textContent : '',
              ractColor: ractCS ? ractCS.color : null,
              ractBg: ractCS ? ractCS.backgroundColor : null,
              ractWeight: ractCS ? ractCS.fontWeight : null,
              when: when ? { w: whenr.width, right: whenr.right, scrollW: when.scrollWidth, clientW: when.clientWidth } : null,
              drslot: drslot ? { left: drslotr.left, right: drslotr.right, w: drslotr.width } : null,
              chip: chip ? { w: chipr.width, right: chipr.right, scrollW: chip.scrollWidth, clientW: chip.clientWidth } : null,
              rhoverDisplay: getComputedStyle(rhover).display,
              rhoverW: rhover.getBoundingClientRect().width,
              sbnDisplay: sbn ? getComputedStyle(sbn).display : null,
              sbnRect: sbn ? sbn.getBoundingClientRect().toJSON() : null,
              sbnRight: sbn ? sbn.getBoundingClientRect().right : null,
              sbnText: sbn ? sbn.querySelector('.d-sbn-sub').textContent : null,
              iconRect: sbn ? sbn.querySelector('.i').getBoundingClientRect().toJSON() : null,
              subRect: sbn ? sbn.querySelector('.d-sbn-sub').getBoundingClientRect().toJSON() : null,
              s1Rect: { left: s1r.left, top: s1r.top, right: s1r.right, bottom: s1r.bottom },
              hiwRect: hiw.getBoundingClientRect().toJSON(),
              qbn: badgeBox('.qbn'),
              qbnInTail: !!rs.querySelector('.qbn') && rs.querySelector('.qbn').parentElement === tail,
              qbnBeforeDrslot: !!rs.querySelector('.qbn') && rs.querySelector('.qbn').nextElementSibling === drslot,
              sqov: badgeBox('.sq-ov'),
              hstar: badgeBox('.hstar'),
              remoteDot: badgeBox('.remote-dot'),
            };
          };
          return {
            scrollWidth: rl.scrollWidth,
            clientWidth: rl.clientWidth,
            metaparent: inspectRow('metaparent'),
            agentsrow: inspectRow('agentsrow'),
            fourrow: inspectRow('fourrow'),
            dotrow: inspectRow('dotrow'),
            hundredrow: inspectRow('hundredrow'),
            kidone: inspectRow('kidone'),
            kidtwo: inspectRow('kidtwo'),
            kidthree: inspectRow('kidthree'),
            plainrow: inspectRow('plainrow'),
            actwork: inspectRow('actwork'),
            acttool: inspectRow('acttool'),
            actreply: inspectRow('actreply'),
            actcompact: inspectRow('actcompact'),
            actlong: inspectRow('actlong'),
            approw: inspectRow('approw'),
          };
        });
        if (shots && (railW === 200 || railW === 260 || railW === 280)) {
          await page.waitForFunction(() => { const p = document.querySelector('.rpop.shp'); return !p || p.hidden; });
          await page.locator('#r-rail .rsessions').first().screenshot({ path: path.join(shots, `rest-${scheme}-${railW}.png`), scale: 'device' });
        }
        assert.ok(restMetrics.scrollWidth <= restMetrics.clientWidth, `${scheme}@${railW}px: rest zero horizontal overflow`);
        for (const id of ['metaparent', 'agentsrow', 'dotrow', 'kidone', 'kidtwo', 'kidthree', 'plainrow', 'actwork', 'acttool', 'actreply', 'actcompact', 'actlong', 'approw']) {
          const m = restMetrics[id];
          assert.ok(m.s1H >= 27.5 && m.s1H <= 29.5, `${scheme}@${railW}px ${id}: resting .s1 height=${m.s1H} (expected ~28px single-line)`);
          assert.equal(m.rhoverDisplay, 'none', `${scheme}@${railW}px ${id}: .d-rhover hidden at rest`);
          assert.equal(m.rhoverW, 0, `${scheme}@${railW}px ${id}: zero hover-button width reserved at rest`);
          // Priority 1: .hb, .when, .chip, .sbn remain unclipped (including indented .rkids child rows at 200px).
          assert.ok(m.hbW >= (m.hbSm ? 18 : 23) && m.hbRight <= m.rlRect.right + 0.5, `${scheme}@${railW}px ${id}: .hb unclipped (w=${m.hbW})`);
          if (m.when) {
            assert.ok(m.when.w > 0 && m.when.scrollW <= m.when.clientW + 0.5 && m.when.right <= m.s1Rect.right + 0.5,
              `${scheme}@${railW}px ${id}: .when unclipped (${JSON.stringify(m.when)} vs s1.right=${m.s1Rect.right})`);
          }
          if (m.chip) {
            assert.ok(m.chip.w > 0 && m.chip.scrollW <= m.chip.clientW + 0.5 && m.chip.right <= m.s1Rect.right + 0.5,
              `${scheme}@${railW}px ${id}: .chip unclipped (${JSON.stringify(m.chip)} vs s1.right=${m.s1Rect.right})`);
          }
          // Priority 3: whenever .rid truncates, .ract must have collapsed to 0px first.
          if (m.ridScrollW > m.ridClientW + 0.5) {
            assert.ok(m.ractW <= 0.5, `${scheme}@${railW}px ${id}: .ract (${m.ractW}px) must collapse to 0px before .rid truncates (scroll=${m.ridScrollW}, client=${m.ridClientW})`);
          }
        }
        // Approval row leaves .ract empty and keeps .chip.perm unclipped.
        assert.equal(restMetrics.approw.ractAct, null, `${scheme}@${railW}px approw: no data-act when approval chip shown`);
        assert.equal(restMetrics.approw.ractText, '', `${scheme}@${railW}px approw: empty .ract text when approval chip shown`);
        assert.ok(restMetrics.approw.chip && restMetrics.approw.chip.w > 0, `${scheme}@${railW}px approw: .chip.perm visible`);
        // actlong truncates .rid and collapses .ract to 0px.
        assert.ok(restMetrics.actlong.ridScrollW > restMetrics.actlong.ridClientW + 0.5, `${scheme}@${railW}px actlong: .rid truncates`);
        assert.ok(restMetrics.actlong.ractW <= 0.5, `${scheme}@${railW}px actlong: .ract collapses to 0px before .rid truncates (got ${restMetrics.actlong.ractW})`);
        // At 260px/280px, short working rows render left-anchored Style A .ract text ~6px after .rl with distinct reply/compacting inks.
        if (railW >= 260) {
          for (const [id, wantAct, wantText] of [
            ['actwork', 'working', 'Working'],
            ['acttool', 'tool', 'Running tool'],
            ['actreply', 'reply', 'Replying'],
            ['actcompact', 'compacting', 'Compacting'],
          ]) {
            const m = restMetrics[id];
            assert.equal(m.ractAct, wantAct, `${scheme}@${railW}px ${id}: data-act`);
            assert.equal(m.ractText, wantText, `${scheme}@${railW}px ${id}: caption`);
            assert.ok(m.ridScrollW <= m.ridClientW + 0.5, `${scheme}@${railW}px ${id}: .rid not truncated`);
            assert.ok(m.ractW > 16, `${scheme}@${railW}px ${id}: .ract visible width (${m.ractW})`);
            assert.equal(m.ractBg, 'rgba(0, 0, 0, 0)', `${scheme}@${railW}px ${id}: Style A has no pill background`);
            assert.ok(m.ractTextLeft !== null, `${scheme}@${railW}px ${id}: .ract text range measured`);
            const textOffset = m.ractTextLeft - m.rlRect.right;
            assert.ok(textOffset >= 4.5 && textOffset <= 7.5, `${scheme}@${railW}px ${id}: .ract text starts ~6px after .rl (got ${textOffset}px)`);
          }
          assert.notEqual(restMetrics.actreply.ractColor, restMetrics.actwork.ractColor, `${scheme}@${railW}px: reply ink differs from default muted`);
          assert.notEqual(restMetrics.actcompact.ractColor, restMetrics.actwork.ractColor, `${scheme}@${railW}px: compacting ink differs from default muted`);
          assert.notEqual(restMetrics.actreply.ractColor, restMetrics.actcompact.ractColor, `${scheme}@${railW}px: reply ink differs from compacting ink`);
          assert.equal(restMetrics.acttool.ractColor, restMetrics.actwork.ractColor, `${scheme}@${railW}px: tool uses default muted ink`);
          assert.equal(restMetrics.actreply.ractWeight, '550', `${scheme}@${railW}px: reply font-weight 550`);
          assert.equal(restMetrics.actwork.ractWeight, '500', `${scheme}@${railW}px: working font-weight 500`);
        }
        // Hover and keyboard focus on actreply hide .ract cleanly while keeping 28px row height.
        await page.locator(row('actreply')).hover();
        const hoverReply = await page.locator(row('actreply')).evaluate(rs => ({
          s1H: rs.querySelector('.s1').getBoundingClientRect().height,
          ractDisp: getComputedStyle(rs.querySelector('.ract')).display,
          rhoverDisp: getComputedStyle(rs.querySelector('.d-rhover')).display,
        }));
        assert.equal(hoverReply.ractDisp, 'none', `${scheme}@${railW}px actreply: :hover hides .ract`);
        assert.ok(hoverReply.rhoverDisp === 'inline-flex' || hoverReply.rhoverDisp === 'flex', `${scheme}@${railW}px actreply: :hover shows .d-rhover`);
        assert.ok(Math.abs(hoverReply.s1H - restMetrics.actreply.s1H) <= 0.1, `${scheme}@${railW}px actreply: :hover keeps 28px height (${restMetrics.actreply.s1H} -> ${hoverReply.s1H})`);
        await page.mouse.move(1660, 990);
        await page.keyboard.press('Tab');
        await tabTo(page, row('actreply') + ' .rl');
        const focusReply = await page.locator(row('actreply')).evaluate(rs => ({
          s1H: rs.querySelector('.s1').getBoundingClientRect().height,
          ractDisp: getComputedStyle(rs.querySelector('.ract')).display,
          rhoverDisp: getComputedStyle(rs.querySelector('.d-rhover')).display,
        }));
        assert.equal(focusReply.ractDisp, 'none', `${scheme}@${railW}px actreply: keyboard focus hides .ract`);
        assert.ok(focusReply.rhoverDisp === 'inline-flex' || focusReply.rhoverDisp === 'flex', `${scheme}@${railW}px actreply: keyboard focus shows .d-rhover`);
        assert.ok(Math.abs(focusReply.s1H - restMetrics.actreply.s1H) <= 0.1, `${scheme}@${railW}px actreply: keyboard focus keeps 28px height (${restMetrics.actreply.s1H} -> ${focusReply.s1H})`);
        await page.evaluate(() => document.activeElement && document.activeElement.blur());
        // Unclipped .qbn in the right tail, plus .sq-ov and .remote-dot in metaparent (no retired .hstar).
        const mp = restMetrics.metaparent;
        assert.ok(mp.qbn && mp.qbn.w > 0 && mp.qbn.h > 0, `${scheme}@${railW}px: .qbn visible`);
        assert.equal(mp.qbnInTail, true, `${scheme}@${railW}px: .qbn is in .drtail`);
        assert.equal(mp.qbnBeforeDrslot, true, `${scheme}@${railW}px: .qbn is immediately before .drslot`);
        assert.ok(mp.qbn.right <= mp.drslot.left + 0.5, `${scheme}@${railW}px: .qbn does not overlap .drslot`);
        assert.equal(mp.hstar, null, `${scheme}@${railW}px: retired .hstar absent`);
        assert.ok(mp.sqov && mp.sqov.w >= 10 && mp.sqov.h >= 10, `${scheme}@${railW}px: .sq-ov Squad Leader overlay visible`);
        assert.ok(mp.remoteDot && mp.remoteDot.w >= 6.5 && mp.remoteDot.h >= 6.5, `${scheme}@${railW}px: .remote-dot visible`);
        assert.equal(mp.remoteDot.bg, expectedRemoteRgb, `${scheme}@${railW}px: .remote-dot color`);
        for (const [bname, b] of [['sq-ov', mp.sqov], ['remote-dot', mp.remoteDot]]) {
          assert.ok(
            b.left >= mp.rlRect.left - 0.5 && b.top >= mp.rlRect.top - 0.5 && b.right <= mp.rlRect.right + 0.5 && b.bottom <= mp.rlRect.bottom + 0.5,
            `${scheme}@${railW}px: .${bname} unclipped within .rl (${JSON.stringify(b)} vs ${JSON.stringify(mp.rlRect)})`
          );
          assert.ok(
            b.left >= mp.rsRect.left - 0.5 && b.top >= mp.rsRect.top - 0.5 && b.right <= mp.rsRect.right + 0.5 && b.bottom <= mp.rsRect.bottom + 0.5,
            `${scheme}@${railW}px: .${bname} unclipped within .rs (${JSON.stringify(b)} vs ${JSON.stringify(mp.rsRect)})`
          );
        }
        assert.ok(
          mp.qbn.left >= mp.tailRect.left - 0.5 && mp.qbn.top >= mp.tailRect.top - 0.5 && mp.qbn.right <= mp.tailRect.right + 0.5 && mp.qbn.bottom <= mp.tailRect.bottom + 0.5,
          `${scheme}@${railW}px: .qbn unclipped within .drtail (${JSON.stringify(mp.qbn)} vs ${JSON.stringify(mp.tailRect)})`
        );
        assert.equal(restMetrics.plainrow.remoteDot, null, `${scheme}@${railW}px: plainrow has no .remote-dot`);
        // Resting C1 badge visible and unclipped inside .rl.
        for (const [id, wantTxt] of [['fourrow', '×4'], ['dotrow', '×12'], ['hundredrow', '×100']]) {
          const m = restMetrics[id];
          assert.ok(m.sbnDisplay === 'inline-flex' || m.sbnDisplay === 'flex', `${scheme}@${railW}px ${id}: C1 .sbn visible at rest (got ${m.sbnDisplay})`);
          assert.equal(m.sbnText, wantTxt, `${scheme}@${railW}px ${id}: C1 text ${wantTxt}`);
          assert.ok(m.iconRect && m.subRect && m.subRect.width > 0, `${scheme}@${railW}px ${id}: icon and count have geometry`);
          assert.ok(m.subRect.left > m.iconRect.left && m.subRect.left < m.iconRect.right, `${scheme}@${railW}px ${id}: C1 overlaps robot right edge`);
          assert.ok(m.subRect.top > m.iconRect.top && m.subRect.top < m.iconRect.bottom && m.subRect.bottom > m.iconRect.bottom, `${scheme}@${railW}px ${id}: C1 tucked below robot`);
          assert.ok(Math.abs(m.subRect.right - m.sbnRect.right) <= 0.5 && Math.abs(m.subRect.bottom - m.sbnRect.bottom) <= 0.5, `${scheme}@${railW}px ${id}: C1 anchored bottom-right`);
          assert.ok(m.subRect.right <= m.sbnRect.right + 0.5, `${scheme}@${railW}px ${id}: count contained in badge`);
          assert.ok(m.subRect.left >= m.rlRect.left && m.subRect.top >= m.rlRect.top && m.subRect.bottom <= m.rlRect.bottom + 1, `${scheme}@${railW}px ${id}: count contained in .rl`);
          assert.ok(m.sbnRect.right <= m.rlRect.right, `${scheme}@${railW}px ${id}: .sbn fits inside .rl (${m.sbnRect.right} <= ${m.rlRect.right})`);
          assert.ok(m.subRect.right <= m.rlRect.right, `${scheme}@${railW}px ${id}: count fits inside .rl (${m.subRect.right} <= ${m.rlRect.right})`);
        }
        // Hover & focus-within behavior: right-slot swap, resting title width gain, and clickable .drtail on non-overflowing row.
        await page.locator(row('kidone')).hover();
        const hoverKid = await page.locator(row('kidone')).evaluate(rs => ({
          s1H: rs.querySelector('.s1').getBoundingClientRect().height,
          ridW: rs.querySelector('.rid').getBoundingClientRect().width,
          rhoverDisplay: getComputedStyle(rs.querySelector('.d-rhover')).display,
          tailChildDisplays: [...rs.querySelectorAll('.drtail > *')].map(c => getComputedStyle(c).display),
          overflow: document.getElementById('rlist').scrollWidth <= document.getElementById('rlist').clientWidth,
        }));
        assert.ok(Math.abs(hoverKid.s1H - restMetrics.kidone.s1H) <= 0.1, `${scheme}@${railW}px kidone: hover keeps exact row height (${restMetrics.kidone.s1H} -> ${hoverKid.s1H})`);
        assert.ok(hoverKid.rhoverDisplay === 'inline-flex' || hoverKid.rhoverDisplay === 'flex', `${scheme}@${railW}px kidone: hover .d-rhover visible (got ${hoverKid.rhoverDisplay})`);
        assert.ok(hoverKid.tailChildDisplays.every(d => d === 'none'), `${scheme}@${railW}px kidone: .drtail > * hidden on hover`);
        assert.ok(hoverKid.overflow, `${scheme}@${railW}px kidone: zero horizontal overflow on hover`);
        if (railW <= 200) {
          assert.ok(restMetrics.kidone.ridW > hoverKid.ridW + 10, `${scheme}@${railW}px kidone: resting .rid (${restMetrics.kidone.ridW}) > hovered .rid (${hoverKid.ridW})`);
        }
        await page.locator(row('plainrow')).hover();
        const hoverPlain = await page.locator(row('plainrow')).evaluate(rs => {
          const t = rs.querySelector('.drtail').getBoundingClientRect();
          return { tailW: t.width, tailH: t.height, rhoverDisplay: getComputedStyle(rs.querySelector('.d-rhover')).display };
        });
        assert.ok(hoverPlain.rhoverDisplay === 'inline-flex' || hoverPlain.rhoverDisplay === 'flex', `${scheme}@${railW}px plainrow: hover .d-rhover visible`);
        assert.ok(hoverPlain.tailH > 0, `${scheme}@${railW}px plainrow: <a class="drtail"> stays in flow on hover`);
        if (railW >= 260) {
          await page.locator(row('livesession')).hover();
          const hoverShort = await page.locator(row('livesession')).evaluate(rs => {
            const t = rs.querySelector('.drtail').getBoundingClientRect();
            return { tailW: t.width, tailH: t.height };
          });
          assert.ok(hoverShort.tailW > 0 && hoverShort.tailH > 0, `${scheme}@${railW}px livesession: <a class="drtail"> keeps positive clickable box on hover`);
        }
        // C1 narrow-width container hide on hover & focus-within at 200px (.s1 <= 186px), visible at 260px+.
        await page.locator(row('agentsrow')).hover();
        if (shots && (railW === 200 || railW === 260 || railW === 280)) {
          await page.locator('#r-rail .rsessions').first().screenshot({ path: path.join(shots, `hover-${scheme}-${railW}.png`), scale: 'device' });
        }
        const hoverAgents = await page.locator(row('agentsrow')).evaluate(rs => ({
          s1W: rs.querySelector('.s1').getBoundingClientRect().width,
          sbnDisplay: getComputedStyle(rs.querySelector('.sbn')).display,
          qbnDisplay: getComputedStyle(rs.querySelector('.qbn')).display,
        }));
        assert.equal(hoverAgents.qbnDisplay, 'none', scheme + ': asks hide on hover with .drtail contents at ' + railW);
        if (railW <= 200) {
          assert.ok(hoverAgents.s1W <= 186, `${scheme}@${railW}px: .s1 width (${hoverAgents.s1W}) <= 186px`);
          assert.equal(hoverAgents.sbnDisplay, 'none', `${scheme}@${railW}px: narrow hover hides .sbn`);
          await page.mouse.move(1660, 990);
          await tabTo(page, row('agentsrow') + ' .rl');
          const focusSbn = await page.locator(row('agentsrow') + ' .sbn').evaluate(e => getComputedStyle(e).display);
          assert.equal(await page.locator(row('agentsrow') + ' .qbn').evaluate(e => getComputedStyle(e).display), 'none', `${scheme}@${railW}px: keyboard focus hides .qbn with .drtail contents`);
          assert.equal(focusSbn, 'none', `${scheme}@${railW}px: narrow keyboard focus hides .sbn`);
        } else if (railW >= 260) {
          assert.ok(hoverAgents.s1W > 186, `${scheme}@${railW}px: .s1 width (${hoverAgents.s1W}) > 186px`);
          assert.ok(hoverAgents.sbnDisplay === 'inline-flex' || hoverAgents.sbnDisplay === 'flex', `${scheme}@${railW}px: wide hover keeps .sbn visible (got ${hoverAgents.sbnDisplay})`);
        }
      }
      await page.evaluate(() => document.documentElement.style.removeProperty('--rail-w'));

      await page.addStyleTag({ content: '*{animation-play-state:paused !important; animation-delay:0s !important; animation:none !important}' });
      // idleparent folded keeps the shot to the six states.
      await page.locator(row('idleparent') + ' .kidtog').click();
      await page.waitForTimeout(150);
      const shoot = async (name) => {
        if (!shots) return;
        // Off the rows: no hover card, no hover buttons in the shot.
        await page.mouse.move(1660, 990);
        await page.evaluate(() => document.activeElement && document.activeElement.blur());
        await page.waitForFunction(() => { const p = document.querySelector('.rpop.shp'); return !p || p.hidden; });
        await page.waitForTimeout(200);
        await page.screenshot({ path: path.join(shots, `${name}-${scheme}.png`), scale: 'css' });
        await page.locator('#r-rail .rsessions').first().screenshot({ path: path.join(shots, `${name}-${scheme}-crop.png`), scale: 'device' });
      };
      await shoot('real-expanded');
      // The toggle on the second line folds and unfolds the parent.
      await page.locator(meta + ' .kidtog').click();
      await page.waitForTimeout(150);
      assert.equal(await page.locator(row('metaparent')).evaluate(e => e.classList.contains('kcol')), true, scheme + ': folded');
      assert.equal(await page.locator(meta + ' .kidtog').getAttribute('aria-expanded'), 'false', scheme + ': aria folded');
      assert.equal(await page.locator(row('kidone')).isVisible(), false, scheme + ': children hidden');
      assert.equal(await page.locator(row('metaparent') + ' .kidorb').isVisible(), true, scheme + ': working roll-up on the icon');
      await shoot('real-collapsed');
      await page.locator(meta + ' .kidtog').click();
      await page.waitForTimeout(150);
      assert.equal(await page.locator(row('kidone')).isVisible(), true, scheme + ': unfolded');

      // Inline rename hides .d-rhover, .sbn, and .ract, and Escape restores them.
      await page.locator(row('agentsrow')).hover();
      await page.locator(row('agentsrow') + ' .drren').click();
      await page.locator(row('agentsrow') + ' .drinp').waitFor({ state: 'visible' });
      const renameHidden = await page.locator(row('agentsrow')).evaluate(rs => ({
        rhoverHidden: rs.querySelector('.d-rhover').hidden || getComputedStyle(rs.querySelector('.d-rhover')).display === 'none',
        sbnHidden: rs.querySelector('.sbn').hidden,
        ractHidden: rs.querySelector('.ract').hidden,
      }));
      assert.equal(renameHidden.rhoverHidden, true, scheme + ': inline rename hides .d-rhover');
      assert.equal(renameHidden.sbnHidden, true, scheme + ': inline rename hides .sbn');
      assert.equal(renameHidden.ractHidden, true, scheme + ': inline rename explicitly hides .ract');
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => !document.querySelector('.rs[data-rid="agentsrow"] .drinp'));
      assert.equal(await page.locator(row('agentsrow') + ' .sbn').evaluate(e => e.hidden), false, scheme + ': rename cancel restores .sbn');
      assert.equal(await page.locator(row('agentsrow') + ' .ract').evaluate(e => e.hidden), false, scheme + ': rename cancel restores .ract');

      // Keyboard refocus across live rail swap (SSE layout update moves Squad Leader badge while .rc-rail-more is focused).
      await page.locator(row('agentsrow')).hover();
      await page.locator(row('agentsrow') + ' .rc-rail-more').focus();
      await page.evaluate(() => fetch('/rail/layout', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ op: 'move', rid: 'agentsrow', before: 'metaparent' }),
      }));
      await page.locator(row('agentsrow') + ' .sq-ov').waitFor({ state: 'attached' });
      assert.equal(await page.locator(row('metaparent') + ' .sq-ov').count(), 0, scheme + ': SSE move transfers Squad Leader overlay off metaparent');
      const refocusedAfterSwap = await page.evaluate(() => {
        const el = document.activeElement;
        return !!el && el.classList.contains('rc-rail-more') && !!el.closest('.rs[data-rid="agentsrow"]');
      });
      assert.equal(refocusedAfterSwap, true, scheme + ': live rail swap preserves focus on .rc-rail-more');
      await page.evaluate(() => fetch('/rail/layout', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ op: 'move', rid: 'metaparent', before: 'agentsrow' }),
      }));
      await page.locator(row('metaparent') + ' .sq-ov').waitFor({ state: 'attached' });
      assert.equal(await page.locator(row('agentsrow') + ' .sq-ov').count(), 0, scheme + ': SSE move restores Squad Leader overlay to metaparent');

      // Direct click on .drtail without prior hover navigates/selects livesession cleanly.
      await page.mouse.move(1660, 990);
      await page.evaluate(() => document.activeElement && document.activeElement.blur());
      await page.locator(row('livesession') + ' .drtail').click({ position: { x: 4, y: 14 } });
      await page.waitForFunction(() => location.pathname.includes('livesession') || !!document.querySelector('.rs[data-rid="livesession"].cur'));

      await ctx.close();
    }
    assert.deepEqual(errors, []);
    console.log(process.env.WS_RAIL_POINTER_FOCUS_ONLY === '1' ? 'PASS: rail pointer focus and keyboard traversal' : 'PASS: rail rows carry the subagent count and open-ask counter, the toggle on the second line, one-line children');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
