import assert from "node:assert/strict";
import test from "node:test";
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import { css } from "./ui-styles.ts";

test("mounting Remote Chat styles preserves the surrounding light dashboard palette", async (t) => {
  const modulePath = process.env.WS_PLAYWRIGHT_MODULE;
  if (!modulePath) { t.skip("WS_PLAYWRIGHT_MODULE enables Chromium palette regression"); return; }
  const { chromium } = createRequire(import.meta.url)(modulePath);
  const browser = await chromium.launch({ headless: true });
  t.after(() => browser.close());
  const page = await browser.newPage();
  await page.setContent('<html data-theme="light"><body><main class="rc-root">Remote Chat</main></body></html>');
  await page.addStyleTag({ content: readFileSync(new URL("../../../internal/wswhiteboard/assets/page.css", import.meta.url), "utf8") });
  const palette = () => page.evaluate(() => {
    const style = getComputedStyle(document.documentElement);
    return ["--wb-bg", "--wb-fg", "--bg", "--fg"].map(key => style.getPropertyValue(key).trim());
  });
  const before = await palette();
  await page.addStyleTag({ content: css });
  assert.deepEqual(await palette(), before);
  assert.equal(await page.locator(".rc-root").evaluate((node: Element) => getComputedStyle(node).getPropertyValue("--wb-fg").trim()), "#1b1d21");
  await page.locator(".rc-root").evaluate((node: Element) => node.remove());
  assert.deepEqual(await palette(), before);
});
