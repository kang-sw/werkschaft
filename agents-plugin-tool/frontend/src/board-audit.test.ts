import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createController, elapsed, readState } from "./board-audit.ts";
import type { AuditRuntime, AuditState } from "./board-audit.ts";

const start = Date.parse("2026-12-02T04:00:00Z");
const snapshot = (status: string, topic = "") => ({ status, topic, started_at: new Date(start).toISOString(), completed_at: new Date(start).toISOString() });
function fixture(post: AuditRuntime["post"] = async () => snapshot("running")) {
  let now = start, next = 0;
  const timers = new Map<number, () => void>();
  const updates: { state: AuditState; clock: boolean }[] = [];
  const requests: { topic: string; signal: AbortSignal }[] = [];
  const c = createController({ now: () => now,
    every: tick => { timers.set(++next, tick); return next; }, cancel: id => { timers.delete(id as number); },
    post: (topic, signal) => { requests.push({ topic, signal }); return post(topic, signal); },
    changed: (state, clock) => { updates.push({ state, clock }); },
  });
  return { c, timers, updates, requests,
    tick(ms: number) { now += ms; [...timers.values()].forEach(tick => tick()); },
  };
}

test("snapshot normalization handles unset timestamps and preserves proposal evidence as inert text", () => {
  assert.equal(readState(null), null);
  assert.equal(readState({ status: "unexpected" }), null);
  const state = readState({ status: "proposals", proposals: [null, { topic: "<img>", evidence_entries: ["e1", 5], reason: "<script>" }] });
  assert.deepEqual(state?.proposals[0], { topic: "<img>", kind: "", item_id: "", evidence_entries: ["e1"], reason: "<script>", suggested_action: "" });
  assert.equal(elapsed(new Date(start).toISOString(), start + 67000), "1:07");
  assert.equal(elapsed("", start), "0:00");
  assert.equal(elapsed(new Date(start + 1000).toISOString(), start), "0:00");
  assert.equal(readState({ status: "proposals", proposals: [{ item_id: 42 }] })?.proposals[0]?.item_id, "42");
  assert.equal(readState({ status: "proposals", proposals: [{ item_id: 0 }] })?.proposals[0]?.item_id, "");
});

test("one local clock runs only in transient states and sends no polling requests", () => {
  const f = fixture();
  assert.equal(f.timers.size, 0);
  f.c.update(snapshot("running", "topic-a"));
  assert.equal(f.timers.size, 1);
  f.tick(5000);
  assert.equal(f.updates.at(-1)?.clock, true);
  assert.equal(f.requests.length, 0);
  f.c.update(snapshot("proposals"));
  assert.equal(f.timers.size, 0);
  f.c.update(snapshot("error"));
  assert.equal(f.timers.size, 0);
});

test("clean results expire from completion time, including connection hydration", () => {
  const f = fixture();
  f.c.update(snapshot("clean"));
  assert.equal(f.c.cleanSeconds(), 4);
  f.tick(3000);
  assert.equal(f.c.cleanSeconds(), 1);
  f.tick(1000);
  assert.equal(f.c.state().status, "idle");
  assert.equal(f.timers.size, 0);
  f.c.update(snapshot("clean"));
  assert.equal(f.c.state().status, "idle", "old hydrated success cannot restart the countdown");
});

test("hidden tabs stop the timer and catch up on visibility", () => {
  const f = fixture();
  f.c.update(snapshot("clean")); f.c.visible(false);
  assert.equal(f.timers.size, 0);
  f.tick(10000); f.c.visible(true);
  assert.equal(f.c.state().status, "idle");
  f.c.update(snapshot("running")); f.c.visible(false); f.c.visible(true);
  assert.equal(f.timers.size, 1);
  f.c.dispose(); assert.equal(f.timers.size, 0);
});

test("the stream's completion wins over a late POST response", async () => {
  let resolve!: (value: unknown) => void;
  const f = fixture(() => new Promise(r => { resolve = r; }));
  const run = f.c.run("topic-a");
  assert.equal(f.c.state().topic, "topic-a");
  await f.c.run("topic-b");
  assert.equal(f.requests.length, 1, "a run disables all other start actions");
  f.c.update({ ...snapshot("proposals", "topic-a"), proposals: [{ topic: "topic-a", item_id: "a1" }] });
  resolve(snapshot("running", "topic-a")); await run;
  assert.equal(f.c.state().status, "proposals");
  assert.equal(f.timers.size, 0);
  f.c.dismiss(); assert.equal(f.c.state().status, "idle");
});

test("session disposal aborts requests and ignores old-session responses", async () => {
  let resolve!: (value: unknown) => void;
  const f = fixture(() => new Promise(r => { resolve = r; }));
  const run = f.c.run();
  f.c.dispose(); const count = f.updates.length;
  assert.equal(f.requests[0]?.signal.aborted, true);
  resolve(snapshot("clean")); await run;
  f.c.update(snapshot("proposals"));
  assert.equal(f.updates.length, count);
  assert.equal(f.timers.size, 0);
});

test("transport errors allow a scoped retry and malformed responses fail visibly", async () => {
  let calls = 0;
  const f = fixture(async () => { if (++calls === 1) throw new Error(); return { malformed: true }; });
  await f.c.run("topic-a");
  assert.equal(f.c.state().status, "error");
  assert.equal(f.c.state().topic, "topic-a");
  await f.c.run(f.c.state().topic);
  assert.deepEqual(f.requests.map(r => r.topic), ["topic-a", "topic-a"]);
  assert.equal(f.c.state().status, "error"); assert.equal(f.timers.size, 0);
});

test("all eleven locales supply the audit strings with matching interpolation fields", () => {
  const read = (lang: string): Record<string, string> => JSON.parse(readFileSync(new URL(`../../internal/wsi18n/tables/${lang}.json`, import.meta.url), "utf8"));
  const en = read("en"), keys = Object.keys(en).filter(k => k.startsWith("js.board.audit."));
  assert.equal(keys.length, 21);
  for (const lang of ["ko", "ja", "de", "es", "fr", "it", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) {
    const table = read(lang);
    for (const key of keys) {
      assert.ok(table[key]?.trim(), `${lang}: ${key}`);
      assert.deepEqual(table[key]!.match(/\{\d+\}/g), en[key]!.match(/\{\d+\}/g), `${lang}: ${key}`);
    }
  }
});
