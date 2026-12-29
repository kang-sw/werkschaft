import { execFileSync } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { waitBudgetMs, waitUntil } from "../../agents-plugin-tool/internal/wstestutil/js/testwait.mjs";

export function createAdvancedScenarios({ opt, inst, assert, sleep, until, makeContext, openDev }) {
  return [
  {
    name: "outside-static",
    about: "outside folder and ignored dist mounts: isolated origins, wire cookies, cancel/confirm close, shared listener lifetime",
    async run(t, browser) {
      const dist = path.join(t.fx.proj, "dist"), ignore = path.join(t.fx.proj, ".gitignore");
      assert(!fs.existsSync(dist), "the isolated project's dist fixture already exists");
      const savedIgnore = fs.existsSync(ignore) ? fs.readFileSync(ignore) : null;
      const fixture = fs.mkdtempSync(path.join(inst.root, "outside-static-"));
      const outside = path.join(fixture, "site");
      const mounts = [], requests = [];
      let peer;
      const observe = (r) => {
        if (["/", "/probe.js", "/probe.css"].includes(new URL(r.url()).pathname)) requests.push(r);
      };
      t.page.on("request", observe);
      const cookieNames = (headers) => (headers.cookie || "").split(";").map((s) => s.trim().split("=")[0]);
      // Probe the actual TCP listener, connecting to its bound IPv4 loopback
      // address independently of *.localhost DNS. Only ECONNREFUSED proves
      // shutdown; HTTP 404, DNS errors and timeouts do not.
      const listenerOpen = (origin) => new Promise((resolve, reject) => {
        const socket = net.createConnection({ host: "127.0.0.1", port: Number(new URL(origin).port) });
        socket.setTimeout(waitBudgetMs(), () => {
          socket.destroy();
          reject(new Error("the fixture listener connection timed out"));
        });
        socket.once("connect", () => { socket.destroy(); resolve(true); });
        socket.once("error", (e) => {
          socket.destroy();
          if (e.code === "ECONNREFUSED") resolve(false);
          else reject(new Error("the fixture listener probe failed without ECONNREFUSED"));
        });
      });
      const seed = (dir, label) => {
        fs.mkdirSync(dir, { recursive: true });
        fs.writeFileSync(path.join(dir, "index.html"), '<!doctype html><html><head><meta charset="utf-8">' +
          '<link rel="stylesheet" href="./probe.css"></head><body><p id="site-ready">loading</p>' +
          '<script src="./probe.js"></script></body></html>');
        fs.writeFileSync(path.join(dir, "probe.css"), 'body { --webcard-fixture: ' + label + '; }');
        fs.writeFileSync(path.join(dir, "probe.js"), 'window.__staticFixture = "' + label + '";' +
          'document.getElementById("site-ready").textContent = "' + label + ' ready";');
        fs.writeFileSync(path.join(dir, "probe.json"), JSON.stringify({ site: label }));
      };
      const dialog = (view) => view.session.locator("dialog.ws-confirm[open]");
      const mount = async (view, target, label) => {
        const d0 = view.dialogs.length;
        const [response, card] = await Promise.all([
          view.page.waitForResponse((r) => r.request().method() === "POST" &&
            new URL(r.url()).pathname === '/s/' + view.fx.rid + '/web' &&
            r.request().postDataJSON()?.path === target),
          view.plusWeb(target),
        ]);
        assert(response.status() === 200, label + ": UI registration failed");
        const reg = await response.json(), mounted = { view, card, reg, released: false };
        mounts.push(mounted);
        assert(/^[a-f0-9]{24}$/.test(reg.id) && reg.kind === "static", label + ": invalid static registration");
        assert(typeof reg.card_instance_id === "string" && /^[A-Za-z0-9_-]{1,128}$/.test(reg.card_instance_id),
          label + ": missing instance lease");
        const u = new URL(reg.origin);
        const host = label === "outside" ? reg.id + ".localhost" : new URL(view.session.url()).hostname;
        assert(u.protocol === "http:" && Number(u.port) > 0 && Number(u.port) <= 65535 &&
          u.port !== String(view.fx.dport()) && u.port !== String(view.fx.up.port) &&
          u.origin === reg.origin && reg.origin_host === host && u.hostname === host &&
          reg.origin === 'http://' + host + ':' + u.port, label + ": incorrect full listener origin");
        assert(label === "outside" ? path.isAbsolute(reg.base) && path.resolve(reg.base) === outside :
          reg.base === "dist", label + ": incorrect mount base");
        assert(!(await dialog(view).count()), label + ": mounting opened a confirmation modal");
        await view.ready(card); // The injected web script, not merely wrapper load.
        const wrapper = await view.wrapper(card), wu = new URL(wrapper.url());
        assert(wu.origin === new URL(view.session.url()).origin &&
          wu.pathname === '/s/' + view.fx.rid + '/web/' + reg.id &&
          wu.searchParams.get("card_instance_id") === reg.card_instance_id &&
          wu.searchParams.get("origin") === reg.origin && wu.searchParams.get("p") === reg.path,
        label + ": wrapper lost the instance or pinned origin");
        const attrs = await wrapper.evaluate(() => ({
          proxy: document.documentElement.dataset.proxy,
          instance: document.documentElement.dataset.instance,
          beat: document.documentElement.dataset.beat,
        }));
        assert(attrs.proxy === reg.origin && attrs.instance === reg.card_instance_id &&
          attrs.beat === '/s/' + view.fx.rid + '/web/' + reg.id + '/beat',
        label + ": wrapper metadata differs from registration");
        const inner = await view.inner(card, "/");
        assert(inner.parentFrame() === wrapper && new URL(inner.url()).origin === reg.origin,
          label + ": inner page escaped its exact registered origin");
        await waitUntil(label + " fixture script readiness", () => inner.evaluate((name) =>
          window.__staticFixture === name && document.getElementById("site-ready")?.textContent === name + " ready", label));
        assert(await inner.evaluate(() => getComputedStyle(document.body).getPropertyValue("--webcard-fixture").trim()) === label,
          label + ": the actual static stylesheet did not load");
        assert(!(await dialog(view).count()) && view.dialogs.length === d0,
          label + ": mounting prompted instead of opening immediately");
        return mounted;
      };
      const cancelClose = async ({ view, card, reg }) => {
        const n = view.posts.filter((p) => p.endsWith("/unregister")).length;
        await card.locator(".bc-close").click();
        await dialog(view).waitFor({ state: "visible" });
        assert(await listenerOpen(reg.origin), "a close prompt stopped the listener before confirmation");
        await dialog(view).locator(".rdrow > button").first().click();
        await dialog(view).waitFor({ state: "detached" });
        // finish() restores the opener before resolving wsConfirm. The next
        // browser task observes the completed cancellation, not a delay guess.
        await waitUntil("the canceled card's close button regains focus", () =>
          card.locator(".bc-close").evaluate((el) => document.activeElement === el));
        assert(await card.count() === 1 && view.posts.filter((p) => p.endsWith("/unregister")).length === n,
          "canceling static close removed or unregistered the card");
        assert(await listenerOpen(reg.origin), "canceling static close stopped the listener");
      };
      const confirmClose = async (mounted) => {
        const { view, card, reg } = mounted;
        await card.locator(".bc-close").click();
        await dialog(view).waitFor({ state: "visible" });
        assert(await listenerOpen(reg.origin), "the listener stopped before confirmed close");
        const [response] = await Promise.all([
          view.page.waitForResponse((r) => r.request().method() === "POST" &&
            new URL(r.url()).pathname === '/s/' + view.fx.rid + '/web/' + reg.id + '/unregister' &&
            r.request().postDataJSON()?.card_instance_id === reg.card_instance_id),
          dialog(view).locator(".rdrow > button.danger").click(),
        ]);
        assert(response.status() === 204, "confirmed close did not unregister the exact instance");
        mounted.released = true;
        await card.waitFor({ state: "detached" });
        await dialog(view).waitFor({ state: "detached" });
      };
      try {
        seed(outside, "outside");
        seed(dist, "dist");
        fs.writeFileSync(ignore, Buffer.concat([savedIgnore || Buffer.alloc(0), Buffer.from("\n/dist/\n")]));
        try {
          execFileSync("git", ["check-ignore", "-q", "--", "dist/index.html"], {
            cwd: t.fx.proj, env: inst.env, stdio: "pipe", timeout: waitBudgetMs(),
          });
        } catch {
          throw new Error("the isolated dist fixture is not git-ignored");
        }
        assert(path.relative(t.fx.proj, outside).startsWith(".." + path.sep), "the outside fixture is inside the session root");

        // Host-only sentinel AND dashboard cookies exist on both loopback
        // hosts. Prove they are sent on real browser control requests before
        // asserting absence on the isolated document and its subresources.
        for (const [host, name] of [["localhost", "wc_probe_localhost"], ["127.0.0.1", "wc_probe_loopback"]]) {
          const url = 'http://' + host + ':' + t.fx.dport();
          await t.context.addCookies([
            { ...inst.cookie, url },
            { name, value: "fixture", url, sameSite: "Lax" },
          ]);
          const jar = await t.context.cookies(url);
          assert(jar.some((c) => c.name === name && c.domain === host) &&
            jar.some((c) => c.name === inst.cookie.name && c.domain === host && c.value === inst.cookie.value),
          "a loopback control lacks its host-only sentinel or dashboard cookie");
          const control = await t.context.newPage();
          try {
            const response = await control.goto(url + "/health");
            assert(response?.ok(), "a loopback cookie control request failed");
            const names = cookieNames(await response.request().allHeaders());
            assert(names.includes(name) && names.includes(inst.cookie.name), "a loopback control did not send its cookies");
          } finally {
            await control.close();
          }
        }

        await t.open();
        const outsideMount = await mount(t, outside, "outside");
        const distMount = await mount(t, "dist", "dist");
        // Request.headers() omits security headers such as Cookie. allHeaders()
        // reads the actual browser request, including cookies/HttpOnly cookies;
        // keep the values in memory and log only assertions/counts.
        for (const mounted of [outsideMount, distMount]) {
          const { reg } = mounted;
          for (const pathname of ["/", "/probe.js", "/probe.css"]) {
            await waitUntil("a static document or subresource network request", () => requests.some((r) => {
              const u = new URL(r.url());
              return u.origin === reg.origin && u.pathname === pathname;
            }));
            for (const r of requests.filter((r) => {
              const u = new URL(r.url());
              return u.origin === reg.origin && u.pathname === pathname;
            })) {
              const headers = await r.allHeaders();
              if (mounted === outsideMount) {
                assert(!headers.cookie && !headers.authorization, "an isolated static network request carried credentials");
              } else {
                const names = cookieNames(headers);
                assert(names.includes("wc_probe_loopback") && names.includes(inst.cookie.name),
                  "the in-root loopback control did not carry its dashboard-host cookies");
              }
            }
          }
        }
        t.note("wire cookies: both loopback controls sent cookies; isolated document, JS and CSS sent none");
        await cancelClose(outsideMount);
        await cancelClose(distMount);
        await confirmClose(distMount);
        await waitUntil("the in-root listener refuses connections after unregister", async () => !(await listenerOpen(distMount.reg.origin)));

        // Two independent tabs have distinct instance IDs but share the same
        // target listener. The surviving frame must still fetch without any
        // new registration after the other tab explicitly closes.
        peer = await makeContext(browser, t.fx);
        await peer.open();
        const shared = await mount(peer, outside, "outside");
        assert(shared.reg.id === outsideMount.reg.id && shared.reg.origin === outsideMount.reg.origin &&
          shared.reg.card_instance_id !== outsideMount.reg.card_instance_id, "the same target did not share distinct instance leases");
        await confirmClose(outsideMount);
        assert(await listenerOpen(shared.reg.origin), "the first unregister closed the shared listener");
        const survivor = await peer.inner(shared.card, "/");
        const registerPath = `/s/${t.fx.rid}/web`;
        const registrations = peer.posts.filter((p) => p === registerPath).length;
        const probe = await survivor.evaluate(async () => {
          const r = await fetch("./probe.json?surviving-instance", { cache: "no-store" });
          return { status: r.status, site: (await r.json()).site };
        });
        assert(probe.status === 200 && probe.site === "outside" &&
          peer.posts.filter((p) => p === registerPath).length === registrations,
          "the surviving frame could not fetch from the existing shared listener");
        await confirmClose(shared);
        await waitUntil("the outside listener refuses connections after the final unregister", async () => !(await listenerOpen(shared.reg.origin)));
        t.note("static close: cancel retained both mounts; first shared unregister retained service; final unregister refused TCP");
      } finally {
        t.page.off("request", observe);
        try {
          // On assertion failure release only this scenario's known modern
          // leases, so a subsequent named scenario starts without these mounts.
          for (const { view, reg, released } of mounts) {
            if (released) continue;
            const status = await view.session.evaluate(async ({ rid, id, instance }) =>
              (await fetch('/s/' + rid + '/web/' + id + '/unregister', {
                method: "POST", headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ card_instance_id: instance }),
              })).status, { rid: view.fx.rid, id: reg.id, instance: reg.card_instance_id });
            assert(status === 204 || status === 404, "fixture lease cleanup failed");
          }
        } finally {
          try {
            if (peer) await peer.context.close();
          } finally {
            fs.rmSync(fixture, { recursive: true, force: true });
            fs.rmSync(dist, { recursive: true, force: true });
            if (savedIgnore === null) fs.rmSync(ignore, { force: true });
            else fs.writeFileSync(ignore, savedIgnore);
          }
        }
      }
    },
  },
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
      const dashboard = await t.isolateDashboardReloads();
      await t.open();
      await t.plusWeb("site/app.html");
      await t.ready(t.card());
      await t.inner(t.card(), "/app.html");
      const registerPath = `/s/${t.fx.rid}/web`;
      const registrations = () => t.posts.filter((p) => p === registerPath).length;
      let verifyHeld = await dashboard.hold();
      t.posts.length = 0;
      await t.fx.restart();
      await verifyHeld();
      assert(registrations() === 0, "the static card registered before the explicit page reload");
      await t.reload();
      await waitUntil("the restored card", async () => (await t.count()) === 1);
      await t.ready(t.card());
      const f = await t.inner(t.card(), "/app.html");
      assert(await f.locator("#static-title").count(), "the restored static card does not show its page");
      assert(registrations() === 1, `the restored card did not register exactly once: ${t.posts.join(", ")}`);
      // Keep this session's old wrapper across the next reboot. Only the
      // unrelated dashboard boot-change reload is held. Reload the old
      // wrapper URL itself to exercise gone/retry, then the UI reload action.
      const staleStatic = t.card();
      const staleStaticPath = new URL((await t.wrapper(staleStatic)).url()).pathname;
      verifyHeld = await dashboard.hold();
      t.posts.length = 0;
      await t.fx.restart();
      await verifyHeld();
      assert(registrations() === 0, "the static wrapper recovered before its stale-ID reload");
      const [staleStaticReply, restored] = await Promise.all([
        t.page.waitForResponse((r) => r.request().method() === "GET" && new URL(r.url()).pathname === staleStaticPath),
        t.swap(staleStatic, () => staleStatic.locator("iframe.wc-frame").evaluate((f) => { f.src = f.src; }), "/app.html"),
      ]);
      assert(staleStaticReply.status() === 404, "the old static wrapper URL did not report a stale ID");
      assert(await restored.locator("#static-title").count(), "the stale static wrapper did not recover its page");
      assert(registrations() === 1, `the stale static wrapper did not register exactly once: ${t.posts.join(", ")}`);
      assert(await staleStatic.locator(".wc-note").isHidden(), "the recovered static card shows a note");
      t.posts.length = 0;
      await t.swap(staleStatic, () => staleStatic.locator('.bc-acts button[title="Reload"]').click(), "/app.html");
      assert(registrations() === 1, `the explicit static reload did not register exactly once: ${t.posts.join(", ")}`);
      // A dev card left open across a restart: moving it to another page on
      // the same server loads the wrapper under its old id, which answers
      // 404; the card registers again once and shows the page.
      await t.closeWebCards();
      const dev = await openDev(t, "/");
      const staleDevPath = new URL((await t.wrapper(dev)).url()).pathname;
      verifyHeld = await dashboard.hold();
      t.posts.length = 0;
      await t.fx.restart();
      await verifyHeld();
      assert(registrations() === 0, "the dev wrapper recovered before its stale-ID navigation");
      await dev.locator(".wc-url").fill(`http://127.0.0.1:${t.fx.up.port}/errors`);
      const [staleDevReply] = await Promise.all([
        t.page.waitForResponse((r) => r.request().method() === "GET" && new URL(r.url()).pathname === staleDevPath),
        t.swap(dev, () => dev.locator(".wc-url").press("Enter"), "/errors"),
      ]);
      assert(staleDevReply.status() === 404, "the old dev wrapper URL did not report a stale ID");
      assert(registrations() === 1, `the stale wrapper did not register again exactly once: ${t.posts.join(", ")}`);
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
      const dashboard = await t.isolateDashboardReloads();
      await t.open();
      const dev = await openDev(t, "/");
      const verifyHeld = await dashboard.hold();
      const wrapper = await t.wrapper(dev), staleBeat = new URL(wrapper.url()).pathname + "/beat";
      t.posts.length = 0;
      await t.fx.restart();
      const beatReply = t.page.waitForResponse((r) => r.request().method() === "POST" && new URL(r.url()).pathname === staleBeat);
      await t.page.clock.runFor(61000);
      assert((await beatReply).status() === 404, "the old wrapper's heartbeat did not report a stale ID");
      await verifyHeld();
      await waitUntil("a heartbeat and a new registration", () => t.posts.includes(`/s/${t.fx.rid}/web`));
      const beats = t.posts.filter((p) => p.endsWith("/beat")).length;
      assert(beats >= 1, `no heartbeat was posted: ${t.posts.join(", ")}`);
      await t.page.clock.runFor(1000);
      await t.ready(dev);
      await t.inner(dev, "/");
      assert(t.posts.filter((p) => p === `/s/${t.fx.rid}/web`).length === 1,
        `the heartbeat recovery did not register exactly once: ${t.posts.join(", ")}`);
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
