import { Element, Events, tick, deferred, asset, fixture } from "./workspace-fixture.test.ts";
import assert from "node:assert/strict";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { recompileStudioAsset } from "./asset.ts";
import type { StudioAsset } from "./asset.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";


test("initial stream reconciliation closes the catalog gap, preserves dirty AST, and cannot roll back a fresh SSE revision", async () => {
  const f = await fixture();
  f.manifest(async () => ({ clips_v2: { actions: [{ key: "hips" }, { key: "gap" }] } }));
  const local = await asset("hips", .3); f.get().clip = local.document; f.history.syncItemDirty(f.get());
  f.event().emit("open"); await tick();
  assert.equal(f.state.items.has("gap"), true, "clip written before initial SSE open is reconciled");
  assert.equal(JSON.stringify(f.get().clip), JSON.stringify(local.document), "reconcile preserves current user edits");
  const catalog = deferred<unknown>(); f.catalog(() => catalog.promise);
  f.event().emit("open"); await tick();
  f.event().emit("clip-v2-error", { pack_id: "one", path: "clips-v2/", etag: "fresh", error: "invalid directory" });
  catalog.resolve({ packs: [{ id: "one", rev: "stale" }] }); await f.workspace.flush();
  assert.equal(f.state.rev, "fresh", "catalog snapshot cannot overwrite a later SSE ETag");
  const ackCatalog = deferred<unknown>(); f.catalog(() => ackCatalog.promise);
  f.event().emit("open"); await tick();
  f.state.rev = "ack-fresh";
  ackCatalog.resolve({ packs: [{ id: "one", rev: "before-ack" }] }); await f.workspace.flush();
  assert.equal(f.state.rev, "ack-fresh", "catalog snapshot cannot overwrite a later PUT ACK either");
});

test("a std-seeded sentinel clip replaces the built-in placeholder as a saved v2 override", async () => {
  const f = await fixture();
  f.state.items.set("laptop_work", { key: "laptop_work", kind: "builtin", isSentinel: true, saved: false, clip: null, v2Asset: null });
  const seeded = await asset("laptop_work");
  f.event().emit("clip-v2-updated", { pack_id: "one", key: "laptop_work", source: "unpack", etag: "seeded", clip: seeded.document });
  await tick(); await f.workspace.flush();
  const item = f.state.items.get("laptop_work")!;
  assert.equal(item.kind, "clip-v2");
  assert.equal(item.saved, true);
  assert.equal(item.isSentinel, true);
  assert.ok(item.v2Asset, "the v2 clip is opened for editing");
  assert.equal(JSON.stringify(item.clip), JSON.stringify(seeded.document));
});

test("SSE owns deep AST snapshots with opaque compile contexts, fresh error ETag, and sibling path errors", async () => {
  const f = await fixture(), first = f.get().v2Asset!;
  const circular = { self: {} }; circular.self = circular;
  Object.assign(first, { circular });
  assert.equal(f.history.cloneItemSlice(f.get()).v2Asset, first);
  const next = await asset("hips", .2);
  f.open(async () => next);
  f.event().emit("clip-v2-updated", { pack_id: "one", key: "hips", etag: "r1", clip: next.document, source: "agent" });
  await f.workspace.flush();
  assert.notEqual(f.get().v2Asset, first);
  assert.deepEqual(f.get().clip, next.document);
  assert.equal(f.state.playTime, .4); assert.equal(f.state.v2Total, 14.4);
  f.history.undo(); f.workspace.restore();
  assert.equal(JSON.stringify(f.get().clip), JSON.stringify(first.document));
  f.history.redo(); f.workspace.restore();
  f.event().emit("clip-v2-error", { pack_id: "one", key: "hips", etag: "bad-rev", error: "invalid bytes" });
  await f.workspace.flush();
  assert.equal(f.state.rev, "bad-rev"); assert.equal(f.get().diskInvalid, true);
  f.history.undo(); f.workspace.restore();
  assert.equal(f.get().diskInvalid, false); assert.equal(f.get().dirty, true, "undo repairs disk-invalid baseline");
  f.event().emit("clip-v2-error", { pack_id: "one", path: "clips-v2/", etag: "dir-rev", error: "directory rejected" });
  await f.workspace.flush();
  f.workspace.saved("hips");
  assert.match(f.banners.at(-1)!, /clips-v2\/.*directory rejected/);
});

test("initial SSE open reconciles, and a deferred old-pack fetch cannot mutate a switched workspace", async () => {
  const f = await fixture(), catalog = deferred<unknown>();
  f.catalog(() => catalog.promise);
  f.event().emit("open"); await tick();
  f.state.packInfo = { id: "two", renderer: "vrm" }; f.state.rev = "two-rev";
  await f.workspace.pack();
  catalog.resolve({ packs: [{ id: "one", rev: "old-rev" }] });
  await tick(); assert.equal(f.state.rev, "two-rev");
  const oldOpen = deferred<StudioAsset>();
  f.open(() => oldOpen.promise);
  f.event().emit("clip-v2-updated", { pack_id: "two", key: "new", etag: "two-2", clip: (await asset("new")).document });
  await tick();
  f.state.packInfo = { id: "three", renderer: "vrm" }; f.state.rev = "three-rev";
  await f.workspace.pack(); oldOpen.resolve(await asset("new")); await tick();
  assert.equal(f.state.rev, "three-rev"); assert.equal(f.state.items.has("new"), false);
});

