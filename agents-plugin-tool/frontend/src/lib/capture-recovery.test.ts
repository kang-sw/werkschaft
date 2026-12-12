import { test } from "node:test";
import assert from "node:assert/strict";
import { classifyCaptureRecovery, captureKeys, removeCaptureVersions, mergeCaptureDraft, exactCaptureEvidence } from "./capture-recovery.ts";
import type { CaptureHandoff, RecoveryProof, CaptureDraft } from "./capture-recovery.ts";
const proof = (projection: string | null = "old"): RecoveryProof => ({
  stamp: "stamp", projection, hash: projection || "", deliveries: ["delivery"], cancels: ["cancel"], text: "old", at: 10,
});
const row = (handoff: CaptureHandoff["handoff"]): CaptureHandoff => ({
  handoff, supersedes: proof(), transferId: "transfer", transferHash: "exact-with-transfer",
});
test("done restores; pending requires positive complete supersedes proof", () => {
  assert.equal(classifyCaptureRecovery(row("done"), proof(null), null), "restore");
  assert.equal(classifyCaptureRecovery(row("pending"), proof(), null), "finish");
  for (const changed of [proof(null), { ...proof(), stamp: "other" }, { ...proof(), hash: "other" },
    { ...proof(), deliveries: [] }, { ...proof(), cancels: [] }])
    assert.equal(classifyCaptureRecovery(row("pending"), changed, null), "held");
  assert.equal(classifyCaptureRecovery({ ...row("pending"), supersedes: proof(null) }, proof(null), null), "held");
});
test("retiring correlates only exact projection including captureTransfer, even empty", () => {
  assert.equal(classifyCaptureRecovery(row("retiring"), proof("exact-with-transfer"), "transfer"), "retired");
  for (const [projection, transfer] of [[null,"transfer"], ["changed","transfer"], ["exact-with-transfer",null]] as const)
    assert.equal(classifyCaptureRecovery(row("retiring"), proof(projection), transfer), "held");
});
const capture = { start: 4, end: 20, kind: "capture", key: "window-1", payload: {
  capture: { card: "window", image: 1, raster: "ok" }, anchor: "[capture:window]",
} };
test("capsule tombstones remove stale anchors without deleting neighboring text", () => {
  const d = { text: "old [capture:window] after", capsules: [capture] };
  assert.deepEqual(captureKeys(d), ["window-1"]);
  const next = removeCaptureVersions(d, ["window-1"]);
  assert.equal(next.text, "old  after");
  assert.deepEqual(next.capsules, []);
  assert.equal(d.text, "old [capture:window] after");
});
test("a capture-free stale window's independent text edit preserves the capture", () => {
  const base: CaptureDraft = { text: "old " };
  const current = { text: "old [capture:window]", capsules: [capture] };
  const incoming = { text: "new " };
  const merged = mergeCaptureDraft(current, incoming, base);
  assert.equal(merged.conflict, null);
  assert.equal(merged.draft.text, "new [capture:window]");
  assert.deepEqual(captureKeys(merged.draft), ["window-1"]);
});
test("overlapping changes preserve a whole recoverable version, never silently discard it", () => {
  const a = { text: "first", capsules: [] }, b = { text: "second", capsules: [] };
  assert.deepEqual(mergeCaptureDraft(a,b,{text:"old"}), { draft:b,conflict:a });
});
test("evidence requires an exact actual identified later user message", () => {
  assert.equal(exactCaptureEvidence("old", 10, [{ text:"old",at:11,id:"actual" }]), "old");
  for (const item of [{text:"old",at:10,id:"actual"},{text:"old",at:12,id:""},{text:"old plus",at:12,id:"actual"}])
    assert.equal(exactCaptureEvidence("old",10,[item]), "");
});
