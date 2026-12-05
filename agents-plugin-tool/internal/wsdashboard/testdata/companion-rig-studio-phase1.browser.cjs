"use strict";
const assert = require("node:assert/strict");

async function phase1Regressions(page, {capture}) {
  const measure = () => page.evaluate(() => {
    const rect = id => { const r = document.getElementById(id).getBoundingClientRect(); return {x:r.x, y:r.y, w:r.width, h:r.height}; };
    const canvas = document.querySelector("#studioCanvas");
    return {vp:rect("vp"), drawer:rect("studioDrawer"), row:rect("studioInspectorPane"),
      canvas:[canvas.width,canvas.height], overflow:document.documentElement.scrollWidth-innerWidth};
  });
  assert.equal(await page.locator("#studioInspectorPane").isVisible(), false);
  for (const theme of ["dark","light"]) {
    await page.evaluate(theme => {
      document.documentElement.dataset.theme = theme;
      window.WsCompanion._rigStudio.stage.setTheme(theme);
    }, theme);
    const before = await measure();
    await capture(page, "phase1-"+theme+"-collapsed");
    await page.locator("#btnInspectorToggle").click();
    await page.waitForFunction(old => document.querySelector("#studioCanvas").width < old,
      before.canvas[0]);
    const after = await measure();
    assert.ok(after.vp.w < before.vp.w, JSON.stringify({before,after}));
    assert.deepEqual(after.drawer, before.drawer, "Inspector affects viewport width only");
    assert.ok(after.row.x >= after.vp.x+after.vp.w, JSON.stringify(after));
    assert.ok(after.overflow <= 1, JSON.stringify(after));
    assert.equal(await page.locator("#btnInspectorToggle").getAttribute("aria-expanded"),"true");
    assert.equal(await page.locator("#studioInspectorProperties #inspBody").count(),1);
    assert.equal(await page.locator("#btnPhase2Tools").isDisabled(),true);
    await capture(page,"phase1-"+theme+"-expanded");
    await page.locator("#btnInspectorClose").click();
    await page.waitForFunction(old => document.querySelector("#studioCanvas").width === old, before.canvas[0]);
  }
  for (const preset of ["full","upper","face","lhand","rhand"]) {
    const button = page.locator('[data-cam-preset="'+preset+'"]'); await button.click();
    assert.equal(await button.getAttribute("aria-pressed"),"true");
    const camera = await page.evaluate(()=>window.WsCompanion._rigStudio.stage.getCameraState());
    assert.equal(camera.preset,preset); assert.ok([...camera.position,...camera.target].every(Number.isFinite));
    assert.ok(camera.position[2]>camera.target[2]);
    if (preset === "full") {
      const fit = await page.evaluate(() => {
        const S=window.WsCompanion._rigStudio, p=S.stage.getHumanoidFramingPoints(), c=S.stage.getCameraState();
        const vp=document.getElementById("vp").getBoundingClientRect(), bottom=document.getElementById("segProp").getBoundingClientRect().bottom;
        const top=vp.y+vp.height*(1-(p.max[1]-c.target[1])/((c.position[2]-p.max[2])*Math.tan(26*Math.PI/360)))/2;
        return {top, chromeBottom:bottom};
      });
      assert.ok(fit.top >= fit.chromeBottom,JSON.stringify(fit));
      await capture(page,"phase1-full-body");
    }
  }
  await page.locator("#btnCamReset").click();
  assert.equal(await page.evaluate(()=>window.WsCompanion._rigStudio.stage.getCameraState().preset),"reset");
  await page.locator("#btnGridToggle").click();
  assert.equal(await page.locator("#btnGridToggle").getAttribute("aria-pressed"),"false");
  assert.equal(await page.evaluate(()=>window.WsCompanion._rigStudio.stage.isGridVisible()),false);
  await page.locator("#btnGridToggle").click();
  await page.locator('[data-xform-mode="translate"]').click();
  await page.locator('[data-xform-space="world"]').click();
  assert.equal(await page.locator('[data-xform-space="world"]').getAttribute("aria-pressed"),"true");
  await page.locator("#btnGridToggle").focus(); await page.keyboard.press("e");
  assert.equal(await page.locator('[data-xform-mode="rotate"]').getAttribute("aria-pressed"),"true");
  await page.locator('[data-xform-space="local"]').click();
  // Pose and capture are separate reserved callbacks; they must never send AI turns.
  const posts = []; const watch = request => { if (request.method()==="POST") posts.push(request.url()); };
  page.on("request",watch);
  for (const id of ["btnPoseReset","btnPoseMirror","btnPoseCopy","btnPosePaste","btnQuadCapture"]) await page.locator("#"+id).click();
  page.off("request",watch);
  assert.ok(posts.every(url=>url.endsWith("/api/companion/studio/context")),JSON.stringify(posts));
  await page.evaluate(()=>{document.documentElement.dataset.theme="dark";window.WsCompanion._rigStudio.stage.setTheme("dark");});
  console.log("PASS Phase 1: Dark/Light collapsed+expanded Inspector, full-width Timeline, ResizeObserver, cameras/grid, independent reserved actions");
}
module.exports = {phase1Regressions};
