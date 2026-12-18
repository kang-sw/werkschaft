"use strict";

// Run by TestReplySplitBrowser against a disposable dashboard daemon.
const { hold } = require("./hold-gestures.cjs");
const assert = require("node:assert/strict");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [session, control] = process.argv.slice(2);
const segments = "#r-convlive .clive > [data-live-seg]";
const batch = "#r-entries .centries > .reply-batch[data-entry]";
const messages = ":scope > .msg.fromlead";

async function advance(step) {
  const result = await fetch(control + "/" + step, { method: "POST" });
  assert.equal(result.status, 204, await result.text());
}

async function copyBlocks(frame, holder, key) {
  const bubbles = holder.locator(messages);
  for (const [i, text] of ["**First**", "_Second bubble_"].entries()) {
    const msg = bubbles.nth(i);
    await msg.locator(":scope > .bub").hover();
    const [request] = await Promise.all([
      frame.page().waitForRequest(r => new URL(r.url()).pathname === new URL(session).pathname + "/entry"),
      msg.locator('[data-act="copy"]').click(),
    ]);
    assert.equal(new URL(request.url()).searchParams.get("key"), key);
    await frame.waitForFunction(expected => window.replySplitClipboard === expected, text);
    await frame.evaluate(() => { window.replySplitClipboard = ""; });
  }
}

async function layout(holder) {
  return holder.evaluate(node => {
    const bubbles = [...node.querySelectorAll(":scope > .msg.fromlead")];
    const [head, tail] = bubbles.map(msg => msg.querySelector(":scope > .bub"));
    const batch = node.getBoundingClientRect();
    return {
      display: getComputedStyle(node).display,
      gap: tail.getBoundingClientRect().top - head.getBoundingClientRect().bottom,
      outerGap: parseFloat(getComputedStyle(node.parentElement).rowGap) +
        parseFloat(getComputedStyle(node).marginBlockStart) + parseFloat(getComputedStyle(node).marginBlockEnd),
      radii: [head, tail].map(b => parseFloat(getComputedStyle(b).borderTopLeftRadius)),
      contain: [head, tail].map(b => getComputedStyle(b).contain),
      widths: bubbles.map(msg => msg.getBoundingClientRect().width / batch.width),
      left: bubbles.map(msg => msg.getBoundingClientRect().left - batch.left),
      headers: bubbles.map(msg => !!msg.querySelector(":scope > .mh")),
      actions: bubbles.map(msg => {
        const pill = msg.querySelector(":scope > .d-acts");
        return !!pill && pill.offsetParent === msg;
      }),
    };
  });
}

