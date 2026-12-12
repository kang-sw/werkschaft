import test from "node:test";
import assert from "node:assert/strict";
import { timeMs, orderQueue, countdown, prefill, launchBody, rejectBody, changedFromRequest, toggleView, newArrivals, distinctCount, pager, firstFrom, snippet } from "./session-hire-model.ts";

test("timeMs reads RFC 3339 text, digit strings, and numbers", () => {
  assert.equal(timeMs("2026-12-12T10:00:00Z"), Date.UTC(2026, 11, 12, 10));
  assert.equal(timeMs("1700000000000"), 1700000000000);
  assert.equal(timeMs(42), 42);
  assert.ok(Number.isNaN(timeMs("")));
  assert.ok(Number.isNaN(timeMs(undefined)));
  assert.ok(Number.isNaN(timeMs(Infinity)));
});

test("orderQueue is oldest first, id breaks ties, unreadable times sort last", () => {
  const got = orderQueue([
    { id: "c", created_at: "2026-12-12T10:02:00Z" },
    { id: "b", created_at: "2026-12-12T10:00:00Z" },
    { id: "z" },
    { id: "a", created_at: "2026-12-12T10:00:00Z" },
    { id: "", created_at: "2026-12-12T09:00:00Z" },
    { id: "d", created_at: "2026-12-12T09:59:00+00:00" },
  ]);
  assert.deepEqual(got.map((p) => p.id), ["d", "a", "b", "c", "z"]);
  assert.deepEqual(orderQueue(null), []);
});

test("countdown formats mm:ss and flags the last five minutes", () => {
  const now = 1_000_000;
  assert.deepEqual(countdown(now + 10 * 60_000, now), { text: "10:00", soon: false, expired: false, ms: 600_000 });
  const soon = countdown(now + 4 * 60_000 + 59_500, now);
  assert.equal(soon.text, "05:00");
  assert.equal(soon.soon, true);
  assert.equal(countdown(now + 5 * 60_000, now).soon, false);
  assert.equal(countdown(now + 65 * 60_000, now).text, "65:00");
  assert.deepEqual(countdown(now - 1, now), { text: "00:00", soon: true, expired: true, ms: 0 });
  assert.equal(countdown(NaN, now).expired, true);
});

test("prefill: the request wins; missing values fall back", () => {
  assert.deepEqual(prefill({ id: "x" }, null), {
    harness: "claude", provider: "", model: "", effort: "", label: "", permission_mode: "auto", plugin_isolation: "default",
  });
  assert.deepEqual(prefill({ id: "x", harness: "codex", model: "gpt-5", effort: "high", label: "fix" }, { harness: "claude", model: "opus", permission_mode: "auto" }), {
    harness: "codex", provider: "", model: "gpt-5", effort: "high", label: "fix", permission_mode: "default", plugin_isolation: "default",
  });
  assert.deepEqual(prefill({ id: "x" }, { harness: "codex", model: "m", effort: "low", provider: "p", permission_mode: "danger-full-access", plugin_isolation: "isolated" }), {
    harness: "codex", provider: "p", model: "m", effort: "low", label: "", permission_mode: "danger-full-access", plugin_isolation: "isolated",
  });
  const same = prefill({ id: "x", harness: "claude", effort: "max" }, { harness: "claude", model: "opus", effort: "low", permission_mode: "plan" });
  assert.equal(same.model, "opus");
  assert.equal(same.effort, "max");
  assert.equal(same.permission_mode, "plan");
});

test("launchBody keeps the owner's edits and normalizes", () => {
  const form = { ...prefill({ id: "x", harness: "codex", model: "gpt-5", label: "asked" }, null), harness: "claude", model: "sonnet", label: "  mine  ", plugin_isolation: "weird" };
  assert.deepEqual(launchBody(form), {
    harness: "claude", provider: "", model: "sonnet", effort: "", label: "mine", permission_mode: "default", plugin_isolation: "default",
  });
  assert.equal(launchBody(null).harness, "claude");
  assert.equal(launchBody({ plugin_isolation: "isolated" }).plugin_isolation, "isolated");
});

test("rejectBody trims and allows no reason", () => {
  assert.deepEqual(rejectBody("  too broad \n"), { reason: "too broad" });
  assert.deepEqual(rejectBody(""), { reason: "" });
  assert.deepEqual(rejectBody(undefined), { reason: "" });
});

test("changedFromRequest only flags fields the request named", () => {
  const p = { id: "x", harness: "codex", model: "gpt-5" };
  assert.deepEqual(changedFromRequest(p, { harness: "codex", model: "gpt-5", effort: "high" }), { harness: false, model: false, effort: false, any: false });
  assert.deepEqual(changedFromRequest(p, { harness: "claude", model: "gpt-5" }), { harness: true, model: false, effort: false, any: true });
  assert.equal(changedFromRequest(p, { harness: "codex", model: "" }).model, true);
});

test("toggleView disables locked sessions with a reason key", () => {
  assert.deepEqual(toggleView({ enabled: true }), { checked: true, disabled: false, reasonKey: "" });
  assert.deepEqual(toggleView({ enabled: false }), { checked: false, disabled: false, reasonKey: "" });
  assert.deepEqual(toggleView(null), { checked: false, disabled: false, reasonKey: "" });
  for (const lock of ["nested", "hired", "ended"]) {
    assert.deepEqual(toggleView({ enabled: true, locked: lock }), { checked: false, disabled: true, reasonKey: "js.hire.root.lock." + lock });
  }
  assert.equal(toggleView({ hired: true }).reasonKey, "js.hire.root.lock.hired");
  assert.equal(toggleView({ locked: "future" }).reasonKey, "js.hire.root.lock.unknown");
});

test("newArrivals stays quiet on first load and reports new ids once", () => {
  assert.deepEqual(newArrivals([], ["a", "b"], true), []);
  assert.deepEqual(newArrivals(["a", "b"], ["a", "c", "c", "b", "d"], false), ["c", "d"]);
  assert.deepEqual(newArrivals(new Set(["a"]), ["a"], false), []);
});

test("distinctCount, pager, firstFrom, snippet", () => {
  assert.equal(distinctCount(["a", "b", "a", ""]), 2);
  assert.deepEqual(pager(0, 0), { index: -1, total: 0, position: 0, hasPrev: false, hasNext: false });
  assert.deepEqual(pager(1, 3), { index: 1, total: 3, position: 2, hasPrev: true, hasNext: true });
  assert.deepEqual(pager(5, 3), { index: 2, total: 3, position: 3, hasPrev: true, hasNext: false });
  assert.deepEqual(pager(-2, 2), { index: 0, total: 2, position: 1, hasPrev: false, hasNext: true });
  const q = [{ id: "1", requester: "r1" }, { id: "2", requester: "r2" }, { id: "3", requester: "r2" }];
  assert.equal(firstFrom(q, "r2"), 1);
  assert.equal(firstFrom(q, "r9"), -1);
  assert.equal(snippet("  a\n  b  ", 10), "a b");
  assert.equal(snippet("abcdef", 4), "abc…");
});
