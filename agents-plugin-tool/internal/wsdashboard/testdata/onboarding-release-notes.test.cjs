"use strict";
// Unit tests for Home Tutorial Hub Release Notes (dashboard-onboarding-release-notes.js).
const test = require("node:test");
const assert = require("node:assert/strict");
const { h, page, flush, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const EN_PAYLOAD = {
  lang: "en",
  binary_version: "0.55.0",
  default_version: "v0.55.0",
  versions: [
    {
      version: "v0.55.0",
      date: "2026-12-03",
      subtitle: "Setup guidance and release highlights",
      items: [
        { category: "new", title: "Home Tutorial Hub", body: "Seven-chapter interactive guide." },
        { category: "improved", title: "Compaction controls", body: "Live token-budget slider." },
        { category: "fixed", title: "Everyday polish", body: "Cleaner numeric inputs." }
      ]
    },
    {
      version: "v0.54.1",
      date: "2026-11-28",
      subtitle: "Desktop updates",
      items: [
        { category: "new", title: "Desktop installers", body: "Windows, macOS, Linux." }
      ]
    }
  ]
};

const KO_PAYLOAD = {
  lang: "ko",
  binary_version: "0.55.0",
  default_version: "v0.55.0",
  versions: [
    {
      version: "v0.55.0",
      date: "2026-12-03",
      subtitle: "초기 설정 안내와 주요 업데이트",
      items: [
        { category: "new", title: "홈 튜토리얼 허브", body: "7개 챕터 대화형 가이드." }
      ]
    }
  ]
};

function baseRoutes(over) {
  return Object.assign({
    "GET /api/config/snapshot": { entries: [{ key: "dashboard.onboarding_completed", value: false }, { key: "workflow.lang", value: "English" }] },
    "/support/choices": { harnesses: [{ harness: "claude", available: true }] },
    "/api/account/status": { harness_auth: [], pi_runtime: { installed: false } },
    "POST /api/config/set": { ok: true },
    "POST /api/config/reset": { ok: true },
    "/api/companion/packs": { packs: [] },
    "GET /api/release-notes": (url) => (url.includes("lang=ko") ? KO_PAYLOAD : EN_PAYLOAD)
  }, over || {});
}

function openHub(opts) {
  opts = opts || {};
  return page({
    mode: "index",
    local: true,
    routes: baseRoutes(opts.routes),
    build: (doc, win) => {
      doc.documentElement.setAttribute("data-lang", opts.lang || "en");
      if (opts.width !== undefined) win.innerWidth = opts.width;
      if (opts.height !== undefined) win.innerHeight = opts.height;
      doc.body.appendChild(h(doc, "main#grid.dgrid", [h(doc, "div.dlanding", [h(doc, "div.dlogo")])]));
      if (opts.build) opts.build(doc, win);
    },
    files: ONBOARDING_FILES
  });
}

const q = (p, sel) => p.doc.querySelector(sel);
const qa = (p, sel) => p.doc.querySelectorAll(sel);

test("wide mount always starts collapsed, badge opens popover and Pin expands side card with version switcher and category items", async () => {
  const p = openHub({ width: 1180, height: 860 });
  const side = q(p, '[data-wob-slot="release-notes"]');
  const badgeSlot = q(p, '[data-wob-slot="release-notes-badge"]');
  assert.equal(side.hidden, true, "hidden before fetch resolves");
  assert.equal(badgeSlot.hidden, true, "badge hidden before fetch resolves");
  await flush();

  assert.equal(side.hidden, true, "side card starts collapsed on wide viewport");
  assert.equal(badgeSlot.hidden, false, "badge visible while collapsed on wide viewport");
  assert.equal(q(p, '[data-wob-rn="popover"]').hidden, true);

  // Open popover -> click Pin to expand docked side card
  q(p, '[data-wob-rn="badge"]').click();
  assert.equal(q(p, '[data-wob-rn="popover"]').hidden, false);
  q(p, '[data-wob-rn="pin"]').click();
  assert.equal(side.hidden, false, "side card unhidden after Pin");
  assert.equal(badgeSlot.hidden, true, "badge hidden while side card expanded");
  assert.equal(q(p, '[data-wob-rn="popover"]').hidden, true);
  assert.match(side.text(), /Setup guidance and release highlights/);
  assert.match(side.text(), /Home Tutorial Hub/);
  assert.deepEqual(
    qa(p, '[data-wob-slot="release-notes"] .wob-rn-cat').map((n) => [n.getAttribute("data-cat"), n.textContent]),
    [
      ["new", "js.onboarding.rn.cat.new"],
      ["improved", "js.onboarding.rn.cat.improved"],
      ["fixed", "js.onboarding.rn.cat.fixed"]
    ]
  );

  // Switch version from v0.55.0 to v0.54.1
  const verSel = q(p, '[data-wob-slot="release-notes"] [data-wob-rn="version"]');
  assert.equal(verSel.value, "v0.55.0");
  verSel.value = "v0.54.1";
  verSel.dispatchEvent({ type: "change" });
  assert.match(side.text(), /Desktop updates/);
  assert.match(side.text(), /2026-11-28/);
  assert.match(side.text(), /Desktop installers/);
  assert.equal(q(p, '[data-wob-rn="popover"] [data-wob-rn="version"]').value, "v0.54.1", "popover version stays synced");

  // Switch back to v0.55.0
  const verSel2 = q(p, '[data-wob-slot="release-notes"] [data-wob-rn="version"]');
  verSel2.value = "v0.55.0";
  verSel2.dispatchEvent({ type: "change" });
  assert.match(side.text(), /Home Tutorial Hub/);
});

test("badge opens popover and clears unread dot, Escape/outside closes, Pin expands and collapse returns to pill, remount always starts collapsed", async () => {
  const p = openHub({ width: 1180, height: 860 });
  await flush();
  const RN = p.win.WsOnboarding.releaseNotes;
  const side = q(p, '[data-wob-slot="release-notes"]');
  const badgeSlot = q(p, '[data-wob-slot="release-notes-badge"]');
  const pop = q(p, '[data-wob-rn="popover"]');

  assert.equal(side.hidden, true);
  assert.equal(badgeSlot.hidden, false);

  const badgeBtn = q(p, '[data-wob-rn="badge"]');
  const dot = q(p, '[data-wob-rn="unread"]');
  assert.equal(dot.hidden, false, "unread dot shows before first open");
  assert.equal(badgeBtn.getAttribute("aria-expanded"), "false");

  // Open popover -> clears unread dot & persists readVersion
  badgeBtn.click();
  assert.equal(pop.hidden, false);
  assert.equal(badgeBtn.getAttribute("aria-expanded"), "true");
  assert.equal(dot.hidden, true, "unread dot cleared once opened");
  assert.equal(p.storage.get(RN.READ_KEY), "v0.55.0");
  assert.equal(q(p, '[data-wob-rn="pin"]').hidden, false, "Pin button visible on wide viewport");

  // Click outside closes popover
  p.doc.dispatchEvent({ type: "click", target: p.doc.body });
  assert.equal(pop.hidden, true);
  assert.equal(badgeBtn.getAttribute("aria-expanded"), "false");

  // Reopen then Escape closes & focuses badge
  badgeBtn.click();
  assert.equal(pop.hidden, false);
  p.doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(pop.hidden, true);
  assert.equal(p.doc.activeElement, badgeBtn, "Escape returns focus to badge");

  // Reopen then Pin to side expands wide card, then collapse returns to badge;
  // neither action writes the retired ws.onboarding.releaseNotes.collapsed key.
  const LEGACY_COLLAPSE_KEY = "ws.onboarding.releaseNotes.collapsed";
  badgeBtn.click();
  q(p, '[data-wob-rn="pin"]').click();
  assert.equal(pop.hidden, true);
  assert.equal(side.hidden, false);
  assert.equal(badgeSlot.hidden, true);
  assert.equal(p.storage.has(LEGACY_COLLAPSE_KEY), false, "pinning does not write legacy collapse key");

  q(p, '[data-wob-rn="collapse"]').click();
  assert.equal(side.hidden, true);
  assert.equal(badgeSlot.hidden, false);
  assert.equal(p.storage.has(LEGACY_COLLAPSE_KEY), false, "collapsing does not write legacy collapse key");

  // Remount always starts collapsed even if legacy storage key says expanded ("0"),
  // and in-session pin/collapse leaves the pre-seeded legacy key untouched.
  const p2 = openHub({
    width: 1180,
    build: (_doc, win) => win.localStorage.setItem(LEGACY_COLLAPSE_KEY, "0")
  });
  await flush();
  assert.equal(q(p2, '[data-wob-slot="release-notes"]').hidden, true);
  assert.equal(q(p2, '[data-wob-slot="release-notes-badge"]').hidden, false);
  assert.equal(p2.storage.get(LEGACY_COLLAPSE_KEY), "0");
  q(p2, '[data-wob-rn="badge"]').click();
  q(p2, '[data-wob-rn="pin"]').click();
  assert.equal(q(p2, '[data-wob-slot="release-notes"]').hidden, false);
  assert.equal(p2.storage.get(LEGACY_COLLAPSE_KEY), "0", "pinning leaves pre-seeded legacy collapse key untouched");
  q(p2, '[data-wob-rn="collapse"]').click();
  assert.equal(q(p2, '[data-wob-slot="release-notes"]').hidden, true);
  assert.equal(p2.storage.get(LEGACY_COLLAPSE_KEY), "0", "collapsing leaves pre-seeded legacy collapse key untouched");
});

test("narrow viewport hides side card, shows badge, and hides Pin button", async () => {
  const p = openHub({ width: 760, height: 800 });
  await flush();
  const side = q(p, '[data-wob-slot="release-notes"]');
  const badgeSlot = q(p, '[data-wob-slot="release-notes-badge"]');
  assert.equal(side.hidden, true);
  assert.equal(badgeSlot.hidden, false);

  q(p, '[data-wob-rn="badge"]').click();
  assert.equal(q(p, '[data-wob-rn="popover"]').hidden, false);
  assert.equal(q(p, '[data-wob-rn="pin"]').hidden, true, "Pin button hidden on narrow viewport");

  // Resize back to wide keeps collapsed state until explicitly pinned
  p.win.innerWidth = 1180;
  p.win.dispatchEvent({ type: "resize" });
  assert.equal(side.hidden, true);
  assert.equal(badgeSlot.hidden, false);
  assert.equal(q(p, '[data-wob-rn="popover"]').hidden, false);

  // Pin in wide mode, resize narrow (auto-hides), then resize wide (restores session-pinned side card)
  q(p, '[data-wob-rn="pin"]').click();
  assert.equal(side.hidden, false);
  p.win.innerWidth = 760;
  p.win.dispatchEvent({ type: "resize" });
  assert.equal(side.hidden, true);
  assert.equal(badgeSlot.hidden, false);
  p.win.innerWidth = 1180;
  p.win.dispatchEvent({ type: "resize" });
  assert.equal(side.hidden, false);
  assert.equal(badgeSlot.hidden, true);
  assert.equal(q(p, '[data-wob-rn="popover"]').hidden, true);
});

test("Intro keeps the badge usable across reload and resize and restores the prior Pin choice", async () => {
  const p = openHub({
    width: 1180,
    build(_doc, win) {
      // Only the chapter lifecycle matters here. The controller suite mounts
      // the built player with a pending manifest.
      win.WsOnboardingIntro = {
        mount(ctx, body) {
          body.textContent = "";
          const root = ctx.el("div", "wob-intro");
          body.appendChild(root);
          return { dispose() { root.remove(); } };
        }
      };
    }
  });
  await flush();
  const side = q(p, ".wob-rn-slot");
  const badge = q(p, ".wob-rn-badge-slot");
  const intro = q(p, ".wob-toc-intro");
  const pin = () => q(p, '[data-wob-rn="pin"]');
  const popover = q(p, '[data-wob-rn="popover"]');

  intro.click();
  q(p, '[data-wob-rn="badge"]').click();
  assert.equal(popover.hidden, false);
  assert.equal(pin().hidden, true);
  pin().click();
  assert.equal(side.hidden, true);
  assert.equal(popover.hidden, false, "a programmatic Pin is ignored too");
  q(p, '.wob-toc-item[data-chapter="workflow"]').click();
  assert.equal(popover.hidden, true);
  assert.equal(side.hidden, true, "an initially collapsed card stays collapsed");
  assert.equal(pin().hidden, false);

  q(p, '[data-wob-rn="badge"]').click();
  pin().click();
  assert.equal(side.hidden, false);
  intro.click();
  assert.equal(side.hidden, true);
  assert.equal(badge.hidden, false);
  p.doc.documentElement.setAttribute("data-lang", "ko");
  p.observe();
  await flush();
  for (const width of [760, 1180]) {
    p.win.innerWidth = width;
    p.win.dispatchEvent({ type: "resize" });
    assert.equal(side.hidden, true);
    assert.equal(badge.hidden, false);
    assert.equal(pin().hidden, true);
  }
  q(p, '[data-wob-rn="badge"]').click();
  assert.equal(popover.hidden, false);
  assert.match(popover.text(), /홈 튜토리얼 허브/);
  q(p, ".wob-intro-foot .wob-primary").click();
  assert.equal(popover.hidden, true);
  assert.equal(side.hidden, false, "the pinned choice survives Intro");
  assert.equal(badge.hidden, true);
  p.win.WsOnboarding.unmount();
  assert.equal(q(p, ".wob-rn-popover"), null);
});

test("reactive data-lang mutation reloads release notes independently of workflow.lang", async () => {
  const p = openHub({ width: 1180, lang: "en" });
  await flush();
  q(p, '[data-wob-rn="badge"]').click();
  q(p, '[data-wob-rn="pin"]').click();
  const side = q(p, '[data-wob-slot="release-notes"]');
  assert.match(side.text(), /Home Tutorial Hub/);

  // Mutate html[data-lang] to ko
  p.doc.documentElement.setAttribute("data-lang", "ko");
  p.observe();
  await flush();
  assert.match(side.text(), /홈 튜토리얼 허브/);
  assert.ok(p.log.some((c) => c.url === "/api/release-notes?lang=ko"), "fetches localized release notes");

  // Dispose cleans up listeners & popover
  p.win.WsOnboarding.unmount();
  assert.equal(q(p, '[data-wob-rn="popover"]'), null);
});

test("gracefully stays hidden on fetch failure or empty versions list", async () => {
  const fail = openHub({ width: 1180, routes: { "GET /api/release-notes": { status: 500, body: { error: "boom" } } } });
  await flush();
  assert.equal(q(fail, '[data-wob-slot="release-notes"]').hidden, true);
  assert.equal(q(fail, '[data-wob-slot="release-notes-badge"]').hidden, true);

  const empty = openHub({ width: 1180, routes: { "GET /api/release-notes": { lang: "en", default_version: "", versions: [] } } });
  await flush();
  assert.equal(q(empty, '[data-wob-slot="release-notes"]').hidden, true);
  assert.equal(q(empty, '[data-wob-slot="release-notes-badge"]').hidden, true);
});
