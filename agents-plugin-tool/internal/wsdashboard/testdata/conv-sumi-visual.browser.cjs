'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shotsDir = '', mockupPath = ''] = process.argv.slice(2);

async function loadAllOlderEntries(page, target) {
  const hasTrimmed = () => target.evaluate(() => {
    const b = document.querySelector('#r-entries .centries');
    return !!(b && Number(b.getAttribute('data-trimmed') || 0) > 0);
  });
  if (!(await hasTrimmed())) return;
  const box = await target.locator('#convo').boundingBox();
  if (box) await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  for (let i = 0; i < 40 && (await hasTrimmed()); i++) {
    await target.evaluate(() => {
      const c = document.getElementById('convo');
      if (c) { c.scrollTop = 0; c.dispatchEvent(new Event('scroll')); }
    });
    await page.mouse.wheel(0, -240);
    await page.waitForTimeout(80);
  }
  await target.waitForSelector('#r-entries summary.au-row[data-call="call-long-1"]', { timeout: 10000 });
}

async function measureStream(frame, mode) {
  return frame.evaluate((modeName) => {
    const convo = document.getElementById('convo');
    const convoRect = convo.getBoundingClientRect();
    const entries = document.querySelector('#r-entries .centries');
    const retired = entries.querySelectorAll('.d-turn-drawer, [data-wb-folded], [data-replies], .src.wb').length;

    // 1. Tool rows: tool name protection vs long args ellipsizing, single-line height, magnifier centering
    const longRow = entries.querySelector('summary.au-row[data-call="call-long-1"]');
    const longTool = longRow.querySelector('.au-tool');
    const longArgs = longRow.querySelector('.au-args');
    const longRowRect = longRow.getBoundingClientRect();
    const longArgsCS = getComputedStyle(longArgs);

    const lensChecks = [...entries.querySelectorAll('.au-row[data-call], .au-row.au-do-head')].map((row) => {
      const lens = row.querySelector('.au-lens');
      const rr = row.getBoundingClientRect();
      return {
        id: row.getAttribute('data-call') || row.getAttribute('data-do-group') || '',
        sumi: row.getAttribute('data-sumi') || '',
        rowH: Math.round(rr.height * 100) / 100,
        hasLens: !!lens,
        lensDisplay: lens ? getComputedStyle(lens).display : 'none',
      };
    });

    // 2. WB effects card: clean single-line header (ellipsized title, @ mention pinned right, no wb: prefix, no stem, no header timestamp)
    const wbArticle = entries.querySelector('article.wbeffects.wbupdate');
    const wbTopic = wbArticle.querySelector('.wbupdate-topic');
    const wbBar = wbTopic.querySelector('.wbupdate-bar');
    const wbBarCS = getComputedStyle(wbBar);
    const wbBarBeforeCS = getComputedStyle(wbBar, '::before');
    const wbTitle = wbBar.querySelector('b');
    const wbTitleCS = getComputedStyle(wbTitle);
    const wbKey = wbBar.querySelector('.wbupdate-key');
    const wbHead = wbBar.querySelector('.wbupdate-head');
    const wbMention = wbBar.querySelector('.wbupdate-mention');
    const artR = wbArticle.getBoundingClientRect();
    const topR = wbTopic.getBoundingClientRect();
    const barR = wbBar.getBoundingClientRect();
    const titleR = wbTitle.getBoundingClientRect();
    const menR = wbMention ? wbMention.getBoundingClientRect() : null;
    const barPadRight = parseFloat(wbBarCS.paddingRight) || 0;

    // 2b. Operational row left indent rail (20px desktop, 12px compact; bubbles/wb/compaction flush at 0)
    const leadMsg = entries.querySelector(':scope > .msg.fromlead, :scope > .reply-batch');
    const firstTurn = entries.querySelector(':scope > details.turnline, :scope > .turn-with-summary');
    const leadLeft = leadMsg ? leadMsg.getBoundingClientRect().left : artR.left;
    const toolLeft = longRow.closest('.au-tools').getBoundingClientRect().left;
    const turnLeft = firstTurn ? firstTurn.getBoundingClientRect().left : NaN;

    // 3. Compaction divider: prominent centered borderless capsule with generous vertical margins
    const compDetails = entries.querySelector('.sysline.boundary-badge.compaction');
    const compDetailsCS = getComputedStyle(compDetails);
    const compSum = compDetails.querySelector(':scope > summary');
    const compCS = getComputedStyle(compSum);
    const compR = compSum.getBoundingClientRect();
    const compDetailsR = compDetails.getBoundingClientRect();

    // 4. Turn micro-footers: normal, zero-tool, failed, exact & estimated tokens
    const footers = [...entries.querySelectorAll('details.turnline > summary')].map((sum) => {
      const r = sum.getBoundingClientRect();
      const cs = getComputedStyle(sum);
      const owner = sum.closest('[data-conv-turn]');
      const tok = sum.querySelector('.turn-tok');
      return {
        height: Math.round(r.height * 100) / 100,
        opacity: parseFloat(cs.opacity),
        failed: owner ? owner.hasAttribute('data-turn-failed') : false,
        est: owner ? owner.hasAttribute('data-turn-tok-est') : false,
        tokText: tok ? tok.textContent.trim() : '',
        rightOverflow: Math.round((r.right - convoRect.right) * 100) / 100,
      };
    });

    // 5. ws/do groups: synthetic head clickable, children indented, continuation preserved, parented nested, solo single-row
    const doHead = entries.querySelector('.au-do-head[data-do-group]');
    const doHeadCS = getComputedStyle(doHead);
    const doHeadR = doHead.getBoundingClientRect();
    const doHeadToolR = doHead.querySelector('.au-tool').getBoundingClientRect();
    const longToolR = longTool.getBoundingClientRect();
    const doHeadRightR = doHead.querySelector('.au-right .au-tok').getBoundingClientRect();
    const longRightR = longRow.querySelector('.au-right .au-tok').getBoundingClientRect();
    const unparentedId = doHead.getAttribute('data-do-group');
    const unparentedChildren = [...entries.querySelectorAll(`li.au-do-child[data-do-id="${unparentedId}"]`)];
    const firstChildRowR = unparentedChildren[0].querySelector('.au-row').getBoundingClientRect();

    const parentedOuterLi = entries.querySelector('summary.au-row[data-call="call-do-outer"]').closest('li');
    const parentedId = parentedOuterLi.getAttribute('data-do-id');
    const parentedOuterR = parentedOuterLi.querySelector('.au-row').getBoundingClientRect();
    const parentedChildren = [...entries.querySelectorAll(`li.au-do-child[data-do-id="${parentedId}"]`)];
    const parentedChildR = parentedChildren[0].querySelector('.au-row').getBoundingClientRect();

    const soloLi = entries.querySelector('summary.au-row[data-call="call-do-solo"]').closest('li');

    // Exhaustive top-level operational .conv-row alignment invariant: EVERY visible
    // operational row in #convo (excluding bubbles, wb cards, centered compaction
    // capsules, and intentionally nested .au-do-child rows) must share ONE exact
    // .row-icon X and ONE exact .row-content X within <= 1px.
    const rowAlign = [...entries.querySelectorAll('.conv-row:not(.mh):not(.aph)')]
      .filter((row) => row.getClientRects().length > 0 && !row.closest('li.au-do-child') && !row.closest('.boundary-badge'))
      .map((row) => {
        const icon = row.querySelector(':scope > .row-icon');
        const content = row.querySelector(':scope > .row-content');
        const arr = icon ? icon.querySelector(':scope > .arr') : null;
        const ir = icon ? icon.getBoundingClientRect() : null;
        const cr = content ? content.getBoundingClientRect() : null;
        const ar = arr ? arr.getBoundingClientRect() : null;
        return {
          cls: row.className,
          iconLeft: ir ? Math.round(ir.left * 100) / 100 : NaN,
          contentLeft: cr ? Math.round(cr.left * 100) / 100 : NaN,
          arrRight: ar ? Math.round(ar.right * 100) / 100 : NaN,
          hasArr: !!arr,
        };
      });

    return {
      mode: modeName,
      retired,
      convoOverflowX: Math.round((convo.scrollWidth - convo.clientWidth) * 100) / 100,
      rowAlign,
      longTool: {
        text: longTool.textContent.trim(),
        scrollW: longTool.scrollWidth,
        clientW: longTool.clientWidth,
        width: Math.round(longTool.getBoundingClientRect().width * 100) / 100,
      },
      longArgs: {
        scrollW: longArgs.scrollWidth,
        clientW: longArgs.clientWidth,
        textOverflow: longArgsCS.textOverflow,
        whiteSpace: longArgsCS.whiteSpace,
      },
      longRowH: Math.round(longRowRect.height * 100) / 100,
      lensChecks,
      wb: {
        artTop: Math.round(artR.top * 100) / 100,
        topicTop: Math.round(topR.top * 100) / 100,
        topicRightOverflow: Math.round((topR.right - convoRect.right) * 100) / 100,
        barDisplay: wbBarCS.display,
        barFlexWrap: wbBarCS.flexWrap,
        barHeight: Math.round(barR.height * 100) / 100,
        prefixContent: wbBarBeforeCS.content,
        keyHidden: !wbKey || getComputedStyle(wbKey).display === 'none',
        headHidden: !wbHead || getComputedStyle(wbHead).display === 'none',
        titleTextOverflow: wbTitleCS.textOverflow,
        titleWhiteSpace: wbTitleCS.whiteSpace,
        mentionTopic: wbMention ? (wbMention.getAttribute('data-wb-mention-topic') || '') : '',
        mentionPinnedRightDelta: menR ? Math.round(Math.abs((barR.right - barPadRight) - menR.right) * 100) / 100 : NaN,
        mentionClearsTitle: !!(menR && titleR.right <= menR.left + 0.5),
        mentionSameLine: !!(menR && Math.abs(((menR.top + menR.bottom) / 2) - ((titleR.top + titleR.bottom) / 2)) <= 2),
        hasOriginPill: !!wbArticle.querySelector('.src.wb'),
      },
      rail: {
        wbDelta: Math.round(Math.abs(artR.left - leadLeft) * 100) / 100,
        compDelta: Math.round(Math.abs(compDetailsR.left - leadLeft) * 100) / 100,
        toolIndent: Math.round((toolLeft - leadLeft) * 100) / 100,
        turnIndent: Math.round((turnLeft - leadLeft) * 100) / 100,
      },
      compaction: {
        borderTopWidth: compCS.borderTopWidth,
        borderRadius: parseFloat(compCS.borderRadius),
        opacity: parseFloat(compCS.opacity),
        marginTop: parseFloat(compDetailsCS.marginTop),
        marginBottom: parseFloat(compDetailsCS.marginBottom),
        centerDelta: Math.round(Math.abs(((compR.left + compR.right) / 2) - ((compDetailsR.left + compDetailsR.right) / 2)) * 100) / 100,
        height: Math.round(compR.height * 100) / 100,
      },
      footers,
      wsdo: {
        headCursor: doHeadCS.cursor,
        headRole: doHead.getAttribute('role'),
        headTabindex: doHead.getAttribute('tabindex'),
        headToolLeftDelta: Math.round(Math.abs(doHeadToolR.left - longToolR.left) * 100) / 100,
        headRightDelta: Math.round(Math.abs(doHeadRightR.right - longRightR.right) * 100) / 100,
        unparentedId,
        unparentedChildCount: unparentedChildren.length,
        unparentedIndentPx: Math.round((firstChildRowR.left - doHeadR.left) * 100) / 100,
        parentedHasGroupClass: parentedOuterLi.classList.contains('au-do-group'),
        parentedChildCount: parentedChildren.length,
        parentedIndentPx: Math.round((parentedChildR.left - parentedOuterR.left) * 100) / 100,
        soloHasGroupClass: soloLi.classList.contains('au-do-group'),
        soloHasDoID: soloLi.hasAttribute('data-do-id'),
      },
    };
  }, mode);
}

