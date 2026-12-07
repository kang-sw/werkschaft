import assert from "node:assert/strict";
import test from "node:test";
import {
  deferred,
  flushMicrotasks,
  jsonResp,
  makeDigestSentMsg,
  makeMiniStateMsg,
  makeTurnSettledMsg,
  setupDeferredResetEnv,
  setupModalHarness,
} from "./command-modal-helpers.test.ts";

test("exact sequence without pending HTTP: active=true -> pending reset -> turn settles -> reset fails immediately reflects nonrunning", async () => {
  const settledGetGate = deferred<Response>();
  const ctx = setupDeferredResetEnv({
    miniReplyId: "mini-1",
    active: true,
    running: true,
    onGetState: (_url, idx) => {
      if (idx === 0) {
        return jsonResp({
          lead_reply_id: "lead-a",
          mini_reply_id: "mini-1",
          iframe_url: "/s/mini-1",
          active: true,
          running: true,
        });
      }
      return settledGetGate.promise;
    },
  });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();
  assert.equal(env.composerState.running, true, "initially active/running");
  assert.equal(ctx.calls.getState(), 1);
  const bridge = env.bridgeEvents.latest()!;
  assert.ok(bridge, "bridge captured");

  // Pending reset with zero other HTTP requests in flight.
  env.getResetBtn().click();
  assert.equal(env.getResetBtn().disabled, true);
  assert.equal(env.composerState.running, true, "still running while reset pending");

  // Turn settles on the bridge while reset is pending: held, not dropped and not applied prematurely.
  bridge.options.onState?.(makeMiniStateMsg("mini-1", { active: true, running: false }));
  bridge.options.onTurnSettled?.(makeTurnSettledMsg("mini-1"));
  assert.equal(env.composerState.running, true, "held state does not mutate composer while reset pending");
  assert.equal(ctx.calls.getState(), 1, "held turn-settled does not fetch while reset pending");

  // Reset fails -> held state/settled replay immediately and reflect nonrunning BEFORE GET resolves.
  ctx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();
  assert.equal(env.composerState.running, false, "composer immediately reflects nonrunning on reset failure");
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(env.getResetBtn().disabled, false);
  assert.equal(env.bridgeEvents.destroyed, 0, "bridge preserved on reset failure");
  assert.equal(ctx.calls.getState(), 2, "replayed turn-settled triggers state refresh");

  settledGetGate.resolve(
    jsonResp({
      lead_reply_id: "lead-a",
      mini_reply_id: "mini-1",
      iframe_url: "/s/mini-1",
      active: false,
      running: false,
    }),
  );
  await flushMicrotasks();
  assert.equal(env.composerState.running, false);
  assert.equal(env.getBannerMsg()?.textContent, "daemon busy");
});

test("exact sequence variants: settled-only and state-only held during pending reset reflect nonrunning on failure", async () => {
  // Variant 1: only onTurnSettled arrives while reset is pending (no onState).
  const lateGet = deferred<Response>();
  const ctxSettledOnly = setupDeferredResetEnv({
    miniReplyId: "mini-1",
    active: true,
    running: true,
    onGetState: (_url, idx) =>
      idx === 0
        ? jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true })
        : lateGet.promise,
  });
  ctxSettledOnly.env.api.open();
  await flushMicrotasks();
  const b1 = ctxSettledOnly.env.bridgeEvents.latest()!;

  ctxSettledOnly.env.getResetBtn().click();
  b1.options.onTurnSettled?.(makeTurnSettledMsg("mini-1"));
  assert.equal(ctxSettledOnly.env.composerState.running, true);

  ctxSettledOnly.gate.reset(0).resolve(jsonResp({ error: "reset err 1" }, 500));
  await flushMicrotasks();
  assert.equal(ctxSettledOnly.env.composerState.running, false, "settled-only replay immediately clears running");
  assert.equal(ctxSettledOnly.calls.getState(), 2);

  lateGet.resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false }));
  await flushMicrotasks();
  assert.equal(ctxSettledOnly.env.composerState.running, false);

  // Variant 2: only onState(running: false) arrives while reset is pending (no onTurnSettled).
  const ctxStateOnly = setupDeferredResetEnv({ miniReplyId: "mini-2", active: true, running: true });
  ctxStateOnly.env.api.open();
  await flushMicrotasks();
  const b2 = ctxStateOnly.env.bridgeEvents.latest()!;

  ctxStateOnly.env.getResetBtn().click();
  b2.options.onState?.(makeMiniStateMsg("mini-2", { running: false }));
  assert.equal(ctxStateOnly.env.composerState.running, true);

  ctxStateOnly.gate.reset(0).resolve(jsonResp({ error: "reset err 2" }, 500));
  await flushMicrotasks();
  assert.equal(ctxStateOnly.env.composerState.running, false, "state-only replay clears running");
  assert.equal(ctxStateOnly.calls.getState(), 1, "no extra GET when only state arrived");
});

