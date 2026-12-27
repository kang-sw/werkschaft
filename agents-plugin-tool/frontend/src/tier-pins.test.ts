import test from "node:test";
import assert from "node:assert/strict";
import {
  annotateView,
  countRefs,
  externalRefs,
  isPin,
  isPinToken,
  label,
  newPinName,
  pinForPointer,
  pruneDraftPins,
  reservedNameError,
  slotError,
  slotOf,
  unreservedBase,
  visibleBundles,
  writePin,
} from "./tier-pins.ts";
import type { BundleLike, Routing, TierView } from "./tier-pins.ts";

const pin = (name: string, overrides: BundleLike = {}): BundleLike => ({
  name,
  harness: "codex",
  model: "gpt-5.2",
  effort: "high",
  ...overrides,
});

test("recognition is shape-aware and malformed sentinel bundles fall back losslessly", () => {
  const concrete = pin("ws-pin-alpha1");
  assert.equal(isPin(concrete.name, concrete), true);
  assert.equal(isPin("ws-pin-alpha1", { ...concrete, slots: [] }), false);
  assert.equal(isPin("ws-pin-alpha1", { ...concrete, slots: null }), false);
  assert.equal(isPin("ws-pin-alpha1", { ...concrete, legacy_project: true }), false);
  assert.equal(isPin("ordinary", { ...concrete, name: "ordinary" }), false);
  assert.equal(isPin("ws-pin-", concrete), false);
  assert.deepEqual(visibleBundles([concrete, { ...concrete, name: "ordinary" }, { ...concrete, slots: {} }]).map((b) => b.name), ["ordinary", "ws-pin-alpha1"]);
  assert.equal(isPinToken("ws-pin-alpha1"), true);
  assert.equal(isPinToken("ws-pin-alpha1:xl"), false);
  assert.equal(pinForPointer("ws-pin-alpha1:xl", [concrete])?.name, "ws-pin-alpha1");
  assert.equal(pinForPointer("ws-pin-missing", [concrete]), null);
});

test("slot validation, identities, reserved names, and readable labels are deterministic", () => {
  assert.deepEqual(slotOf({ harness: " codex ", model: " gpt-5.2 " }), { harness: "codex", provider: "", model: "gpt-5.2", effort: "" });
  assert.equal(label({ harness: "codex", provider: "openai", model: "gpt-5.2", effort: "high" }), "codex · openai · gpt-5.2 · high");
  assert.equal(label({ harness: "codex", model: "gpt-5.2" }), "codex · gpt-5.2");
  assert.equal(slotError({ model: "gpt-5.2" }), "missing_harness");
  assert.equal(slotError({ harness: "bad harness", model: "gpt-5.2" }), "invalid_harness");
  assert.equal(slotError({ harness: "codex" }), "missing_model");
  assert.equal(slotError({ harness: "codex", model: "bad model!" }), "invalid_model");
  assert.equal(slotError({ harness: "codex", model: "gpt-5.2", effort: "TOO-LONG" }), "invalid_effort");
  assert.equal(slotError({ harness: "codex", model: "gpt-5.2", effort: "high" }), "");

  assert.equal(reservedNameError("ws-pin-new", { isNew: true }), true);
  assert.equal(reservedNameError("ws-pin-old", { originalName: "ws-pin-old" }), false);
  assert.equal(reservedNameError("ws-pin-old", { originalName: "ordinary", pendingRename: { from: "ws-pin-old", to: "ordinary" } }), false);
  assert.equal(reservedNameError("ws-pin-new", { originalName: "ordinary" }), true);
  assert.equal(unreservedBase("ws-pin-ws-pin-old"), "pin-old");

  const draws = ["same", "same", "fresh"];
  assert.equal(newPinName(["ws-pin-same"], () => draws.shift() ?? "fallback"), "ws-pin-fresh");
});

test("writePin creates unique pins, edits sole references, and copies shared or external pins", () => {
  const created: Routing = { nodes: { one: { "*": "ordinary" } }, bundles: { ordinary: { harness: "codex", model: "old" } } };
  const first = writePin(created, { node: "one", selector: "*", slot: { harness: "werk", provider: "openai", model: "gpt-5.2", effort: "high" }, randomId: () => "alpha" });
  assert.deepEqual(first, { name: "ws-pin-alpha", action: "created" });
  assert.deepEqual(created.bundles?.[first.name], { harness: "werk", model: "gpt-5.2", provider: "openai", effort: "high" });
  assert.equal(created.nodes?.one?.["*"], first.name);
  assert.equal(countRefs(created, first.name), 1);

  const edited = writePin(created, { node: "one", selector: "*", slot: { harness: "codex", model: "gpt-5.3" }, randomId: () => "unused" });
  assert.deepEqual(edited, { name: first.name, action: "edited" });
  assert.deepEqual(created.bundles?.[first.name], { harness: "codex", model: "gpt-5.3" });

  created.nodes!.two = { "*": first.name };
  const copied = writePin(created, { node: "one", selector: "*", slot: { harness: "codex", model: "gpt-5.4", effort: "low" }, randomId: () => "copy" });
  assert.deepEqual(copied, { name: "ws-pin-copy", action: "copied" });
  assert.equal(created.nodes?.two?.["*"], first.name);
  assert.deepEqual(created.bundles?.[first.name], { harness: "codex", model: "gpt-5.3" });

  const external = writePin(created, { node: "two", selector: "*", slot: { harness: "codex", model: "gpt-5.5" }, externalRefs: () => 1, randomId: () => "external" });
  assert.deepEqual(external, { name: "ws-pin-external", action: "copied" });
  assert.equal(created.nodes?.one?.["*"], copied.name);
  assert.equal(created.nodes?.two?.["*"], external.name);
  assert.throws(() => writePin(created, { node: "one", selector: "bad", slot: { model: "missing harness" } }), /missing_harness/);
  assert.equal(created.nodes?.one?.bad, undefined);
});

