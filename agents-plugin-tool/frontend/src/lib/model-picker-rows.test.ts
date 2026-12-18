import test from "node:test";
import assert from "node:assert/strict";
import { modelRow, modelValue, rankModels } from "./model-picker-rows.ts";
import type { ModelChoice } from "./model-picker-types.ts";

const translations: Record<string, string> = {
  "js.sup.default": "Default",
  "js.lmenu.model.harness_default": "Harness default",
  "js.settings.combo.thinking": "Thinking",
  "js.settings.combo.unavailable": "Unavailable",
};
const tr = (key: string): string => translations[key] ?? key;

function choice(id: string, label?: string, extra: Partial<ModelChoice> = {}): ModelChoice {
  return { harness: "h", id, ...(label === undefined ? {} : { label }), ...extra };
}

test("modelRow keeps unknown metadata absent while explicit false metadata shows only the true badges", () => {
  const sparse: ModelChoice = {
    harness: "pi",
    id: "openrouter/openai/gpt-6.2",
    label: "OpenAI: GPT-6.2",
    provider: "openrouter",
  };
  const row = modelRow(sparse, tr);
  assert.equal(row.value, "openrouter/openai/gpt-6.2");
  assert.equal(row.primary, "OpenAI: GPT-6.2");
  assert.equal(row.secondary, "openrouter/openai/gpt-6.2 · openrouter");
  assert.deepEqual(row.badges, []);
  assert.equal(row.title, "OpenAI: GPT-6.2 · openrouter/openai/gpt-6.2 · openrouter");
  assert.equal(row.title.includes("Thinking"), false);
  assert.equal(row.title.includes("Unavailable"), false);
  assert.equal(row.title.includes("Default"), false);

  const explicitFalse = modelRow({ ...sparse, thinking: false, available: true, isDefault: false }, tr);
  assert.deepEqual(explicitFalse.badges, []);
  assert.equal(explicitFalse.title, row.title);

  const unavailableOnly = modelRow({ ...sparse, available: false }, tr);
  assert.deepEqual(unavailableOnly.badges, ["Unavailable"]);
  assert.equal(unavailableOnly.title, "OpenAI: GPT-6.2 · openrouter/openai/gpt-6.2 · openrouter · Unavailable");

  const decorated = modelRow({ ...sparse, thinking: true, available: false, isDefault: true }, tr);
  assert.deepEqual(decorated.badges, ["Thinking", "Unavailable", "Default"]);
  assert.equal(decorated.title,
    "OpenAI: GPT-6.2 · openrouter/openai/gpt-6.2 · openrouter · Thinking · Unavailable · Default");
});

test("modelRow handles sparse string-only rows and default rows with their exact adapter values", () => {
  const sparse = modelRow({ harness: "werk", id: "gpt-5" }, tr);
  assert.equal(sparse.value, "gpt-5");
  assert.equal(sparse.primary, "gpt-5");
  assert.equal(sparse.secondary, "werk");
  assert.equal(sparse.title, "gpt-5 · werk");
  assert.deepEqual(sparse.badges, []);

  const empty = modelRow({ harness: "pi", id: "", isDefault: true }, tr);
  assert.equal(empty.value, "");
  assert.equal(empty.primary, "Default");
  assert.equal(empty.secondary, "Harness default");
  assert.deepEqual(empty.badges, []);
  assert.equal(empty.title, "Default · Harness default");

  assert.equal(modelValue({ harness: "pi", id: "gpt-5", value: "pi|gpt-5" }), "pi|gpt-5");
  assert.equal(modelValue({ harness: "pi", id: "gpt-5" }), "gpt-5");
});

test("rankModels preserves the old lmenu fuzzy subsequence cases and ranking", () => {
  const cop = rankModels([choice("claude-opus-4")], "cop");
  assert.deepEqual(cop[0]?.indices, [0, 7, 8]);
  assert.equal(rankModels([choice("claude-opus-4")], "x").length, 0);
  assert.equal(rankModels([choice("abc")], "cba").length, 0, "order matters");

  const blank = rankModels([choice("a"), choice("b")], "  ");
  assert.deepEqual(blank.map(match => match.choice.id), ["a", "b"]);
  assert.deepEqual(blank.map(match => match.indices), [[], []]);

  const scored = rankModels([choice("gpt-5"), choice("xgxxxx5")], "g5");
  assert.deepEqual(scored.map(match => match.choice.id), ["gpt-5", "xgxxxx5"]);
  assert.ok(scored[0]!.score > scored[1]!.score, "word starts score higher");

  const oldItems = [
    choice("a", "gpt-5-mini"),
    choice("b", "gpt-5"),
    choice("gpt 5 alias", "other"),
    choice("d", "unrelated"),
  ];
  const ranked = rankModels(oldItems, "gpt5");
  assert.deepEqual(ranked.map(match => match.choice.id), ["b", "a", "gpt 5 alias"],
    "shorter label first, sub-only match last, misses dropped");
  assert.deepEqual(ranked[2]?.indices, [], "sub-only match carries no label highlights");
  assert.deepEqual(ranked[2]?.secondaryIndices, [0, 1, 2, 4]);
  assert.deepEqual(rankModels(oldItems, "").map(match => match.choice.id), ["a", "b", "gpt 5 alias", "d"]);
});

test("rankModels matches both canonical IDs and display labels with original-string mark indices", () => {
  const model: ModelChoice = {
    harness: "pi",
    id: "openrouter/openai/gpt-6.2",
    label: "OpenAI: GPT-6.2",
    provider: "openrouter",
  };

  const byId = rankModels([model], "openrouter");
  assert.equal(byId.length, 1);
  assert.deepEqual(byId[0]?.indices, [], "ID-only hits do not highlight the display label");
  assert.deepEqual(byId[0]?.secondaryIndices, [0, 1, 2, 3, 4, 5, 6, 7, 8, 9]);

  const byLabel = rankModels([model], "gpt-6.2");
  assert.equal(byLabel.length, 1);
  assert.deepEqual(byLabel[0]?.indices, [8, 9, 10, 11, 12, 13, 14]);
  assert.deepEqual(byLabel[0]?.secondaryIndices, [18, 19, 20, 21, 22, 23, 24]);

  const ranked = rankModels([choice("vendor/gpt-5", "Other"), choice("vendor/other", "GPT-5")], "gpt5");
  assert.deepEqual(ranked.map(match => match.choice.label), ["GPT-5", "Other"],
    "display-label match outranks ID-only match");

  const emoji = rankModels([choice("robot/gpt-6", "🤖 GPT-6")], "gpt");
  assert.deepEqual(emoji[0]?.indices, [3, 4, 5], "indices use UTF-16 offsets in the original string");
});