test("companion success-discard: held bridge state/settled/digest are discarded by epoch on reset success", async () => {
  const ctx = setupDeferredResetEnv({
    miniReplyId: "mini-1",
    active: true,
    running: true,
  });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();
  assert.equal(env.composerState.running, true);
  assert.equal(ctx.calls.getState(), 1);
  const oldBridge = env.bridgeEvents.latest()!;

  env.getResetBtn().click();
  oldBridge.options.onState?.(makeMiniStateMsg("mini-1", { running: false }));
  oldBridge.options.onTurnSettled?.(makeTurnSettledMsg("mini-1"));
  oldBridge.options.onDigestSent?.(makeDigestSentMsg("mini-1", { ok: true }));

  ctx.gate.reset(0).resolve(
    jsonResp({
      lead_reply_id: "lead-a",
      mini_reply_id: "",
      iframe_url: "",
      active: false,
      running: false,
    }),
  );
  await flushMicrotasks();

  assert.equal(env.composerState.running, false);
  assert.equal(env.bridgeEvents.destroyed, 1);
  assert.equal(env.getResetBtn().disabled, true);
  assert.equal(ctx.calls.getState(), 1, "discarded turn-settled never triggers refresh GET");
  assert.equal(env.getDigestConfirmHost().hidden, true, "discarded digest-sent never renders confirmation");

  // Old captured bridge callbacks invoked after epoch advance remain inert.
  oldBridge.options.onState?.(makeMiniStateMsg("mini-1", { running: true }));
  oldBridge.options.onTurnSettled?.(makeTurnSettledMsg("mini-1"));
  oldBridge.options.onDigestSent?.(makeDigestSentMsg("mini-1", { ok: true }));
  await flushMicrotasks();
  assert.equal(env.composerState.running, false);
  assert.equal(ctx.calls.getState(), 1);
  assert.equal(env.getDigestConfirmHost().hidden, true);
});

test("replay runs before releasing HTTP waiters so paused stale GET cannot overwrite replayed nonrunning state", async () => {
  const pausedGet = deferred<Response>();
  let getCount = 0;
  const resetGate = deferred<Response>();

  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat") && method === "GET") {
        getCount++;
        if (getCount === 1) {
          return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true });
        }
        if (getCount === 2) return pausedGet.promise;
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false });
      }
      if (url.endsWith("/mini-chat/reset")) return resetGate.promise;
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();
  const bridge = env.bridgeEvents.latest()!;

  // Start a second GET /mini-chat via close+open, then start reset before it resolves.
  env.api.close();
  env.api.open();
  env.getResetBtn().click();

  // Stale GET resolves with active=true while reset is pending -> pauses at waitForPendingReset().
  pausedGet.resolve(jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true }));
  await flushMicrotasks(2);

  // Bridge receives state(running: false) while reset is pending.
  bridge.options.onState?.(makeMiniStateMsg("mini-1", { running: false }));

  // Reset fails: replay runs BEFORE settlement.resolve(), bumping miniStateGen so pausedGet is discarded.
  resetGate.resolve(jsonResp({ error: "reset failed" }, 500));
  await flushMicrotasks();

  assert.equal(env.composerState.running, false, "paused stale GET did not revert nonrunning state");
  assert.equal(env.getBannerMsg()?.textContent, "reset failed");
});

