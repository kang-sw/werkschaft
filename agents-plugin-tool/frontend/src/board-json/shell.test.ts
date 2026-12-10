import assert from "node:assert/strict";
import test from "node:test";
import { shellChanges } from "./shell.ts";

test("shell diff changes counters without claiming unchanged lazy history or topics", () => {
  const previous = [
    { key: "closed", html: "closed cursor" },
    { key: "history:old", html: "deferred old" },
    { key: "reply", html: "idle controls" },
  ];
  const next = previous.map(node => node.key === "reply" ? { ...node, html: "answerable controls" } : node);
  assert.deepEqual(shellChanges(previous, next), { changed: [next[2]], removed: [] });
  assert.deepEqual(shellChanges(next, next), { changed: [], removed: [] });
});

test("shell diff adds and removes deferred roots by identity with equal bytes", () => {
  const old = { key: "history:old", html: "same" };
  const next = { key: "history:new", html: "same" };
  assert.deepEqual(shellChanges([old], [next]), { changed: [next], removed: [old] });
  assert.deepEqual(shellChanges([old], []), { changed: [], removed: [old] });
});
