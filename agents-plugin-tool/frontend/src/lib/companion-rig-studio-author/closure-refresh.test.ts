import assert from "node:assert/strict";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { fixture, tick } from "./workspace-fixture.test.ts";
import type { StudioAsset } from "./asset.ts";

for (const mode of ["reconcile", "child event", "root event"] as const) for (const dirty of [false, true]) {
  if (dirty && mode === "root event") continue;
  test(`parent preview adopts changed local blend closure after ${mode} (dirty parent: ${dirty})`, async () => {
    const f = await fixture();
    let amount = .2;
    const child = () => ({ schema: "ws-companion-clip/v2", key: "hand_fist", dur: 2,
      steps: [["expr", "happy", amount]] });
    const parent = { schema: "ws-companion-clip/v2", key: "cheer", dur: 2,
      steps: [["blend", "hand_fist", { w: 1 }]] };
    const open = async (_pack: { id: string }, key: string): Promise<StudioAsset> => {
      const closure = await engine.loadClipClosure(key, (_source, ref) => JSON.stringify(ref === "cheer" ? parent : child()));
      const document = engine.validateClipV2(JSON.stringify(key === "cheer" ? parent : child())).document;
      return { engine, document, program: engine.compileClosure(closure), duration: 2, loop: null };
    };
    f.open(open);
    f.state.items.clear();
    for (const key of ["cheer", "hand_fist"]) {
      const asset = await open({ id: "one" }, key);
      const item = { key, kind: "clip-v2" as const, clip: asset.document, v2Asset: asset, saved: true };
      f.state.items.set(key, item); f.history.recordSavedItem(item);
    }
    f.state.selectedKey = "cheer";
    const before = f.get().v2Asset!;
    const preview = (asset: StudioAsset) => engine.createPlayback(asset.program)
      .eval(.5, { anchor: () => undefined }, { scrub: true }).sources.flatMap(source =>
        source.tracks.flatMap(track => track.cue.kind === "expr" ? [track.cue.amount.eval(track.frame)] : []));
    const oldPreview = preview(before);
    if (dirty) {
      f.get().clip = { ...before.document, dur: 3 };
      f.history.syncItemDirty(f.get());
      assert.equal(f.get().dirty, true);
    }
    amount = .9;
    f.manifest(async () => ({ clips_v2: { actions: [{ key: "cheer" }, { key: "hand_fist" }] } }));
    if (mode === "reconcile") f.event().emit("open");
    else f.event().emit("clip-v2-updated", { pack_id: "one", key: mode === "child event" ? "hand_fist" : "cheer",
      etag: "r1", source: "agent", clip: mode === "child event" ? child() : parent });
    await tick();
    const after = f.get().v2Asset!;
    if (dirty) {
      assert.equal(after, before);
      assert.equal(f.get().clip!.dur, 3);
      assert.equal(f.get().dirty, true);
      return;
    }
    assert.notEqual(after, before);
    assert.equal(JSON.stringify(after.program.closure.clips.get("hand_fist")!.document), JSON.stringify(child()));
    assert.deepEqual(oldPreview, [.2]);
    assert.deepEqual(preview(after), [.9]);
    assert.deepEqual(preview(after), preview(await open({ id: "one" }, "cheer")));
  });
}