test("modal close clears held bridge events so subsequent reset failure does not replay them", async () => {
  const ctx = setupDeferredResetEnv({
    miniReplyId: "mini-1",
    active: true,
    running: true,
  });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();
  const bridge = env.bridgeEvents.latest()!;

  env.getResetBtn().click();
  bridge.options.onState?.(makeMiniStateMsg("mini-1", { running: false }));
  bridge.options.onTurnSettled?.(makeTurnSettledMsg("mini-1"));
  bridge.options.onDigestSent?.(makeDigestSentMsg("mini-1", { ok: true }));

  env.api.close();
  assert.equal(env.api.isOpen(), false);

  ctx.gate.reset(0).resolve(jsonResp({ error: "reset boom" }, 500));
  await flushMicrotasks();

  assert.equal(ctx.calls.getState(), 1, "cleared turn-settled does not trigger GET after close");
  assert.equal(env.getDigestConfirmHost().hidden, true, "cleared digest-sent does not render after close");
  assert.equal(env.composerState.running, true, "cleared onState does not mutate state after close");
});

test("lead switch clears held bridge events and old bridge callback identity cannot mutate new lead", async () => {
  const resetGateA = deferred<Response>();
  const getCalls: string[] = [];

  const env = setupModalHarness({
    leadRid: "lead-a",
    fetchImpl: async (url, init) => {
      const method = init?.method ?? "GET";
      if (url.endsWith("/mini-chat") && method === "GET") {
        getCalls.push(url);
        if (url.includes("/s/lead-a/")) {
          return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-a", iframe_url: "/s/mini-a", active: true, running: true });
        }
        return jsonResp({ lead_reply_id: "lead-b", mini_reply_id: "mini-b", iframe_url: "/s/mini-b", active: true, running: true });
      }
      if (url.includes("/s/lead-a/") && url.endsWith("/mini-chat/reset")) {
        return resetGateA.promise;
      }
      return jsonResp({}, 404);
    },
  });

  env.api.open();
  await flushMicrotasks();
  assert.equal(env.api.activeLeadRid(), "lead-a");
  assert.equal(env.composerState.running, true);
  const bridgeA = env.bridgeEvents.captured[0]!;
  assert.equal(bridgeA.initialRid, "mini-a");

  // Hold events on lead-a while reset is pending, then switch to lead-b.
  env.getResetBtn().click();
  bridgeA.options.onState?.(makeMiniStateMsg("mini-a", { running: false }));
  bridgeA.options.onTurnSettled?.(makeTurnSettledMsg("mini-a"));
  bridgeA.options.onDigestSent?.(makeDigestSentMsg("mini-a", { ok: true }));

  env.setLead("lead-b");
  env.api.open();
  await flushMicrotasks();
  assert.equal(env.api.activeLeadRid(), "lead-b");
  assert.equal(bridgeA.isDestroyed(), true);
  assert.equal(env.composerState.running, true);
  const getCountOnLeadB = getCalls.length;

  // Failing lead-a reset must not surface errors or replay onto lead-b.
  resetGateA.resolve(jsonResp({ error: "lead-a reset failed" }, 500));
  await flushMicrotasks();
  assert.equal(env.getUnavailableHost().hidden, true);
  assert.equal(env.composerState.running, true);
  assert.equal(getCalls.length, getCountOnLeadB);

  // Directly invoking captured callbacks from bridgeA must NEVER mutate lead-b.
  bridgeA.options.onState?.(makeMiniStateMsg("mini-a", { running: false }));
  bridgeA.options.onTurnSettled?.(makeTurnSettledMsg("mini-a"));
  bridgeA.options.onDigestSent?.(makeDigestSentMsg("mini-a", { ok: true }));
  bridgeA.options.onShortcut?.({ wsMiniFrame: "shortcut", rid: "mini-a", mode: "toggle", key: "ctrl-space" });
  bridgeA.options.onEscape?.({ wsMiniFrame: "escape", rid: "mini-a" });
  await flushMicrotasks();

  assert.equal(env.api.isOpen(), true, "stale bridgeA shortcut/escape cannot close lead-b modal");
  assert.equal(env.composerState.running, true, "stale bridgeA state cannot mutate lead-b running");
  assert.equal(getCalls.length, getCountOnLeadB, "stale bridgeA turn-settled cannot refresh lead-b");
  assert.equal(env.getDigestConfirmHost().hidden, true, "stale bridgeA digest cannot show on lead-b");

  // Switching back to lead-a creates a fresh epoch/bridge; bridgeA remains permanently inert.
  env.setLead("lead-a");
  env.api.open();
  await flushMicrotasks();
  const getCountOnReturnA = getCalls.length;
  assert.equal(env.composerState.running, true);

  bridgeA.options.onState?.(makeMiniStateMsg("mini-a", { running: false }));
  bridgeA.options.onTurnSettled?.(makeTurnSettledMsg("mini-a"));
  bridgeA.options.onDigestSent?.(makeDigestSentMsg("mini-a", { ok: true }));
  await flushMicrotasks();

  assert.equal(env.composerState.running, true, "stale bridgeA cannot mutate reopened lead-a");
  assert.equal(getCalls.length, getCountOnReturnA);
  assert.equal(env.getDigestConfirmHost().hidden, true);
});