test("Project edits detach inherited pins and reserve names from both scopes", () => {
  const inherited = "ws-pin-global", local = "ws-pin-local";
  const view: TierView = { bundles: [pin(inherited), pin(local)], global_bundles: [pin(inherited)] };
  const before = structuredClone(view);
  const draft: Routing = { nodes: { one: { "*": inherited }, two: { small: local } }, bundles: { [local]: pin(local) } };
  const draws = ["global", "local", "pending", "fresh"];
  const slot = { harness: "werk", provider: "local/lab", model: "new" };
  const result = writePin(draft, {
    scope: "project", node: "one", selector: "*", slot, view,
    globalNames: new Set([inherited]), taken: ["ws-pin-pending"], randomId: () => draws.shift() ?? "fallback",
  });
  assert.deepEqual(result, { name: "ws-pin-fresh", action: "copied" });
  assert.deepEqual(draft.bundles, { [local]: pin(local), [result.name]: slot });
  assert.equal(draft.nodes?.one?.["*"], result.name);
  assert.deepEqual(view, before);
});

test("Project edits require a sole local reference and a name absent from Global", () => {
  const name = "ws-pin-shared", slot = { harness: "claude", model: "opus" };
  const draft: Routing = { nodes: { one: { small: name } }, bundles: { [name]: pin(name) } };
  const write = { scope: "project", node: "one", selector: "small", slot, randomId: () => "copy" } as const;
  assert.deepEqual(writePin(draft, write), { name, action: "edited" });
  assert.deepEqual(draft.bundles?.[name], slot);
  const saved = structuredClone(draft);
  // The Project export was also imported into Global. Even identical slots
  // can no longer be edited under this name in Project.
  const copied = writePin(draft, { ...write, slot: { ...slot, effort: "high" }, globalNames: new Set([name]) });
  assert.deepEqual(copied, { name: "ws-pin-copy", action: "copied" });
  assert.deepEqual(pruneDraftPins(draft, saved, "project"), [name]);
  assert.deepEqual(draft.bundles, { [copied.name]: { ...slot, effort: "high" } });
  assert.deepEqual(saved.bundles, { [name]: slot });
});

test("bare references keep saved Project pins until the last pointer leaves", () => {
  const name = "ws-pin-shared";
  const saved: Routing = { nodes: { one: { "*": name } }, bare: { large: name }, bundles: { [name]: pin(name) } };
  const draft = structuredClone(saved);
  assert.equal(countRefs(draft, name), 2);
  const copied = writePin(draft, {
    scope: "project", node: "one", selector: "*", slot: { harness: "codex", model: "other" }, randomId: () => "copy",
  });
  assert.deepEqual(copied, { name: "ws-pin-copy", action: "copied" });
  assert.deepEqual(draft.bare, { large: name });
  assert.deepEqual(pruneDraftPins(draft, saved, "project"), []);
  delete draft.nodes;
  assert.deepEqual(pruneDraftPins(draft, saved, "project"), [copied.name]);
  assert.deepEqual(draft.bundles, saved.bundles);
  delete draft.bare;
  assert.deepEqual(pruneDraftPins(draft, saved, "project"), [name]);
  assert.deepEqual(draft.bundles, {});
});

test("Project writes and pruning preserve malformed, named, multi-slot and projected legacy bundles", () => {
  const valid = { harness: "codex", model: "original" };
  const saved: Routing = { bundles: {
    named: valid,
    "ws-pin-multi": { slots: { small: valid } },
    "ws-pin-bad--name": valid,
    "ws-pin-missing": { harness: "codex" },
    "ws-pin-invalid": { ...valid, model: "bad model" },
    "ws-pin-provider": { ...valid, provider: "openai" },
    "ws-pin-legacy": valid,
  } };
  const view: TierView = { bundles: [{ ...valid, name: "ws-pin-legacy", legacy_project: true }] };
  for (const name of Object.keys(saved.bundles!)) {
    const draft: Routing = { ...structuredClone(saved), nodes: { one: { "*": name } } };
    const result = writePin(draft, {
      scope: "project", view, node: "one", selector: "*", slot: { ...valid, model: "changed" }, randomId: () => "new",
    });
    assert.equal(result.name, "ws-pin-new", name);
    delete draft.nodes;
    assert.deepEqual(pruneDraftPins(draft, saved, "project", view), [result.name], name);
    assert.deepEqual(draft, saved, name);
  }
});

