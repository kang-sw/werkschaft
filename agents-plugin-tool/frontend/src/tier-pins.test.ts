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

test("pruneDraftPins removes only unreferenced unsaved concrete pins", () => {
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