test("held send success active=true + state-only bridge idle replay + reset failure keeps composer idle and clears draft", async () => {
  const ctx = setupDeferredResetEnv({
    miniReplyId: "mini-1",
    active: false,
    running: false,
  });
  const { env } = ctx;

  env.api.open();
  await flushMicrotasks();
  assert.equal(env.composerState.running, false);
  const bridge = env.bridgeEvents.latest()!;
  assert.ok(bridge);

  // Submit prompt: draft saved while send HTTP request is in flight.
  env.typeText("held prompt");
  env.submitInput();
  await flushMicrotasks();
  assert.equal(ctx.calls.send(), 1);
  assert.equal(env.storageMap.get("ws.command_modal.draft.lead-a"), "held prompt");
  assert.equal(env.getResetBtn().disabled, false, "pending send enables reset");

  // Start pending reset, then resolve send active=true while reset is pending (waits on gate).
  env.getResetBtn().click();
  assert.equal(env.getResetBtn().disabled, true);
  ctx.gate.send(0).resolve(
    jsonResp({
      lead_reply_id: "lead-a",
      mini_reply_id: "mini-1",
      iframe_url: "/s/mini-1",
      active: true,
      running: true,
    }),
  );
  await flushMicrotasks();
  assert.equal(env.composerState.running, false, "held send snapshot waits behind reset gate");
  assert.equal(env.storageMap.get("ws.command_modal.draft.lead-a"), "held prompt", "draft not cleared while waiting");

  // State-only bridge idle event (running=false) arrives while reset is pending.
  bridge.options.onState?.(makeMiniStateMsg("mini-1", { active: false, running: false }));
  assert.equal(ctx.calls.getState(), 1);

  // Reset fails: bridge state-only idle replay bumps miniStateGen before held send wakes.
  ctx.gate.reset(0).resolve(jsonResp({ error: "reset busy" }, 500));
  await flushMicrotasks();

  assert.equal(env.composerState.running, false, "composer stays idle when held send snapshot is stale");
  assert.equal(env.storageMap.has("ws.command_modal.draft.lead-a"), false, "send draft clear still completes");
  assert.equal(env.getInput().value, "");
  assert.equal(env.getUnavailableHost().hidden, true, "send success clears reset error banner");
  assert.equal(env.getResetBtn().disabled, false, "exact pending count drops 1 -> 0 with active session");
  assert.equal(ctx.calls.getState(), 1, "no extra GET triggered by state-only replay");
  assert.equal(env.bridgeEvents.destroyed, 0);
});

