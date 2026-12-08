import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import { createModalShell } from "./command-modal-render.ts";
import {
  FakeDocument,
  FakeElement,
  deferred,
  flushMicrotasks,
  jsonResp,
  setupDeferredResetEnv,
  setupModalHarness,
} from "./command-modal-helpers.test.ts";

test("reset button renders localized SVG immediately left of close in footer and CSS matches close footprint", () => {
  const doc = new FakeDocument("lead-a");
  const els = createModalShell(doc as unknown as Document, (k) => (k === "js.cq.reset" ? "초기화" : k));
  const headRight = els.closeBtn.parentElement as unknown as FakeElement;
  const kids = headRight.children;
  const resetIdx = kids.indexOf(els.resetBtn as unknown as FakeElement);
  const closeIdx = kids.indexOf(els.closeBtn as unknown as FakeElement);
  assert.equal(resetIdx, closeIdx - 1, "reset button placed immediately left of close button");
  assert.equal(els.resetBtn.type, "button");
  assert.equal(els.resetBtn.title, "초기화");
  assert.equal(els.resetBtn.getAttribute("aria-label"), "초기화");
  assert.equal(els.resetBtn.disabled, true);
  assert.equal(els.resetBtn.classList.contains("cq-head-btn"), true);
  assert.equal(els.resetBtn.classList.contains("cq-reset"), true);
  const svg = (els.resetBtn as unknown as FakeElement).children[0];
  assert.equal(svg?.tagName, "SVG");
  assert.equal(svg?.getAttribute("aria-hidden"), "true");
  assert.equal(svg?.children[0]?.tagName, "PATH");
  assert.equal((els.closeBtn as unknown as FakeElement).closest(".cq-foot")?.tagName, "FOOTER");

  const css = fs.readFileSync(
    new URL("../../../internal/wsdashboard/assets/dashboard-command-modal.css", import.meta.url),
    "utf8",
  );
  assert.match(css, /\.cq-reset,\s*\.cq-close\s*\{\s*width:\s*26px;\s*padding:\s*0;/);
  assert.match(css, /\.cq-head-btn:disabled\s*\{/);
});

test("reset click posts adapter, prevents duplicates, clears bridge/draft/error/pending, focuses input, and keeps modal open", async () => {
  const calls: string[] = [];
  const resetGate = deferred<Response>();
  let stateMode: "active" | "reset" = "active";

  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      calls.push(`${method} ${url}`);
      if (url.endsWith("/mini-chat") && method === "GET") {
        return jsonResp(
          stateMode === "active"
            ? { lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false }
            : { lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false },
        );
      }
      if (url.endsWith("/mini-chat/reset") && method === "POST") {
        return resetGate.promise;
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();

  const resetBtn = env.getResetBtn();
  assert.equal(resetBtn.disabled, false, "enabled when mini_reply_id exists");
  assert.equal(env.bridgeEvents.created[0], "mini-1");
  env.typeText("unsent follow up");
  assert.equal(env.storageMap.get("ws.command_modal.draft.lead-a"), undefined, "typing defers persistence");

  // Trigger two clicks; second must be prevented while pending.
  resetBtn.click();
  assert.equal(env.storageMap.get("ws.command_modal.draft.lead-a"), "unsent follow up", "reset flushes pending draft");
  assert.equal(resetBtn.disabled, true, "disabled while reset pending");
  assert.equal(resetBtn.getAttribute("aria-busy"), "true");
  resetBtn.click();
  assert.equal(calls.filter((c) => c.endsWith("/mini-chat/reset")).length, 1, "duplicate POST prevented");

  stateMode = "reset";
  resetGate.resolve(
    jsonResp({
      lead_reply_id: "lead-a",
      mini_reply_id: "",
      iframe_url: "",
      active: false,
      running: false,
      explicit: { harness: "" },
    }),
  );
  await flushMicrotasks();

  assert.equal(env.api.isOpen(), true, "modal stays open after reset");
  assert.equal(env.getBackdrop().hidden, false);
  assert.equal(env.bridgeEvents.destroyed, 1, "bridge destroyed on reset");
  assert.equal(env.getInput().value, "", "visible input cleared");
  assert.equal(env.storageMap.has("ws.command_modal.draft.lead-a"), false, "persisted draft cleared");
  assert.equal(env.getWelcome().hidden, false, "welcome restored");
  assert.equal(env.getFrameHost().hidden, true, "frame host hidden");
  assert.equal(env.getDigestBtn().hidden, true, "digest button hidden");
  assert.equal(env.doc.activeElement, env.getInput(), "input focused after reset");
  assert.equal(env.getStatusLive().textContent, "Chat reset");
  assert.equal(resetBtn.disabled, true, "disabled when nothing left to reset");
  assert.equal(resetBtn.getAttribute("aria-busy"), null);
});

test("reset remains disabled for draft-only/error-only/clean/unsupported states and ignores /clear", async () => {
  const calls: string[] = [];
  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      calls.push(`${init?.method ?? "GET"} ${url}`);
      if (url.endsWith("/mini-chat")) {
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false });
      }
      if (url.endsWith("/mini-chat/send")) {
        return jsonResp({ error: "error-only without session" }, 400);
      }
      if (url.includes("/fs/find")) {
        return jsonResp({ items: [] });
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, true, "disabled when clean");

  // Draft-only and /clear must keep reset disabled and never call /mini-chat/reset.
  env.typeText("/clear");
  assert.equal(env.getResetBtn().disabled, true, "draft-only does not enable reset");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(calls.some((c) => c.endsWith("/mini-chat/reset")), false, "/clear never triggers reset");

  // Failed ensure without session leaves error + draft only -> reset stays disabled.
  env.typeText("failing prompt");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(env.getUnavailableHost().hidden, false, "error banner shown");
  assert.equal(env.getResetBtn().disabled, true, "error-only/draft-only does not enable reset");
  assert.equal(calls.some((c) => c.endsWith("/mini-chat/reset")), false);
});

test("stale in-flight ensure, send, harness, and refresh responses are discarded after reset and digest is guarded during reset", async () => {
  const ensureGate = deferred<Response>();
  const sendGate = deferred<Response>();
  const harnessGate = deferred<Response>();
  const refreshGate = deferred<Response>();
  let getCount = 0;

  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat") && method === "GET") {
        getCount++;
        if (getCount === 1) {
          return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false });
        }
        return refreshGate.promise;
      }
      if (url.endsWith("/mini-chat/ensure")) return ensureGate.promise;
      if (url.endsWith("/mini-chat/send")) return sendGate.promise;
      if (url.endsWith("/mini-chat/harness")) return harnessGate.promise;
      if (url.endsWith("/mini-chat/reset")) {
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false });
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();

  // Start in-flight ensure -> enabled via pending op -> reset before ensure resolves.
  env.typeText("prompt during ensure");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, false, "pending ensure enables reset");

  env.getResetBtn().click();
  await flushMicrotasks();
  ensureGate.resolve(jsonResp({
    lead_reply_id: "lead-a",
    mini_reply_id: "mini-stale-ensure",
    iframe_url: "/s/mini-stale-ensure",
    active: true,
    running: true,
  }));
  await flushMicrotasks();
  assert.equal(env.bridgeEvents.created.length, 0, "stale ensure never mounts bridge");
  assert.equal(env.getInput().value, "", "stale ensure never restores draft");
  assert.equal(env.getUnavailableHost().hidden, true, "stale ensure never shows banner");

  // Active session: in-flight send, harness, and refresh + pending reset guards digest.
  const thirdGet = deferred<Response>();
  const holdReset = deferred<Response>();
  const digestCalls: string[] = [];
  getCount = 0;
  const env2 = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat/history") || url.endsWith("/mini-chat/digest")) {
        digestCalls.push(`${method} ${url}`);
      }
      if (url.endsWith("/mini-chat") && method === "GET") {
        getCount++;
        if (getCount === 1) {
          return jsonResp({
            lead_reply_id: "lead-a",
            mini_reply_id: "mini-active",
            iframe_url: "/s/mini-active",
            active: false,
            running: false,
            available_harnesses: ["claude", "codex"],
            resolved: { harness: "claude" },
          });
        }
        return thirdGet.promise;
      }
      if (url.endsWith("/mini-chat/send")) return sendGate.promise;
      if (url.endsWith("/mini-chat/harness")) return harnessGate.promise;
      if (url.endsWith("/mini-chat/reset")) return holdReset.promise;
      return jsonResp({}, 404);
    },
  });

  env2.api.open();
  await flushMicrotasks();
  assert.equal(env2.bridgeEvents.created.length, 1);

  // Trigger in-flight send, harness selection, and refresh GET before clicking reset.
  env2.typeText("in-flight message");
  env2.submitInput();
  const harnessBtn = env2.doc.body.querySelectorAll("*").find((n) => n === (env2.getInput().parentNode?.children[2] ?? null));
  harnessBtn?.click();
  const pickOpt = env2.doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-hpick-opt"));
  assert.ok(pickOpt, "harness picker option mounted");
  pickOpt.click();
  env2.api.close();
  env2.api.open();
  await flushMicrotasks(2);

  env2.getResetBtn().click();
  // While reset is pending, clicking digest trigger must not open digest preview or fetch history.
  env2.getDigestBtn().click();
  await flushMicrotasks();
  assert.equal(digestCalls.length, 0, "digest blocked while reset pending");

  holdReset.resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();

  thirdGet.resolve(jsonResp({
    lead_reply_id: "lead-a",
    mini_reply_id: "mini-stale-refresh",
    iframe_url: "/s/mini-stale-refresh",
    active: true,
    running: true,
  }));
  sendGate.resolve(jsonResp({ error: "stale send err" }, 400));
  harnessGate.resolve(jsonResp({
    lead_reply_id: "lead-a",
    mini_reply_id: "mini-stale-harness",
    iframe_url: "/s/mini-stale-harness",
    active: false,
    running: false,
  }));
  await flushMicrotasks();

  assert.equal(env2.bridgeEvents.created.length, 1, "stale refresh/send/harness never mount new bridge");
  assert.equal(env2.bridgeEvents.destroyed, 1, "existing bridge destroyed by reset");
  assert.equal(env2.getUnavailableHost().hidden, true, "stale send error never surfaces after reset");
  assert.equal(env2.getInput().value, "", "stale send failure never restores old prompt");
  assert.equal(env2.getResetBtn().disabled, true, "reset state stays clean");
});

