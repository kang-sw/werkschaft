const assert = require("node:assert/strict");
const pwModule = process.argv[3] || process.env.CODE_BLOCK_PLAYWRIGHT_MODULE;
const base = process.argv[2];
if (!base || !pwModule) {
  throw new Error("usage: node code-blocks.browser.cjs <base-url> <playwright-module>");
}
const { chromium } = require(pwModule);

const pause = ms => new Promise(r => setTimeout(r, ms));
const HL_CLASSES = ["k", "kt", "kc", "nf", "nt", "na", "s", "m", "c", "cp"];
const DIFF_CLASSES = ["wb-diff-hunk", "wb-diff-remove", "wb-diff-add"];

(async () => {
  const browser = await chromium.launch({ headless: true, args: ["--no-sandbox"] });
  let context;
  try {
    context = await browser.newContext({
      viewport: { width: 1100, height: 1200 },
      deviceScaleFactor: 1,
      permissions: ["clipboard-read", "clipboard-write"]
    });
  } catch {
    context = await browser.newContext({ viewport: { width: 1100, height: 1200 }, deviceScaleFactor: 1 });
  }
  const page = await context.newPage();
  const pageErrors = [];
  const consoleErrors = [];
  page.on("pageerror", e => pageErrors.push(e.message));
  page.on("console", m => { if (m.type() === "error") consoleErrors.push(m.text()); });

  async function open(route, width, theme) {
    pageErrors.length = 0;
    consoleErrors.length = 0;
    await page.setViewportSize({ width, height: 1200 });
    await page.goto(base + route + "?theme=" + theme);
    const frame = await (await page.$("#frame")).contentFrame();
    await frame.waitForSelector(route === "/regular-md" ? ".doc-body .cb" : ".wsv-view .wsv-code", { state: "attached" });
    await frame.waitForFunction(t => document.documentElement.getAttribute("data-theme") === t, theme);
    await frame.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    const sandbox = await frame.evaluate(() => {
      let lsBlocked = false;
      try { void window.localStorage.getItem("ws.wb.codeWrap"); } catch (e) { lsBlocked = e.name === "SecurityError"; }
      return { origin: window.origin, lsBlocked };
    });
    assert.equal(sandbox.origin, "null", route + " frame must be opaque origin");
    assert.equal(sandbox.lsBlocked, true, route + " opaque frame blocks localStorage");
    return frame;
  }

  async function collectTokenColors(frame, scopeSelector) {
    return frame.evaluate(({ scopeSelector, hl, diff }) => {
      const scope = document.querySelector(scopeSelector);
      const fg = getComputedStyle(scope.querySelector("pre > code")).color;
      const out = { fg };
      for (const k of hl) {
        const el = scope.querySelector(".wb-hl-" + k);
        out[k] = el ? getComputedStyle(el).color : null;
      }
      for (const d of diff) {
        const el = scope.querySelector("." + d);
        out[d] = el ? getComputedStyle(el).color : null;
        out[d + "_bg"] = el ? getComputedStyle(el).backgroundColor : null;
      }
      return out;
    }, { scopeSelector, hl: HL_CLASSES, diff: DIFF_CLASSES });
  }

  function assertColorsContrast(dark, light, label) {
    for (const k of HL_CLASSES) {
      assert.ok(dark[k] && light[k], `${label} missing wb-hl-${k}`);
      assert.notEqual(dark[k], dark.fg, `${label} dark wb-hl-${k} == fg`);
      assert.notEqual(light[k], light.fg, `${label} light wb-hl-${k} == fg`);
      assert.notEqual(dark[k], light[k], `${label} wb-hl-${k} dark == light`);
    }
    for (const d of DIFF_CLASSES) {
      assert.ok(dark[d] && light[d], `${label} missing ${d}`);
      assert.notEqual(dark[d], dark.fg, `${label} dark ${d} == fg`);
      assert.notEqual(light[d], light.fg, `${label} light ${d} == fg`);
      assert.notEqual(dark[d], light[d], `${label} ${d} dark == light`);
      assert.notEqual(dark[d + "_bg"], "rgba(0, 0, 0, 0)", `${label} dark ${d} bg transparent`);
    }
  }

  async function installExecStub(frame, returnValue = true) {
    await frame.evaluate(ret => {
      window.__execStub = { calls: [], ret };
      document.execCommand = function (cmd) {
        const active = document.activeElement;
        const val = active && active.tagName === "TEXTAREA" ? active.value : null;
        window.__execStub.calls.push({ cmd, val });
        return window.__execStub.ret;
      };
    }, returnValue);
  }

  async function checkSelection(frame, selector, idx, expectedSource, label) {
    const loc = frame.locator(selector).nth(idx);
    await loc.scrollIntoViewIfNeeded();
    const rangeText = await frame.evaluate(({ sel, idx }) => {
      const el = document.querySelectorAll(sel)[idx];
      const s = window.getSelection();
      s.removeAllRanges();
      const r = document.createRange();
      r.selectNodeContents(el);
      s.addRange(r);
      const t = s.toString();
      s.removeAllRanges();
      return t;
    }, { sel: selector, idx });
    assert.equal(rangeText.replace(/\n$/, ""), expectedSource.replace(/\n$/, ""), label + " Range selection");

    const box = await loc.boundingBox();
    assert.ok(box && box.width > 20 && box.height > 20, label + " boundingBox");
    await page.mouse.move(box.x + 4, box.y + Math.min(14, box.height / 3));
    await page.mouse.down();
    await page.mouse.move(box.x + Math.min(box.width - 8, 180), box.y + Math.min(box.height - 10, 80), { steps: 8 });
    await page.mouse.up();
    const dragged = await frame.evaluate(() => {
      const s = window.getSelection();
      const t = s ? s.toString() : "";
      if (s) s.removeAllRanges();
      return t;
    });
    const firstNonEmpty = expectedSource.split("\n").find(l => l.trim().length > 0) || "";
    assert.ok(dragged.includes(firstNonEmpty.trim().slice(0, 8)), label + " drag missing code: " + JSON.stringify(dragged));
    assert.ok(!/^\s*1\n/.test(dragged), label + " drag captured gutter number: " + JSON.stringify(dragged));
  }

  function assertWrappedRows(rows, label) {
    const baseH = rows[0].height;
    assert.ok(baseH > 10, label + " baseline row height");
    const blanks = rows.filter(r => r.text === "\n");
    assert.ok(blanks.length >= 1, label + " must retain blank lines");
    for (const br of blanks) {
      assert.ok(br.height >= baseH * 0.75 && br.height <= baseH * 1.35, `${label} blank line ${br.n} height ${br.height} vs ${baseH}`);
      assert.equal(br.beforeContent, '"' + br.n + '"');
      assert.equal(br.beforeUserSelect, "none");
    }
    for (const sr of rows) {
      if (sr.text.trim().length <= 16) {
        assert.ok(sr.height >= baseH * 0.75 && sr.height <= baseH * 1.35, `${label} short line ${sr.n} height ${sr.height} vs ${baseH}`);
      }
    }
    const wrappedIdx = rows.findIndex(r => r.height > baseH * 1.7);
    assert.ok(wrappedIdx >= 0, label + " has visually wrapped line at 300px");
    assert.equal(rows[wrappedIdx].beforeTop, "0px", label + " wrapped number pinned at top");
    assert.equal(rows[wrappedIdx].beforeUserSelect, "none", label + " gutter user-select:none");
    if (wrappedIdx + 1 < rows.length) {
      assert.equal(Number(rows[wrappedIdx + 1].n), Number(rows[wrappedIdx].n) + 1, label + " logical next number");
      assert.ok(rows[wrappedIdx + 1].top >= rows[wrappedIdx].bottom - 1.5, label + " next row below wrapped row");
    }
  }

  async function inspectLines(frame, boxSelector, idx, lineSelector) {
    return frame.evaluate(({ boxSelector, idx, lineSelector }) => {
      const box = document.querySelectorAll(boxSelector)[idx];
      const pre = box.querySelector(":scope > pre");
      const code = pre.querySelector(":scope > code");
      return {
        preWhiteSpace: getComputedStyle(pre).whiteSpace,
        preScrollW: pre.scrollWidth,
        preClientW: pre.clientWidth,
        source: code.textContent,
        rows: Array.from(code.querySelectorAll(":scope > " + lineSelector)).map(r => {
          const b = r.getBoundingClientRect();
          const ps = getComputedStyle(r, "::before");
          return {
            n: r.getAttribute("data-n"),
            text: r.textContent,
            height: b.height,
            top: b.top,
            bottom: b.bottom,
            beforeContent: ps.content,
            beforeTop: ps.top,
            beforeUserSelect: ps.userSelect || ps.webkitUserSelect
          };
        })
      };
    }, { boxSelector, idx, lineSelector });
  }

  // --- Suite A: ws:view (fenced Markdown in v:article + raw pre code) ---
  const wsColors = {};
  for (const theme of ["dark", "light"]) {
    for (const width of [300, 1100]) {
      const f = await open("/ws-view", width, theme);
      const defaults = await f.evaluate(() => Array.from(document.querySelectorAll(".wsv-view .wsv-code")).map(box => [box.classList.contains("wsv-code-wrapped"), box.querySelector(".wsv-code-wrap").getAttribute("aria-pressed")]));
      assert.ok(defaults.length > 0);
      assert.ok(defaults.every(([wrapped, pressed]) => wrapped && pressed === "true"), "opaque frames default to wrapped");
      for (const toggle of await f.locator(".wsv-view .wsv-code .wsv-code-wrap").all()) {
        // Set up the unwrapped geometry checks through the control handler;
        // hidden toolbar pointer hit testing is covered by the clicks below.
        await toggle.evaluate(button => button.click());
        assert.equal(await toggle.getAttribute("aria-pressed"), "false");
      }
      const summary = await f.evaluate(() => {
        const art = document.querySelector(".wsv-art-root").getBoundingClientRect();
        return {
          docScrollW: document.documentElement.scrollWidth,
          innerW: window.innerWidth,
          boxes: Array.from(document.querySelectorAll(".wsv-view .wsv-code")).map((box, idx) => {
            const tools = box.querySelector(".wsv-code-tools");
            const lang = box.querySelector(".wsv-code-language");
            const copy = box.querySelector(".wsv-code-copy");
            const wrap = box.querySelector(".wsv-code-wrap");
            const pre = box.querySelector(":scope > pre");
            const code = pre.querySelector(":scope > code");
            const lines = Array.from(code.querySelectorAll(":scope > .wsv-code-line"));
            const br = box.getBoundingClientRect(), tr = tools.getBoundingClientRect();
            const lr = lang.getBoundingClientRect(), cr = copy.getBoundingClientRect(), wr = wrap.getBoundingClientRect();
            const ls = getComputedStyle(lang);
            return {
              idx, boxRight: br.right, artRight: art.right, toolsRight: tr.right,
              langText: lang.textContent, langTitle: lang.getAttribute("title"), langRight: lr.right,
              langScrollW: lang.scrollWidth, langClientW: lang.clientWidth,
              langWS: ls.whiteSpace, langEllipsis: ls.textOverflow,
              copyLeft: cr.left, copyRight: cr.right, copyW: cr.width, copyH: cr.height,
              wrapLeft: wr.left, wrapRight: wr.right, wrapW: wr.width, wrapH: wr.height,
              preTabIndex: pre.getAttribute("tabindex"), preScrollW: pre.scrollWidth, preClientW: pre.clientWidth,
              lineCount: lines.length, dataNs: lines.map(el => el.getAttribute("data-n")),
              source: code.textContent
            };
          })
        };
      });

      assert.equal(summary.boxes.length, 10, `ws:view ${theme}@${width} expected 10 blocks`);
      assert.deepEqual(
        summary.boxes.map(b => b.langText),
        ["go", "xml", "c", "diff", "sh", "", "very-long-custom-language-badge-truncation-check", "ts", "", ""]
      );
      for (const b of summary.boxes) {
        assert.equal(b.langTitle, b.langText);
        assert.equal(b.preTabIndex, "0");
        assert.ok(b.boxRight <= b.artRight + 1.5 && b.toolsRight <= b.boxRight + 1.5, `ws:view block ${b.idx} containment`);
        assert.ok(b.langRight <= b.copyLeft + 1 && b.copyRight <= b.wrapLeft + 1 && b.wrapRight <= b.toolsRight + 1.5, `ws:view block ${b.idx} toolbar layout`);
        assert.ok(b.copyW >= 26 && b.copyH >= 26 && b.wrapW >= 26 && b.wrapH >= 26);
        assert.equal(b.langWS, "nowrap");
        assert.equal(b.langEllipsis, "ellipsis");
      }
      for (const singleIdx of [4, 9]) {
        assert.equal(summary.boxes[singleIdx].lineCount, 1);
        assert.deepEqual(summary.boxes[singleIdx].dataNs, [null]);
      }
      const singleHeights = await f.evaluate(() => {
        const boxes = document.querySelectorAll(".wsv-view .wsv-code");
        const base = boxes[0].querySelector(".wsv-code-line").getBoundingClientRect().height;
        return [4, 9].map(i => ({ i, base, h: boxes[i].querySelector(".wsv-code-line").getBoundingClientRect().height }));
      });
      for (const sh of singleHeights) {
        assert.ok(sh.h > 10 && sh.h <= sh.base * 1.35, `ws:view single-line ${sh.i} height ${sh.h} vs ${sh.base}`);
      }
      if (width === 1100) wsColors[theme] = await collectTokenColors(f, ".wsv-view");

      if (width === 300) {
        assert.ok(summary.docScrollW <= summary.innerW + 1, "ws:view horizontal containment at 300px");
        assert.ok(summary.boxes[6].langScrollW > summary.boxes[6].langClientW, "long language badge truncates at 300px");
        assert.ok(summary.boxes[0].preScrollW > summary.boxes[0].preClientW, "ws:view Go block scrolls horizontally at 300px");

        const scrollShift = await f.evaluate(() => {
          const box = document.querySelectorAll(".wsv-view .wsv-code")[0];
          const tools = box.querySelector(".wsv-code-tools"), pre = box.querySelector(":scope > pre");
          const before = tools.getBoundingClientRect().left;
          pre.scrollLeft = 90;
          const after = tools.getBoundingClientRect().left, scrolled = pre.scrollLeft;
          pre.scrollLeft = 0;
          return { before, after, scrolled };
        });
        assert.ok(scrollShift.scrolled > 0 && scrollShift.after === scrollShift.before);

        // Wrap ON/OFF token DOM identity + logical line numbering on Go (0) and raw TS (7)
        for (const targetIdx of [0, 7]) {
          const orig = await f.evaluate(idx => {
            const code = document.querySelectorAll(".wsv-view .wsv-code")[idx].querySelector("pre > code");
            const tokens = Array.from(code.querySelectorAll('[class*="wb-hl-"]'));
            window.__savedTokens = window.__savedTokens || {};
            window.__savedTokens[idx] = tokens;
            return { source: code.textContent, snap: tokens.map(t => ({ cls: t.className, text: t.textContent })) };
          }, targetIdx);
          const wrapBtn = f.locator(".wsv-view .wsv-code").nth(targetIdx).locator(".wsv-code-wrap");
          await wrapBtn.click();
          const info = await inspectLines(f, ".wsv-view .wsv-code", targetIdx, ".wsv-code-line");
          assert.equal(info.preWhiteSpace, "pre-wrap");
          assert.ok(info.preScrollW <= info.preClientW + 1);
          assert.equal(info.source, orig.source);
          assertWrappedRows(info.rows, `ws:view ${theme} block ${targetIdx}`);
          const sameOn = await f.evaluate(({ idx, snap }) => {
            const box = document.querySelectorAll(".wsv-view .wsv-code")[idx];
            const cur = Array.from(box.querySelectorAll('code [class*="wb-hl-"]'));
            const saved = window.__savedTokens[idx];
            return box.classList.contains("wsv-code-wrapped") &&
              box.querySelector(".wsv-code-wrap").getAttribute("aria-pressed") === "true" &&
              cur.length === saved.length && cur.every((n, i) => n === saved[i] && n.className === snap[i].cls);
          }, { idx: targetIdx, snap: orig.snap });
          assert.equal(sameOn, true, `ws:view block ${targetIdx} preserves token DOM identity on Wrap ON`);

          await wrapBtn.click();
          const sameOff = await f.evaluate(idx => {
            const box = document.querySelectorAll(".wsv-view .wsv-code")[idx];
            const cur = Array.from(box.querySelectorAll('code [class*="wb-hl-"]'));
            const saved = window.__savedTokens[idx];
            return !box.classList.contains("wsv-code-wrapped") &&
              box.querySelector(".wsv-code-wrap").getAttribute("aria-pressed") === "false" &&
              cur.length === saved.length && cur.every((n, i) => n === saved[i]);
          }, targetIdx);
          assert.equal(sameOff, true, `ws:view block ${targetIdx} preserves token DOM identity on Wrap OFF`);
        }

        // Raw TS nested multiline comment+string split across 4 logical lines
        const rawTsLines = await f.evaluate(() => Array.from(document.querySelectorAll(".wsv-view .wsv-code")[7].querySelectorAll(".wsv-code-line")).map(r => ({
          n: r.getAttribute("data-n"), c: r.querySelectorAll(".wb-hl-c").length, s: r.querySelectorAll(".wb-hl-s").length
        })));
        assert.deepEqual(rawTsLines, [{ n: "1", c: 1, s: 0 }, { n: "2", c: 1, s: 0 }, { n: "3", c: 1, s: 1 }, { n: "4", c: 1, s: 2 }]);

        // Diff Wrap ON/OFF preservation
        const diffBox = f.locator(".wsv-view .wsv-code").nth(3);
        await diffBox.locator(".wsv-code-wrap").click();
        const diffWrapped = await f.evaluate(() => {
          const c = document.querySelectorAll(".wsv-view .wsv-code")[3].querySelector("code");
          const rows = Array.from(c.querySelectorAll(".wsv-code-line"));
          return {
            n: rows.map(r => r.getAttribute("data-n")),
            cls: [!!rows[0].querySelector(".wb-diff-hunk"), !!rows[1].querySelector(".wb-diff-remove"), !!rows[2].querySelector(".wb-diff-add")],
            counts: {
              hunk: c.querySelectorAll(".wb-diff-hunk").length,
              del: c.querySelectorAll(".wb-diff-remove").length,
              add: c.querySelectorAll(".wb-diff-add").length,
              emptyTokens: c.querySelectorAll(".wsv-code-line span:empty").length
            },
            src: c.textContent
          };
        });
        assert.deepEqual(diffWrapped.n, ["1", "2", "3"]);
        assert.deepEqual(diffWrapped.cls, [true, true, true]);
        assert.deepEqual(diffWrapped.counts, { hunk: 1, del: 1, add: 1, emptyTokens: 0 });
        assert.equal(diffWrapped.src, summary.boxes[3].source);
        await diffBox.locator(".wsv-code-wrap").click();

        // Nonselectable gutters (Wrap OFF and ON)
        await checkSelection(f, ".wsv-view .wsv-code > pre", 0, summary.boxes[0].source, `ws:view ${theme}@300 off`);
        await f.locator(".wsv-view .wsv-code").nth(0).locator(".wsv-code-wrap").click();
        await checkSelection(f, ".wsv-view .wsv-code > pre", 0, summary.boxes[0].source, `ws:view ${theme}@300 on`);
        await f.locator(".wsv-view .wsv-code").nth(0).locator(".wsv-code-wrap").click();

        // Actual sandbox copy attempt + execCommand stub checks
        await f.locator(".wsv-view .wsv-code").nth(5).locator(".wsv-code-copy").click();
        const realBtn = await f.evaluate(() => {
          const b = document.querySelectorAll(".wsv-view .wsv-code")[5].querySelector(".wsv-code-copy");
          return { text: b.textContent, leftTa: document.body.querySelectorAll("textarea").length };
        });
        assert.equal(realBtn.leftTa, 0);
        let realClipboard = null;
        if (realBtn.text === "Copied") {
          realClipboard = await page.evaluate(async () => { try { return await navigator.clipboard.readText(); } catch { return null; } });
          if (realClipboard !== null) assert.equal(realClipboard, summary.boxes[5].source);
        }
        console.log("WSV_SANDBOX_COPY", theme, width, JSON.stringify({ text: realBtn.text, clipboardLen: realClipboard ? realClipboard.length : null }));

        await installExecStub(f, true);
        await f.locator(".wsv-view .wsv-code").nth(0).locator(".wsv-code-copy").click();
        await f.locator(".wsv-view .wsv-code").nth(7).locator(".wsv-code-wrap").click();
        await f.locator(".wsv-view .wsv-code").nth(7).locator(".wsv-code-copy").click();
        const copyOk = await f.evaluate(() => ({
          calls: window.__execStub.calls,
          text: document.querySelectorAll(".wsv-view .wsv-code")[0].querySelector(".wsv-code-copy").textContent,
          aria: document.querySelectorAll(".wsv-view .wsv-code")[0].querySelector(".wsv-code-copy").getAttribute("aria-label"),
          leftTa: document.body.querySelectorAll("textarea").length
        }));
        assert.equal(copyOk.calls.length, 2);
        assert.equal(copyOk.calls[0].val, summary.boxes[0].source);
        assert.equal(copyOk.calls[1].val, summary.boxes[7].source);
        assert.equal(copyOk.text, "Copied");
        assert.equal(copyOk.aria, "Copied");
        assert.equal(copyOk.leftTa, 0);

        await pause(1650);
        const reverted = await f.evaluate(() => {
          const b = document.querySelectorAll(".wsv-view .wsv-code")[0].querySelector(".wsv-code-copy");
          return { hasSvg: !!b.querySelector("svg"), aria: b.getAttribute("aria-label") };
        });
        assert.deepEqual(reverted, { hasSvg: true, aria: "Copy" });

        await installExecStub(f, false);
        await f.locator(".wsv-view .wsv-code").nth(1).locator(".wsv-code-copy").click();
        const failed = await f.evaluate(() => {
          const b = document.querySelectorAll(".wsv-view .wsv-code")[1].querySelector(".wsv-code-copy");
          return { hasSvg: !!b.querySelector("svg"), text: b.textContent.trim(), aria: b.getAttribute("aria-label") };
        });
        assert.deepEqual(failed, { hasSvg: true, text: "", aria: "Copy" });
      }
      assert.deepEqual(pageErrors, [], `ws:view ${theme}@${width} pageErrors`);
      assert.deepEqual(consoleErrors, [], `ws:view ${theme}@${width} consoleErrors`);
    }
  }
  assertColorsContrast(wsColors.dark, wsColors.light, "ws:view");

  // Dynamic theme switch + remount/idempotency in ws:view
  {
    const f = await open("/ws-view", 640, "dark");
    const darkK = await f.evaluate(() => getComputedStyle(document.querySelector(".wsv-view .wb-hl-k")).color);
    await page.evaluate(() => switchTheme("light"));
    await f.waitForFunction(() => document.documentElement.getAttribute("data-theme") === "light");
    const lightK = await f.evaluate(() => getComputedStyle(document.querySelector(".wsv-view .wb-hl-k")).color);
    assert.notEqual(darkK, lightK);

    await installExecStub(f, true);
    const remount = await f.evaluate(() => {
      const host = document.createElement("div");
      document.querySelector(".doc-body").appendChild(host);
      const first = window.WsView.mount('<ws:view><v:article><pre><code class="language-go">x := 1\n\ny := 2\n</code></pre></v:article></ws:view>', host);
      host.querySelector(".wsv-code-copy").click();
      const firstCounts = {
        boxes: host.querySelectorAll(".wsv-code").length,
        buttons: host.querySelectorAll("button").length,
        lines: host.querySelectorAll(".wsv-code-line[data-n]").length,
        badge: host.querySelector(".wsv-code-language").textContent,
        copied: host.querySelector(".wsv-code-copy").textContent
      };
      first.destroy();
      const second = window.WsView.mount('<ws:view><pre><code>remounted\n</code></pre></ws:view>', host);
      const secondCounts = {
        boxes: host.querySelectorAll(".wsv-code").length,
        buttons: host.querySelectorAll("button").length,
        numbered: host.querySelectorAll(".wsv-code-line[data-n]").length,
        total: host.querySelectorAll(".wsv-code-line").length,
        source: host.querySelector("code").textContent
      };
      return { firstCounts, secondCounts, ok: !!second };
    });
    assert.deepEqual(remount.firstCounts, { boxes: 1, buttons: 2, lines: 3, badge: "go", copied: "Copied" });
    assert.deepEqual(remount.secondCounts, { boxes: 1, buttons: 2, numbered: 0, total: 1, source: "remounted\n" });
    await pause(1650);
    assert.deepEqual(pageErrors, []);
  }

  // --- Suite B: Regular Markdown (.cb, .cb-copy, .cb-wrapbtn, .ln, .cl[data-n]) ---
  const regColors = {};
  for (const theme of ["dark", "light"]) {
    for (const width of [300, 1100]) {
      const f = await open("/regular-md", width, theme);
      const defaults = await f.evaluate(() => Array.from(document.querySelectorAll(".doc-body .cb")).map(box => [box.classList.contains("cb-wrap"), box.querySelector(".cb-wrapbtn").getAttribute("aria-pressed")]));
      assert.ok(defaults.length > 0);
      assert.ok(defaults.every(([wrapped, pressed]) => wrapped && pressed === "true"), "opaque frames default to wrapped");
      for (const toggle of await f.locator(".doc-body .cb .cb-wrapbtn").all()) {
        // Set up the unwrapped geometry checks through the control handler;
        // hidden toolbar pointer hit testing is covered by the clicks below.
        await toggle.evaluate(button => button.click());
        assert.equal(await toggle.getAttribute("aria-pressed"), "false");
      }
      const summary = await f.evaluate(() => {
        const body = document.querySelector(".doc-body").getBoundingClientRect();
        return {
          docScrollW: document.documentElement.scrollWidth,
          innerW: window.innerWidth,
          boxes: Array.from(document.querySelectorAll(".doc-body .cb")).map((cb, idx) => {
            const pre = cb.querySelector(":scope > pre"), code = pre.querySelector(":scope > code");
            const ln = pre.querySelector(":scope > span.ln");
            const copy = cb.querySelector(":scope > .cb-copy"), wrap = cb.querySelector(":scope > .cb-wrapbtn");
            const br = cb.getBoundingClientRect(), cr = copy.getBoundingClientRect(), wr = wrap.getBoundingClientRect();
            return {
              idx, hasLnClass: cb.classList.contains("cb-ln"), hasLn: !!ln,
              lnAriaHidden: ln ? ln.getAttribute("aria-hidden") : null,
              lnUserSelect: ln ? (getComputedStyle(ln).userSelect || getComputedStyle(ln).webkitUserSelect) : null,
              boxRight: br.right, bodyRight: body.right, copyRight: cr.right, wrapLeft: wr.left, wrapRight: wr.right,
              preScrollW: pre.scrollWidth, preClientW: pre.clientWidth, source: code.textContent
            };
          })
        };
      });

      assert.equal(summary.boxes.length, 7);
      for (const b of summary.boxes) {
        assert.ok(b.boxRight <= b.bodyRight + 1.5 && b.copyRight <= b.wrapLeft + 1 && b.wrapRight <= b.boxRight + 1.5);
      }
      assert.equal(summary.boxes[4].hasLnClass, false);
      assert.equal(summary.boxes[4].hasLn, false);
      assert.equal(summary.boxes[0].hasLnClass, true);
      assert.equal(summary.boxes[0].lnAriaHidden, "true");
      assert.equal(summary.boxes[0].lnUserSelect, "none");

      if (width === 1100) regColors[theme] = await collectTokenColors(f, ".doc-body");

      if (width === 300) {
        assert.ok(summary.docScrollW <= summary.innerW + 1, "regular-md horizontal containment at 300px");
        assert.ok(summary.boxes[0].preScrollW > summary.boxes[0].preClientW);

        const sticky = await f.evaluate(() => {
          const cb = document.querySelectorAll(".doc-body .cb")[0], pre = cb.querySelector(":scope > pre");
          const ln = pre.querySelector(":scope > .ln"), copy = cb.querySelector(":scope > .cb-copy");
          const copyBefore = copy.getBoundingClientRect().left;
          pre.scrollLeft = 90;
          const res = { scrolled: pre.scrollLeft, lnLeft: ln.getBoundingClientRect().left, preLeft: pre.getBoundingClientRect().left, copyBefore, copyAfter: copy.getBoundingClientRect().left };
          pre.scrollLeft = 0;
          return res;
        });
        assert.ok(sticky.scrolled > 0 && sticky.lnLeft >= sticky.preLeft - 1 && sticky.copyAfter === sticky.copyBefore);

        const firstCb = f.locator(".doc-body .cb").nth(0);
        await firstCb.hover();
        await f.waitForFunction(() => getComputedStyle(document.querySelectorAll(".doc-body .cb")[0].querySelector(".cb-copy")).opacity === "1");

        const tokensBefore = await f.evaluate(() => Array.from(document.querySelectorAll(".doc-body .cb")[0].querySelectorAll('code [class*="wb-hl-"]')).map(el => ({ cls: el.className, text: el.textContent })));
        await firstCb.locator(".cb-wrapbtn").click({ force: true });
        const wrappedReg = await inspectLines(f, ".doc-body .cb", 0, "span.cl");
        const lnDisp = await f.evaluate(() => getComputedStyle(document.querySelectorAll(".doc-body .cb")[0].querySelector(".ln")).display);
        assert.equal(lnDisp, "none");
        assert.equal(wrappedReg.preWhiteSpace, "pre-wrap");
        assert.ok(wrappedReg.preScrollW <= wrappedReg.preClientW + 1);
        assert.equal(wrappedReg.source, summary.boxes[0].source);
        assertWrappedRows(wrappedReg.rows, `regular-md ${theme}`);

        await firstCb.locator(".cb-wrapbtn").click({ force: true });
        const restored = await f.evaluate(() => {
          const cb = document.querySelectorAll(".doc-body .cb")[0], code = cb.querySelector("code");
          return {
            wrap: cb.classList.contains("cb-wrap"),
            clCount: code.querySelectorAll("span.cl").length,
            source: code.textContent,
            tokens: Array.from(code.querySelectorAll('[class*="wb-hl-"]')).map(el => ({ cls: el.className, text: el.textContent }))
          };
        });
        assert.equal(restored.wrap, false);
        assert.equal(restored.clCount, 0);
        assert.equal(restored.source, summary.boxes[0].source);
        assert.deepEqual(restored.tokens, tokensBefore);

        // Regular diff block Wrap ON/OFF preservation + computed diff colors without ws-view.css
        const diffCb = f.locator(".doc-body .cb").nth(3);
        await diffCb.locator(".cb-wrapbtn").click({ force: true });
        const diffDuring = await f.evaluate(() => {
          const c = document.querySelectorAll(".doc-body .cb")[3].querySelector("code");
          const rows = Array.from(c.querySelectorAll("span.cl"));
          const add = rows[2].querySelector(".wb-diff-add");
          const del = rows[1].querySelector(".wb-diff-remove");
          const fg = getComputedStyle(c).color;
          const addS = add ? getComputedStyle(add) : null;
          const delS = del ? getComputedStyle(del) : null;
          return {
            src: c.textContent,
            n: rows.map(r => r.getAttribute("data-n")),
            counts: {
              hunk: c.querySelectorAll(".wb-diff-hunk").length,
              del: c.querySelectorAll(".wb-diff-remove").length,
              add: c.querySelectorAll(".wb-diff-add").length,
              emptyTokens: c.querySelectorAll("span.cl span:empty").length
            },
            cls: [
              rows[0].querySelector(".wb-diff-hunk")?.textContent.trim().length > 0,
              del?.textContent.trim().length > 0,
              add?.textContent.trim().length > 0
            ],
            fg,
            addColor: addS ? addS.color : null,
            addBg: addS ? addS.backgroundColor : null,
            delColor: delS ? delS.color : null,
            delBg: delS ? delS.backgroundColor : null
          };
        });
        assert.equal(diffDuring.src, summary.boxes[3].source);
        assert.deepEqual(diffDuring.n, ["1", "2", "3"]);
        assert.deepEqual(diffDuring.counts, { hunk: 1, del: 1, add: 1, emptyTokens: 0 });
        assert.deepEqual(diffDuring.cls, [true, true, true]);
        assert.notEqual(diffDuring.addColor, diffDuring.fg, `regular-md ${theme} wrapped .wb-diff-add color == fg`);
        assert.notEqual(diffDuring.delColor, diffDuring.fg, `regular-md ${theme} wrapped .wb-diff-remove color == fg`);
        assert.notEqual(diffDuring.addColor, diffDuring.delColor, `regular-md ${theme} wrapped add == remove color`);
        assert.notEqual(diffDuring.addBg, "rgba(0, 0, 0, 0)", `regular-md ${theme} wrapped add bg transparent`);
        assert.notEqual(diffDuring.delBg, "rgba(0, 0, 0, 0)", `regular-md ${theme} wrapped del bg transparent`);
        await diffCb.locator(".cb-wrapbtn").click({ force: true });
        const diffAfter = await f.evaluate(() => {
          const c = document.querySelectorAll(".doc-body .cb")[3].querySelector("code");
          return { cl: c.querySelectorAll("span.cl").length, hunk: c.querySelectorAll(".wb-diff-hunk").length, del: c.querySelectorAll(".wb-diff-remove").length, add: c.querySelectorAll(".wb-diff-add").length };
        });
        assert.deepEqual(diffAfter, { cl: 0, hunk: 1, del: 1, add: 1 });

        await checkSelection(f, ".doc-body .cb > pre", 0, summary.boxes[0].source, `regular-md ${theme}@300 off`);
        await firstCb.locator(".cb-wrapbtn").click({ force: true });
        await checkSelection(f, ".doc-body .cb > pre", 0, summary.boxes[0].source, `regular-md ${theme}@300 on`);

        await f.locator(".doc-body .cb").nth(5).locator(".cb-copy").click({ force: true });
        await installExecStub(f, true);
        await firstCb.locator(".cb-copy").click({ force: true });
        await firstCb.locator(".cb-wrapbtn").click({ force: true });
        await firstCb.locator(".cb-copy").click({ force: true });
        const regCopy = await f.evaluate(() => ({
          calls: window.__execStub.calls,
          cls: document.querySelectorAll(".doc-body .cb")[0].querySelector(".cb-copy").className,
          text: document.querySelectorAll(".doc-body .cb")[0].querySelector(".cb-copy").textContent
        }));
        assert.equal(regCopy.calls.length, 2);
        assert.equal(regCopy.calls[0].val, summary.boxes[0].source);
        assert.equal(regCopy.calls[1].val, summary.boxes[0].source);
        assert.equal(regCopy.cls, "cb-copy done");
        assert.equal(regCopy.text, "Copied");
        await pause(1650);
        const regRev = await f.evaluate(() => {
          const b = document.querySelectorAll(".doc-body .cb")[0].querySelector(".cb-copy");
          return { cls: b.className, hasSvg: !!b.querySelector("svg") };
        });
        assert.deepEqual(regRev, { cls: "cb-copy", hasSvg: true });

        await installExecStub(f, false);
        await f.locator(".doc-body .cb").nth(1).locator(".cb-copy").click({ force: true });
        const regFail = await f.evaluate(() => ({
          cls: document.querySelectorAll(".doc-body .cb")[1].querySelector(".cb-copy").className,
          hasSvg: !!document.querySelectorAll(".doc-body .cb")[1].querySelector(".cb-copy svg")
        }));
        assert.deepEqual(regFail, { cls: "cb-copy", hasSvg: true });

        const idem = await f.evaluate(() => {
          window.wbCodeBlocks(document);
          return {
            cbs: document.querySelectorAll(".doc-body .cb").length,
            copies: document.querySelectorAll(".doc-body .cb-copy").length,
            wraps: document.querySelectorAll(".doc-body .cb-wrapbtn").length
          };
        });
        assert.deepEqual(idem, { cbs: 7, copies: 7, wraps: 7 });
      }
      assert.deepEqual(pageErrors, [], `regular-md ${theme}@${width} pageErrors`);
      assert.deepEqual(consoleErrors, [], `regular-md ${theme}@${width} consoleErrors`);
    }
  }
  assertColorsContrast(regColors.dark, regColors.light, "regular-md");

  // --- Suite C: Mixed panel (regular Markdown + ws:view in same opaque-origin doc-frame) ---
  {
    const f = await open("/mixed", 640, "dark");
    const counts = await f.evaluate(() => {
      window.wbCodeBlocks(document);
      return {
        cb: document.querySelectorAll(".doc-body > .cb").length,
        wsv: document.querySelectorAll(".doc-body .wsv-view .wsv-code").length,
        nestedCbInWsv: document.querySelectorAll(".wsv-view .cb").length
      };
    });
    assert.deepEqual(counts, { cb: 1, wsv: 1, nestedCbInWsv: 0 });
    await installExecStub(f, true);
    await f.locator(".doc-body > .cb .cb-copy").click({ force: true });
    await f.locator(".wsv-view .wsv-code-copy").click();
    const calls = await f.evaluate(() => window.__execStub.calls);
    assert.equal(calls.length, 2);
    assert.equal(calls[0].val, calls[1].val);
    assert.deepEqual(pageErrors, []);
    assert.deepEqual(consoleErrors, []);
  }

  // Live bindings inside raw code keep their original nodes through wrapping.
  for (const theme of ["dark", "light"]) {
    const f = await open("/ws-view", 300, theme);
    await f.evaluate(async () => {
      const target = document.createElement("div");
      target.id = "interactive-code-test";
      document.querySelector(".doc-body").appendChild(target);
      const view = window.WsView.mount('<ws:view state="open=false"><pre><code class="language-js"><span ws-toggle="open=true">Toggle</span>\n<span active-when="open == true">Status</span>\n</code></pre><v:when expr="open == true"><p>shown</p></v:when></ws:view>', target);
      await view.ready;
      const code = target.querySelector("code");
      window.__boundCode = { view, code, original: [...code.childNodes] };
    });
    const action = f.locator("#interactive-code-test [data-ws-toggle]");
    const wrap = f.locator("#interactive-code-test .wsv-code-wrap");
    async function check(open) {
      const got = await f.evaluate(() => {
        const { code, original } = window.__boundCode;
        const target = document.querySelector("#interactive-code-test");
        return {
          shown: !target.querySelector(".wsv-when").hidden,
          pressed: code.querySelector("[data-ws-toggle]").getAttribute("aria-pressed"),
          status: code.querySelectorAll("span")[1].getAttribute("data-ws-active"),
          retained: original.every((node, i) => node.isConnected && code.childNodes[i] === node),
          rows: code.querySelectorAll(".wsv-code-line").length
        };
      });
      assert.deepEqual(got, { shown: open, pressed: String(open), status: String(open), retained: true, rows: 0 });
    }
    await check(false);
    assert.equal(await wrap.getAttribute("aria-pressed"), "true");
    for (const wrapped of [null, "false", "true"]) {
      if (wrapped !== null) {
        await wrap.click();
        assert.equal(await wrap.getAttribute("aria-pressed"), wrapped);
      }
      await action.click(); await check(true);
      await action.press("Enter"); await check(false);
      await action.press("Space"); await check(true);
      await action.click(); await check(false);
    }
    await installExecStub(f, true);
    await f.locator("#interactive-code-test .wsv-code-copy").click();
    assert.equal(await f.evaluate(() => window.__execStub.calls.at(-1).val), "Toggle\nStatus\n");
    await f.evaluate(() => window.__boundCode.view.destroy());
    assert.deepEqual(pageErrors, []);
    assert.deepEqual(consoleErrors, []);
  }

  console.log("CODE_BLOCKS_BROWSER_OK");
  await browser.close();
})().catch(err => {
  console.error(err);
  process.exit(1);
});