test("stale snapshots for stop, harness, and ensure are skipped while preserving mutation effects, counts, and unavailable state", async () => {
  // 1. Held stop active=true + state-only idle replay + reset failure keeps composer idle and exact pending count.
  const stopCtx = setupDeferredResetEnv({
    miniReplyId: "mini-1",
    active: true,
    running: true,
    harnesses: ["claude", "codex"],
  });
  stopCtx.env.api.open();
  await flushMicrotasks();
  const bStop = stopCtx.env.bridgeEvents.latest()!;

  stopCtx.env.triggerStop();
  await flushMicrotasks();
  assert.equal(stopCtx.calls.stop(), 1);

  stopCtx.env.getResetBtn().click();
  stopCtx.gate.stop(0).resolve(
    jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true }),
  );
  await flushMicrotasks();
  bStop.options.onState?.(makeMiniStateMsg("mini-1", { active: false, running: false }));
  stopCtx.gate.reset(0).resolve(jsonResp({ error: "daemon busy" }, 500));
  await flushMicrotasks();

  assert.equal(stopCtx.env.composerState.running, false, "stale stop snapshot does not revert replayed idle");
  assert.equal(stopCtx.env.getBannerMsg()?.textContent, "daemon busy");
  assert.equal(stopCtx.env.getResetBtn().disabled, false, "pending stop count drops 1 -> 0");

  // 2. Held harness success active=true + state-only idle replay + reset failure preserves idle & closes picker;
  //    then 503 unavailable preserves idle state and keeps error inside picker.
  stopCtx.env.getInput().parentNode!.children[2]!.click();
  const findOpt = (label: string) =>
    stopCtx.env.doc.body.querySelectorAll("*").find(
      (n) => n.classList.contains("cq-hpick-opt") && n.children.some((c) => c.textContent === label),
    );
  const codexOpt = findOpt("codex");
  assert.ok(codexOpt);
  codexOpt.click();
  await flushMicrotasks();
  assert.equal(stopCtx.calls.harness(), 1);

  stopCtx.env.getResetBtn().click();
  stopCtx.gate.harness(0).resolve(
    jsonResp({
      lead_reply_id: "lead-a",
      mini_reply_id: "mini-1",
      iframe_url: "/s/mini-1",
      active: true,
      running: true,
      available_harnesses: ["claude", "codex"],
      explicit: { harness: "codex" },
      resolved: { harness: "codex" },
    }),
  );
  await flushMicrotasks();
  bStop.options.onState?.(makeMiniStateMsg("mini-1", { active: false, running: false }));
  stopCtx.gate.reset(1).resolve(jsonResp({ error: "reset busy 2" }, 500));
  await flushMicrotasks();

  assert.equal(stopCtx.env.composerState.running, false, "stale harness snapshot does not make composer run");
  assert.equal(stopCtx.env.composerState.selection.harness, "codex", "successful switch survives failed reset replay");
  assert.equal(stopCtx.env.getPickerHost().hidden, true, "harness success still closes picker");
  assert.equal(stopCtx.env.getUnavailableHost().hidden, true, "harness success clears banner");
  assert.equal(stopCtx.env.getResetBtn().disabled, false, "pending harness count drops 1 -> 0");

  // Harness 503 unavailable preserves replayed idle state.
  stopCtx.env.getInput().parentNode!.children[2]!.click();
  const codexOpt2 = findOpt("codex");
  codexOpt2!.click();
  stopCtx.env.getResetBtn().click();
  bStop.options.onState?.(makeMiniStateMsg("mini-1", { active: false, running: false }));
  stopCtx.gate.harness(1).resolve(
    jsonResp({ error: "unavailable", code: "harness_missing", harness: "codex", message: "codex not installed" }, 503),
  );
  stopCtx.gate.reset(2).resolve(jsonResp({ error: "reset busy 3" }, 500));
  await flushMicrotasks();

  assert.equal(stopCtx.env.composerState.running, false, "harness 503 preserves idle state");
  assert.equal(stopCtx.env.getPickerHost().hidden, false, "harness 503 keeps picker open");
  assert.equal(stopCtx.env.doc.body.querySelectorAll("*").find((n) => n.classList.contains("cq-digest-err"))?.textContent, "codex not installed");
  assert.equal(stopCtx.env.getResetBtn().disabled, false, "pending count drops 1 -> 0 after 503");

  // Send 503 unavailable after state-only bridge idle replay preserves idle state and restores prompt.
  stopCtx.env.typeText("failing prompt");
  stopCtx.env.submitInput();
  await flushMicrotasks();
  stopCtx.env.getResetBtn().click();
  stopCtx.gate.send(0).resolve(
    jsonResp({ error: "unavailable", code: "harness_missing", harness: "codex", message: "codex offline" }, 503),
  );
  bStop.options.onState?.(makeMiniStateMsg("mini-1", { active: false, running: false }));
  stopCtx.gate.reset(3).resolve(jsonResp({ error: "reset busy 4" }, 500));
  await flushMicrotasks();

  assert.equal(stopCtx.env.composerState.running, false, "send 503 preserves replayed idle state");
  assert.equal(stopCtx.env.getBannerMsg()?.textContent, "codex offline");
  assert.equal(stopCtx.env.getInput().value, "failing prompt", "send 503 restores prompt");
  assert.equal(stopCtx.env.getResetBtn().disabled, false, "pending count drops 1 -> 0");

  // 3. Stale ensure snapshot (superseded by close+open GET before reset)
  //    is skipped after failed reset while ensure still continues to send and clears draft cleanly.
  let getIdx = 0;
  const ensureCtx = setupDeferredResetEnv({
    onGetState: () => {
      getIdx++;
      if (getIdx === 1) {
        return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "", iframe_url: "", active: false, running: false });
      }
      return jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-fresh", iframe_url: "/s/mini-fresh", active: false, running: false });
    },
  });
  ensureCtx.env.api.open();
  await flushMicrotasks();

  ensureCtx.env.typeText("ensure stale test");
  ensureCtx.env.submitInput();
  await flushMicrotasks();
  assert.equal(ensureCtx.calls.ensure(), 1);

  // Reopen bumps miniStateGen and applies mini-fresh (active=false) before reset.
  ensureCtx.env.api.close();
  ensureCtx.env.api.open();
  await flushMicrotasks();
  assert.equal(ensureCtx.env.bridgeEvents.latest()?.getCurrentRid(), "mini-fresh");

  ensureCtx.env.getResetBtn().click();
  ensureCtx.gate.ensure(0).resolve(
    jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-stale-ensure", iframe_url: "/s/mini-stale-ensure", active: true, running: true }),
  );
  await flushMicrotasks();

  ensureCtx.gate.reset(0).resolve(jsonResp({ error: "reset err" }, 500));
  await flushMicrotasks();

  assert.equal(ensureCtx.env.composerState.running, false, "stale ensure active=true snapshot not applied");
  assert.equal(ensureCtx.env.bridgeEvents.latest()?.getCurrentRid(), "mini-fresh", "newer GET state retained over stale ensure");
  assert.equal(ensureCtx.calls.send(), 1, "ensure mutation still continues to send");

  ensureCtx.gate.send(0).resolve(
    jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-fresh", iframe_url: "/s/mini-fresh", active: false, running: false }),
  );
  await flushMicrotasks();
  assert.equal(ensureCtx.env.storageMap.has("ws.command_modal.draft.lead-a"), false);
  assert.equal(ensureCtx.env.getUnavailableHost().hidden, true);
  assert.equal(ensureCtx.env.getResetBtn().disabled, false);

  // 4. Delayed stop resolving after a newer send stays ignored (generation captured before request).
  stopCtx.env.triggerStop();
  await flushMicrotasks();
  stopCtx.env.typeText("newer turn");
  stopCtx.env.submitInput();
  await flushMicrotasks();
  stopCtx.gate.send(1).resolve(
    jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true }),
  );
  await flushMicrotasks();
  assert.equal(stopCtx.env.composerState.running, true);

  stopCtx.gate.stop(1).resolve(
    jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: false, running: false }),
  );
  await flushMicrotasks();
  assert.equal(stopCtx.env.composerState.running, true, "delayed older stop cannot overwrite newer send active=true");
  assert.equal(stopCtx.env.getResetBtn().disabled, false);

  // 5. Digest-sent-only bridge hold replay does not falsely invalidate a held send active=true snapshot.
  const digestOnlyCtx = setupDeferredResetEnv({ miniReplyId: "mini-1", active: false, running: false });
  digestOnlyCtx.env.api.open();
  await flushMicrotasks();
  const bDigest = digestOnlyCtx.env.bridgeEvents.latest()!;

  digestOnlyCtx.env.typeText("digest sibling send");
  digestOnlyCtx.env.submitInput();
  await flushMicrotasks();
  digestOnlyCtx.env.getResetBtn().click();
  digestOnlyCtx.gate.send(0).resolve(
    jsonResp({ lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1", active: true, running: true }),
  );
  bDigest.options.onDigestSent?.(makeDigestSentMsg("mini-1", { ok: true }));
  digestOnlyCtx.gate.reset(0).resolve(jsonResp({ error: "reset err" }, 500));
  await flushMicrotasks();
  assert.equal(digestOnlyCtx.env.composerState.running, true, "digest-sent-only replay preserves held send active=true");
  assert.equal(digestOnlyCtx.env.getDigestConfirmHost().hidden, false);
  assert.equal(digestOnlyCtx.env.storageMap.has("ws.command_modal.draft.lead-a"), false);
});

