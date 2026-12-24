import fs from "node:fs";
import os from "node:os";
import path from "node:path";

export function createAdvancedScenarios({ opt, inst, assert, sleep, until, makeContext, openDev }) {
  return [
  {
    name: "sandbox",
    about: "the inner frame keeps storage, cookies, form posts, window.open, alert, and downloads, and cannot navigate the top level",
    async run(t) {
      await t.open();
      const card = await openDev(t, "/sandbox");
      const up = t.fx.up;
      let f = await t.inner(card, "/sandbox");
      const out = () => f.locator("#out").textContent();
      await f.locator("#store").click();
      await until("the store probe", async () => (await out()).includes("store=kept"));
      await f.locator("#cookie").click();
      await until("the cookie probe", async () => /cookie=.*fixture_js=yum/.test(await out()));
      assert((await out()).includes("fixture_srv=1"), `the server's Set-Cookie did not stick: ${await out()}`);
      // alert
      const d0 = t.dialogs.length;
      await f.locator("#alert").click();
      await until("the alert", async () => t.dialogs.length > d0 && (await out()).includes("alert=returned"), 4000);
      assert(t.dialogs[d0] === "fixture alert", `the dialog said ${t.dialogs[d0]}`);
      // window.open escapes the sandbox and keeps the proxy origin's storage.
      const tab = await t.newTab(() => f.locator("#popup").click());
      await until("the popup's page", () => tab.locator("#p").count());
      const ptext = await tab.locator("#p").textContent();
      assert(ptext === "popup opened, storage=kept", `the popup says ${ptext}`);
      assert(new URL(tab.url()).port === new URL(f.url()).port, `the popup opened ${tab.url()}`);
      await tab.close();
      // download
      const dl = t.page.waitForEvent("download", { timeout: 6000 });
      await f.locator("#dl").click();
      const got = await dl;
      assert(got.suggestedFilename() === "fixture.txt", `the download is ${got.suggestedFilename()}`);
      // the top level stays
      const url = t.page.url(), esc0 = up.hit("GET /escaped");
      await f.locator("#top").click();
      await sleep(1200);
      assert(t.page.url() === url, `the page navigated the top level to ${t.page.url()}`);
      assert(up.hit("GET /escaped") === esc0, "the top navigation reached the server");
      const topSays = (await out()).split("\n").find((l) => l.startsWith("top="));
      // storage after a card reload
      f = await t.swap(card, () => card.locator('.bc-acts button[title="Reload"]').click(), "/sandbox");
      const state = await f.locator("#state").textContent();
      assert(state.includes("stored=kept") && state.includes("fixture_js=yum") && state.includes("fixture_srv=1"), `after a reload the page holds ${state}`);
      // form post
      await f.locator("#submit").click();
      const g = await t.inner(card, "/echo");
      const echo = await g.locator("#echo").textContent();
      assert(/body=msg=hello form/.test(echo), `the form post echoed ${echo}`);
      assert(/cookie=.*fixture_js=yum/.test(echo) && /fixture_srv=1/.test(echo), `the form post carried cookies ${echo}`);
      assert(echo.includes(`origin=http://127.0.0.1:${up.port}`), `the form post's Origin reached the server as ${echo}`);
      console.log(`  (top navigation attempt: ${topSays || "no result line"})`);
    },
  },
  {
    name: "refusal",
    about: "a registration refusal shows in the card: the daemon's own port, and a full listener registry (16)",
    async run(t) {
      await t.open();
      // The daemon's own port, typed into "+ Web".
      const card = await t.plusWeb(`127.0.0.1:${t.fx.dport()}/`);
      const note = card.locator(".wc-note[role=alert]");
      await until("the refusal note", async () => !(await note.isHidden()) && (await note.textContent()).length > 0);
      const text = await note.textContent();
      assert(text === `The page could not be opened: port ${t.fx.dport()} is the dashboard's own`, `the note says ${text}`);
      assert(await card.locator("iframe.wc-frame").isHidden(), "the refused card still shows its frame");
      await t.closeWebCards();
      // A full registry: register targets until the route answers 503, then
      // "+ Web" one more. Each is a dev target on an unused port; its
      // listener starts at registration.
      const answers = await t.session.evaluate(async (rid) => {
        const out = [];
        for (let i = 0; i < 20; i++) {
          const r = await fetch(`/s/${rid}/web`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ url: `http://127.0.0.1:${41000 + i}/` }) });
          out.push(r.status);
          if (r.status === 503) break;
        }
        return out;
      }, t.fx.rid);
      assert(answers[answers.length - 1] === 503, `the registry never filled: ${answers.join(" ")}`);
      const full = (await t.plusWeb("127.0.0.1:41999/")).locator(".wc-note[role=alert]");
      await until("the cap note", async () => !(await full.isHidden()) && (await full.textContent()).length > 0);
      const ft = await full.textContent();
      assert(/at most 16 web card targets/.test(ft), `the cap note says ${ft}`);
      console.log(`  (registrations before the cap: ${answers.filter((s) => s === 200).length} took, then ${answers[answers.length - 1]})`);
      // Free the listeners for the scenarios after this one.
      await t.fx.restart();
    },
  },
  {
    name: "restart",
    about: "a static card comes back after a daemon restart: the page reload re-registers its path",
    async run(t) {
      await t.open();
      await t.plusWeb("site/app.html");
      await t.ready(t.card());
      await t.inner(t.card(), "/app.html");
      await t.fx.restart();
      t.posts.length = 0;
      await t.reload();
      await until("the restored card", async () => (await t.count()) === 1, 15000);
      await t.ready(t.card());
      const f = await t.inner(t.card(), "/app.html");
      assert(await f.locator("#static-title").count(), "the restored static card does not show its page");
      assert(t.posts.includes(`/s/${t.fx.rid}/web`), `the restored card did not register again: ${t.posts.join(", ")}`);
      // A card left open across the restart re-registers on its own.
      await t.fx.restart();
      t.posts.length = 0;
      await t.swap(t.card(), () => t.card().locator('.bc-acts button[title="Reload"]').click(), "/app.html");
      assert(t.posts.includes(`/s/${t.fx.rid}/web`), "the reload after a restart did not register again");
      // A dev card left open across a restart: moving it to another page on
      // the same server loads the wrapper under its old id, which answers
      // 404; the card registers again once and shows the page.
      await t.closeWebCards();
      const dev = await openDev(t, "/");
      await t.fx.restart();
      t.posts.length = 0;
      await dev.locator(".wc-url").fill(`http://127.0.0.1:${t.fx.up.port}/errors`);
      await t.swap(dev, () => dev.locator(".wc-url").press("Enter"), "/errors");
      assert(t.posts.filter((p) => p === `/s/${t.fx.rid}/web`).length === 1, `the stale wrapper did not register again exactly once: ${t.posts.join(", ")}`);
      assert(await dev.locator(".wc-note").isHidden(), "the re-registered card shows a note");
    },
  },
  {
    name: "heartbeat",
    about: "the wrapper's heartbeat finding its id gone after a restart makes the card register again",
    async run(t) {
      // A fake clock in every frame of this context, so the wrapper's
      // minute-long heartbeat interval can be run forward.
      await t.context.clock.install();
      await t.open();
      const dev = await openDev(t, "/");
      await t.fx.restart();
      t.posts.length = 0;
      await t.page.clock.runFor(61000);
      await until("a heartbeat and a new registration", () => t.posts.includes(`/s/${t.fx.rid}/web`), 8000);
      const beats = t.posts.filter((p) => p.endsWith("/beat")).length;
      assert(beats >= 1, `no heartbeat was posted: ${t.posts.join(", ")}`);
      await t.page.clock.runFor(1000);
      await t.ready(dev);
      await t.inner(dev, "/");
    },
  },
  {
    name: "send",
    about: "a message with a pick and a console chip is held with its picks and consoles, as the daemon stored it",
    async run(t) {
      await t.open();
      const card = await openDev(t, "/errors");
      const f = await t.inner(card, "/errors");
      await until("the badge", async () => (await card.locator(".wc-badge").textContent()) === "3", 6000);
      await card.locator(".bc-acts .wc-att").click();
      await until("the console chip", async () => (await t.session.locator("#cchips .cchip").count()) === 1);
      await card.locator(".bc-acts .wc-pick").click();
      const tb = await f.locator("#err-title").boundingBox();
      await t.page.mouse.move(tb.x + 5, tb.y + 5);
      await t.page.mouse.click(tb.x + 5, tb.y + 5);
      await until("the pick chip", async () => (await t.session.locator("#cchips .pchip").count()) === 1);
      // The draft keeps the chips across a session-page reload.
      await sleep(1200);
      await t.reload();
      await until("the restored draft's chips", async () => (await t.session.locator("#cchips .pchip").count()) === 1 && (await t.session.locator("#cchips .cchip").count()) === 1, 10000);
      await t.session.fill("#ctext", "Please look at the picked heading and the errors");
      await t.session.click("#csend");
      await until("the composer to clear", async () => (await t.session.locator("#cchips .achip").count()) === 0, 8000);
      const held = t.session.locator(".hchips");
      await until("the held message's chips", async () => (await held.locator(".pchip").count()) >= 1 && (await held.locator(".cchip").count()) >= 1, 8000);
      assert((await held.locator(".pchip b").last().textContent()) === "#err-title", "the held pick chip names another selector");
      // The daemon's own store of the held entry, in this instance's cache.
      const files = [];
      const walk = (d) => { for (const e of fs.readdirSync(d, { withFileTypes: true })) { const p = path.join(d, e.name); if (e.isDirectory()) walk(p); else if (e.name.endsWith(".json")) files.push(p); } };
      walk(path.join(inst.env.WS_CACHE_HOME, "dashboard", "sessions", t.fx.rid));
      const entry = files.map((p) => { try { return JSON.parse(fs.readFileSync(p, "utf8")); } catch { return null; } }).find((v) => v && Array.isArray(v.picks));
      assert(entry, `no stored entry with picks among ${files.map((p) => path.basename(p)).join(", ")}`);
      assert(entry.picks.length === 1 && entry.picks[0].selector === "#err-title" && entry.picks[0].url === `http://127.0.0.1:${t.fx.up.port}/errors`, `the stored picks ${JSON.stringify(entry.picks)}`);
      assert(Array.isArray(entry.consoles) && entry.consoles.length === 1 && entry.consoles[0].lines.length === 3, `the stored consoles ${JSON.stringify(entry.consoles)}`);
      console.log(`  (stored entry: ${JSON.stringify({ picks: entry.picks, consoles: entry.consoles.map((c) => ({ url: c.url, lines: c.lines.length })) })})`);
      // A cancel gives the held message back to the composer, chips included.
      await t.session.locator(".msg.held .hcancel").last().click();
      await until("the cancelled message's chips back in the composer", async () => (await t.session.locator("#cchips .pchip").count()) === 1 && (await t.session.locator("#cchips .cchip").count()) === 1, 8000);
      const back = await t.session.locator("#cchips .cchip").getAttribute("title");
      assert(back.split("\n").length === 4, `the returned console chip holds ${JSON.stringify(back)}`);
    },
  },
  {
    name: "look",
    about: "LOOK captures, light and dark: the card with HMR active, an active pick highlight, the composer with a wb:pick and a wb:console chip beside the error badge",
    async run(t0, browser) {
      const out = opt.shots || fs.mkdtempSync(path.join(os.tmpdir(), "webcard-headless-shots-"));
      fs.mkdirSync(out, { recursive: true });
      const shots = [];
      const snap = async (loc, name) => {
        const file = path.join(out, name);
        await loc.screenshot({ path: file, animations: "disabled" });
        shots.push(file);
      };
      for (const theme of ["light", "dark"]) {
        // Each theme in a context of its own color scheme: the topic frames
        // follow the page's theme only through its own switch.
        const t = await makeContext(browser, t0.fx, { viewport: { width: 1500, height: 1000 }, colorScheme: theme });
        try {
          await t.open();
          const card = await openDev(t, "/");
          const f = await t.inner(card, "/");
          await until("HMR connected", () => f.evaluate(() => document.getElementById("hmr").textContent === "HMR connected"));
          t.fx.up.push({ type: "update", text: `Hot update applied (${theme})` });
          await until("the update", () => f.evaluate((s) => document.getElementById("hmr-text").textContent === s, `Hot update applied (${theme})`));
          await sleep(200);
          await snap(card, `web-card-hmr-${theme}.png`);
          await card.locator(".bc-acts .wc-pick").click();
          const hb = await f.locator("#headline").boundingBox();
          await t.page.mouse.move(hb.x + 20, hb.y + hb.height / 2);
          await sleep(250);
          await snap(card, `web-card-pick-${theme}.png`);
          await t.page.mouse.click(hb.x + 20, hb.y + hb.height / 2);
          await t.session.locator('#composer [data-wsc-kind="pick"]').waitFor({ state: "attached", timeout: 5000 });
          // The errors page: attach, then two more errors so the badge shows
          // beside the chips.
          await card.locator(".wc-url").fill(`http://127.0.0.1:${t.fx.up.port}/errors`);
          await t.swap(card, () => card.locator(".wc-url").press("Enter"), "/errors");
          const badge = card.locator(".wc-badge");
          await until("the badge", async () => (await badge.textContent()) === "3", 6000);
          await card.locator(".bc-acts .wc-att").click();
          await t.session.locator('#composer [data-wsc-kind="console"]').waitFor({ state: "attached", timeout: 5000 });
          const g = await t.inner(card, "/errors");
          await g.locator("#more").click();
          await g.locator("#more").click();
          await until("the badge again", async () => !(await badge.isHidden()) && (await badge.textContent()) === "2", 4000);
          await t.page.mouse.move(2, 2);
          await t.session.locator("#composer .wsc-editor").press("End");
          await t.page.keyboard.type("Why does this heading log errors?");
          await sleep(200);
          await snap(t.session.locator("#composer"), `composer-chips-${theme}.png`);
          await snap(t.page, `page-card-and-composer-${theme}.png`);
        } finally {
          await t.context.close();
        }
      }
      for (const f of shots) assert(fs.statSync(f).size > 2000, `${f} is empty`);
      console.log(shots.map((f) => `  ${f}`).join("\n"));
    },
  },
  ];
}
