const { feedback, hold, interruptPost } = require('./hold-gestures.cjs');
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const vp of [{ width: 1680, height: 960 }, { width: 1440, height: 900 }]) {
      const ctx = await browser.newContext({ viewport: vp, colorScheme: 'dark', reducedMotion: 'no-preference', locale: 'en-US' });
      await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
      const page = await ctx.newPage();
      require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(page);
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      await page.route(/\/agents\/polishsession(?:\?.*)?$/, async route => {
        if (route.request().method() !== 'GET') return route.continue();
        const response = await route.fetch();
        const data = await response.json();
        await route.fulfill({ status: response.status(), contentType: 'application/json', body: JSON.stringify({ id: 'polishsession', lead: true, is_child: false, safe_stop: true, ...data }) });
      });
      await page.goto(base + '/s/polishsession', { waitUntil: 'domcontentloaded' });
      await page.waitForSelector('iframe.sframe.on');
      const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await frame.waitForFunction(() => document.readyState === 'complete' && !!window.WsSessionControls && !!window.WsHoldConfirm);
      await frame.waitForSelector('#r-convlive .clive .activity');
      await frame.waitForSelector('#r-entries details.turnline');
      await frame.locator('.d-conv-motion-canvas:not([hidden])').waitFor();

      // 1. Check gear title (minor polish: no stale 'layout' wording)
      const gearTitle = await page.locator('#gear').getAttribute('title');
      assert(gearTitle && !/layout/i.test(gearTitle), `gear title must not mention layout: ${gearTitle}`);

      // 2. Check Fix 1: canvas wrapped in .d-conv-motion-overlay, z-index & clipping, .conv.clive padding-bottom
      const motion = await frame.evaluate(() => {
        const overlay = document.querySelector('#grid .convo-shell > .d-conv-motion-overlay');
        const canvas = overlay && overlay.querySelector('.d-conv-motion-canvas');
        const composer = document.querySelector('#grid .convo-shell > .composer');
        const clive = document.querySelector('#r-convlive .conv.clive');
        const ovCS = overlay ? getComputedStyle(overlay) : null;
        const compCS = composer ? getComputedStyle(composer) : null;
        const cliveCS = clive ? getComputedStyle(clive) : null;
        return {
          hasOverlay: !!overlay,
          hasCanvas: !!canvas,
          overlayOverflow: ovCS && ovCS.overflow,
          overlayZ: ovCS ? Number(ovCS.zIndex) : NaN,
          composerZ: compCS ? Number(compCS.zIndex) : NaN,
          clivePadBottom: cliveCS ? parseFloat(cliveCS.paddingBottom) : NaN,
          overlayHidden: overlay ? overlay.hidden : null,
          canvasHidden: canvas ? canvas.hidden : null,
        };
      });
      assert.equal(motion.hasOverlay, true, 'overlay wrapper mounted on the conversation shell');
      assert.equal(motion.hasCanvas, true, 'canvas nested inside overlay');
      assert.equal(motion.overlayOverflow, 'hidden', 'overlay clips canvas to convo area');
      assert(motion.overlayZ < motion.composerZ, `overlay z (${motion.overlayZ}) must sit below composer z (${motion.composerZ})`);
      assert(motion.clivePadBottom >= 24, `conv.clive needs bottom clearance >= 24px, got ${motion.clivePadBottom}`);
      assert.equal(motion.overlayHidden, false, 'active motion overlay visible');
      assert.equal(motion.canvasHidden, false, 'active motion canvas visible');

      // 3. Check Fix 3: #wbonly-hint removed & whiteboard-only ON keeps composer-harness un-truncated
      const wbOnly = await frame.evaluate(() => {
        const hint = document.getElementById('wbonly-hint');
        const legacy = document.getElementById('wbonly');
        const trigger = document.getElementById('session-controls-trigger');
        const pills = document.getElementById('composer-harness');
        return { hasHint: !!hint, hasLegacy: !!legacy, hasTrigger: !!trigger, hasPills: !!pills };
      });
      assert.equal(wbOnly.hasHint, false, '#wbonly-hint must be removed');
      assert.equal(wbOnly.hasLegacy, false, 'standalone #wbonly is retired');
      assert.equal(wbOnly.hasTrigger, true, 'shared session controls trigger present on capable session');
      const trigger = frame.locator('#session-controls-trigger');
      await trigger.click();
      await frame.locator('#session-controls-popover [data-control="whiteboardOnly"]').waitFor();
      const toggleSel = '#session-controls-popover [data-control="whiteboardOnly"]';
      const toggle = frame.locator(toggleSel);
      const requests = [];
      const endpoint = '/s/polishsession/whiteboard-only';
      page.on('request', request => {
        if (new URL(request.url()).pathname === endpoint) requests.push(request.postDataJSON());
      });
      const onText = 'Hold 0.5s to turn on Whiteboard only';
      const state = async on => {
        const title = on ? 'Hold 1.5s to turn off Whiteboard only' : onText;
        assert.deepEqual(await toggle.evaluate(el => [
          el.getAttribute('aria-checked'),
          // 60a5df9f1f moved the hold hint from the button title to the row's description.
          document.getElementById(el.getAttribute('aria-describedby')).textContent,
          localStorage.getItem('ws.dashboard.whiteboardFirst.polishsession'),
          document.documentElement.hasAttribute('data-wb-only'),
          document.getElementById('session-controls-trigger').getAttribute('data-wbonly'),
        ]), [String(on), title, on ? 'on' : null, on, on ? '1' : '0']);
      };
      const expected = [];
      const check = async on => {
        await state(on);
        assert.deepEqual(requests, expected);
      };
      async function switchMode(on, key, progress) {
        const [result] = await Promise.all([
          page.waitForResponse(r => new URL(r.url()).pathname === endpoint),
          hold(frame, toggleSel, { duration: on ? 500 : 1500, key, progress, ready: () => check(!on) }),
        ]);
        assert.equal((await result.json()).whiteboard_only, on);
        expected.push({ whiteboard_only: on });
        await check(on);
      }
      await check(false);
      if (vp.width === 1440) {
        await feedback(frame, toggleSel, 'whiteboard-on', {
          text: onText, check: () => check(false),
          afterTap: async theme => {
            const key = theme === 'dark' ? 'Space' : undefined;
            await switchMode(true, key);
            await toggle.click();
            await check(true);
            assert.equal(await frame.locator('.d-hold-reject-badge').count(), 0);
            assert.deepEqual(await frame.evaluate(() => window.holdPulses), [], 'silent OFF cancellation');
            await switchMode(false, key, 'whiteboard-off-' + theme);
          },
        });
      }
      await switchMode(true);
      const wbAfter = await frame.evaluate(() => {
        const row = document.querySelector('#session-controls-popover [data-control="whiteboardOnly"]');
        const trigger = document.getElementById('session-controls-trigger');
        const cfoot = document.querySelector('#composer .cfoot');
        const pills = document.getElementById('composer-harness');
        return {
          pressed: row.getAttribute('aria-checked'),
          wbonly: trigger.getAttribute('data-wbonly'),
          cfootOverflow: cfoot ? cfoot.scrollWidth - cfoot.clientWidth : 0,
          pillsOverflow: pills ? pills.scrollWidth - pills.clientWidth : 0,
        };
      });
      assert.equal(wbAfter.pressed, 'true', 'shared whiteboard-only toggles on');
      assert.equal(wbAfter.wbonly, '1', 'trigger state follows whiteboard-only');
      assert(wbAfter.cfootOverflow <= 1, `cfoot must not overflow (${wbAfter.cfootOverflow}px)`);
      assert(wbAfter.pillsOverflow <= 1, `composer-harness must not truncate (${wbAfter.pillsOverflow}px)`);
      await switchMode(false);
      await frame.locator('#session-controls-popover').press('Escape');
      await frame.waitForFunction(() => !document.querySelector('#session-controls-popover'));
      await interruptPost(frame, '#ibadge', '/s/polishsession/interrupt', {
        name: vp.width === 1440 ? 'main' : undefined,
        key: vp.width === 1440 ? 'Enter' : undefined,
        response: { held: [] },
      });

      // Tools, mails, replies and every-turn audit footer retain ring chronology.
      const flat = await frame.evaluate(() => {
        const entries = document.querySelector('#r-entries .centries');
        const rows = [...entries.children].filter(n => n.hasAttribute('data-entry'));
        return {
          keys: rows.map(n => n.getAttribute('data-entry')),
          kinds: rows.map(n => n.matches('.msg.user') ? 'user' : n.matches('.au-tools') ? 'tools' : n.matches('.mailline, .mail-block') ? 'mail' : n.matches('[data-conv-turn]') ? 'turn' : n.matches('.msg, .reply-batch') ? 'reply' : n.className),
          footers: [...entries.querySelectorAll('details.turnline')].map(n => ({ tok: n.getAttribute('data-turn-tok'), text: n.querySelector('.turn-tok')?.textContent, tools: n.querySelectorAll('.au-tools, .mailline').length })),
          toolToks: [...entries.querySelectorAll('.au-calls .au-tok')].map(n => n.textContent.trim()),
          liveTools: !!document.querySelector('#r-convlive .au-tools[data-key="tools-live"]'),
          retired: entries.querySelectorAll('.d-turn-drawer, [data-replies], [data-wb-folded]').length,
        };
      });
      assert.deepEqual(flat.keys, [...new Set(flat.keys)].sort(), 'unique ring order');
      assert.deepEqual(flat.kinds, ['user', 'tools', 'mail', 'mail', 'reply', 'turn', 'user', 'mail', 'mail', 'reply', 'turn', 'user', 'mail']);
      assert.deepEqual(flat.footers.map(n => n.tok), ['1850', '420'], 'including zero-tool footer');
      assert(flat.footers.every(n => n.text && n.tools === 0), 'token readout and separate audit footer');
      assert.equal(flat.toolToks.length, 2);
      assert(flat.toolToks.every(t => t.startsWith('+')), JSON.stringify(flat.toolToks));
      assert.equal(flat.liveTools, true);
      assert.equal(flat.retired, 0);
      // Zero-scroll-shift operational interactions: turn summaries, tools, and mail never expand inline.
      const beforeScrollH = await frame.evaluate(() => document.getElementById('convo').scrollHeight);
      const firstSummary = frame.locator('#r-entries details.turnline > summary').first();
      await firstSummary.click();
      const expanded = await firstSummary.evaluate(n => n.parentElement.open);
      assert.equal(expanded, false, 'turn summary never expands inline');
      assert.equal(await frame.evaluate(() => document.getElementById('convo').scrollHeight), beforeScrollH, 'turn summary click causes zero scrollHeight change');

      const firstMail = frame.locator('#r-entries details.mailline > summary').first();
      if ((await firstMail.count()) > 0) {
        await firstMail.click();
        assert.equal(await firstMail.evaluate(n => n.parentElement.open), false, 'mail summary never expands inline');
        assert.equal(await frame.evaluate(() => document.getElementById('convo').scrollHeight), beforeScrollH, 'mail summary click causes zero scrollHeight change');
        await frame.locator('.au-win').first().waitFor();
        await page.keyboard.press('Escape');
        await frame.waitForFunction(() => document.querySelectorAll('.au-win').length === 0);
      }

      const firstTool = frame.locator('#r-entries summary.au-row[data-call]').first();
      if ((await firstTool.count()) > 0) {
        await firstTool.click();
        assert.equal(await firstTool.evaluate(n => n.parentElement.open), false, 'tool summary never expands inline');
        assert.equal(await frame.evaluate(() => document.getElementById('convo').scrollHeight), beforeScrollH, 'tool summary click causes zero scrollHeight change');
        await frame.locator('.au-win').first().waitFor();
        await frame.locator('#convo').click({ position: { x: 8, y: 8 } });
        await frame.waitForFunction(() => document.querySelectorAll('.au-win').length === 0);
      }

      // 5. Check Fix 4: scroll containment with 14+ image thumbnails in #cimgs AND horizontal overflow check
      const containment = await frame.evaluate(() => {
        const cimgs = document.getElementById('cimgs');
        for (let i = 0; i < 16; i++) {
          const tile = document.createElement('span');
          tile.className = 'cimg';
          tile.style.cssText = 'display:inline-flex;width:64px;height:64px;background:#333;';
          tile.textContent = 'img' + i;
          cimgs.appendChild(tile);
        }
        const grid = document.getElementById('grid');
        const gridRect = grid.getBoundingClientRect();
        const childOverflows = [...grid.children].map(el => {
          const r = el.getBoundingClientRect();
          return {
            tag: el.tagName.toLowerCase(),
            id: el.id || '',
            cls: el.className || '',
            rightOverflow: Math.round((r.right - gridRect.right) * 100) / 100,
            width: Math.round(r.width * 100) / 100,
            hidden: el.hidden || getComputedStyle(el).display === 'none',
          };
        }).filter(c => !c.hidden && c.rightOverflow > 0.5);
        const dwrap = document.querySelector('.dwrap');
        return {
          cimgsClientH: cimgs.clientHeight,
          cimgsScrollH: cimgs.scrollHeight,
          gridScrollW: grid.scrollWidth,
          gridClientW: grid.clientWidth,
          gridScrollH: grid.scrollHeight,
          gridClientH: grid.clientHeight,
          dwrapScrollH: dwrap ? dwrap.scrollHeight : 0,
          dwrapClientH: dwrap ? dwrap.clientHeight : 0,
          docScrollH: document.documentElement.scrollHeight,
          docClientH: document.documentElement.clientHeight,
          docScrollW: document.documentElement.scrollWidth,
          docClientW: document.documentElement.clientWidth,
          childOverflows,
        };
      });
      const shellContainment = await page.evaluate(() => {
        const dwrap = document.querySelector('.dwrap');
        const rail = document.getElementById('rail');
        return {
          shellDocScrollH: document.documentElement.scrollHeight,
          shellDocClientH: document.documentElement.clientHeight,
          shellDocScrollW: document.documentElement.scrollWidth,
          shellDocClientW: document.documentElement.clientWidth,
          shellDwrapScrollH: dwrap ? dwrap.scrollHeight : 0,
          shellDwrapClientH: dwrap ? dwrap.clientHeight : 0,
          railScrollH: rail ? rail.scrollHeight : 0,
          railClientH: rail ? rail.clientHeight : 0,
        };
      });
      console.log(JSON.stringify({ viewport: vp, motion, wbAfter, expanded, containment, shellContainment }));
      assert(containment.cimgsClientH <= 134, `#cimgs must cap height <= 132px, got ${containment.cimgsClientH}`);
      assert(containment.cimgsScrollH > containment.cimgsClientH, '#cimgs must scroll internally when many images are attached');
      assert(containment.gridScrollW <= containment.gridClientW, `${vp.width}x${vp.height}: #grid horizontal overflow ${containment.gridScrollW} > ${containment.gridClientW} (offenders: ${JSON.stringify(containment.childOverflows)})`);
      assert(containment.docScrollH <= containment.docClientH, `${vp.width}x${vp.height}: frame document vertical overflow ${containment.docScrollH} > ${containment.docClientH}`);
      assert(containment.dwrapScrollH <= containment.dwrapClientH, `${vp.width}x${vp.height}: frame .dwrap vertical overflow ${containment.dwrapScrollH} > ${containment.dwrapClientH}`);
      assert(shellContainment.shellDocScrollH <= shellContainment.shellDocClientH, `${vp.width}x${vp.height}: shell document vertical overflow ${shellContainment.shellDocScrollH} > ${shellContainment.shellDocClientH}`);
      assert(shellContainment.shellDwrapScrollH <= shellContainment.shellDwrapClientH, `${vp.width}x${vp.height}: shell .dwrap vertical overflow ${shellContainment.shellDwrapScrollH} > ${shellContainment.shellDwrapClientH}`);
      assert.deepEqual(errors, [], `page errors at ${vp.width}x${vp.height}: ${errors.join('; ')}`);
      await ctx.close();
    }
    console.log('PASS conv-ux-restyle-live-polish at 1680x960 and 1440x900');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
