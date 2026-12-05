import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import { createPoseDraft } from "./pose-draft.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

const document = (value = 0): ClipV2Document => ({ schema: "ws-companion-clip/v2", key: "idle", loop: [0, 2], steps: [["bone", "head", [value, 0, 0]]] });
function fixture() {
  let current = document();
  let accept = true;
  const calls: { document: ClipV2Document; atS: number }[] = [];
  const previews: (ClipV2Document | null)[] = [], notices: string[] = [];
  const draft = createPoseDraft({
    getDocument: () => current,
    commit(next, atS) { calls.push({ document: next, atS }); if (!accept) return false; current = next; return true; },
    preview: next => previews.push(next), notice: reason => notices.push(reason),
  });
  draft.selection("pack", "idle");
  return { draft, calls, previews, notices, current: () => current, reject: () => { accept = false; } };
}

test("default off edits overlay only; anchor and net differences survive repeated edits", () => {
  const f = fixture();
  assert.deepEqual(f.draft.getDraftPoseState(), { dirty: false, auto_key: false, draft_at_s: null, deltas: [] });
  const next = document(1);
  assert.equal(f.draft.edit(next, .5), true);
  next.steps.length = 0;
  f.draft.edit(document(2), .5);
  f.draft.time(.5, false);
  assert.deepEqual(f.draft.getDraftPoseState(), { dirty: true, auto_key: false, draft_at_s: .5, deltas: [{ path: "/steps/0/2/0", before: 0, after: 2 }] });
  const overlay = f.draft.getOverlayDocument()!; overlay.steps.length = 0;
  assert.equal(f.draft.getOverlayDocument()!.steps.length, 1);
  assert.deepEqual(f.current(), document()); assert.equal(f.calls.length, 0);
  f.draft.edit(document(), .5);
  assert.equal(f.draft.getDraftPoseState().dirty, false);
  assert.equal(f.draft.getOverlayDocument(), null);
});

test("seek, playback, clip and pack switches clear overlay; only external dirty discard notifies", () => {
  const f = fixture();
  for (const action of [() => f.draft.time(1, false), () => f.draft.time(.5, true), () => f.draft.selection("pack", "other"), () => f.draft.selection("other", "other")]) {
    f.draft.edit(document(1), .5); action();
    assert.equal(f.draft.getOverlayDocument(), null);
  }
  assert.equal(f.notices.length, 0);
  f.draft.edit(document(1), .5); f.draft.discard("external"); f.draft.discard("external");
  assert.deepEqual(f.notices, ["external"]);
  assert.deepEqual(f.current(), document()); assert.equal(f.calls.length, 0);
});

test("manual and auto key invoke supplied commit once; rejected commit preserves draft", () => {
  const f = fixture();
  f.draft.edit(document(1), .5); f.draft.setAutoKey(true);
  assert.equal(f.calls.length, 0);
  f.draft.edit(document(2), .5);
  assert.equal(f.calls.length, 1); assert.equal(f.calls[0]!.atS, .5);
  assert.equal(f.draft.getOverlayDocument(), null);
  f.draft.setAutoKey(false); f.draft.edit(document(3), 1);
  assert.equal(f.calls.length, 1); assert.equal(f.draft.commit(), true);
  assert.equal(f.calls.length, 2); assert.equal(f.draft.commit(), false);
  f.reject(); f.draft.edit(document(4), 2);
  assert.equal(f.draft.commit(), false); assert.equal(f.draft.getDraftPoseState().draft_at_s, 2);
  assert.equal(f.draft.getDraftPoseState().dirty, true);
});

test("summary is bounded and detached; invalid times and missing document do nothing", () => {
  const f = fixture(), next = document();
  next.steps = Array.from({ length: 100 }, () => ["x".repeat(300), 1]);
  f.draft.edit(next, 0);
  const state = f.draft.getDraftPoseState();
  assert.equal(state.deltas.length, 64);
  assert.ok(state.deltas.every(d => d.path.length <= 256 && (typeof d.after !== "string" || d.after.length <= 128)));
  state.deltas.length = 0; assert.equal(f.draft.getDraftPoseState().deltas.length, 64);
  for (const at of [NaN, Infinity, -1, 601]) assert.equal(f.draft.edit(document(4), at), false);
  const empty = createPoseDraft({ getDocument: () => null, commit: () => { throw Error("unexpected"); }, preview: () => { throw Error("unexpected"); } });
  assert.equal(empty.edit(document(1), 0), false);
});

interface History {
  runTx(meta: { kind: string; key: string }, fn: () => void): void;
  undo(): void; redo(): void;
  getDebugState(): { undoCount: number; redoCount: number };
}
test("one supplied commit participates in the real classic history undo/redo, then caller may lock", () => {
  const companion: { rigStudioHistory?: { createHistoryManager(options: unknown): History } } = {};
  vm.runInNewContext(readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js", import.meta.url), "utf8"), { window: { WsCompanion: companion } });
  const items = new Map([["idle", { key: "idle", kind: "clip-v2", clip: document() }]]);
  const history = companion.rigStudioHistory!.createHistoryManager({ getItems: () => items, getCalibration: () => ({ props: {} }), getSelection: () => ({ selectedKey: "idle" }) });
  let commits = 0, locked = false;
  const draft = createPoseDraft({ getDocument: () => items.get("idle")!.clip, preview() {}, commit(next) {
    commits++;
    history.runTx({ kind: "item", key: "idle" }, () => { items.get("idle")!.clip = next; });
    return true;
  } });
  draft.edit(document(1), .5); draft.edit(document(2), .5);
  assert.equal(history.getDebugState().undoCount, 0);
  if (draft.commit()) locked = true;
  assert.equal(locked, true); assert.equal(commits, 1);
  assert.equal(history.getDebugState().undoCount, 1);
  history.undo(); assert.equal(JSON.stringify(items.get("idle")!.clip), JSON.stringify(document()));
  history.redo(); assert.equal(JSON.stringify(items.get("idle")!.clip), JSON.stringify(document(2)));
  assert.equal(draft.getDraftPoseState().dirty, false);
});

test("equivalent property order stays clean; same selection retains draft and seek reanchors", () => {
  const f = fixture(), base = document();
  assert.equal(f.draft.edit({ steps: base.steps, loop: base.loop, key: base.key, schema: base.schema }, .5), false);
  f.draft.edit(document(1), .5); f.draft.selection("pack", "idle");
  assert.equal(f.draft.getDraftPoseState().draft_at_s, .5);
  f.draft.time(1, false); f.draft.edit(document(2), 1);
  assert.equal(f.draft.commit(), true); assert.equal(f.calls[0]!.atS, 1);
});
