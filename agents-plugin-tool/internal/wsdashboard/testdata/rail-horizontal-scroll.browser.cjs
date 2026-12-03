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
    const foldBtns = [...rl.querySelectorAll('.rfh')].map(el => ({
      kind: el.getAttribute('data-k'),
      rect: el.getBoundingClientRect().toJSON(),
    }));
    const controls = [...rl.querySelectorAll('.rfh, .rpwt, .rnew, .rdel, .r-config-gear, .wsbar .ct, .rrev, .drtail')]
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
      const tail = rs.querySelector('.drtail');
      const rhover = rs.querySelector('.d-rhover');
      return {
        id: rs.getAttribute('data-rid'),
        s1Height: s1 ? s1.getBoundingClientRect().height : 0,
        rlWidth: link ? link.getBoundingClientRect().width : 0,
        ridWidth: rid ? rid.getBoundingClientRect().width : 0,
        ridScrollWidth: rid ? rid.scrollWidth : 0,
        ridClientWidth: rid ? rid.clientWidth : 0,
        tailWidth: tail ? tail.getBoundingClientRect().width : 0,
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
    if (id === 'shortrow') {
      assert.ok(
        row.ridScrollWidth <= row.ridClientWidth + 0.5 && row.ridWidth > 0,
        `${label}: short row ${id} label must not truncate while .drtail yields (scroll=${row.ridScrollWidth}, client=${row.ridClientWidth})`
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
  assert.ok(metrics.foldBtns.length >= 4, `${label}: expected worktree and plain-folder archive/trash buttons in #rlist`);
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

    await assertRailBounds(page, 'docked-280px');
    await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '260px'));
    await assertRailBounds(page, 'docked-260px');
    await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '220px'));
    await assertRailBounds(page, 'docked-220px');
    await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '200px'));
    await assertRailBounds(page, 'docked-200px');

    // Verify resting title width gain (long-title .rid wider at rest than on hover) in dark and light themes at 200px and 260px.
    for (const theme of ['dark', 'light']) {
      await page.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      for (const w of [200, 260]) {
        await page.evaluate(px => document.documentElement.style.setProperty('--rail-w', px + 'px'), w);
        await page.mouse.move(1660, 880);
        const restMetric = await page.locator('#rlist .rs[data-rid="plainlong"]').evaluate(rs => ({
          ridW: rs.querySelector('.rid').getBoundingClientRect().width,
          s1H: rs.querySelector('.s1').getBoundingClientRect().height,
        }));
        await page.locator('#rlist .rs[data-rid="plainlong"]').hover();
        const hov = await page.locator('#rlist .rs[data-rid="plainlong"]').evaluate(rs => ({
          ridW: rs.querySelector('.rid').getBoundingClientRect().width,
          s1H: rs.querySelector('.s1').getBoundingClientRect().height,
          rhoverDisp: getComputedStyle(rs.querySelector('.d-rhover')).display,
          overflow: document.getElementById('rlist').scrollWidth <= document.getElementById('rlist').clientWidth,
        }));
        assert.ok(restMetric.ridW > hov.ridW + 10, `${theme}@${w}px: plainlong resting .rid (${restMetric.ridW}) > hovered .rid (${hov.ridW})`);
        assert.ok(Math.abs(hov.s1H - restMetric.s1H) <= 0.1, `${theme}@${w}px: plainlong hover keeps exact row height (${restMetric.s1H} -> ${hov.s1H})`);
        assert.ok(hov.rhoverDisp === 'inline-flex' || hov.rhoverDisp === 'flex', `${theme}@${w}px: hovered .d-rhover visible (got ${hov.rhoverDisp})`);
        assert.ok(hov.overflow, `${theme}@${w}px: zero horizontal overflow on hover`);
        await page.locator('#rlist .rs[data-rid="shortrow"]').hover();
        const shortHov = await page.locator('#rlist .rs[data-rid="shortrow"]').evaluate(rs => {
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
