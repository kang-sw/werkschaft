import assert from "node:assert/strict";
import test from "node:test";

import {
  changeRequest,
  harnessOf,
  hasGlobalOverride,
  levelPatch,
  levelState,
  mergeInstructionEntries,
  modelIds,
  resetChange,
  setChange,
  validateModelId,
  type SnapshotInstructionEntry,
} from "./lib/harness-instructions/model.ts";
import { canEditInstructions, hasInstructionDrafts, resetInstructionState } from "./settings-harness-instructions.ts";

const seed = "Wait for completion notifications.";

function entry(over: Partial<SnapshotInstructionEntry> = {}): SnapshotInstructionEntry {
  return {
    key: "agent.harness_instructions.codex",
    editable: true,
    default: { text: seed },
    value: { text: seed },
    layers: [{ scope: "builtin" }, { scope: "global" }],
    ...over,
  };
}

test("shipped harness text reads as the default source", () => {
  const state = levelState(entry(), null);
  assert.equal(state.text, seed);
  assert.equal(state.textSource, "default");
  assert.equal(state.disabled, false);
  assert.equal(state.overridden, false);
  assert.equal(state.hasDefault, true);
  assert.equal(harnessOf("agent.harness_instructions.pi-rpc"), "pi-rpc");
});

test("a disabled global override keeps the merged text and names both sources", () => {
  const row = entry({
    value: { text: seed, disabled: true },
    layers: [{ scope: "global", selected: { disabled: true } }],
  });
  const state = levelState(row, null);
  assert.equal(state.text, seed);
  assert.equal(state.disabled, true);
  assert.equal(state.textSource, "default");
  assert.equal(state.disabledSource, "global");
  assert.equal(state.overridden, true);
});

test("model levels are exact, sorted and prototype-safe", () => {
  const models = JSON.parse('{"__proto__":{"text":"p"},"gpt-6.3/x":{"disabled":true},"constructor":{"text":7}}');
  const row = entry({ value: { text: seed, models }, layers: [{ scope: "global", selected: { models } }] });
  assert.deepEqual(modelIds(row), ["__proto__", "constructor", "gpt-6.3/x"]);
  assert.equal(levelState(row, "__proto__").text, "p");
  assert.equal(levelState(row, "constructor").hasText, false, "non-string text is ignored");
  assert.equal(levelState(row, "gpt-6.3/x").disabled, true);
  assert.equal(levelState(row, "toString").overridden, false);
  assert.equal(hasGlobalOverride(row), true);
  assert.equal(({} as Record<string, unknown>).text, undefined);
});

test("set and reset send only one level and strip the action", () => {
  const state = levelState(entry(), null);
  assert.equal(levelPatch(state, seed), null, "unchanged text sends nothing");
  assert.deepEqual(levelPatch(state, undefined, true), { disabled: true });
  assert.deepEqual(levelPatch(state, "new"), { text: "new" });

  const harness = changeRequest(setChange("agent.harness_instructions.codex", null, { disabled: true }));
  assert.equal(harness.path, "/api/config/set");
  assert.deepEqual(harness.body, { scope: "global", key: "agent.harness_instructions.codex", selectors: {}, value: { disabled: true } });
  assert.equal(Object.hasOwn(harness.body, "action"), false);

  const model = changeRequest(setChange("agent.harness_instructions.codex", "__proto__", { text: "x" }));
  assert.equal(JSON.stringify(model.body.value), '{"models":{"__proto__":{"text":"x"}}}');

  const reset = changeRequest(resetChange("agent.harness_instructions.codex", "gpt-6.3"));
  assert.equal(reset.path, "/api/config/reset");
  assert.deepEqual(reset.body, { scope: "global", key: "agent.harness_instructions.codex", selectors: { model: "gpt-6.3" } });
  assert.deepEqual(changeRequest(resetChange("agent.harness_instructions.codex", null)).body.selectors, {});
});

test("model IDs are taken exactly as typed", () => {
  assert.equal(validateModelId(""), "required");
  assert.equal(validateModelId(" gpt"), "spaces");
  assert.equal(validateModelId("gpt 5"), "spaces");
  assert.equal(validateModelId("claude-opus-5-5[1m]"), "");
  assert.equal(validateModelId("openrouter/vendor:model~v1.2_x"), "");
  assert.equal(validateModelId("x".repeat(128)), "");
  assert.equal(validateModelId("x".repeat(129)), "invalid", "LaunchModelPattern caps at 128");
  assert.equal(validateModelId("model@2"), "invalid");
  assert.equal(validateModelId("modèle"), "invalid");
});

test("mutation results replace rows by key and keep page editability", () => {
  const rows = [
    { key: "agent.harness_instructions.claude", editable: false, disabled_reason: "global_only", value: {} },
    { key: "workflow.lang", value: "en" },
  ];
  const fresh = { key: "agent.harness_instructions.claude", editable: true, value: { text: "hi" }, default: {}, layers: [] };
  const merged = mergeInstructionEntries(rows, { entry: fresh, affected_entries: [fresh, { key: "workflow.lang", value: "ko" }] });
  assert.equal(merged.length, 2);
  assert.deepEqual((merged[0] as Record<string, unknown>).value, { text: "hi" });
  assert.equal((merged[0] as Record<string, unknown>).editable, false);
  assert.equal((merged[0] as Record<string, unknown>).disabled_reason, "global_only");
  assert.equal(merged[1], rows[1], "non-instruction rows are left to their own owners");
});

test("only an editable row viewed at Global scope is editable; drafts start empty", () => {
  resetInstructionState();
  assert.equal(hasInstructionDrafts(), false);
  assert.equal(canEditInstructions(entry({ editable: true }), "global"), true);
  assert.equal(canEditInstructions(entry({ editable: false, disabled_reason: "builtin_read_only" }), "global"), false);
  for (const scope of ["project", "repo", "session", "builtin"]) {
    assert.equal(canEditInstructions(entry({ editable: false, disabled_reason: "global_only" }), scope), false, scope);
    assert.equal(canEditInstructions(entry({ editable: true }), scope), false, scope);
  }
});