test("reset failure keeps modal open, surfaces error, preserves bridge, and re-enables reset", async () => {
  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      if (url.endsWith("/mini-chat") && (init?.method ?? "GET") === "GET") {
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false });
      }
      if (url.endsWith("/mini-chat/reset")) {
        return jsonResp({ error: "daemon busy" }, 500);
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();
  env.getResetBtn().click();
  await flushMicrotasks();

  assert.equal(env.api.isOpen(), true);
  assert.equal(env.bridgeEvents.destroyed, 0, "bridge preserved when reset fails");
  assert.equal(env.getUnavailableHost().hidden, false, "error banner shown");
  assert.equal(env.getResetBtn().disabled, false, "reset button re-enabled after failure");
  assert.equal(env.doc.activeElement, env.getInput(), "input stays focused");
});

test("failed reset holds pending digest settled before reset fails, then applies ok/error and clears sending", async () => {
  const ctx = setupDeferredResetEnv({ miniReplyId: "mini-1", historyPreview: "draft 1" });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getDigestBtn().click();
  await flushMicrotasks();
  assert.equal(env.getDigestInput()?.value, "draft 1");
  env.getDigestSendBtn()!.click();
  assert.equal(env.getDigestSendBtn()?.disabled, true);
  assert.equal(env.getDigestSendBtn()?.textContent, "js.cq.digest.sending");

  env.getResetBtn().click();
  assert.equal(env.getResetBtn().disabled, true);
  assert.equal(env.getDigestBtn().disabled, true);

  ctx.gate.digest(0).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:00:00Z" }));
  await flushMicrotasks();
  assert.equal(env.getDigestHost().hidden, false, "digest outcome held while reset pending");
  assert.equal(env.getDigestSendBtn()?.disabled, true);
  assert.equal(env.getDigestConfirmHost().hidden, true);

  ctx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(env.getResetBtn().disabled, false);
  assert.equal(env.getDigestBtn().disabled, false);
  assert.equal(env.getDigestHost().hidden, true, "digest preview closes after reset fails and ok applies");
  assert.equal(env.getDigestConfirmHost().hidden, false, "digest confirmation renders after reset fails");

  // Digest error settled while reset is pending -> held until reset fails, then retryable (not stuck sending).
  env.getDigestBtn().click();
  await flushMicrotasks();
  env.getDigestInput()!.value = "draft 2";
  env.getDigestSendBtn()!.click();
  env.getResetBtn().click();

  ctx.gate.digest(1).resolve(jsonResp({ error: "digest failed" }, 500));
  await flushMicrotasks();
  assert.equal(env.getDigestErr(), undefined, "digest error held while reset pending");
  assert.equal(env.getDigestSendBtn()?.disabled, true);

  ctx.gate.reset(1).resolve(jsonResp({ error: "daemon busy 2" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy 2");
  assert.equal(env.getDigestErr()?.textContent, "digest failed");
  assert.equal(env.getDigestSendBtn()?.disabled, false, "digest send button re-enabled after failure");
  assert.equal(env.getDigestSendBtn()?.textContent, "js.cq.digest.retry");
  assert.equal(env.getDigestCancelBtn()?.disabled, false);

  env.getDigestSendBtn()!.click();
  ctx.gate.digest(2).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:01:00Z" }));
  await flushMicrotasks();
  assert.equal(env.getDigestHost().hidden, true);
  assert.equal(env.getDigestConfirmHost().hidden, false);
});

test("failed reset applies pending digest settled after reset fails and clears sending", async () => {
  const ctx = setupDeferredResetEnv({ miniReplyId: "mini-1", historyPreview: "after reset" });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getDigestBtn().click();
  await flushMicrotasks();
  env.getDigestSendBtn()!.click();
  env.getResetBtn().click();

  ctx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(env.getResetBtn().disabled, false);
  assert.equal(env.getDigestHost().hidden, false);
  assert.equal(env.getDigestSendBtn()?.disabled, true, "digest still sending while request in flight");

  ctx.gate.digest(0).resolve(jsonResp({ error: "digest failed" }, 500));
  await flushMicrotasks();
  assert.equal(env.getDigestErr()?.textContent, "digest failed");
  assert.equal(env.getDigestSendBtn()?.disabled, false, "digest sending cleared after reset failure");
  assert.equal(env.getDigestSendBtn()?.textContent, "js.cq.digest.retry");

  env.getDigestSendBtn()!.click();
  env.getResetBtn().click();
  ctx.gate.reset(1).resolve(jsonResp({ error: "daemon busy 2" }, 500));
  await flushMicrotasks();
  ctx.gate.digest(1).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:02:00Z" }));
  await flushMicrotasks();
  assert.equal(env.getDigestHost().hidden, true);
  assert.equal(env.getDigestConfirmHost().hidden, false);
});

test("failed reset holds first ensure settled before reset fails, preserves pending count, and continues send", async () => {
  const ctx = setupDeferredResetEnv({ harnesses: ["claude", "codex"] });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getInput().parentNode!.children[2]!.click();
  env.doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-hpick-opt"))!.click();
  env.typeText("hello first");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(ctx.calls.ensure(), 1);
  assert.equal(ctx.calls.send(), 0);
  assert.equal(env.getResetBtn().disabled, false);

  env.getResetBtn().click();
  assert.equal(env.getResetBtn().disabled, true);
  assert.equal(env.composerState.sendDisabled, true);
  env.typeText("blocked send");
  env.submitInput();
  env.getResetBtn().click();
  assert.equal(ctx.calls.ensure(), 1, "new send blocked while reset pending");
  assert.equal(ctx.calls.reset(), 1, "duplicate reset blocked while reset pending");

  ctx.gate.ensure(0).resolve(jsonResp({ error: "ensure boom" }, 500));
  await flushMicrotasks();
  assert.equal(env.getUnavailableHost().hidden, true, "ensure error held while reset pending");

  ctx.gate.reset(0).resolve(jsonResp({ error: "reset boom" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "ensure boom");
  assert.equal(env.getInput().value, "blocked send", "user typing preserved on failure");
  assert.equal(env.getResetBtn().disabled, false, "pending harness op keeps reset enabled (count 2 -> 1)");

  ctx.gate.harness(0).resolve(jsonResp({ error: "harness boom" }, 503));
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, true, "exact pending count drops 1 -> 0 with no session");

  // First ensure succeeding before reset fails -> continues to send only after reset fails.
  const ctx2 = setupDeferredResetEnv({});
  ctx2.env.api.open();
  await flushMicrotasks();
  ctx2.env.typeText("hello ok");
  ctx2.env.submitInput();
  await flushMicrotasks();

  ctx2.env.getResetBtn().click();
  ctx2.gate.ensure(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx2.env.bridgeEvents.created.length, 0, "ensure success held while reset pending");
  assert.equal(ctx2.calls.send(), 0, "send does not start while reset pending");

  ctx2.gate.reset(0).resolve(jsonResp({ error: "reset failed" }, 500));
  await flushMicrotasks();
  assert.deepEqual(ctx2.env.bridgeEvents.created, ["mini-1"], "ensure state applied after reset fails");
  assert.equal(ctx2.calls.send(), 1, "send continues after reset fails");

  ctx2.gate.send(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true }));
  await flushMicrotasks();
  assert.equal(ctx2.env.storageMap.has("ws.command_modal.draft.lead-a"), false);
  assert.equal(ctx2.env.getUnavailableHost().hidden, true);
});

test("failed reset preserves first ensure settled after reset fails and keeps exact pending count", async () => {
  const ctx = setupDeferredResetEnv({ harnesses: ["claude", "codex"] });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();

  env.getInput().parentNode!.children[2]!.click();
  env.doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-hpick-opt"))!.click();
  env.typeText("late ensure");
  env.submitInput();
  await flushMicrotasks();

  env.getResetBtn().click();
  ctx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(env.getResetBtn().disabled, false, "reset stays enabled while ops remain pending");
  assert.equal(env.composerState.sendDisabled, false);

  ctx.gate.harness(0).resolve(jsonResp({ error: "harness err" }, 503));
  await flushMicrotasks();
  assert.equal(env.getResetBtn().disabled, false, "exact count preserves remaining ensure op (2 -> 1)");

  ctx.gate.ensure(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-2", iframe_url: "/s/mini-2", active: false, running: false }));
  await flushMicrotasks();
  assert.deepEqual(env.bridgeEvents.created, ["mini-2"]);
  assert.equal(ctx.calls.send(), 1, "ensure continues to send after reset fails");

  ctx.gate.send(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-2", iframe_url: "/s/mini-2", active: true, running: true }));
  await flushMicrotasks();
  assert.equal(env.getUnavailableHost().hidden, true);
  assert.equal(env.storageMap.has("ws.command_modal.draft.lead-a"), false);
});

test("successful reset suppresses held first ensure without continuing send and suppresses held/late digest", async () => {
  const ctx1 = setupDeferredResetEnv({});
  ctx1.env.api.open();
  await flushMicrotasks();
  ctx1.env.typeText("abort before send");
  ctx1.env.submitInput();
  await flushMicrotasks();
  ctx1.env.getResetBtn().click();

  ctx1.gate.ensure(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-stale", iframe_url: "/s/mini-stale", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx1.calls.send(), 0, "send blocked while reset pending");
  assert.equal(ctx1.env.bridgeEvents.created.length, 0);

  ctx1.gate.reset(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx1.calls.send(), 0, "successful reset prevents first ensure from continuing to send");
  assert.equal(ctx1.env.bridgeEvents.created.length, 0);
  assert.equal(ctx1.env.getInput().value, "");
  assert.equal(ctx1.env.storageMap.has("ws.command_modal.draft.lead-a"), false);
  assert.equal(ctx1.env.getResetBtn().disabled, true);

  const ctx2 = setupDeferredResetEnv({ miniReplyId: "mini-1", historyPreview: "digest text" });
  ctx2.env.api.open();
  await flushMicrotasks();
  ctx2.env.getDigestBtn().click();
  await flushMicrotasks();
  ctx2.env.getDigestSendBtn()!.click();
  ctx2.env.getResetBtn().click();

  ctx2.gate.digest(0).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:00:00Z" }));
  await flushMicrotasks();
  assert.equal(ctx2.env.getDigestConfirmHost().hidden, true);

  ctx2.gate.reset(0).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctx2.env.getDigestConfirmHost().hidden, true, "held digest confirmation suppressed on reset success");
  assert.equal(ctx2.env.getDigestHost().hidden, true);
  assert.equal(ctx2.env.getDigestBtn().hidden, true);
  assert.equal(ctx2.env.getResetBtn().disabled, true);

  ctx2.env.api.close();
  ctx2.env.api.open();
  await flushMicrotasks();
  ctx2.env.getDigestBtn().click();
  await flushMicrotasks();
  ctx2.env.getDigestSendBtn()!.click();
  ctx2.env.getResetBtn().click();

  ctx2.gate.reset(1).resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false }));
  await flushMicrotasks();
  ctx2.gate.digest(1).resolve(jsonResp({ ok: true, to: "id:lead-a", sent_at: "2026-12-08T00:01:00Z" }));
  await flushMicrotasks();
  assert.equal(ctx2.env.getDigestConfirmHost().hidden, true, "late digest confirmation suppressed after reset success");
  assert.equal(ctx2.env.getDigestHost().hidden, true);
  assert.equal(ctx2.env.getResetBtn().disabled, true);
});
