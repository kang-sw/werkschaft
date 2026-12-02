import assert from "node:assert/strict";
import { test } from "node:test";
import { applyStudioPreview, parseStudioPreview, STUDIO_PREVIEW_MAX_AGE_MS } from "./preview.ts";
import type { StudioPreviewHandlers } from "./preview.ts";

const now = 1_000_000;
const raw = (data: Record<string, unknown>) => JSON.stringify({ id: "abc", pack_id: "one", issued_ms: now, action: "play", ...data });

test("parse keeps own-pack fresh commands and drops foreign, stale, or malformed ones", () => {
  assert.deepEqual(parseStudioPreview(raw({ action: "seek", time_sec: 1.5, clip_key: "", std_ref: 3 }), "one", now), { id: "abc", action: "seek", timeSec: 1.5 });
  assert.deepEqual(parseStudioPreview(raw({ action: "select", std_ref: "std:motion/nod" }), "one", now), { id: "abc", action: "select", stdRef: "std:motion/nod" });
  for (const text of [raw({ pack_id: "two" }), raw({ issued_ms: now - STUDIO_PREVIEW_MAX_AGE_MS - 1 }), raw({ issued_ms: "now" }),
    raw({ action: "exec" }), raw({ id: "x".repeat(65) }), raw({ id: "a b" }), "{", "null"]) {
    assert.equal(parseStudioPreview(text, "one", now), undefined, text);
  }
});

test("apply dispatches each action and refuses unknown targets after one reload", async () => {
  const calls: string[] = [];
  let clips = ["hips"];
  const handlers: StudioPreviewHandlers = {
    async selectClip(key) { calls.push("clip:" + key); }, async selectStd(ref) { calls.push("std:" + ref); },
    setPlaying(value) { calls.push("play:" + value); }, seek(at) { calls.push("seek:" + at); },
    async reload() { calls.push("reload"); clips = [...clips, "fresh"]; }
  };
  const known = { clip: (key: string) => clips.includes(key), std: (ref: string) => ref === "std:motion/nod", duration: () => 2 };
  await applyStudioPreview({ id: "1", action: "select", clipKey: "hips" }, handlers, known);
  await applyStudioPreview({ id: "2", action: "select", clipKey: "fresh" }, handlers, known);
  await applyStudioPreview({ id: "3", action: "select", stdRef: "std:motion/nod" }, handlers, known);
  await applyStudioPreview({ id: "4", action: "pause" }, handlers, known);
  await applyStudioPreview({ id: "5", action: "seek", timeSec: 5 }, handlers, known);
  await applyStudioPreview({ id: "6", action: "seek", timeSec: -1 }, handlers, known);
  assert.deepEqual(calls, ["clip:hips", "reload", "clip:fresh", "std:std:motion/nod", "play:false", "play:false", "seek:2", "play:false", "seek:0"]);
  await assert.rejects(applyStudioPreview({ id: "7", action: "select", stdRef: "std:x/y" }, handlers, known), /Unknown std clip/);
  await assert.rejects(applyStudioPreview({ id: "8", action: "select" }, handlers, known), /needs clip_key/);
  await assert.rejects(applyStudioPreview({ id: "9", action: "seek" }, handlers, known), /needs time_sec/);
  await assert.rejects(applyStudioPreview({ id: "10", action: "select", clipKey: "gone" }, handlers, known), /Unknown clip gone/);
});
