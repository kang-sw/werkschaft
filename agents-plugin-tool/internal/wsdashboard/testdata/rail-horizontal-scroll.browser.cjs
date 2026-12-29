'use strict';

const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, expectMissingTextFile] = process.argv.slice(2);

async function assertRailBounds(page, label) {
  const rlist = page.locator('#rlist');
  await rlist.waitFor({ state: 'visible' });
  const box = await rlist.boundingBox();
  assert.ok(box && box.width > 0, `${label}: #rlist has non-zero box`);
  await page.mouse.move(box.x + box.width / 2, box.y + Math.min(box.height / 2, 120));
  await page.mouse.wheel(240, 0);

  const metrics = await page.evaluate(() => {
    const rl = document.getElementById('rlist');
    rl.scrollLeft = 120;
    const r = rl.getBoundingClientRect();
    const foldBtns = [...rl.querySelectorAll('button.rfh')].map(el => ({
      kind: el.getAttribute('data-k'),
      rect: el.getBoundingClientRect().toJSON(),
    }));
    const controls = [...rl.querySelectorAll('.rfh, .rpwt, .rnew, .rdel, .r-config-gear, .wsbar .rmore, .wsbar .ct, .rrev, .drtail')]
      .filter(el => {
        const er = el.getBoundingClientRect();
        return er.width > 0 && er.height > 0;
      })
      .map(el => ({
        cls: el.className,
        right: el.getBoundingClientRect().right,
      }));
    const rows = [...rl.querySelectorAll('.rs')].map(rs => {
      const s1 = rs.querySelector('.s1');
      const link = rs.querySelector('.rl');
      const rid = rs.querySelector('.rid');
      const hb = rs.querySelector('.hb');
      const tail = rs.querySelector('.drtail');
      const ract = rs.querySelector('.ract');
      const chip = rs.querySelector('.drtail > .chip');
      const when = rs.querySelector('.when');
      const rhover = rs.querySelector('.d-rhover');
      return {
        id: rs.getAttribute('data-rid'),
        s1Height: s1 ? s1.getBoundingClientRect().height : 0,
        rlWidth: link ? link.getBoundingClientRect().width : 0,
        ridWidth: rid ? rid.getBoundingClientRect().width : 0,
        ridScrollWidth: rid ? rid.scrollWidth : 0,
        ridClientWidth: rid ? rid.clientWidth : 0,
        hbWidth: hb ? hb.getBoundingClientRect().width : 0,
        hbSm: hb ? hb.classList.contains('sm') : false,
        tailWidth: tail ? tail.getBoundingClientRect().width : 0,
        ractWidth: ract ? ract.getBoundingClientRect().width : 0,
        chip: chip ? { width: chip.getBoundingClientRect().width, right: chip.getBoundingClientRect().right, scrollWidth: chip.scrollWidth, clientWidth: chip.clientWidth } : null,
        when: when ? { width: when.getBoundingClientRect().width, right: when.getBoundingClientRect().right, scrollWidth: when.scrollWidth, clientWidth: when.clientWidth } : null,
        rhoverWidth: rhover ? rhover.getBoundingClientRect().width : 0,
      };
    });
    const wthd = rl.querySelector('.wthd');
    if (wthd) wthd.classList.add('worktree-selected');
    const wthdStyle = wthd ? getComputedStyle(wthd) : null;
    const wthdOutlineOffset = wthdStyle ? wthdStyle.outlineOffset : '';
    const scrollAfterFocus = rl.scrollWidth;
    if (wthd) wthd.classList.remove('worktree-selected');
    return {
      scrollWidth: scrollAfterFocus,
      clientWidth: rl.clientWidth,
      scrollLeft: rl.scrollLeft,
      rlistRight: r.right,
      foldBtns,
      folderMenus: rl.querySelectorAll(".wsbar .rmore[data-plain-folder]").length,
      controls,
      rows,
      wthdOutlineOffset,
    };
  });

  assert.ok(
    metrics.scrollWidth <= metrics.clientWidth,
    `${label}: expected #rlist.scrollWidth (${metrics.scrollWidth}) <= clientWidth (${metrics.clientWidth})`
  );
  assert.equal(metrics.scrollLeft, 0, `${label}: #rlist.scrollLeft must remain 0 after horizontal scroll`);
  assert.equal(metrics.wthdOutlineOffset, '-2px', `${label}: .wthd focus/selected outline-offset must stay inset inside #rlist`);
  for (const id of ['rootlong', 'parentlong', 'kidlong', 'plainlong', 'shortrow']) {
    const row = metrics.rows.find(entry => entry.id === id);
    assert.ok(row, `${label}: missing expected row ${id}`);
    assert.ok(
      row.s1Height >= 27.5 && row.s1Height <= 29.5,
      `${label}: row ${row.id} .s1 height=${row.s1Height} (expected ~28px single-line)`
    );
    assert.equal(row.rhoverWidth, 0, `${label}: row ${row.id} must reserve zero .d-rhover width at rest`);
    assert.ok(row.hbWidth >= (row.hbSm ? 18 : 23), `${label}: row ${row.id} Priority 1 .hb must stay unclipped (hbWidth=${row.hbWidth})`);
    if (row.chip) {
      assert.ok(
        row.chip.width > 0 && row.chip.scrollWidth <= row.chip.clientWidth + 0.5 && row.chip.right <= metrics.rlistRight + 0.5,
        `${label}: row ${row.id} Priority 1 .chip must stay unclipped (${JSON.stringify(row.chip)} vs rlistRight=${metrics.rlistRight})`
      );
    }
    if (row.when) {
      assert.ok(
        row.when.width > 0 && row.when.scrollWidth <= row.when.clientWidth + 0.5 && row.when.right <= metrics.rlistRight + 0.5,
        `${label}: row ${row.id} Priority 1 .when must stay unclipped (${JSON.stringify(row.when)} vs rlistRight=${metrics.rlistRight})`
      );
    }
    if (row.ridScrollWidth > row.ridClientWidth + 0.5) {
      assert.ok(
        row.ractWidth <= 0.5,
        `${label}: row ${row.id} Priority 3 .ract (${row.ractWidth}) must collapse to 0px before .rid truncates`
      );
    }
    if (id === 'shortrow') {
      assert.ok(
        row.ridScrollWidth <= row.ridClientWidth + 0.5 && row.ridWidth > 0,
        `${label}: short row ${id} label must not truncate while .drtail yields (scroll=${row.ridScrollWidth}, client=${row.ridClientWidth})`
      );
      continue;
    }
    if (row.chip) {
      // Priority 1 (.chip) stays unclipped via .drtail { min-width: min-content }, so .rl keeps .hb plus remaining title space.
      assert.ok(
        row.rlWidth >= row.hbWidth && row.ridWidth > 0,
        `${label}: approval row ${row.id} .rl retains .hb + title beside unclipped .chip (rlWidth=${row.rlWidth}, ridWidth=${row.ridWidth}, tailWidth=${row.tailWidth})`
      );
      continue;
    }
    assert.ok(
      row.rlWidth >= 80 && row.ridWidth >= 40,
      `${label}: row ${row.id} .rl must retain readable width (rlWidth=${row.rlWidth}, ridWidth=${row.ridWidth}, tailWidth=${row.tailWidth})`
    );
    assert.ok(
      row.rlWidth > row.tailWidth,
      `${label}: row ${row.id} .drtail must yield before .rl collapses (rlWidth=${row.rlWidth}, tailWidth=${row.tailWidth})`
    );
  }
  assert.ok(metrics.foldBtns.length >= 2 && metrics.folderMenus > 0, `${label}: expected worktree fold buttons and plain-folder menus in #rlist`);
  for (const btn of metrics.foldBtns) {
    assert.ok(
      btn.rect.right <= metrics.rlistRight + 0.5,
      `${label}: archive/trash button (${btn.kind}) right=${btn.rect.right} exceeds #rlist right=${metrics.rlistRight}`
    );
  }
  for (const ctl of metrics.controls) {
    assert.ok(
      ctl.right <= metrics.rlistRight + 0.5,
      `${label}: control "${ctl.cls}" right=${ctl.right} exceeds #rlist right=${metrics.rlistRight}`
    );
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const ctx = await browser.newContext({ viewport: { width: 1680, height: 900 }, reducedMotion: 'reduce' });
    const page = await ctx.newPage();
    const errors = [];
    // develop builds git-ignored assets/generated/textfile-classic.mjs only
    // when frontend/build.mjs runs (ci runs it; clean checkouts hold only
    // PLACEHOLDER). When unbuilt, window.WsTextFile is undefined and
    // dashboard-composer-textfiles.js inside /s/dashboard-inline-<hash>.js
    // throws this exact TypeError on page load; expect zero errors when built.
    const inlineFrameRe = /^at https?:\/\/[^/]+\/s\/dashboard-inline-[0-9a-f]+\.js:\d+:53$/;
    page.on('pageerror', e => {
      const firstFrame = (String(e.stack || '').split('\n')[1] || '').trim();
      const isExpectedUnbuiltTextFileErr =
        expectMissingTextFile === '1' &&
        e.name === 'TypeError' &&
        e.message === "Cannot read properties of undefined (reading 'isValidTextAttachmentName')" &&
        firstFrame.startsWith(`at ${base}/s/dashboard-inline-`) &&
        inlineFrameRe.test(firstFrame);
      if (!isExpectedUnbuiltTextFileErr) errors.push(e.stack || e.message);
    });
    await page.goto(base + '/');
    await page.locator('#rlist .rwt .rficons .rfh').first().waitFor({ state: 'attached' });
    if (!await page.locator('#rlist').isVisible()) await page.locator('#railbtn').click();
    await page.locator('#rlist .rwt .rficons .rfh').first().waitFor({ state: 'visible' });
    await page.locator('#rlist .rkids .rs[data-rid="kidlong"]').waitFor({ state: 'visible' });
    // railLister starts its initial worktree-admission read only once a live
    // viewer connects; wait for that one-shot region refresh to populate
    // pending worktree metadata so it cannot replace #r-rail mid-measurement.
    await page.waitForFunction(() => !document.querySelector('#rlist .rwt.d-pend[data-admission="pending"][data-repository=""]'));

    await assertRailBounds(page, 'docked-280px');
    await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '260px'));
    await assertRailBounds(page, 'docked-260px');
    await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '220px'));
    await assertRailBounds(page, 'docked-220px');
    // The default card rail spends two 8px gutters on #rlist padding, so 216px
    // leaves the same 200px of row width this narrowest stress case had before.
    await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '216px'));
    await assertRailBounds(page, 'docked-216px');

    // Verify resting title width gain (long-title .rid wider at rest than on hover) in dark and light themes at 216px and 260px.
    for (const theme of ['dark', 'light']) {
      await page.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      for (const w of [216, 260]) {
        await page.evaluate(px => document.documentElement.style.setProperty('--rail-w', px + 'px'), w);
        await page.mouse.move(1660, 880);
        const restMetric = await page.evaluate(() => {
          const rs = document.querySelector('#rlist .rs[data-rid="plainlong"]');
          return {
            ridW: rs.querySelector('.rid').getBoundingClientRect().width,
            s1H: rs.querySelector('.s1').getBoundingClientRect().height,
          };
        });
        await page.locator('#rlist .rs[data-rid="plainlong"]').hover();
        const hov = await page.evaluate(() => {
          const rs = document.querySelector('#rlist .rs[data-rid="plainlong"]');
          return {
            ridW: rs.querySelector('.rid').getBoundingClientRect().width,
            s1H: rs.querySelector('.s1').getBoundingClientRect().height,
            rhoverDisp: getComputedStyle(rs.querySelector('.d-rhover')).display,
            overflow: document.getElementById('rlist').scrollWidth <= document.getElementById('rlist').clientWidth,
          };
        });
        assert.ok(restMetric.ridW > hov.ridW + 10, `${theme}@${w}px: plainlong resting .rid (${restMetric.ridW}) > hovered .rid (${hov.ridW})`);
        assert.ok(Math.abs(hov.s1H - restMetric.s1H) <= 0.1, `${theme}@${w}px: plainlong hover keeps exact row height (${restMetric.s1H} -> ${hov.s1H})`);
        assert.ok(hov.rhoverDisp === 'inline-flex' || hov.rhoverDisp === 'flex', `${theme}@${w}px: hovered .d-rhover visible (got ${hov.rhoverDisp})`);
        assert.ok(hov.overflow, `${theme}@${w}px: zero horizontal overflow on hover`);
        await page.locator('#rlist .rs[data-rid="shortrow"]').hover();
        const shortHov = await page.evaluate(() => {
          const rs = document.querySelector('#rlist .rs[data-rid="shortrow"]');
          const t = rs.querySelector('.drtail').getBoundingClientRect();
          return { tailW: t.width, tailH: t.height, rhoverDisp: getComputedStyle(rs.querySelector('.d-rhover')).display };
        });
        assert.ok(shortHov.rhoverDisp === 'inline-flex' || shortHov.rhoverDisp === 'flex', `${theme}@${w}px: shortrow hovered .d-rhover visible`);
        assert.ok(shortHov.tailW > 0 && shortHov.tailH > 0, `${theme}@${w}px: shortrow <a class="drtail"> keeps clickable box on hover`);
      }
    }
    await page.evaluate(() => document.documentElement.removeAttribute('data-theme'));

    await page.evaluate(() => document.documentElement.style.removeProperty('--rail-w'));
    await page.setViewportSize({ width: 1200, height: 800 });
    await page.evaluate(() => document.documentElement.classList.add('rail-open'));
    await page.locator('#rlist .rwt .rficons .rfh').first().waitFor({ state: 'visible' });
    await assertRailBounds(page, 'overlay-280px');

    assert.deepEqual(errors, [], 'unexpected pageerror: ' + errors.join('; '));
  } finally {
    await browser.close();
  }
})();
