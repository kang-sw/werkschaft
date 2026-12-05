"use strict";

// Real Chromium verification of left-edge subagent activity badges:
// - Pure CSS position: sticky inside #convo (0 JS scroll listeners, x >= 0 no left clipping)
// - Vertical scrollHeight delta <= 0px for Option B vs Current in whiteboard-only mode
// - Direct-child .centries invariants and zero nested <button> inside .wb-turn-cluster
// - @container convo (max-width: 560px) narrow 38px tuck-in (not viewport @media)
// - :root[data-compact="1"] complete suppression and .d-jump-btn clearance
// - Option B strictly scoped to whiteboard-only collapsed .wb-turn-cluster & closed non-failed/non-live .d-turn
// - 2-3 emblem cap + +N overflow + action priority + .wbupdate & lead-#apbox exclusion vs subagent-#apbox inclusion
// - Fixed body-portal popover, single-agent click -> #agisland/#agpop, degraded pending/ended/SavedConversation
// - Compositor-only #agisland sync pulse (opacity/transform only; respects prefers-reduced-motion & :root[data-animation-paused])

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
  const browser = await chromium.launch({ headless: true });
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

    // 1. Zero JS scroll listeners registered on #convo.
    const scrollListeners = await page.evaluate(() => window.__edgeScrollListeners);
    assert.equal(scrollListeners, 0, "edge badges must add 0 JS scroll listeners on #convo");

    // 2. Direct-child .centries invariants & zero nested <button> inside .wb-turn-cluster.
    const domCheck = await page.evaluate(() => {
      const centries = document.querySelector("#convo .centries");
      const cluster = centries.querySelector("button.wb-turn-cluster");
      const nestedBtns = cluster ? cluster.querySelectorAll("button").length : -1;
      const anchors = Array.from(centries.querySelectorAll("[data-edge-anchor]"));
      const anchorsWithEntry = anchors.filter((a) => a.hasAttribute("data-entry")).length;
      const wbupdateBadges = document.querySelectorAll(".wbupdate [data-edge-track], .wbupdate [data-edge-anchor]").length;
      const apLeadTracks = document.querySelectorAll("#ap-lead [data-edge-track]").length;
      const apSubTracks = document.querySelectorAll("#ap-sub [data-edge-track]").length;
      const apSubPerm = !!document.querySelector("#ap-sub .d-edge-cluster.d-edge-has-perm");
      const kidsSummary = Array.from(centries.children).map((c) => c.tagName + "." + c.className + (c.getAttribute("data-conv-turn") ? "[turn]" : "") + (c.hasAttribute("data-wb-folded") ? "[folded]" : "") + (c.hasAttribute("data-turn-absorbed") ? "[abs]" : "") + (c.hasAttribute("data-replies") ? "[rep=" + c.getAttribute("data-replies") + "]" : ""));
      return {
        hasCluster: !!cluster,
        wbOn: typeof wbOnlyOn === "function" ? wbOnlyOn() : null,
        kidsSummary,
        nestedBtns,
        anchorCount: anchors.length,
        anchorsWithEntry,
        wbupdateBadges,
        apLeadTracks,
        apSubTracks,
        apSubPerm,
      };
    });
    assert.equal(domCheck.hasCluster, true, "expected .wb-turn-cluster in whiteboard-only mode: " + JSON.stringify(domCheck));
    assert.equal(domCheck.nestedBtns, 0, "must never nest <button> inside .wb-turn-cluster");
    assert.ok(domCheck.anchorCount >= 2, "expected sibling anchors for collapsed cluster/turns");
    assert.equal(domCheck.anchorsWithEntry, 0, "sibling anchors must not carry data-entry");
    assert.equal(domCheck.wbupdateBadges, 0, ".wbupdate must never get edge badges");
    assert.equal(domCheck.apLeadTracks, 0, "lead-owned #apbox card must get 0 edge tracks");
    assert.equal(domCheck.apSubTracks, 1, "subagent-owned #apbox card must get 1 edge track");
    assert.equal(domCheck.apSubPerm, true, "subagent #apbox cluster must mark permission state");

    // 3. 2-3 emblem cap + +N overflow + action priority on 5-agent failed turn.
    const capCheck = await page.evaluate(() => {
      const failTurn = document.querySelector("details.d-turn.d-turn-has-fail");
      const prev = failTurn ? failTurn.previousElementSibling : null;
      const badges = prev ? Array.from(prev.querySelectorAll(".d-edge-badge")).map((b) => b.textContent) : [];
      const plus = prev && prev.querySelector(".d-edge-plus") ? prev.querySelector(".d-edge-plus").textContent : "";
      const act = prev && prev.querySelector(".d-edge-act") ? prev.querySelector(".d-edge-act").getAttribute("data-act") : "";
      return { badges, plus, act };
    });
    assert.equal(capCheck.badges.length, 2, "5-agent turn caps visible emblems at 2 + +N");
    assert.equal(capCheck.plus, "+3", "5-agent turn shows +3 overflow");
    assert.equal(capCheck.act, "fail", "fail action has highest priority over spawn/recv/send");

    // 4. Pure CSS position: sticky inside #convo, x >= 0 (zero negative-x clipping), and sticky tracks follow tall open mail scroll.
    const stickyAndBounds = await page.evaluate(() => {
      // Open the tall mail row so it spans > 400px vertically.
      const mailRow = document.querySelector("#convo .centries > details.mailline");
      if (mailRow) mailRow.open = true;
      if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
      const convo = document.getElementById("convo");
      const cr = convo.getBoundingClientRect();
      const clusters = Array.from(convo.querySelectorAll(".d-edge-cluster")).filter((el) => el.getBoundingClientRect().width > 0);
      const clipped = clusters.filter((el) => {
        const r = el.getBoundingClientRect();
        return r.left < cr.left - 0.5 || r.right > cr.right + 0.5;
      }).length;
      const stickyEl = mailRow ? mailRow.querySelector(".d-edge-sticky") : null;
      const stickyPos = stickyEl ? getComputedStyle(stickyEl).position : "";
      const blockHeight = mailRow ? mailRow.getBoundingClientRect().height : 0;
      return { clusterCount: clusters.length, clipped, stickyPos, blockHeight };
    });
    assert.ok(stickyAndBounds.clusterCount >= 4, "expected visible left-edge clusters");
    assert.equal(stickyAndBounds.clipped, 0, "zero left-edge badges may clip outside #convo x >= 0");
    assert.equal(stickyAndBounds.stickyPos, "sticky", "tall card track uses pure CSS position: sticky");
    assert.ok(stickyAndBounds.blockHeight > 300, "open tall mail row is tall enough to verify sticky behavior");

    // Scroll #convo partway down through the tall mail row and confirm sticky badge stays pinned near top of #convo.
    const stickyAfterScroll = await page.evaluate(() => {
      const convo = document.getElementById("convo");
      const mailRow = document.querySelector("#convo .centries > details.mailline");
      const stickyEl = mailRow.querySelector(".d-edge-sticky");
      convo.scrollTop = Math.max(0, mailRow.offsetTop + 140);
      const cr = convo.getBoundingClientRect();
      const sr = stickyEl.getBoundingClientRect();
      return { relTop: sr.top - cr.top, relLeft: sr.left - cr.left, scrollTop: convo.scrollTop };
    });
    assert.ok(stickyAfterScroll.relTop >= -1 && stickyAfterScroll.relTop <= 24,
      `sticky badge should stay pinned near top of #convo while scrolled (got relTop=${stickyAfterScroll.relTop})`);
    assert.ok(stickyAfterScroll.relLeft >= -0.5, `sticky badge x >= 0 (got relLeft=${stickyAfterScroll.relLeft})`);

    // Reset scroll & close tall mail row for Option B scrollHeight measurement.
    await page.evaluate(() => {
      const mailRow = document.querySelector("#convo .centries > details.mailline");
      if (mailRow) mailRow.open = false;
      document.getElementById("convo").scrollTop = 0;
      if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
    });
    await nextFrames(page, 2);

    // 5. Vertical scrollHeight delta <= 0px for Option B vs Current at identical guttered #convo width in whiteboard-only mode.
    const heightCompare = await page.evaluate(() => {
      const convo = document.getElementById("convo");
      const optBHeight = convo.scrollHeight;
      const cluster = document.querySelector("button.wb-turn-cluster");
      const closedTurn = document.querySelector("details.d-turn:not([open]):not(.d-turn-has-fail):not([data-wb-clustered])");
      const failTurn = document.querySelector("details.d-turn.d-turn-has-fail");
      const wbUp = document.querySelector("article.wbupdate");
      const centriesWidth = document.querySelector("#convo .centries").getBoundingClientRect().width;
      const optBStyles = {
        clusterDisplay: cluster ? getComputedStyle(cluster).display : "",
        clusterWidth: cluster ? cluster.getBoundingClientRect().width : 0,
        centriesWidth,
        closedTurnSummaryDisplay: closedTurn ? getComputedStyle(closedTurn.querySelector("summary")).display : "",
        closedTurnWidth: closedTurn ? closedTurn.getBoundingClientRect().width : 0,
        failTurnSummaryDisplay: failTurn ? getComputedStyle(failTurn.querySelector("summary")).display : "",
        wbUpDisplay: wbUp ? getComputedStyle(wbUp).display : "",
        stripVisible: !!(cluster && cluster.querySelector(".d-optb-inline-strip") && getComputedStyle(cluster.querySelector(".d-optb-inline-strip")).display !== "none"),
        stripDebug: cluster ? { html: cluster.innerHTML, wbKeys: cluster.wbKeys, stripDisplay: cluster.querySelector(".d-optb-inline-strip") ? getComputedStyle(cluster.querySelector(".d-optb-inline-strip")).display : "MISSING" } : null,
      };
      // Temporarily disable Option B condensation (simulating "Current" layout at the same guttered width).
      const st = document.createElement("style");
      st.id = "tmp-current-baseline";
      st.textContent = `
        :root[data-wb-only] .wb-turn-cluster[aria-expanded="false"],
        :root[data-wb-only] details.toolsline.d-turn:not([open]):not(.d-turn-has-fail):not(.d-turn-live) {
          display: block !important; width: 100% !important;
        }
        :root[data-wb-only] details.toolsline.d-turn:not([open]):not(.d-turn-has-fail):not(.d-turn-live) > summary.d-turn-sum {
          display: grid !important; width: auto !important; padding: 6px 10px !important;
        }
        :root[data-wb-only] .d-optb-inline-strip { display: none !important; }
      `;
      document.head.appendChild(st);
      const currentHeight = convo.scrollHeight;
      st.remove();
      return { optBHeight, currentHeight, delta: optBHeight - currentHeight, optBStyles };
    });
    assert.ok(heightCompare.delta <= 0,
      `Option B scrollHeight (${heightCompare.optBHeight}) must be <= Current (${heightCompare.currentHeight}), delta=${heightCompare.delta}`);
    assert.ok(heightCompare.optBStyles.clusterDisplay === "inline-flex" || heightCompare.optBStyles.clusterDisplay === "flex",
      `collapsed .wb-turn-cluster uses Option B flex pill (got ${heightCompare.optBStyles.clusterDisplay})`);
    assert.ok(heightCompare.optBStyles.clusterWidth > 0 && heightCompare.optBStyles.clusterWidth < heightCompare.optBStyles.centriesWidth * 0.85,
      `collapsed .wb-turn-cluster shrinks to compact Option B pill (${heightCompare.optBStyles.clusterWidth}px vs ${heightCompare.optBStyles.centriesWidth}px)`);
    assert.equal(heightCompare.optBStyles.closedTurnSummaryDisplay, "inline-flex", "closed non-failed .d-turn summary uses Option B inline-flex pill");
    assert.ok(heightCompare.optBStyles.closedTurnWidth > 0 && heightCompare.optBStyles.closedTurnWidth < heightCompare.optBStyles.centriesWidth * 0.85,
      `closed non-failed .d-turn shrinks to compact Option B pill (${heightCompare.optBStyles.closedTurnWidth}px vs ${heightCompare.optBStyles.centriesWidth}px)`);
    assert.equal(heightCompare.optBStyles.failTurnSummaryDisplay, "grid", "failed .d-turn stays full block/grid card (NOT Option B)");
    assert.equal(heightCompare.optBStyles.wbUpDisplay, "block", ".wbupdate stays untouched");
    assert.equal(heightCompare.optBStyles.stripVisible, true, "Option B inline strip visible in whiteboard-only mode: " + JSON.stringify(heightCompare.optBStyles.stripDebug));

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
    assert.ok(jumpCheck.jumpLeft >= 44, `.d-jump-btn clears left-edge gutter (left=${jumpCheck.jumpLeft})`);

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
    assert.notEqual(popAndSync.animBefore, "none", "expected compositor pulse active normally");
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

    // Single-agent click on mail row navigates to #agpop & flashes .agp-card.
    const navRes = await page.evaluate(() => {
      const mailRow = document.querySelector("#convo .centries > details.mailline");
      const prev = mailRow ? mailRow.previousElementSibling : null;
      const mailBtn = (prev && prev.querySelector(".d-edge-cluster")) || (mailRow && mailRow.querySelector(".d-edge-cluster"));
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

    // 8. @container convo (max-width: 560px) narrow 38px tuck-in while viewport stays wide (1440px).
    const containerCheck = await page.evaluate(() => {
      const frame = document.getElementById("convo-frame");
      const conv = document.querySelector("#convo .centries");
      const apbox = document.getElementById("apbox");
      const jumpBtn = document.querySelector("#convo > .d-jump-wrap > .d-jump-btn");
      const wideGutter = getComputedStyle(conv).getPropertyValue("--d-edge-gutter").trim();
      const wideApboxGutter = getComputedStyle(apbox).getPropertyValue("--d-edge-gutter").trim();
      const wideJumpLeft = getComputedStyle(jumpBtn).left;
      frame.style.width = "500px";
      const narrowGutter = getComputedStyle(conv).getPropertyValue("--d-edge-gutter").trim();
      const narrowApboxGutter = getComputedStyle(apbox).getPropertyValue("--d-edge-gutter").trim();
      const narrowApboxGuide = getComputedStyle(apbox).getPropertyValue("--d-edge-guide-x").trim();
      const narrowApboxPad = getComputedStyle(apbox).paddingLeft;
      const narrowJumpLeft = getComputedStyle(jumpBtn).left;
      return {
        viewportWidth: window.innerWidth,
        wideGutter,
        wideApboxGutter,
        wideJumpLeft,
        narrowGutter,
        narrowApboxGutter,
        narrowApboxGuide,
        narrowApboxPad,
        narrowJumpLeft,
      };
    });
    assert.equal(containerCheck.viewportWidth, 1440, "viewport remains wide during @container narrow test");
    assert.equal(containerCheck.wideGutter, "44px", "wide #convo uses 44px gutter");
    assert.equal(containerCheck.wideApboxGutter, "44px", "wide #apbox uses 44px gutter");
    assert.equal(containerCheck.wideJumpLeft, "52px", "wide .d-jump-btn aligns to 44px + 8px");
    assert.equal(containerCheck.narrowGutter, "38px", "narrow #convo (<= 560px) uses @container 38px tuck-in");
    assert.equal(containerCheck.narrowApboxGutter, "38px", "narrow #apbox tucks to 38px gutter");
    assert.equal(containerCheck.narrowApboxGuide, "33px", "narrow #apbox aligns hairline guide to 33px");
    assert.equal(containerCheck.narrowApboxPad, "38px", "narrow #apbox padding-left tucks to 38px");
    assert.equal(containerCheck.narrowJumpLeft, "46px", "narrow .d-jump-btn shifts to 38px + 8px");

    if (shotsDir) {
      await page.evaluate(() => { if (window.WsEdgeBadges) window.WsEdgeBadges.closePopover(); });
      await nextFrames(page, 2);
      await page.locator("#convo-frame").screenshot({ path: path.join(shotsDir, "live-narrow-wbonly-dark.png") });
    }

    // 9. Normal mode leaves .d-turn & .d-optb-inline-strip untouched by Option B.
    const normalCheck = await page.evaluate(() => {
      document.getElementById("convo-frame").style.width = "760px";
      document.documentElement.removeAttribute("data-wb-only");
      if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
      const closedTurn = document.querySelector("details.d-turn:not([open]):not(.d-turn-has-fail):not([data-wb-clustered])");
      const strip = closedTurn ? closedTurn.querySelector(".d-optb-inline-strip") : null;
      return {
        turnDisplay: closedTurn ? getComputedStyle(closedTurn).display : "",
        summaryDisplay: closedTurn ? getComputedStyle(closedTurn.querySelector("summary")).display : "",
        stripHiddenOrNone: !strip || strip.hidden || getComputedStyle(strip).display === "none",
      };
    });
    assert.equal(normalCheck.turnDisplay, "block", "Normal mode .d-turn stays block");
    assert.equal(normalCheck.summaryDisplay, "grid", "Normal mode .d-turn summary stays grid");
    assert.equal(normalCheck.stripHiddenOrNone, true, "Normal mode hides Option B inline strip");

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

    // 10. :root[data-compact="1"] suppresses all edge badges & gutter completely.
    const compactCheck = await page.evaluate(() => {
      document.documentElement.setAttribute("data-compact", "1");
      if (window.WsEdgeBadges) window.WsEdgeBadges.sync();
      const conv = document.querySelector("#convo .centries");
      return {
        anchors: document.querySelectorAll("[data-edge-anchor], [data-edge-track]").length,
        paddingLeft: parseFloat(getComputedStyle(conv).paddingLeft) || 0,
      };
    });
    assert.equal(compactCheck.anchors, 0, "compact mode removes all left-edge anchors/tracks");
    assert.ok(compactCheck.paddingLeft < 30, `compact mode removes left-edge gutter padding (got ${compactCheck.paddingLeft}px)`);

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
            turn.querySelectorAll("[data-edge-anchor], [data-edge-track], .d-optb-inline-strip, [data-wb-clone]").forEach((el) => el.remove());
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
            const anchor = turn.previousElementSibling?.matches("[data-edge-anchor]") ? turn.previousElementSibling : null;
            const decorations = [...(anchor ? [anchor] : []), ...turn.querySelectorAll("[data-edge-track], .d-edge-cluster, .d-edge-badge")];
            if (anchor) decorations.push(...anchor.querySelectorAll(".d-edge-cluster, .d-edge-badge"));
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
          assert.equal(baseline.geometry.summaryHeight, 28, "summary has stable 28px geometry");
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
      const prev = mailRow ? mailRow.previousElementSibling : null;
      const btn = (prev && prev.querySelector(".d-edge-cluster")) || (mailRow && mailRow.querySelector(".d-edge-cluster"));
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
