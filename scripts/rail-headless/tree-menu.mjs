import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";
import {
  COPY,
  MOCKUP,
  RENAME,
  assert,
  gammaLabels,
  kidsOf,
  makeContext,
  near,
  same,
  sleep,
  toasted,
  until,
} from "./harness.mjs";

export const TREE_MENU_SCENARIOS = [
  {
    name: "look",
    about: "LOOK captures: the rail column and the overlay rail, idle and hovered, beside the mockup's column A",
    contexts: [{ viewport: { width: 1700, height: 820 }, colorScheme: "dark" }],
    async run(t, browser) {
      const out = t.fx.shots || fs.mkdtempSync(path.join(os.tmpdir(), "rail-headless-shots-"));
      fs.mkdirSync(out, { recursive: true });
      const shots = [];
      async function snap(page, selector, name) {
        const file = path.join(out, name);
        await page.locator(selector).first().screenshot({ path: file, animations: "disabled" });
        shots.push(file);
      }
      await t.open("rail-f-1");
      await snap(t.page, "#rail", "rail-column-idle.png");
      await t.page.hover(`${t.sel("rail-a-03")} .rid`);
      await sleep(250);
      await snap(t.page, "#rail", "rail-column-hover.png");
      const o = await makeContext(browser, t.base, t.fx, { viewport: { width: 1200, height: 820 }, colorScheme: "dark" });
      try {
        await o.open("rail-f-1");
        await o.page.click("#railbtn");
        await until("the overlay rail", () => o.page.evaluate(() => document.documentElement.classList.contains("rail-open")));
        await sleep(400);
        await snap(o.page, "#rail", "rail-overlay-idle.png");
        await o.page.hover(`${o.sel("rail-a-03")} .rid`);
        await sleep(250);
        await snap(o.page, "#rail", "rail-overlay-hover.png");
      } finally {
        await o.context.close();
      }
      // The light scheme: the rail column, then the whole shell page (the
      // rail in the shell's document beside the framed session page).
      const l = await makeContext(browser, t.base, t.fx, { viewport: { width: 1700, height: 820 }, colorScheme: "light" });
      try {
        await l.open("rail-f-1");
        assert(await l.page.evaluate(() => document.documentElement.hasAttribute("data-shell") && !!document.querySelector("iframe.sframe.on") && !!document.getElementById("rlist")), "the rail is not in the iframe shell's document");
        await l.page.hover(`${l.sel("rail-a-03")} .rid`);
        await sleep(250);
        await snap(l.page, "#rail", "rail-column-hover-light.png");
        await snap(l.page, "body", "shell-light.png");
      } finally {
        await l.context.close();
      }
      await t.page.mouse.move(1600, 400);
      await sleep(250);
      await snap(t.page, "body", "shell-dark.png");
      if (fs.existsSync(MOCKUP)) {
        const m = await t.context.newPage();
        await m.setViewportSize({ width: 1100, height: 900 });
        await m.goto(pathToFileURL(MOCKUP).href);
        await snap(m, ".col.A", "mockup-A-idle.png");
        await m.click("#rmHv");
        await snap(m, ".col.A", "mockup-A-hover.png");
        await m.close();
      } else console.log(`  (no mockup at ${MOCKUP}; its captures are skipped)`);
      // One side-by-side sheet of every capture.
      const sheet = await t.context.newPage();
      await sheet.setViewportSize({ width: 2200, height: 900 });
      const imgs = shots.map((f) => `<figure style="margin:0"><figcaption style="font:12px system-ui;color:#ddd;margin:0 0 4px">${path.basename(f)}</figcaption><img src="data:image/png;base64,${fs.readFileSync(f).toString("base64")}"></figure>`).join("");
      await sheet.setContent(`<body style="margin:0;background:#3a3d44"><div id="s" style="display:flex;gap:18px;align-items:flex-start;padding:14px;width:max-content">${imgs}</div></body>`);
      const file = path.join(out, "look-side-by-side.png");
      await sheet.locator("#s").screenshot({ path: file });
      shots.push(file);
      await sheet.close();
      for (const f of shots) assert(fs.statSync(f).size > 1000, `${f} is empty`);
      console.log(shots.map((f) => `  ${f}`).join("\n"));
    },
  },
  {
    name: "tree",
    about: "a parent's middle attaches (outlined, no line), a line among the children reorders them at the child indent, a top-level line detaches; a collapsed parent rolls up a child's approval wait, its toggle and Left/Right fold it, a reload keeps the fold; TREE captures in the column and the overlay",
    contexts: [{ viewport: { width: 1700, height: 820 }, colorScheme: "dark" }],
    async run(t, browser) {
      const { page, fx } = t;
      await t.open("rail-g-main");
      for (const [k, l] of [["rail-g-main", "메인"], ["rail-g-exec", "EXEC"], ["rail-g-ui", "UI"]]) await t.relabel(k, l);
      await until("the labels in the rail", async () => { const n = await t.railNames(); return ["메인", "EXEC", "UI"].every((l) => n.includes(l)); });
      const [main, exec, ui, other] = ["rail-g-main", "rail-g-exec", "rail-g-ui", "rail-g-other"].map((k) => t.rid(k));
      const mainSel = t.sel("rail-g-main");
      // kids is the reply-ids shown under 메인; top the live top-level rows
      // of gamma's worktree; outlined the rows outlined as a drop's parent.
      const kids = () => page.evaluate((p) => [...document.querySelectorAll(`#rlist .rkids[data-parent="${p}"] > .rs`)].map((r) => r.getAttribute("data-rid")), main);
      const top = () => t.group("rail-g-other");
      const outlined = () => page.evaluate(() => [...document.querySelectorAll("#rlist .rs.rdkid")].map((r) => r.getAttribute("data-rid")));
      // drag presses key's grip with gamma's bar 100px below the list's top
      // (clear of the edge scroll), drags past the slop, and moves to y(box)
      // over the onto row; it answers what the drag shows there.
      const mid = (b) => b.y + b.height / 2, edge = (b) => b.y + 3;
      async function drag(key, onto, y) {
        await t.barAt(fx.dirs.gamma);
        const at = await t.press(key);
        await page.mouse.move(at.x, at.y + 8, { steps: 2 });
        assert(await t.dragging(), `${key}'s grip did not start a drag`);
        const box = await t.box(t.sel(onto));
        await page.mouse.move(at.x, y(box), { steps: 10 });
        return { box, line: await t.line(), hint: await t.hint(), outlined: await outlined() };
      }
      // drop releases the drag: ok holds at once (the shown drop) and
      // after the daemon's render lands (the layout op's rail swap).
      async function drop(what, ok) {
        const h0 = await t.railHash();
        await page.mouse.up();
        assert(await ok(), `the drop does not show ${what} at once`);
        assert((await outlined()).length === 0 && !(await t.line()), "the drop's outline or line outlived it");
        await until(`the daemon's render of ${what}`, async () => (await t.railHash()) !== h0 && (await ok()));
      }
      // snap captures the rail; held, as the pointer and focus leave it,
      // or else with no hover or focus on a row.
      const tree = [], out = t.fx.shots || fs.mkdtempSync(path.join(os.tmpdir(), "rail-headless-shots-"));
      fs.mkdirSync(out, { recursive: true });
      async function snap(p, name, held) {
        const file = path.join(out, name);
        if (!held) {
          await p.mouse.move(5, 5);
          await p.evaluate(() => document.activeElement && document.activeElement.blur());
          await sleep(250);
        }
        await p.locator("#rail").screenshot({ path: file, animations: "disabled" });
        tree.push(file);
      }
      // Attach by a parent's middle: 메인 outlined, no line, no hint.
      let s = await drag("rail-g-exec", "rail-g-main", mid);
      assert(same(s.outlined, [main]) && !s.line && !s.hint, `over 메인's middle: outlined ${s.outlined}, line ${JSON.stringify(s.line)}, hint "${s.hint}"`);
      await snap(page, "tree-column-attach-zone.png", true);
      await drop("EXEC under 메인", async () => same(await kids(), [exec]) && !(await top()).includes(exec));
      assert(await page.locator(`${mainSel} .kidtog`).count() === 1, "메인 shows no toggle once it has a child");
      s = await drag("rail-g-ui", "rail-g-main", mid);
      assert(same(s.outlined, [main]) && !s.line, `over 메인's middle: outlined ${s.outlined}, line ${JSON.stringify(s.line)}`);
      await drop("UI after EXEC under 메인", async () => same(await kids(), [exec, ui]));
      assert(await page.textContent(`${mainSel} .kidtog .kn`) === "2", "메인's toggle does not count two children");
      // A child is indented one step (16px) and shows no star.
      const ind = await page.evaluate(([p, k]) => {
        const L = document.getElementById("rlist").getBoundingClientRect().left;
        const hi = (r) => document.querySelector(`#rlist .rs[data-rid="${r}"] .hi`).getBoundingClientRect().left - L;
        return { parent: hi(p), kid: hi(k), star: !!document.querySelector(`#rlist .rs[data-rid="${k}"] .star`) };
      }, [main, exec]);
      near(ind.parent, 49, "메인's harness icon");
      near(ind.kid, 65, "a child's harness icon");
      assert(!ind.star, "a child shows a star");
      // Reorder the children: a line at the child indent, before EXEC.
      s = await drag("rail-g-ui", "rail-g-exec", edge);
      assert(s.line && !s.hint && s.outlined.length === 0, `over EXEC's top: line ${JSON.stringify(s.line)}, hint "${s.hint}", outlined ${s.outlined}`);
      await snap(page, "tree-column-child-line.png", true);
      near(s.line.left, s.box.x, "the line among the children's left");
      near(s.line.top, s.box.y - 1, "the line among the children's top", 1.5);
      const mb = await t.box(mainSel);
      assert(s.line.left > mb.x + 10, `the line among the children starts at ${s.line.left}, not indented from 메인's ${mb.x}`);
      await drop("UI before EXEC", async () => same(await kids(), [ui, exec]));
      // A top-level row held by its grip over a child's indent reads the
      // child row at its height: a line among the children. Back over the
      // held row itself it drops nothing.
      {
        await t.barAt(fx.dirs.gamma);
        const at = await t.press("rail-g-other");
        await page.mouse.move(at.x, at.y + 8, { steps: 2 });
        const eb = await t.box(t.sel("rail-g-exec"));
        assert(at.x < eb.x, `the grip (${at.x}) is not left of the child row (${eb.x})`);
        await page.mouse.move(at.x, eb.y + 3, { steps: 10 });
        const l = await t.line();
        assert(l && Math.abs(l.left - eb.x) <= 0.6 && !(await t.hint()), `over a child's indent: line ${JSON.stringify(l)}, hint "${await t.hint()}"`);
        await page.mouse.move(at.x, at.y, { steps: 10 });
        assert(!(await t.line()), "over the held row itself a line shows");
        await page.mouse.up();
        assert(same(await kids(), [ui, exec]) && (await top()).includes(other), "a drag back to its own place moved rows");
      }
      // Detach by a top-level line: before rail-g-other, at its indent.
      s = await drag("rail-g-exec", "rail-g-other", edge);
      assert(s.line && !s.hint && s.outlined.length === 0, `over rail-g-other's top: line ${JSON.stringify(s.line)}, hint "${s.hint}", outlined ${s.outlined}`);
      near(s.line.left, s.box.x, "the top-level line's left");
      near(s.line.left, mb.x, "the top-level line's left against 메인's");
      await drop("EXEC detached before rail-g-other", async () => {
        const tl = await top();
        return same(await kids(), [ui]) && tl.indexOf(exec) >= 0 && tl.indexOf(exec) === tl.indexOf(other) - 1;
      });
      // The roll-up: UI waits on an approval (the seeded snapshot); 메인
      // shows it only while collapsed, and UI's own chip only while shown.
      const kap = () => page.evaluate((s) => { const k = document.querySelector(`${s} .kap`); return !!k && getComputedStyle(k).display !== "none"; }, mainSel);
      const uiShown = () => page.locator(t.sel("rail-g-ui")).isVisible();
      const folded = async () => (await page.getAttribute(`${mainSel} .kidtog`, "aria-expanded")) === "false" && (await page.evaluate((s) => document.querySelector(s).classList.contains("kcol"), mainSel));
      assert(await page.locator(`${t.sel("rail-g-ui")}[data-ap]`).count() === 1, "UI does not wait on an approval; the seeded snapshot did not take");
      assert(await page.locator(`${mainSel} .kap`).count() === 1, "메인 carries no roll-up for UI's wait");
      assert(!(await kap()) && (await uiShown()) && (await page.locator(`${t.sel("rail-g-ui")} .chip.perm`).isVisible()), "expanded: the roll-up shows, or UI's own chip does not");
      await t.barAt(fx.dirs.gamma);
      await snap(page, "tree-column-expanded.png");
      await page.click(`${mainSel} .kidtog`);
      assert(await folded() && (await kap()) && !(await uiShown()), "the toggle did not collapse 메인 with the roll-up shown");
      assert(await page.getAttribute(`${mainSel} .kap`, "title") === "1 session under this one awaits approval", `the roll-up says "${await page.getAttribute(`${mainSel} .kap`, "title")}"`);
      await snap(page, "tree-column-collapsed.png");
      await page.focus(`${mainSel} .rl`);
      await page.keyboard.press("ArrowRight");
      assert(!(await folded()) && !(await kap()) && (await uiShown()), "ArrowRight did not expand 메인");
      await page.keyboard.press("ArrowLeft");
      assert(await folded() && (await kap()) && !(await uiShown()), "ArrowLeft did not collapse 메인");
      await t.open("rail-g-main");
      assert(await folded() && (await kap()), "a reload lost 메인's fold");
      // The overlay rail: a 12px step.
      const o = await makeContext(browser, t.base, t.fx, { viewport: { width: 1200, height: 820 }, colorScheme: "dark" });
      try {
        await o.open("rail-g-main");
        await o.page.click("#railbtn");
        await until("the overlay rail", () => o.page.evaluate(() => document.documentElement.classList.contains("rail-open")));
        await sleep(400);
        await o.barAt(fx.dirs.gamma);
        const oi = await o.page.evaluate(([p, k]) => {
          const hi = (r) => document.querySelector(`#rlist .rs[data-rid="${r}"] .hi`).getBoundingClientRect().left;
          return hi(k) - hi(p);
        }, [main, ui]);
        near(oi, 12, "the overlay's child step");
        await snap(o.page, "tree-overlay-expanded.png");
        await o.page.click(`${o.sel("rail-g-main")} .kidtog`);
        await snap(o.page, "tree-overlay-collapsed.png");
      } finally {
        await o.context.close();
      }
      for (const f of tree) assert(fs.statSync(f).size > 1000, `${f} is empty`);
      console.log(tree.map((f) => `  ${f}`).join("\n"));
    },
  },
  {
    name: "menu",
    about: "a right click on a non-hosted row opens its menu at the pointer: rename, copy, move under (a list in place), detach, an ended row's revive; Escape gives the focus back to the row; a parent's move under says why it cannot",
    async run(t) {
      const { page } = t;
      await t.open("rail-g-main");
      await gammaLabels(t);
      const exec = t.rid("rail-g-exec");
      await t.barAt(t.fx.dirs.gamma);
      // At the pointer, named for its row, the focus on its first item.
      const at = await t.rightClick("rail-g-exec");
      let m = await until("the row menu", () => t.menu());
      assert(same(m.items, [RENAME, COPY, "Move under"]), `a top-level row's menu: ${JSON.stringify(m.items)}`);
      assert(m.focus === RENAME, `the focus is on "${m.focus}", not the first item`);
      near(m.left, at.x, "the menu's left against the pointer", 1);
      near(m.top, at.y + 4, "the menu's top against the pointer", 1);
      assert(await page.getAttribute(".rpop.rmenu .rmlist", "role") === "menu" && await page.getAttribute(".rpop.rmenu .rmlist", "aria-label") === "EXEC", "the menu is not a menu named for its row");
      await page.keyboard.press("Escape");
      assert(!(await t.menu()), "Escape did not close the menu");
      assert(await t.focused() === exec, "Escape did not give the focus back to the row");
      // Copy: the row's own address.
      await page.evaluate(() => navigator.clipboard.writeText(""));
      await t.rightClick("rail-g-exec");
      await t.item(COPY);
      const tag = await until("the menu's copy", async () => (await t.clip()) || null);
      assert(tag === await page.getAttribute(`${t.sel("rail-g-exec")} .drcopy`, "data-copy"), `the menu copied ${tag}`);
      assert(!(await t.menu()), "the copy left the menu open");
      // Rename: the row's own input, posting to its label route.
      const posts = [];
      page.on("request", (r) => { if (r.method() === "POST" && r.url().endsWith("/label")) posts.push(new URL(r.url()).pathname); });
      await t.rightClick("rail-g-exec");
      await t.item(RENAME);
      assert(await page.evaluate((s) => !!document.activeElement && document.activeElement.classList.contains("drinp") && !!document.activeElement.closest(s), t.sel("rail-g-exec")), "the menu's rename did not open the row's input");
      const hRen = await t.railHash();
      await page.keyboard.type("EXEC 2");
      await page.keyboard.press("Enter");
      await until("the menu's rename to show", async () => (await page.textContent(`${t.sel("rail-g-exec")} .rid`)) === "EXEC 2");
      assert(same(posts, [`/s/${exec}/label`]), `the menu's rename posted to ${posts.join(", ")}`);
      // The daemon's render of the new label lands before the old one goes
      // back: the page shows a saved label without a render of its own, so
      // a render back to the old label, if the daemon sent none between,
      // matches the hash the page holds and is skipped.
      await until("the daemon's render of the rename", async () => (await t.railHash()) !== hRen);
      await t.relabel("rail-g-exec", "EXEC");
      await until("EXEC's label back", async () => (await page.textContent(`${t.sel("rail-g-exec")} .rid`)) === "EXEC");
      // Move under: the list opens in place, without the row itself.
      await t.rightClick("rail-g-exec");
      await t.item("Move under");
      m = await t.menu();
      assert(m.subShown && m.sub.includes("메인") && m.sub.includes("UI") && !m.sub.includes("EXEC"), `the move-under list: ${JSON.stringify(m.sub)}`);
      assert(m.focus === m.sub[0], `opening the list focused "${m.focus}"`);
      let h0 = await t.railHash();
      await page.locator(".rpop.rmenu .rmsub [role=menuitem]", { hasText: "메인" }).click();
      assert(!(await t.menu()), "the move left the menu open");
      assert(same(await kidsOf(t, "rail-g-main"), [exec]), "EXEC is not under 메인 at once");
      assert(await t.focused() === exec, "the move took the focus off the row");
      await until("the live line", async () => (await t.said()) === "EXEC → under 메인");
      await until("the daemon's render", async () => (await t.railHash()) !== h0 && same(await kidsOf(t, "rail-g-main"), [exec]));
      // A parent never goes under another: the item says why.
      await t.rightClick("rail-g-main");
      m = await until("메인's menu", () => t.menu());
      assert(!m.items.includes("Detach from parent"), "a top-level row offers a detach");
      assert(await page.getAttribute(".rpop.rmenu .rmlist > [aria-haspopup]", "aria-disabled") === "true", "a parent's move under is not disabled");
      await t.item("Move under", true);
      await toasted(t, "Sessions nest only one level deep");
      await page.keyboard.press("Escape");
      // Detach: a child's, back to the top level after its parent.
      await t.rightClick("rail-g-exec");
      m = await until("EXEC's menu", () => t.menu());
      assert(same(m.items, [RENAME, COPY, "Move under", "Detach from parent"]), `a child's menu: ${JSON.stringify(m.items)}`);
      h0 = await t.railHash();
      await t.item("Detach from parent");
      const back = async () => (await kidsOf(t, "rail-g-main")).length === 0 && (await t.group("rail-g-main")).indexOf(exec) === (await t.group("rail-g-main")).indexOf(t.rid("rail-g-main")) + 1;
      assert(await back(), "EXEC is not back at the top level after 메인 at once");
      await until("the live line", async () => (await t.said()) === "EXEC → top level");
      await until("the daemon's render", async () => (await t.railHash()) !== h0 && (await back()));
      // An ended row: rename, copy, and its revive when it has one.
      const ended = t.sel("rail-a-e1");
      await page.locator(ended).evaluate((r) => r.closest("details").querySelector("summary").click());
      await until("the ended row shown", () => page.locator(ended).isVisible());
      await t.rightClick("rail-a-e1");
      m = await until("the ended row's menu", () => t.menu());
      const rev = await page.evaluate((s) => { const b = document.querySelector(`${s} .rrev`); return b ? b.textContent : null; }, ended);
      assert(same(m.items, rev ? [RENAME, COPY, rev] : [RENAME, COPY]), `an ended row's menu: ${JSON.stringify(m.items)} (its revive: ${rev})`);
      await page.keyboard.press("Escape");
    },
  },
  {
    name: "menu-hosted",
    about: "a hosted row's menu (not the viewed session) reads that session's state and posts its effort to /agents/<that rid>/settings; the viewed session's head menu still posts to its own (both answered by Playwright routes)",
    async run(t) {
      const { page, context } = t;
      const view = t.rid("rail-b-host"), ui = t.rid("rail-g-ui");
      // The fixture's daemon runs no hosted harness, so the browser answers
      // its /agents routes here (no request reaches the daemon): a GET is a
      // controllable idle Claude session, a settings post echoes the pick.
      const gets = [], posts = [];
      const state = (rid, v = {}) => ({ id: rid, status: "idle", backend: "claude", model: "", effort: "", permission_mode: "default", can_control: true, process: true, approvals: [], ...v });
      const ridOf = (route) => decodeURIComponent(new URL(route.request().url()).pathname.split("/")[2]);
      const answer = (route, v) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(v) });
      await context.route(/\/agents\/[^/?]+$/, (route) => {
        if (route.request().method() !== "GET") return route.continue();
        gets.push(ridOf(route));
        return answer(route, state(ridOf(route)));
      });
      await context.route(/\/agents\/[^/?]+\/settings$/, (route) => {
        const body = route.request().postDataJSON() || {};
        posts.push(`${ridOf(route)} ${JSON.stringify(body)}`);
        return answer(route, state(ridOf(route), body));
      });
      await t.open("rail-b-host");
      await until("the head's session menu button", async () => (await page.locator(".host.hbtn").count()) === 1);
      await gammaLabels(t);
      await t.barAt(t.fx.dirs.gamma);
      await t.rightClick("rail-g-ui");
      await until("UI's session section", async () => (await page.locator(".rpop.rmenu .rmsess:not([hidden])").count()) === 1);
      assert(gets.includes(ui), `the row menu did not read UI's state (read: ${gets.join(", ")})`);
      const m = await t.menu();
      assert(same(m.items, [RENAME, COPY, "Move under"]), `a hosted row's own items: ${JSON.stringify(m.items)}`);
      // pick sets the effort select of the session menu in box to an effort
      // other than its own, answering it.
      async function pick(box) {
        const sel = box.locator("select.spsm").nth(2);
        const opts = (await sel.locator("option").evaluateAll((os) => os.map((o) => o.value))).filter(Boolean);
        const cur = await sel.inputValue(), v = opts.filter((o) => o !== cur).pop();
        assert(v, `no effort to pick among ${JSON.stringify(opts)}`);
        await sel.selectOption(v);
        return v;
      }
      let v = await pick(page.locator(".rpop.rmenu .rmsess"));
      await until("UI's settings post", () => posts.length > 0);
      assert(same(posts, [`${ui} {"effort":"${v}"}`]), `the row menu posted ${JSON.stringify(posts)}`);
      await page.keyboard.press("Escape");
      assert(!(await t.menu()), "Escape did not close the row menu");
      // The viewed session's own menu, on the head's chip, posts to its own.
      // Under the iframe shell the shell's head mirrors the framed page's,
      // and a click on its chip asks the shown frame to open the menu
      // against its own head (the shell's "menu" message): the menu is in
      // that frame's document.
      posts.length = 0;
      await page.click(".host.hbtn");
      const head = page.frameLocator("iframe.sframe.on").locator(".rpop:not(.rmenu):not([hidden])");
      await until("the head's session menu", async () => (await head.count()) === 1);
      v = await pick(head);
      await until("the viewed session's settings post", () => posts.length > 0);
      assert(same(posts, [`${view} {"effort":"${v}"}`]), `the head menu posted ${JSON.stringify(posts)}`);
    },
  },
  {
    name: "menu-touch",
    about: "on a touch screen a long touch on a row opens its menu there and follows no link, and a touch on the grip drags at once, opening no menu",
    contexts: [{ hasTouch: true }],
    async run(t) {
      const { page, context } = t;
      await t.open("rail-g-main");
      await gammaLabels(t);
      await t.barAt(t.fx.dirs.gamma);
      const cdp = await context.newCDPSession(page);
      const touch = (type, x, y) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] });
      const url = page.url(), hist = await page.evaluate(() => history.length);
      const b = await t.box(`${t.sel("rail-g-exec")} .rid`);
      const at = { x: Math.round(b.x + 10), y: Math.round(b.y + b.height / 2) };
      await touch("touchStart", at.x, at.y);
      await sleep(800);
      const m = await t.menu();
      await touch("touchEnd");
      await sleep(400);
      assert(m && same(m.items, [RENAME, COPY, "Move under"]), `a long touch on a row: ${JSON.stringify(m)}`);
      near(m.left, at.x, "the menu's left against the touch", 1);
      assert(await t.menu(), "lifting the long touch closed the menu");
      assert(page.url() === url && (await page.evaluate(() => history.length)) === hist, `the long touch followed the link to ${page.url()}`);
      await page.keyboard.press("Escape");
      // The grip drags with no hold: gamma's last row before its first.
      const g0 = await t.group("rail-g-main"), first = g0[0], last = g0[g0.length - 1];
      const grip = await t.box(`${t.sel(t.keyOf(last))} .drgrip`), fb = await t.box(t.sel(t.keyOf(first)));
      const gx = Math.round(grip.x + grip.width / 2), gy = Math.round(grip.y + 11), ty = Math.round(fb.y + 3);
      await touch("touchStart", gx, gy);
      for (let i = 1; i <= 10; i++) await touch("touchMove", gx, Math.round(gy + ((ty - gy) * i) / 10));
      await touch("touchEnd");
      const g1 = await t.group("rail-g-main");
      assert(g1[0] === last && g1[1] === first, `the grip's touch drag did not put the last row first: ${g1.join(" ")} (was ${g0.join(" ")})`);
      assert(!(await t.menu()), "the grip's touch opened the menu");
    },
  },
  {
    name: "menu-keys",
    about: "Shift+F10 and the ContextMenu key open a focused row's menu under the row; the arrows, Home, and End move among its items, Right and Left open and close the move-under list, Escape closes the list and then the menu",
    async run(t) {
      const { page } = t;
      await t.open("rail-g-main");
      await gammaLabels(t);
      await t.barAt(t.fx.dirs.gamma);
      const exec = t.rid("rail-g-exec");
      await page.focus(`${t.sel("rail-g-exec")} .rl`);
      await page.keyboard.press("Shift+F10");
      let m = await until("the menu from Shift+F10", () => t.menu());
      // Under the row, or above it when it does not fit below (popPlace).
      const rb = await t.box(t.sel("rail-g-exec")), below = rb.y + rb.height + 4 + (m.bottom - m.top) <= 820 - 8;
      if (below) near(m.top, rb.y + rb.height + 4, "the menu's top under the row", 1);
      else near(m.bottom, rb.y - 4, "the menu's bottom above the row", 1);
      assert(m.focus === RENAME, `Shift+F10 focused "${m.focus}"`);
      for (const [k, want] of [["End", "Move under"], ["ArrowDown", RENAME], ["ArrowUp", "Move under"], ["Home", RENAME], ["ArrowDown", COPY]]) {
        await page.keyboard.press(k);
        const f = (await t.menu()).focus;
        assert(f === want, `${k} focused "${f}", not "${want}"`);
      }
      await page.keyboard.press("End");
      await page.keyboard.press("ArrowRight");
      m = await t.menu();
      assert(m.subShown && m.focus === m.sub[0], `ArrowRight: list shown ${m.subShown}, focus "${m.focus}"`);
      assert(await page.getAttribute(".rpop.rmenu [aria-haspopup=menu]", "aria-expanded") === "true", "the open list's item is not expanded");
      await page.keyboard.press("ArrowLeft");
      m = await t.menu();
      assert(!m.subShown && m.focus === "Move under", "ArrowLeft did not close the list back to its item");
      await page.keyboard.press("ArrowRight");
      await page.keyboard.press("Escape");
      m = await t.menu();
      assert(m && !m.subShown && m.focus === "Move under", "Escape did not close the list first");
      await page.keyboard.press("Escape");
      assert(!(await t.menu()) && (await t.focused()) === exec, "Escape did not close the menu with the focus back on the row");
      await page.keyboard.press("ContextMenu");
      m = await until("the menu from the ContextMenu key", () => t.menu());
      assert(m.focus === RENAME, `the ContextMenu key focused "${m.focus}"`);
      await page.keyboard.press("Escape");
    },
  },
  {
    name: "keys",
    about: "Alt+Up/Down reorder a focused row, Alt+Right puts it under the row above, Alt+Left takes it out, each said in the live line with the focus kept through the daemon's render; a refused key toasts the route's reason; Alt+Left/Right leave the URL and history alone",
    async run(t) {
      const { page } = t;
      await t.open("rail-g-main");
      await gammaLabels(t);
      await t.barAt(t.fx.dirs.gamma);
      const names = await page.evaluate(() => Object.fromEntries([...document.querySelectorAll("#rlist .rs")].map((r) => [r.getAttribute("data-rid"), r.querySelector(".rid").textContent])));
      const g0 = await t.group("rail-g-main"), [a, b] = g0, A = names[a], B = names[b], keyA = t.keyOf(a), keyB = t.keyOf(b);
      // Records whether each Alt+Left/Right was kept from the browser.
      await page.evaluate(() => {
        window.altKept = [];
        window.addEventListener("keydown", (e) => { if (e.altKey && (e.key === "ArrowLeft" || e.key === "ArrowRight")) window.altKept.push(e.defaultPrevented); });
      });
      const url = page.url(), hist = await page.evaluate(() => history.length);
      // key presses k on B's focused link: shown() holds at once and the
      // live line says want once the op applied, then the daemon's render
      // lands with shown() still true and the focus still on B.
      async function key(k, want, shown) {
        const h0 = await t.railHash();
        await page.keyboard.press(k);
        assert(await shown(), `${k} does not show at once`);
        assert(await t.focused() === b, `${k} took the focus off ${B}`);
        await until(`the live line to say "${want}"`, async () => (await t.said()) === want);
        await until(`the daemon's render after ${k}`, async () => (await t.railHash()) !== h0 && (await shown()));
        assert(await t.focused() === b, `the render after ${k} took the focus off ${B}`);
      }
      await page.focus(`${t.sel(keyB)} .rl`);
      await key("Alt+ArrowUp", `${B} → before ${A}`, async () => same((await t.group(keyA)).slice(0, 2), [b, a]));
      await key("Alt+ArrowDown", `${B} → after ${A}`, async () => same((await t.group(keyA)).slice(0, 2), [a, b]));
      await key("Alt+ArrowRight", `${B} → under ${A}`, async () => same(await kidsOf(t, keyA), [b]));
      await page.keyboard.press("Alt+ArrowRight");
      await toasted(t, "Sessions nest only one level deep");
      assert(same(await kidsOf(t, keyA), [b]), "a refused Alt+Right moved the row");
      await key("Alt+ArrowLeft", `${B} → top level`, async () => (await kidsOf(t, keyA)).length === 0 && same((await t.group(keyA)).slice(0, 2), [a, b]));
      await page.keyboard.press("Alt+ArrowLeft");
      await toasted(t, "That session is not under another");
      const kept = await page.evaluate(() => window.altKept);
      assert(kept.length === 4 && kept.every(Boolean), `an Alt+Left/Right reached the browser: ${JSON.stringify(kept)}`);
      assert(page.url() === url && (await page.evaluate(() => history.length)) === hist, "Alt+Left/Right changed the URL or the history");
    },
  },
];
