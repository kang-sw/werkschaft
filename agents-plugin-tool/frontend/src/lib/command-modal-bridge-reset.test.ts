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
} from "./command-modal-test-helpers.ts";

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