test("annotateView labels every live pin carrier but clears stale and dangling annotations", () => {
  const view: TierView = {
    global_bundles: [pin("ws-pin-global", { harness: "werk", provider: "openai" })],
    bundles: [pin("ws-pin-local")],
    nodes: [{
      edges: [
        { kind: "bundle", to: "ws-pin-global", pin: { harness: "stale" } },
        { kind: "bundle", to: "ws-pin-missing", pin: { harness: "stale" } },
        { kind: "bundle", to: "ws-pin-local", dangling: true, pin: { harness: "stale" } },
      ],
      routes: [{ bundle: "ws-pin-global:xl" }, { bundle: "ws-pin-missing", pin: { harness: "stale" } }],
    }],
    bare: [
      { pointer: "ws-pin-global", pin: { harness: "stale" } },
      { pointer: "ws-pin-missing", pin: { harness: "stale" } },
      { pointer: "ws-pin-global", dangling: true, pin: { harness: "stale" } },
      { pointer: "ws-pin-global", route: { bundle: "ws-pin-global:xl" } },
    ],
  };
  assert.equal(annotateView(view), view);
  assert.deepEqual(view.nodes?.[0]?.edges?.[0]?.pin, slotOf(view.global_bundles?.[0]));
  assert.equal(view.nodes?.[0]?.edges?.[1]?.pin, undefined);
  assert.equal(view.nodes?.[0]?.edges?.[2]?.pin, undefined);
  assert.deepEqual(view.nodes?.[0]?.routes?.[0]?.pin, slotOf(view.global_bundles?.[0]));
  assert.equal(view.nodes?.[0]?.routes?.[1]?.pin, undefined);
  assert.deepEqual(view.bare?.[0]?.pin, slotOf(view.global_bundles?.[0]));
  assert.equal(view.bare?.[1]?.pin, undefined);
  assert.equal(view.bare?.[2]?.pin, undefined);
  assert.deepEqual(view.bare?.[3]?.route?.pin, slotOf(view.global_bundles?.[0]));
  assert.equal(pinForPointer("ws-pin-missing", view.global_bundles), null);
});

test("Global pruning removes only unreferenced unsaved concrete pins", () => {
  const savedName = "ws-pin-saved";
  const referencedName = "ws-pin-referenced";
  const draft: Routing = {
    nodes: { one: { "*": referencedName } },
    bundles: {
      "ws-pin-orphan": pin("ws-pin-orphan"),
      [referencedName]: pin(referencedName),
      [savedName]: pin(savedName),
      "ws-pin-malformed": pin("ws-pin-malformed", { slots: [] }),
      ordinary: { harness: "codex", model: "ordinary" },
    },
  };
  const dropped = pruneDraftPins(draft, { bundles: { [savedName]: pin(savedName) } });
  assert.deepEqual(dropped, ["ws-pin-orphan"]);
  assert.equal(draft.bundles?.["ws-pin-orphan"], undefined);
  assert.ok(draft.bundles?.[referencedName]);
  assert.ok(draft.bundles?.[savedName]);
  assert.ok(draft.bundles?.["ws-pin-malformed"]);
  assert.ok(draft.bundles?.ordinary);
  assert.equal(draft.nodes?.one?.["*"], referencedName);
  assert.equal(pruneDraftPins(undefined, undefined).length, 0);
});

test("externalRefs counts only selected-project references", () => {
  const view: TierView = {
    global_bundles: [{ name: "ws-pin-x", references: [{ scope: "global" }, { scope: "project" }, { scope: "project" }] }],
  };
  assert.equal(externalRefs(view, "ws-pin-x"), 2);
  assert.equal(externalRefs(view, "ws-pin-x", "project"), 0);
  assert.equal(externalRefs(view, "missing"), 0);
});

test("a legacy Project bundle shadows a same-named Global pin losslessly", () => {
  const view: TierView = {
    global_bundles: [pin("ws-pin-shared")],
    bundles: [pin("ws-pin-shared", { legacy_project: true })],
    nodes: [{ edges: [{ kind: "bundle", to: "ws-pin-shared" }], routes: [{ bundle: "ws-pin-shared" }] }],
  };
  annotateView(view);
  assert.equal(view.nodes?.[0]?.edges?.[0]?.pin, undefined);
  assert.equal(view.nodes?.[0]?.routes?.[0]?.pin, undefined);
  assert.equal(visibleBundles(view.bundles).length, 1);
});
