"use strict";
const assert = require("node:assert/strict");

/** Runs against the Go fixture's converted, local v2 clip and real VRM stage. */
async function phase2Regressions(page, {capture}) {
  const json = () => page.evaluate(() => JSON.stringify(window.WsCompanion._rigStudio.getSelectedItem().clip));
  const draft = () => page.evaluate(() => window.WsCompanion._rigStudio.author.getDraftPoseState());
  const setNumber = async (id, value) => {
    await page.locator("#" + id).fill(String(value));
    await page.locator("#" + id).press("Tab");
  };
  const inspector = page.locator("#studioAuthoringInspector");
  // The drawer header owns the only Key and Lock; the Inspector shows a read-only badge.
  const keyButton = page.locator("#btnAddKey"), lockButton = page.locator("#btnLockKey");
  assert.equal(await page.locator('[data-action="key"]').count(), 1);
  assert.equal(await page.locator('[data-action="lock"]').count(), 1);
  assert.equal(await page.locator("#studioAuthoringTimeline").count(), 0);
  assert.equal((await draft()).auto_key, false, "Auto-Key starts OFF");
  await page.locator("#btnInspectorToggle").click();
  await inspector.waitFor();
  const options = await page.locator("#studioAuthoringBone option").evaluateAll(nodes =>
    nodes.map(node => ({name:node.value, disabled:node.disabled})));
  assert.equal(options.length, 56, "55 bones plus full-pose deselection");
  assert.equal(options[0].name, "");
  assert.equal(options.find(option => option.name === "head").disabled, false);
  await page.locator("#studioAuthoringBone").selectOption("head");
  await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.getSelectedAuthorBone() === "head");
  const original = await json();
  const loop = await page.evaluate(() => window.WsCompanion._rigStudio.getSelectedItem().clip.loop);
  for (const [axis, value] of [[0,12],[1,-7],[2,9]]) await setNumber("studioAuthoring-rotation-" + axis, value);
  assert.equal((await draft()).dirty, true);
  assert.equal(await json(), original, "XYZ edits preview without changing persisted clip under Auto-Key OFF");
  assert.equal(await inspector.locator(".rsa-authoring-dirty").isVisible(), true);
  await keyButton.click();
  await page.waitForFunction(() => !window.WsCompanion._rigStudio.author.getDraftPoseState().dirty);
  const committed = await json();
  assert.notEqual(committed, original);
  await page.locator("#btnUndo").click();
  await page.waitForFunction(before => JSON.stringify(window.WsCompanion._rigStudio.getSelectedItem().clip) === before, original);
  await page.locator("#btnRedo").click();
  await page.waitForFunction(after => JSON.stringify(window.WsCompanion._rigStudio.getSelectedItem().clip) === after, committed);

  await lockButton.click();
  assert.equal(await lockButton.getAttribute("aria-pressed"), "true");
  assert.equal(await page.locator("#studioLockBadge").evaluate(el => el.classList.contains("rs-locked")), true);
  assert.equal(await keyButton.isDisabled(), true);
  for (const action of ["duplicate","delete"]) assert.equal(await inspector.locator('[data-action="'+action+'"]').isDisabled(), true);
  assert.equal(await page.locator("#studioAuthoring-rotation-0").isDisabled(), true);
  // Even an injected click at the listener boundary cannot bypass the lock guard.
  await inspector.locator('[data-action="delete"]').dispatchEvent("click");
  assert.equal(await json(), committed);
  assert.equal(await inspector.locator(".rsa-authoring-notice").isVisible(), true);
  await lockButton.click();
  assert.equal(await lockButton.getAttribute("aria-pressed"), "false");
  assert.equal(await page.locator("#studioLockBadge").evaluate(el => el.classList.contains("rs-locked")), false);

  await setNumber("studioAuthoring-rotation-0", 23);
  assert.equal((await draft()).dirty, true);
  if (await page.locator("#btnCompact").getAttribute("aria-pressed") !== "true") await page.locator("#btnCompact").click();
  const track = await page.locator("#track").boundingBox();
  await page.mouse.click(track.x + track.width * .71, track.y + 2);
  await page.waitForFunction(() => !window.WsCompanion._rigStudio.author.getDraftPoseState().dirty);
  assert.equal(await json(), committed, "seeking discards the draft without mutating clip JSON");
  assert.deepEqual(await page.evaluate(() => window.WsCompanion._rigStudio.getSelectedItem().clip.loop), loop);
  assert.equal(await page.locator("#studioAuthoringEasing option").count(), 7);
  const selectedAt = await page.evaluate(() => {
    const S = window.WsCompanion._rigStudio;
    return Math.max(...S.getSelectedItem().clip.steps.filter(step => step[0] === "at" && step[1] <= S.state.playTime).map(step => step[1]));
  });
  assert.equal(Number(await page.locator("#studioAuthoringRetime").inputValue()), selectedAt, "retime shows the selected key timestamp, not scrub time");

  // Native change fires during blur after the track's pointerdown has sought.
  await page.locator('#lane [data-at="0"]').click();
  await page.locator("#studioAuthoring-rotation-0").fill("31");
  const pendingTrack = await page.locator("#track").boundingBox();
  await page.mouse.click(pendingTrack.x + pendingTrack.width * .71, pendingTrack.y + 2);
  assert.equal((await draft()).dirty, false, "pending numeric blur cannot reanchor the old edit after seeking");
  assert.equal(await json(), committed);

  for (const theme of ["dark","light"]) {
    await page.evaluate(theme => {
      document.documentElement.dataset.theme = theme; window.WsCompanion._rigStudio.stage.setTheme(theme);
    }, theme);
    for (const width of [1440,1120]) {
      await page.setViewportSize({width,height:900});
      const bounds = await page.evaluate(() => {
        const vp=document.getElementById("vp").getBoundingClientRect();
        const toolbar=document.getElementById("studioViewportToolbar").getBoundingClientRect();
        const pip=document.getElementById("pipCard").getBoundingClientRect();
        const buttons=[...document.querySelectorAll("#studioViewportToolbar button")].filter(button => button.getBoundingClientRect().width);
        const clipped=buttons.filter(button => {
          const r=button.getBoundingClientRect();
          return r.left < vp.left-1 || r.right > vp.right+1 || r.top < toolbar.top-1 || r.bottom > toolbar.bottom+1;
        }).map(button=>button.id || button.textContent);
        const bar=document.querySelector("#studioDrawer .rs-drawer-bar").getBoundingClientRect();
        const barClipped=[...document.querySelectorAll("#studioDrawer .rs-drawer-bar button")].filter(button => {
          const r=button.getBoundingClientRect();
          return r.width && (r.left < bar.left-1 || r.right > bar.right+1 || r.top < bar.top-1 || r.bottom > bar.bottom+1);
        }).map(button=>button.id || button.textContent);
        const track=document.getElementById("track").getBoundingClientRect();
        const markers=[...document.querySelectorAll("#lane .rsa-marker")].filter(m => {
          const r=m.getBoundingClientRect(); return r.left < track.left-1 || r.right > track.right+1;
        }).map(m=>m.dataset.at);
        return {clipped,barClipped,markers,barHeight:bar.height,toolbarHeight:toolbar.height,toolbarBottom:toolbar.bottom,pipTop:pip.top,overflow:document.documentElement.scrollWidth-innerWidth};
      });
      // Drawer header: one 40px row; keyframe labels stay inside the inset track.
      assert.deepEqual(bounds.barClipped, [], JSON.stringify({theme,width,bounds}));
      assert.ok(Math.abs(bounds.barHeight-40)<=1, JSON.stringify({theme,width,bounds}));
      assert.deepEqual(bounds.markers, [], JSON.stringify({theme,width,bounds}));
      // Single 40px row: every control stays inside the bar and the viewport.
      assert.deepEqual(bounds.clipped, [], JSON.stringify({theme,width,bounds}));
      assert.ok(Math.abs(bounds.toolbarHeight-40)<=1, JSON.stringify({theme,width,bounds}));
      assert.ok(bounds.overflow<=1, JSON.stringify({theme,width,bounds}));
      assert.ok(bounds.pipTop>=bounds.toolbarBottom, JSON.stringify({theme,width,bounds}));
      await capture(page,"phase2-"+theme+"-"+width+"-expanded");
    }
  }
  // A keyframe click keeps the Inspector closed; the explicit toggle opens it.
  await page.setViewportSize({width:1280,height:800});
  await page.evaluate(() => {
    document.documentElement.dataset.theme="dark"; window.WsCompanion._rigStudio.stage.setTheme("dark");
  });
  await page.locator("#btnInspectorClose").click();
  await page.locator("#studioInspectorPane").waitFor({state:"hidden"});
  const drawerHeight = (await page.locator("#studioDrawer").boundingBox()).height;
  await page.locator('#lane [data-at="0"]').click();
  assert.equal(await page.locator("#studioInspectorPane").evaluate(n => n.hidden), true, "keyframe keeps Inspector closed");
  assert.equal(await page.locator("#btnInspectorToggle").getAttribute("aria-expanded"), "false");
  assert.equal(await page.evaluate(() => window.WsRigStudio.getState().playTime), 0);
  await page.locator("#btnInspectorToggle").click();
  await page.locator("#studioInspectorPane").waitFor();
  assert.equal((await page.locator("#studioDrawer").boundingBox()).height, drawerHeight, "Inspector opens beside the viewport");
  await page.locator("#btnDrawerMore").click();
  await page.locator("#popTimelineMore").waitFor();
  await capture(page,"phase2-dark-1280-keyframe-inspector-more");
  await page.keyboard.press("Escape");
  await page.locator("#popTimelineMore").waitFor({state:"hidden"});
  await page.setViewportSize({width:1440,height:900});
  await page.evaluate(() => {
    document.documentElement.dataset.theme="dark"; window.WsCompanion._rigStudio.stage.setTheme("dark");
  });
  await page.locator("#studioAuthoringBone").selectOption("");
  await page.locator('#lane [data-at="0"]').click();
  await page.locator("#btnInspectorClose").click();
  await page.waitForFunction(() => {
    const canvas = document.querySelector("#studioCanvas");
    return canvas.width === Math.round(canvas.clientWidth * Math.min(devicePixelRatio, 2));
  });
  console.log("PASS Phase 2: Auto-Key OFF, 55 bone options, XYZ draft without clip mutation, Key commit, classic undo/redo, independent Lock guards, seek discards draft, seven easings, loop preserved, Dark/Light 1440/1120 expanded toolbar bounds");
}
module.exports = {phase2Regressions};