async function readTick(frame) {
  return frame.evaluate(selector => {
    const probe = window.replySplitProbe;
    const nodes = [...document.querySelectorAll(selector)];
    const [head, tail] = nodes;
    const kept = head === probe.head && head.parentElement === probe.clive &&
      head.querySelector(".bub") === probe.body && head.querySelector("strong") === probe.ink &&
      head.querySelector(".mh") === probe.header;
    const counts = { added: 0, removed: 0 };
    for (const change of probe.records.splice(0)) {
      for (const [kind, list] of [["added", change.addedNodes], ["removed", change.removedNodes]]) {
        for (const node of list) {
          if (node.nodeType === 1 && node.matches("[data-live-seg], .bub, .caret, .sentdata")) counts[kind]++;
        }
      }
    }
    const carets = [...probe.clive.querySelectorAll(".caret")];
    return { kept, tailKept: tail === probe.tail, counts, caret: carets.map(c => c.closest("[data-live-seg]").dataset.liveSeg) };
  }, segments);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 960, height: 740 } });
    await context.addInitScript(() => {
      Object.defineProperty(navigator, "clipboard", { value: {
        async write(items) {
          window.replySplitClipboard = await (await items[0].getType("text/plain")).text();
        },
        async writeText(text) { window.replySplitClipboard = text; },
      } });
    });
    const page = await context.newPage();
    require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(page);
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    await page.route(/\/agents\/splitfixture(?:\?.*)?$/, async route => {
      if (route.request().method() !== "GET") return route.continue();
      await route.fulfill({ json: {
        id: "splitfixture", lead: true, is_child: false, backend: "claude", model: "claude-opus-4-7", effort: "high",
        permission_mode: "auto", active_mode: "auto", permission_level: "workdir-write",
        permission_source: "explicit", permission_enforcement: "partial", can_control: true,
        status: "idle", process: true, safe_stop: true, whiteboard_only: false, whiteboard_only_rev: 1,
      } });
    });
    await page.route("**/reply-split-fixture", route => route.fulfill({
      contentType: "text/html",
      body: '<!doctype html><body style="margin:0"><iframe id="chat" width="960" height="730" style="border:0" src="' + session + '?frame=1"></iframe>',
    }));
    const socket = page.waitForEvent("websocket", ws => new URL(ws.url()).pathname === new URL(session).pathname + "/events");
    await page.goto(new URL("/reply-split-fixture", session).href);
    await socket;
    const frame = await (await page.locator("#chat").elementHandle()).contentFrame();
    await frame.waitForFunction(() => document.readyState === 'complete' && !!window.WsSessionControls && !!window.WsHoldConfirm);
    await frame.locator(segments + ' > .bub > .caret').waitFor();
    await frame.evaluate(selector => {
      const head = document.querySelector(selector), clive = head.parentElement;
      const probe = { clive, head, body: head.querySelector(".bub"), ink: head.querySelector("strong"), header: head.querySelector(".mh"), records: [] };
      new MutationObserver(records => probe.records.push(...records)).observe(clive.parentElement, { childList: true, subtree: true });
      window.replySplitProbe = probe;
    }, segments);

    await advance("split");
    await frame.locator(segments + '[data-live-seg="1"] .caret').waitFor();
    assert.deepEqual(await readTick(frame), { kept: true, tailKept: false, counts: { added: 1, removed: 1 }, caret: ["1"] });
    await frame.evaluate(selector => { window.replySplitProbe.tail = document.querySelector(selector + '[data-live-seg="1"]'); }, segments);

    await advance("grow");
    await frame.locator(segments + '[data-live-seg="1"] em').filter({ hasText: "Second bubble" }).waitFor();
    assert.deepEqual(await readTick(frame), { kept: true, tailKept: true, counts: { added: 1, removed: 1 }, caret: ["1"] });
    const live = (await frame.locator(segments + " > .bub").allTextContents()).map(s => s.trim());
    assert.deepEqual(live, ["First", "Second bubble"]);

    await advance("finish");
    const replay = frame.locator(batch);
    await replay.waitFor();
    await frame.locator(segments).first().waitFor({ state: "detached" });
    const key = await replay.getAttribute("data-entry");
    assert.ok(key);
    assert.equal(await frame.locator('#r-entries [data-entry="' + key + '"]').count(), 1);
    assert.deepEqual((await replay.locator(".bub").allTextContents()).map(s => s.trim()), live);
    const full = await layout(replay);
    assert.equal(full.display, "flex");
    assert.equal(full.gap, 4);
    assert.ok(full.gap < full.outerGap, JSON.stringify(full));
    assert.deepEqual(full.radii, [12, 12]);
    assert.deepEqual(full.contain, ["paint", "paint"]);
    assert.deepEqual(full.headers, [true, false]);
    assert.deepEqual(full.actions, [true, true]);
    await copyBlocks(frame, replay, key);

    const trigger = frame.locator('#session-controls-trigger');
    await trigger.waitFor({ state: 'visible' });
    await trigger.click();
    const toggleSel = '#session-controls-popover [data-control="whiteboardOnly"]';
    const toggle = frame.locator(toggleSel);
    await toggle.waitFor({ state: 'visible' });
    await hold(frame, toggleSel, {
      key: "Enter",
      ready: async () => assert.equal(await toggle.getAttribute("aria-checked"), "false"),
    });
    await frame.waitForFunction(sel => document.querySelector(sel)?.getAttribute('aria-checked') === 'true', toggleSel);
    assert.equal(await replay.isVisible(), true, "prompt posture preserves the original reply");
    assert.equal(await frame.locator('[data-wb-clone-entry]').count(), 0);
    assert.equal(await frame.locator('#r-entries [data-entry="' + key + '"]').count(), 1);
    await trigger.click();
    await frame.waitForFunction(() => !document.querySelector('#session-controls-popover'));
    await copyBlocks(frame, replay, key);
    await trigger.click();
    await toggle.waitFor({ state: "visible" });
    await toggle.hover();
    await page.mouse.down();
    await frame.waitForSelector(toggleSel + '[data-hold-state="holding"]');
    const bar = await toggle.evaluate(el => {
      const before = getComputedStyle(el, "::before");
      return { animation: before.animationName, duration: before.animationDuration };
    });
    assert.equal(bar.animation, "d-hold-bar");
    assert.equal(bar.duration, "1.5s");
    await frame.waitForSelector(toggleSel + '[data-hold-state="ready"]');
    await page.mouse.up();
    await frame.waitForFunction(sel => document.querySelector(sel)?.getAttribute('aria-checked') === 'false', toggleSel);
    await replay.waitFor();
    await trigger.click();
    await frame.waitForFunction(() => !document.querySelector('#session-controls-popover'));

    await page.locator("#chat").evaluate((iframe, url) => {
      iframe.width = "360";
      iframe.src = url + "?frame=1&compact=1";
    }, session);
    await frame.waitForSelector('html[data-compact="1"]');
    await replay.waitFor();
    const compact = await layout(replay);
    assert.equal(compact.gap, 3);
    assert.ok(compact.gap < compact.outerGap, JSON.stringify(compact));
    assert.ok(compact.widths.every(width => width > 0 && width <= 0.95), JSON.stringify(compact));
    assert.deepEqual(compact.left, [0, 0]);
    assert.deepEqual(compact.radii, [4, 14]);
    assert.deepEqual(compact.contain, ["paint", "paint"]);
    assert.deepEqual(compact.headers, [true, false]);
    assert.deepEqual(compact.actions, [true, true]);
    await copyBlocks(frame, replay, key);
    assert.deepEqual(errors, []);
    console.log("split reply live, replay, Copy, prompt posture and compact layout passed");
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
