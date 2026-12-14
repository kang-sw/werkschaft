const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, shots] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [440, 1440]) {
      const page = await browser.newPage({ viewport: { width, height: 850 }, colorScheme: 'dark' });
      applyDefaultTimeouts(page);
      await page.goto(base + '/s/livesession');
      const convo = page.frameLocator('iframe.sframe.on').locator('#convo');
      const turnSummary = convo.locator('.turnline > summary.conv-row').first();
      await turnSummary.waitFor();
      await convo.locator('.mailline.sent .mpeer').filter({ hasText: 'id:recipientmailgeometry' }).waitFor();
      if (shots) await convo.screenshot({ path: path.join(shots, width + '.png') });

      const metrics = await convo.evaluate(el => {
        const bounds = node => {
          const { left, right, width } = node.getBoundingClientRect();
          return { left, right, width };
        };
        const rowMetrics = row => {
          const r = row.getBoundingClientRect();
          const axisEl = row.querySelector(':scope > .au-right > .au-dur') || row.querySelector(':scope > .au-right > time.t') || row.querySelector(':scope > .row-time > time');
          return {
            row: bounds(row),
            height: Math.round(r.height * 100) / 100,
            trailing: bounds(row.querySelector('.row-time')),
            axisRight: axisEl ? Math.round(axisEl.getBoundingClientRect().right * 100) / 100 : NaN,
            icon: bounds(row.querySelector('.row-icon > .i') || row.querySelector('.row-icon')),
            iconBox: bounds(row.querySelector('.row-icon')),
            content: bounds(row.querySelector('.row-content')),
          };
        };
        const turnMetrics = row => {
          const main = row.querySelector('.row-content');
          const reason = row.querySelector('.d-turn-reason');
          const tok = row.querySelector('.turn-tok');
          return {
            ...rowMetrics(row), main: bounds(main),
            height: row.getBoundingClientRect().height,
            reasonEllipsized: !!reason && getComputedStyle(reason).textOverflow === 'ellipsis' && reason.scrollWidth > reason.clientWidth,
            tok: bounds(tok), tokText: tok.textContent.trim(),
            tokShrink: getComputedStyle(tok).flexShrink,
            tokClipped: tok.scrollWidth > tok.clientWidth,
          };
        };
        const mail = [...el.querySelectorAll('.mailline > .conv-row')]
          .filter(row => row.querySelector('.mpeer')?.textContent.endsWith('mailgeometry'))
          .map(row => {
            const preview = row.querySelector('.mfirst');
            return {
              ...rowMetrics(row),
              arrow: bounds(row.querySelector('.arr')),
              address: bounds(row.querySelector('.mpeer')),
              count: row.querySelector('.au-tok').textContent,
              ellipsized: getComputedStyle(preview).textOverflow === 'ellipsis' && preview.scrollWidth > preview.clientWidth,
            };
          });
        const tool = el.querySelector('.conv-row[data-call="overflow-call"]');
        const routineTool = el.querySelector('.conv-row[data-call="overflow-turn2-call"]');
        const turns = [...el.querySelectorAll('.turnline > summary.conv-row')];
        const secondTurn = turns[1];
        return {
          scrollWidth: el.scrollWidth, clientWidth: el.clientWidth,
          mail,
          tool: { ...rowMetrics(tool), paired: tool.classList.contains('au-paired') },
          routineTool: routineTool ? rowMetrics(routineTool) : null,
          turn: turnMetrics(turns[0]),
          turnReasonless: secondTurn ? turnMetrics(secondTurn) : null,
          toolCount: tool.querySelector('.au-tok').textContent,
          toolDuration: tool.querySelector('.au-dur').textContent,
        };
      });
      console.log(JSON.stringify({ width, ...metrics }));
      assert(metrics.scrollWidth <= metrics.clientWidth, `${width}px viewport overflows the conversation scroller`);
      assert.equal(metrics.mail.length, 2, 'incoming and outgoing mail rows');
      assert.equal(metrics.toolCount, '+115');
      assert.equal(metrics.toolDuration, '<0.1s');
      for (const { row, trailing } of [...metrics.mail, metrics.tool, metrics.turn, ...(metrics.turnReasonless ? [metrics.turnReasonless] : [])]) {
        assert(trailing.width > 0 && trailing.right <= row.right, 'trailing metadata fits the row');
      }
      for (const t of [metrics.turn, metrics.turnReasonless].filter(Boolean)) {
        assert.equal(t.tokShrink, '0', 'turn token count must never shrink');
        assert(!t.tokClipped, 'turn token count must never clip');
        assert(t.tok.width > 0 && t.tok.right <= t.main.right + 0.5 && t.tok.right <= t.trailing.left,
          'turn token count fits unclipped before row-time');
        assert(Math.abs(t.height - 22) <= 0.5, `${width}px: turn footer expected 22px, got ${t.height}px`);
        assert(t.tokText.startsWith('+') && t.tokText.endsWith(' tok'), 'expected formatted token count');
      }
      assert.equal(metrics.tool.paired, true, `${width}px: mailbox_send tool row paired with sent mail should carry .au-paired`);
      assert(Math.abs(metrics.tool.height - 19) <= 0.5, `${width}px: paired tool row expected 19px, got ${metrics.tool.height}px`);
      assert(metrics.routineTool, `${width}px: missing routine Turn 2 tool row`);
      assert(Math.abs(metrics.routineTool.height - 22) <= 0.5, `${width}px: routine tool row expected 22px, got ${metrics.routineTool.height}px`);
      if (width <= 440) {
        assert(metrics.turn.reasonEllipsized, '440px viewport ellipsizes long turn reason');
      }
      for (const mail of metrics.mail) {
        assert(Math.abs(mail.height - 22) <= 0.5, `${width}px: mail row expected 22px, got ${mail.height}px`);
        assert(Math.abs(mail.axisRight - metrics.tool.axisRight) <= 1, `${width}px: mail time right (${mail.axisRight}) vs tool .au-dur right (${metrics.tool.axisRight}) drifted > 1px`);
        assert.equal(mail.count, '+188');
        assert(mail.ellipsized, 'long mail preview ellipsizes');
        assert(mail.arrow.right <= mail.icon.left && mail.icon.right <= mail.address.left,
          'direction arrow, envelope, and address have separate space');
        assert(Math.abs(mail.icon.left - metrics.mail[0].icon.left) <= 1, 'folded mail icons share a gutter');
        assert(Math.abs(mail.iconBox.left - metrics.tool.iconBox.left) <= 1, 'mail envelope column aligns with tool check column');
        assert(Math.abs(mail.content.left - metrics.tool.content.left) <= 1, 'mail peer column aligns with tool name column');
        assert(Math.abs(mail.iconBox.left - metrics.turn.iconBox.left) <= 1, 'turn icon column aligns with tool and mail column');
        assert(Math.abs(mail.content.left - metrics.turn.content.left) <= 1, 'turn content column aligns with tool and mail column');
      }
      await page.close();
    }
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
