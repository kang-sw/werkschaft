// Run by TestRailFolderDropBrowser with real Go-served shell, framed session,
// rail-folder-drop ES module, WebSocket rail swaps, and POST /rail/workspaces/drop.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots] = process.argv.slice(2);

async function fetchJSON(url) {
  const res = await fetch(url);
  assert.equal(res.status, 200, `GET ${url} -> ${res.status}`);
  return res.json();
}

async function createContext(browser, { viewport, enableCaps, pathMap }) {
  const context = await browser.newContext({
    viewport,
    locale: 'ko-KR',
    colorScheme: 'dark',
  });
  await context.addInitScript(({ caps, map }) => {
    if (window !== window.top) return;
    const workers = navigator.serviceWorker;
    if (workers) {
      Object.getPrototypeOf(workers).register = async () => {
        throw new Error('No service workers in fixture');
      };
    }
    if (caps) {
      window.__wsDesktopCaps = Object.freeze({
        shell: 'electron',
        apiVersion: 1,
        shellVersion: '0.1.0',
        features: Object.freeze(['folder-drop.v1']),
      });
      window.werkschaftFolderDrop = Object.freeze({
        pathFor(file) {
          if (!file || typeof file.name !== 'string') return '';
          return map[file.name] || '';
        },
      });
    }
  }, { caps: enableCaps, map: pathMap });
  return context;
}

async function waitShellAndFrameReady(page, expectDropMounted) {
  await page.locator('#rail').waitFor({ state: 'attached' });
  await page.locator('#rlist').waitFor({ state: 'attached' });
  if (expectDropMounted) {
    assert.equal(await page.evaluate(() => window.WsDesktopCaps.present()), true,
      'positive cases must use a declared Desktop capability');
    assert.equal(await page.evaluate(() => window.WsDesktopCaps.has('folder-drop.v1')), true);
    await page.waitForFunction(() => {
      return !!document.getElementById('rail-drop-overlay') &&
        typeof window.WsRailFolderDrop?.onFrameDrag === 'function';
    });
  }
  await page.waitForFunction(() => {
    const iframe = document.querySelector('#frames > iframe.sframe.on');
    if (!iframe || !iframe.contentDocument || !iframe.contentWindow) return false;
    return iframe.contentDocument.readyState === 'complete' &&
      iframe.contentWindow.WsRailDropHost?.framed === true &&
      typeof iframe.contentWindow.WsFilesDnd?.nativeStart === 'function';
  });
}

async function dispatchDragOnPage(page, selector, eventType, filesSpec) {
  await page.evaluate(({ sel, type, files }) => {
    const target = sel === 'document' ? document : document.querySelector(sel);
    if (!target) throw new Error(`missing drag target: ${sel}`);
    const dt = new DataTransfer();
    for (const f of files) {
      dt.items.add(new File(f.content ? [f.content] : [], f.name, { type: f.type || '' }));
    }
    const ev = new DragEvent(type, {
      bubbles: true,
      cancelable: true,
      dataTransfer: dt,
      relatedTarget: null,
    });
    target.dispatchEvent(ev);
  }, { sel: selector, type: eventType, files: filesSpec });
}

async function dispatchDragInFrame(page, eventType, filesSpec) {
  await page.evaluate(({ type, files }) => {
    const iframe = document.querySelector('#frames > iframe.sframe.on');
    if (!iframe || !iframe.contentDocument || !iframe.contentWindow) {
      throw new Error('missing active session iframe');
    }
    const win = iframe.contentWindow;
    const doc = iframe.contentDocument;
    const target = type === 'dragleave' ? doc : (doc.body || doc.documentElement);
    const dt = new win.DataTransfer();
    for (const f of files) {
      dt.items.add(new win.File(f.content ? [f.content] : [], f.name, { type: f.type || '' }));
    }
    const ev = new win.DragEvent(type, {
      bubbles: true,
      cancelable: true,
      dataTransfer: dt,
      relatedTarget: null,
    });
    target.dispatchEvent(ev);
  }, { type: eventType, files: filesSpec });
}