test("old ACK cannot drain a new active gesture; release resumes and before-send settles latest context", async () => {
  const f = await fixture(), ack = deferred<void>(); let count = 0;
  f.workspace.setAutoKey!(true);
  f.get().clip = recompileStudioAsset(f.get().v2Asset!, (await asset("hips", .1)).document).document;
  f.history.syncItemDirty(f.get());
  f.S.saveDirtyBatch = async () => {
    count++; const submitted = f.history.cloneItemSlice(f.get());
    if (count === 1) await ack.promise;
    f.history.recordSavedItem(f.get(), submitted);
  };
  const saving = f.workspace.flush(); await tick();
  f.workspace.pose(); f.workspace.gizmoState(true); f.workspace.gizmoMove();
  ack.resolve(); await assert.rejects(saving, /active Studio edit/);
  assert.equal(count, 1, "no second PUT while pointer gesture is active");
  f.workspace.gizmoState(false); await f.workspace.flush(); assert.equal(count, 2);
  const frame = f.nodes.get("studioChat")!;
  f.messages.get("message")!({ origin: "http://studio.test", source: frame.contentWindow, data: { wsCompanionCompact: "before-send", reqId: "now" } });
  await tick();
  assert.ok(f.contexts.length);
  assert.equal(f.contexts.at(-1)!.playhead_s, .4);
  const tweaks = f.contexts.at(-1)!.recent_user_tweaks as { before: number; after: number }[];
  assert.equal(f.workspace.getDraftPoseState!().dirty, false);
  assert.ok(tweaks.length <= 16, "committed key insertion keeps context bounded");
  const committed = f.get().clip!.steps.filter(step => step[0] === "hips").at(-1)!;
  assert.equal((committed[2] as { offset: number[] }).offset[0], .2, "Auto-Key commits the dragged expression offset");
  assert.deepEqual(frame.messages.at(-1), { wsCompanionCompact: "before-send-ack", reqId: "now", ok: true, error: undefined });
  assert.equal("root" in f.contexts.at(-1)!, false);
  assert.equal("last_validation_error" in f.contexts.at(-1)!, false);
});

test("switching clips during a draft gizmo drag discards it without editing either clip", async () => {
  const f = await fixture();
  const other = await asset("other", 0);
  f.state.items.set("other", { key: "other", kind: "clip-v2", clip: other.document, v2Asset: other, saved: true });
  f.history.recordSavedItem(f.state.items.get("other")!);
  f.workspace.pose();
  const before = JSON.stringify(f.state.items.get("hips")!.clip), otherBefore = JSON.stringify(other.document);
  f.workspace.gizmoState(true);
  f.state.selectedKey = "other";
  f.workspace.gizmoMove();
  f.workspace.gizmoState(false);
  assert.equal(JSON.stringify(f.state.items.get("hips")!.clip), before, "the uncommitted drag is discarded");
  assert.equal(f.workspace.getDraftPoseState!().dirty, false);
  assert.equal(JSON.stringify(f.state.items.get("other")!.clip), otherBefore, "the newly selected clip is untouched");
});

test("gizmo edits preserve a partial loop in the submitted clip payload", async () => {
  const f = await fixture();
  const item = f.get();
  const doc = { ...item.clip!, dur: 2.74, loop: [.85, 2.2] as [number, number] };
  item.v2Asset = recompileStudioAsset(item.v2Asset!, doc);
  item.clip = item.v2Asset.document;
  f.workspace.pose(); f.workspace.gizmoState(true); f.workspace.gizmoMove(); f.workspace.gizmoState(false);
  const body = f.workspace.buildPayload(item);
  assert.deepEqual(body.clip.loop, [.85, 2.2]);
  assert.equal(body.entry.loop, true);
});

test("initial stream open reuses a verified boot revision without background clip reads", async () => {
  const f = await fixture();
  await f.workspace.pack(f.state.rev);
  const before = f.requests.length;
  f.open(async () => { assert.fail("unchanged boot must not start a clip closure read"); });
  f.event().emit("open");
  await tick(); await f.workspace.flush();
  assert.deepEqual(f.requests.slice(before), ["/api/companion/packs"], "catalog still verifies the boot snapshot");
  assert.deepEqual(f.banners, []);
});

test("initial stream open reconciles a revision gap and later opens always reconcile", async () => {
  const f = await fixture();
  await f.workspace.pack(f.state.rev);
  f.catalog(async () => ({ packs: [{ id: "one", rev: "after-boot" }] }));
  f.manifest(async () => ({ clips_v2: { actions: [{ key: "gap" }] } }));
  f.event().emit("open");
  await tick(); await f.workspace.flush();
  assert.equal(f.state.items.has("gap"), true, "first open closes the boot-to-stream gap");
  f.manifest(async () => ({ clips_v2: { actions: [{ key: "gap" }, { key: "reconnected" }] } }));
  f.event().emit("open");
  await tick(); await f.workspace.flush();
  assert.equal(f.state.items.has("reconnected"), true, "reconnect does not reuse the boot snapshot");
  assert.deepEqual(f.banners, []);
});


test("manual author refresh retains full reconciliation at the current revision", async () => {
  const f = await fixture();
  await f.workspace.pack(f.state.rev);
  f.event().emit("open"); await tick(); await f.workspace.flush();
  const before = f.requests.length;
  await f.workspace.pack();
  f.event().emit("open"); await tick(); await f.workspace.flush();
  assert.ok(f.requests.slice(before).some(url => url.includes("/pack.json?rev=")));
  assert.deepEqual(f.banners, []);
});
