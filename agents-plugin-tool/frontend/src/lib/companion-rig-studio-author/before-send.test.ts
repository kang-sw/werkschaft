import assert from "node:assert/strict";
import { test } from "node:test";
import { requestStudioBeforeSend } from "./before-send.ts";
import type { BeforeSendWindow, BeforeSendScheduler } from "./before-send.ts";

function fixture(search = "?frame=1&compact=1&studio=1") {
  const listeners = new Set<(event: MessageEvent) => void>();
  const timers = new Map<number, () => void>();
  const sent: { message: { reqId: string; wsCompanionCompact: string }; origin: string }[] = [];
  let nextTimer = 0;
  let throwPost = false;
  const parent = { postMessage(message: unknown, origin: string) {
    if (throwPost) throw new Error("transport failed");
    sent.push({ message: message as typeof sent[number]["message"], origin });
  } };
  const frame: BeforeSendWindow = {
    location: { search, origin: "https://studio.test" }, parent,
    addEventListener(_type, receive) { listeners.add(receive); },
    removeEventListener(_type, receive) { listeners.delete(receive); },
  };
  const scheduler: BeforeSendScheduler = {
    setTimeout(callback, delay) { assert.equal(delay, 5000); timers.set(++nextTimer, callback); return nextTimer; },
    clearTimeout(handle) { timers.delete(handle as number); },
  };
  function ack(data: unknown, origin = frame.location.origin, source: unknown = parent) {
    for (const receive of [...listeners]) receive({ data, origin, source } as MessageEvent);
  }
  return { frame, scheduler, listeners, timers, sent, ack,
    failPost() { throwPost = true; }, timeout() { for (const callback of [...timers.values()]) callback(); } };
}

test("only same-origin parent and correlated unique ack can permit Studio send; all cleanup runs", async () => {
  const f = fixture();
  let done = false;
  const first = requestStudioBeforeSend({ window: f.frame, scheduler: f.scheduler }).then(() => { done = true; });
  const second = requestStudioBeforeSend({ window: f.frame, scheduler: f.scheduler });
  assert.equal(f.sent[0]!.message.wsCompanionCompact, "before-send");
  assert.equal(f.sent[0]!.origin, "https://studio.test");
  assert.notEqual(f.sent[0]!.message.reqId, f.sent[1]!.message.reqId);
  const data = { wsCompanionCompact: "before-send-ack", reqId: f.sent[0]!.message.reqId, ok: true };
  f.ack(data, "https://evil.test");
  f.ack(data, undefined, {});
  f.ack({ ...data, reqId: "wrong" });
  f.ack({ ...data, wsCompanionCompact: "before-send" });
  await Promise.resolve();
  assert.equal(done, false);
  assert.equal(f.listeners.size, 2);
  f.ack(data);
  await first;
  assert.equal(f.listeners.size, 1);
  assert.equal(f.timers.size, 1);
  f.ack({ ...data, reqId: f.sent[1]!.message.reqId });
  await second;
  assert.equal(f.listeners.size, 0);
  assert.equal(f.timers.size, 0);
});

test("failed ack, timeout, malformed ack, and transport errors reject and clean up", async () => {
  for (const kind of ["failure", "timeout", "malformed", "transport"]) {
    const f = fixture();
    if (kind === "transport") f.failPost();
    const pending = requestStudioBeforeSend({ window: f.frame, scheduler: f.scheduler });
    const rejected = assert.rejects(pending, kind === "timeout" ? /5 seconds/ : kind === "transport" ? /transport failed/ : /conflict|save failed/);
    if (kind === "timeout") f.timeout();
    else if (kind !== "transport") f.ack({ wsCompanionCompact: "before-send-ack",
      reqId: f.sent[0]!.message.reqId, ok: kind === "malformed" ? "yes" : false,
      ...(kind === "failure" ? { error: "conflict" } : {}) });
    await rejected;
    assert.equal(f.listeners.size, 0);
    assert.equal(f.timers.size, 0);
  }
});

test("ordinary compact frames bypass immediately without messages/listeners/timers", async () => {
  for (const search of ["?frame=1&compact=1", "?studio=0", ""]) {
    const f = fixture(search);
    await requestStudioBeforeSend({ window: f.frame, scheduler: f.scheduler });
    assert.equal(f.sent.length, 0);
    assert.equal(f.listeners.size, 0);
    assert.equal(f.timers.size, 0);
  }
});
