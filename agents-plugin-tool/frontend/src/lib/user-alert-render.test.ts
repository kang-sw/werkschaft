import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";

// Matches the repository's opt-in Chromium acceptance lane; uses real compiled
// modules and production theme styles, including computed flex geometry.
const playwrightModule = process.env.WS_PLAYWRIGHT_MODULE;
test("Option B mounted alert DOM, layout, interaction and OS forwarding", {
  skip: !playwrightModule && "set WS_PLAYWRIGHT_MODULE for Chromium acceptance",
}, async () => {
  const { chromium } = createRequire(import.meta.url)(playwrightModule!);
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1000, height: 800 } });
    const css = [
      "../../../internal/wswhiteboard/assets/page.css",
      "../../../internal/wsdashboard/assets/dashboard.css",
      "../../../internal/wsdashboard/assets/dashboard-status.css",
      "../../../internal/wsdashboard/assets/dashboard-user-alert.css",
    ]
      .map(path => readFileSync(new URL(path, import.meta.url), "utf8")).join("\n");
    const bundle = readFileSync(new URL("../../../internal/wsdashboard/assets/generated/user-alert.mjs", import.meta.url), "utf8");
    await page.setContent('<html lang="ko"><head><style>' + css + '</style></head><body></body></html>');
    const moduleURL = "data:text/javascript;base64," + Buffer.from(bundle).toString("base64");
    await page.evaluate(`(async () => { window.alertModule = await import(${JSON.stringify(moduleURL)}); })()`);
    const cases = await page.evaluate(`(async () => {
      const check = (condition, message) => { if (!condition) throw new Error(message); };
      let cases = 0;
      for (const theme of ["dark", "light"]) {
        document.documentElement.dataset.theme = theme;
        for (const nativeOK of [true, false]) {
          const notices = [], browserNotices = [], navigated = [], posts = [];
          class NotificationStub {
            static permission = "granted";
            constructor(title, options) { browserNotices.push(options.body); }
            close() {}
          }
          const mounted = window.alertModule.mountUserAlerts({
            doc: document,
            translate: key => ({"js.alert.go":"세션 바로가기", "js.alert.dismiss":"닫기", "js.alert.alarm_label":"알람", "js.alert.normal_label":"알림"}[key] || key),
            navigate: (id, topic) => navigated.push([id, topic]),
            controllerOptions: {
              storage: null, locks: null, createChannel: () => null,
              isDocumentHidden: () => true,
              nativeNotify: () => ({ notify: (title, body) => { notices.push(body); return nativeOK; } }),
              browserNotification: () => NotificationStub,
              synthesizer: {playNormal() {}, playAlarm() {}, stop() {}, dispose() {}},
              fetchImpl: url => { posts.push(url); return Promise.resolve({ok:true}); },
            },
          });
          const branch = "impl/develop/" + "very-long-topic-".repeat(15);
          const alert = {alert_id:theme+nativeOK, reply_id:"session", title:"Review requested", message:"Tests passed", urgency:"alarm", topic:"review", created_at:new Date(Date.now()-120000).toISOString(), workspace:"repo", worktree:"worker", branch, session_label:"Lead", harness:"codex"};
          await mounted.receiveAlert(alert);
          await mounted.receiveAlert({...alert, alert_id:alert.alert_id+"normal", urgency:"normal", worktree:"repo"});
          await Promise.resolve();
          const cards = document.querySelectorAll(".d-ualert");
          check(cards.length === 2, "two-card stack");
          const alarm = cards[0], normal = cards[1];
          check(alarm.classList.contains("d-ualert-alarm") && !normal.classList.contains("d-ualert-alarm"), "urgency classes");
          check(!normal.querySelector(".d-ualert-address-worktree"), "identical worktree omitted");
          const header = alarm.querySelector(".d-ualert-header"), footer = alarm.querySelector(".d-ualert-actions");
          const time = header.querySelector("time"), close = header.querySelector(".d-ualert-dismiss"), jump = footer.querySelector(".d-ualert-go");
          check(time.textContent === "2분 전" && time.dateTime === alert.created_at, "localized relative time in header");
          check(close.textContent === "✕" && close.getAttribute("aria-label") === "닫기", "accessible icon close");
          const rect = element => element.getBoundingClientRect();
          check(rect(time).left > rect(header).left + rect(header).width/2 && rect(close).left >= rect(time).right, "time and close aligned top-right");
          check(getComputedStyle(close).borderWidth === "0px" && getComputedStyle(jump).borderWidth === "0px", "borderless buttons");
          check(getComputedStyle(jump).backgroundColor === "rgba(0, 0, 0, 0)", "jump transparent at rest");
          check(jump.firstChild.textContent === "세션 바로가기" && jump.lastChild.textContent === "↗" && jump.lastChild.getAttribute("aria-hidden") === "true", "localized jump label left of arrow");
          const address = footer.querySelector(".d-ualert-address");
          const full = "repo [worker] / " + branch + " · Lead";
          check(address.title === full, "full address tooltip");
          for (const [part, value] of [["workspace","repo"],["worktree","worker"],["branch",branch],["label","Lead"],["harness","codex"]]) {
            const el = address.querySelector(".d-ualert-address-"+part);
            check(el && el.textContent === value, "address part " + part);
            check(getComputedStyle(el).textOverflow === (part === "branch" ? "ellipsis" : "clip"), "only branch ellipsizes");
            if (part !== "branch") check(el.scrollWidth <= el.clientWidth, "fixed address segment intact " + part);
          }
          const branchEl = address.querySelector(".d-ualert-address-branch");
          check(branchEl.scrollWidth > branchEl.clientWidth, "long branch actually truncates");
          check(rect(address).right <= rect(jump).left && rect(jump).right <= rect(footer).right, "jump protected from address overflow");
          check(getComputedStyle(alarm).backgroundColor !== getComputedStyle(normal).backgroundColor, "alarm and normal tonal distinction");
          check(notices[0] === full+"\\nTests passed", "native body address prefix");
          check(nativeOK ? browserNotices.length === 0 : browserNotices[0] === full+"\\nTests passed", "browser fallback body address prefix");
          jump.click();
          check(JSON.stringify(navigated) === JSON.stringify([["session","review"]]), "jump navigates with topic");
          normal.querySelector(".d-ualert-dismiss").click();
          check(document.querySelectorAll(".d-ualert").length === 0 && posts.length === 2, "jump and close dismiss their cards");
          await mounted.receiveAlert({alert_id:"empty"+theme+nativeOK, reply_id:"session", title:"Empty", message:"", urgency:"normal"});
          const empty = document.querySelector(".d-ualert-address");
          check(empty.title === "" && empty.children.length === 0, "empty segments omit separators and worktree");
          mounted.dispose();
          cases++;
        }
      }
      return cases;
    })()`);
    assert.equal(cases, 4);
  } finally {
    await browser.close();
  }
});