async function overlayState(page) {
  return page.evaluate(() => {
    const el = document.getElementById('rail-drop-overlay');
    if (!el) return { mounted: false, hidden: true, active: null, over: null, label: '' };
    const labelEl = el.querySelector('.rail-drop-label');
    return {
      mounted: true,
      hidden: el.hidden,
      active: el.getAttribute('data-active'),
      over: el.getAttribute('data-over'),
      label: labelEl ? labelEl.textContent : '',
      parentId: el.parentElement ? el.parentElement.id : '',
      insideRegion: !!document.getElementById('r-rail')?.contains(el),
    };
  });
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const errors = [];
  const asset404s = [];

  function attachDiagnostics(page, tag) {
    page.on('pageerror', (e) => errors.push(`[${tag}] pageerror: ${e.stack || e.message}`));
    page.on('response', (res) => {
      const u = new URL(res.url());
      if (u.pathname.startsWith('/s/') && res.status() === 404) {
        asset404s.push(`[${tag}] 404 ${u.pathname}`);
      }
    });
  }

  try {
    const info = await fetchJSON(base + '/fixture-control');
    const pathMap = {
      'zz-plain-folder': info.plainDir,
      'zz-target-wt': info.linkedWt,
      'zz-target-repo': info.repoRoot,
    };
    const folderFiles = [{ name: 'zz-target-repo', type: '' }];
    const imageFiles = [{ name: 'pic.png', type: 'image/png', content: 'x' }];

    // ------------------------------------------------------------------
    // Scenario 1b: Without folder-drop.v1 capability -> never mounts/shows
    // ------------------------------------------------------------------
    {
      const noCapCtx = await createContext(browser, {
        viewport: { width: 1700, height: 900 },
        enableCaps: false,
        pathMap,
      });
      const noCapPage = await noCapCtx.newPage();
      attachDiagnostics(noCapPage, 'no-cap');
      await noCapPage.goto(base + '/s/fixturesess');
      await waitShellAndFrameReady(noCapPage, false);

      // Give module scripts a beat to finish executing if any would have mounted.
      await noCapPage.waitForTimeout(150);
      assert.equal((await overlayState(noCapPage)).mounted, false, 'overlay must not mount without folder-drop.v1');
      await dispatchDragOnPage(noCapPage, 'document', 'dragenter', folderFiles);
      await dispatchDragOnPage(noCapPage, '#rail', 'dragover', folderFiles);
      assert.equal((await overlayState(noCapPage)).mounted, false, 'eligible drag must not show overlay without capability');
      await dispatchDragOnPage(noCapPage, '#rail', 'drop', folderFiles);
      assert.equal((await fetchJSON(base + '/fixture-control?op=drop-calls')).dropCalls, 0, 'drop without capability must not post');
      await noCapCtx.close();
    }

    // ------------------------------------------------------------------
    // Main context WITH folder-drop.v1 capability + preload bridge
    // ------------------------------------------------------------------
    const context = await createContext(browser, {
      viewport: { width: 1700, height: 900 },
      enableCaps: true,
      pathMap,
    });
    const page = await context.newPage();
    attachDiagnostics(page, 'main');
    await page.goto(base + '/s/fixturesess');
    await waitShellAndFrameReady(page, true);

    // ------------------------------------------------------------------
    // Scenario 1a: Eligibility & activation gates
    // ------------------------------------------------------------------
    {
      const init = await overlayState(page);
      assert.equal(init.mounted, true);
      assert.equal(init.hidden, true);
      assert.equal(init.parentId, 'rail');
      assert.equal(init.insideRegion, false, 'overlay must live outside #r-rail');
      assert.equal(init.label, '여기에 드롭', 'localized ko drop label expected');

      // Eligible folder drag over document shows overlay; over #rail sets data-over="1".
      await dispatchDragOnPage(page, 'document', 'dragenter', folderFiles);
      let st = await overlayState(page);
      assert.equal(st.hidden, false);
      assert.equal(st.active, '1');
      assert.equal(st.over, null);

      await dispatchDragOnPage(page, '#rail', 'dragenter', folderFiles);
      await dispatchDragOnPage(page, '#rail', 'dragover', folderFiles);
      st = await overlayState(page);
      assert.equal(st.hidden, false);
      assert.equal(st.active, '1');
      assert.equal(st.over, '1');

      await dispatchDragOnPage(page, 'document', 'dragend', []);
      st = await overlayState(page);
      assert.equal(st.hidden, true);
      assert.equal(st.active, null);
      assert.equal(st.over, null);

      // Image-MIME drag must NOT show overlay.
      await dispatchDragOnPage(page, 'document', 'dragenter', imageFiles);
      await dispatchDragOnPage(page, '#rail', 'dragover', imageFiles);
      st = await overlayState(page);
      assert.equal(st.hidden, true, 'image-MIME drag must not activate rail overlay');
      await dispatchDragOnPage(page, 'document', 'dragend', []);

      // Native explorer drag in shell suppresses overlay and drop.
      const nativePaths = await page.evaluate(() => {
        window.wsDaemonNativeDrag = { start: () => new Promise(() => {}) };
        window.WsFilesDnd.nativeStart(
          new Event('dragstart', { cancelable: true }),
          [{ path: 'README.md' }],
          (cb) => cb('fixture-shell-ticket')
        );
        return window.WsFilesDnd.nativePaths();
      });
      assert.deepEqual(nativePaths, ['README.md']);

      await dispatchDragOnPage(page, 'document', 'dragenter', folderFiles);
      await dispatchDragOnPage(page, '#rail', 'dragover', folderFiles);
      assert.equal((await overlayState(page)).hidden, true, 'shell native drag must suppress overlay');
      await dispatchDragOnPage(page, '#rail', 'drop', folderFiles);
      await page.waitForTimeout(100);
      assert.equal((await fetchJSON(base + '/fixture-control?op=drop-calls')).dropCalls, 0, 'shell native drag must suppress drop POST');

      await page.evaluate(() => { window.WsFilesDnd.nativeConsume(); });
      assert.equal(await page.evaluate(() => window.WsFilesDnd.nativePaths()), null);
    }

    // ------------------------------------------------------------------
    // Scenario 2: Rail SSE/WS swap persistence during active drag
    // ------------------------------------------------------------------
    {
      await dispatchDragOnPage(page, '#rail', 'dragenter', folderFiles);
      await dispatchDragOnPage(page, '#rail', 'dragover', folderFiles);
      assert.equal((await overlayState(page)).over, '1');

      await page.evaluate(() => {
        window.__savedOverlayEl = document.getElementById('rail-drop-overlay');
      });
      const oldGen = await page.locator('#rlist').getAttribute('data-lgen');
      await fetchJSON(base + '/fixture-control?op=swap');
      await page.waitForFunction(
        (prev) => document.querySelector('#rlist')?.getAttribute('data-lgen') !== prev,
        oldGen
      );

      const kept = await page.evaluate(() => {
        const cur = document.getElementById('rail-drop-overlay');
        return {
          sameNode: cur === window.__savedOverlayEl,
          connected: !!cur && cur.isConnected,
          hidden: !!cur && cur.hidden,
          active: cur?.getAttribute('data-active') || null,
          over: cur?.getAttribute('data-over') || null,
          outsideRegion: !!cur && !document.getElementById('r-rail')?.contains(cur),
        };
      });
      assert.equal(kept.sameNode, true, 'overlay DOM node must survive rail swap intact');
      assert.equal(kept.connected, true);
      assert.equal(kept.hidden, false);
      assert.equal(kept.active, '1');
      assert.equal(kept.over, '1');
      assert.equal(kept.outsideRegion, true);

      // ------------------------------------------------------------------
      // Scenario 7: Capture dark & light overlay screenshots while active!
      // ------------------------------------------------------------------
      async function captureOverlay(theme, fileName) {
        await page.emulateMedia({ colorScheme: theme });
        await page.evaluate((t) => {
          document.documentElement.setAttribute('data-theme', t);
          const iframe = document.querySelector('#frames > iframe.sframe.on');
          if (iframe?.contentDocument?.documentElement) {
            iframe.contentDocument.documentElement.setAttribute('data-theme', t);
          }
        }, theme);
        await page.waitForTimeout(240);
        const box = await page.locator('#rail').boundingBox();
        assert.ok(box && box.width > 100 && box.height > 200, `unexpected #rail box: ${JSON.stringify(box)}`);
        const vp = page.viewportSize();
        const pad = 16;
        const x = Math.max(0, Math.floor(box.x - pad));
        const y = Math.max(0, Math.floor(box.y - pad));
        const w = Math.min(vp.width - x, Math.ceil(box.width + pad * 2));
        const h = Math.min(vp.height - y, Math.ceil(box.height + pad * 2));
        await page.screenshot({
          path: path.join(shots, fileName),
          clip: { x, y, width: w, height: h },
        });
      }
      await captureOverlay('dark', 'overlay-dark.png');
      await captureOverlay('light', 'overlay-light.png');
      await page.emulateMedia({ colorScheme: 'dark' });
      await page.evaluate(() => {
        document.documentElement.setAttribute('data-theme', 'dark');
        const iframe = document.querySelector('#frames > iframe.sframe.on');
        if (iframe?.contentDocument?.documentElement) {
          iframe.contentDocument.documentElement.setAttribute('data-theme', 'dark');
        }
      });

      await dispatchDragOnPage(page, 'document', 'dragend', []);
      assert.equal((await overlayState(page)).hidden, true);
    }

    // ------------------------------------------------------------------
    // Scenario 3: Framed session iframe forwarding & mutual native suppression (2761)
    // ------------------------------------------------------------------
    {
      // 3a: Eligible drag in session iframe lights shell overlay.
      await dispatchDragInFrame(page, 'dragenter', folderFiles);
      await dispatchDragInFrame(page, 'dragover', folderFiles);
      await page.waitForFunction(() => {
        const el = document.getElementById('rail-drop-overlay');
        return !!el && !el.hidden && el.getAttribute('data-active') === '1';
      });

      // 3b: dragleave out of iframe hides shell overlay.
      await dispatchDragInFrame(page, 'dragleave', []);
      await page.waitForFunction(() => {
        const el = document.getElementById('rail-drop-overlay');
        return !!el && el.hidden === true;
      });

      // 3c: Forwarded drag with no refresh auto-expires after ~1s.
      const startedAt = Date.now();
      await dispatchDragInFrame(page, 'dragenter', folderFiles);
      await page.waitForFunction(() => {
        const el = document.getElementById('rail-drop-overlay');
        return !!el && !el.hidden && el.getAttribute('data-active') === '1';
      });
      await page.waitForFunction(
        () => document.getElementById('rail-drop-overlay')?.hidden === true,
        undefined,
        { timeout: 4000 }
      );
      const elapsedMs = Date.now() - startedAt;
      assert.ok(elapsedMs >= 700, `forwarded active expired too early (${elapsedMs}ms)`);

      // 3d: Shell native drag suppresses forwarded iframe drag & drop.
      await page.evaluate(() => {
        window.wsDaemonNativeDrag = { start: () => new Promise(() => {}) };
        window.WsFilesDnd.nativeStart(
          new Event('dragstart', { cancelable: true }),
          [{ path: 'shell-file.txt' }],
          (cb) => cb('shell-native-2')
        );
      });
      await dispatchDragInFrame(page, 'dragenter', folderFiles);
      await dispatchDragInFrame(page, 'dragover', folderFiles);
      await page.waitForTimeout(150);
      assert.equal((await overlayState(page)).hidden, true, 'shell native drag must suppress iframe-forwarded overlay');
      await dispatchDragOnPage(page, '#rail', 'drop', folderFiles);
      await page.waitForTimeout(100);
      assert.equal((await fetchJSON(base + '/fixture-control?op=drop-calls')).dropCalls, 0);
      await dispatchDragInFrame(page, 'dragleave', []);
      await page.evaluate(() => { window.WsFilesDnd.nativeConsume(); });

      // 3e: Iframe native drag (native: true via rail-drop-drag) suppresses shell drag & drop.
      await page.evaluate(() => new Promise((resolve, reject) => {
        const timer = setTimeout(() => reject(new Error('timeout waiting for iframe native:true message')), 3000);
        function onMsg(e) {
          if (e.data && e.data.wsShell === 'rail-drop-drag' && e.data.native === true) {
            clearTimeout(timer);
            window.removeEventListener('message', onMsg);
            resolve();
          }
        }
        window.addEventListener('message', onMsg);
        const iframe = document.querySelector('#frames > iframe.sframe.on');
        const iw = iframe.contentWindow;
        iw.wsDaemonNativeDrag = { start: () => new Promise(() => {}) };
        iw.WsFilesDnd.nativeStart(
          new iw.Event('dragstart', { cancelable: true }),
          [{ path: 'frame-file.txt' }],
          (cb) => cb('frame-native-1')
        );
      }));

      await dispatchDragOnPage(page, 'document', 'dragenter', folderFiles);
      await dispatchDragOnPage(page, '#rail', 'dragover', folderFiles);
      assert.equal((await overlayState(page)).hidden, true, 'iframe native drag must suppress shell overlay');
      await dispatchDragOnPage(page, '#rail', 'drop', folderFiles);
      await page.waitForTimeout(100);
      assert.equal((await fetchJSON(base + '/fixture-control?op=drop-calls')).dropCalls, 0, 'iframe native drag must suppress shell drop POST');

      // 3f: Clearing iframe native drag restores normal drag behavior.
      await page.evaluate(() => new Promise((resolve, reject) => {
        const timer = setTimeout(() => reject(new Error('timeout waiting for iframe native:false message')), 3000);
        function onMsg(e) {
          if (e.data && e.data.wsShell === 'rail-drop-drag' && e.data.native === false) {
            clearTimeout(timer);
            window.removeEventListener('message', onMsg);
            resolve();
          }
        }
        window.addEventListener('message', onMsg);
        const iframe = document.querySelector('#frames > iframe.sframe.on');
        iframe.contentWindow.WsFilesDnd.nativeConsume();
      }));

      await dispatchDragOnPage(page, 'document', 'dragenter', folderFiles);
      assert.equal((await overlayState(page)).hidden, false, 'normal drag must work after iframe native drag clears');
      await dispatchDragOnPage(page, 'document', 'dragend', []);
    }

    // ------------------------------------------------------------------
    // Scenario 4: Narrow drawer auto-open at 1200x800 (Decision 2752)
    // ------------------------------------------------------------------
    {
      await page.setViewportSize({ width: 1200, height: 800 });
      await page.evaluate(() => document.documentElement.classList.remove('rail-open'));
      await page.locator('#railbtn').waitFor({ state: 'visible' });
      assert.equal(
        await page.evaluate(() => document.documentElement.classList.contains('rail-open')),
        false
      );

      // Must open immediately on first eligible dragenter (no dwell timer).
      const openedSync = await page.evaluate((files) => {
        const btn = document.getElementById('railbtn');
        const dt = new DataTransfer();
        for (const f of files) dt.items.add(new File([], f.name, { type: f.type || '' }));
        btn.dispatchEvent(new DragEvent('dragenter', { bubbles: true, cancelable: true, dataTransfer: dt }));
        return document.documentElement.classList.contains('rail-open');
      }, folderFiles);
      assert.equal(openedSync, true, 'narrow drawer must open immediately on eligible dragenter over #railbtn');

      // Cancel drag -> drawer stays open.
      await dispatchDragOnPage(page, 'document', 'dragend', []);
      assert.equal(
        await page.evaluate(() => document.documentElement.classList.contains('rail-open')),
        true,
        'narrow drawer must remain open after drag cancel'
      );
      await page.evaluate(() => document.documentElement.classList.remove('rail-open'));
    }

    // ------------------------------------------------------------------
    // Scenario 5: Wide IDE shell collapsed rail auto-expand at 1700x900 (2755)
    // ------------------------------------------------------------------
    {
      await page.setViewportSize({ width: 1700, height: 900 });
      await page.evaluate(() => {
        localStorage.setItem('ws.dashboard.railCollapsed', '1');
      });
      await page.reload();
      await waitShellAndFrameReady(page, true);

      assert.equal(
        await page.evaluate(() => document.documentElement.getAttribute('data-rail-collapsed')),
        'true',
        'rail should start collapsed at 1700px'
      );
      await page.locator('#railbtn').waitFor({ state: 'visible' });

      await dispatchDragOnPage(page, '#railbtn', 'dragenter', folderFiles);
      await dispatchDragOnPage(page, '#railbtn', 'dragover', folderFiles);

      const expanded = await page.evaluate(() => ({
        attr: document.documentElement.getAttribute('data-rail-collapsed'),
        stored: localStorage.getItem('ws.dashboard.railCollapsed'),
      }));
      assert.equal(expanded.attr, null, 'collapsed wide IDE rail must expand on eligible drag over #railbtn');
      assert.equal(expanded.stored, null, 'uncollapsed state must be persisted in localStorage');

      // Reload and confirm persistence.
      await page.reload();
      await waitShellAndFrameReady(page, true);
      assert.equal(
        await page.evaluate(() => document.documentElement.getAttribute('data-rail-collapsed')),
        null,
        'expanded state must persist across reload'
      );

      // Second eligible drag over #railbtn while expanded must NOT collapse it.
      await dispatchDragOnPage(page, '#railbtn', 'dragenter', folderFiles);
      await dispatchDragOnPage(page, '#railbtn', 'dragover', folderFiles);
      assert.equal(
        await page.evaluate(() => document.documentElement.getAttribute('data-rail-collapsed')),
        null,
        'second eligible drag over #railbtn must not collapse an already expanded rail'
      );
      await dispatchDragOnPage(page, 'document', 'dragend', []);
    }

    // ------------------------------------------------------------------
    // Scenario 6: End-to-end drop + two-step async reread & worktree reveal
    // ------------------------------------------------------------------
    for (const reducedMotion of ['no-preference', 'reduce']) {
      await fetchJSON(base + '/fixture-control?op=reset-repo');
      await page.emulateMedia({ reducedMotion });
      await page.setViewportSize({ width: 1700, height: 800 });
      // Pre-collapse the target repo workspace in rail localStorage before drop.
      await page.evaluate((repoRoot) => {
        localStorage.setItem('ws.dashboard.railcol', JSON.stringify([repoRoot]));
      }, info.repoRoot);
      await page.reload();
      await waitShellAndFrameReady(page, true);

      const scrollMetrics = await page.evaluate(() => {
        const list = document.getElementById('rlist');
        list.scrollTop = 0;
        return { scrollHeight: list.scrollHeight, clientHeight: list.clientHeight };
      });
      assert.ok(
        scrollMetrics.scrollHeight > scrollMetrics.clientHeight + 80,
        `expected #rlist vertical overflow before drop, got ${JSON.stringify(scrollMetrics)}`
      );

      // Drop TWO folders: plain folder first, linked worktree second (so reply.reveal targets the admitted worktree!).
      const dropFiles = [
        { name: 'zz-plain-folder', type: '' },
        { name: 'zz-target-wt', type: '' },
      ];
      const dropRespPromise = page.waitForResponse(
        (res) => res.url() === base + '/rail/workspaces/drop' && res.request().method() === 'POST'
      );
      await dispatchDragOnPage(page, '#rail', 'dragenter', dropFiles);
      await dispatchDragOnPage(page, '#rail', 'dragover', dropFiles);
      await dispatchDragOnPage(page, '#rail', 'drop', dropFiles);

      const dropResp = await dropRespPromise;
      assert.equal(dropResp.status(), 200);
      const reply = await dropResp.json();
      assert.equal(reply.items.length, 2);
      assert.equal(reply.items[0].ok, true);
      assert.equal(reply.items[0].root, info.plainDir);
      assert.equal(reply.items[0].repo, false);
      assert.equal(reply.items[1].ok, true);
      assert.equal(reply.items[1].root, info.repoRoot);
      assert.equal(reply.items[1].worktree, info.linkedWt);
      assert.equal(reply.items[1].admitted, true);
      assert.equal(reply.reveal?.root, info.repoRoot);
      assert.equal(reply.reveal?.worktree, info.linkedWt);
      assert.ok(reply.summary && reply.summary.length > 0, 'expected server summary');

      // Toast appears with the server's summary line.
      await page.waitForFunction(
        (summary) => {
          const toast = document.querySelector('#rail > .rtoast.on');
          return !!toast && toast.textContent.includes(summary);
        },
        reply.summary
      );

      // Step 1 of async reread: workspace rows arrive (target repo collapsed, worktree NOT listed yet).
      let oldGen = await page.locator('#rlist').getAttribute('data-lgen');
      await fetchJSON(base + '/fixture-control?op=swap-workspaces');
      await page.waitForFunction(
        (prev) => document.querySelector('#rlist')?.getAttribute('data-lgen') !== prev,
        oldGen
      );

      const afterSwap1 = await page.evaluate(({ plainDir, repoRoot, linkedWt }) => {
        const plainWs = document.querySelector(`#rlist .rws[data-ws=${JSON.stringify(plainDir)}]`);
        const repoWs = document.querySelector(`#rlist .rws[data-ws=${JSON.stringify(repoRoot)}]`);
        const wtRow = document.querySelector(`#rlist .rwt[data-g=${JSON.stringify(linkedWt)}]`);
        const toast = document.querySelector('#rail > .rtoast.on');
        return {
          hasPlain: !!plainWs,
          hasRepo: !!repoWs,
          repoCollapsed: !!repoWs && repoWs.classList.contains('col'),
          hasWorktreeYet: !!wtRow,
          toastVisible: !!toast,
        };
      }, { plainDir: info.plainDir, repoRoot: info.repoRoot, linkedWt: info.linkedWt });

      assert.equal(afterSwap1.hasPlain, true, 'plain folder workspace must appear on swap 1');
      assert.equal(afterSwap1.hasRepo, true, 'repo workspace must appear on swap 1');
      assert.equal(afterSwap1.repoCollapsed, true, 'pre-collapsed repo workspace should remain collapsed until worktree arrives');
      assert.equal(afterSwap1.hasWorktreeYet, false, 'linked worktree must not be rendered on intermediate workspace-only swap');
      assert.equal(afterSwap1.toastVisible, true, 'rail toast must persist across swap 1');

      // Step 2 of async reread: admitted worktree arrives -> pending reveal expands workspace & scrolls row into view!
      oldGen = await page.locator('#rlist').getAttribute('data-lgen');
      const swap2 = await fetchJSON(base + '/fixture-control?op=swap-worktrees');
      assert.ok(swap2.worktreeCount >= 2, `expected worktrees in repo reread, got ${JSON.stringify(swap2)}`);
      await page.waitForFunction(
        (prev) => document.querySelector('#rlist')?.getAttribute('data-lgen') !== prev,
        oldGen
      );

      await page.waitForFunction(({ repoRoot, linkedWt }) => {
        const list = document.getElementById('rlist');
        const repoWs = document.querySelector(`#rlist .rws[data-ws=${JSON.stringify(repoRoot)}]`);
        const wtRow = document.querySelector(`#rlist .rwt[data-g=${JSON.stringify(linkedWt)}]`);
        if (!list || !repoWs || !wtRow) return false;
        if (repoWs.classList.contains('col')) return false;
        const lr = list.getBoundingClientRect();
        const wr = wtRow.getBoundingClientRect();
        return wr.height > 0 && wr.top >= lr.top - 1 && wr.bottom <= lr.bottom + 1;
      }, { repoRoot: info.repoRoot, linkedWt: info.linkedWt }, { timeout: 5000 });

      // Cross the restore frame and the deferred reveal frame before asserting.
      await page.evaluate(() => new Promise(resolve => {
        requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      }));
      const afterSwap2 = await page.evaluate(({ repoRoot, linkedWt }) => {
        const list = document.getElementById('rlist');
        const repoWs = document.querySelector(`#rlist .rws[data-ws=${JSON.stringify(repoRoot)}]`);
        const wtRow = document.querySelector(`#rlist .rwt[data-g=${JSON.stringify(linkedWt)}]`);
        const toast = document.querySelector('#rail > .rtoast.on');
        const lr = list.getBoundingClientRect();
        const wr = wtRow.getBoundingClientRect();
        return {
          repoCollapsed: repoWs.classList.contains('col'),
          admissionAttr: wtRow.getAttribute('data-admission'),
          isPendingClass: wtRow.classList.contains('d-pend'),
          scrollTop: list.scrollTop,
          inView: wr.height > 0 && wr.top >= lr.top - 1 && wr.bottom <= lr.bottom + 1,
          toastVisible: !!toast,
        };
      }, { repoRoot: info.repoRoot, linkedWt: info.linkedWt });

      assert.equal(afterSwap2.repoCollapsed, false, 'target repo workspace must be expanded');
      assert.equal(afterSwap2.admissionAttr, null, 'admitted worktree must not have data-admission');
      assert.equal(afterSwap2.isPendingClass, false, 'admitted worktree must not be pending');
      assert.ok(afterSwap2.scrollTop > 0, `expected #rlist to scroll down, scrollTop=${afterSwap2.scrollTop}`);
      assert.equal(afterSwap2.inView, true, 'admitted worktree row must be inside #rlist visible box');
      assert.equal(afterSwap2.toastVisible, true, 'rail toast must persist across swap 2');
      console.log('rail folder drop: ' + reducedMotion + ' reveal survives next-frame restoration; WsDesktopCaps.present() passed');
    }

    await context.close();

    assert.equal(errors.length, 0, `unexpected page errors:\n${errors.join('\n')}`);
    assert.equal(asset404s.length, 0, `unexpected /s/ asset 404s:\n${asset404s.join('\n')}`);
    console.log('rail folder drop browser: gates, swap persistence, iframe forwarding + mutual native suppression, narrow drawer, collapsed wide IDE rail, multi-swap worktree reveal, and dark/light screenshots passed');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
