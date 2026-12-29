import fs from "node:fs";
import path from "node:path";
import { waitUntil } from "../../agents-plugin-tool/internal/wstestutil/js/testwait.mjs";

export function createCoreScenarios({ opt, assert, sleep, until, openDev }) {
  return [
  {
    name: "plus-web",
    about: '"+ Web" with a host:port opens a dev card on the proxied page (framing refusal stripped, HMR channel up, an update applied)',
    async run(t) {
      await t.open();
      const n0 = await t.count();
      const card = await openDev(t);
      assert((await t.count()) === n0 + 1, "no new web card");
      const f = await t.inner(card, "/");
      await until("the page's HMR channel", () => f.evaluate(() => document.getElementById("hmr").textContent === "HMR connected"));
      const wsOrigin = t.fx.up.seen.wsOrigin[t.fx.up.seen.wsOrigin.length - 1];
      assert(wsOrigin === `http://127.0.0.1:${t.fx.up.port}`, `the HMR upgrade reached the server with Origin ${wsOrigin}`);
      t.fx.up.push({ type: "update", text: "Hot update applied" });
      await until("the pushed update", () => f.evaluate(() => document.getElementById("hmr-text").textContent === "Hot update applied"));
      const stored = await t.stored();
      assert(stored.some((d) => d.url === `http://127.0.0.1:${t.fx.up.port}/`), `the card stored ${JSON.stringify(stored)}`);
      assert(!stored.some((d) => /\/web\//.test(JSON.stringify(d)) || d.id), "the card stored a proxy URL or an id");
      const proxyPort = +new URL(f.url()).port;
      assert(proxyPort && proxyPort !== t.fx.up.port && proxyPort !== t.fx.dport(), `the page is not on its own proxy origin (${f.url()})`);
    },
  },
  {
    name: "localhost-links",
    about: "a board link click on localhost, 127.0.0.1, and [::1] opens a web card; a link to the daemon's own port does not",
    async run(t) {
      await t.open();
      const P = t.fx.up.port;
      for (const [text, want] of [["on localhost", `http://localhost:${P}/`], ["on loopback four", `http://127.0.0.1:${P}/errors`], ["on loopback six", `http://[::1]:${P}/sandbox`]]) {
        const link = await t.boardLink(text);
        const card = await t.opened(() => link.click());
        if (want.includes("[::1]") && !t.fx.up.v6) {
          console.log("  (no [::1] on this machine: the [::1] card opened; its page is not checked)");
          continue;
        }
        await t.ready(card);
        const stored = await t.stored();
        assert(stored.some((d) => d.url === want), `the ${text} card stored ${JSON.stringify(stored)}, want ${want}`);
        const sub = await card.locator(".bc-sub").textContent();
        assert(sub === want, `the ${text} card's header names ${sub}`);
      }
      const n = await t.count();
      await (await t.boardLink("own port")).click();
      const items = await t.menu();
      await sleep(500);
      assert((await t.count()) === n, "a link to the daemon's own port opened a web card");
      assert(!items.includes("Open as web card"), `the own-port link's menu offers a web card: ${items.join(", ")}`);
      assert(items.includes("Open in new tab") || items.length > 0, `the own-port link's menu: ${items.join(", ")}`);
      await t.page.keyboard.press("Escape");
    },
  },
  {
    name: "localhost-viewer",
    about: "a session page viewed as localhost gets its proxy on localhost too, and its pick reaches the card",
    async run(t) {
      await t.open("localhost");
      const card = await openDev(t, "/");
      const f = await t.inner(card, "/");
      const u = new URL(f.url());
      assert(u.hostname === "localhost", `the localhost viewer's proxy page is on ${u.host}`);
      const pick = card.locator(".bc-acts .wc-pick");
      await pick.click();
      await waitUntil("the page to acknowledge pick mode", async () => await pick.getAttribute("aria-pressed") === "true");
      await f.locator("#headline").click({ position: { x: 5, y: 5 } });
      await waitUntil("the pick capsule", async () => (await t.capsules("pick").count()) === 1);
    },
  },
  {
    name: "narrow",
    about: "at a one-column width the card shows on the board tab and a pick still reaches the composer",
    contexts: [{ viewport: { width: 900, height: 900 } }],
    async run(t) {
      await t.open();
      const card = await openDev(t, "/");
      const cb = await card.boundingBox();
      assert(cb && cb.width > 300 && cb.height > 200, `the card is not shown: ${JSON.stringify(cb)}`);
      const f = await t.inner(card, "/");
      const pick = card.locator(".bc-acts .wc-pick");
      await pick.click();
      await waitUntil("the page to acknowledge pick mode", async () => await pick.getAttribute("aria-pressed") === "true");
      await f.locator("#headline").click({ position: { x: 5, y: 5 } });
      await waitUntil("the pick capsule", async () => (await t.capsules("pick").count()) === 1);
      const comp = await t.session.locator("#composer").boundingBox();
      t.note(`at 900px the composer is ${comp && comp.height > 0 ? "shown" : "hidden"} beside the card`);
      if (opt.shots) { fs.mkdirSync(opt.shots, { recursive: true }); await t.page.screenshot({ path: path.join(opt.shots, "narrow-900.png") }); }
    },
  },
  {
    name: "pick",
    about: "the pick toggle shows and hides the hover highlight; a click posts one pick and a wb:pick chip appears",
    async run(t) {
      await t.open();
      const card = await openDev(t);
      const f = await t.inner(card, "/");
      const pick = card.locator(".bc-acts .wc-pick");
      const box = () => f.evaluate(() => {
        const b = [...document.documentElement.children].find((e) => e.tagName === "DIV" && e.getAttribute("aria-hidden") === "true");
        if (!b) return null;
        const r = b.getBoundingClientRect(), s = getComputedStyle(b);
        return { display: s.display, w: Math.round(r.width), h: Math.round(r.height), x: Math.round(r.left), y: Math.round(r.top) };
      });
      const target = f.locator("#headline");
      const tb = await target.boundingBox();
      await pick.click();
      await until("aria-pressed true", async () => (await pick.getAttribute("aria-pressed")) === "true");
      await t.page.mouse.move(tb.x + 10, tb.y + tb.height / 2);
      const own = await f.evaluate(() => { const r = document.getElementById("headline").getBoundingClientRect(); return { w: Math.round(r.width), h: Math.round(r.height), x: Math.round(r.left), y: Math.round(r.top) }; });
      const b1 = await until("the hover highlight", async () => { const b = await box(); return b && b.display === "block" && b.w === own.w ? b : null; }, 4000);
      assert(b1.x === own.x && b1.y === own.y && b1.h === own.h, `the highlight ${JSON.stringify(b1)} is not over #headline ${JSON.stringify(own)}`);
      await pick.click();
      await until("aria-pressed false", async () => (await pick.getAttribute("aria-pressed")) === "false");
      assert(!(await box()), "the highlight stays after the toggle turned pick off");
      // Escape on the page's side ends pick mode (the page has the focus
      // once the pointer pressed into it; here the key goes to its frame).
      await pick.click();
      await until("pick on", async () => (await pick.getAttribute("aria-pressed")) === "true");
      await f.locator(".cta").focus();
      await t.page.keyboard.press("Escape");
      await until("Escape to end pick mode", async () => (await pick.getAttribute("aria-pressed")) === "false", 3000);
      assert(!(await box()), "the highlight stays after Escape");
      // Escape with the focus still on the card's toggle (where a click on
      // it leaves it).
      await pick.click();
      await until("pick on", async () => (await pick.getAttribute("aria-pressed")) === "true");
      await t.page.keyboard.press("Escape");
      await waitUntil("Escape on the pick toggle to end pick mode", async () => (await pick.getAttribute("aria-pressed")) === "false");
      const chips0 = await t.capsules("pick").count();
      await pick.click();
      await until("pick on again", async () => (await pick.getAttribute("aria-pressed")) === "true");
      const li = f.locator('[data-testid="beta-row"]');
      const lb = await li.boundingBox();
      await t.page.mouse.move(lb.x + 5, lb.y + lb.height / 2);
      await t.page.mouse.click(lb.x + 5, lb.y + lb.height / 2);
      await waitUntil("the pick capsule and completed pick mode", async () =>
        (await t.capsules("pick").count()) === chips0 + 1 && (await pick.getAttribute("aria-pressed")) === "false");
      const { pick: picked } = await t.capsulePayload("pick");
      assert(picked.selector === '[data-testid="beta-row"]', `the capsule's selector is ${picked.selector}`);
      assert(picked.url === `http://127.0.0.1:${t.fx.up.port}/` && picked.text === "Beta", `the pick capsule holds ${JSON.stringify(picked)}`);
      assert((await pick.getAttribute("aria-pressed")) === "false", "pick mode stays on after a pick");
      assert(!(await box()), "the highlight stays after a pick");
      // The picked click never reached the page: a second plain click lands.
      const cta = f.locator(".cta");
      await cta.click();
      assert((await t.capsules("pick").count()) === chips0 + 1, "a click outside pick mode posted a pick");
      // Rich capsules are removed atomically with Backspace at their end.
      await t.session.evaluate(() => {
        const field = document.getElementById("ctext"), row = field.wsc.ordered().filter((r) => r.kind === "pick").at(-1);
        field.focus();
        field.setSelectionRange(row.end, row.end);
      });
      await t.page.keyboard.press("Backspace");
      await waitUntil("the pick capsule to be removed", async () => (await t.capsules("pick").count()) === chips0);
    },
  },
  {
    name: "console",
    about: '"attach console errors" adds one wb:console chip with the ring\'s lines and resets the badge',
    async run(t) {
      await t.open();
      const card = await openDev(t, "/errors");
      const badge = card.locator(".bc-acts .wc-att .wc-badge");
      await until("the badge to count three errors", async () => !(await badge.isHidden()) && (await badge.textContent()) === "3", 6000);
      await card.locator(".bc-acts .wc-att").click();
      const chip = t.capsules("console");
      await waitUntil("the console capsule", async () => (await chip.count()) === 1);
      const { label, console: attached } = await t.capsulePayload("console");
      const lines = attached.lines;
      assert(label === "console ×3" && lines.length === 3, `the console capsule holds ${JSON.stringify({ label, lines })}`);
      assert(attached.url === `http://127.0.0.1:${t.fx.up.port}/errors`, `the capsule's url is ${attached.url}`);
      for (const want of ["fixture: console.error call", "fixture: thrown in a timer", "fixture: unhandled rejection"]) {
        assert(lines.some((l) => l.includes(want)), `no line holds "${want}": ${JSON.stringify(lines)}`);
      }
      assert(lines.some((l) => l.includes('{"code":42}')), `console.error's object argument is not shown: ${JSON.stringify(lines)}`);
      await until("the badge to reset", () => badge.isHidden(), 3000);
      // A second attach with nothing new adds no chip.
      await card.evaluate((element) => {
        const source = element.querySelector("iframe.wc-frame").contentWindow;
        window.__webConsoleReply = null;
        window.addEventListener("message", function observe(e) {
          if (e.source !== source || e.data?.wsWeb !== "console") return;
          window.removeEventListener("message", observe);
          window.__webConsoleReply = e.data.lines;
        });
      });
      await card.locator(".bc-acts .wc-att").click();
      await waitUntil("the second console response", () => t.session.evaluate(() => Array.isArray(window.__webConsoleReply)));
      assert(await t.session.evaluate(() => window.__webConsoleReply.length === 0), "the second attach returned errors again");
      assert((await chip.count()) === 1, "an attach with no errors added a chip");
      // A new error counts again.
      const f = await t.inner(card, "/errors");
      await f.locator("#more").click();
      await until("the badge to count one", async () => !(await badge.isHidden()) && (await badge.textContent()) === "1", 4000);
    },
  },
  {
    name: "same-document",
    about: "a hash change or a pushed route keeps the error badge and moves the card's record and address bar",
    async run(t) {
      await t.open();
      const card = await openDev(t, "/spa");
      const f = await t.inner(card, "/spa");
      const badge = card.locator(".wc-badge");
      await f.locator("#err").click();
      await f.locator("#err").click();
      await until("the badge to count two", async () => !(await badge.isHidden()) && (await badge.textContent()) === "2", 4000);
      const P = t.fx.up.port;
      await f.locator("#hash").click();
      await until("the record to follow the hash", async () => (await t.stored())[0].url === `http://127.0.0.1:${P}/spa#details`, 4000);
      await sleep(300);
      assert(!(await badge.isHidden()) && (await badge.textContent()) === "2", `after a hash change the badge shows ${(await badge.isHidden()) ? "nothing" : await badge.textContent()}, want 2 (the page still holds two errors)`);
      await f.locator("#push").click();
      await sleep(500);
      const bar = await card.locator(".wc-url").inputValue();
      const rec = (await t.stored())[0].url;
      assert(rec === `http://127.0.0.1:${P}/spa/route?tab=2` && bar === rec, `after a pushed route the record is ${rec} and the address bar ${bar}`);
      assert(!(await badge.isHidden()) && (await badge.textContent()) === "2", "after a pushed route the badge lost its count");
    },
  },
  {
    name: "open-tab",
    about: '"open in tab" opens the stored url for a dev card and the proxy URL for a static card',
    async run(t) {
      await t.open();
      const dev = await openDev(t, "/");
      let tab = await t.newTab(() => dev.locator(".bc-acts .wc-tab").click());
      assert(tab.url() === `http://127.0.0.1:${t.fx.up.port}/`, `the dev card's tab opened ${tab.url()}`);
      await tab.close();
      const st = await t.plusWeb("site/app.html");
      await t.ready(st);
      const f = await t.inner(st, "/app.html");
      tab = await t.newTab(() => st.locator(".bc-acts .wc-tab").click());
      assert(tab.url() === f.url(), `the static card's tab opened ${tab.url()}, want the proxy URL ${f.url()}`);
      assert(await tab.locator("#static-title").count(), "the static card's tab does not show the page");
      await tab.close();
    },
  },
  {
    name: "reload",
    about: "the reload action re-requests the page; a session-page reload restores the card from localStorage",
    async run(t) {
      await t.open();
      const card = await openDev(t, "/");
      const up = t.fx.up;
      const h0 = up.hit("GET /");
      await t.swap(card, () => card.locator('.bc-acts button[title="Reload"]').click(), "/");
      assert(up.hit("GET /") > h0, "the reload did not request the page again");
      const stored = await t.stored();
      assert(stored.length === 1 && stored[0].url === `http://127.0.0.1:${up.port}/`, `stored ${JSON.stringify(stored)}`);
      const h1 = up.hit("GET /");
      await t.reload();
      await until("the restored card", async () => (await t.count()) === 1, 15000);
      await t.ready(t.card());
      assert(up.hit("GET /") > h1, "the restored card did not load its page");
      const f = await t.inner(t.card(), "/");
      await until("the restored page's HMR channel", () => f.evaluate(() => document.getElementById("hmr").textContent === "HMR connected"));
      // The record follows the page the card shows: a page opened from the
      // address bar is the one a restore comes back to.
      const bar = t.card().locator(".wc-url");
      await bar.fill(`http://127.0.0.1:${up.port}/errors`);
      await t.swap(t.card(), () => bar.press("Enter"), "/errors");
      // Moves on the same server only move the wrapper; two in quick
      // succession (within the card's 150ms settle check) register nothing.
      t.posts.length = 0;
      for (const p of ["/", "/errors"]) {
        await bar.fill(`http://127.0.0.1:${up.port}${p}`);
        await t.swap(t.card(), () => bar.press("Enter"), p);
      }
      await sleep(600);
      assert(!t.posts.includes(`/s/${t.fx.rid}/web`), `quick moves on the same server registered again: ${t.posts.join(", ")}`);
      await until("the record to follow", async () => (await t.stored())[0].url === `http://127.0.0.1:${up.port}/errors`);
      await t.reload();
      await until("the restored card", async () => (await t.count()) === 1, 15000);
      await t.ready(t.card());
      await t.inner(t.card(), "/errors");
    },
  },
  {
    name: "static-entries",
    about: '"Open as web card" on an HTML file card and on an HTML file link, and a workspace path in "+ Web", open a static card',
    async run(t) {
      await t.open();
      const check = async (how) => {
        const card = t.card();
        await t.ready(card);
        const f = await t.inner(card, "/app.html");
        assert(await f.locator("#static-title").count(), `${how}: the static page is not shown`);
        const stored = await t.stored();
        assert(stored.some((d) => d.path === "site/app.html"), `${how}: stored ${JSON.stringify(stored)}`);
        const bg = await f.evaluate(() => getComputedStyle(document.body).backgroundColor);
        assert(bg === "rgb(255, 251, 234)", `${how}: the stylesheet beside the page did not load (${bg})`);
        await t.closeWebCards();
      };
      // The board's HTML file link: its menu offers the web card.
      await (await t.boardLink("site/app.html")).click();
      let items = await t.menu();
      assert(items.includes("Open as web card"), `the HTML file link's menu: ${items.join(", ")}`);
      await t.menuPick("Open as web card");
      await until("a web card", async () => (await t.count()) === 1);
      await check("the file link's menu");
      // The file card's action.
      await (await t.boardLink("site/app.html")).click();
      items = await t.menu();
      await t.menuPick("Preview");
      const fc = t.session.locator('.bcard:not([data-kind="web"])', { hasText: "app.html" }).last();
      await until("the file card", () => fc.count());
      const act = fc.locator('.bc-acts button[title="Open as web card"]');
      await until("the file card's web action", () => act.count());
      await act.click();
      await until("a web card", async () => (await t.count()) === 1);
      await check("the file card's action");
      // A workspace path typed into "+ Web".
      await t.plusWeb("site/app.html");
      await until("a web card", async () => (await t.count()) === 1);
      await check("a path in + Web");
      // A static card follows its links within the directory, and a dotfile
      // is not served.
      const card = await t.plusWeb("site/app.html");
      await t.ready(card);
      const f = await t.inner(card, "/app.html");
      await f.locator("#next").click();
      const g = await t.inner(card, "/next.html");
      assert(await g.locator("#next-title").count(), "the static page's link did not open next.html");
      const dot = await g.evaluate(async () => (await fetch("/.env")).status);
      assert(dot === 404, `the static listener served .env (HTTP ${dot})`);
      // A static page's pick and console blocks name its workspace path.
      await card.locator(".wc-url").fill("site/app.html");
      const h = await t.swap(card, () => card.locator(".wc-url").press("Enter"), "/app.html");
      const badge = card.locator(".wc-badge");
      await until("the static page's error badge", async () => (await badge.textContent()) === "1", 4000);
      await card.locator(".bc-acts .wc-att").click();
      await waitUntil("the static console capsule", async () => (await t.capsules("console").count()) === 1);
      const { console: attached } = await t.capsulePayload("console");
      assert(attached.url === "site/app.html" && attached.lines.length === 1 && attached.lines[0] === "static: a logged error",
        `the static console capsule holds ${JSON.stringify(attached)}`);
      const pick = card.locator(".bc-acts .wc-pick");
      await pick.click();
      await waitUntil("the page to acknowledge pick mode", async () => await pick.getAttribute("aria-pressed") === "true");
      await h.locator("#static-title").click({ position: { x: 5, y: 5 } });
      await waitUntil("the static pick capsule", async () => (await t.capsules("pick").count()) === 1);
      const { pick: picked } = await t.capsulePayload("pick");
      assert(picked.url === "site/app.html" && picked.selector === "#static-title", `the static pick capsule holds ${JSON.stringify(picked)}`);
    },
  },
  ];
}