function assertMetrics(m, isCompact) {
  assert.equal(m.retired, 0, `${m.mode}: retired DOM or .src.wb found`);
  assert(m.convoOverflowX <= 1, `${m.mode}: #convo horizontal overflow ${m.convoOverflowX}px`);

  // Tool name protected while long args ellipsize
  assert.equal(m.longTool.text, 'Read');
  assert(m.longTool.width > 0 && m.longTool.scrollW <= m.longTool.clientW + 1, `${m.mode}: tool name truncated: ${JSON.stringify(m.longTool)}`);
  assert(m.longArgs.scrollW > m.longArgs.clientW + 2, `${m.mode}: long args did not ellipsize: ${JSON.stringify(m.longArgs)}`);
  assert.equal(m.longArgs.textOverflow, 'ellipsis', `${m.mode}: args text-overflow must be ellipsis`);
  assert.equal(m.longArgs.whiteSpace, 'nowrap', `${m.mode}: args white-space must be nowrap`);
  const maxRowH = isCompact ? 26 : 28;
  assert(m.longRowH <= maxRowH, `${m.mode}: routine tool row must stay single-line (<= ${maxRowH}px), got ${m.longRowH}px`);

  // .au-lens is retired and visually hidden on every inspectable row; compact rows stay one line.
  assert(m.lensChecks.length >= 9, `${m.mode}: expected >= 9 inspectable rows, got ${m.lensChecks.length}`);
  for (const row of m.lensChecks) {
    assert.equal(row.lensDisplay, 'none', `${m.mode}: .au-lens must be hidden on ${row.id} (${row.sumi}), got ${row.lensDisplay}`);
    if (isCompact) {
      assert(row.rowH <= 26, `${m.mode}: compact row ${row.id} (${row.sumi}) must stay one line (<= 26px), got ${row.rowH}px`);
    }
  }

  // WB effects card geometry (clean single-line header: ellipsized title, @ mention pinned right, no wb: prefix/stem/header time)
  assert(Math.abs(m.wb.artTop - m.wb.topicTop) <= 1, `${m.mode}: orphan timestamp space above WB card (${m.wb.artTop} vs ${m.wb.topicTop})`);
  assert(m.wb.topicRightOverflow <= 0.5, `${m.mode}: WB card right edge clips outside column (${m.wb.topicRightOverflow}px)`);
  assert.equal(m.wb.barDisplay, 'flex', `${m.mode}: WB header must use flex layout`);
  assert.equal(m.wb.barFlexWrap, 'nowrap', `${m.mode}: WB header must stay single-line nowrap`);
  assert(m.wb.barHeight <= (isCompact ? 38 : 42), `${m.mode}: WB header must stay single-line, got ${m.wb.barHeight}px`);
  assert.equal(m.wb.prefixContent, 'none', `${m.mode}: WB header must omit left wb: prefix badge`);
  assert.equal(m.wb.keyHidden, true, `${m.mode}: WB header must hide raw topic stem slug`);
  assert.equal(m.wb.headHidden, true, `${m.mode}: WB header must pin only @ mention button on right (hide inline timestamp)`);
  assert.equal(m.wb.titleTextOverflow, 'ellipsis', `${m.mode}: WB topic title must ellipsize on overflow`);
  assert.equal(m.wb.titleWhiteSpace, 'nowrap', `${m.mode}: WB topic title must stay single-line`);
  assert(m.wb.mentionTopic.length > 0, `${m.mode}: WB @ mention button must retain data-wb-mention-topic`);
  assert(m.wb.mentionPinnedRightDelta <= 1.5, `${m.mode}: WB @ mention button not pinned to far right edge (delta ${m.wb.mentionPinnedRightDelta}px)`);
  assert.equal(m.wb.mentionClearsTitle, true, `${m.mode}: WB @ mention button overlaps topic title`);
  assert.equal(m.wb.mentionSameLine, true, `${m.mode}: WB @ mention button must align on the same line as topic title`);
  assert.equal(m.wb.hasOriginPill, false, `${m.mode}: WB card must not render .src.wb origin pill`);

  // Exhaustive operational row alignment invariant (zero whack-a-mole across all row types)
  assert(m.rowAlign.length >= 10, `${m.mode}: expected >= 10 visible operational rows, got ${m.rowAlign.length}`);
  const baseIconLeft = m.rowAlign[0].iconLeft;
  const baseContentLeft = m.rowAlign[0].contentLeft;
  for (const r of m.rowAlign) {
    assert(Math.abs(r.iconLeft - baseIconLeft) <= 1, `${m.mode}: operational row iconLeft drifted (${r.iconLeft} vs ${baseIconLeft}) on ${r.cls}`);
    assert(Math.abs(r.contentLeft - baseContentLeft) <= 1, `${m.mode}: operational row contentLeft drifted (${r.contentLeft} vs ${baseContentLeft}) on ${r.cls}`);
    if (r.hasArr) {
      assert(r.arrRight <= r.iconLeft + 0.5, `${m.mode}: direction arrow overlaps .row-icon (${r.arrRight} vs ${r.iconLeft}) on ${r.cls}`);
    }
  }

  // Operational row left-indent rail (20px desktop / 12px compact; primary cards & compaction stay flush at 0)
  const expectedRail = isCompact ? 12 : 20;
  assert(m.rail.wbDelta <= 1, `${m.mode}: WB card must stay flush with primary column (delta ${m.rail.wbDelta}px)`);
  assert(m.rail.compDelta <= 1, `${m.mode}: compaction capsule must stay full-width flush (delta ${m.rail.compDelta}px)`);
  assert(Math.abs(m.rail.toolIndent - expectedRail) <= 1, `${m.mode}: tool rows expected ${expectedRail}px rail indent, got ${m.rail.toolIndent}px`);
  assert(Math.abs(m.rail.turnIndent - expectedRail) <= 1, `${m.mode}: turn footer expected ${expectedRail}px rail indent, got ${m.rail.turnIndent}px`);

  // Prominent centered borderless compaction capsule
  assert.equal(m.compaction.borderTopWidth, '0px', `${m.mode}: compaction capsule must remain borderless`);
  assert(m.compaction.borderRadius >= 12, `${m.mode}: compaction divider must be a pill capsule, got radius ${m.compaction.borderRadius}px`);
  assert.equal(m.compaction.opacity, 1, `${m.mode}: compaction capsule must be full-prominence at rest, got opacity ${m.compaction.opacity}`);
  assert(m.compaction.marginTop >= (isCompact ? 14 : 18), `${m.mode}: compaction top margin too tight (${m.compaction.marginTop}px)`);
  assert(m.compaction.marginBottom >= (isCompact ? 12 : 16), `${m.mode}: compaction bottom margin too tight (${m.compaction.marginBottom}px)`);
  assert(m.compaction.centerDelta <= 1.5, `${m.mode}: compaction capsule not centered (delta ${m.compaction.centerDelta}px)`);

  // Micro-footers: 3 turns (normal exact, zero-tool estimated, failed estimated)
  assert.equal(m.footers.length, 3, `${m.mode}: expected 3 completed turn footers`);
  for (const f of m.footers) {
    assert(f.height <= 26, `${m.mode}: turn micro-footer must be single-line (<= 26px), got ${f.height}px`);
    assert(f.rightOverflow <= 0.5, `${m.mode}: turn micro-footer overflows column by ${f.rightOverflow}px`);
    if (!f.failed) {
      assert(f.opacity < 0.8, `${m.mode}: normal turn micro-footer must be whisper-quiet (< 0.8 opacity), got ${f.opacity}`);
    }
  }
  assert.equal(m.footers[0].est, false, `${m.mode}: turn 1 has exact tokens`);
  assert.equal(m.footers[1].est, true, `${m.mode}: turn 2 zero-tool has estimated tokens`);
  assert.equal(m.footers[2].failed, true, `${m.mode}: turn 3 is failed`);

  // ws/do groups
  assert.equal(m.wsdo.headCursor, 'pointer', `${m.mode}: ws/do group head must have cursor: pointer`);
  assert.equal(m.wsdo.headRole, 'button');
  assert.equal(m.wsdo.headTabindex, '0');
  assert(m.wsdo.headToolLeftDelta <= 1, `${m.mode}: ws/do head tool label misaligned with routine tool rows by ${m.wsdo.headToolLeftDelta}px`);
  assert(m.wsdo.headRightDelta <= 1, `${m.mode}: ws/do head right tokens misaligned with routine tool rows by ${m.wsdo.headRightDelta}px`);
  assert.equal(m.wsdo.unparentedChildCount, 1, `${m.mode}: empty-parent ws/do executions separated by mail must have distinct identities`);
  assert(m.wsdo.unparentedIndentPx >= (isCompact ? 10 : 14), `${m.mode}: unparented ws/do child not indented (${m.wsdo.unparentedIndentPx}px)`);
  assert.equal(m.wsdo.parentedHasGroupClass, true, `${m.mode}: parented outer ws/do must carry au-do-group`);
  assert.equal(m.wsdo.parentedChildCount, 2, `${m.mode}: parented ws/do must have 2 indented children`);
  assert(m.wsdo.parentedIndentPx >= (isCompact ? 10 : 14), `${m.mode}: parented ws/do child not indented (${m.wsdo.parentedIndentPx}px)`);
  assert.equal(m.wsdo.soloHasGroupClass, false, `${m.mode}: solo ws/do with no children must render cleanly as a single row`);
  assert.equal(m.wsdo.soloHasDoID, false, `${m.mode}: solo ws/do must have no dangling group id`);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const errors = [];
  try {
    if (shotsDir) fs.mkdirSync(shotsDir, { recursive: true });

    // 1. Live Desktop 1440x900
    {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'dark', reducedMotion: 'reduce', locale: 'en-US' });
      await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
      const page = await ctx.newPage();
      page.on('pageerror', (e) => errors.push('desktop: ' + e.message));
      await page.goto(base + '/s/sumivisual', { waitUntil: 'domcontentloaded' });
      await page.waitForSelector('iframe.sframe.on');
      const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await frame.waitForSelector('#r-entries article.wbeffects.wbupdate');
      await loadAllOlderEntries(page, frame);
      await frame.waitForSelector('#r-entries .au-do-head');
      await page.waitForTimeout(200);

      // Scroll to top so call-long-1 is in view before hover
      await frame.evaluate(() => { const c = document.getElementById('convo'); if (c) c.scrollTop = 0; });
      await page.waitForTimeout(80);

      // Hover long tool row to verify hover tonal lift and hidden .au-lens
      await frame.locator('summary.au-row[data-call="call-long-1"]').hover();
      await page.waitForTimeout(80);
      const hoverCheck = await frame.locator('summary.au-row[data-call="call-long-1"]').evaluate((row) => {
        const lens = row.querySelector('.au-lens');
        return {
          rowOpacity: parseFloat(getComputedStyle(row).opacity),
          cursor: getComputedStyle(row).cursor,
          lensDisplay: lens ? getComputedStyle(lens).display : 'none',
        };
      });
      assert(hoverCheck.rowOpacity >= 0.95, `desktop: hovered tool row opacity expected >= 0.95, got ${hoverCheck.rowOpacity}`);
      assert.equal(hoverCheck.cursor, 'pointer', `desktop: inspectable tool row cursor expected pointer, got ${hoverCheck.cursor}`);
      assert.equal(hoverCheck.lensDisplay, 'none', `desktop: .au-lens must remain hidden on hover`);

      // Hover ws/do head to verify clickable visual lift and hidden .au-lens
      await frame.locator('.au-do-head').first().hover();
      await page.waitForTimeout(80);
      const doHover = await frame.locator('.au-do-head').first().evaluate((el) => ({
        opacity: parseFloat(getComputedStyle(el).opacity),
        lensDisplay: getComputedStyle(el.querySelector('.au-lens')).display,
      }));
      assert(doHover.opacity >= 0.95, `desktop: hovered .au-do-head opacity expected >= 0.95, got ${doHover.opacity}`);
      assert.equal(doHover.lensDisplay, 'none', `desktop: .au-do-head .au-lens must stay hidden`);

      // Move pointer away for resting screenshot
      await page.mouse.move(4, 4);
      await page.waitForTimeout(80);

      const m = await measureStream(frame, 'desktop-1440x900');
      console.log(JSON.stringify(m));
      assertMetrics(m, false);

      if (shotsDir) {
        // Scroll top so all tiers from Turn 1 are framed cleanly, then capture viewport + full stream
        await frame.evaluate(() => { const c = document.getElementById('convo'); if (c) c.scrollTop = 0; });
        await page.waitForTimeout(100);
        await page.screenshot({ path: path.join(shotsDir, 'live-desktop-1440x900.png') });
        await frame.locator('#convo').screenshot({ path: path.join(shotsDir, 'live-desktop-convo-top.png') });
        await frame.evaluate(() => { const c = document.getElementById('convo'); if (c) c.scrollTop = c.scrollHeight; });
        await page.waitForTimeout(100);
        await frame.locator('#convo').screenshot({ path: path.join(shotsDir, 'live-desktop-convo-bottom.png') });
      }
      // Empty-parent fragments separated by mail have independent exact-ID inspectors.
      await frame.locator('.au-do-head').first().click();
      await frame.locator('.au-win .au-panel [data-au-group-call="do-20-1"]').waitFor();
      assert.equal(await frame.locator('.au-win .au-panel [data-au-group-call]').count(), 1);
      await frame.locator('.au-win .au-close').click();
      const heads = frame.locator('.au-do-head');
      assert.notEqual(await heads.nth(0).getAttribute('data-do-group'), await heads.nth(1).getAttribute('data-do-group'));
      await heads.nth(1).click();
      await frame.locator('.au-win .au-panel [data-au-group-call="do-20-2"]').waitFor();
      assert.equal(await frame.locator('.au-win .au-panel [data-au-group-call]').count(), 1);
      await frame.locator('.au-win .au-close').click();
      // A standalone parented head uses the same server head shape as an
      // unparented one; the outer call can live outside this tools fragment.
      await frame.locator('.au-do-head').first().evaluate(el => el.setAttribute('data-do-parent', 'call-do-outer'));
      const parentRequest = page.waitForRequest(r => r.url().includes('/audit/events?call=call-do-outer'));
      await frame.locator('.au-do-head').first().focus();
      await frame.locator('.au-do-head').first().press('Enter');
      await parentRequest;
      await frame.locator('.au-win').waitFor({state:'visible'});
      assert.equal(await frame.locator('.au-win .au-panel [data-au-group-call]').count(), 0);
      assert((await frame.locator('.au-win').textContent()).includes('ws/do'));

      // Verify running ws/do heads and running nested children stay full opacity (1) at rest.
      const runOpacity = await frame.evaluate(() => {
        const doHead = document.querySelector('#r-entries .au-do-head[data-sumi="wsdo"]');
        const childRow = document.querySelector('#r-entries li.au-do-child > .au-call-details > summary.au-row');
        doHead.classList.add('au-run');
        childRow.classList.remove('au-done');
        childRow.classList.add('au-run');
        const res = {
          doHead: parseFloat(getComputedStyle(doHead).opacity),
          childRow: parseFloat(getComputedStyle(childRow).opacity),
        };
        doHead.classList.remove('au-run');
        childRow.classList.remove('au-run');
        childRow.classList.add('au-done');
        return res;
      });
      assert.equal(runOpacity.doHead, 1, `desktop: running ws/do head opacity expected 1, got ${runOpacity.doHead}`);
      assert.equal(runOpacity.childRow, 1, `desktop: running child row opacity expected 1, got ${runOpacity.childRow}`);
      await ctx.close();
    }

    // 2. Reference mockup PNGs (default body[data-tone="sumi"] data-wash="subtle") at matching viewports
    if (shotsDir && mockupPath && fs.existsSync(mockupPath)) {
      const url = pathToFileURL(mockupPath).href;
      for (const [name, vp] of [['mockup-desktop-1440x900.png', { width: 1440, height: 900 }], ['mockup-compact-360.png', { width: 360, height: 780 }]]) {
        const ctx = await browser.newContext({ viewport: vp, colorScheme: 'dark', reducedMotion: 'reduce', locale: 'en-US' });
        const page = await ctx.newPage();
        await page.goto(url, { waitUntil: 'domcontentloaded' });
        await page.waitForTimeout(250);
        await page.screenshot({ path: path.join(shotsDir, name) });
        await ctx.close();
      }
    }

    // 3. Live Compact 360x780 (framed inside a 360x780 host iframe, matching real Companion Messenger mount)
    {
      const ctx = await browser.newContext({ viewport: { width: 360, height: 780 }, colorScheme: 'dark', reducedMotion: 'reduce', locale: 'en-US' });
      await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
      const page = await ctx.newPage();
      page.on('pageerror', (e) => errors.push('compact: ' + e.message));
      await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
      await page.evaluate((src) => {
        document.documentElement.style.cssText = 'margin:0;padding:0;height:100%;overflow:hidden';
        document.body.style.cssText = 'margin:0;padding:0;height:100%;overflow:hidden';
        document.body.innerHTML = '';
        const f = document.createElement('iframe');
        f.id = 'compact-frame';
        f.src = src;
        f.style.cssText = 'width:360px;height:780px;border:0;display:block';
        document.body.appendChild(f);
      }, base + '/s/sumivisual?frame=1&compact=1');
      await page.waitForSelector('#compact-frame');
      const cframe = await (await page.locator('#compact-frame').elementHandle()).contentFrame();
      await cframe.waitForSelector('#r-entries article.wbeffects.wbupdate', { state: 'visible', timeout: 15000 });
      await loadAllOlderEntries(page, cframe);
      await cframe.waitForSelector('#r-entries .au-do-head');
      await page.waitForTimeout(200);

      const m = await measureStream(cframe, 'compact-360');
      console.log(JSON.stringify(m));
      assertMetrics(m, true);

      if (shotsDir) {
        await cframe.evaluate(() => { const c = document.getElementById('convo'); if (c) c.scrollTop = 0; });
        await page.waitForTimeout(100);
        await page.screenshot({ path: path.join(shotsDir, 'live-compact-360-top.png') });
        await cframe.evaluate(() => { const c = document.getElementById('convo'); if (c) c.scrollTop = c.scrollHeight; });
        await page.waitForTimeout(100);
        await page.screenshot({ path: path.join(shotsDir, 'live-compact-360-bottom.png') });
      }
      // Deterministic long-title WB header case on 360px compact: title ellipsizes on 1 line with @ mention pinned flush right.
      const ellipsizedWb = await cframe.evaluate(() => {
        const convo = document.getElementById('convo');
        const wbTopic = document.querySelector('#r-entries article.wbeffects.wbupdate .wbupdate-topic');
        const bar = wbTopic.querySelector('.wbupdate-bar');
        const title = bar.querySelector('b');
        const men = bar.querySelector('.wbupdate-mention');
        title.textContent = 'Chat Panel Structured Cards Extended Topic Title That Must Ellipsize On One Line';
        const barR = bar.getBoundingClientRect();
        const barPadRight = parseFloat(getComputedStyle(bar).paddingRight) || 0;
        const titleR = title.getBoundingClientRect();
        const menR = men.getBoundingClientRect();
        return {
          barHeight: Math.round(barR.height * 100) / 100,
          titleEllipsized: title.scrollWidth > title.clientWidth + 2,
          sameLine: Math.abs(((menR.top + menR.bottom) / 2) - ((titleR.top + titleR.bottom) / 2)) <= 2,
          clearsTitle: titleR.right <= menR.left + 0.5,
          rightDelta: Math.round(Math.abs((barR.right - barPadRight) - menR.right) * 100) / 100,
          overflowX: Math.round((convo.scrollWidth - convo.clientWidth) * 100) / 100,
        };
      });
      assert(ellipsizedWb.barHeight <= 38, `compact-360: long WB header wrapped past 1 line (${ellipsizedWb.barHeight}px): ${JSON.stringify(ellipsizedWb)}`);
      assert.equal(ellipsizedWb.titleEllipsized, true, `compact-360: long WB title did not ellipsize: ${JSON.stringify(ellipsizedWb)}`);
      assert.equal(ellipsizedWb.sameLine, true, `compact-360: WB @ mention button not on same line as ellipsized title: ${JSON.stringify(ellipsizedWb)}`);
      assert.equal(ellipsizedWb.clearsTitle, true, `compact-360: WB @ mention button overlapped ellipsized title: ${JSON.stringify(ellipsizedWb)}`);
      assert(ellipsizedWb.rightDelta <= 1.5, `compact-360: WB @ mention button not pinned right (delta ${ellipsizedWb.rightDelta}px)`);
      assert(ellipsizedWb.overflowX <= 1, `compact-360: long WB header overflowed #convo by ${ellipsizedWb.overflowX}px`);
      await ctx.close();
    }

    assert.deepEqual(errors, [], 'page errors: ' + errors.join('; '));
    console.log('PASS conv-sumi-visual desktop-1440x900 + compact-360');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