for (const superseder of ["harness", "get"] as const) {
  test("delayed harness response cannot overwrite newer " + superseder + " selection", async () => {
    const state = (harness: string) => ({
      lead_reply_id: "lead-a", mini_reply_id: "mini-1", iframe_url: "/s/mini-1",
      active: false, running: false, available_harnesses: ["claude", "codex"],
      explicit: { harness }, resolved: { harness },
    });
    const ctx = setupDeferredResetEnv({
      miniReplyId: "mini-1",
      onGetState: (_url, index) => jsonResp(state(index === 0 ? "claude" : "codex")),
    });
    const { env } = ctx;
    env.api.open();
    await flushMicrotasks();
    const pick = (label: string) => {
      env.getInput().parentNode!.children[2]!.click();
      const option = env.doc.body.querySelectorAll("*").find(
        (n) => n.classList.contains("cq-hpick-opt") && n.children.some((c) => c.textContent === label),
      );
      assert.ok(option);
      option.click();
    };
    pick("claude");
    await flushMicrotasks();
    assert.equal(ctx.calls.harness(), 1);
    if (superseder === "harness") {
      pick("codex");
      await flushMicrotasks();
      ctx.gate.harness(1).resolve(jsonResp(state("codex")));
    } else {
      // Reopening starts an authoritative GET while the older mutation is in flight.
      env.api.open();
    }
    await flushMicrotasks();
    assert.equal(env.composerState.selection.harness, "codex");
    ctx.gate.harness(0).resolve(jsonResp(state("claude")));
    await flushMicrotasks();
    assert.equal(env.composerState.selection.harness, "codex", "newer selection survives delayed response");
    env.api.close();
  });
}
