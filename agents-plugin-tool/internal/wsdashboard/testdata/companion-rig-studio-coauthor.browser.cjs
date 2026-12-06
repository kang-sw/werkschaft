"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const readline = require("node:readline");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);
let seq = 0;
const pending = new Map();
const input = readline.createInterface({ input: process.stdin });
input.on("line", line => {
  const ack = JSON.parse(line), entry = pending.get(ack.id);
  if (entry) { pending.delete(ack.id); entry(ack); }
});
function host(data) {
  return new Promise(resolve => { const id = ++seq; pending.set(id, resolve); console.log("QA " + JSON.stringify({ id, ...data })); });
}
async function ready(page, id) {
  await page.waitForFunction(id => {
    const state = window.WsRigStudio?.getState();
    return state?.packId === id && window.WsRigStudio.getStageDebug()?.ready && window.WsRigStudio.getStageDebug().renderCount >= 3;
  }, id, { timeout: 45000 });
}
async function selected(page, key) {
  await page.evaluate(key => window.WsCompanion._rigStudio.selectClip(key), key);
}
async function doc(page) {
  return page.evaluate(() => window.WsCompanion._rigStudio.getSelectedItem().clip);
}
async function flush(page) { await page.evaluate(() => window.WsRigStudio.saveAllDirty()); }
async function shot(page, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name + ".png") });
}
(async () => {
  const browser = await chromium.launch({ headless: true, args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"] });
  const errors = [], csp = [], puts = [], avatar = [];
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: "dark" });
  const page = await context.newPage();
  page.on("pageerror", error => errors.push(error.message));
  page.on("console", event => { if (/Content Security Policy|Refused to frame/.test(event.text())) csp.push(event.text()); });
  page.on("request", req => {
    if (req.method() === "PUT") puts.push({ url: req.url(), body: req.postDataJSON(), etag: req.headers()["if-match"] });
    if (/model\.vrm/.test(req.url())) avatar.push(req.url());
  });
  try {
    await page.goto(base + "/companion/studio?pack=official");
    await ready(page, "official");
    assert.equal(await page.locator("#studioForkBanner").isVisible(), true);
    const original = await page.evaluate(async () => {
      const s = window.WsCompanion._rigStudio.state;
      return (await fetch("/api/companion/packs/official/pack.json?rev=" + s.rev)).text();
    });
    await page.locator("#studioFork").click();
    await page.waitForFunction(() => window.WsRigStudio.getState().packId !== "official");
    const pack = await page.evaluate(() => window.WsRigStudio.getState().packId);
    await ready(page, pack);
    assert.equal(await page.locator("#studioForkBanner").isVisible(), false);
    const source = await page.evaluate(async () => {
      const { packs } = await (await fetch("/api/companion/packs")).json();
      return (await fetch("/api/companion/packs/official/pack.json?rev=" + packs.find(p => p.id === "official").rev)).text();
    });
    assert.equal(source, original, "fork must leave source manifest intact");
    assert.equal(await page.locator("#studioLibrary button").count(), await page.evaluate(() => window.WsRigStudioBoot.stdRefs.length));
    await page.locator("#studioExplorer > summary").click();
    await page.locator("#studioLibrary").getByRole("button", { name: "phone_check", exact: true }).click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.getSelectedItem()?.stdRef === "std:motion/phone_check");
    assert.equal(await page.locator(".rsa-chip").first().isDisabled(), true);
    await page.locator("#studioUnpack").click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.state.selectedKey === "phone_check");
    const allResponse = page.waitForResponse(response => response.url().endsWith("/clips-v2/unpack") && response.request().postDataJSON()?.all);
    await page.locator("#studioUnpackAll").click();
    const all = await (await allResponse).json();
    await page.waitForFunction(keys => keys.every(key => window.WsCompanion._rigStudio.state.items.has(key)), all.unpacked);
    await selected(page, "phone_check");
    await page.evaluate(async () => {
      const s = window.WsCompanion._rigStudio.state;
      const manifest = await (await fetch("/api/companion/packs/" + s.packInfo.id + "/pack.json?rev=" + s.rev)).json();
      if (!manifest.clips_v2.actions.every(entry => entry.expose === false)) throw new Error("unpack must default expose:false");
    });
    await page.locator('#w2Lanes .w2-dia[data-at="0.42"][data-lane="ik"]').click();
    assert.equal(await page.evaluate(() => window.WsRigStudio.getState().playTime), 0.42);
    await page.locator("#btnInspectorToggle").click();
    await page.locator("#w2ActiveNow").waitFor({ state: "visible" });
    await page.waitForFunction(() => document.querySelector("#w2AnList .w2-row"));
    assert.equal(await page.locator("#studioInspectorProperties > :first-child").getAttribute("id"), "w2ActiveNow");
    assert.equal(await page.locator("#w2ActiveNow input, #w2ActiveNow select, #w2ActiveNow textarea").count(), 0);
    const activeBefore = await page.evaluate(() => {
      const item = window.WsCompanion._rigStudio.getSelectedItem();
      return { clip: JSON.stringify(item.clip), dirty: !!item.dirty };
    });
    await page.locator("#w2Snap30").click();
    await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio;
      S.state.playTime = S.state.v2Total = .6; S.evaluateCurrentPose(); S.author.time();
    });
    await page.locator('#w2AnList .w2-row[data-lane="ik"] .w2-at[data-at="0.42"]').first().click();
    assert.equal(await page.evaluate(() => window.WsRigStudio.getState().playTime), .42);
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.author.getSelection().cueKey.atS), .42);
    await page.locator('#w2AnFilter [data-f="handles"]').click();
    assert.ok(await page.locator("#w2AnList .w2-row").evaluateAll(rows =>
      rows.every(row => ["ik", "look", "head", "motion"].includes(row.dataset.lane))));
    await page.locator('#w2AnFilter [data-f="all"]').click();
    for (const theme of ["dark", "light"]) {
      await page.evaluate(theme => document.documentElement.dataset.theme = theme, theme);
      assert.ok(await page.locator("#w2ActiveNow").evaluate(card => {
        const box = card.getBoundingClientRect();
        return card.scrollWidth <= card.clientWidth + 1 && [...card.querySelectorAll("button:not([hidden])")]
          .every(button => { const b = button.getBoundingClientRect(); return !b.width || b.right <= box.right + 1; });
      }), "Active Now fits the narrow inspector in " + theme);
      assert.ok(await page.locator("#w2Why.editable").evaluate(why => {
        const style = getComputedStyle(why);
        return style.backgroundColor !== "rgba(0, 0, 0, 0)" &&
          style.color === getComputedStyle(document.querySelector(".w2-chip.authored")).color;
      }), "authored summary and chips share a visible semantic color in " + theme);
      await shot(page, "active-now-" + theme);
    }
    await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
    assert.deepEqual(await page.evaluate(() => {
      const item = window.WsCompanion._rigStudio.getSelectedItem();
      return { clip: JSON.stringify(item.clip), dirty: !!item.dirty };
    }), activeBefore, "Active Now navigation and filters do not mutate or dirty the clip");
    const propCue = page.locator(".rsa-cue").filter({ has: page.locator(".rsa-cue-title", { hasText: /^prop/ }) }).first();
    const propChev = propCue.locator(".rsa-cue-chev");
    const propWrap = propCue.locator(".rsa-chip-wrap");
    assert.equal(await propChev.getAttribute("aria-expanded"), "false");
    assert.equal((await propChev.textContent()).trim(), "▸");
    assert.equal(await propWrap.isVisible(), false);
    const rowBox = await propCue.locator(".rsa-cue-row").boundingBox();
    assert.ok(rowBox && rowBox.height <= 40, "collapsed compact cue row stays single-line");
    await page.locator("#studioAuthoringBone").selectOption("head");
    await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.getSelectedAuthorBone() === "head");
    await propCue.locator(".rsa-cue-summary").click();
    assert.equal(await page.evaluate(() => {
      const d = window.WsRigStudio.getStageDebug();
      return d.selectedBone === null && d.attachedGizmo !== null;
    }), true, "clicking collapsed cue row immediately selects stage gizmo");
    assert.equal(await propCue.evaluate(node => node.classList.contains("rsa-cue-active")), true);
    assert.equal(await propChev.getAttribute("aria-expanded"), "false");
    await propChev.click();
    assert.equal(await propChev.getAttribute("aria-expanded"), "true");
    assert.equal((await propChev.textContent()).trim(), "▾");
    assert.equal(await propWrap.isVisible(), true);
    await page.locator("#studioAuthoringAutoKey").check();
    const before = await doc(page);
    // First non-at numeric leaf in the selected cue group; pointer drag is cumulative.
    const chip = propCue.locator(".rsa-chip").first();
    await chip.waitFor();
    const box = await chip.boundingBox(), count = puts.length;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 + 24, box.y + box.height / 2, { steps: 6 });
    assert.equal(puts.length, count, "no PUT during pointer drag");
    await page.mouse.up();
    const edited = await doc(page);
    assert.notDeepEqual(edited, before);
    assert.deepEqual(edited.loop, before.loop);
    assert.deepEqual(edited.steps.filter(s => s[0] === "mark"), before.steps.filter(s => s[0] === "mark"));
    assert.equal(await propChev.getAttribute("aria-expanded"), "true", "expansion survives numeric drag edit");
    await flush(page);
    assert.match(puts.at(-1).url, /\/clips-v2\/phone_check$/);
    assert.deepEqual(Object.keys(puts.at(-1).body).sort(), ["clip", "entry"]);
    await page.locator("#btnUndo").click();
    assert.deepEqual(await doc(page), before);
    assert.equal(await propChev.getAttribute("aria-expanded"), "true", "expansion survives undo");
    await page.locator("#btnRedo").click();
    assert.deepEqual(await doc(page), edited);
    assert.equal(await propChev.getAttribute("aria-expanded"), "true", "expansion survives redo");
    await flush(page);
    await page.frameLocator("#studioChat").locator("#ctext").waitFor({ state: "attached", timeout: 30000 });
    assert.match(await page.locator("#studioChat").getAttribute("src"), /studio=1/);
    const chat = page.frames().find(frame => /studio=1/.test(frame.url()));
    assert.ok(chat, "real Studio session frame");
    await chat.evaluate(() => {
      window.__studioAcks = [];
      window.addEventListener("message", event => {
        if (event.data?.wsCompanionCompact === "before-send-ack") window.__studioAcks.push(event.data);
      });
    });
    const rejectSave = async route => route.fulfill({ status: rejectedStatus, contentType: "application/json", body: JSON.stringify({ error: "fixture conflict " + rejectedStatus }) });
    let rejectedStatus = 409;
    await page.route("**/clips-v2/phone_check", rejectSave);
    for (const status of [409, 412]) {
      rejectedStatus = status;
      const draft = "Keep this Studio draft after " + status;
      await chat.locator("#ctext + .wsc-editor").fill(draft);
      const bubbles = await chat.locator(".msg.user[data-entry]").count();
      await chip.focus(); await chip.press("ArrowRight");
      assert.equal(await propChev.getAttribute("aria-expanded"), "true");
      await chat.locator("#csend").focus();
      await chat.locator("#csend").press("Enter");
      await chat.waitForFunction(count => window.__studioAcks.length >= count, status === 409 ? 1 : 2);
      assert.equal(await chat.locator("#ctext").inputValue(), draft, "failed save keeps composer draft");
      assert.equal(await chat.evaluate(() => window.__studioAcks.at(-1).ok), false);
      assert.equal(await chat.locator(".msg.user[data-entry]").count(), bubbles, "failed gate creates no outbox bubble");
      assert.match(await page.locator("#studioBanner").textContent(), /Pack changed on disk|fixture conflict/);
    }
    await page.unroute("**/clips-v2/phone_check", rejectSave);
    await page.locator("#studioAuthoringAutoKey").uncheck();
    await flush(page);
    await chat.locator("#ctext + .wsc-editor").fill("");
    const savedEdit = await doc(page);
    await page.evaluate(() => {
      const s = window.WsCompanion._rigStudio;
      s.state.playTime = 1.25; s.state.v2Total = 17.25;
      s.evaluateCurrentPose();
    });
    const orbit = await page.evaluate(() => window.WsRigStudio.getStageDebug().orbit);
    const avatarCount = avatar.length;
    const agent = structuredClone(savedEdit);
    agent.steps.push(["at", agent.dur || 5], ["expr", "happy", 0.7]);
    const ack = await host({ op: "agent", pack, key: "phone_check", raw: JSON.stringify(agent) });
    assert.equal(ack.error, undefined);
    await page.waitForFunction(expected => JSON.stringify(window.WsCompanion._rigStudio.getSelectedItem().clip) === expected, JSON.stringify(agent));
    const clocks = await page.evaluate(() => {
      const s = window.WsCompanion._rigStudio.state; return [s.playTime, s.v2Total];
    });
    assert.deepEqual(clocks, [1.25, 17.25]);
    assert.deepEqual(await page.evaluate(() => window.WsRigStudio.getStageDebug().orbit), orbit);
    assert.equal(avatar.length, avatarCount);
    await page.locator("#btnUndo").click();
    assert.deepEqual(await doc(page), savedEdit);
    await page.locator("#btnRedo").click();
    assert.deepEqual(await doc(page), agent);
    await flush(page);
    const bad = await host({ op: "agent", pack, key: "phone_check", raw: "{bad agent JSON" });
    assert.ok(bad.error);
    await page.waitForFunction(() => window.WsCompanion._rigStudio.getSelectedItem().diskInvalid);
    const invalidRev = await page.evaluate(() => window.WsCompanion._rigStudio.state.rev);
    assert.equal(await page.locator("#studioBanner").isVisible(), true);
    assert.deepEqual(await doc(page), agent, "invalid bytes retain last valid pose");
    await page.locator("#btnUndo").click();
    await flush(page);
    assert.equal(puts.at(-1).etag, '"' + invalidRev + '"');
    await page.waitForFunction(() => !window.WsCompanion._rigStudio.getSelectedItem().diskInvalid);
    const fresh = { schema: "ws-companion-clip/v2", key: "agent_new", dur: 2, steps: [["at", 0], ["expr", "happy", 0.2]] };
    assert.equal((await host({ op: "agent", pack, key: "agent_new", raw: JSON.stringify(fresh) })).error, undefined);
    await page.waitForFunction(() => window.WsCompanion._rigStudio.state.items.has("agent_new"));
    assert.equal(avatar.length, avatarCount);
    await selected(page, "agent_new");
    const rawSource = page.locator("#v2SourceArea");
    await page.locator("#btnDrawerMore").click();
    await page.locator("#v2SourceBtn").click();
    await rawSource.fill(JSON.stringify({ ...fresh, dur: 3, loop: [0, 3] }));
    await page.getByRole("button", { name: "Validate & Apply", exact: true }).click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.getSelectedItem().clip.dur === 3);
    await flush(page);
    assert.equal(puts.at(-1).body.entry.duration_s, 3);
    assert.equal(puts.at(-1).body.entry.loop, true);
    const entry = await page.evaluate(async () => {
      const s = window.WsCompanion._rigStudio.state;
      const manifest = await (await fetch("/api/companion/packs/" + s.packInfo.id + "/pack.json?rev=" + s.rev)).json();
      return manifest.clips_v2.actions.find(entry => entry.key === "agent_new");
    });
    assert.equal(entry.duration_s, 3); assert.equal(entry.loop, true); assert.equal(entry.expose, false);
    await selected(page, "phone_check");
    await page.locator('#w2Lanes .w2-dia[data-at="0.42"][data-lane="ik"]').click();
    assert.equal(await page.evaluate(() => window.WsRigStudio.getState().playTime), 0.42);
    await page.mouse.move(300, 150);
    await chat.waitForFunction(() => !document.querySelector(".wstoast"), null, { timeout: 10000 });
    await shot(page, "actual-1440");
    await page.setViewportSize({ width: 1280, height: 900 });
    await shot(page, "actual-1280-split");
    await page.locator("#studioChatCollapse").click();
    assert.equal(await page.locator("#studioChat").isVisible(), false);
    await page.locator("#studioChatToggle").click();
    assert.equal(await page.locator("#studioChat").isVisible(), true);
    await page.goto(base + "/companion/studio?pack=coauthor0");
    await ready(page, "coauthor0");
    assert.equal(await page.evaluate(() => window.WsRigStudio.getStageDebug().isVrm0), true);
    await page.frameLocator("#studioChat").locator("#ctext").waitFor({ state: "attached" });
    assert.match(await page.locator("#studioChat").getAttribute("src"), /studiovrm0.*studio=1/);
    await shot(page, "actual-vrm0");
    assert.deepEqual(csp, [], "chat must be embeddable under real CSP");
    assert.deepEqual(errors, [], "browser page errors");
    console.log("PASS fork/std inventory/unpack+all/expose:false/chip-drag/undo-redo/v2-save/409+412-retained-draft/real-SSE/clocks-orbit/error-ETag-repair/new-agent-clip/manifest-metadata/iframe-CSP/layouts/VRM0+1");
  } catch (error) {
    console.error("DIAG", JSON.stringify({ state: await page.evaluate(() => ({state: window.WsRigStudio?.getState(),stage:window.WsRigStudio?.getStageDebug(),banner:document.getElementById("studioBannerText")?.textContent})).catch(() => null), errors, csp, puts: puts.slice(-3) }));
    await shot(page, "failure");
    throw error;
  } finally { await browser.close(); input.close(); process.stdin.unref(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
