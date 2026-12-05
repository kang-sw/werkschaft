"use strict";

// Chromium acceptance: inline headers, lifecycle/mail distinction, valid controls,
// portal details, keyboard access, unclipped narrow layouts and retained live DOM.

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const base = process.env.EDGE_BASE;
const shotsDir = process.env.EDGE_SHOTS || "";

function nextFrames(page, n = 2) {
  return page.evaluate((k) => new Promise((done) => {
    const step = (i) => (i ? requestAnimationFrame(() => step(i - 1)) : done());
    step(k);
  }), n);
}

async function run() {
  if (shotsDir) fs.mkdirSync(shotsDir, { recursive: true });
  const browser = await chromium.launch({ headless: true, executablePath: process.env.WS_CHROMIUM_EXECUTABLE || undefined });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-US" });
    const page = await context.newPage();
    const pageErrors = [];
    page.on("pageerror", (e) => pageErrors.push(e.message));

    await page.goto(base + "/", { waitUntil: "domcontentloaded" });
    await page.evaluate(() => {
      if (typeof wbFoldSync === "function") wbFoldSync();
      if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
    });
    await nextFrames(page, 3);

    // V3-A toolgroups use production turn markup, sync and real Chromium layout.
    const v3Page = await context.newPage();
    await v3Page.goto(base + "/", {waitUntil: "domcontentloaded"});
    const v3 = await v3Page.evaluate(() => {
      document.documentElement.removeAttribute("data-compact");
      document.documentElement.removeAttribute("data-wb-only");
      const entries = document.querySelector("#convo .centries");
      entries.innerHTML = "";
      function group(id, events) {
        const el = document.createElement("details");
        el.className = "d-turn";
        el.setAttribute("data-conv-turn", "1");
        el.setAttribute("data-key", id);
        el.innerHTML = '<summary class="conv-row d-turn-sum"><span class="row-icon d-turn-ico">›</span><span class="row-content d-turn-main"><span class="d-turn-head">Tool calls</span></span></summary><div data-conv-turn-drawer style="height:180px">Tool output</div>';
        events.forEach(([act, agent, harness]) => {
          const call = document.createElement("div");
          call.setAttribute("data-agent-action", act);
          call.setAttribute("data-agent-id", agent);
          call.setAttribute("data-agent-harness", harness);
          call.setAttribute("data-agent-call", id + "-" + el.lastElementChild.childElementCount);
          el.lastElementChild.appendChild(call);
        });
        entries.appendChild(el);
        return el;
      }
      const mail = group("mail", [["send","m1","claude"],["send","m2","codex"],["recv","m3","agy"]]);
      const spawn = group("spawn", [["spawn","ended-worker","codex"]]);
      hudRegistry["v3-live"] = {data: {id: "v3-live", harness: "codex", state: "thinking"}};
      const live = group("live", [["spawn", "v3-live", "codex"]]);
      const mixed = group("mixed", [["spawn","ended-mixed","claude"],["recv","m4","agy"]]);
      const orphan = group("orphan", [["spawn", "orphan-worker", "claude"]]);
      orphan.className = "au-tools";
      orphan.removeAttribute("data-conv-turn");
      const report = group("report", [["recv", "completed-worker", "claude"]]);
      report.querySelector("[data-conv-turn-drawer]").classList.add("child-report");
      const note = group("note", [["recv", "v3-live", "codex"]]);
      const noteDrawer = note.querySelector("[data-conv-turn-drawer]");
      noteDrawer.classList.add("agent-note");
      noteDrawer.setAttribute("data-wake-cause", "subagent_done");
      const baselineHeight = spawn.getBoundingClientRect().height;
      WsEdgeBadges.sync();
      const audit = new MutationObserver(() => {});
      audit.observe(entries, {childList:true, subtree:true, attributes:true});
      WsEdgeBadges.sync();
      const steadyWrites = audit.takeRecords().length;
      audit.disconnect();
      function badge(el) { return el.querySelector("summary .d-edge-cluster"); }
      const initial = badge(spawn);
      const orphanBadge = badge(orphan);
      for (const open of [true, false]) {
        orphan.open = open;
        WsEdgeBadges.sync();
        if (badge(orphan) !== orphanBadge || !orphanBadge.checkVisibility()) throw new Error("orphan badge lost across toggle");
      }
      const rect = initial.getBoundingClientRect();
      const summary = spawn.querySelector("summary").getBoundingClientRect();

      const mailBtn = badge(mail);
      const mixedBtn = badge(mixed);
      const result = {
        orphanVisible: badge(orphan).checkVisibility(),
        baselineHeight, steadyWrites,
        badgeRect: rect.toJSON(), summaryRect: summary.toJSON(),
        contentLeft: spawn.querySelector(".row-content").getBoundingClientRect().left,
        chevronLeft: spawn.querySelector(".row-icon").getBoundingClientRect().left,
        badgeRight: rect.right,
        closedVisible: rect.width > 0 && rect.height > 0 && initial.checkVisibility(),
        collapsedHeight: spawn.getBoundingClientRect().height,
        centerOffset: rect.top + rect.height / 2 - summary.top,
        insideHeader: rect.left >= summary.left && rect.right <= summary.right && rect.top >= summary.top && rect.bottom <= summary.bottom,
        viewportLeft: document.getElementById("convo").getBoundingClientRect().left, badgeLeft: rect.left,

        mailBadges: mailBtn.querySelectorAll(".d-edge-badge").length,
        mailCounts: Array.from(mailBtn.querySelectorAll(".d-edge-mail-count")).map(el => [el.dataset.act, el.textContent]),
        mixedAgents: mixedBtn.classList.contains("d-edge-has-agents"),
        mixedMail: !!mixedBtn.querySelector(".d-edge-mail-pill"),
        lifecycle: initial.querySelector(".d-edge-badge").dataset.lifecycle,
      };
      spawn.open = true;
      WsEdgeBadges.sync();
      const opened = badge(spawn).getBoundingClientRect();
      result.openShift = [opened.x - rect.x, opened.y - rect.y];
      result.sameOpen = badge(spawn) === initial;
      spawn.open = false;
      WsEdgeBadges.sync();
      result.sameClosed = badge(spawn) === initial;
      result.closedShift = [initial.getBoundingClientRect().x - rect.x, initial.getBoundingClientRect().y - rect.y];
      const colors = {};
      result.liveLifecycle = badge(live).querySelector(".d-edge-badge").dataset.lifecycle;
      for (const theme of ["light", "dark"]) {
        document.documentElement.setAttribute("data-theme", theme);
        const b = initial.querySelector(".d-edge-badge");
        colors[theme] = [getComputedStyle(b).backgroundColor, getComputedStyle(b).color];
        const active = badge(live).querySelector(".d-edge-badge");
        result[theme + "LiveColor"] = [getComputedStyle(active).backgroundColor, getComputedStyle(active).color];
        result[theme + "MailColors"] = Array.from(mailBtn.querySelectorAll(".d-edge-mail-count")).map(el => getComputedStyle(el).color);
        const pill = mixedBtn.querySelector(".d-edge-mail-pill");
        result.overlay = getComputedStyle(pill).position;
        const pr = pill.getBoundingClientRect(), br = mixedBtn.getBoundingClientRect();
        result.overlayBounds = pr.left >= br.left && pr.right <= br.right && pr.top >= br.top && pr.bottom <= br.bottom;
        result.standalonePosition = getComputedStyle(mailBtn.querySelector(".d-edge-mail-pill")).position;
      }
      result.reports = [report, note].map(el => ({
        lifecycle: badge(el).querySelector(".d-edge-badge")?.dataset.lifecycle,
        recv: badge(el).querySelector('[data-act="recv"]')?.textContent,
      }));
      hudRegistry["v3-live"].data.state = "idle";
      WsEdgeBadges.sync();
      result.idleLifecycle = badge(live).querySelector(".d-edge-badge").dataset.lifecycle;
      result.colors = colors;
      return result;
    });
    assert.equal(v3.steadyWrites, 0, "unchanged sync writes no header DOM");
    assert.equal(v3.orphanVisible, true, "closed orphan details has a visible inline badge");
    assert.equal(v3.closedVisible, true, "closed orphan toolgroup badge stays visible");
    assert.equal(v3.collapsedHeight, v3.baselineHeight, "badge decoration adds zero row height");
    assert.equal(v3.insideHeader, true, "badge occupies normal flow inside its summary: " + JSON.stringify(v3));
    assert.equal(v3.collapsedHeight, 34, "closed toolgroup is 34px");
    assert.deepEqual(v3.openShift, [0, 0], "opening toolgroup causes zero badge shift");
    assert.deepEqual(v3.closedShift, [0, 0], "closing toolgroup causes zero badge shift");
    assert.equal(v3.sameOpen && v3.sameClosed, true, "inline badge identity survives toggles");
    assert.equal(v3.mailBadges, 0, "mail-only has no harness badge");
    assert.equal(v3.mailCounts.length, 2);
    assert.ok(v3.mailCounts.some(([act, text]) => act === "send" && text.includes("2") && text.includes("↗")));
    assert.ok(v3.mailCounts.some(([act, text]) => act === "recv" && text.includes("1") && text.includes("↙")));
    assert.equal(v3.mixedAgents && v3.mixedMail, true, "spawn and mail compose in one cluster");
    assert.equal(v3.lifecycle, "idle-report");
    assert.equal(v3.liveLifecycle, "spawn");
    assert.equal(v3.idleLifecycle, "idle-report", "running HUD transition updates the emblem");
    assert.deepEqual(v3.reports, [
      {lifecycle: "idle-report", recv: "↙1"},
      {lifecycle: "idle-report", recv: "↙1"},
    ], "completion reports retain muted harness plus receive pill even while HUD runs");
    assert.equal(v3.overlayBounds, true, "mail pills fit inside their inline control");
    assert.notEqual(v3.standalonePosition, "absolute", "mail-only pill occupies normal flow");
    assert.notEqual(v3.overlay, "absolute", "spawn and mail pills share normal header flow");
    for (const theme of ["light", "dark"]) {
      assert.notDeepEqual(v3.colors[theme], v3[theme + "LiveColor"], theme + " idle report is muted relative to live spawn");
      assert.notEqual(...v3[theme + "MailColors"], theme + " send and receive have distinct colors");
    }
    assert.notDeepEqual(v3.colors.light, v3.colors.dark, "idle report colors adapt to theme");
    await v3Page.close();

    // 1. Zero JS scroll listeners registered on #convo.
    const scrollListeners = await page.evaluate(() => window.__edgeScrollListeners);
    assert.equal(scrollListeners, 0, "edge badges must add 0 JS scroll listeners on #convo");

    // 2. Direct-child .centries invariants & zero nested <button> inside .wb-turn-cluster.
    const domCheck = await page.evaluate(() => {
      const centries = document.querySelector("#convo .centries");
      const cluster = centries.querySelector(".wb-turn-cluster");
      const nestedBtns = cluster ? cluster.querySelectorAll("button button").length : -1;
      const anchors = Array.from(centries.querySelectorAll("[data-edge-anchor]"));
      const wbupdateBadges = document.querySelectorAll(".wbupdate .d-edge-cluster").length;
      const apLeadTracks = document.querySelectorAll("#ap-lead .d-edge-cluster").length;
      const apSubTracks = document.querySelectorAll("#ap-sub .d-edge-cluster").length;
      const apSubPerm = !!document.querySelector("#ap-sub .d-edge-cluster.d-edge-has-perm");
      const kidsSummary = Array.from(centries.children).map((c) => c.tagName + "." + c.className + (c.getAttribute("data-conv-turn") ? "[turn]" : "") + (c.hasAttribute("data-wb-folded") ? "[folded]" : "") + (c.hasAttribute("data-turn-absorbed") ? "[abs]" : "") + (c.hasAttribute("data-replies") ? "[rep=" + c.getAttribute("data-replies") + "]" : ""));
      return {
        hasCluster: !!cluster,
        wbOn: typeof wbOnlyOn === "function" ? wbOnlyOn() : null,
        kidsSummary,
        nestedBtns,
        anchorCount: anchors.length,
        wbupdateBadges,
        apLeadTracks,
        apSubTracks,
        apSubPerm,
      };
    });
    assert.equal(domCheck.hasCluster, true, "expected .wb-turn-cluster in whiteboard-only mode: " + JSON.stringify(domCheck));
    assert.equal(domCheck.nestedBtns, 0, "must never nest <button> inside .wb-turn-cluster");
    assert.equal(domCheck.anchorCount, 0, "headers add no sibling anchors");
    assert.equal(domCheck.wbupdateBadges, 0, ".wbupdate must never get edge badges");
    assert.equal(domCheck.apLeadTracks, 0, "lead-owned #apbox card must get 0 edge tracks");
    assert.equal(domCheck.apSubTracks, 1, "subagent-owned #apbox card must get 1 edge track");
    assert.equal(domCheck.apSubPerm, true, "subagent #apbox cluster must mark permission state");

    // 3. 2-3 emblem cap + +N overflow + action priority on 5-agent failed turn.
    const capCheck = await page.evaluate(() => {
      const failTurn = document.querySelector("details.d-turn.d-turn-has-fail");
      const prev = failTurn ? failTurn.querySelector("summary") : null;
      const badges = prev ? Array.from(prev.querySelectorAll(".d-edge-badge")).map((b) => b.textContent) : [];
      const plus = prev && prev.querySelector(".d-edge-plus") ? prev.querySelector(".d-edge-plus").textContent : "";
      const act = prev && prev.querySelector(".d-edge-act") ? prev.querySelector(".d-edge-act").getAttribute("data-act") : "";
      return { badges, plus, act };
    });
    assert.equal(capCheck.badges.length, 2, "mixed 5-agent turn shows only two spawn emblems");
    assert.equal(capCheck.plus, "", "mail participants do not inflate spawn overflow");


    // Inline controls remain visible in both collapsed and expanded group headers.
    const headerCheck = await page.evaluate(() => {
      const cluster = document.querySelector(".wb-turn-cluster");
      const btn = cluster.querySelector(".d-edge-cluster");
      const toggle = cluster.querySelector(".wbc-toggle");
      const original = btn;
      function visibleInline() {
        const r = btn.getBoundingClientRect(), h = cluster.getBoundingClientRect();
        return btn.checkVisibility() && r.width > 0 && r.left >= h.left && r.right <= h.right &&
          r.top >= h.top && r.bottom <= h.bottom;
      }
      const collapsed = visibleInline();
      toggle.click();
      WsEdgeBadges.sync();
      const expanded = visibleInline();
      const members = Array.from(document.querySelectorAll("[data-wb-cluster-open]"));
      const memberBadges = members.every(el => !!el.querySelector("summary .d-edge-cluster"));
      const same = cluster.querySelector(".d-edge-cluster") === original;
      const accessible = toggle.getAttribute("aria-expanded") === "true";
      toggle.click();
      WsEdgeBadges.sync();
      return {collapsed, expanded, same, memberBadges, accessible,
        obsolete: document.querySelectorAll(".d-edge-track, .d-edge-sticky, .d-edge-anchor, .d-edge-row-wrap, .d-optb-inline-strip").length};
    });
    assert.deepEqual(headerCheck, {collapsed:true, expanded:true, same:true, memberBadges:true, accessible:true, obsolete:0});
    const inlineStyles = await page.evaluate(() => {
      const turn = document.querySelector("details.d-turn:not([data-wb-clustered])");
      return {display:getComputedStyle(turn.querySelector("summary")).display};
    });
    assert.ok(["grid", "inline-flex"].includes(inlineStyles.display));

    // 6. .d-jump-btn clearance: must NOT overlap any left-edge badge at top or while scrolled.
    const jumpCheck = await page.evaluate(() => {
      const btn = document.getElementById("jump-btn");
      const convo = document.getElementById("convo");
      const overlaps = (a, b) => !(a.right <= b.left || a.left >= b.right || a.bottom <= b.top || a.top >= b.bottom);
      const checkAt = (st) => {
        convo.scrollTop = st;
        const jr = btn.getBoundingClientRect();
        return Array.from(convo.querySelectorAll(".d-edge-cluster"))
          .filter((el) => el.getBoundingClientRect().width > 0)
          .filter((el) => overlaps(jr, el.getBoundingClientRect())).length;
      };
      const atTop = checkAt(0);
      const atMid = checkAt(180);
      convo.scrollTop = 0;
      return { atTop, atMid, jumpLeft: btn.getBoundingClientRect().left - convo.getBoundingClientRect().left };
    });
    assert.equal(jumpCheck.atTop, 0, ".d-jump-btn must not overlap left-edge badges at top");
    assert.equal(jumpCheck.atMid, 0, ".d-jump-btn must not overlap left-edge badges while scrolled");
    assert.ok(jumpCheck.jumpLeft >= 0, "jump button remains inside conversation");

    // Capture wide whiteboard-only screenshot (dark) + popover open + #agisland sync if requested.
    if (shotsDir) {
      await page.locator("#convo-frame").screenshot({ path: path.join(shotsDir, "live-wide-wbonly-dark.png") });
    }

    // 7. Fixed body-portal popover, #agisland compositor-only sync, reduced-motion & animation-paused gating, and single-agent click navigation.
    const firstCluster = page.locator("#convo .d-edge-cluster").first();
    await firstCluster.hover();
    await nextFrames(page, 2);
    const popAndSync = await page.evaluate(() => {
      const pop = document.getElementById("edge-badge-popover");
      const hudClaude = document.querySelector('#agisland .hud-node[data-id="ag-claude"]');
      const hudFolded = document.querySelector("#agisland .hud-folded");
      const rows = pop ? Array.from(pop.querySelectorAll(".d-edge-pop-item")).length : 0;
      const keyframesCheck = [];
      for (const sheet of Array.from(document.styleSheets)) {
        let rules = [];
        try { rules = Array.from(sheet.cssRules || []); } catch (_) { continue; }
        for (const r of rules) {
          if (r.type === CSSRule.KEYFRAMES_RULE && r.name && r.name.indexOf("d-edge-") === 0) {
            const props = [];
            for (const kf of Array.from(r.cssRules || [])) {
              for (const p of Array.from(kf.style || [])) props.push(p);
            }
            keyframesCheck.push({ name: r.name, props });
          }
        }
      }
      const animBefore = hudClaude ? getComputedStyle(hudClaude, "::after").animationName : "";
      document.documentElement.setAttribute("data-animation-paused", "1");
      const animPaused = hudClaude ? getComputedStyle(hudClaude, "::after").animationName : "";
      document.documentElement.removeAttribute("data-animation-paused");
      return {
        isBodyChild: !!(pop && pop.parentElement === document.body),
        position: pop ? getComputedStyle(pop).position : "",
        withinViewport: !!pop && pop.getBoundingClientRect().left >= 0 && pop.getBoundingClientRect().right <= innerWidth && pop.getBoundingClientRect().top >= 0 && pop.getBoundingClientRect().bottom <= innerHeight,
        visible: !!(pop && !pop.hidden),
        rows,
        hudSynced: !!(hudClaude && hudClaude.classList.contains("d-edge-hud-sync")),
        foldedSynced: !!(hudFolded && hudFolded.classList.contains("d-edge-hud-sync")),
        keyframesCheck,
        animBefore,
        animPaused,
      };
    });
    assert.equal(popAndSync.isBodyChild, true, "popover must be mounted as fixed direct child of document.body");
    assert.equal(popAndSync.position, "fixed", "popover must use position: fixed");
    assert.equal(popAndSync.withinViewport, true, "body portal fits viewport without clipping");
    assert.equal(popAndSync.visible, true, "hovering edge cluster must open summary popover");
    assert.ok(popAndSync.rows >= 2, "popover lists chronological subagent activity rows");
    assert.equal(popAndSync.hudSynced, true, "hover syncs matching #agisland .hud-node");
    assert.equal(popAndSync.foldedSynced, true, "hover syncs .hud-folded when a panel child is folded");
    assert.ok(popAndSync.keyframesCheck.length >= 2, "expected d-edge-* keyframes");
    for (const kf of popAndSync.keyframesCheck) {
      for (const prop of kf.props) {
        assert.ok(prop === "opacity" || prop === "transform",
          `keyframe ${kf.name} must animate only compositor properties (opacity/transform), found ${prop}`);
      }
    }
    assert.notEqual(popAndSync.animBefore, "none", "expected stepped sync pulse");
    assert.match(await page.evaluate(() => getComputedStyle(document.querySelector(".d-edge-hud-sync"), "::after").animationTimingFunction), /steps\(6\)/);
    assert.equal(popAndSync.animPaused, "none", ":root[data-animation-paused] must suppress pulse animation");

    if (shotsDir) {
      await page.screenshot({ path: path.join(shotsDir, "live-wide-popover-sync-dark.png") });
    }

    // Verify prefers-reduced-motion: reduce also suppresses animation.
    await page.emulateMedia({ reducedMotion: "reduce" });
    await nextFrames(page, 2);
    const animReduced = await page.evaluate(() => {
      const hudClaude = document.querySelector('#agisland .hud-node[data-id="ag-claude"]');
      return hudClaude ? getComputedStyle(hudClaude, "::after").animationName : "";
    });
    assert.equal(animReduced, "none", "@media (prefers-reduced-motion: reduce) must suppress pulse animation");
    await page.emulateMedia({ reducedMotion: "no-preference" });

    await firstCluster.focus();
    await firstCluster.press("ArrowDown");
    assert.equal(await page.evaluate(() => document.activeElement.matches("#edge-badge-popover .d-edge-pop-item")), true, "ArrowDown focuses portal details");
    await page.keyboard.press("Escape");
    assert.equal(await page.locator("#edge-badge-popover").isVisible(), false, "Escape closes portal");
    assert.equal(await firstCluster.evaluate(el => document.activeElement === el), true, "Escape returns focus to badge owner");
    await firstCluster.press("Enter");
    await page.waitForFunction(() => document.querySelector(".wbc-toggle").getAttribute("aria-expanded") === "true");
    await page.locator(".wbc-toggle").first().press("Space");
    await page.waitForFunction(() => document.querySelector(".wbc-toggle").getAttribute("aria-expanded") === "false");
    await page.evaluate(() => WsEdgeBadges.sync());

    // Single-agent click on mail row navigates to #agpop & flashes .agp-card.
    const navRes = await page.evaluate(() => {
      const mailRow = document.querySelector("#convo .centries > details.mailline");
      const mailBtn = mailRow && mailRow.querySelector("summary .d-edge-cluster");
      mailBtn.click();
      const card = document.querySelector('#agpop .agp-card[data-agent-card="ag-claude"]');
      return {
        agOpen: window.__agOpenCalls.slice(),
        hudFocus: window.__hudFocusCalls.slice(),
        flashed: !!(card && card.classList.contains("d-edge-agp-flash")),
      };
    });
    assert.deepEqual(navRes.agOpen, [true], "single-agent click opens #agpop");
    assert.deepEqual(navRes.hudFocus, ["ag-claude"], "single-agent click focuses matching agent in #agpop");
    assert.equal(navRes.flashed, true, "single-agent click flashes .agp-card");

    // Every badge fits inside its header and every horizontal clipping ancestor.
    for (const width of [900, 500, 360, 280]) {
      const result = await page.evaluate((width) => {
        document.getElementById("convo-frame").style.width = width + "px";
        const convo = document.getElementById("convo");
        const visible = Array.from(convo.querySelectorAll(".d-edge-cluster")).filter(el => el.checkVisibility());
        const errors = [];
        visible.forEach(el => {
          const r = el.getBoundingClientRect();
          const header = el.closest(".wb-turn-cluster, summary, .d-edge-header");
          const h = header.getBoundingClientRect();
          if (r.width <= 0 || r.left < h.left - .5 || r.right > h.right + .5 || r.top < h.top - .5 || r.bottom > h.bottom + .5)
            errors.push("header " + header.className);
          for (let p = el.parentElement; p && p !== convo.parentElement; p = p.parentElement) {
            const style = getComputedStyle(p), b = p.getBoundingClientRect();
            if (["hidden", "clip", "auto", "scroll"].includes(style.overflowX) && (r.left < b.left - .5 || r.right > b.right + .5))
              errors.push("clipped by " + p.className);
          }
        });
        return {count:visible.length, errors};
      }, width);
      assert.ok(result.count >= 4, "narrow fixture retains real badges");
      assert.deepEqual(result.errors, [], width + "px headers keep every badge unclipped");
    }
    await page.evaluate(() => { document.getElementById("convo-frame").style.width = "500px"; });

    if (shotsDir) {
      await page.evaluate(() => { if (window.WsEdgeBadges) window.WsEdgeBadges.closePopover(); });
      await nextFrames(page, 2);
      await page.locator("#convo-frame").screenshot({ path: path.join(shotsDir, "live-narrow-wbonly-dark.png") });
    }

    // Normal mode retains the same header grid.
    const normalCheck = await page.evaluate(() => {
      document.getElementById("convo-frame").style.width = "760px";
      document.documentElement.removeAttribute("data-wb-only");
      if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
      const closedTurn = document.querySelector("details.d-turn:not([open]):not(.d-turn-has-fail):not([data-wb-clustered])");

      return {
        turnDisplay: closedTurn ? getComputedStyle(closedTurn).display : "",
        summaryDisplay: closedTurn ? getComputedStyle(closedTurn.querySelector("summary")).display : "",

      };
    });
    assert.equal(normalCheck.turnDisplay, "block", "Normal mode .d-turn stays block");
    assert.equal(normalCheck.summaryDisplay, "grid", "Normal mode .d-turn summary stays grid");


    if (shotsDir) {
      await page.locator("#convo-frame").screenshot({ path: path.join(shotsDir, "live-wide-normal-dark.png") });
      await page.evaluate(() => {
        document.documentElement.setAttribute("data-theme", "light");
        document.documentElement.setAttribute("data-wb-only", "1");
        if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
      });
      await nextFrames(page, 2);
      await page.locator("#convo-frame").screenshot({ path: path.join(shotsDir, "live-wide-wbonly-light.png") });
      await page.evaluate(() => { document.documentElement.setAttribute("data-theme", "dark"); });
    }

    const compactCheck = await page.evaluate(() => {
      document.documentElement.setAttribute("data-compact", "1");
      WsEdgeBadges.sync();
      return document.querySelectorAll("#convo .d-edge-cluster").length;
    });
    assert.equal(compactCheck, 0, "compact mode removes inline controls");

    // Real keyed live-turn patches must preserve client decorations and geometry
    // across paints, both while following and while reading older content.
    for (const wbOnly of [false, true]) {
      for (const mode of ["follow", "reading"]) {
        for (const open of [false, true]) {
          const livePage = await context.newPage();
          livePage.on("pageerror", (e) => pageErrors.push("live: " + e.message));
          await livePage.goto(base + "/", { waitUntil: "domcontentloaded" });
          await livePage.evaluate(({ mode, open, wbOnly }) => {
            document.documentElement.removeAttribute("data-wb-only");
            wbFoldSync();
            const spacer = document.createElement("div");
            spacer.style.height = "1000px";
            document.getElementById("r-convlive").before(spacer);
            const live = document.querySelector("#r-convlive .clive");
            const source = document.querySelector("details.d-turn:not(.d-turn-has-fail)");
            const turn = source.cloneNode(true);
            turn.querySelectorAll(".d-edge-cluster, [data-wb-clone]").forEach((el) => el.remove());
            turn.querySelectorAll("[data-wb-folded], [data-turn-absorbed]").forEach((el) => { el.removeAttribute("data-wb-folded"); el.removeAttribute("data-turn-absorbed"); });
            for (const attr of ["data-wb-folded", "data-wb-clustered", "data-turn-absorbed", "hidden", "style"]) turn.removeAttribute(attr);
            turn.classList.add("d-turn-live");
            turn.setAttribute("data-turn-key", "regression-turn");
            turn.setAttribute("data-key", "live-regression");
            turn.open = open;
            live.appendChild(turn);
            // Save undecorated server markup; each update changes real content.
            window.__turnHTML = turn.outerHTML;
            if (wbOnly) document.documentElement.setAttribute("data-wb-only", "1");
            WsEdgeBadges.sync();
            ConvoScroll = createConvoScroll();
            ConvoScroll.follow();
            if (mode === "reading") {
              document.getElementById("convo").dispatchEvent(new WheelEvent("wheel", { deltaY: -200 }));
              ConvoScroll.set(100);
            }
            window.__liveTurn = turn;
          }, { mode, open, wbOnly });
          await nextFrames(livePage, 3);
          const baseline = await livePage.evaluate(() => {
            const convo = document.getElementById("convo");
            const turn = window.__liveTurn;
            const decorations = [...turn.querySelectorAll(".d-edge-cluster, .d-edge-badge")];
            window.__decorations = decorations;
            window.__geometry = () => ({
              top: convo.scrollTop,
              height: convo.scrollHeight,
              turnTop: turn.getBoundingClientRect().top - convo.getBoundingClientRect().top,
              summaryHeight: turn.querySelector("summary").getBoundingClientRect().height,
              badgeOffsets: decorations.map((el) => {
                const rect = el.getBoundingClientRect();
                const frame = convo.getBoundingClientRect();
                return [rect.left - frame.left, rect.top - frame.top];
              }),
            });
            return { mode: ConvoScroll.mode(), decorations: decorations.length, html: turn.outerHTML, geometry: window.__geometry() };
          });
          assert.equal(baseline.mode, mode);
          assert.ok(baseline.geometry.height > 1000, "fixture has scrollable content");
          assert.ok(baseline.geometry.top > 0, "fixture scroll position is nonzero");
          assert.ok(baseline.decorations > 0, mode + " fixture must render real badges: " + baseline.html);
          assert.equal(baseline.geometry.summaryHeight, 34, "summary has stable 34px geometry");
          for (let update = 1; update <= 8; update++) {
            const immediate = await livePage.evaluate((update) => {
              const fresh = document.createElement("div");
              fresh.className = "conv clive";
              fresh.setAttribute("data-wbonly", "1");
              fresh.innerHTML = window.__turnHTML;
              const turn = fresh.querySelector(".d-turn");
              turn.querySelector("summary").setAttribute("data-regression-update", String(update));
              const walker = document.createTreeWalker(turn.querySelector("summary"), NodeFilter.SHOW_TEXT);
              let text;
              while ((text = walker.nextNode()) && !text.textContent.trim()) {}
              if (text) text.textContent = "Update " + update;
              if (update === 8) {
                turn.classList.remove("d-turn-live");
                turn.setAttribute("data-key", "completed-regression");
              }
              const live = document.querySelector("#r-convlive .clive");
              if (!patchLiveReply(live, fresh)) throw new Error("real patchLiveReply rejected fixture");
              const retainedBeforeSync = window.__decorations.every((el) => el.isConnected);
              WsEdgeBadges.sync();
              return {
                retainedBeforeSync,
                sameTurn: live.querySelector(".d-turn") === window.__liveTurn,
                sameBadges: window.__decorations.every((el) => el.isConnected),
                geometry: window.__geometry(),
              };
            }, update);
            const label = (wbOnly ? "wbonly/" : "normal/") + mode + "/" + (open ? "open" : "closed") + "/update-" + update;
            assert.equal(immediate.sameTurn, true, label + " preserves keyed turn identity");
            assert.equal(immediate.retainedBeforeSync, true, label + " patch preserves decorations before sync");
            assert.equal(immediate.sameBadges, true, label + " sync preserves badge DOM identity");
            assert.deepEqual(immediate.geometry, baseline.geometry, label + " has zero synchronous scroll/offset jitter");
            await nextFrames(livePage, 3);
            const painted = await livePage.evaluate(() => ({ mode: ConvoScroll.mode(), geometry: window.__geometry() }));
            assert.equal(painted.mode, mode, label + " preserves scroll mode");
            assert.deepEqual(painted.geometry, baseline.geometry, label + " has zero painted scroll/offset jitter");
          }
          await livePage.close();
        }
      }

    }

    // 11. SavedConversation route (/saved, no #agisland/#agpop) degrades cleanly.
    const savedPage = await context.newPage();
    savedPage.on("pageerror", (e) => pageErrors.push("saved: " + e.message));
    await savedPage.goto(base + "/saved", { waitUntil: "domcontentloaded" });
    await savedPage.evaluate(() => {
      if (typeof wbFoldSync === "function") wbFoldSync();
      if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
    });
    await nextFrames(savedPage, 2);
    const savedCheck = await savedPage.evaluate(() => {
      const mailRow = document.querySelector("#convo .centries > details.mailline");
      const btn = mailRow && mailRow.querySelector("summary .d-edge-cluster");
      if (btn) btn.click();
      const pop = document.getElementById("edge-badge-popover");
      return {
        hasCluster: !!btn,
        popVisible: !!(pop && !pop.hidden),
        popText: pop ? pop.textContent : "",
      };
    });
    assert.equal(savedCheck.hasCluster, true, "SavedConversation still renders degraded left-edge badges");
    assert.equal(savedCheck.popVisible, true, "SavedConversation badge click opens popover instead of failing");
    assert.ok(savedCheck.popText.includes("Saved transcript") || savedCheck.popText.includes("panel unavailable") || savedCheck.popText.includes("ended"), "SavedConversation popover notes read-only/unavailable panel: " + savedCheck.popText);

    assert.deepEqual(pageErrors, [], `unexpected page errors: ${pageErrors.join("; ")}`);
    console.log("ALL CHROMIUM EDGE BADGES ASSERTIONS PASSED");
  } finally {
    await browser.close();
  }
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
