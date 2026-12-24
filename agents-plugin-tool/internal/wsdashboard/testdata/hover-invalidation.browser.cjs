// Focused browser regression for wildcard hover/focus child selectors in the
// real page-items.css and dashboard-rail-leads.css files. CDP invalidation
// tracking must show no allDescendantsMightBeInvalid subtree for those rules
// while the own hover/focus UX (held dim restore, rail action reveal) stays.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

(async () => {
  const pageItemsPath = process.argv[2];
  const pageItemsStatusPath = process.argv[3];
  const railLeadsPath = process.argv[4];
  const railLeadsCompactPath = process.argv[5];
  assert.ok(pageItemsPath && pageItemsStatusPath && railLeadsPath && railLeadsCompactPath, 'usage: hover-invalidation.browser.cjs <page-items.css> <page-items-status.css> <dashboard-rail-leads.css> <dashboard-rail-leads-compact.css>');
  const pageCss = fs.readFileSync(pageItemsPath, 'utf8') + fs.readFileSync(pageItemsStatusPath, 'utf8');
  const railCss = fs.readFileSync(railLeadsPath, 'utf8') + fs.readFileSync(railLeadsCompactPath, 'utf8');

  const html = `<!doctype html><html><head><style>${pageCss}\n${railCss}</style><style id="fixture-layout">
    body { margin: 0; font: 14px sans-serif; }
    #convo { width: 480px; }
    .msg { width: 460px; margin: 8px; padding: 8px; background: #f4f4f4; }
    .rail { position: fixed; top: 8px; right: 8px; width: 300px; }
    .rs { height: 40px; }
  </style></head><body>
    <div id="convo">
      <div class="msg fromlead" id="probe">
        <div class="bub">
          <details open id="probe-details">
            <summary>Native details</summary>
            <div class="md"><p>Nested <span>details content</span></p></div>
          </details>
          <div id="probe-unrelated" class="md"><p>Unrelated message text <span>stable</span></p></div>
        </div>
      </div>
      <div class="msg fromlead" id="heldmsg">
        <div class="acks">
          <div class="arow wb-held" id="item-1" data-id="1">
            <label class="ack"><input type="checkbox" data-id="1"><span class="atext"><span class="head"><span class="id">A1</span><span class="title">Held acknowledgement</span></span><span class="item-body"><span class="why">Held rationale</span><span class="links"><span class="link">ref</span></span></span></span></label>
          </div>
          <div class="ckrow wb-held" id="item-2" data-id="2">
            <label class="ck"><input type="checkbox" data-id="2"><span class="atext"><span class="head"><span class="id">C1</span><span class="title">Held check</span></span><span class="item-body"><span class="why">Held check rationale</span><span class="links"><span class="link">ref</span></span></span></span></label>
          </div>
        </div>
      </div>
    </div>
    <div class="rail" id="rail">
      <div class="rs" id="row1">
        <div class="s1">
          <a class="rl" href="#row1">row</a>
          <a class="drtail" href="#row1" tabindex="-1">
            <span class="ract" data-act="tool">tool</span>
            <span class="chip perm">approve</span>
            <span class="qbn" role="img" aria-label="questions">ask</span>
            <span class="drslot">now</span>
          </a>
          <span class="d-rhover"><button type="button" class="rc-rail-more">more</button><button type="button" class="drren">rename</button></span>
        </div>
      </div>
    </div>
  </body></html>`;

  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
    applyDefaultTimeouts(page.context());
    await page.setContent(html);
    const cdp = await page.context().newCDPSession(page);

    const neutral = () => page.mouse.move(640, 800);

    async function traceWith(targetPage, targetCdp, action) {
      const events = [];
      const onData = e => events.push(...e.value);
      targetCdp.on('Tracing.dataCollected', onData);
      try {
        await targetCdp.send('Tracing.start', {
          categories: 'toplevel,devtools.timeline,blink,disabled-by-default-devtools.timeline.invalidationTracking',
          transferMode: 'ReportEvents',
        });
        await action();
        await targetPage.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
        const done = new Promise(resolve => targetCdp.once('Tracing.tracingComplete', resolve));
        await targetCdp.send('Tracing.end');
        await done;
      } finally {
        targetCdp.off('Tracing.dataCollected', onData);
      }
      return events;
    }
    const withTrace = action => traceWith(page, cdp, action);

    function invalidationEvents(events) {
      return events.filter(e => e.name === 'StyleInvalidatorInvalidationTracking' && e.ph === 'I');
    }
    function selectorsOf(e) {
      return (e.args?.data?.selectors || []).map(s => (typeof s === 'string' ? s : s.selector || '')).filter(Boolean);
    }
    function broadFor(events, selectorPart) {
      return invalidationEvents(events).filter(e => {
        if (!selectorsOf(e).some(s => s.includes(selectorPart))) return false;
        return (e.args?.data?.invalidationList || []).some(item => item.allDescendantsMightBeInvalid === true);
      });
    }
    function assertNarrow(events, label, expectedPart) {
      if (expectedPart) {
        const observed = invalidationEvents(events)
          .filter(e => selectorsOf(e).some(s => s.includes(expectedPart)));
        assert.ok(observed.length > 0,
          `${label}: expected recognizable StyleInvalidatorInvalidationTracking telemetry for ${expectedPart}; got ` +
          JSON.stringify(invalidationEvents(events).map(e => e.args?.data)));
      }
      for (const part of ['.atext >', '.drtail >']) {
        const broad = broadFor(events, part);
        assert.equal(broad.length, 0,
          `${label}: ${part} hover/focus invalidation must not mark all descendants invalid; got ` +
          JSON.stringify(broad.map(e => e.args?.data)));
      }
      const wildcard = invalidationEvents(events)
        .flatMap(selectorsOf)
        .filter(s => /\.(?:atext|drtail)\s*>\s*\*/.test(s));
      assert.equal(wildcard.length, 0,
        `${label}: wildcard right-hand child selectors must not remain: ${JSON.stringify(wildcard)}`);
    }

    // Positive instrumentation control: an isolated broad descendant hover rule
    // must surface a recognizable allDescendantsMightBeInvalid payload through
    // the same CDP trace and parser used by the production fixture.
    const controlPage = await browser.newPage({ viewport: { width: 320, height: 240 } });
    try {
      applyDefaultTimeouts(controlPage.context());
      await controlPage.setContent(`<!doctype html><html><head><style>
        body { margin: 0; }
        .control { width: 200px; height: 100px; background: #eee; }
        .control:hover > * { color: rgb(1, 2, 3); }
      </style></head><body>
        <div class="control" id="control"><div class="control-child">control</div></div>
      </body></html>`);
      const controlCdp = await controlPage.context().newCDPSession(controlPage);
      const controlTrace = await traceWith(controlPage, controlCdp, async () => {
        await controlPage.locator('#control').hover();
        await controlPage.waitForFunction(() => document.querySelector('#control').matches(':hover'));
      });
      const controlBroad = broadFor(controlTrace, '.control:hover >');
      assert.ok(controlBroad.length > 0,
        'invalidation tracking control must report allDescendantsMightBeInvalid telemetry; got ' +
        JSON.stringify(invalidationEvents(controlTrace).map(e => e.args?.data)));
      assert.ok(controlBroad.some(e => selectorsOf(e).some(s => s.includes('.control:hover > *'))),
        'invalidation tracking control selector payload must be recognizable; got ' +
        JSON.stringify(controlBroad.map(e => e.args?.data)));
    } finally {
      await controlPage.close();
    }

    // Unaffected message hover with nested native details must not schedule a
    // subtree-wide invalidation.
    await neutral();
    const probeTrace = await withTrace(async () => {
      await page.locator('#probe').hover();
      await page.waitForFunction(() => document.querySelector('#probe').matches(':hover'));
    });
    assertNarrow(probeTrace, 'unaffected message hover');
    const probeBroad = invalidationEvents(probeTrace).filter(e =>
      (e.args?.data?.invalidationList || []).some(item => item.allDescendantsMightBeInvalid === true));
    assert.equal(probeBroad.length, 0,
      'unaffected message hover must not schedule a subtree-wide invalidation; got ' +
      JSON.stringify(probeBroad.map(e => e.args?.data)));

    async function waitHeldOpacity(rowSel, expected) {
      await page.waitForFunction(({ rowSel, expected }) => {
        const row = document.querySelector(rowSel);
        if (!row) return false;
        const nodes = [...row.querySelectorAll('.atext > .head, .atext > .item-body')];
        return nodes.length === 2 && nodes.every(n => getComputedStyle(n).opacity === expected);
      }, { rowSel, expected });
    }

    for (const rowSel of ['#item-1', '#item-2']) {
      await neutral();
      await waitHeldOpacity(rowSel, '0.62');
      const hoverTrace = await withTrace(async () => {
        await page.locator(rowSel).hover();
        await waitHeldOpacity(rowSel, '1');
      });
      assertNarrow(hoverTrace, `${rowSel} hover`, '.atext >');

      await neutral();
      await waitHeldOpacity(rowSel, '0.62');

      const focusTrace = await withTrace(async () => {
        await page.evaluate(sel => document.querySelector(sel + ' input').focus(), rowSel);
        await waitHeldOpacity(rowSel, '1');
      });
      assertNarrow(focusTrace, `${rowSel} focus-within`, '.atext >');

      await page.evaluate(() => document.activeElement && document.activeElement.blur());
      await neutral();
      await waitHeldOpacity(rowSel, '0.62');
    }

    const railChildren = ['.ract', '.chip', '.qbn', '.drslot'];
    async function waitRailHidden() {
      await page.waitForFunction(children => {
        const row = document.querySelector('#row1');
        if (!row) return false;
        const tail = row.querySelector('.drtail');
        const hidden = children.every(cls => {
          const el = tail.querySelector(':scope > ' + cls);
          return el && getComputedStyle(el).display === 'none';
        });
        const hover = row.querySelector('.d-rhover');
        const hoverDisplay = hover ? getComputedStyle(hover).display : 'missing';
        return hidden && (hoverDisplay === 'flex' || hoverDisplay === 'inline-flex');
      }, railChildren);
    }
    async function waitRailShown() {
      await page.waitForFunction(children => {
        const row = document.querySelector('#row1');
        if (!row) return false;
        const tail = row.querySelector('.drtail');
        const shown = children.every(cls => {
          const el = tail.querySelector(':scope > ' + cls);
          return el && getComputedStyle(el).display !== 'none';
        });
        const hover = row.querySelector('.d-rhover');
        return shown && hover && getComputedStyle(hover).display === 'none';
      }, railChildren);
    }

    await neutral();
    await waitRailShown();
    const railHoverTrace = await withTrace(async () => {
      await page.locator('#row1').hover();
      await waitRailHidden();
    });
    assertNarrow(railHoverTrace, 'rail hover', '.drtail >');

    await neutral();
    await waitRailShown();
    const railFocusTrace = await withTrace(async () => {
      await page.locator('#row1 .drtail').focus();
      await waitRailHidden();
    });
    assertNarrow(railFocusTrace, 'rail focus-within', '.drtail >');
    await page.evaluate(() => document.activeElement && document.activeElement.blur());
    await neutral();
    await waitRailShown();

    for (const cls of ['d-holding', 'd-rfocus']) {
      await neutral();
      const trace = await withTrace(async () => {
        await page.evaluate(c => document.querySelector('#row1').classList.add(c), cls);
        await waitRailHidden();
      });
      assertNarrow(trace, `rail ${cls}`, '.drtail >');
      await page.evaluate(c => document.querySelector('#row1').classList.remove(c), cls);
      await waitRailShown();
    }

    console.log('hover invalidation: narrow held/rail child selectors and own hover/focus UX passed');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
